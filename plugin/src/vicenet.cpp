// ViceNet.asi - the in-game half of ViceNet (GTA VI story mode, ViceHook).
//
// It does only what has to happen inside the game, and leaves everything else to ViceNet.exe
// (the companion in mods\ViceNet, started from here):
//   - reads the world 4x a second (player, camera, clock, weather, nearby peds, explosions, scripts)
//     and sends it to the companion over the named pipe \\.\pipe\ViceNet as JSON lines;
//   - forwards hotkeys (and every key while a ViceNet menu or text box is open);
//   - draws what the companion tells it to draw (menus, text input, subtitles);
//   - runs NPC actions (follow, flee, hands up, ...) and keeps vanilla NPC speech muted.
//
// Built freestanding (no C runtime): no global constructors, no heap, fixed-size buffers.
// The nearby-ped scan follows Kerosene's (MIT, github.com/ACDevkit/Kerosene, game.cpp).

#define VICEHOOK_BUILDING 1  // the ViceHook-style functions are ours (on VISE), not imported
#include "natives.h"
#include "vise.h"

extern "C" int _fltused = 0;
extern "C" void* memcpy(void* d, const void* s, size_t n) {
    void* r = d;
    __asm__ volatile("rep movsb" : "+D"(d), "+S"(s), "+c"(n) : : "memory");
    return r;
}
extern "C" void* memset(void* d, int c, size_t n) {
    void* r = d;
    __asm__ volatile("rep stosb" : "+D"(d), "+c"(n) : "a"(c) : "memory");
    return r;
}

#define VN_VERSION "2.0.55"

namespace {

// ---------------------------------------------------------------- small helpers
HMODULE g_module;
volatile bool g_running;

size_t slen(const char* s) { size_t n = 0; while (s[n]) ++n; return n; }
void scpy(char* d, const char* s, size_t cap) { size_t i = 0; for (; s[i] && i + 1 < cap; ++i) d[i] = s[i]; d[i] = 0; }
bool sstarts(const char* s, const char* p) { while (*p) if (*s++ != *p++) return false; return true; }
bool seq(const char* a, const char* b) { while (*a && *a == *b) { ++a; ++b; } return *a == *b; }
float fabsf_(float v) { return v < 0 ? -v : v; }
float dist3(const Vector3& a, const Vector3& b) {
    float dx = a.x - b.x, dy = a.y - b.y, dz = a.z - b.z;
    return __builtin_sqrtf(dx * dx + dy * dy + dz * dz);
}
uint64_t nowMs() { return GetTickCount64(); }
constexpr float RAD2DEG = 57.29578f;  // GTA VI 1.0.2.1 headings and camera rotations are radians

// Text output buffer (one JSON line at a time).
struct Out {
    char buf[192 * 1024];  // (2.0.30) 80 people in a snapshot
    size_t n;
    void reset() { n = 0; }
    void ch(char c) { if (n + 1 < sizeof(buf)) buf[n++] = c; }
    void raw(const char* s) { while (*s) ch(*s++); }
    void str(const char* s) {  // JSON string
        ch('"');
        for (; *s; ++s) {
            unsigned char c = (unsigned char)*s;
            if (c == '"' || c == '\\') { ch('\\'); ch((char)c); }
            else if (c < 0x20) { raw("\\u00"); ch("0123456789abcdef"[c >> 4]); ch("0123456789abcdef"[c & 15]); }
            else ch((char)c);
        }
        ch('"');
    }
    void u64(uint64_t v) { char t[24]; int i = 0; do { t[i++] = char('0' + v % 10); v /= 10; } while (v); while (i) ch(t[--i]); }
    void i64(int64_t v) { if (v < 0) { ch('-'); u64(uint64_t(-v)); } else u64(uint64_t(v)); }
    void f2(float v) {  // two decimals
        if (v != v) { ch('0'); return; }
        if (v < 0) { ch('-'); v = -v; }
        if (v > 1e9f) v = 1e9f;
        uint64_t w = uint64_t(v * 100.0f + 0.5f);
        u64(w / 100); ch('.'); ch(char('0' + (w / 10) % 10)); ch(char('0' + w % 10));
    }
    void f3(float v) {  // four decimals (screen positions)
        if (v != v) { ch('0'); return; }
        if (v < 0) { ch('-'); v = -v; }
        if (v > 1e6f) v = 1e6f;
        uint64_t w = uint64_t(v * 10000.0f + 0.5f);
        u64(w / 10000); ch('.'); ch(char('0' + (w / 1000) % 10)); ch(char('0' + (w / 100) % 10)); ch(char('0' + (w / 10) % 10)); ch(char('0' + w % 10));
    }
    void hex(uint64_t v, int digits) { for (int i = digits - 1; i >= 0; --i) ch("0123456789abcdef"[(v >> (i * 4)) & 15]); }
    void id(const Entity& e) { ch('"'); hex(e.a, 16); hex(e.b, 16); ch('"'); }
    void key(const char* k) { if (n && buf[n - 1] != '{' && buf[n - 1] != '[') ch(','); str(k); ch(':'); }
    void kb(const char* k, bool v) { key(k); raw(v ? "true" : "false"); }
    void ki(const char* k, int64_t v) { key(k); i64(v); }
    void kf(const char* k, float v) { key(k); f2(v); }
};
Out g_out;

uint64_t parseHex(const char* s, int digits) {
    uint64_t v = 0;
    for (int i = 0; i < digits && s[i]; ++i) {
        char c = s[i];
        v <<= 4;
        if (c >= '0' && c <= '9') v |= uint64_t(c - '0');
        else if (c >= 'a' && c <= 'f') v |= uint64_t(c - 'a' + 10);
        else if (c >= 'A' && c <= 'F') v |= uint64_t(c - 'A' + 10);
    }
    return v;
}
Entity parseId(const char* s) {
    Entity e;
    if (slen(s) >= 32) { e.a = parseHex(s, 16); e.b = parseHex(s + 16, 16); }
    return e;
}
float parseF(const char* s) {
    float sign = 1, v = 0, frac = 0.1f;
    if (*s == '-') { sign = -1; ++s; }
    while (*s >= '0' && *s <= '9') v = v * 10 + float(*s++ - '0');
    if (*s == '.') for (++s; *s >= '0' && *s <= '9'; ++s) { v += float(*s - '0') * frac; frac *= 0.1f; }
    return sign * v;
}
int64_t parseI(const char* s) {
    int64_t sign = 1, v = 0;
    if (*s == '-') { sign = -1; ++s; }
    if (s[0] == '0' && (s[1] == 'x' || s[1] == 'X')) return sign * int64_t(parseHex(s + 2, 16));
    while (*s >= '0' && *s <= '9') v = v * 10 + (*s++ - '0');
    return sign * v;
}

// ---------------------------------------------------------------- natives that might be missing
// Checked once with nativeExists; uncertain audio natives are skipped if the build doesn't have them.
struct NativeCheck { uint64_t id; int state; };  // state: 0 unknown, 1 ok, 2 missing
NativeCheck g_checks[200];
bool g_voiceLos = true;  // VOICELOS 0|1 (1.17): send line of sight for close peds (voice occlusion)
bool g_threatEv = false; // THREATEV 0|1 (1.21): the game's own threat responses of close peds (opt-in: a ped query)
constexpr uint64_t N_RESPONDING_THREAT = 0xBCC0D32988ADA440ull;  // PED::IS_PED_RESPONDING_TO_THREAT (ViceHook's native DB)
// The companion turns off a native that faulted (it reads ViceHook.log): "NATOFF <id hex>".
void nativeOff(uint64_t id) {
    for (auto& c : g_checks) {
        if (c.id == id) { c.state = 2; return; }
        if (c.id == 0) { c.id = id; c.state = 2; return; }
    }
}
bool nativeIsOff(uint64_t id) {
    for (auto& c : g_checks) {
        if (c.id == id) return c.state == 2;
        if (c.id == 0) return false;
    }
    return false;
}
bool nativeOk(uint64_t id) {
    for (auto& c : g_checks) {
        if (c.id == id) return c.state == 1;
        if (c.id == 0) { c.id = id; c.state = nativeExists(id) ? 1 : 2; return c.state == 1; }
    }
    return nativeExists(id) != FALSE;
}
constexpr uint64_t N_NEARBY_PEDS = 0x8173B594DC070A03ull;
constexpr uint64_t N_NEARBY_VEHS = 0x05DEF27D30079634ull;   // GET_PED_NEARBY_VEHICLES (managed array, like the peds)
constexpr uint64_t N_SEAT_PED = 0x8F49AC9944BF22DDull;      // GET_PED_IN_VEHICLE_SEAT (vehicle, seat) -> ped
constexpr uint64_t N_INTO_VEH = 0x61E3F9C208A4F29Dull;
constexpr uint64_t N_SHUFFLE = 0x4259BC148557FDF6ull;
constexpr uint64_t N_ROLL_DOWN_ALL = 0x96BAA334B9DDFC73ull, N_ROLL_UP = 0xDA11EA31D6B94BA3ull, N_VEH_LIGHTS = 0x6AD351829D60F5F1ull,
                   N_SKIP_RADIO = 0x71D163DA92244226ull;
// (2.0.8) the real control input, so a passenger can use the game's own radio hotkey/button (whatever it's
// bound to - key, mouse or pad) instead of a typed command: IS_CONTROL_JUST_PRESSED(padIndex, control).
// These control IDs (INPUT_VEH_NEXT_RADIO / INPUT_VEH_RADIO_WHEEL) are RAGE's standard ones, unchanged across
// GTA IV/V and RDR2; if Rockstar remapped them for VI this stops firing and needs updating.
constexpr uint64_t N_IS_CTRL_JP = 0xE224B6D0A7FBE8EFull;     // IS_CONTROL_JUST_PRESSED
constexpr int C_VEH_NEXT_RADIO = 95, C_VEH_RADIO_WHEEL = 85;
constexpr uint64_t N_TEMP_ACTION = 0x4CC61ED63BD62311ull;   // TASK_VEHICLE_TEMP_ACTION (driver, vehicle, action, ms)
constexpr uint64_t N_NUM_STATIONS = 0xAF1FE2180E9DF134ull;  // GET_NUM_UNLOCKED_RADIO_STATIONS
constexpr uint64_t N_STATION_IDX = 0x3F95236C1750883Bull;   // GET_PLAYER_RADIO_STATION_INDEX
constexpr uint64_t N_CARRYING = 0xB0D3D66927F932D5ull, N_BEING_JACKED = 0x20E676EC65B6801Dull, N_PED_ARRESTED = 0xBA0129776F5F60C5ull;
constexpr uint64_t N_DRIVE_WANDER = 0x62CC82FFB7FEBD6Aull;  // TASK_VEHICLE_DRIVE_WANDER      // TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT
constexpr uint64_t N_GETTING_IN = 0xA8DDB87144F9D4D4ull, N_VEH_ENTERING = 0x27C85A0306D96E51ull,
    N_SEAT_TRYING = 0x29BE432D90B37A53ull, N_SEAT_FREE = 0x355B131B1FAD3E4Eull, N_MAX_PASS = 0xEA19D1F9563AA0E3ull;
      // SET_PED_INTO_VEHICLE (ped, vehicle, seat)
constexpr uint64_t N_DRIVE_TO = 0x9A6288581D5D55D0ull;      // TASK_VEHICLE_DRIVE_TO_COORD
constexpr uint64_t N_CUR_WEAPON_GUID = 0xC498B5E24B6DE1D7ull, N_REMOVE_WEAPON_GUID = 0x6E7EEB7AAE3C48EAull,
                   N_CUR_WEAPON = 0x465FE2ABC5781BB4ull;
constexpr uint64_t N_STOP_AMBIENT_SPEECH = 0x90F124F047413F35ull;
constexpr uint64_t N_STOP_PED_SPEAKING = 0xAADF1C2C629B28BFull;
constexpr uint64_t N_DISABLE_PAIN = 0x6BF04F17565BE3E1ull;
constexpr uint64_t N_VOICE_VOLUME = 0xDBD39D942FA529E0ull;
constexpr uint64_t N_VOICE_HASH = 0xAB0564C417F0A05Full;
constexpr uint64_t N_EXPLOSION = 0x27D3446F29D227B9ull;
constexpr uint64_t N_THREAD_RESET = 0x232797B2C6C7D147ull;
constexpr uint64_t N_THREAD_NEXT = 0x817C8283C31C04E9ull;
constexpr uint64_t N_THREAD_HASH = 0xCA4D7C2F8DB34762ull;
constexpr uint64_t N_TURN_TO_FACE = 0xEEACAC53A52DC2BFull;
// (2.0.19) its real arguments (VIper's notes): (ped, target, i32 ms, i32, f32); ViceHook's header passes six
inline void turnToFace(const Entity& p, const Entity& t, int ms) { vh::invoke<void>(N_TURN_TO_FACE, p, t, ms, 0, 0.f); }
constexpr uint64_t N_GO_TO_ENTITY = 0x14F2E77D95F8EDBAull;
constexpr uint64_t N_RAISE_WANTED = 0x88C97E5E37D82C5Full;
constexpr uint64_t N_PERSCHAR_FROM_PED = 0xC2AFEF69CD5E1C47ull;
constexpr uint64_t N_PERSCHAR_HASH = 0xE14D40F7F7B2B95Dull;
constexpr uint64_t N_SPEECH_PLAYING = 0x66F840526F8D374Bull;
constexpr uint64_t N_LAST_SPEECH = 0x897996699400483Dull;
constexpr uint64_t N_KNOCK_OFF_PROP = 0xC99EA0B790287E95ull;
constexpr uint64_t N_ENTER_VEHICLE = 0xB92F63573DF1AF55ull;
constexpr uint64_t N_LAW_BEHAVIOUR = 0x0E8BD0B87E6522A1ull;
constexpr uint64_t N_HATED_TARGETS = 0x5D642A687E7D4A9Eull;
constexpr uint64_t N_USING_SCENARIO = 0x7F07AEBCA854B5CFull;
constexpr uint64_t N_GROUP_HASH = 0x9D26A0FB82422FB7ull;
// 1.3
constexpr uint64_t N_STREET_AT = 0x4B3E1B3FD14BEF8Dull;
constexpr uint64_t N_SCREEN_COORD = 0x3374F13934AF2850ull;
constexpr uint64_t N_NEAREST_SCENARIO = 0x9991D4F1CDD40215ull;
constexpr uint64_t N_GO_ANY_MEANS = 0x8705C177A43BB734ull;
constexpr uint64_t N_ESCORT = 0xA0CFDBFFF0591B48ull;
constexpr uint64_t N_VEH_FOLLOW = 0xF9D91C4903ABA560ull;     // (2.0.32) TASK_VEHICLE_FOLLOW (driver, veh, target, speed, style, min dist, ?)
constexpr uint64_t N_DRIVER_ABILITY = 0xFBD03A3C4E6A0057ull, N_DRIVER_AGGR = 0x35EFB1C358CE09F7ull;
constexpr uint64_t N_CRUISE_SPEED = 0x82CE26F7A3647B42ull;  // (2.0.33) SET_DRIVE_TASK_CRUISE_SPEED
constexpr uint64_t N_CLOSEST_VEH = 0xC9BAE7E4AD0BA2FCull;
constexpr uint64_t N_SET_COORDS = 0xF9F5FD94F97BC258ull;
constexpr uint64_t N_PERSCHAR_OUTFIT = 0x8213FCAC2369AA2Bull;
constexpr uint64_t N_ENTITY_MODEL = 0x6DEF2C9A2589560Cull;
constexpr uint64_t N_BLOCK_EVENTS = 0x9268240B607556B2ull;
constexpr uint64_t N_LOADING_SCREEN = 0x6F9A64F38E2B40A7ull;
constexpr uint64_t N_FADED_IN = 0x0430B50DC8065BD9ull;
constexpr uint64_t N_GAME_TIMER = 0x582C0998B0981713ull;  // MISC::GET_GAME_TIMER: stops while the game is paused
constexpr uint64_t N_DAMAGED_BY = 0xEEBC537984918413ull;
constexpr uint64_t N_REL_BETWEEN = 0xF1508EDE145A52C5ull;
constexpr uint64_t N_SCEN_TYPE = 0xAA78625DD2FA8E44ull;  // _GET_SCENARIO_POINT_TYPE_PED_IS_USING
constexpr uint64_t N_ANY_CONV = 0x0FE6A1905D353621ull;   // _IS_ANY_CONVERSATION_PLAYING: a scripted (story) conversation
constexpr uint64_t N_PED_IN_CONV = 0xEE263907AB4E780Eull; // _IS_PED_IN_ANY_CONVERSATION
// vehicles and collisions (openrage's GTA VI native DB, "listing" confidence)
constexpr uint64_t N_WAYPOINT_AT = 0x43D5F41AED047FF0ull;   // _SET_NEW_WAYPOINT_AT_COORD (x, y, z, flags)
constexpr uint64_t N_DRIVE_TO_COORD = 0x9A6288581D5D55D0ull;  // TASK_VEHICLE_DRIVE_TO_COORD (ped, veh, v3, speed, int, model, style, stop range, straight-line)
constexpr uint64_t N_WAYPOINT_ACTIVE = 0x3954A11BDFD4E440ull, N_WAYPOINT_OFF = 0xFDF2CBC60573BE17ull,
                   N_WAYPOINT_COORDS = 0x3C0878C4D64CF2F8ull;  // _GET_WAYPOINT_COORDS
constexpr uint64_t N_HASH64 = 0xD37EFD1FF61FC00Aull;        // _GET_SCRIPT_HASH_KEY_64 (string -> 64-bit key)
constexpr uint64_t N_POP_TYPE = 0x492847A4521D779Dull;      // GET_ENTITY_POPULATION_TYPE
constexpr uint64_t N_COLLIDED = 0x38B06F0020E78AE1ull;      // ENTITY::HAS_ENTITY_COLLIDED_WITH_ANYTHING
constexpr uint64_t N_HIT_BY_VEH = 0x219A3BDC96A283D9ull;    // ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ANY_VEHICLE
constexpr uint64_t N_BURNOUT = 0x03F9F3B7C0AFD657ull;       // VEHICLE::IS_VEHICLE_IN_BURNOUT
constexpr uint64_t N_HORN = 0x379EC409C764E2E7ull;          // PED::_IS_PED_PRESSING_HORN
constexpr uint64_t N_VEH_FIRE = 0xAC4B03AA1BBE659Cull;      // VEHICLE::IS_VEHICLE_ON_FIRE
constexpr uint64_t N_VEH_ROLLED = 0xE8C4A6C5DC9806C9ull;    // VEHICLE::_IS_VEHICLE_ROLLED_OVER
constexpr uint64_t N_ENGINE_HP = 0xBC4DDF7E6F240053ull;     // VEHICLE::GET_VEHICLE_ENGINE_HEALTH
constexpr uint64_t N_DUCKING = 0xD694CD2B5ED980B4ull;      // PED::IS_PED_DUCKING (openrage native DB; 0x4A3A... is _IS_PED_EFFECT_ACTIVE)
constexpr uint64_t N_LOS_ENTITY = 0xD2DC5E5303200848ull;   // ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY
constexpr uint64_t N_FACING_PED = 0xF5ABA55C28E9B624ull;   // PED::IS_PED_FACING_PED
constexpr uint64_t N_IN_COMBAT_WITH = 0x9959D871B7A60E03ull; // PED::IS_PED_IN_COMBAT(ped, target)

// The full 64-bit model key (GTA VI models are 64-bit keys; natives.h types GET_ENTITY_MODEL as 32-bit).
uint64_t modelKey(const Entity& e) { return vh::invoke<uint64_t>(N_ENTITY_MODEL, e); }

// ViceHook's spawnPed, looked up at run time so an older ViceHook without it still loads ViceNet.asi.
typedef BOOL (*SpawnPedFn)(uint64_t, Vector3, float, Entity*);
SpawnPedFn g_spawnPed;
bool g_spawnLooked;
SpawnPedFn spawnPedFn() {
    if (!g_spawnLooked) {
        g_spawnLooked = true;
        HMODULE vh = GetModuleHandleA("ViceHook.dll");
        if (vh) g_spawnPed = reinterpret_cast<SpawnPedFn>(GetProcAddress(vh, "spawnPed"));
    }
    return g_spawnPed;
}

Vector3 v3(float x, float y, float z) { Vector3 v; v.x = x; v.y = y; v.z = z; return v; }
// "x,y,z"
Vector3 parseXYZ(const char* s) {
    float f[3] = {0, 0, 0};
    for (int i = 0; i < 3 && *s; ++i) {
        f[i] = parseF(s);
        while (*s && *s != ',') ++s;
        if (*s == ',') ++s;
    }
    return v3(f[0], f[1], f[2]);
}
// Combat behaviour flag ids of game build 1.0.2.1, from Kerosene's build table (verified in game there).
constexpr int CF_ALWAYS_FIGHT = 7, CF_ALWAYS_FLEE = 8, CF_FIGHT_ARMED_UNARMED = 23, CF_NO_FLEE_FROM_COMBAT = 43;

// ---------------------------------------------------------------- keyboard (window thread -> fiber)
struct KeyEv { uint16_t vk; uint8_t down; uint8_t pad; uint32_t ch; };
KeyEv g_keys[256];
volatile uint32_t g_keyHead, g_keyTail;  // head: handler writes; tail: fiber reads
volatile bool g_capture;                  // companion says: forward every key, block the game's
uint16_t g_watch[16] = {0x72, 0x4E};  // F3 menu + text box, N push-to-talk (the companion sends the real ones)
volatile int g_watchCount = 2;
uint16_t g_menuKey = 0x72, g_talkKey = 0;
volatile uint64_t g_capturePendingUntil;  // the text box key was pressed: capture at once, until ViceNet.exe confirms

bool watched(DWORD vk) {
    for (int i = 0; i < g_watchCount; ++i) if (g_watch[i] == vk) return true;
    return false;
}

// Shift / Ctrl / Alt / Caps Lock as the keyboard handler saw them (the game reads input its own way, so
// GetKeyboardState and GetAsyncKeyState can't be trusted for them on this thread).
volatile bool g_shift, g_ctrl, g_alt, g_caps;
bool g_capsInit;

void OnKeyboard(DWORD key, WORD, BYTE scanCode, BOOL, BOOL isWithAlt, BOOL wasDownBefore, BOOL isUpNow) {
    bool down = !isUpNow;
    switch (key) {
    case 0x10: case 0xA0: case 0xA1: g_shift = down; break;   // VK_SHIFT, VK_LSHIFT, VK_RSHIFT
    case 0x11: case 0xA2: case 0xA3: g_ctrl = down; break;    // VK_CONTROL, VK_LCONTROL, VK_RCONTROL
    case 0x12: case 0xA4: case 0xA5: g_alt = down; break;     // VK_MENU, VK_LMENU, VK_RMENU
    case 0x14: if (down && !wasDownBefore) g_caps = !g_caps; break;  // Caps Lock
    }
    if (!g_capsInit) { g_capsInit = true; g_caps = (GetKeyState(0x14) & 1) != 0; }
    if (down && wasDownBefore && !g_capture) return;  // ignore auto-repeat unless typing
    // (1.14) The text box opens on the companion's side, a round trip away: keys typed right after the text box
    // key used to arrive before CAPTURE did and were lost. Capturing starts here at once; ViceNet.exe confirms it
    // (CAPTURE 1) or it lapses after 1.5 s.
    bool opener = down && !wasDownBefore && !g_capture && (key == g_menuKey || (g_talkKey && key == g_talkKey));
    if (!g_capture && !watched(key)) return;
    uint32_t ch = 0;
    if (down && g_capture) {
        BYTE ks[256];
        WCHAR w[4];
        for (int i = 0; i < 256; ++i) ks[i] = 0;
        bool shift = g_shift || (GetAsyncKeyState(0x10) & 0x8000) != 0;
        if (shift) { ks[0x10] = 0x80; ks[0xA0] = 0x80; }
        if (g_ctrl && (g_alt || isWithAlt)) { ks[0x11] = 0x80; ks[0x12] = 0x80; ks[0xA2] = 0x80; ks[0xA5] = 0x80; }  // AltGr
        if (g_caps) ks[0x14] = 0x01;
        int r = ToUnicode(UINT(key), UINT(scanCode), ks, w, 4, 0);
        if (r == 1 && w[0] >= 0x20) ch = uint32_t(w[0]);
        else if (r < 0) { ToUnicode(UINT(key), UINT(scanCode), ks, w, 4, 0); }  // a dead key: clear it, no char
    }
    if (opener) { g_capture = true; g_capturePendingUntil = nowMs() + 1500; }
    uint32_t h = __atomic_load_n(&g_keyHead, __ATOMIC_RELAXED);
    uint32_t t = __atomic_load_n(&g_keyTail, __ATOMIC_ACQUIRE);
    if (h - t >= 256) return;  // full
    g_keys[h & 255] = KeyEv{uint16_t(key), uint8_t(down ? 1 : 0), 0, ch};
    __atomic_store_n(&g_keyHead, h + 1, __ATOMIC_RELEASE);
}

// ---------------------------------------------------------------- pipe to ViceNet.exe
HANDLE g_pipe = INVALID_HANDLE_VALUE;
uint64_t g_nextConnect, g_launchedAt;
int g_launches;
char g_inbuf[256 * 1024];
size_t g_inlen;
char g_dir[520];  // ...\mods\ (with trailing backslash)

// Outgoing lines wait here and go out without ever blocking the game: the pipe is in non-blocking mode, so a
// busy or stalled ViceNet.exe (or a game coming out of pause with a backlog) can never freeze the script thread.
char g_pend[1 << 20];
size_t g_pendN;
uint64_t g_dropped;

uint64_t g_discSince;  // when the pipe last went down (0 = never connected yet)
void closePipe(const char* why = nullptr) {
    if (g_pipe != INVALID_HANDLE_VALUE) {
        CloseHandle(g_pipe);
        if (why) { char m[160]; scpy(m, "ViceNet: lost ViceNet.exe (", sizeof(m)); size_t n = slen(m); scpy(m + n, why, sizeof(m) - n); n = slen(m); scpy(m + n, "), reconnecting", sizeof(m) - n); logLine(m); }
        g_discSince = nowMs();
    }
    g_pipe = INVALID_HANDLE_VALUE;
    g_inlen = 0;
    g_pendN = 0;
    g_capture = false;
}

void flushPipe() {
    if (g_pipe == INVALID_HANDLE_VALUE || g_pendN == 0) return;
    DWORD w = 0;
    if (!WriteFile(g_pipe, g_pend, DWORD(g_pendN), &w, nullptr)) {
        // ERROR_NO_DATA (232) = the other end is gone; anything else in NOWAIT mode: try again next frame
        { DWORD e = GetLastError(); if (e == 232 || e == 109) closePipe("write: pipe closed"); }
        return;
    }
    if (w >= g_pendN) { g_pendN = 0; return; }
    size_t rest = g_pendN - w;
    for (size_t i = 0; i < rest; ++i) g_pend[i] = g_pend[w + i];  // overlapping move, front to back
    g_pendN = rest;
}

bool sendLine() {  // queues g_out + '\n'
    if (g_pipe == INVALID_HANDLE_VALUE) return false;
    g_out.ch('\n');
    if (g_pendN + g_out.n > sizeof(g_pend)) {  // ViceNet.exe isn't reading: drop this line, keep the game running
        if ((g_dropped++ % 500) == 0) logLine("ViceNet: ViceNet.exe is behind; dropping updates");
        return false;
    }
    memcpy(g_pend + g_pendN, g_out.buf, g_out.n);
    g_pendN += g_out.n;
    flushPipe();
    return true;
}

void launchCompanion() {
    char exe[600];
    scpy(exe, g_dir, sizeof(exe));
    size_t n = slen(exe);
    scpy(exe + n, "ViceNet\\ViceNet.exe", sizeof(exe) - n);
    if (GetFileAttributesA(exe) == INVALID_FILE_ATTRIBUTES) {
        if (g_launches == 0) logLine("ViceNet: plugins\\ViceNet\\ViceNet.exe is missing; reinstall ViceNet");
        g_launches = 1;
        return;
    }
    char cmd[800];
    Out& o = g_out; o.reset();
    o.ch('"'); o.raw(exe); o.raw("\" --pid "); o.u64(GetCurrentProcessId());
    o.ch(0);
    scpy(cmd, o.buf, sizeof(cmd));
    char wd[600];
    scpy(wd, g_dir, sizeof(wd)); n = slen(wd); scpy(wd + n, "ViceNet", sizeof(wd) - n);
    STARTUPINFOA si; memset(&si, 0, sizeof(si)); si.cb = sizeof(si);
    PROCESS_INFORMATION pi; memset(&pi, 0, sizeof(pi));
    if (CreateProcessA(exe, cmd, nullptr, nullptr, FALSE, CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP, nullptr, wd, &si, &pi)) {
        CloseHandle(pi.hThread); CloseHandle(pi.hProcess);
        logLine("ViceNet: started ViceNet.exe");
    } else {
        logLine("ViceNet: couldn't start ViceNet.exe");
    }
    ++g_launches;
    g_launchedAt = nowMs();
}

void tryConnect() {
    uint64_t now = nowMs();
    if (now < g_nextConnect) return;
    g_nextConnect = now + 1000;
    HANDLE h = CreateFileA("\\\\.\\pipe\\ViceNet", GENERIC_READ | GENERIC_WRITE, 0, nullptr, OPEN_EXISTING, 0, nullptr);
    if (h == INVALID_HANDLE_VALUE) {
        // Not running: start it (again after 20 s, at most 5 times a session).
        if (g_launches < 5 && (g_launches == 0 || now - g_launchedAt > 20000)) launchCompanion();
        return;
    }
    DWORD mode = 0x00000001;  // PIPE_READMODE_BYTE | PIPE_NOWAIT: reads and writes never block
    SetNamedPipeHandleState(h, &mode, nullptr, nullptr);
    g_pipe = h;
    g_inlen = 0;
    g_pendN = 0;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("hello"); o.key("v"); o.str(VN_VERSION);
    o.ki("pid", GetCurrentProcessId()); o.ki("game", getGameVersion()); o.ki("hook", getHookVersion());
    { char ex[520]; DWORD n = GetModuleFileNameA(nullptr, ex, sizeof(ex)); if (n && n < sizeof(ex)) { ex[n] = 0; o.key("exe"); o.str(ex); } }  // (2.0.21) VIper mods keep their files next to it
    o.ch('}');
    sendLine();
    logLine("ViceNet: connected to ViceNet.exe");
}

// ---------------------------------------------------------------- draw list (from the companion)
struct DrawCmd { uint8_t type; uint8_t align; uint16_t text; float x, y, w, h; uint32_t rgba; };
struct DrawList { DrawCmd cmd[600]; int n; char text[48 * 1024]; int tn; Entity anchor[32]; int an; };
DrawList g_lists[2];
int g_front;   // drawn every frame
bool g_building;

// Images (avatars, the BuckMe badge): loaded once per path with ViceHook's createTexture. Looked up at run
// time, so an older ViceHook without images still runs ViceNet (just without pictures).
typedef int (*CreateTextureFn)(const char*);
typedef void (*DrawImageFn)(int, float, float, float, float, float);
CreateTextureFn g_createTex;
DrawImageFn g_drawImage;
bool g_imgLooked;
bool imagesOk() {
    if (!g_imgLooked) {
        g_imgLooked = true;
        HMODULE vh = GetModuleHandleA("ViceHook.dll");
        if (vh) {
            g_createTex = reinterpret_cast<CreateTextureFn>(GetProcAddress(vh, "createTexture"));
            g_drawImage = reinterpret_cast<DrawImageFn>(GetProcAddress(vh, "drawImage"));
        }
    }
    return g_createTex && g_drawImage;
}
int scmp(const char* a, const char* b) { while (*a && *a == *b) { ++a; ++b; } return int(uint8_t(*a)) - int(uint8_t(*b)); }
struct TexEntry { char path[200]; int id; uint64_t retryAt; };
TexEntry g_tex[48];
int textureFor(const char* path) {
    TexEntry* freeSlot = nullptr;
    for (auto& t : g_tex) {
        if (t.path[0] && !scmp(t.path, path)) {
            if (t.id < 0 && nowMs() >= t.retryAt) { t.id = g_createTex(path); t.retryAt = nowMs() + 2000; }
            return t.id;
        }
        if (!t.path[0] && !freeSlot) freeSlot = &t;
    }
    if (!freeSlot) freeSlot = &g_tex[(nowMs() / 7) % 48];  // full: reuse one
    scpy(freeSlot->path, path, sizeof(freeSlot->path));
    freeSlot->id = g_createTex(path);
    freeSlot->retryAt = nowMs() + 2000;
    return freeSlot->id;
}

// Overhead text ('A'): a line drawn above a ped's head, placed every frame from where the head is on screen
// right now (so it tracks the NPC smoothly). x = height above the head (m), y = screen offset of this line,
// w = anchor index, h = text size. Hidden when the head is off screen.
float g_ohNear = 3.f, g_ohFar = 18.f, g_ohMinA = 0.2f;  // OVERHEAD: fade with distance

bool headOnScreen(const Entity& p, float up, float& sx, float& sy, float& fade) {
    if (!p.valid() || !nativeOk(N_SCREEN_COORD) || !ENTITY::DOES_ENTITY_EXIST(p)) return false;
    Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
    alignas(16) float ax[4] = {-1, 0, 0, 0}, ay[4] = {-1, 0, 0, 0};
    if (!GRAPHICS::GET_SCREEN_COORD_FROM_WORLD_COORD(v3(c.x, c.y, c.z + up), reinterpret_cast<Any>(ax), reinterpret_cast<Any>(ay))) return false;
    if (ax[0] < 0.02f || ax[0] > 0.98f || ay[0] < 0.02f || ay[0] > 0.98f) return false;
    sx = ax[0]; sy = ay[0];
    // further from the PLAYER (not the camera) = more transparent: full up to near, down to minA at far
    Vector3 cc = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
    float d = dist3(c, cc), t = (d - g_ohNear) / (g_ohFar > g_ohNear ? g_ohFar - g_ohNear : 1.f);
    t = t < 0 ? 0 : t > 1 ? 1 : t;
    fade = 1.f - t * (1.f - g_ohMinA);
    return true;
}

// VISE has no drawing for plugins: ViceNet.exe draws the UI in its own overlay window over the game. What
// only the game knows is where each overhead line's ped is on screen: that goes out ~30x a second
// ({"t":"anch","a":[[on,x,y,fade],...]} in the order the anchors appear in the frame).
uint64_t g_nextAnch;
uint32_t g_anchSig;
void drawFront() {
    DrawList& d = g_lists[g_front];
    uint64_t now = nowMs();
    if (now < g_nextAnch) return;
    g_nextAnch = now + 33;
    if (d.an == 0) {
        if (g_anchSig != 0) { g_anchSig = 0; Out& o = g_out; o.reset(); o.raw("{\"t\":\"anch\",\"a\":[]}"); sendLine(); }
        return;
    }
    // the height above the head of each anchor: the first 'A' line that uses it
    float up[32]; for (int k = 0; k < 32; ++k) up[k] = 1.0f;
    bool got[32] = {false};
    for (int i = 0; i < d.n; ++i) {
        const DrawCmd& c = d.cmd[i];
        if (c.type == 'A') { int k = int(c.w); if (k >= 0 && k < 32 && !got[k]) { got[k] = true; up[k] = c.x; } }
    }
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"anch\",\"a\":[");
    uint32_t sig = 2166136261u;
    for (int k = 0; k < d.an; ++k) {
        float x = 0, y = 0, f = 0;
        bool on = headOnScreen(d.anchor[k], up[k], x, y, f);
        if (k) o.ch(',');
        o.ch('['); o.raw(on ? "1" : "0"); o.ch(','); o.f3(x); o.ch(','); o.f3(y); o.ch(','); o.f3(f); o.ch(']');
        sig = (sig ^ uint32_t(on) ^ uint32_t(x * 2000) ^ (uint32_t(y * 2000) << 11)) * 16777619u;
    }
    o.raw("]}");
    if (sig != g_anchSig) { g_anchSig = sig; sendLine(); }
}

// ---------------------------------------------------------------- world state
constexpr int MAXPEDS = 80;  // (2.0.30) 32 nearby + the people ViceNet spawned or keeps (g_ours, 48)
Entity g_peds[MAXPEDS];
int g_pedCount;
bool g_pedProt[MAXPEDS];
uint32_t g_pedVoice[MAXPEDS];   // game voice of each ped (from the last snapshot)
uint32_t g_needVoice[32];       // game voices ViceNet has no recording of yet: those peds aren't muted
int g_needCount;
Entity g_needPeds[32]; int g_needPedCount;   // NEEDPEDS: NPCs with no voice recording yet (by entity)
bool voiceNeeded(int i) {
    for (int k = 0; k < g_needPedCount; ++k) if (g_needPeds[k].valid() && g_needPeds[k] == g_peds[i]) return true;
    for (int k = 0; k < g_needCount; ++k) if (g_needVoice[k] && g_needVoice[k] == g_pedVoice[i]) return true;
    return false;
}  // story characters and the game's own mission peds: ViceNet only talks to them

// ---------------------------------------------------------------- story-mode safety
// Story characters (they have a persistent-character record) and peds a mission script owns (mission entities
// ViceNet didn't make) are never muted, tasked, packaged, sampled or moved by ViceNet: changing them could break
// a mission. ViceNet's own peds (respawned persistent NPCs, ones it keeps around) are mission entities too, so
// it remembers them.
constexpr uint64_t N_IS_MISSION_ENTITY = 0xB24B442EEC7E6F09ull;
Entity g_ours[160];  // (2.0.31) was 48: a busy night (keep-alives, Vice Hearts) pushed visitors out of it
void markOurs(const Entity& e) {
    for (auto& o : g_ours) if (o == e) return;
    for (auto& o : g_ours) if (!o.valid() || !ENTITY::DOES_ENTITY_EXIST(o)) { o = e; return; }
    // (2.0.40) full: the one furthest from the player makes room (was a random slot: a ride driver on her way
    // to you could drop off the list and out of ViceNet.exe's picture, and never be seen to arrive)
    Vector3 mp = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
    int far = 0; float fd = -1.f;
    for (int i = 0; i < 160; ++i) { float d = dist3(ENTITY::GET_ENTITY_COORDS(g_ours[i], FALSE), mp); if (d > fd) { fd = d; far = i; } }
    g_ours[far] = e;
}
bool isOurs(const Entity& e) {
    for (auto& o : g_ours) if (o.valid() && o == e) return true;
    return false;
}
uint32_t persCharOf(const Entity& p);
uint32_t g_partnerRel;  // (2.0.6) the story partner's relationship group (seen with the player), 0 until seen
constexpr uint64_t N_GROUP_MEMBER = 0xCB98EE6E644FE1C7ull;
bool g_storyNear;  // a story character (other than the player) is near: probably a mission or story scene
bool isProtected(const Entity& p) {
    if (!p.valid()) return false;
    if (isOurs(p)) return false;
    if (persCharOf(p) != 0) return true;
    // Shop staff and other ambient peds are also mission entities (their place's script owns them): those are
    // only off-limits while a story scene is going on nearby.
    return g_storyNear && nativeOk(N_IS_MISSION_ENTITY) && ENTITY::IS_ENTITY_A_MISSION_ENTITY(p);
}
bool pedProtected(const Entity& p) {
    for (int i = 0; i < g_pedCount; ++i) if (g_peds[i] == p) return g_pedProt[i];
    return isProtected(p);
}
float g_radius = 45.f;
bool g_muteSpeech, g_mutePain;
// Mute only these peds (list mode, MUTEIDS): e.g. persistent NPCs, whose voice is ViceNet's now. Everyone else
// keeps their vanilla lines.
bool g_muteList;
Entity g_muteIds[64];
int g_muteN;
bool shouldMute(int i) {
    if (!g_muteList) return true;
    for (int k = 0; k < g_muteN; ++k) if (g_muteIds[k] == g_peds[i]) return true;
    return false;
}
Entity g_speaking[8];
struct FacePend { Entity p; uint32_t anim = 0, dict = 0; uint64_t until = 0; } g_facePend;  // (1.31) a facial clip waiting for its dictionary
Entity g_reshow; uint64_t g_reshowUntil;  // a just-spawned ped is made visible again for a few seconds

bool readable(uint64_t p, size_t n) {
    if (p < 0x10000 || p + n < p) return false;
    MEMORY_BASIC_INFORMATION mi;
    for (uint64_t q = p & ~0xFFFull; q < p + n; q += 0x1000)
        if (!VirtualQuery(reinterpret_cast<void*>(q), &mi, sizeof(mi)) || mi.State != MEM_COMMIT ||
            (mi.Protect & (PAGE_GUARD | PAGE_NOACCESS)) || !(mi.Protect & 0xEE))
            return false;
    return true;
}

// GET_PED_NEARBY_PEDS writes a pointer to the game's managed array into the first cell (Kerosene's finding,
// seen in game 2026-12-02): {type, ?, count, ?, element type, then 16-byte entity references from qword 5}.
void scanPeds(const Entity& self, const Vector3& c) {
    g_pedCount = 0;
    if (!nativeOk(N_NEARBY_PEDS)) return;
    alignas(16) uint64_t buf[8] = {};
    PED::GET_PED_NEARBY_PEDS(self, reinterpret_cast<Any>(buf), -1);
    uint64_t arr = buf[0];
    if (!readable(arr, 0x30)) return;
    const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
    uint64_t count = q[2];
    if (count > 512 || !readable(arr + 0x28, size_t(count) * 16)) return;
    for (uint64_t i = 0; i < count && g_pedCount < 32; ++i) {
        Entity e; e.a = q[5 + i * 2]; e.b = q[6 + i * 2];
        if (!e.valid() || e == self) continue;
        bool dup = false;
        for (int k = 0; k < g_pedCount; ++k) if (g_peds[k] == e) dup = true;
        if (dup) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e) || PED::IS_PED_A_PLAYER(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), c) > g_radius) continue;
        g_peds[g_pedCount++] = e;
    }
    // (2.0.30) the people ViceNet spawned or keeps, even when the game's nearby list leaves them out: that list
    // holds only the nearest few, so in a crowd (a bar, a club) a visitor spawned 30 m away was never in it,
    // ViceNet.exe never saw them arrive and called the visit off ("the spawned driver didn't show up").
    for (auto& e : g_ours) {
        if (g_pedCount >= MAXPEDS) break;
        if (!e.valid() || e == self) continue;
        bool dup = false;
        for (int k = 0; k < g_pedCount; ++k) if (g_peds[k] == e) dup = true;
        if (dup) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e) || PED::IS_PED_A_PLAYER(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), c) > 300.f) continue;
        g_peds[g_pedCount++] = e;
    }
    // story characters first, then who is protected
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 mp = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    g_storyNear = false;
    Entity myGroup = PED::GET_PED_GROUP_INDEX(me);
    for (int i = 0; i < g_pedCount; ++i) {
        if (persCharOf(g_peds[i]) == 0) continue;
        Vector3 q = ENTITY::GET_ENTITY_COORDS(g_peds[i], FALSE);
        float dx = q.x - mp.x, dy = q.y - mp.y;
        if (dx * dx + dy * dy < 30.f * 30.f) g_storyNear = true;
        // (2.0.6) the story partner (Lucia / Jason): a story character in the player's own ped group. Their
        // relationship group is what bodyguards join, so the police treat them like the partner.
        if (myGroup.valid() && nativeOk(N_GROUP_MEMBER) && PED::IS_PED_GROUP_MEMBER(g_peds[i], myGroup, FALSE)) {
            uint32_t rg = PED::GET_PED_RELATIONSHIP_GROUP_HASH(g_peds[i]);
            if (rg) g_partnerRel = rg;
        }
    }
    for (int i = 0; i < g_pedCount; ++i) g_pedProt[i] = isProtected(g_peds[i]);
}

// Vanilla speech is muted with the voice volume (not STOP_PED_SPEAKING), so the game still starts its lines
// silently and ViceNet can log who said what kind of line before stopping it.
// ---------------------------------------------------------------- voice sampling
// "SAMPLE <id> <speech name>": the NPC says one of its own vanilla lines (greeting, chat...), unmuted, so
// ViceNet can record its real game voice and clone it. GTA VI's PLAY_PED_AMBIENT_SPEECH_NATIVE takes a
// params struct (as in RDR2): speech name, voice (null = the ped's own), variation, params hash, listener...
struct SpeechParams {
    const char* speechName;
    const char* voiceName;
    alignas(8) int32_t variation;
    alignas(8) uint32_t paramsHash;
    alignas(8) Entity listener;
    alignas(8) int32_t sync;
    alignas(8) int32_t v7;
    alignas(8) int32_t v8;
};
constexpr uint64_t N_PLAY_AMBIENT_SPEECH = 0xD72BDB9D71FB0122ull;
Entity g_sampling;
uint64_t g_samplingUntil;
char g_sampleName[64];

uint32_t persCharOf(const Entity& p) {
    if (!nativeOk(N_PERSCHAR_FROM_PED) || !nativeOk(N_PERSCHAR_HASH)) return 0;
    Entity rec = PERSCHAR::_GET_PERSCHAR_INDEX_FROM_PED_INDEX(p);
    return rec.valid() ? uint32_t(PERSCHAR::VI_GET_PERSCHAR_CHARACTER_HASH(rec)) : 0;
}
constexpr uint64_t N_PHONE_TASK = 0x7D0DA88AD501AD08ull;
// (2.0.18) script commands whose argument layouts VIper's notes (github.com/viper-community/viper) document for this game; called
// here through VISE's native invoke by hash, so they work under any VISE-based launcher.
constexpr uint64_t N_DEATH_STATE = 0x7B4746AD264EF619ull;   // GET_PED_DEATH_STATE (ped) -> 0 alive, 4 downed, 5 dying, 6 dead
constexpr uint64_t N_DROP_WEAPON = 0x1ACCEB7BC3D619F5ull;   // DROP_PED_WEAPON (ped, bool, bool animated)
constexpr uint64_t N_TYRE_BURST = 0x0522993D57192214ull;    // IS_VEHICLE_TYRE_BURST (veh, u32 wheel 0..5, bool on_rim) -> bool
constexpr uint64_t N_WHEEL_COUNT = 0x3FFEBA819F9FD60Aull;   // GET_VEHICLE_WHEEL_COUNT (veh) -> i32
constexpr uint64_t N_DOOR_COUNT = 0x187C68171888220Cull;    // GET_VEHICLE_DOOR_COUNT (veh) -> i32 (hood and trunk included)
constexpr uint64_t N_DOOR_RATIO = 0x098A5D55219FEBD4ull;
constexpr uint64_t N_HAS_WEAPON = 0x770BD74372134FD0ull;   // (2.0.53) HAS_PED_GOT_WEAPON (ped, u32 weapon, int, bool): read only
constexpr uint64_t N_REMOVE_WEAPON = 0xFF803F19DF75E777ull; // (2.0.20) REMOVE_WEAPON_FROM_PED (ped, u32 weapon): queued inventory removal
constexpr uint64_t N_SHOOT_AT = 0xF3B516B4BECDC0B1ull;      // SET_PED_SHOOTS_AT_COORD (ped, Vec3, i32 ms, u32 pattern, bool force)
constexpr uint64_t N_VEH_TINT = 0xF572D40E6E37C972ull;      // SET_VEHICLE_TINT_RGB (veh, r, g, b)
struct PendRm { Entity ped; uint32_t w; uint64_t at; } g_pendRm;    // GET_VEHICLE_DOOR_ANGLE_RATIO (veh, i32 door) -> f32 0..1
constexpr uint64_t N_PLAY_FACIAL = 0x5363FF121E19A357ull, N_REQ_DICT = 0xCDE06B4B579D5D52ull, N_DICT_LOADED = 0xFF64BF35D8009017ull;
constexpr uint64_t N_INTERIOR_OF = 0xA89B909E4BE89767ull;
constexpr uint64_t N_ON_BIKE = 0x94C74948338D2A83ull, N_VEH_USING = 0xE5D157829F6B52FEull,
                   N_SEAT_USING = 0xDDD5FF1AB18934A8ull, N_WINDOW_INTACT = 0xC1FA4ED3F186EF59ull;

uint32_t joaat(const char* s) {
    uint32_t h = 0;
    for (; *s; ++s) {
        char c = *s;
        if (c >= 'A' && c <= 'Z') c = char(c + 32);
        h += uint8_t(c); h += h << 10; h ^= h >> 6;
    }
    h += h << 3; h ^= h >> 11; h += h << 15;
    return h;
}

bool isSampling(const Entity& p) { return g_sampling.valid() && p == g_sampling && nowMs() < g_samplingUntil; }

void startSample(const Entity& p, const char* name, const Entity& listener) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || !nativeOk(N_PLAY_AMBIENT_SPEECH) || pedProtected(p)) return;
    g_sampling = p;
    g_samplingUntil = nowMs() + 6000;
    scpy(g_sampleName, name, sizeof(g_sampleName));
    if (nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(p, 1.0f);
    alignas(16) SpeechParams sp{};
    sp.speechName = g_sampleName;
    sp.voiceName = nullptr;
    sp.variation = 0;
    sp.paramsHash = joaat("SPEECH_PARAMS_FORCE_NORMAL");
    (void)listener; // left empty: the handle layout in this struct isn't known for GTA VI
    AUDIO::PLAY_PED_AMBIENT_SPEECH_NATIVE(p, reinterpret_cast<Any>(&sp));
}

void applyMute(bool on) {
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        if (on && isSampling(p)) continue;
        if (g_pedProt[i]) continue;  // never mute story characters or mission peds
        if (on && (voiceNeeded(i) || !shouldMute(i))) { if (nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(p, 1.0f); continue; }
        if (nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(p, on ? 0.0f : 1.0f);
        if (!on && nativeOk(N_STOP_PED_SPEAKING)) AUDIO::STOP_PED_SPEAKING(p, FALSE);  // undo 1.0's muting
    }
}

// ---------------------------------------------------------------- companions (followers and bodyguards)
struct Companion { Entity ped; bool guard = false; uint32_t origGroup = 0, origHome = 0; bool waiting = false; uint64_t nextHold = 0; uint64_t freeUntil = 0; uint64_t outUntil = 0; uint64_t busyUntil = 0; float leash = 100.f; int lastGait = 0; int lastForm = -1; uint64_t groupAt = 0; bool inGroup = false; float freeFar = 90.f; bool freeStay = false; bool freeArmed = false; uint64_t fightAt = 0; };
Companion g_comp[8];

Companion* findComp(const Entity& p) {
    for (auto& c : g_comp) if (c.ped.valid() && c.ped == p) return &c;
    return nullptr;
}

// (2.0.19) Formations and gait for everyone following the player. FORM <kind> <spacing> <gait> from ViceNet.exe:
// kind 0 loose (the old staggered pair), 1 line (abreast), 2 column (single file behind), 3 wedge (a V behind),
// 4 circle (around you); gait 0 match the player's pace, 1 walk, 2 run, 3 sprint. Follow task: TASK_FOLLOW_OFFSET
// (ped, target, offset, moveBlendRatio, ms, flags; flag bit 0 keeps following after arriving), whose arguments
// VIper's notes document; the old TASK_FOLLOW_TO_OFFSET_OF_ENTITY is the fallback.
constexpr uint64_t N_FOLLOW_OFFSET = 0x1FBF2ED19E1C9F48ull;
int g_formKind = 0, g_formGait = 0; float g_formSpacing = 2.0f;
int compCount() { int n = 0; for (auto& c : g_comp) if (c.ped.valid()) ++n; return n; }
float fatan2(float y, float x) {  // (2.0.34) small atan2 (no libm here), ~0.005 rad error
    if (x == 0.f && y == 0.f) return 0.f;
    float ax = x < 0 ? -x : x, ay = y < 0 ? -y : y;
    float a = (ax > ay ? ay / ax : ax / ay), s2 = a * a;
    float r = ((-0.0464964749f * s2 + 0.15931422f) * s2 - 0.327622764f) * s2 * a + a;
    if (ay > ax) r = 1.57079637f - r;
    if (x < 0) r = 3.14159274f - r;
    if (y < 0) r = -r;
    return r;
}
float fsin(float x) {  // small sin (no libm here): wrap to -pi..pi, Bhaskara approximation
    const float PI = 3.14159265f;
    while (x > PI) x -= 2 * PI;
    while (x < -PI) x += 2 * PI;
    float sg = x < 0 ? -1.f : 1.f; x = x < 0 ? -x : x;
    float q = x * (PI - x);
    return sg * 16.f * q / (5.f * PI * PI - 4.f * q);
}
Vector3 formOffset(int i, int n) {
    Vector3 o; float sp = g_formSpacing;
    float side = (i % 2 == 0) ? 1.f : -1.f, row = float(i / 2 + 1);
    switch (g_formKind) {
    case 1: o.x = side * sp * row; o.y = 0.f; break;                    // line: abreast, right and left
    case 2: o.x = 0.f; o.y = -sp * float(i + 1); break;                 // column: single file behind
    case 3: o.x = side * sp * row; o.y = -sp * row; break;              // wedge: a V behind
    case 4: {                                                           // circle: around, starting behind
        float a = 3.14159265f + 6.2831853f * float(i) / float(n < 1 ? 1 : n);
        o.x = fsin(a) * sp; o.y = fsin(a + 1.5707963f) * sp; break; }
    default: o.x = (i % 2 ? 1.2f : -1.2f); o.y = -1.5f - 0.8f * float(i / 2);
    }
    return o;
}
// the pace to follow at: fixed, or the player's (walking, running, sprinting)
int followGait(const Entity& me) {
    if (g_formGait >= 1 && g_formGait <= 3) return g_formGait;
    float v = ENTITY::GET_ENTITY_SPEED(me);
    return v < 2.2f ? 1 : v < 5.5f ? 2 : 3;
}
void followTask(const Entity& p, const Entity& me, int slot) {
    Vector3 off = formOffset(slot, compCount());
    int gait = followGait(me);
    // (2.0.55) no catch-up teleport any more: a companion more than 25 m behind runs (sprints past 60 m) to you
    float behind = dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), ENTITY::GET_ENTITY_COORDS(me, FALSE));
    if (behind > 60.f) gait = 3; else if (behind > 25.f && gait < 2) gait = 2;
    if (nativeOk(N_FOLLOW_OFFSET)) vh::invoke<void>(N_FOLLOW_OFFSET, p, me, off, float(gait), -1, 1u);
    else TASK::TASK_FOLLOW_TO_OFFSET_OF_ENTITY(p, me, off, float(gait), -1, 0.75f, TRUE, FALSE, FALSE, FALSE, FALSE);
    PED::SET_PED_KEEP_TASK(p, TRUE);
    if (Companion* c = findComp(p)) { c->lastGait = gait; c->lastForm = g_formKind; }
}

// (2.0.34b) the game's ped group is what teleports companions: a group member left far behind is popped
// next to (or into the car of) the leader, and SET_PED_CAN_TELEPORT_TO_GROUP_LEADER evidently doesn't hold in
// this build (re-adding someone to the group every 2 s may reset it too). So a companion is only in your ped
// group while within 45 m; further off they're taken out of it, and ViceNet's own follow and drive tasks bring
// them back on their own feet or wheels. Already a member: not re-added.
constexpr uint64_t N_IS_GROUP_MEMBER = 0xCB98EE6E644FE1C7ull, N_REMOVE_FROM_GROUP = 0x04EB943D128BFF80ull;
// (2.0.55) companions are no longer in your ped group on foot or in their own car - at all. The game's group AI
// was still what teleported them: a member left behind was popped next to you on foot, and a member following you
// in her own car was pulled out of it to run to you (or popped next to you, the car left far behind) the moment you
// got out of yours (Marisol, 16:08-16:11). Taking them out of the group didn't always hold, so a companion who
// isn't sharing a car with you is moved into ViceNet's own group, which has no leader (a ped is in one group at a
// time; a group without a leader does nothing). ViceNet's own follow and drive tasks keep them with you; a
// bodyguard steps into your fights on its own (maintainComps). They're in your group only while you share a car or
// you're getting into theirs (joinGroupNow): to the game, riding with someone outside your group is a carjack.
Entity g_vnGroup;
bool boardingCarOf(const Entity& p);  // (2.0.52) defined with the hop-in code
void leaveGroup(const Entity& p) {
    if (!ENTITY::DOES_ENTITY_EXIST(p)) return;
    if (nativeOk(N_REMOVE_FROM_GROUP)) PED::REMOVE_PED_FROM_GROUP(p);
    // only with the game's own check that the group exists (a loaded save can drop it: made again then)
    if (nativeOk(0xF011E5C26FC8F141ull) && nativeOk(0x060BF4418394F3DDull)) {
        if (g_vnGroup.valid() && !PED::DOES_GROUP_EXIST(g_vnGroup)) g_vnGroup = Entity{};
        if (!g_vnGroup.valid()) g_vnGroup = PED::CREATE_GROUP(0);
        Entity mine = PED::GET_PED_GROUP_INDEX(PLAYER::PLAYER_PED_ID());
        if (g_vnGroup.valid() && g_vnGroup != mine && PED::DOES_GROUP_EXIST(g_vnGroup)) PED::SET_PED_AS_GROUP_MEMBER(p, g_vnGroup);
    }
    if (Companion* c = findComp(p)) { c->inGroup = false; c->groupAt = nowMs(); }
}
void joinGroup(const Entity& p, const Entity& group) {
    (void)group;
    if (!ENTITY::DOES_ENTITY_EXIST(p)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    bool together = veh.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE) &&
                    PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == veh;
    if (together || boardingCarOf(p)) return;  // riding together: joinGroupNow keeps them in your group
    Companion* c = findComp(p);
    // out of your group: at once after sharing a car, otherwise re-asserted every 10 s (cheap; nothing re-tasked)
    if (c && !c->inGroup && c->groupAt && nowMs() - c->groupAt < 10000) return;
    leaveGroup(p);
}

// (2.0.54) an emote (scenario) that was just started is left alone for its length: the conversation package's
// face-turning / stand-still and the companions' follow task re-tasked the ped within a second or two, so the
// emote never showed (the vision check saw them "standing still")
struct EmoteHold { Entity ped; uint64_t until = 0; };
EmoteHold g_emoteHold[16];
void emoteHoldSet(const Entity& p, uint64_t ms) {
    EmoteHold* slot = nullptr;
    for (auto& e : g_emoteHold) if (e.ped == p) slot = &e;
    if (!slot) for (auto& e : g_emoteHold) if (!e.ped.valid() || nowMs() > e.until) { slot = &e; break; }
    if (!slot) slot = &g_emoteHold[0];
    slot->ped = p; slot->until = nowMs() + ms;
}
bool emoting(const Entity& p) {
    for (auto& e : g_emoteHold) if (e.ped == p && nowMs() < e.until) return true;
    return false;
}
void emoteHoldClear(const Entity& p) { for (auto& e : g_emoteHold) if (e.ped == p) e = EmoteHold{}; }
// (2.0.48) a companion you're getting into a car with (or sharing one with) is in your ped group, whatever the
// 4-minute limit above says: to the game, getting into a car a stranger drives is a carjack (they bail out or
// throw you out), while riding with a member of your group is a passenger ride. 2.0.35 took companions out of the
// group beyond 45 m and 2.0.47 held back re-adding them - which turned "get in as the passenger" into a jack.
void joinGroupNow(const Entity& p) {
    Companion* c = findComp(p);
    if (!c || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    Entity group = PED::GET_PED_GROUP_INDEX(me);
    if (!group.valid()) return;
    bool member = nativeOk(N_IS_GROUP_MEMBER) ? PED::IS_PED_GROUP_MEMBER(p, group, FALSE) != FALSE : c->inGroup;
    if (member) return;
    PED::SET_PED_AS_GROUP_MEMBER(p, group);
    PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(p, group, FALSE);
    c->groupAt = nowMs(); c->inGroup = true;
}

// A bodyguard is one of yours: Kerosene's enlist() (MIT) - kept alive, no law role, your relationship group,
// shielded from your side, in your ped group (no teleport-to-leader pop), events blocked, fights to the end.
void makeGuard(const Entity& p, const Entity& me) {
    ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
    // (2.0.6) no "no law role" any more: a bodyguard is part of the law system like your partner, so when you're
    // wanted the police go after them too. They join your partner's relationship group (Lucia's / Jason's) when
    // it's known, else yours.
    uint32_t side = g_partnerRel ? g_partnerRel : PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
    if (side) {
        PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, side);
        PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, side);
        ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, FALSE, side);
    }
    Entity group = PED::GET_PED_GROUP_INDEX(me);
    if (group.valid()) {
        joinGroup(p, group);
    }
    PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
    PED::SET_PED_KEEP_TASK(p, TRUE);
    PED::SET_PED_ACCURACY(p, 60);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, TRUE);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_NO_FLEE_FROM_COMBAT, TRUE);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
    PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FLEE, FALSE);
}

bool addComp(const Entity& p, bool guard) {
    Companion* c = findComp(p);
    if (!c) for (auto& x : g_comp) if (!x.ped.valid()) { c = &x; break; }
    if (!c) return false;
    if (!c->ped.valid()) {
        c->ped = p;
        c->origGroup = PED::GET_PED_RELATIONSHIP_GROUP_HASH(p);
        c->origHome = PED::GET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p);
    }
    c->guard = c->guard || guard;
    return true;
}

void releaseComp(const Entity& p) {
    Companion* c = findComp(p);
    if (!c) return;
    if (ENTITY::DOES_ENTITY_EXIST(p)) {
        PED::REMOVE_PED_FROM_GROUP(p);
        if (c->guard) {
            PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, FALSE);
            PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
            if (c->origGroup) PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, c->origGroup);
            if (c->origHome) PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, c->origHome);
        }
        PED::SET_PED_KEEP_TASK(p, FALSE);
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
        Entity q = p;
        ENTITY::SET_PED_AS_NO_LONGER_NEEDED(reinterpret_cast<Any>(&q));
    }
    *c = Companion{};
}

// Every 2 s: drop the dead and gone, re-assert a guard (game scripts reset peds), keep everyone close,
// and get them into your vehicle.
int freeSeatN(const Entity& veh, int n);
void maintainComps() {
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    int slot = 0;
    for (auto& c : g_comp) {
        if (!c.ped.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) {
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("lost"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
            c = Companion{};
            continue;
        }
        bool inCombat = PED::IS_PED_IN_COMBAT(c.ped, Entity{}) != FALSE;
        bool pedInVeh = PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE) != FALSE;
        // (2.0.54) in an emote, you close by and not in a car: the follow task waits until it's done
        if (emoting(c.ped) && !inCombat && !veh.valid() && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) < 12.f) { ++slot; continue; }
        if (c.freeUntil) {
            // (1.22) off doing something nearby (LocalInteraction): out of the follow loop and out of your ped group
            // (the group AI would pull them straight back) until the time is up, a fight starts, you get in a car
            // or you're far away. Then they rejoin and catch up.
            uint64_t now = nowMs();
            // (2.0.50) GoOver: out of the follow loop until you're 200 m away (your car doesn't end it)
            bool far = dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > c.freeFar;
            // (2.0.53) GoOver: you getting into a car after they went over ends it at once, at any distance (being in
            // one already when they went doesn't: you have to have been on foot since)
            bool gotIn = false;
            if (c.freeStay) {
                if (!veh.valid()) c.freeArmed = true;
                else if (c.freeArmed) gotIn = true;
            }
            if (now < c.freeUntil && !inCombat && (c.freeStay || !veh.valid()) && !far && !gotIn) { ++slot; continue; }
            c.freeUntil = 0; c.freeFar = 90.f; c.freeStay = false; c.freeArmed = false;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(c.ped, group); }
            if (!inCombat && !veh.valid()) { TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE); followTask(c.ped, me, slot); }
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("detour_end"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
        }
        if (c.busyUntil) {
            // (1.26) ViceNet_BusyPackage: another action has them (a car they got into, a seat, an errand nearby...).
            // They're free within the leash (100 m by default): no pulling them back to your side, no dragging them
            // out of a car. Back to following when it's over, a fight starts, or you're further than the leash.
            uint64_t now = nowMs();
            bool far = dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > c.leash;
            if (now < c.busyUntil && !(inCombat && c.guard) && !far) {
                // (2.0.52) busy (following you in their own car, a ride...): out of your ped group unless you share a
                // car with them or you're getting into theirs. In the group, the game's group AI pulled a companion
                // who was following you in her car out of it to run over and sit in yours (Marisol, 15:06-15:12)
                joinGroup(c.ped, Entity{});  // (2.0.55) out of your group unless you share a car (leaveGroup)
                ++slot; continue;
            }
            c.busyUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(c.ped, group); }
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("busy_end"); o.key("id"); o.id(c.ped); o.kb("far", far); o.ch('}');
            sendLine();
        }
        if (c.outUntil) {
            // (1.25) stepped out of your car (StepOutOfCar): they stand next to it, out of your ped group (the group
            // AI would put them straight back in), until the time is up, you get out, a fight starts, or you drive
            // off (then they get back in / catch up as usual).
            uint64_t now = nowMs();
            bool drove = veh.valid() && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 25.f;
            if (now < c.outUntil && !inCombat && veh.valid() && !drove) {
                if (!pedInVeh && now >= c.nextHold) {
                    TASK::TASK_STAND_STILL(c.ped, 10000);
                    PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                    c.nextHold = now + 8000;
                }
                ++slot;
                continue;
            }
            c.outUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(c.ped, group); }
            TASK::CLEAR_PED_TASKS(c.ped, FALSE, FALSE);
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("step_out_end"); o.key("id"); o.id(c.ped); o.ch('}');
            sendLine();
        }
        if (c.waiting) {
            // (1.19) told to wait: they stay where they are (still yours: a bodyguard still fights if it comes to them)
            uint64_t now = nowMs();
            if (!inCombat && !pedInVeh && now >= c.nextHold) {
                TASK::TASK_STAND_STILL(c.ped, 20000);
                PED::SET_PED_KEEP_TASK(c.ped, TRUE);
                c.nextHold = now + 8000;
            }
            ++slot;
            continue;
        }
        if (c.guard) makeGuard(c.ped, me);
        else { Entity group = PED::GET_PED_GROUP_INDEX(me); joinGroup(c.ped, group); }
        // (2.0.55) out of your ped group a bodyguard doesn't get the group's "defend the leader" reflex any more:
        // you in a fight, them close and not fighting yet - they take on whoever's hostile around you (tried
        // again every 8 s while it lasts; the follow below waits meanwhile)
        if (c.guard && !inCombat && !pedInVeh && PED::IS_PED_IN_COMBAT(me, Entity{}) && nativeOk(N_HATED_TARGETS) &&
            dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) < 60.f) {
            uint64_t now = nowMs();
            if (now >= c.fightAt) {
                c.fightAt = now + 8000;
                TASK::TASK_COMBAT_HATED_TARGETS(c.ped, mc, 60.f, 0, 0, 0, 0, 0.f);
            }
            ++slot; continue;
        }
        if (veh.valid() && pedInVeh && PED::GET_VEHICLE_PED_IS_USING(c.ped, FALSE) == veh) joinGroupNow(c.ped);  // (2.0.48) in your car
        if (veh.valid() && !pedInVeh && !inCombat) {
            // (2.0.15) a free passenger seat only: never a seat someone (you) is in, so nobody gets dragged out
            int seat = freeSeatN(veh, slot);
            if (seat >= 0 && nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(c.ped, veh, -1, seat, 2.0f, 1);
        } else if (!veh.valid() && !inCombat && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 6.f) {
            if (pedInVeh) TASK::TASK_LEAVE_ANY_VEHICLE(c.ped, 0, 0);
            else followTask(c.ped, me, slot);
        } else if (!veh.valid() && !inCombat && !pedInVeh && (c.lastForm != g_formKind || c.lastGait != followGait(me))) {
            followTask(c.ped, me, slot);  // (2.0.19) a new formation, or the player changed pace
        }
        ++slot;
    }
}

// ---------------------------------------------------------------- vanilla speech (logged, then muted)
struct SpeechTrack { Entity ped; bool on = false; uint32_t seen = 0; };
SpeechTrack g_track[48];
uint32_t g_frame;

void trackSpeech(const Entity& p, bool isPlayer) {
    bool on = AUDIO::IS_AMBIENT_SPEECH_PLAYING(p) != FALSE;
    SpeechTrack* t = nullptr;
    for (auto& x : g_track) if (x.ped.valid() && x.ped == p) { t = &x; break; }
    if (!t) {
        if (!on) return;
        for (auto& x : g_track) if (!x.ped.valid() || g_frame - x.seen > 600) { t = &x; *t = SpeechTrack{p, false, g_frame}; break; }
        if (!t) return;
    }
    t->seen = g_frame;
    if (on && !t->on) {
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("vspeech"); o.key("id"); o.id(p);
        o.ki("h", nativeOk(N_LAST_SPEECH) ? int64_t(uint32_t(AUDIO::_GET_LAST_PLAYED_SPEECH_FOR_PED(p))) : 0);
        o.kb("player", isPlayer); o.ch('}');
        sendLine();
    } else if (!on && t->on) {
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("vspeechend"); o.key("id"); o.id(p); o.ch('}');
        sendLine();
    }
    t->on = on;
}

// Speakers' positions and the camera, 25 times a second while ViceNet is voicing someone, so the companion can
// pan and fade the voice as the NPC and the camera move (the full snapshot only comes 4 times a second).
void sendSpeakerPos() {
    bool any = false;
    for (auto& sp : g_speaking) if (sp.valid()) { any = true; break; }
    if (!any) return;
    Vector3 cc = CAM::GET_FINAL_RENDERED_CAM_COORD();
    Vector3 cr = CAM::GET_FINAL_RENDERED_CAM_ROT(2);
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("spos"); o.ki("ms", int64_t(nowMs()));
    o.key("cam"); o.ch('{'); o.kf("x", cc.x); o.kf("y", cc.y); o.kf("z", cc.z); o.kf("rz", cr.z * RAD2DEG); o.kf("rx", cr.x * RAD2DEG); o.ch('}');
    {   // the player too: the camera looks at them, which gives where the camera faces whatever units the rotation uses
        Vector3 pp = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE);
        o.key("pl"); o.ch('{'); o.kf("x", pp.x); o.kf("y", pp.y); o.kf("z", pp.z); o.ch('}');
    }
    o.key("p"); o.ch('[');
    bool first = true;
    for (auto& sp : g_speaking) {
        if (!sp.valid() || !ENTITY::DOES_ENTITY_EXIST(sp)) continue;
        Vector3 c = ENTITY::GET_ENTITY_COORDS(sp, FALSE);
        if (!first) o.ch(',');
        first = false;
        o.ch('{'); o.key("id"); o.id(sp); o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z + 0.6f); o.ch('}');
    }
    o.ch(']'); o.ch('}');
    sendLine();
}

bool g_sneaking;

// Standing close isn't a provocation (1.13): ambient peds right next to an unarmed, non-aiming player don't react
// to the game's own "you're in my space" events (that's what turned them hostile); whether they get hostile is
// up to them in the conversation (AttackPlayer). Released once the player steps away or draws a weapon.
bool g_calmNear = true;
Entity g_calmed[16];
void calmNear(const Entity& me, const Vector3& pc) {
    if (!nativeOk(N_BLOCK_EVENTS)) return;
    bool armed = WEAPON::IS_PED_ARMED(me, 7) || PLAYER::IS_PLAYER_FREE_AIMING(PLAYER::GET_PLAYER_INDEX());
    for (auto& e : g_calmed) {
        if (!e.valid()) continue;
        bool keep = g_calmNear && !armed && ENTITY::DOES_ENTITY_EXIST(e) && !PED::IS_PED_DEAD_OR_DYING(e, TRUE) &&
                    dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), pc) < (isOurs(e) ? 8.f : 6.f) && !PED::IS_PED_IN_COMBAT(e, Entity{});
        if (!keep) { if (ENTITY::DOES_ENTITY_EXIST(e) && !isOurs(e) && !findComp(e)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(e, FALSE); e = Entity{}; }
    }
    if (!g_calmNear || armed) return;
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        // (1.28) ViceNet's own people (persistent NPCs it brought back, visitors) are calmed too, from a bit further:
        // a visitor standing next to you used to take your closeness as a provocation and turn on you
        if (g_pedProt[i] || findComp(p) || PED::IS_PED_IN_COMBAT(p, Entity{})) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), pc) > (isOurs(p) ? 4.5f : 2.8f)) continue;
        bool have = false;
        for (auto& e : g_calmed) if (e == p) have = true;
        if (have) continue;
        for (auto& e : g_calmed) if (!e.valid()) { e = p; PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE); break; }
    }
}
bool g_lipsync = true;  // LIPSYNC 0|1 from the companion
uint64_t g_lipNext;
int g_lipN;

// ---------------------------------------------------------------- 1.16: senses (plan phases 1-2)
// What people are doing, driving and carrying; where they stand; who walks with whom; what the player looks at.
// Every native here goes through nativeOk: one that faults is switched off for good (natfault).
constexpr uint64_t N_PED_SWIM = 0xED6A4B3D621CD89Cull, N_PED_UNDERWATER = 0xAC66D0CB3FDB7965ull,
                   N_PED_CLIMB = 0xB74019DCAC1734B0ull, N_PED_LADDER = 0x4972AD4AA69BCBDBull,
                   N_PED_FALLING = 0x0E3B205C046D5EFDull, N_PED_JUMPING = 0xFF5F4068312543A6ull,
                   N_PED_GETIN = 0xA8DDB87144F9D4D4ull, N_PED_JUMPOUT = 0xDFBB49C9BCC22001ull,
                   N_PED_BOAT = 0xF73BB8B4588F1292ull, N_PED_SPRINT = 0xD3F03E97A81BA832ull,
                   N_PED_RUN = 0xE890D75D3AD79003ull, N_PED_WALK = 0xD464F8E521B3E7B4ull,
                   N_PED_STOPPED = 0x0B475DEBACF6BB09ull, N_PED_AIMING = 0x4A3021953243129Dull,
                   N_PED_MELEE = 0xE152AEA6B1DF64D3ull, N_PED_STUNNED = 0x4BEC7117B045331Cull,
                   N_PED_GROUP = 0x4B18598A0E9D1ECCull, N_SAME_BUDDY = 0xAB7822DC01A10F2Dull,
                   N_POINT_ON_ROAD = 0x03AC94F6EDA40B54ull, N_CLOSEST_NODE = 0x34DBCCABDC3002B3ull,
                   N_IN_WATER = 0x53BB98DC221A3EDAull,
                   N_VEH_CLASS = 0xB9A1D69F41F0839Eull, N_VEH_PAX = 0x8832864DA60C0E9Aull,
                   N_VEH_ENGINE_ON = 0xD33613CFE552CF8Aull, N_VEH_SIREN = 0x2BD8340A7E0612F6ull,
                   N_VEH_PCT_HP = 0x1721E2C44D50D142ull, N_VEH_PARKED = 0x37092468DD860B52ull,
                   N_VEH_AT_LIGHTS = 0xA6F8F9EADD35F464ull, N_VEH_LOCK = 0xB0DB962C379802EBull,
                   N_RADIO_HASH = 0x0329D4DB2FC4C2D5ull, N_ANY_SPEECH = 0xA05C61368D6F8DCAull,
                   N_LOS_PROBE = 0xC22B06F181160A27ull, N_SHAPE_RESULT = 0xAEF704E212175383ull,
                   N_ENTITY_TYPE = 0x5B994B1F68096953ull;

// sin/cos without a C runtime (for the camera's look direction)
float vnSin(float x) {
    const float PI = 3.14159265f, TWO = 6.2831853f;
    while (x > PI) x -= TWO;
    while (x < -PI) x += TWO;
    float x2 = x * x;
    return x * (1.f - x2 / 6.f * (1.f - x2 / 20.f * (1.f - x2 / 42.f * (1.f - x2 / 72.f))));
}
float vnCos(float x) { return vnSin(x + 1.5707963f); }

bool pedIs(uint64_t n, const Entity& p) { return nativeOk(n) && vh::invoke<bool>(n, p); }

// movement: the first that applies
const char* moveState(const Entity& p, bool inVeh) {
    if (inVeh) return pedIs(N_PED_BOAT, p) ? "boat" : nullptr;
    if (pedIs(N_PED_UNDERWATER, p)) return "underwater";
    if (pedIs(N_PED_SWIM, p)) return "swim";
    if (pedIs(N_PED_LADDER, p)) return "ladder";
    if (pedIs(N_PED_CLIMB, p)) return "climb";
    if (pedIs(N_PED_FALLING, p)) return "fall";
    if (pedIs(N_PED_JUMPING, p)) return "jump";
    if (pedIs(N_PED_SPRINT, p)) return "sprint";
    if (pedIs(N_PED_RUN, p)) return "run";
    if (pedIs(N_PED_WALK, p)) return "walk";
    if (ENTITY::GET_ENTITY_SPEED(p) < 0.2f) return "still";  // IS_PED_STOPPED crashes the game (1.16.3)
    return nullptr;
}

// footing: on the road, on the sidewalk (off the road but within 7 m of a road node), or away from roads
const char* footing(const Vector3& c) {
    if (nativeOk(N_POINT_ON_ROAD) && vh::invoke<bool>(N_POINT_ON_ROAD, v3(c.x, c.y, c.z))) return "road";
    if (!nativeOk(N_CLOSEST_NODE)) return nullptr;
    alignas(16) float np[4] = {0, 0, 0, 0}, hd[4] = {0, 0, 0, 0};
    if (!vh::invoke<bool>(N_CLOSEST_NODE, v3(c.x, c.y, c.z), reinterpret_cast<Any>(np), reinterpret_cast<Any>(hd), 1)) return nullptr;
    float dx = np[0] - c.x, dy = np[1] - c.y;
    if (np[0] == 0 && np[1] == 0) return nullptr;
    return dx * dx + dy * dy < 49.f ? "sidewalk" : "offroad";
}

uint32_t pedWeapon(const Entity& p) {
    if (!nativeOk(N_CUR_WEAPON)) return 0;
    alignas(16) uint64_t hb[2] = {0, 0};
    vh::invoke<bool>(N_CUR_WEAPON, p, reinterpret_cast<Any>(hb), 0, FALSE);
    return uint32_t(hb[0]);
}

uint32_t g_rota;  // which quarter of the peds gets the slow reads (footing) this snapshot

// The extra fields for one ped (inside its JSON object).
void pedSenses(Out& o, const Entity& p, const Vector3& c, float d, bool inVeh, bool armed, int i) {
    if (d > 60.f) return;
    if (const char* mv = moveState(p, inVeh)) { o.key("mv"); o.str(mv); }
    if (d < 40.f) {
        if (!inVeh && pedIs(N_PED_AIMING, p)) o.kb("aimg", true);
        if (pedIs(N_PED_MELEE, p)) o.kb("mel", true);
        if (pedIs(N_PED_STUNNED, p)) o.kb("stun", true);
        if (armed) { uint32_t w = pedWeapon(p); if (w) o.ki("wpn", int64_t(w)); }
        if (!inVeh && pedIs(N_IN_WATER, p)) o.kb("wat", true);
        if (!inVeh && d < 35.f && (uint32_t(i) & 3) == (g_rota & 3)) {
            if (const char* f = footing(c)) { o.key("foot"); o.str(f); }
        }
        if (nativeOk(N_PED_GROUP)) {
            Entity g = vh::invoke<Entity>(N_PED_GROUP, p);
            if (g.valid()) { o.key("gix"); o.ch('"'); o.hex(g.a, 16); o.hex(g.b, 16); o.ch('"'); }
        }
    }
}

// pairs of people within 4 m of each other that the game put in one buddy group (couples, friends)
void buddyPairs(Out& o, const Vector3& pc) {
    if (!nativeOk(N_SAME_BUDDY)) return;
    o.key("buddies"); o.ch('[');
    int calls = 0, n = 0;
    for (int i = 0; i < g_pedCount && calls < 24; ++i) {
        Vector3 a = ENTITY::GET_ENTITY_COORDS(g_peds[i], FALSE);
        if (dist3(a, pc) > 35.f) continue;
        for (int j = i + 1; j < g_pedCount && calls < 24; ++j) {
            Vector3 b = ENTITY::GET_ENTITY_COORDS(g_peds[j], FALSE);
            if (dist3(a, b) > 4.f) continue;
            ++calls;
            if (vh::invoke<bool>(N_SAME_BUDDY, g_peds[i], g_peds[j])) {
                if (n++) o.ch(',');
                o.ch('['); o.id(g_peds[i]); o.ch(','); o.id(g_peds[j]); o.ch(']');
            }
        }
    }
    o.ch(']');
}

// one vehicle's state (inside its JSON object)
void vehSenses(Out& o, const Entity& v) {
    if (nativeOk(N_VEH_CLASS)) o.ki("cls", vh::invoke<int>(N_VEH_CLASS, v));
    if (nativeOk(N_VEH_PAX)) o.ki("pax", vh::invoke<int>(N_VEH_PAX, v, TRUE, FALSE));
    if (nativeOk(N_VEH_ENGINE_ON)) o.kb("eng", vh::invoke<bool>(N_VEH_ENGINE_ON, v));
    if (nativeOk(N_VEH_SIREN) && vh::invoke<bool>(N_VEH_SIREN, v)) o.kb("siren", true);
    if (nativeOk(N_VEH_PCT_HP)) o.kf("hp", vh::invoke<float>(N_VEH_PCT_HP, v));
    if (nativeOk(N_VEH_PARKED) && vh::invoke<bool>(N_VEH_PARKED, v)) o.kb("park", true);
    if (nativeOk(N_VEH_AT_LIGHTS) && vh::invoke<bool>(N_VEH_AT_LIGHTS, v)) o.kb("lights", true);
    if (nativeOk(N_VEH_LOCK)) o.ki("lock", vh::invoke<int>(N_VEH_LOCK, v));
}

// What the player looks at: a line-of-sight probe from the camera, 30 m out, read a tick later.
int g_probe;            // shape test handle, 0 = none pending
uint64_t g_probeAt;
Entity g_lookEnt; Vector3 g_lookPos; int g_lookType; bool g_lookHit;
void lookProbe(const Entity& me) {
    if (!nativeOk(N_LOS_PROBE) || !nativeOk(N_SHAPE_RESULT)) return;
    uint64_t now = nowMs();
    if (g_probe) {
        alignas(16) uint64_t hit[2] = {0, 0}, endc[2] = {0, 0}, norm[2] = {0, 0};
        alignas(16) Entity ent;
        int st = vh::invoke<int>(N_SHAPE_RESULT, g_probe, reinterpret_cast<Any>(hit), reinterpret_cast<Any>(endc), reinterpret_cast<Any>(norm), reinterpret_cast<Any>(&ent));
        if (st == 1 && now - g_probeAt < 1000) return;  // not ready yet
        g_probe = 0;
        g_lookHit = (hit[0] & 0xFF) != 0;
        memcpy(&g_lookPos, endc, 12);
        g_lookEnt = ent;
        g_lookType = (g_lookHit && ent.valid() && nativeOk(N_ENTITY_TYPE)) ? vh::invoke<int>(N_ENTITY_TYPE, ent) : 0;
        return;
    }
    if (now - g_probeAt < 250) return;
    Vector3 cc = CAM::GET_FINAL_RENDERED_CAM_COORD();
    Vector3 cr = CAM::GET_FINAL_RENDERED_CAM_ROT(2);  // radians
    float cp = vnCos(cr.x);
    Vector3 to; to.x = cc.x - vnSin(cr.z) * cp * 30.f; to.y = cc.y + vnCos(cr.z) * cp * 30.f; to.z = cc.z + vnSin(cr.x) * 30.f;
    g_probe = vh::invoke<int>(N_LOS_PROBE, v3(cc.x, cc.y, cc.z), v3(to.x, to.y, to.z), 31, me, 7);
    g_probeAt = now;
}
void lookOut(Out& o, const Vector3& pc) {
    if (!g_lookHit) return;
    o.key("look"); o.ch('{');
    o.ki("t", g_lookType);
    if (g_lookEnt.valid()) {
        o.key("id"); o.id(g_lookEnt);
        if (nativeOk(N_ENTITY_MODEL) && ENTITY::DOES_ENTITY_EXIST(g_lookEnt)) { o.key("mk"); o.ch('"'); o.hex(modelKey(g_lookEnt), 16); o.ch('"'); }
    }
    o.kf("x", g_lookPos.x); o.kf("y", g_lookPos.y); o.kf("z", g_lookPos.z); o.kf("d", dist3(g_lookPos, pc));
    o.ch('}');
}

// ---------------------------------------------------------------- 1.16: the game's own UI (plan phase 5, route A)
// World interaction prompts ("TALK" on the person you face), the game's list menu for ViceNet's F3 menu, and map
// blips. VISE's own natives (VISE::_SET_TEXT_LABEL, _SET_INTERACTION_PROMPT_TEXT) are found by name.
constexpr uint64_t N_REG_INTERACTION = 0x80354D9FD1E3C19Full, N_GRANT_INTERACTION = 0x1E2183CFA8476A5Bull,
                   N_INTERACTION_DONE = 0xBBCAC00C33D6CC3Cull, N_UNREG_INTERACTION = 0x00F6E2618E1D85F7ull,
                   N_INTERACTION_VALID = 0xBF3072E0CFFAE89Eull,  // "PLAYER::IS_PLAYER_CONTROL_ON" in the name table
                   N_LIST_CLEAR = 0x868B9264EC2C9BAAull, N_LOC_TEXT = 0x2383CE86E9D52467ull,
                   N_LIST_INSERT = 0x3D12B03B73A11760ull, N_LIST_OPEN = 0x99E3B31A96BBCDB7ull,
                   N_LIST_HIGHLIGHT = 0x2C6E0E183E98C78Full, N_LIST_CLOSE = 0x147BAA06E0592E15ull,
                   N_CONTROL_JUST = 0xE224B6D0A7FBE8EFull, N_BLIP_ADD_COORDS = 0x09692FFDAAB262ACull,
                   N_BLIP_REMOVE = 0xB8555AB50D3C3625ull;
const vise_host_api_v1* g_host;
uint64_t g_nSetLabel, g_nClearLabel, g_nPromptText;  // VISE:: natives, by name
bool g_namesLooked;
uint64_t resolveName(const char* name) {
    if (!g_host || !g_host->resolve_native_name) return 0;
    uint64_t h = 0;
    if (g_host->resolve_native_name(g_host->ctx, vise_str_view_t{name, slen(name)}, &h) != VISE_OK) return 0;
    return h;
}
void lookNames() {
    if (g_namesLooked) return;
    g_namesLooked = true;
    g_nSetLabel = resolveName("VISE::_SET_TEXT_LABEL");
    g_nClearLabel = resolveName("VISE::_CLEAR_TEXT_LABEL");
    g_nPromptText = resolveName("VISE::_SET_INTERACTION_PROMPT_TEXT");
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"ui\",\"labels\":"); o.raw(g_nSetLabel ? "true" : "false");
    o.raw(",\"prompt_text\":"); o.raw(g_nPromptText ? "true" : "false"); o.raw("}");
    sendLine();
}

// the talk prompt: at most one, on one ped
int g_prompt; Entity g_promptOn; char g_promptText[64];
void promptClear() {
    if (g_prompt && nativeOk(N_UNREG_INTERACTION)) {
        if (!nativeOk(N_INTERACTION_VALID) || vh::invoke<bool>(N_INTERACTION_VALID, g_prompt)) vh::invoke<void>(N_UNREG_INTERACTION, g_prompt);
    }
    g_prompt = 0; g_promptOn = Entity{}; g_promptText[0] = 0;
}
bool g_keyDown[256];
uint64_t g_promptHoldUntil, g_ePressAt; bool g_eWas, g_doneSinceE;
void promptSet(const Entity& p, const char* text) {
    if (!p.valid() || !*text) { promptClear(); return; }
    if (nowMs() < g_promptHoldUntil) { promptClear(); return; }  // the game's own prompt needed the slot
    if (g_prompt && p == g_promptOn && seq(text, g_promptText)) return;
    promptClear();
    if (!nativeOk(N_REG_INTERACTION) || !nativeOk(N_GRANT_INTERACTION) || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    int id = vh::invoke<int>(N_REG_INTERACTION, int32_t(0x86466347u), v3(0, 0, 0), p, v3(0, 0, 0), FALSE, FALSE, 0, FALSE);
    if (!id) return;
    if (g_nPromptText) {
        char buf[64]; scpy(buf, text, sizeof(buf));
        vh::invoke<void>(g_nPromptText, id, reinterpret_cast<Any>(buf));
    }
    vh::invoke<void>(N_GRANT_INTERACTION, id);
    g_prompt = id; g_promptOn = p; scpy(g_promptText, text, sizeof(g_promptText));
}
bool g_promptWas, g_fWas;
uint64_t g_prompt2FiredAt;  // (2.0.26) the PERSIST / MANAGE interaction fired: that press wasn't for TALK
uint64_t g_promptFiredAt, g_fPressAt;
extern volatile bool g_nearOurCar;
uint64_t g_captureOffAt; bool g_captureWas;
void promptPoll() {
    if (!g_prompt || !nativeOk(N_INTERACTION_DONE)) return;
    bool now = vh::invoke<bool>(N_INTERACTION_DONE, g_prompt);
    // (2.0.21) While the text box has the keyboard, and for a moment after it closes, the E and F typed into a
    // message (or the Enter that sent it) are not a talk press: the box used to open again right after sending.
    if (g_captureWas && !g_capture) g_captureOffAt = nowMs();
    g_captureWas = g_capture;
    if (g_capture || nowMs() - g_captureOffAt < 900) {
        g_ePressAt = 0; g_fPressAt = 0; g_eWas = g_keyDown[0x45]; g_fWas = g_keyDown[0x46];
        if (now) {  // used up by typing: re-arm quietly
            Entity e = g_promptOn; char t[64]; scpy(t, g_promptText, sizeof(t));
            promptClear();
            promptSet(e, t);
        }
        g_promptWas = false;
        return;
    }
    // (1.18) E pressed with our TALK prompt up but it didn't fire: the game used the press for its own
    // interaction (an elevator, a door, a counter). Step aside for 20 s.
    bool e = g_keyDown[0x45];
    if (e && !g_eWas) { g_ePressAt = nowMs(); g_doneSinceE = false; }
    g_eWas = e;
    if (now) g_doneSinceE = true;
    if (g_ePressAt && nowMs() - g_ePressAt > 450) {
        if (!g_doneSinceE && nowMs() - g_prompt2FiredAt > 1000) {
            promptClear();
            g_promptHoldUntil = nowMs() + 20000;
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"prompt_yield\"}");
            sendLine();
            g_ePressAt = 0;
            return;
        }
        g_ePressAt = 0;
    }
    if (now && !g_promptWas) {
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("prompt"); o.key("id"); o.id(g_promptOn); o.ch('}');
        sendLine();
        g_promptFiredAt = nowMs();
        // (2.0.9) re-arm right away: the game can leave a used interaction "done" until it's registered again,
        // and then the next press did nothing (talk needed two presses). A fresh one is ready for the next press.
        Entity e = g_promptOn; char t[64]; scpy(t, g_promptText, sizeof(t));
        promptClear();
        promptSet(e, t);
        g_promptWas = false;
        return;
    }
    // (2.0.9) F pressed with the TALK prompt up but the game's interaction didn't register it (it can miss a
    // press while it's still settling a just-registered prompt): count it as the talk press after 350 ms, once.
    bool f = g_keyDown[0x46];
    if (f && !g_fWas) g_fPressAt = nowMs();  // (2.0.49) next to their car too: F is talk, never get-in
    g_fWas = f;
    if (g_fPressAt && nowMs() - g_fPressAt > 350) {
        if (!now && nowMs() - g_promptFiredAt > 1200 && nowMs() - g_prompt2FiredAt > 1000 && ENTITY::DOES_ENTITY_EXIST(g_promptOn)) {
            Out& o = g_out; o.reset();
            o.ch('{'); o.key("t"); o.str("prompt"); o.key("id"); o.id(g_promptOn); o.ch('}');
            sendLine();
            g_promptFiredAt = nowMs();
        }
        g_fPressAt = 0;
    }
    g_promptWas = now;
    if (!ENTITY::DOES_ENTITY_EXIST(g_promptOn)) promptClear();
}

// (2.0.26) A second interaction on the same person: PERSIST (not persistent yet) or MANAGE (the companion,
// wait/follow and contact options). The game lists it beside TALK in the person's interaction menu.
int g_prompt2; Entity g_prompt2On; char g_prompt2Text[64]; bool g_prompt2Was;
void prompt2Clear() {
    if (g_prompt2 && nativeOk(N_UNREG_INTERACTION)) {
        if (!nativeOk(N_INTERACTION_VALID) || vh::invoke<bool>(N_INTERACTION_VALID, g_prompt2)) vh::invoke<void>(N_UNREG_INTERACTION, g_prompt2);
    }
    g_prompt2 = 0; g_prompt2On = Entity{}; g_prompt2Text[0] = 0; g_prompt2Was = false;
}
void prompt2Set(const Entity& p, const char* text) {
    if (!p.valid() || !*text) { prompt2Clear(); return; }
    if (nowMs() < g_promptHoldUntil) { prompt2Clear(); return; }  // the game's own prompt needed the slot
    if (g_prompt2 && p == g_prompt2On && seq(text, g_prompt2Text)) return;
    prompt2Clear();
    if (!nativeOk(N_REG_INTERACTION) || !nativeOk(N_GRANT_INTERACTION) || !ENTITY::DOES_ENTITY_EXIST(p)) return;
    int id = vh::invoke<int>(N_REG_INTERACTION, int32_t(0x86466347u), v3(0, 0, 0), p, v3(0, 0, 0), FALSE, FALSE, 0, FALSE);
    if (!id) return;
    if (g_nPromptText) { char buf[64]; scpy(buf, text, sizeof(buf)); vh::invoke<void>(g_nPromptText, id, reinterpret_cast<Any>(buf)); }
    vh::invoke<void>(N_GRANT_INTERACTION, id);
    g_prompt2 = id; g_prompt2On = p; scpy(g_prompt2Text, text, sizeof(g_prompt2Text));
}
void prompt2Poll() {
    if (!g_prompt2 || !nativeOk(N_INTERACTION_DONE)) return;
    bool now = vh::invoke<bool>(N_INTERACTION_DONE, g_prompt2);
    if (now && !g_prompt2Was) {
        g_prompt2FiredAt = nowMs();
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("prompt2"); o.key("id"); o.id(g_prompt2On); o.key("text"); o.str(g_prompt2Text); o.ch('}');
        sendLine();
        Entity e = g_prompt2On; char t[64]; scpy(t, g_prompt2Text, sizeof(t));
        prompt2Clear();
        prompt2Set(e, t);  // re-armed for the next press
        return;
    }
    g_prompt2Was = now;
    if (!ENTITY::DOES_ENTITY_EXIST(g_prompt2On)) prompt2Clear();
}

// The game's list menu. Rows of ViceNet's words borrow labels the game rarely shows.
const char* const g_labelPool[12] = {"INTERACT_DEFUSE", "INTERACT_THREATEN", "INTERACT_INTIMIDATE", "INTERACT_LOOT",
    "INTERACT_ROB", "INTERACT_INSPECT", "INTERACT_SEARCH", "INTERACT_SELL", "INTERACT_GIVE", "INTERACT_HELP",
    "INTERACT_BUY", "INTERACT_DRINK"};
bool g_lmOpen; int g_lmRows, g_lmHi; uint32_t g_lmSig; uint64_t g_lmQuietAt;
void lmenuLabels(bool clear) {
    if (!g_nClearLabel) return;
    for (int i = 0; i < 12; ++i) vh::invoke<bool>(g_nClearLabel, joaat(g_labelPool[i]));
    (void)clear;
}
void lmenuClose() {
    if (!g_lmOpen) return;
    if (nativeOk(N_LIST_CLOSE)) vh::invoke<void>(N_LIST_CLOSE);
    lmenuLabels(true);
    g_lmOpen = false; g_lmSig = 0;
}
// rows: up to 12, separated by \x1f
void lmenuShow(char* rows, int hi) {
    if (!g_nSetLabel || !nativeOk(N_LIST_CLEAR) || !nativeOk(N_LOC_TEXT) || !nativeOk(N_LIST_INSERT) || !nativeOk(N_LIST_OPEN)) return;
    uint32_t sig = joaat(rows);
    if (g_lmOpen && sig == g_lmSig) {  // same rows: only the highlight, and never on the tick of a press
        if (hi != g_lmHi && nowMs() > g_lmQuietAt && nativeOk(N_LIST_HIGHLIGHT)) { vh::invoke<void>(N_LIST_HIGHLIGHT, hi); g_lmHi = hi; }
        return;
    }
    vh::invoke<void>(N_LIST_CLEAR);
    int n = 0;
    char* s = rows;
    while (*s && n < 12) {
        char* e = s; while (*e && *e != '\x1f') ++e;
        char save = *e; *e = 0;
        uint32_t lab = joaat(g_labelPool[n]);
        vh::invoke<bool>(g_nSetLabel, lab, reinterpret_cast<Any>(s));
        uint64_t txt = vh::invoke<uint64_t>(N_LOC_TEXT, 0, lab, uint64_t(0));
        vh::invoke<void>(N_LIST_INSERT, txt, TRUE, TRUE, TRUE, -1);
        ++n;
        *e = save; s = *e ? e + 1 : e;
    }
    if (!n) { lmenuClose(); return; }
    if (nativeOk(N_LIST_HIGHLIGHT)) vh::invoke<void>(N_LIST_HIGHLIGHT, hi);
    vh::invoke<void>(N_LIST_OPEN, v3(0, 0, 0), 0.f, 0);
    g_lmOpen = true; g_lmRows = n; g_lmHi = hi; g_lmSig = sig; g_lmQuietAt = nowMs() + 300;
}
// the pad while the list is open: up/down/accept/back go to ViceNet as keys (the game moves its own highlight)
void lmenuPoll() {
    if (!g_lmOpen || !nativeOk(N_CONTROL_JUST)) return;
    static uint32_t up, down, ok, back;
    if (!up) { up = joaat("INPUT_GAME_MENU_UP"); down = joaat("INPUT_GAME_MENU_DOWN"); ok = joaat("INPUT_GAME_MENU_ACCEPT"); back = joaat("INPUT_GAME_MENU_CANCEL"); }
    const char* k = nullptr;
    if (vh::invoke<bool>(N_CONTROL_JUST, 0, up)) { k = "up"; g_lmHi = g_lmHi > 0 ? g_lmHi - 1 : g_lmRows - 1; }
    else if (vh::invoke<bool>(N_CONTROL_JUST, 0, down)) { k = "down"; g_lmHi = g_lmHi + 1 < g_lmRows ? g_lmHi + 1 : 0; }
    else if (vh::invoke<bool>(N_CONTROL_JUST, 0, ok)) k = "accept";
    else if (vh::invoke<bool>(N_CONTROL_JUST, 0, back)) k = "back";
    if (!k) return;
    g_lmQuietAt = nowMs() + 400;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("lkey"); o.key("k"); o.str(k); o.ki("hi", g_lmHi); o.ch('}');
    sendLine();
}

// Game decorators on entities (plan phase 3, an experiment): can a plugin register one this late and read it
// back? Tried once on the first ped; the answer goes to ViceNet.exe ({"t":"decor","ok":...}).
constexpr uint64_t N_DECOR_REGISTER = 0xB1C3C94CF4DAC29Bull, N_DECOR_SET_INT = 0xAD59F6F01770B280ull,
                   N_DECOR_GET_INT = 0x889D0264BB249D8Dull, N_DECOR_EXIST_ON = 0xCB9B2320262E3240ull;
bool g_decorTried;
void decorTest() {
    if (g_decorTried || g_pedCount == 0) return;
    g_decorTried = true;
    static char nm[] = "vicenet_id";
    bool ok = false;
    if (nativeOk(N_DECOR_REGISTER) && nativeOk(N_DECOR_SET_INT) && nativeOk(N_DECOR_GET_INT)) {
        vh::invoke<void>(N_DECOR_REGISTER, reinterpret_cast<Any>(nm), 3);
        Entity p = g_peds[0];
        vh::invoke<bool>(N_DECOR_SET_INT, p, reinterpret_cast<Any>(nm), 4242);
        ok = vh::invoke<int>(N_DECOR_GET_INT, p, reinterpret_cast<Any>(nm)) == 4242;
    }
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"decor\",\"ok\":"); o.raw(ok ? "true" : "false"); o.raw("}");
    sendLine();
}

// map blips: ViceNet's own, by slot (0-15)
bool blipName(int id, const char* text);  // (2.0.21) further down: the game's own blip naming, byte-checked
int g_blips[16];
void blipSet(int slot, const char* arg, const char* name) {
    if (slot < 0 || slot >= 16) return;
    if (g_blips[slot] && nativeOk(N_BLIP_REMOVE)) { int b = g_blips[slot]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
    g_blips[slot] = 0;
    if (!*arg || sstarts(arg, "off") || !nativeOk(N_BLIP_ADD_COORDS)) return;
    // "x,y,z[,type hex[,style hex]]"
    Vector3 at = parseXYZ(arg);
    const char* st = arg; int commas = 0;
    while (*st && commas < 3) { if (*st == ',') ++commas; ++st; }
    uint32_t type = *st ? uint32_t(parseHex(st, 8)) : 0x9A7FB0BFu;  // BLIP_STYLE_DEBUG_PINK (the one VISE verified)
    uint32_t style = 0;
    while (*st && *st != ',') ++st;
    if (*st == ',') style = uint32_t(parseHex(st + 1, 8));
    g_blips[slot] = vh::invoke<int>(N_BLIP_ADD_COORDS, type, v3(at.x, at.y, at.z));  // u32 type + packed v3 (VISE Map::add_blip_for_coords)
    if (!g_blips[slot] && type != 0x9A7FB0BFu) g_blips[slot] = vh::invoke<int>(N_BLIP_ADD_COORDS, 0x9A7FB0BFu, v3(at.x, at.y, at.z));
    if (g_blips[slot] && style && nativeOk(0xB8122E322D15FD34ull)) vh::invoke<bool>(0xB8122E322D15FD34ull, g_blips[slot], TRUE, int(style));
    if (g_blips[slot] && name && *name) blipName(g_blips[slot], name);
}

// (1.23) followers and bodyguards on the map: a blip that follows each one, named after them (the name borrows a
// game text label VISE can rewrite; if none of the candidates exists the blip has no name).
constexpr uint64_t N_BLIP_ADD_ENTITY = 0x2591839EDC08B3D0ull, N_BLIP_EXISTS = 0xBF7F4C4E327D05E8ull,
                   N_BLIP_TEXT = 0xDDBB343E2839E45Eull, N_BLIP_COLOUR = 0xB8122E322D15FD34ull;
int g_compBlip[8];
Entity g_compBlipOn[8];
uint32_t g_compBlipType = 0xE4229E31u, g_compBlipStyle = 0xFAAB68A9u;  // (2.0.21) BLIP_STYLE_LOCATION + FRIENDLY: an icon, not a waypoint
bool g_compBlipNamed[8];
char g_compName[8][48];
Entity g_compNameFor[8];
uint32_t g_compLabel[8];
const char* const g_blipLabelTry[] = {"INTERACT_HUG", "INTERACT_KISS", "INTERACT_PAY", "INTERACT_ASK", "INTERACT_CALL",
    "INTERACT_WAVE", "INTERACT_FLIRT", "INTERACT_HIGHFIVE", "INTERACT_FISTBUMP", "INTERACT_CHAT", "INTERACT_PET",
    "INTERACT_CHEER", "INTERACT_TAUNT", "INTERACT_COMPLIMENT", "INTERACT_INSULT", "INTERACT_APOLOGIZE"};
int g_blipLabelNext;
void compName(const Entity& p, const char* name) {
    for (int i = 0; i < 8; ++i) if (g_comp[i].ped.valid() && g_comp[i].ped == p) {
        if (g_compNameFor[i] == p && sstarts(g_compName[i], name) && slen(g_compName[i]) == slen(name)) return;
        scpy(g_compName[i], name, sizeof(g_compName[i])); g_compNameFor[i] = p; g_compLabel[i] = 0; g_compBlipNamed[i] = false;
    }
}
// (2.0.25) Companions' map icons are point blips (the same kind as meetup icons, which the game always shows),
// moved onto the companion several times a second by writing the blip's own position (VIper's layout: blip +176 is
// its point provider, tag 0x168 at +8, position at +16). Without that memory path the icon is put back where the
// companion is whenever they've moved more than 12 m. The old entity-blip script command was unreliable for
// companions brought back by ViceNet (no icon at all).
bool blipMove(int id, const Vector3& p);
bool blipLive(int id);
Vector3 g_compBlipAt[8];
uint64_t g_compBlipLog;
void compBlipMake(int i, const Entity& e) {
    if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
    g_compBlip[i] = 0; g_compBlipOn[i] = e; g_compLabel[i] = 0; g_compBlipNamed[i] = false;
    if (!nativeOk(N_BLIP_ADD_COORDS)) return;
    Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE);
    g_compBlip[i] = vh::invoke<int>(N_BLIP_ADD_COORDS, g_compBlipType, v3(c.x, c.y, c.z));
    if (!g_compBlip[i] && g_compBlipType != 0x9A7FB0BFu) g_compBlip[i] = vh::invoke<int>(N_BLIP_ADD_COORDS, 0x9A7FB0BFu, v3(c.x, c.y, c.z));
    g_compBlipAt[i] = c;
    if (g_compBlip[i] && g_compBlipStyle && nativeOk(N_BLIP_COLOUR)) vh::invoke<bool>(N_BLIP_COLOUR, g_compBlip[i], TRUE, int(g_compBlipStyle));
    if (nowMs() - g_compBlipLog > 3000) {
        g_compBlipLog = nowMs();
        char m[96]; Out& o = g_out; o.reset(); o.raw("ViceNet: companion map icon "); o.raw(g_compBlip[i] ? "made, id " : "NOT made, id "); o.i64(g_compBlip[i]); o.ch(0);
        scpy(m, o.buf, sizeof m); logLine(m);
    }
}
// every 250 ms: the icons follow their companions
void compBlipMove() {
    for (int i = 0; i < 8; ++i) {
        if (!g_compBlip[i] || !(g_compBlipOn[i] == g_comp[i].ped)) continue;
        Entity e = g_comp[i].ped;
        if (!e.valid() || !ENTITY::DOES_ENTITY_EXIST(e)) continue;
        Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE);
        if (dist3(c, g_compBlipAt[i]) < 1.f) continue;
        if (blipMove(g_compBlip[i], c)) g_compBlipAt[i] = c;
        else if (dist3(c, g_compBlipAt[i]) > 12.f) { compBlipMake(i, e); }
    }
}
bool g_compBlipWait[8];
void compBlips() {
    lookNames();
    for (int i = 0; i < 8; ++i) {
        Entity e = g_comp[i].ped;
        // (2.0.41) waiting companions keep their marker too (you need to find them again), named "(waiting)"
        bool want = e.valid() && ENTITY::DOES_ENTITY_EXIST(e);
        bool have = g_compBlip[i] && g_compBlipOn[i] == e && blipLive(g_compBlip[i]);
        if (have && g_compBlipWait[i] != g_comp[i].waiting) { g_compBlipNamed[i] = false; g_compLabel[i] = 0; }
        g_compBlipWait[i] = g_comp[i].waiting;
        if (!want) {
            if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
            g_compBlip[i] = 0; g_compBlipOn[i] = Entity{};
            continue;
        }
        if (!have) compBlipMake(i, e);
        // the blip's name as plain text through the game's own blip naming (any length), else a borrowed label
        if (g_compBlip[i] && !g_compBlipNamed[i] && g_compName[i][0] && g_compNameFor[i] == e) {
            char nm[96]; scpy(nm, g_compName[i], sizeof nm); size_t n = slen(nm); scpy(nm + n, g_comp[i].waiting ? " (waiting)" : " (with you)", sizeof(nm) - n);
            if (blipName(g_compBlip[i], nm)) { g_compBlipNamed[i] = true; g_compLabel[i] = 1; }
        }
        if (g_compBlip[i] && !g_compLabel[i] && g_compName[i][0] && g_compNameFor[i] == e && g_nSetLabel && nativeOk(N_BLIP_TEXT)) {
            for (int k = 0; k < int(sizeof(g_blipLabelTry) / sizeof(g_blipLabelTry[0])); ++k) {
                uint32_t lab = joaat(g_blipLabelTry[(g_blipLabelNext + k) % (sizeof(g_blipLabelTry) / sizeof(g_blipLabelTry[0]))]);
                bool inUse = false;
                for (int j = 0; j < 8; ++j) if (j != i && g_compLabel[j] == lab) inUse = true;
                if (inUse) continue;
                if (vh::invoke<bool>(g_nSetLabel, lab, reinterpret_cast<Any>(g_compName[i]))) {
                    g_compLabel[i] = lab;
                    vh::invoke<void>(N_BLIP_TEXT, g_compBlip[i], lab);
                    break;
                }
            }
            if (!g_compLabel[i]) g_compLabel[i] = 1;
        }
    }
}

void sendSnapshot() {
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || !ENTITY::DOES_ENTITY_EXIST(me)) return;
    Vector3 pc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    scanPeds(me, pc);
    calmNear(me, pc);
    if (g_muteSpeech) applyMute(true);
    if (g_mutePain && nativeOk(N_DISABLE_PAIN))
        for (int i = 0; i < g_pedCount; ++i) if (!g_pedProt[i]) AUDIO::DISABLE_PED_PAIN_AUDIO(g_peds[i], TRUE);

    int pi = PLAYER::GET_PLAYER_INDEX();
    Entity aim;
    if (PLAYER::IS_PLAYER_FREE_AIMING(pi)) PLAYER::GET_ENTITY_PLAYER_IS_FREE_AIMING_AT(pi, reinterpret_cast<Any>(&aim));
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);

    ++g_rota;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("snap"); o.ki("ms", int64_t(nowMs()));
    o.key("player"); o.ch('{');
    o.key("id"); o.id(me);
    o.kf("x", pc.x); o.kf("y", pc.y); o.kf("z", pc.z);
    o.kf("h", ENTITY::GET_ENTITY_HEADING(me) * RAD2DEG);  // the game gives radians (VISE RE); ViceNet uses degrees
    o.ki("hp", ENTITY::GET_ENTITY_HEALTH(me));
    o.ki("maxhp", ENTITY::GET_ENTITY_MAX_HEALTH(me, FALSE));
    o.ki("wanted", PLAYER::GET_PLAYER_WANTED_LEVEL(me));
    o.kb("veh", veh.valid());
    o.kf("speed", ENTITY::GET_ENTITY_SPEED(veh.valid() ? veh : me));
    if (veh.valid()) {  // the player's vehicle: collisions (crashes), burnouts, damage
        o.kb("vcol", nativeOk(N_COLLIDED) && vh::invoke<bool>(N_COLLIDED, veh));
        o.kb("vbo", nativeOk(N_BURNOUT) && vh::invoke<bool>(N_BURNOUT, veh));
        o.kb("vroll", nativeOk(N_VEH_ROLLED) && vh::invoke<bool>(N_VEH_ROLLED, veh));
        o.kb("vfire", nativeOk(N_VEH_FIRE) && vh::invoke<bool>(N_VEH_FIRE, veh));
        if (nativeOk(N_ENGINE_HP)) o.kf("veng", vh::invoke<float>(N_ENGINE_HP, veh));
        // (2.0.18) flat tyres and open doors, once a second (riders notice a flat, a door left open)
        static uint64_t vcondAt; static int vflat, vdoors; static Entity vcondVeh;
        if (nowMs() >= vcondAt || veh != vcondVeh) {
            vcondAt = nowMs() + 1000; vcondVeh = veh; vflat = 0; vdoors = 0;
            if (nativeOk(N_TYRE_BURST) && nativeOk(N_WHEEL_COUNT)) {
                int wc = vh::invoke<int>(N_WHEEL_COUNT, veh); if (wc > 6) wc = 6;
                for (int w = 0; w < wc; ++w) if (vh::invoke<bool>(N_TYRE_BURST, veh, uint32_t(w), FALSE)) ++vflat;
            }
            if (nativeOk(N_DOOR_COUNT) && nativeOk(N_DOOR_RATIO)) {
                int dc = vh::invoke<int>(N_DOOR_COUNT, veh); if (dc > 6) dc = 6;
                for (int d = 0; d < dc; ++d) if (vh::invoke<float>(N_DOOR_RATIO, veh, d) > 0.3f) vdoors |= 1 << d;
            }
        }
        if (vflat) o.ki("vflat", vflat);
        if (vdoors) o.ki("vdoors", vdoors);
    }
    o.kb("armed", WEAPON::IS_PED_ARMED(me, 7));
    o.kb("shooting", PED::IS_PED_SHOOTING(me));
    o.kb("combat", PED::IS_PED_IN_COMBAT(me, Entity{}));
    o.ki("interior", INTERIOR::GET_INTERIOR_FROM_ENTITY(me));
    o.kb("male", PED::IS_PED_MALE(me));
    o.ki("model", ENTITY::GET_ENTITY_MODEL(me));
    o.key("aim"); o.id(aim);
    o.ki("grp", nativeOk(N_GROUP_HASH) ? int64_t(uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(me))) : 0);
    {
        uint32_t pch = 0;
        if (nativeOk(N_PERSCHAR_FROM_PED) && nativeOk(N_PERSCHAR_HASH)) {
            Entity rec = PERSCHAR::_GET_PERSCHAR_INDEX_FROM_PED_INDEX(me);
            if (rec.valid()) pch = uint32_t(PERSCHAR::VI_GET_PERSCHAR_CHARACTER_HASH(rec));
        }
        o.ki("pc", pch);
        // what the player wears (the story characters' outfit): a change is "changed clothes"
        o.ki("outfit", (pch && nativeOk(N_PERSCHAR_OUTFIT)) ? int64_t(uint32_t(PERSCHAR::_GET_PERSCHAR_OUTFIT(pch))) : 0);
    }
    {
        alignas(16) uint64_t street[2] = {0, 0}, cross[2] = {0, 0};
        if (nativeOk(N_STREET_AT)) PATHFIND::GET_STREET_NAME_AT_COORD(pc, reinterpret_cast<Any>(street), reinterpret_cast<Any>(cross));
        o.ki("street", uint32_t(street[0])); o.ki("cross", uint32_t(cross[0]));
        o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(me) : 0, 16); o.ch('"');
        o.ki("vehmodel", veh.valid() ? int64_t(uint32_t(ENTITY::GET_ENTITY_MODEL(veh))) : 0);
        if (veh.valid() && nativeOk(N_ENTITY_MODEL)) { o.key("vmk"); o.ch('"'); o.hex(modelKey(veh), 16); o.ch('"'); }
        if (veh.valid() && nativeOk(N_SEAT_PED)) o.kb("drv", vh::invoke<Entity>(N_SEAT_PED, veh, -1) == me);
        // (2.0.6) carrying someone, being pulled out of a car, being arrested, wasted
        if (nativeOk(N_CARRYING)) { Entity c = vh::invoke<Entity>(N_CARRYING, me); if (c.valid() && ENTITY::DOES_ENTITY_EXIST(c) && ENTITY::IS_ENTITY_A_PED(c)) { o.key("carry"); o.id(c); } }
        if (nativeOk(N_BEING_JACKED)) o.kb("jkd", vh::invoke<bool>(N_BEING_JACKED, me));
        if (nativeOk(N_PED_ARRESTED)) o.kb("arr", vh::invoke<int>(N_PED_ARRESTED, me) != 0);
        o.kb("pdead", PED::IS_PED_DEAD_OR_DYING(me, TRUE) != FALSE);
        // (2.0.19) story state, every 5 s: Jason & Lucia's relationship tier and each one's criminal profile
        // (temperament). Read-only script commands VIper's notes document (story.rs); skipped where missing.
        {
            static uint64_t stAt; static int stRel = -1, stBroken = 0, stJ = 0, stL = 0;
            constexpr uint64_t N_REL_TIER = 0x079CC8ACD422F8FDull, N_REL_BROKEN = 0xD91F18C8268DCF73ull, N_TEMP_TIER = 0x6FD083FFCF8D1155ull;
            if (nowMs() >= stAt) {
                stAt = nowMs() + 5000;
                if (nativeOk(N_REL_TIER)) stRel = vh::invoke<int>(N_REL_TIER);
                if (nativeOk(N_REL_BROKEN)) stBroken = vh::invoke<bool>(N_REL_BROKEN) ? 1 : 0;
                if (nativeOk(N_TEMP_TIER)) {
                    const uint32_t jc[2] = {0x072B3FF4u, 0x257E5BACu}, lc[2] = {0xD058819Fu, 0x2FE5AF54u};
                    stJ = 0; stL = 0;
                    for (uint32_t h : jc) { uint32_t t = vh::invoke<uint32_t>(N_TEMP_TIER, h); if (t != 6 && t) { stJ = int(t); break; } }
                    for (uint32_t h : lc) { uint32_t t = vh::invoke<uint32_t>(N_TEMP_TIER, h); if (t != 6 && t) { stL = int(t); break; } }
                }
            }
            if (stRel >= 0) o.ki("srel", stRel);
            if (stBroken) o.kb("sbroken", true);
            if (stJ) o.ki("stj", stJ);
            if (stL) o.ki("stl", stL);
        }
        // the game's own phone is out (ViceNet then shows where its Messages are)
        o.kb("phone", nativeOk(N_PHONE_TASK) && PED::IS_PED_RUNNING_MOBILE_PHONE_TASK(me, FALSE));
        g_sneaking = nativeOk(N_DUCKING) && vh::invoke<bool>(N_DUCKING, me);
        o.kb("stealth", g_sneaking);
        o.kb("conv", nativeOk(N_ANY_CONV) && AUDIO::_IS_ANY_CONVERSATION_PLAYING(FALSE));
        // 1.16: the weapon in hand, the radio station, any game speech playing, what the camera looks at
        if (WEAPON::IS_PED_ARMED(me, 7)) { uint32_t w = pedWeapon(me); if (w) o.ki("wpn", int64_t(w)); }
        if (veh.valid() && nativeOk(N_RADIO_HASH)) o.ki("radio", int64_t(vh::invoke<uint32_t>(N_RADIO_HASH)));
        if (nativeOk(N_ANY_SPEECH)) o.kb("anysp", vh::invoke<bool>(N_ANY_SPEECH));
        if (const char* mv = moveState(me, veh.valid())) { o.key("mv"); o.str(mv); }
        if (!veh.valid()) { if (const char* f = footing(pc)) { o.key("foot"); o.str(f); } }
        if (veh.valid()) { o.key("vinfo"); o.ch('{'); vehSenses(o, veh); o.ch('}'); }
        lookProbe(me);
        lookOut(o, pc);
    }
    o.ch('}');

    Vector3 cc = CAM::GET_FINAL_RENDERED_CAM_COORD();
    Vector3 cr = CAM::GET_FINAL_RENDERED_CAM_ROT(2);
    o.key("cam"); o.ch('{'); o.kf("x", cc.x); o.kf("y", cc.y); o.kf("z", cc.z);
    o.kf("rx", cr.x * RAD2DEG); o.kf("ry", cr.y * RAD2DEG); o.kf("rz", cr.z * RAD2DEG); o.ch('}');

    // Paused / in the background: the game timer stops in the pause menu; fg = the game window has focus.
    o.ki("gt", nativeOk(N_GAME_TIMER) ? int64_t(MISC::GET_GAME_TIMER()) : -1);
    {
        DWORD fpid = 0;
        void* fw = GetForegroundWindow();
        if (fw) GetWindowThreadProcessId(fw, &fpid);
        o.kb("fg", fpid == GetCurrentProcessId());
    }
    o.key("clock"); o.ch('{');
    o.ki("h", CLOCK::GET_CLOCK_HOURS()); o.ki("m", CLOCK::GET_CLOCK_MINUTES());
    o.ki("dow", CLOCK::GET_CLOCK_DAY_OF_WEEK()); o.ki("day", CLOCK::GET_CLOCK_DAY_OF_MONTH());
    o.ki("mon", CLOCK::GET_CLOCK_MONTH()); o.ki("yr", CLOCK::GET_CLOCK_YEAR());
    o.ch('}');
    o.key("weather"); o.ch('{');
    o.ki("prev", MISC::GET_PREV_WEATHER_TYPE_HASH_NAME()); o.ki("next", MISC::GET_NEXT_WEATHER_TYPE_HASH_NAME());
    o.ch('}');
    o.kb("explosion", nativeOk(N_EXPLOSION) && FIRE::IS_EXPLOSION_IN_SPHERE(-1, pc, 80.f));

    o.key("peds"); o.ch('[');
    // 1.16.1: GET_AMBIENT_VOICE_NAME_HASH crashed the game under VISE (it reads a ped's audio entity without a
    // null check). Voices come from the ViceNet ID now, so it is never called.
    bool voiceOk = false;
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (i) o.ch(',');
        o.ch('{');
        o.key("id"); o.id(p);
        o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z);
        o.kf("h", ENTITY::GET_ENTITY_HEADING(p) * RAD2DEG);
        o.ki("model", ENTITY::GET_ENTITY_MODEL(p));
        o.kb("male", PED::IS_PED_MALE(p));
        o.kb("human", PED::IS_PED_HUMAN(p));
        o.ki("hp", ENTITY::GET_ENTITY_HEALTH(p));
        o.kb("dead", PED::IS_PED_DEAD_OR_DYING(p, TRUE));
        // (2.0.18) downed (knocked out, alive) vs dying vs dead, from the game itself: only when it can matter
        if (nativeOk(N_DEATH_STATE) && (ENTITY::GET_ENTITY_HEALTH(p) < 160 || PED::IS_PED_RAGDOLL(p) || dist3(c, pc) < 30.f)) {  // (2.0.34) knocked out with health left too
            int ds = vh::invoke<int>(N_DEATH_STATE, p);
            if (ds) o.ki("ds", ds);
        }
        bool inVeh = PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE);
        o.kb("veh", inVeh);
        // vehicles around: speed (crash = a sudden stop), burnouts, horns, fire, rollovers, who rides with the player
        if (inVeh && dist3(c, pc) < 80.f) {
            Entity pv = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
            if (pv.valid()) {
                o.kf("vs", ENTITY::GET_ENTITY_SPEED(pv));
                if (nativeOk(N_ENTITY_MODEL)) { o.key("vmk"); o.ch('"'); o.hex(modelKey(pv), 16); o.ch('"'); }
                if (nativeOk(N_SEAT_PED) && vh::invoke<Entity>(N_SEAT_PED, pv, -1) == p) o.kb("drv", true);
                if (pv == PED::GET_VEHICLE_PED_IS_USING(me, FALSE)) o.kb("inpv", true);
                if (nativeOk(N_BURNOUT) && vh::invoke<bool>(N_BURNOUT, pv)) o.kb("bo", true);
                if (nativeOk(N_HORN) && vh::invoke<bool>(N_HORN, p)) o.kb("hn", true);
                if (nativeOk(N_VEH_FIRE) && vh::invoke<bool>(N_VEH_FIRE, pv)) o.kb("vf", true);
                if (nativeOk(N_VEH_ROLLED) && vh::invoke<bool>(N_VEH_ROLLED, pv)) o.kb("vr", true);
                if (nativeOk(N_COLLIDED) && vh::invoke<bool>(N_COLLIDED, pv)) o.kb("vc", true);
                if (nativeOk(N_ON_BIKE) && PED::IS_PED_ON_ANY_BIKE(p)) o.kb("bike", true);
            }
        }
        if (nativeOk(N_HIT_BY_VEH) && dist3(c, pc) < 60.f && vh::invoke<bool>(N_HIT_BY_VEH, p)) o.kb("hitv", true);
        o.kb("combat", PED::IS_PED_IN_COMBAT(p, Entity{}));
        o.kb("flee", PED::IS_PED_FLEEING(p));
        o.kb("shoot", PED::IS_PED_SHOOTING(p));
        bool armedP = WEAPON::IS_PED_ARMED(p, 7);
        o.kb("armed", armedP);
        pedSenses(o, p, c, dist3(c, pc), inVeh, armedP, i);
        o.kb("ragdoll", PED::IS_PED_RAGDOLL(p));
        o.kb("dmg", nativeOk(N_DAMAGED_BY) && ENTITY::HAS_ENTITY_BEEN_DAMAGED_BY_ENTITY(p, me, TRUE, TRUE));
        o.ki("rel", nativeOk(N_REL_BETWEEN) ? PED::GET_RELATIONSHIP_BETWEEN_PEDS(p, me) : 255);
        uint32_t vh = voiceOk ? uint32_t(AUDIO::GET_AMBIENT_VOICE_NAME_HASH(p)) : 0;
        g_pedVoice[i] = vh;
        o.ki("voice", int64_t(int32_t(vh)));
        o.ki("grp", nativeOk(N_GROUP_HASH) ? int64_t(uint32_t(PED::GET_PED_RELATIONSHIP_GROUP_HASH(p))) : 0);
        uint32_t pch = persCharOf(p);
        o.ki("pc", pch);
        o.kb("prot", g_pedProt[i]);
        o.ki("int", nativeOk(N_INTERIOR_OF) ? INTERIOR::GET_INTERIOR_FROM_ENTITY(p) : -1);
        // (1.17) line of sight from the player, for voice occlusion (close peds only; the same check stealth uses)
        if (g_threatEv && dist3(c, pc) < 25.f && nativeOk(N_RESPONDING_THREAT) && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE))
            o.kb("thr", vh::invoke<bool>(N_RESPONDING_THREAT, p));
        if (g_voiceLos && dist3(c, pc) < 25.f && nativeOk(N_LOS_ENTITY)) o.kb("los", ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(me, p, 17, FALSE));
        // In a car with the windows up, they can't hear the player (bikes and open windows: they can).
        if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            bool open = nativeOk(N_ON_BIKE) && PED::IS_PED_ON_ANY_BIKE(p);
            if (!open && nativeOk(N_VEH_USING) && nativeOk(N_SEAT_USING) && nativeOk(N_WINDOW_INTACT)) {
                Entity v = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
                int seat = PED::GET_SEAT_PED_IS_USING(p);
                if (v.valid() && seat >= -1 && seat <= 2) open = !VEHICLE::IS_VEHICLE_WINDOW_INTACT(v, seat + 1);
            }
            o.kb("open", open);
        }
        bool scen = nativeOk(N_USING_SCENARIO) && PED::IS_PED_USING_ANY_SCENARIO(p, FALSE);
        o.kb("scen", scen);
        if (nativeOk(N_PED_IN_CONV) && dist3(c, pc) < 30.f) o.kb("conv", AUDIO::_IS_PED_IN_ANY_CONVERSATION(p, FALSE));
        // which scenario (its type hash): what ambient peds really do, to check the emote labels against
        if (scen && nativeOk(N_SCEN_TYPE)) o.ki("scnt", int64_t(uint32_t(TASK::_GET_SCENARIO_POINT_TYPE_PED_IS_USING(p))));
        // on their phone right now (the game's own phone task): which scenarios really are phone ones
        if (scen && nativeOk(N_PHONE_TASK)) o.kb("ph", PED::IS_PED_RUNNING_MOBILE_PHONE_TASK(p, FALSE));
        // Stealth: while the player sneaks, who has them in sight (facing them, clear line of sight, close
        // enough) and who has detected them (in combat with them).
        if (g_sneaking && dist3(c, pc) < 45.f) {
            bool sees = nativeOk(N_FACING_PED) && nativeOk(N_LOS_ENTITY) && PED::IS_PED_FACING_PED(p, me, 120.f) &&
                        ENTITY::HAS_ENTITY_CLEAR_LOS_TO_ENTITY(p, me, 17, FALSE);
            o.kb("sees", sees);
        }
        // A fight: who this ped is fighting (the player first, then the other peds near), for the sides.
        if (nativeOk(N_IN_COMBAT_WITH) && PED::IS_PED_IN_COMBAT(p, Entity{})) {
            if (PED::IS_PED_IN_COMBAT(p, me)) { o.key("tgt"); o.str("player"); }
            else for (int j = 0; j < g_pedCount; ++j) {
                if (j == i || dist3(c, ENTITY::GET_ENTITY_COORDS(g_peds[j], FALSE)) > 60.f) continue;
                if (PED::IS_PED_IN_COMBAT(p, g_peds[j])) { o.key("tgt"); o.id(g_peds[j]); break; }
            }
        }
        Companion* cp = findComp(p);
        o.kb("follower", cp != nullptr); o.kb("guard", cp && cp->guard);
        o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(p) : 0, 16); o.ch('"');
        if (nativeOk(N_POP_TYPE)) o.ki("pop", int64_t(vh::invoke<uint32_t>(N_POP_TYPE, p)));
        // where the head is on screen (for the portrait the vision model describes), close peds only
        if (nativeOk(N_SCREEN_COORD) && dist3(c, pc) < 45.f) {
            alignas(16) float sx[4] = {-1, 0, 0, 0}, sy[4] = {-1, 0, 0, 0};
            if (GRAPHICS::GET_SCREEN_COORD_FROM_WORLD_COORD(v3(c.x, c.y, c.z + 0.65f), reinterpret_cast<Any>(sx), reinterpret_cast<Any>(sy))) {
                o.kf("sx", sx[0]); o.kf("sy", sy[0]);
            }
        }
        o.ch('}');
    }
    o.ch(']');
    // buddyPairs(o, pc): off (1.16.1): its signature is unverified; companions come from the ped group and movement
    // vehicles around (parked or driving): model key, where, speed, driven or not; the closest 12 in 60 m
    if (nativeOk(N_NEARBY_VEHS)) {
        alignas(16) uint64_t vb[8] = {};
        vh::invoke<void>(N_NEARBY_VEHS, me, reinterpret_cast<Any>(vb));
        uint64_t arr = vb[0];
        o.key("vehs"); o.ch('[');
        if (readable(arr, 0x30)) {
            const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
            uint64_t count = q[2];
            if (count <= 256 && readable(arr + 0x28, size_t(count) * 16)) {
                int n = 0;
                Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
                for (uint64_t k = 0; k < count && n < 12; ++k) {
                    Entity v; v.a = q[5 + k * 2]; v.b = q[6 + k * 2];
                    if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v)) continue;
                    Vector3 vc = ENTITY::GET_ENTITY_COORDS(v, FALSE);
                    if (dist3(vc, pc) > 60.f) continue;
                    if (n++) o.ch(',');
                    o.ch('{'); o.key("id"); o.id(v); o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(v) : 0, 16); o.ch('"');
                    o.kf("x", vc.x); o.kf("y", vc.y); o.kf("z", vc.z); o.kf("sp", ENTITY::GET_ENTITY_SPEED(v));
                    if (nativeOk(N_SEAT_PED)) { Entity d = vh::invoke<Entity>(N_SEAT_PED, v, -1); if (d.valid()) { o.key("drv"); o.id(d); } }
                    if (v == mine) o.kb("mine", true);
                    if (n <= 8 && dist3(vc, pc) < 40.f) vehSenses(o, v);
                    o.ch('}');
                }
            }
        }
        o.ch(']');
    }
 o.ch('}');
    sendLine();
}

void sendScripts() {
    if (!nativeOk(N_THREAD_RESET) || !nativeOk(N_THREAD_NEXT) || !nativeOk(N_THREAD_HASH)) return;
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("scripts"); o.key("h"); o.ch('[');
    SCRIPT::SCRIPT_THREAD_ITERATOR_RESET();
    for (int i = 0; i < 400; ++i) {
        int id = SCRIPT::SCRIPT_THREAD_ITERATOR_GET_NEXT_THREAD_ID();
        if (id == 0) break;
        if (i) o.ch(',');
        o.u64(uint32_t(SCRIPT::_GET_HASH_OF_THREAD(id)));
    }
    o.ch(']'); o.ch('}');
    sendLine();
}

// ---------------------------------------------------------------- actions
struct PendingFollow { Entity ped, veh; uint64_t until = 0; };
PendingFollow g_pendingFollow;

// FollowInCar driving (2.0.32-39). The game's escort task only steers relative to your car: it holds the spot
// behind you when they're already on your road going your way, but it doesn't route - on the other side of a
// divided road, a parallel service lane or facing the wrong way it just drives alongside and never turns
// round (the "can't get behind me"). So each follower is a "chaser" this plugin re-judges twice a second:
//   - right behind you (within 45 m, not ahead of you, facing roughly your way): the escort, "behind" position;
//   - anywhere else: a real route (TASK_VEHICLE_DRIVE_TO_COORD, road network, U-turns and wrong-way allowed)
//     to a point 10 m behind your car, refreshed every 2.5 s as you move;
//   - you on foot: drive to you.
// Chase driving style (avoid cars/peds/objects, wrong way allowed, shortest path, change lanes round
// obstructions; no stopping for cars or lights), top driver ability and aggression, events blocked.
struct Chaser { Entity ped; uint64_t until = 0, next = 0, retask = 0; int mode = 0; float tx = 0, ty = 0; int nearS = 5, midS = 10, farS = 20; };
Chaser g_chase[8];
constexpr uint32_t kChase = 4u | 8u | 16u | 32u | 512u | 262144u | 524288u;
void chaseTask(Chaser& c, bool force) {
    Entity p = c.ped;
    Entity me = PLAYER::PLAYER_PED_ID();
    Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
    if (!veh.valid() || !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) return;
    Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    bool inCar = mine.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE);
    uint64_t now = nowMs();
    // (2.0.50) always a set destination (they drive well to one; the escort and follow tasks wandered): where
    // you are - 10 m behind your car when you drive - refreshed on a timer by distance: every 5 s within 100 m,
    // 10 s within 300 m, 20 s further off (the seconds come with drive_after from ViceNet.exe's settings)
    int mode = 3;  // 2 you're driving, 3 you're on foot
    Vector3 pv = ENTITY::GET_ENTITY_COORDS(inCar ? mine : me, FALSE), cv = ENTITY::GET_ENTITY_COORDS(veh, FALSE);
    Vector3 dest = pv;
    if (inCar) {
        float hp = ENTITY::GET_ENTITY_HEADING(mine);  // radians
        float fx = -fsin(hp), fy = fsin(hp + 1.5707963f);
        dest = v3(pv.x - fx * 10.f, pv.y - fy * 10.f, pv.z);
        mode = 2;
    }
    float dx = cv.x - pv.x, dy = cv.y - pv.y;
    float d = __builtin_sqrtf(dx * dx + dy * dy);
    // (2.0.55) you on foot: they pull up and stop within 50 m of you (mode 4, parked; driving again past 60 m).
    // You getting out changes the mode, so the new destination (you) goes out on the next check (0.5 s)
    if (!inCar && (d <= 50.f || (c.mode == 4 && d <= 60.f))) {
        if (c.mode == 4 && !force) return;
        c.mode = 4;
        c.retask = now + 5000;
        if (nativeOk(N_TEMP_ACTION)) vh::invoke<void>(N_TEMP_ACTION, p, veh, 6, 8000);  // brake to a stop
        PED::SET_PED_KEEP_TASK(p, TRUE);
        return;
    }
    int every = d <= 100.f ? c.nearS : d <= 300.f ? c.midS : c.farS;
    if (every < 1) every = 1;
    bool due = force || mode != c.mode || now >= c.retask;
    if (!due) return;
    c.mode = mode;
    c.retask = now + uint64_t(every) * 1000;
    c.tx = dest.x; c.ty = dest.y;
    float speed = inCar ? 70.f : 35.f;
    if (nativeOk(N_DRIVER_ABILITY)) vh::invoke<void>(N_DRIVER_ABILITY, p, 1.0f);
    if (nativeOk(N_DRIVER_AGGR)) vh::invoke<void>(N_DRIVER_AGGR, p, 1.0f);
    PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
    if (nativeOk(N_DRIVE_TO_COORD))
        vh::invoke<void>(N_DRIVE_TO_COORD, p, veh, dest, speed, 1, 0u, int(kChase), inCar ? 6.f : 40.f, -1.f);  // (2.0.55) on foot: arrive 40 m out
    if (nativeOk(N_CRUISE_SPEED)) vh::invoke<void>(N_CRUISE_SPEED, p, speed);
    PED::SET_PED_KEEP_TASK(p, TRUE);
}
void chaseDrop(const Entity& p) { for (auto& c : g_chase) if (c.ped == p) c = Chaser{}; }
void driveAfter(const Entity& p, const char* arg = "") {
    Chaser* c = nullptr;
    for (auto& x : g_chase) if (x.ped == p) { c = &x; break; }
    if (!c) for (auto& x : g_chase) if (!x.ped.valid()) { c = &x; break; }
    if (!c) c = &g_chase[0];
    bool fresh = c->ped != p || c->mode == 0;
    if (c->ped != p) { *c = Chaser{}; c->ped = p; }
    // (2.0.50) "near,mid,far" seconds between destination updates (within 100 m / 300 m / further)
    if (arg && *arg >= '0' && *arg <= '9') {
        int v[3] = {c->nearS, c->midS, c->farS}, k = 0;
        const char* q = arg;
        while (k < 3 && *q) {
            int x = 0; bool any = false;
            while (*q >= '0' && *q <= '9') { x = x * 10 + (*q - '0'); ++q; any = true; }
            if (any && x >= 1 && x <= 120) v[k] = x;
            ++k;
            if (*q == ',') ++q; else break;
        }
        c->nearS = v[0]; c->midS = v[1]; c->farS = v[2];
    }
    c->until = nowMs() + 20 * 60 * 1000;  // renewed by every drive_after (FollowInCar sends one every 15 s)
    chaseTask(*c, fresh);  // (2.0.41) a running chase isn't restarted by the 15 s reminder
}
void maintainChasers(uint64_t now) {
    for (auto& c : g_chase) {
        if (!c.ped.valid()) continue;
        if (now > c.until || !ENTITY::DOES_ENTITY_EXIST(c.ped) || PED::IS_PED_DEAD_OR_DYING(c.ped, TRUE)) { c = Chaser{}; continue; }
        if (now < c.next) continue;
        c.next = now + 500;
        if (!PED::IS_PED_IN_ANY_VEHICLE(c.ped, FALSE, FALSE, FALSE)) { c.mode = 0; continue; }  // out: a fresh task once back in
        if (PED::IS_PED_IN_COMBAT(c.ped, Entity{})) { c.mode = 0; continue; }  // a fight: the combat AI has them
        chaseTask(c, false);
    }
}

// car_follow: once the ped is in the car, start escorting the player's car.
void maintainPendingFollow(uint64_t now) {
    PendingFollow& f = g_pendingFollow;
    if (!f.ped.valid() || now > f.until) { f = PendingFollow{}; return; }
    if (!ENTITY::DOES_ENTITY_EXIST(f.ped) || !PED::IS_PED_IN_ANY_VEHICLE(f.ped, FALSE, FALSE, FALSE)) return;
    driveAfter(f.ped);  // (2.0.38) the same driving as FollowInCar (was a law-abiding escort at 30)
    f = PendingFollow{};
}

// (1.27) "Going inside" a shop or a place: GTA VI's businesses are mostly not walk-in interiors for ambient peds
// (they touched the door and walked off), so someone who goes in is taken out of the world for the visit:
// hidden, no collision, frozen in the doorway, and back out after it. Always restored on time, also without
// the companion.
struct Inside { Entity ped; uint64_t until = 0; };
Inside g_inside[8];
void goInside(const Entity& p, uint64_t ms) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || pedProtected(p)) return;
    Inside* slot = nullptr;
    for (auto& x : g_inside) if (x.ped.valid() && x.ped == p) slot = &x;
    if (!slot) for (auto& x : g_inside) if (!x.ped.valid()) { slot = &x; break; }
    if (!slot) return;
    TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    ENTITY::SET_ENTITY_VISIBLE(p, FALSE);
    ENTITY::SET_ENTITY_COLLISION(p, FALSE, FALSE, FALSE);
    ENTITY::FREEZE_ENTITY_POSITION(p, TRUE);
    ENTITY::SET_ENTITY_INVINCIBLE(p, TRUE);
    slot->ped = p; slot->until = nowMs() + (ms < 5000 ? 5000 : ms > 600000 ? 600000 : ms);
}
void comeOutside(Inside& x) {
    Entity p = x.ped;
    x = Inside{};
    if (!ENTITY::DOES_ENTITY_EXIST(p)) return;
    ENTITY::FREEZE_ENTITY_POSITION(p, FALSE);
    ENTITY::SET_ENTITY_COLLISION(p, TRUE, TRUE, TRUE);
    ENTITY::SET_ENTITY_VISIBLE(p, TRUE);
    ENTITY::SET_ENTITY_INVINCIBLE(p, FALSE);
    if (!findComp(p)) TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("came_out"); o.key("id"); o.id(p); o.ch('}');
    sendLine();
}
uint64_t g_nextShowOurs;
void maintainInside(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    // (1.30) every 3 s: ViceNet's own people near the player are visible (the game sometimes leaves a spawned or
    // respawned ped hidden: heard, never seen), except the ones "inside" a building
    if (now >= g_nextShowOurs) {
        g_nextShowOurs = now + 3000;
        Vector3 mc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
        for (auto& o : g_ours) {
            if (!o.valid() || !ENTITY::DOES_ENTITY_EXIST(o) || PED::IS_PED_DEAD_OR_DYING(o, TRUE)) continue;
            bool inside = false;
            for (auto& x : g_inside) if (x.ped.valid() && x.ped == o) inside = true;
            if (!inside && dist3(ENTITY::GET_ENTITY_COORDS(o, FALSE), mc) < 60.f) ENTITY::SET_ENTITY_VISIBLE(o, TRUE);
        }
    }
    for (auto& x : g_inside) {
        if (!x.ped.valid()) continue;
        // a follower comes back out when you leave (more than 60 m)
        bool far = findComp(x.ped) && dist3(ENTITY::GET_ENTITY_COORDS(x.ped, FALSE), ENTITY::GET_ENTITY_COORDS(me, FALSE)) > 60.f;
        if (now >= x.until || far) comeOutside(x);
    }
}

void pkgClear(const Entity& p);
void runAction(const char* name, const Entity& p, const Entity& target, const char* arg) {
    Entity me = PLAYER::PLAYER_PED_ID();
    // (2.0.39) anything that gives a follower-in-their-car another job ends the chasing
    if (sstarts(name, "park") || sstarts(name, "leave_vehicle") || sstarts(name, "drive_car") || sstarts(name, "board_last_car") ||
        sstarts(name, "stop_following") || sstarts(name, "dismiss") || sstarts(name, "unbusy") || sstarts(name, "clear"))
        chaseDrop(p);
    // Player-level actions don't need a living NPC.
    if (sstarts(name, "clear_wanted")) { PLAYER::CLEAR_PLAYER_WANTED_LEVEL(me); return; }
    if (sstarts(name, "raise_wanted")) {
        int cur = PLAYER::GET_PLAYER_WANTED_LEVEL(me), want = int(parseI(arg));
        if (want <= cur) want = cur + 1;
        if (want > 5) want = 5;
        if (nativeOk(N_RAISE_WANTED)) PLAYER::VI_RAISE_PLAYER_WANTED_LEVEL(me, want);
        return;
    }
    if (sstarts(name, "tint")) {
        // (2.0.20) ACT tint - <vehicle> r,g,b: paints the vehicle (SET_VEHICLE_TINT_RGB): an NPC's own car in its colour
        if (target.valid() && ENTITY::DOES_ENTITY_EXIST(target) && nativeOk(N_VEH_TINT)) {
            Vector3 c = parseXYZ(arg);
            vh::invoke<void>(N_VEH_TINT, target, int(c.x), int(c.y), int(c.z));
        }
        return;
    }
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
    if (pedProtected(p)) return;  // story characters and mission peds: no tasks from ViceNet
    Entity t = target.valid() ? target : me;
    if (sstarts(name, "follow")) {
        if (!addComp(p, false)) return;
        if (Companion* c = findComp(p)) c->freeUntil = 0;
        Entity group = PED::GET_PED_GROUP_INDEX(me);
        if (group.valid()) { joinGroup(p, group); }
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
        // staff and loiterers are in a scenario (behind the counter, leaning): end it, or they never move
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        followTask(p, me, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "bodyguard")) {
        if (!addComp(p, true)) return;
        makeGuard(p, me);
        // (2.0.38) someone at the wheel (picked you up, driving after you) stays seated: no clearing them out
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
            followTask(p, me, 0);
        }
    } else if (sstarts(name, "stop_following") || sstarts(name, "dismiss")) {
        bool was = findComp(p) != nullptr;
        releaseComp(p);
        pkgClear(p);  // (1.31) and no conversation package keeps them walking after you
        // (2.0.6) everything else that can keep someone on your tail is undone too, whether or not they were in
        // ViceNet's companion list: your ped group, a pending get-in-and-follow, a car escort behind you
        if (g_pendingFollow.ped == p) g_pendingFollow = PendingFollow{};
        PED::REMOVE_PED_FROM_GROUP(p);
        PED::SET_PED_KEEP_TASK(p, FALSE);
        if (!was) {
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
            Entity v = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
            if (v.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && nativeOk(N_DRIVE_WANDER) && vh::invoke<Entity>(N_SEAT_PED, v, -1) == p)
                TASK::TASK_VEHICLE_DRIVE_WANDER(p, v, 12.f, 786603u, FALSE);
            else
                TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
        }
    } else if (sstarts(name, "tag_along")) {
        // (1.31) an NPC-to-NPC meetup: this ped walks along with another ped (not the player)
        if (!target.valid() || target == me || !ENTITY::DOES_ENTITY_EXIST(target)) return;
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        followTask(p, target, 0);
    } else if (sstarts(name, "fight_alongside")) {
        if (target.valid()) TASK::TASK_COMBAT_PED(p, target, 0, 0, 0, 0);
        else if (nativeOk(N_HATED_TARGETS)) TASK::TASK_COMBAT_HATED_TARGETS(p, ENTITY::GET_ENTITY_COORDS(me, FALSE), 60.f, 0, 0, 0, 0, 0.f);
    } else if (sstarts(name, "walk_away") || sstarts(name, "wander")) {
        TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
    } else if (sstarts(name, "flee")) {
        TASK::TASK_FLEE_PED(p, t, 0, 0);
    } else if (sstarts(name, "brawl")) {
        // a fist fight: both put their weapons away, then fight (non-lethal unless someone draws)
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        WEAPON::SET_CURRENT_PED_WEAPON(p, joaat("weapon_unarmed"), TRUE, 0, FALSE, FALSE, 0);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
        if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
        TASK::TASK_COMBAT_PED(p, t, 0, 0, 0, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
        if (t != me && t.valid() && ENTITY::DOES_ENTITY_EXIST(t) && !pedProtected(t) && !isOurs(t)) {
            WEAPON::SET_CURRENT_PED_WEAPON(t, joaat("weapon_unarmed"), TRUE, 0, FALSE, FALSE, 0);
            TASK::TASK_COMBAT_PED(t, p, 0, 0, 0, 0);
        }
    } else if (sstarts(name, "combat_style")) {
        // aggressive: always fight, never flee; cautious: flee when it gets bad; defensive: the game's default
        bool aggro = sstarts(arg, "aggressive"), careful = sstarts(arg, "cautious");
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, aggro);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_NO_FLEE_FROM_COMBAT, aggro);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FLEE, careful);
    } else if (sstarts(name, "attack")) {
        // a fight the NPC chose: it sticks (no ambient reaction pulls them off it), they fight even unarmed and
        // even someone of their own group; a target NPC fights back
        if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_FIGHT_ARMED_UNARMED, TRUE);
        PED::SET_PED_COMBAT_ATTRIBUTES(p, CF_ALWAYS_FIGHT, TRUE);
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        TASK::TASK_COMBAT_PED(p, t, 0, 0, 0, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
        if (t != me && t.valid() && ENTITY::DOES_ENTITY_EXIST(t) && !pedProtected(t) && !isOurs(t)) {
            PED::SET_PED_COMBAT_ATTRIBUTES(t, CF_FIGHT_ARMED_UNARMED, TRUE);
            TASK::TASK_COMBAT_PED(t, p, 0, 0, 0, 0);
        }
    } else if (sstarts(name, "hands_up") || sstarts(name, "surrender")) {
        TASK::TASK_HANDS_UP(p, 10000, t, -1, 0);
    } else if (sstarts(name, "cower")) {
        TASK::TASK_COWER(p, 10000, t, 0);
    } else if (sstarts(name, "hold_here")) {
        // (1.19) a follower / bodyguard waits here until told to come along
        if (Companion* c = findComp(p)) { c->waiting = true; c->nextHold = 0; c->freeUntil = 0; }
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        TASK::TASK_STAND_STILL(p, 20000);
    } else if (sstarts(name, "tail")) {
        // (1.23) follow another ped (a friend who came along): beside and a little behind them
        if (t.valid() && ENTITY::DOES_ENTITY_EXIST(t) && t != p) {
            ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
            Vector3 off; off.x = 1.1f; off.y = -0.8f; off.z = 0.f;
            TASK::TASK_FOLLOW_TO_OFFSET_OF_ENTITY(p, t, off, 1.6f, -1, 0.75f, TRUE, FALSE, FALSE, FALSE, FALSE);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "detour")) {
        // (1.22) a follower / bodyguard goes off to do something nearby for arg ms (default 2 min), then comes back
        if (Companion* c = findComp(p)) {
            if (arg && sstarts(arg, "end")) { if (c->freeUntil) c->freeUntil = 1; return; }  // (2.0.15) back now
            uint64_t ms = 120000;
            const char* q = arg;
            if (arg && *arg) { uint64_t v = 0; for (; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v >= 5000) ms = v; }
            // (2.0.50) "ms,far m,stay": back once you're further than far (default 90 m); stay = your getting in a
            // car doesn't end it (GoOver), and up to 30 minutes
            float far = 90.f; bool stay = false;
            if (q && *q == ',') { float f = parseF(q + 1); if (f >= 10.f && f <= 1000.f) far = f; }
            if (arg) for (const char* r = arg; *r; ++r) if (r[0] == 's' && r[1] == 't' && r[2] == 'a' && r[3] == 'y') { stay = true; break; }
            if (ms > (stay ? 1800000ull : 600000ull)) ms = stay ? 1800000ull : 600000ull;
            c->freeUntil = nowMs() + ms; c->freeFar = far; c->freeStay = stay; c->freeArmed = false;
            leaveGroup(p);
        }
    } else if (sstarts(name, "come_along")) {
        if (Companion* c = findComp(p)) {
            c->freeUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { joinGroup(p, group); }
            c->waiting = false; followTask(p, me, 0);
        }
    } else if (sstarts(name, "wait") || sstarts(name, "stand_still")) {
        TASK::TASK_STAND_STILL(p, 15000);
    } else if (sstarts(name, "face")) {
        if (nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 3000);
    } else if (sstarts(name, "approach")) {
        // walk over; run only when asked (arg "run")
        if (nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(p, t, -1, 2.0f, sstarts(arg, "run") ? 2.0f : 1.0f);
    } else if (sstarts(name, "calm_down")) {
        // Talked down: stop fighting, and ignore the fight around them for a while (the companion sends
        // "unblock" later) so they don't jump straight back in.
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
        if (nativeOk(N_TURN_TO_FACE)) turnToFace(p, t, 4000);
    } else if (sstarts(name, "unblock")) {
        if (!findComp(p) && nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, FALSE);
    } else if (sstarts(name, "sit")) {
        // the nearest seat-like scenario point (chairs, benches, bar stools...) within 8 m
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (nativeOk(N_NEAREST_SCENARIO)) TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 8.f, -1, FALSE, TRUE, FALSE, FALSE);
    } else if (sstarts(name, "stand")) {
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    } else if (sstarts(name, "goto")) {
        Vector3 d = parseXYZ(arg);
        bool runIt = false;  // (1.16.2) "x,y,z,run": run there; walking otherwise
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        if (nativeOk(N_GO_ANY_MEANS)) { TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, runIt ? 2.0f : 1.2f, Entity{}, FALSE, 786603u, -1.f); PED::SET_PED_KEEP_TASK(p, TRUE); }
    } else if (sstarts(name, "drive_us")) {
        // (1.15) the NPC riding with the player takes the wheel of the player's car and drives them there:
        // the player moves to the NPC's seat, the NPC to the driver's seat, then drives (car stopped first)
        Vector3 d = parseXYZ(arg);
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (!veh.valid() || PED::GET_VEHICLE_PED_IS_USING(p, FALSE) != veh || !nativeOk(N_SEAT_PED) || !nativeOk(N_INTO_VEH)) return;
        if (ENTITY::GET_ENTITY_SPEED(veh) > 4.f) return;  // only once the car has (nearly) stopped
        if (vh::invoke<Entity>(N_SEAT_PED, veh, -1) != p) {
            int npcSeat = -2;
            for (int seat = 0; seat < 8; ++seat) if (vh::invoke<Entity>(N_SEAT_PED, veh, seat) == p) { npcSeat = seat; break; }
            if (npcSeat < 0) return;
            vh::invoke<void>(N_INTO_VEH, p, veh, -1);
            vh::invoke<void>(N_INTO_VEH, me, veh, npcSeat);
        }
        if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, 20.f, veh, TRUE, 786603u, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "drop_weapon")) {
        // (1.15) take the weapon in hand away from p (giving it to someone): by its GUID, the game's own remove.
        // Replies {"t":"weapon","from":p,"hash":...,"ok":...} so ViceNet knows what it was.
        uint32_t wh = 0; bool ok = false;
        Entity giver = sstarts(arg, "player") ? me : p;  // "player": the player hands theirs to p
        if (nativeOk(N_CUR_WEAPON)) {
            alignas(16) uint64_t hb[2] = {0, 0};
            vh::invoke<bool>(N_CUR_WEAPON, giver, reinterpret_cast<Any>(hb), 0, FALSE);
            wh = uint32_t(hb[0]);
        }
        // (2.0.18) an NPC handing the player their gun: they drop it at the player's feet (the game's own drop,
        // DROP_PED_WEAPON), so the player can pick it up. The player can't arm an NPC that way (no native puts a
        // weapon into a ped's loadout here), so that direction stays ViceNet's ledger only.
        if (giver != me && wh && nativeOk(N_DROP_WEAPON) && ENTITY::DOES_ENTITY_EXIST(giver)) {
            vh::invoke<void>(N_DROP_WEAPON, giver, FALSE, FALSE);
            ok = true;
        }
        // (2.0.20) the player hands their gun over: it goes into the player's hands-empty state first, then out
        // of the player's inventory a moment later (REMOVE_WEAPON_FROM_PED, the game's own queued removal, never
        // the weapon object in hand)
        if (giver == me && wh && wh != joaat("weapon_unarmed") && nativeOk(N_REMOVE_WEAPON)) {
            WEAPON::SET_CURRENT_PED_WEAPON(me, joaat("weapon_unarmed"), TRUE, 0, FALSE, FALSE, 0);
            g_pendRm.ped = me; g_pendRm.w = wh; g_pendRm.at = nowMs() + 800;
            ok = true;
        }
        // (2.0.10) NOT removed any more: taking the weapon object out of someone's hands while they hold it
        // crashed the game ~10 s later (the game still referenced it), and there's no native here that can put
        // it into the receiver's loadout anyway. The weapon is only read (which gun it is) for ViceNet's ledger.
        (void)ok;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("weapon"); o.key("from"); if (giver == me) o.str("player"); else o.id(giver); o.key("to"); o.id(p); o.ki("hash", int64_t(wh)); o.kb("ok", ok); o.ch('}');
        sendLine();
    } else if (sstarts(name, "shoot_air")) {
        // (2.0.20) warning shots into the air above them (SET_PED_SHOOTS_AT_COORD, the game's default pattern)
        if (nativeOk(N_SHOOT_AT) && WEAPON::IS_PED_ARMED(p, 2)) {
            Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
            float h = ENTITY::GET_ENTITY_HEADING(p) * 0.0174533f;  // heading 0 = north (+y), counter-clockwise
            Vector3 at; at.x = c.x - fsin(h) * 4.f; at.y = c.y + fsin(h + 1.5707963f) * 4.f; at.z = c.z + 25.f;
            vh::invoke<void>(N_SHOOT_AT, p, at, 1800, 0u, TRUE);
        }
    } else if (sstarts(name, "drop_gun")) {
        // (2.0.20) drops the gun in their hands (surrendering, backing down): DROP_PED_WEAPON
        if (nativeOk(N_DROP_WEAPON)) vh::invoke<void>(N_DROP_WEAPON, p, FALSE, FALSE);
    } else if (false) {
    } else if (sstarts(name, "drive_to")) {
        // drive there in the car they're in, or get in the closest car first
        Vector3 d = parseXYZ(arg);
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (!veh.valid() && nativeOk(N_CLOSEST_VEH)) {
            veh = VEHICLE::GET_CLOSEST_VEHICLE(ENTITY::GET_ENTITY_COORDS(p, FALSE), 25.f, 0, 70);
            // (1.26) never the player's car (or one with someone at the wheel): that's the player's, not theirs
            Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
            Entity lastMine = nativeOk(0xF4F4E615D069188Dull) ? PLAYER::GET_PLAYERS_LAST_VEHICLE() : Entity{};
            if (veh.valid() && (veh == mine || veh == lastMine)) veh = Entity{};
            if (veh.valid() && nativeOk(N_SEAT_PED)) { Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1); if (drv.valid()) veh = Entity{}; }
        }
        if (veh.valid() && nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, 18.f, veh, TRUE, 786603u, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        } else if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, 1.2f, Entity{}, FALSE, 786603u, -1.f);
        }
    } else if (sstarts(name, "car_follow")) {
        // get in a car (theirs, or the closest one) and follow the player's car
        Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        // (2.0.6) the companion can name the car (their own, just spawned)
        if (!veh.valid() && target.valid() && target != me && ENTITY::DOES_ENTITY_EXIST(target) && ENTITY::IS_ENTITY_A_VEHICLE(target)) veh = target;
        if (!veh.valid() && nativeOk(N_CLOSEST_VEH)) {
            veh = VEHICLE::GET_CLOSEST_VEHICLE(ENTITY::GET_ENTITY_COORDS(p, FALSE), 30.f, 0, 70);
            if (veh.valid() && veh == mine) veh = Entity{};
        }
        if (!veh.valid()) return;
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            if (nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(p, veh, -1, -1, 2.0f, 1);  // (2.0.34b) -1: a timeout warps them into the seat
            g_pendingFollow.ped = p; g_pendingFollow.veh = veh; g_pendingFollow.until = nowMs() + 25000;
        } else {
            driveAfter(p);  // (2.0.38) already in: after the player like FollowInCar
        }
    } else if (sstarts(name, "drive_after")) {
        driveAfter(p, arg);
    } else if (sstarts(name, "unstick")) {
        // (2.0.36) crashed / wedged: back up for a moment (temp action 3 = brake and reverse, as in GTA V's list;
        // the arg is how long, ms), then the next drive order takes them on
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        int ms = (arg && *arg >= '0' && *arg <= '9') ? int(parseI(arg)) : 1800;
        if (ms < 500 || ms > 5000) ms = 1800;
        if (veh.valid() && PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && nativeOk(N_TEMP_ACTION))
            vh::invoke<void>(N_TEMP_ACTION, p, veh, 3, ms);
        for (auto& c : g_chase) if (c.ped == p) { c.next = nowMs() + uint64_t(ms); c.mode = 0; }  // back up first, then a fresh drive task
    } else if (sstarts(name, "board_last_car")) {
        // (2.0.32) WaitInCar: back into the last car they were in (theirs at the wheel; the player's as a
        // passenger) and wait there; out of the follow loop until ComeAlong
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, TRUE);  // true: the last vehicle
        if (!veh.valid() || !ENTITY::DOES_ENTITY_EXIST(veh) || !nativeOk(N_ENTER_VEHICLE)) return;
        if (Companion* c = findComp(p)) { c->busyUntil = nowMs() + 1800000; c->leash = 1000.f; leaveGroup(p); }
        bool already = PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(p, FALSE) == veh;
        if (!already) {
            Entity playersLast = PED::GET_VEHICLE_PED_IS_USING(me, TRUE);
            int seat = -2;
            if (playersLast != veh && nativeOk(N_SEAT_PED)) {
                Entity d = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
                if (!d.valid() || !ENTITY::DOES_ENTITY_EXIST(d)) seat = -1;
            }
            TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
            TASK::TASK_ENTER_VEHICLE(p, veh, -1, seat, 1.0f, 1);
        }
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "place")) {
        Vector3 d = parseXYZ(arg);
        if (nativeOk(N_SET_COORDS)) ENTITY::SET_ENTITY_COORDS(p, d, FALSE, FALSE, FALSE, FALSE, 0.f);
        // (1.16.2) a moved ped can come out hidden: visible and opaque again for the next seconds
        ENTITY::SET_ENTITY_VISIBLE(p, TRUE);
        ENTITY::RESET_ENTITY_ALPHA(p);
        g_reshow = p; g_reshowUntil = nowMs() + 4000;
    } else if (sstarts(name, "clear") || sstarts(name, "stop_emote")) {
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
    } else if (sstarts(name, "switch_seat") || sstarts(name, "to_driver")) {
        // (2.0.6) move within the car they're in: another free passenger seat, or the driver's seat (when free)
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (!veh.valid() || !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || !nativeOk(N_SEAT_PED) || !nativeOk(N_INTO_VEH)) return;
        if (sstarts(name, "to_driver")) {
            Entity d = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
            if (d == p || (d.valid() && ENTITY::DOES_ENTITY_EXIST(d))) return;
            if (vh::invoke<Entity>(N_SEAT_PED, veh, 0) == p && nativeOk(N_SHUFFLE)) TASK::TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT(p, veh, 0);
            else vh::invoke<void>(N_INTO_VEH, p, veh, -1);
            return;
        }
        int cur = -3;
        for (int seat = -1; seat < 8; ++seat) if (vh::invoke<Entity>(N_SEAT_PED, veh, seat) == p) { cur = seat; break; }
        int want = (arg && *arg >= '0' && *arg <= '9') ? int(parseI(arg)) : -3;
        int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 3;
        if (maxp < 1 || maxp > 15) maxp = 3;
        auto freeSeat = [&](int i) { return !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid(); };
        if (want < 0 || want >= maxp || !freeSeat(want)) {
            want = -3;
            for (int k = 1; k <= maxp && want == -3; ++k) { int i = (cur + k + maxp) % maxp; if (i != cur && freeSeat(i)) want = i; }
        }
        if (want == -3 || want == cur) return;
        if (cur == 0 && want == -1 && nativeOk(N_SHUFFLE)) TASK::TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT(p, veh, 0);
        else vh::invoke<void>(N_INTO_VEH, p, veh, want);
    } else if (sstarts(name, "leave_vehicle")) {
        TASK::TASK_LEAVE_ANY_VEHICLE(p, 0, 0);
    } else if (sstarts(name, "go_inside")) {
        uint64_t ms = 60000;
        if (arg && *arg) { uint64_t v = 0; for (const char* q = arg; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v) ms = v; }
        goInside(p, ms);
    } else if (sstarts(name, "come_out")) {
        for (auto& x : g_inside) if (x.ped.valid() && x.ped == p) comeOutside(x);
    } else if (sstarts(name, "busy")) {
        // (1.26) "ms,leash": a follower/bodyguard is busy with another action for ms (free within leash metres)
        if (Companion* c = findComp(p)) {
            if (arg && sstarts(arg, "end")) { if (c->freeUntil) c->freeUntil = 1; return; }  // (2.0.15) back now
            uint64_t ms = 120000; float leash = 100.f;
            if (arg && *arg) {
                uint64_t v = 0; const char* q = arg; for (; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0');
                if (v >= 5000) ms = v;
                if (*q == ',') { int l = 0; for (++q; *q >= '0' && *q <= '9'; ++q) l = l * 10 + (*q - '0'); if (l >= 10 && l <= 1000) leash = float(l); }
            }
            if (ms > 1800000) ms = 1800000;
            c->busyUntil = nowMs() + ms; c->leash = leash;
            leaveGroup(p);
        }
    } else if (sstarts(name, "unbusy")) {
        if (Companion* c = findComp(p)) c->busyUntil = nowMs();  // ends on the next pass
    } else if (sstarts(name, "step_out")) {
        // (1.25) get out and wait beside the car; a follower stays yours (maintainComps keeps them out for arg ms)
        uint64_t ms = 300000;
        if (arg && *arg) { uint64_t v = 0; for (const char* q = arg; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v >= 10000) ms = v; }
        if (ms > 600000) ms = 600000;
        if (Companion* c = findComp(p)) {
            c->outUntil = nowMs() + ms;
            c->nextHold = nowMs() + 4000; // let them climb out first
            leaveGroup(p);
        }
        TASK::TASK_LEAVE_ANY_VEHICLE(p, 0, 0);
    } else if (sstarts(name, "enter_vehicle")) {
        if (Companion* c = findComp(p)) { c->outUntil = 0; c->busyUntil = 0; Entity group = PED::GET_PED_GROUP_INDEX(me); if (group.valid()) joinGroup(p, group); }
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (veh.valid() && nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(p, veh, -1, 0, 2.0f, 1);
    } else if (sstarts(name, "call_police")) {
        int lvl = PLAYER::GET_PLAYER_WANTED_LEVEL(me);
        if (nativeOk(N_RAISE_WANTED)) PLAYER::VI_RAISE_PLAYER_WANTED_LEVEL(me, lvl < 1 ? 1 : lvl);
    } else if (sstarts(name, "knock_off_prop")) {
        if (nativeOk(N_KNOCK_OFF_PROP)) PED::KNOCK_OFF_PED_PROP(p, FALSE, FALSE, FALSE, FALSE);
    } else if (sstarts(name, "add_money")) {
        // 1.3.1: GET_PED_MONEY faults on some peds in this build (ViceHook.log, 2026-12-08), and a native that
        // faults half-way can leave the game stuck (black screen). Money is ViceNet's ledger only.
    } else if (sstarts(name, "keep")) {
        markOurs(p);
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
    } else if (sstarts(name, "release")) {
        if (!findComp(p)) { Entity q = p; ENTITY::SET_PED_AS_NO_LONGER_NEEDED(reinterpret_cast<Any>(&q)); }
    } else if (sstarts(name, "use_near")) {
        // (1.19) "x,y,z": the game's nearest free activity point there (the bench/wall/bar someone else is using)
        Vector3 c = parseXYZ(arg);
        if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 6.f, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(p, TRUE); }
        // (2.0.54) ",<ms>" after the coordinates: an emote that needs a wall / seat - held like one played in place
        int commas = 0;
        for (const char* q = arg; *q; ++q) if (*q == ',' && ++commas == 3) { int ms = int(parseI(q + 1)); if (ms > 0) emoteHoldSet(p, uint64_t(ms)); break; }
    } else if (sstarts(name, "seat_near")) {
        // (1.17) FindSeat: the nearest seat-like scenario point within 30 m (the game picks the closest point it
        // has: a chair, a bench, a stool; where there's none, maybe a wall to lean on)
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 30.f, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(p, TRUE); }
    } else if (sstarts(name, "park")) {
        // (2.0.9) pull over and stop: brake until stopped (temp action 6 = brake until the time runs out), so a
        // driver who's arrived stops on the street instead of rolling on into the place
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (veh.valid() && nativeOk(N_TEMP_ACTION)) {
            vh::invoke<void>(N_TEMP_ACTION, p, veh, 6, 6000);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "relocate_car")) {
        // (2.0.34) a companion's car that's been stuck far away out of sight: the car (with them at the wheel) is
        // moved to a road node out of view behind the player ("x,y,z"), turned toward the player
        Vector3 d = parseXYZ(arg);
        Vector3 pc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
        float hdg = fatan2(-(pc.x - d.x), pc.y - d.y);  // radians, 0 = north, counter-clockwise
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (!veh.valid() || !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || !nativeOk(N_SET_COORDS)) return;
        ENTITY::SET_ENTITY_COORDS(veh, d, FALSE, FALSE, FALSE, FALSE, 0.f);
        constexpr uint64_t kHeadingSet = 0xBA3B9AE430D463F9ull;  // SET_ENTITY_HEADING (radians in this build)
        if (nativeOk(kHeadingSet)) vh::invoke<void>(kHeadingSet, veh, hdg);
        for (auto& c : g_chase) if (c.ped == p) { c.mode = 0; c.next = nowMs() + 800; }  // (2.0.42) a fresh drive order once set down
    } else if (sstarts(name, "drive_car")) {
        // (1.21) "x,y,z[,stop m]": drive the car they're in there and stop at the wheel (no getting out to walk
        // the last bit, like the any-means task does); not in a car: walk there
        Vector3 d = parseXYZ(arg);
        float stop = 8.f;
        int commas = 0;
        bool fast = false;
        for (const char* q = arg; *q; ++q) if (*q == ',' && ++commas == 3) { stop = parseF(q + 1); break; }
        for (const char* q = arg; *q; ++q) if (q[0] == 'f' && q[1] == 'a' && q[2] == 's' && q[3] == 't') { fast = true; break; }
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (veh.valid() && nativeOk(N_DRIVE_TO_COORD)) {
            // (2.0.40) ",fast": on their way to you right now (a pick-up, a visit) - quicker, round traffic, through
            // lights, shortcuts, lane changes (no wrong way); else the calm everyday driving (with you aboard)
            constexpr int kHurry = 4 | 8 | 16 | 32 | 262144 | 524288;
            if (fast) {
                if (nativeOk(N_DRIVER_ABILITY)) vh::invoke<void>(N_DRIVER_ABILITY, p, 1.0f);
                if (nativeOk(N_DRIVER_AGGR)) vh::invoke<void>(N_DRIVER_AGGR, p, 0.7f);
            }
            vh::invoke<void>(N_DRIVE_TO_COORD, p, veh, d, fast ? 30.f : 18.f, 1, 0u, fast ? kHurry : 786603, stop < 2.f ? 2.f : stop, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        } else if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, veh.valid() ? 18.f : 1.2f, veh, veh.valid(), 786603u, -1.f);
        }
    } else if (sstarts(name, "ride_in")) {
        // (1.21) get in a car as a passenger: the target is the vehicle; "run" hurries
        if (!target.valid() || !ENTITY::DOES_ENTITY_EXIST(target) || !nativeOk(N_ENTER_VEHICLE)) return;
        bool runIt = false;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        TASK::TASK_ENTER_VEHICLE(p, target, -1, -2, runIt ? 2.0f : 1.0f, 1);  // -2: any free passenger seat
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "take_car") || sstarts(name, "jack_car")) {
        // (1.17) GoToNearestCar / HijackNearestCar: the target is the vehicle (the companion picked it). Taking a
        // car: walk (or run) over and get in the driver's seat. Jacking: run over and pull whoever drives out.
        if (!target.valid() || !ENTITY::DOES_ENTITY_EXIST(target) || !nativeOk(N_ENTER_VEHICLE)) return;
        bool jack = sstarts(name, "jack_car");
        bool runIt = jack;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        TASK::TASK_ENTER_VEHICLE(p, target, -1, -1, runIt ? 2.0f : 1.0f, jack ? 9 : 1);  // 1 resume if interrupted, 8 jack anyone
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "scenario")) {
        // arg: "<hash>:<ms>"
        uint32_t h = uint32_t(parseI(arg));
        int ms = 10000;
        for (const char* q = arg; *q; ++q) if (*q == ':') { ms = int(parseI(q + 1)); break; }
        if (h) {
            TASK::TASK_START_SCENARIO_IN_PLACE_HASH(p, h, ms, TRUE, 0, -1.0f, FALSE);
            emoteHoldSet(p, uint64_t(ms < 3000 ? 3000 : ms));  // (2.0.54) nothing re-tasks them meanwhile
        }
    }
}

// ---------------------------------------------------------------- packages (SkyrimNet-style short-term behaviour)
// The companion owns the package list and its timers; the plugin carries out what a package means:
//   talk   - stop, face the partner, and follow them at conversation distance if they walk off
//   hold   - stand still where you are
//   follow - follow the target (another NPC or the player)
// "PKG <ped> clear" ends it: the ped goes back to its own life. Companions keep following the player.
struct Pkg { Entity ped, target; char kind = 0; uint64_t nextTask = 0; bool scen = false; bool run = false; bool busy = false; uint64_t freshUntil = 0; };
Pkg g_pkg[16];

Pkg* findPkg(const Entity& p) {
    for (auto& k : g_pkg) if (k.ped.valid() && k.ped == p) return &k;
    return nullptr;
}

// standingFree (1.16.2): on their feet and not in the middle of something (a scenario like sitting on a lounger or
// a bench, lying down, a ragdoll, a vehicle). Only such people are interrupted to face or walk to who they talk to;
// everyone else keeps their animation and talks from where they are.
constexpr uint64_t N_ACTIVE_SCENARIO = 0x7D37D33C55ECA06Bull, N_LYING_DOWN = 0xDD4463DDB0170BA1ull, N_ON_FOOT = 0x4C80A64DFE011982ull;
bool standingFree(const Entity& p) {
    if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || PED::IS_PED_RAGDOLL(p)) return false;
    if (nativeOk(N_USING_SCENARIO) && PED::IS_PED_USING_ANY_SCENARIO(p, FALSE)) return false;
    if (nativeOk(N_ON_FOOT) && !vh::invoke<bool>(N_ON_FOOT, p)) return false;
    return true;
}

// Head look (1.16.3): whoever talks turns their head to who they talk to, without stopping what they do (a seated
// or lying ped keeps the animation). TASK_LOOK_AT_ENTITY is found by name (VI's hashes differ from V's); if this
// build doesn't have it, the head IK target is used. HEADLOOK 0|1 from the companion.
bool g_headLook = true, g_lookNamed = false;
uint64_t g_nLookAt;
constexpr uint64_t N_SET_IK_TARGET = 0x903113263CD8863Eull, N_HEAD_IK = 0xD3AACF233EE3E7F6ull, N_CLEAR_LOOK = 0x4E646976F07FB0E2ull;
void headLook(const Entity& p, const Entity& t) {
    if (!g_headLook || !p.valid() || !t.valid() || p == t) return;
    if (!g_lookNamed) {
        g_lookNamed = true;
        g_nLookAt = resolveName("TASK_LOOK_AT_ENTITY");
        if (!g_nLookAt) g_nLookAt = resolveName("TASK::TASK_LOOK_AT_ENTITY");
    }
    if (g_nLookAt && nativeOk(g_nLookAt)) { vh::invoke<void>(g_nLookAt, p, t, 3500, 0, 2); return; }
    if (nativeOk(N_SET_IK_TARGET)) {
        if (nativeOk(N_HEAD_IK)) PED::SET_PED_CAN_HEAD_IK(p, TRUE);
        PED::SET_IK_TARGET(p, 1 /* head */, t, -1, v3(0.f, 0.f, 0.65f), 0, 250, 250);
    }
}
void headLookClear(const Entity& p) {
    if (g_nLookAt && nativeOk(N_CLEAR_LOOK) && p.valid() && ENTITY::DOES_ENTITY_EXIST(p)) TASK::TASK_CLEAR_LOOK_AT(p);
}

void pkgApply(const Entity& p, const char* kind, const Entity& target, bool run) {
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
    if (pedProtected(p)) return;
    Pkg* k = findPkg(p);
    if (!k) for (auto& x : g_pkg) if (!x.ped.valid()) { k = &x; break; }
    if (!k) return;
    bool fresh = !k->ped.valid();
    k->ped = p; k->target = target; k->kind = kind[0]; k->nextTask = 0; k->run = run;
    if (fresh) k->freshUntil = nowMs() + 6000;
    if (fresh) {
        k->busy = !standingFree(p);
        k->scen = k->busy;
        // A walking or standing ped stops; a seated, lying or busy one keeps doing what they do.
        // (1.27) someone already still (sitting on something the game doesn't call a scenario, standing around)
        // isn't touched either: only walkers are stopped
        if (!findComp(p) && !k->busy && !emoting(p) && ENTITY::GET_ENTITY_SPEED(p) > 0.4f) TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        else if (!findComp(p) && ENTITY::GET_ENTITY_SPEED(p) <= 0.4f) k->busy = k->scen = true;
    }
}

void pkgClear(const Entity& p) {
    Pkg* k = findPkg(p);
    if (!k) return;
    headLookClear(p);
    if (ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && !findComp(p) &&
        !PED::IS_PED_IN_COMBAT(p, Entity{}) && !k->scen && !emoting(p) && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        TASK::TASK_WANDER_STANDARD(p, 10.f, 10);
    }
    *k = Pkg{};
}

void maintainPkgs(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    for (auto& k : g_pkg) {
        if (!k.ped.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(k.ped) || PED::IS_PED_DEAD_OR_DYING(k.ped, TRUE)) { k = Pkg{}; continue; }
        if (PED::IS_PED_IN_COMBAT(k.ped, Entity{})) continue;  // combat wins
        if (emoting(k.ped)) {  // (2.0.54) mid-emote: only the head turns
            if (k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target) && now >= k.nextTask) { k.nextTask = now + 1500; headLook(k.ped, k.target); }
            continue;
        }
        if (findComp(k.ped) && k.kind != 'h') {
            // (1.23) a follower talking to someone keeps following, but turns their head to them (and, standing
            // still next to you, turns to face them): before, followers never looked at the NPC they talked to
            if (k.kind == 't' && now >= k.nextTask && k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target)) {
                k.nextTask = now + 1500;
                float dd = dist3(ENTITY::GET_ENTITY_COORDS(k.ped, FALSE), ENTITY::GET_ENTITY_COORDS(k.target, FALSE));
                if (dd < 25.f) headLook(k.ped, k.target);
                if (dd < 8.f && ENTITY::GET_ENTITY_SPEED(k.ped) < 0.3f && !PED::IS_PED_IN_ANY_VEHICLE(k.ped, FALSE, FALSE, FALSE) && nativeOk(N_TURN_TO_FACE))
                    turnToFace(k.ped, k.target, 1500);
            }
            continue;
        }
        if (now < k.nextTask || PED::IS_PED_IN_ANY_VEHICLE(k.ped, FALSE, FALSE, FALSE)) continue;
        Entity t = (k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target)) ? k.target : me;
        float d = dist3(ENTITY::GET_ENTITY_COORDS(k.ped, FALSE), ENTITY::GET_ENTITY_COORDS(t, FALSE));
        k.nextTask = now + 1500;
        // (1.27) sitting, lying or in a scenario (checked every pass, not just when the package started): they
        // stay as they are and only turn their head; nobody is made to stand up to talk
        if (!k.busy && !standingFree(k.ped)) { k.busy = true; k.scen = true; }
        if (k.kind == 'h') {
            if (d < 25.f) headLook(k.ped, t);
            if (k.busy) { k.nextTask = now + 3000; continue; }
            TASK::TASK_STAND_STILL(k.ped, 2500);
        } else if (k.kind == 'f') {
            if (nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(k.ped, t, -1, 2.5f, d > 12.f || k.run ? 2.0f : 1.0f);
        } else if (k.kind == 't') {
            if (d < 25.f) headLook(k.ped, t);
            if (k.busy) { k.nextTask = now + 3000; continue; }  // sitting, lying, in a scenario: keep it
            if (d < 4.f) { k.nextTask = now + 3000; continue; }   // (1.27) close enough: the head turn is enough
            if (d > 10.f) {
                // (1.31) far: they don't chase anyone (a dismissed follower kept "following" through this);
                // only when the conversation just started and the other one is still close enough to talk to
                if (now < k.freshUntil && d < 25.f && nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(k.ped, t, -1, 2.0f, k.run ? 2.0f : 1.0f);
            } else {
                if (nativeOk(N_TURN_TO_FACE)) turnToFace(k.ped, t, 2000);
                k.nextTask = now + 2500;
            }
        }
    }
}

void vnLog(const char* s) { if (g_host) g_host->log(g_host->ctx, VISE_LOG_INFO, vise_str_view_t{s, slen(s)}); }

// ---------------------------------------------------------------- spawning (1.19)

// VISE gives plugins no spawner. This is ViceHook's spawner (github.com/0x000NULL/vicehook, src/spawn.cpp, MIT,
// (c) its authors; docs/SPAWNING.md), run on VISE's tick instead of a ViceHook fiber: GTA VI creates peds and
// vehicles through async natives that return a task; the call needs the token the *calling* script program uses
// for the game's create task type, and the task is pinned until it's done (a few frames), then the entity is read
// out of it. Addresses are for build 1.0.2.1 only. Every step is guarded: a failure answers "spawn failed: why",
// it never takes the game down on purpose. When ViceHook.dll itself is in the process, its own spawnPed is used
// through a ViceHook script fiber instead (vhsFiberMain).
constexpr uint32_t kVhsBuild = 1794606036u;
constexpr size_t kVhsPinRva = 0x381A110, kVhsUnpinRva = 0x205D410;
constexpr uint64_t kVhsVehTask = 0xB160382E3F59FF92ull, kVhsPedTask = 0x50C400F33D4A0D55ull;
constexpr uint64_t kVhsCreateVeh = 0xE964952958DEF7B3ull, kVhsCreatePed = 0x84FAC91ED5FE7B56ull;

uint8_t* g_vhsBase; bool g_vhsBaseLooked; int g_vhsSlot = -1;

struct VhsUStr { uint16_t len, max; uint32_t pad; const wchar_t* buf; };
bool vhsPrefix(const VhsUStr* u, const char* p) {
    if (!u || !u->buf) return false;
    size_t n = slen(p);
    if (u->len / 2 < n) return false;
    for (size_t i = 0; i < n; ++i) {
        wchar_t c = u->buf[i];
        if (c >= 'A' && c <= 'Z') c = wchar_t(c + 32);
        if (c != wchar_t(p[i])) return false;
    }
    return true;
}
// the game image: a loaded module of this build (PE timestamp) of at least 64 MB, or one named like the layers
// name it (larp-image-*, victory-image-*, darner-image-*). Walks the loader's list (no psapi).
uint8_t* vhsGameBase() {
    if (g_vhsBaseLooked) return g_vhsBase;
    g_vhsBaseLooked = true;
    uint64_t peb = __readgsqword(0x60);
    uint64_t ldr = 0;
    if (!readable(peb + 0x18, 8)) return nullptr;
    ldr = *reinterpret_cast<uint64_t*>(peb + 0x18);
    if (!readable(ldr + 0x10, 16)) return nullptr;
    uint64_t head = ldr + 0x10, e = *reinterpret_cast<uint64_t*>(head);
    uint32_t bestSize = 0;
    for (int guard = 0; e && e != head && guard < 4096; ++guard) {
        if (!readable(e, 0x70)) break;
        uint8_t* base = *reinterpret_cast<uint8_t**>(e + 0x30);
        uint32_t size = *reinterpret_cast<uint32_t*>(e + 0x40);
        const VhsUStr* name = reinterpret_cast<const VhsUStr*>(e + 0x58);
        bool named = vhsPrefix(name, "larp-image-") || vhsPrefix(name, "victory-image-") || vhsPrefix(name, "darner-image-") ||
                     vhsPrefix(name, "game_scarlett_master");
        bool stamp = false;
        if (base && readable(uint64_t(base), 0x40)) {
            uint32_t lfa = *reinterpret_cast<uint32_t*>(base + 0x3C);
            if (lfa < 0x1000 && readable(uint64_t(base) + lfa, 0x10)) stamp = *reinterpret_cast<uint32_t*>(base + lfa + 8) == kVhsBuild;
        }
        if ((named || stamp) && size >= (64u << 20) && size > bestSize) { g_vhsBase = base; bestSize = size; }
        e = *reinterpret_cast<uint64_t*>(e);
    }
    return g_vhsBase;
}
bool vhsInGame(uint64_t p) {
    uint8_t* b = vhsGameBase();
    if (!b || p < uint64_t(b)) return false;
    uint32_t lfa = *reinterpret_cast<uint32_t*>(b + 0x3C);
    uint32_t size = *reinterpret_cast<uint32_t*>(b + lfa + 0x50);  // OptionalHeader.SizeOfImage
    return p < uint64_t(b) + size;
}
uint8_t* vhsBlockAt(int slot) {
    uint64_t a = __readgsqword(0x58) + uint64_t(slot) * 8;
    if (!readable(a, 8)) return nullptr;
    return *reinterpret_cast<uint8_t**>(a);
}
typedef uint64_t (*VhsProgFn)(uint64_t);
uint64_t vhsProgramVia(int slot) {
    uint8_t* blk = vhsBlockAt(slot);
    if (!blk || !readable(uint64_t(blk) + 0x1478, 8)) return 0;
    uint64_t ctx = *reinterpret_cast<uint64_t*>(blk + 0x1478);
    if (!ctx || !readable(ctx, 8)) return 0;
    uint64_t vt = *reinterpret_cast<uint64_t*>(ctx);
    if (!vhsInGame(vt) || !readable(vt + 0x20, 8)) return 0;
    uint64_t f4 = *reinterpret_cast<uint64_t*>(vt + 0x20);
    if (!vhsInGame(f4)) return 0;
    uint64_t prog = 0;
    __try { prog = reinterpret_cast<VhsProgFn>(f4)(ctx); } __except (1) { return 0; }
    if (!prog || !readable(prog + 0x144, 12)) return 0;
    uint32_t count = *reinterpret_cast<uint32_t*>(prog + 0x144);
    uint64_t tab = *reinterpret_cast<uint64_t*>(prog + 0x148);
    if (!count || !readable(tab, 24)) return 0;
    return prog;
}
uint64_t vhsProgram() {
    if (g_vhsSlot >= 0) if (uint64_t p = vhsProgramVia(g_vhsSlot)) return p;
    for (int k = 0; k < 128; ++k) if (uint64_t p = vhsProgramVia(k)) { g_vhsSlot = k; return p; }
    return 0;
}
uint32_t vhsTokenFor(uint64_t typeHash) {
    uint64_t prog = vhsProgram();
    if (!prog) return 0;
    uint32_t count = *reinterpret_cast<uint32_t*>(prog + 0x144);
    uint64_t tab = *reinterpret_cast<uint64_t*>(prog + 0x148);
    for (uint32_t i = 0; i < count && i < 64; ++i) {
        uint64_t ent = tab + i * 24ull;
        if (!readable(ent, 24)) continue;
        uint64_t mod = *reinterpret_cast<uint64_t*>(ent);
        uint32_t base = *reinterpret_cast<uint32_t*>(ent + 16), end = *reinterpret_cast<uint32_t*>(ent + 20);
        if (!readable(mod + 0x30, 8) || end <= base || end - base > 200000) continue;
        uint64_t recs = *reinterpret_cast<uint64_t*>(mod + 0x30);
        for (uint32_t k = 0; k < end - base; ++k) {
            uint64_t r = recs + k * 136ull + 0x10;
            if ((k & 511) == 0 && !readable(recs + k * 136ull, 136ull * ((end - base - k) < 512 ? (end - base - k) : 512))) break;
            if (*reinterpret_cast<uint64_t*>(r) == typeHash) return base + k;
        }
    }
    return 0;
}
typedef void (*VhsEngineFn)(void*, void*);
uint32_t vhsEngine(size_t rva, void* a, void* b) {
    uint8_t* base = vhsGameBase();
    if (!base) return 1;
    __try { reinterpret_cast<VhsEngineFn>(base + rva)(a, b); return 0; } __except (1) { return 2; }
}
uint64_t vhsResolve(uint32_t handle) {
    if (g_vhsSlot < 0) vhsProgram();
    uint8_t* blk = g_vhsSlot >= 0 ? vhsBlockAt(g_vhsSlot) : nullptr;
    if (!blk || !readable(uint64_t(blk) + 0x1470, 8)) return 0;
    uint8_t* ctx = *reinterpret_cast<uint8_t**>(blk + 0x1470);
    if (!ctx || !readable(uint64_t(ctx) + 0x1610, 16)) return 0;
    uint64_t slots = *reinterpret_cast<uint64_t*>(ctx + 0x1610);
    uint32_t stride = *reinterpret_cast<uint32_t*>(ctx + 0x161C);
    uint64_t at = slots + ((handle >> 4) & 0xFFFFFF) * uint64_t(stride);
    if (!readable(at, 8)) return 0;
    return *reinterpret_cast<uint64_t*>(at) & 0x00FFFFFFFFFFFFFFull;
}

struct VhsJob { char req[40]; bool veh, active, pinned, viaVH; uint64_t holder[4]; int frames; uint64_t key; float x, y, z, h; char why[96];
    bool vise; int vstage; Entity before[8]; int nBefore; uint64_t vUntil; };  // vise: VISE::_CREATE_PED/_VEHICLE (2.0.28)
VhsJob g_vhsJobs[6];

void vhsReply(VhsJob& j, bool ok, const Entity& out, const char* why) {
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str(j.veh ? "spawnedveh" : "spawned"); o.key("req"); o.str(j.req); o.kb("ok", ok);
    o.key("id"); if (ok) o.id(out); else o.str("");
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
    j.active = false;
}

// (2.0.28) VISE's own create natives, VISE::_CREATE_PED and VISE::_CREATE_VEHICLE (registered on 1.0.2.1 only;
// looked up by name). They queue the spawn and don't return the entity, so ViceNet uses them only when its own
// create path can't run (no script program on VISE's tick to make the task from, or no task given), then finds
// the new one at the point: a ped of that model near it that wasn't there before, a vehicle of that model.
uint64_t g_nVCreatePed, g_nVCreateVeh, g_nReqModel, g_nModelLoaded, g_nModelGone;
bool g_vCreateLooked;
uint64_t resolveName(const char* name);
void settleSpawned(const Entity& e, bool veh);
void viseCreateNames() {
    if (g_vCreateLooked) return;
    g_vCreateLooked = true;
    g_nVCreatePed = resolveName("VISE::_CREATE_PED");
    g_nVCreateVeh = resolveName("VISE::_CREATE_VEHICLE");
    g_nReqModel = resolveName("STREAMING::REQUEST_MODEL");
    g_nModelLoaded = resolveName("STREAMING::HAS_MODEL_LOADED");
    g_nModelGone = resolveName("STREAMING::SET_MODEL_AS_NO_LONGER_NEEDED");
    vnLog(g_nVCreatePed || g_nVCreateVeh ? "ViceNet: VISE::_CREATE_PED / _CREATE_VEHICLE are there (used when ViceNet's own spawn can't run)"
                                          : "ViceNet: no VISE::_CREATE_PED / _CREATE_VEHICLE in this VISE");
}
// peds of this model within r of the point, from the game's nearby-peds array around the player
int pedsOfModelAt(uint64_t key, const Vector3& at, float r, Entity* out, int max) {
    if (!nativeOk(N_NEARBY_PEDS) || !nativeOk(N_ENTITY_MODEL)) return 0;
    Entity self = PLAYER::PLAYER_PED_ID();
    alignas(16) uint64_t buf[8] = {};
    PED::GET_PED_NEARBY_PEDS(self, reinterpret_cast<Any>(buf), -1);
    uint64_t arr = buf[0];
    if (!readable(arr, 0x30)) return 0;
    const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
    uint64_t count = q[2];
    if (count > 512 || !readable(arr + 0x28, size_t(count) * 16)) return 0;
    int n = 0;
    for (uint64_t i = 0; i < count && n < max; ++i) {
        Entity e; e.a = q[5 + i * 2]; e.b = q[6 + i * 2];
        if (!e.valid() || e == self || !ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), at) > r) continue;
        if (modelKey(e) != key) continue;
        out[n++] = e;
    }
    return n;
}
// start a VISE create for this job instead; false: not available
bool viseSpawnBegin(VhsJob& j) {
    viseCreateNames();
    if (!(j.veh ? g_nVCreateVeh : g_nVCreatePed)) return false;
    j.vise = true; j.vstage = 0; j.pinned = true; j.frames = 0; j.nBefore = 0;
    j.vUntil = nowMs() + 10000;
    return true;
}
void viseSpawnStep(VhsJob& j) {
    uint64_t now = nowMs();
    Vector3 at = v3(j.x, j.y, j.z);
    if (j.vstage == 0) {
        if (j.veh) {
            if (g_nReqModel && g_nModelLoaded) {
                vh::invoke<void>(g_nReqModel, j.key);
                if (!vh::invoke<bool>(g_nModelLoaded, j.key)) {
                    if (now > j.vUntil) vhsReply(j, false, Entity{}, "spawn (VISE): the model didn't load");
                    return;
                }
            }
            int r = vh::invoke<int>(g_nVCreateVeh, j.key, at, j.h);
            if (r == 0) { if (now > j.vUntil) vhsReply(j, false, Entity{}, "spawn (VISE): the vehicle queue stayed busy"); return; }
            if (r < 0) { vhsReply(j, false, Entity{}, "spawn (VISE): the game refused it"); return; }
        } else {
            j.nBefore = pedsOfModelAt(j.key, at, 4.f, j.before, 8);
            int r = vh::invoke<int>(g_nVCreatePed, j.key, at, j.h);
            if (r != 1) { vhsReply(j, false, Entity{}, "spawn (VISE): VISE::_CREATE_PED didn't take it"); return; }
        }
        j.vstage = 1; j.vUntil = now + 8000;
        return;
    }
    Entity out;
    if (j.veh) {
        if (nativeOk(N_CLOSEST_VEH)) out = VEHICLE::GET_CLOSEST_VEHICLE(at, 6.f, j.key, 70);
        if (out.valid() && (!ENTITY::DOES_ENTITY_EXIST(out) || (nativeOk(N_ENTITY_MODEL) && modelKey(out) != j.key))) out = Entity{};
    } else {
        Entity got[8];
        int n = pedsOfModelAt(j.key, at, 4.f, got, 8);
        for (int i = 0; i < n && !out.valid(); ++i) {
            bool old = false;
            for (int k = 0; k < j.nBefore; ++k) if (j.before[k] == got[i]) old = true;
            if (!old) out = got[i];
        }
    }
    if (!out.valid()) {
        if (now > j.vUntil) {
            if (j.veh && g_nModelGone) vh::invoke<void>(g_nModelGone, j.key);
            vhsReply(j, false, Entity{}, "spawn (VISE): it didn't show up at the point");
        }
        return;
    }
    if (!j.veh) {
        markOurs(out); ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
        ENTITY::SET_ENTITY_VISIBLE(out, TRUE); ENTITY::RESET_ENTITY_ALPHA(out);
        g_reshow = out; g_reshowUntil = nowMs() + 3000;
    } else {
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
        if (g_nModelGone) vh::invoke<void>(g_nModelGone, j.key);
    }
    settleSpawned(out, j.veh);
    vhsReply(j, true, out, "");
}
void vhsFail(VhsJob& j, const char* why) {
    if (viseSpawnBegin(j)) { vnLog("ViceNet: own spawn path can't run here; using VISE's create native"); return; }
    vhsReply(j, false, Entity{}, why);
}

// start one spawn: the create native now, the task pinned; vhsStep finishes it frames later
void vhsStart(VhsJob& j) {
    if (!vhsGameBase()) { vhsFail(j, "spawn: the game image wasn't found"); return; }
    if (getGameVersion() != kVhsBuild) { vhsFail(j, "spawn: only build 1.0.2.1 is known"); return; }
    uint32_t token = vhsTokenFor(j.veh ? kVhsVehTask : kVhsPedTask);
    if (!token) { vhsFail(j, "spawn: no script program on VISE's tick to create it from"); return; }
    uint64_t cells[14] = {};
    float pos[4] = {j.x, j.y, j.z, 0};
    if (j.veh) {
        cells[0] = j.key; cells[3] = 0xFFFFFFFF00000000ull;
        __builtin_memcpy(&cells[4], pos, 12);
        __builtin_memcpy(&cells[6], &j.h, 4);
        cells[7] = 0x10100; cells[10] = 0xBF80000000000000ull; cells[13] = token;
    } else {
        cells[0] = j.key; __builtin_memcpy(&cells[1], pos, 16); __builtin_memcpy(&cells[3], &j.h, 4);
        cells[4] = 1; cells[6] = 1; cells[9] = uint32_t(-15793149); cells[10] = 1; cells[13] = token;
    }
    nativeInit(j.veh ? kVhsCreateVeh : kVhsCreatePed);
    for (uint64_t c : cells) nativePush64(c);
    uint64_t task = nativeCall()[0];
    for (int i = 0; i < 4; ++i) j.holder[i] = 0;
    if (!task || !readable(task, 0x40) || vhsEngine(kVhsPinRva, j.holder, reinterpret_cast<void*>(task)) || !uint32_t(j.holder[0])) {
        vhsReply(j, false, Entity{}, "spawn: the create native gave no task to hold");  // no VISE retry: it may still come
        return;
    }
    j.pinned = true; j.frames = 0;
}

// (2.0.6) a spawn away from the player can hang in the air: the world's collision isn't loaded there yet, so it
// has nothing to land on. It's told to load collision around itself and to fall (not frozen, dynamic); a car
// is set on its wheels once the ground is there (settleTick).
constexpr uint64_t N_LOAD_COLL = 0x12B7F8D164611CE5ull, N_VEH_ON_GROUND = 0xFE1F80AD8D9CCCDAull, N_COLL_LOADED = 0xAD4630A3414E9FF6ull;
struct Settle { Entity e; bool veh; uint64_t until; };
Settle g_settle[8];
void settleSpawned(const Entity& e, bool veh) {
    if (!e.valid() || !ENTITY::DOES_ENTITY_EXIST(e)) return;
    if (nativeOk(N_LOAD_COLL)) ENTITY::SET_ENTITY_LOAD_COLLISION_FLAG(e, TRUE);
    ENTITY::FREEZE_ENTITY_POSITION(e, FALSE);
    ENTITY::SET_ENTITY_DYNAMIC(e, TRUE);
    for (auto& x : g_settle) if (!x.until) { x.e = e; x.veh = veh; x.until = nowMs() + 8000; return; }
}
void settleTick() {
    uint64_t now = nowMs();
    for (auto& x : g_settle) {
        if (!x.until) continue;
        if (now > x.until || !ENTITY::DOES_ENTITY_EXIST(x.e)) { x.until = 0; continue; }
        if (nativeOk(N_COLL_LOADED) && !ENTITY::HAS_COLLISION_LOADED_AROUND_ENTITY(x.e)) continue;
        if (x.veh && nativeOk(N_VEH_ON_GROUND)) VEHICLE::SET_VEHICLE_ON_GROUND_PROPERLY(x.e, FALSE, 0, FALSE);
        ENTITY::FREEZE_ENTITY_POSITION(x.e, FALSE);
        x.until = 0;
    }
}

void vhsStep() {
    for (auto& j : g_vhsJobs) {
        if (!j.active || j.viaVH) continue;  // ViceHook's own fiber does those
        if (j.vise) { viseSpawnStep(j); continue; }
        if (!j.pinned) { vhsStart(j); continue; }
        uint64_t at = vhsResolve(uint32_t(j.holder[0]));
        if (at && readable(at, 64)) {
            const uint64_t* q = reinterpret_cast<const uint64_t*>(at);
            if (((q[2] >> 16) & 0xFF) == 5) {
                vhsEngine(kVhsUnpinRva, j.holder, nullptr);  // released only once done (ViceHook: early release corrupts the heap)
                j.pinned = false;
                if (q[4]) { vhsReply(j, false, Entity{}, "spawn: the game refused it"); continue; }
                Entity out; out.a = q[5]; out.b = q[6];
                if (!out.valid()) { vhsReply(j, false, Entity{}, "spawn: no entity in the task"); continue; }
                if (!j.veh) {
                    markOurs(out); ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
                    ENTITY::SET_ENTITY_VISIBLE(out, TRUE); ENTITY::RESET_ENTITY_ALPHA(out);
                    g_reshow = out; g_reshowUntil = nowMs() + 3000;
                } else {
                    ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE);
                }
                settleSpawned(out, j.veh);
                vhsReply(j, true, out, "");
                continue;
            }
        }
        if (++j.frames > 300) { j.pinned = false; vhsReply(j, false, Entity{}, "spawn: not done after 300 frames"); }  // stays pinned (ViceHook does the same)
    }
}

// ViceHook itself in the process: its spawnPed runs inside a ViceHook script fiber
typedef void (*VhScriptMain)();
typedef void (*VhScriptRegister)(HMODULE, VhScriptMain);
typedef void (*VhScriptWait)(DWORD);
typedef BOOL (*VhSpawnVeh)(uint64_t, Vector3, float, Entity*);
VhScriptWait g_vhWait; VhSpawnVeh g_vhSpawnVeh; bool g_vhFiber;
volatile int g_vhJob = -1;  // index into g_vhsJobs for the fiber
void vhsFiberMain() {
    for (;;) {
        int k = g_vhJob;
        if (k >= 0 && k < 6) {
            VhsJob& j = g_vhsJobs[k];
            Entity out; Vector3 at = v3(j.x, j.y, j.z);
            BOOL ok = j.veh ? (g_vhSpawnVeh && g_vhSpawnVeh(j.key, at, j.h, &out)) : (g_spawnPed && g_spawnPed(j.key, at, j.h, &out));
            j.pinned = false;
            scpy(j.why, ok ? "" : "ViceHook's spawn failed (see ViceHook.log)", sizeof(j.why));
            j.holder[0] = ok ? out.a : 0; j.holder[1] = ok ? out.b : 0; j.frames = ok ? 1 : -1;
            g_vhJob = -2;  // done: VISE's tick reports it
        }
        if (g_vhWait) g_vhWait(0);
    }
}
bool vhsUseViceHook() {
    if (g_vhFiber) return true;
    HMODULE vh = GetModuleHandleA("ViceHook.dll");
    if (!vh) return false;
    auto reg = reinterpret_cast<VhScriptRegister>(GetProcAddress(vh, "scriptRegister"));
    g_vhWait = reinterpret_cast<VhScriptWait>(GetProcAddress(vh, "scriptWait"));
    g_spawnPed = reinterpret_cast<SpawnPedFn>(GetProcAddress(vh, "spawnPed"));
    g_vhSpawnVeh = reinterpret_cast<VhSpawnVeh>(GetProcAddress(vh, "spawnVehicle"));
    if (!reg || !g_vhWait || !g_spawnPed) return false;
    reg(g_module, vhsFiberMain);
    g_vhFiber = true;
    vnLog("ViceNet: ViceHook is loaded: spawning goes through ViceHook's own spawnPed/spawnVehicle");
    return true;
}

void vhsQueue(const char* req, bool veh, uint64_t key, Vector3 at, float h) {
    for (auto& j : g_vhsJobs) {
        if (j.active) continue;
        j = VhsJob{};
        scpy(j.req, req, sizeof(j.req));
        j.veh = veh; j.key = key; j.x = at.x; j.y = at.y; j.z = at.z; j.h = h; j.active = true;
        if (vhsUseViceHook()) {
            if (g_vhJob == -1) { j.viaVH = true; j.pinned = true; j.frames = 0; g_vhJob = int(&j - g_vhsJobs); return; }
            vhsReply(j, false, Entity{}, "spawn: ViceHook is busy with another one");
        }
        return;
    }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str(veh ? "spawnedveh" : "spawned"); o.key("req"); o.str(req); o.kb("ok", false);
    o.key("id"); o.str(""); o.key("why"); o.str("spawn: too many at once"); o.ch('}');
    sendLine();
}
void vhsPollViceHook() {
    if (g_vhJob != -2) return;
    for (int k = 0; k < 6; ++k) {
        VhsJob& j = g_vhsJobs[k];
        if (!j.active || !j.viaVH || j.frames == 0) continue;
        Entity out; out.a = j.holder[0]; out.b = j.holder[1];
        if (j.frames > 0 && out.valid()) {
            if (!j.veh) { markOurs(out); ENTITY::SET_ENTITY_AS_MISSION_ENTITY(out, TRUE, TRUE); ENTITY::SET_ENTITY_VISIBLE(out, TRUE); ENTITY::RESET_ENTITY_ALPHA(out); g_reshow = out; g_reshowUntil = nowMs() + 3000; }
            settleSpawned(out, j.veh);
            vhsReply(j, true, out, "");
        } else {
            vhsReply(j, false, Entity{}, j.why);
        }
    }
    g_vhJob = -1;
}

// ---------------------------------------------------------------- native HUD (2.0.20)
// The game's own help text, titled messages and subtitles, called directly at their addresses in build 1.0.2.1
// (the layout VIper documents: github.com/viper-community/viper, viper-layout). The game image is found the
// same way as for spawning (larp / VIctory / Darner all load the same game executable), and every function's
// first bytes are compared with the expected ones before it's ever called: a different build or a patched copy
// turns the feature off (ViceNet then falls back to its overlay). Every call is guarded.
struct NhSite { const char* name; uint32_t rva; uint8_t b[24]; int n; };
const NhSite g_nhSites[] = {
    {"UI_MSG_QUEUE_READ", 0x001268F0u, {0x48, 0x8b, 0x05, 0x31, 0x86, 0x78, 0x07, 0xc3}, 8},
    {"UI_SHOW_TEXT_TIMED", 0x0225CAA0u, {0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x81, 0xec, 0xa8, 0x00, 0x00, 0x00, 0xc5, 0xf8, 0x29, 0xb4, 0x24, 0x90, 0x00, 0x00, 0x00, 0x48, 0x8d, 0x5c}, 24},
    {"UI_CLEAR_KIND", 0x0225D2C0u, {0x48, 0x83, 0xec, 0x38, 0x48, 0x8d, 0x44, 0x24, 0x20, 0x48, 0x81, 0xc1, 0x18, 0x14, 0x00, 0x00, 0xc7, 0x00, 0x03, 0x00, 0x00, 0x00, 0x89, 0x50}, 24},
    {"UI_MSG_TITLED_CTOR", 0x0237E6E0u, {0x56, 0x48, 0x83, 0xec, 0x20, 0xba, 0x01, 0x00, 0x00, 0x00, 0x48, 0x89, 0xce, 0xe8, 0x4e, 0xcb, 0x4f, 0x03, 0x48, 0x8d, 0x05, 0xc7, 0xb4, 0xe4}, 24},
    {"UI_MSG_TITLED_PUSH", 0x0225C6F0u, {0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x20, 0x48, 0x89, 0xce, 0xb9, 0x70, 0x00, 0x00, 0x00, 0x48, 0x89, 0xd7, 0xe8, 0x29, 0xaa, 0xd3, 0x02, 0x48}, 24},
    {"UI_MSG_REQ_TEARDOWN", 0x02956FF2u, {0x48, 0x8d, 0x05, 0xa7, 0xe9, 0xcc, 0x03, 0x48, 0x8d, 0x0d, 0xf8, 0xe9, 0xcc, 0x03, 0x48, 0x89, 0x07, 0x48, 0x89, 0x4f, 0x10, 0x48, 0x8b}, 23},
    {"UI_MSG_REQ_TEARDOWN_END", 0x0295701Au, {0x48, 0x8d, 0x8c, 0x24, 0x98, 0x00, 0x00, 0x00, 0x48, 0x8d, 0x05, 0xef, 0x20, 0x8b, 0x03, 0x48, 0x89, 0x01, 0xe8, 0x3f, 0x88, 0x65, 0x02}, 23},
    {"UI_MSG_REQ_DTOR", 0x04FAF870u, {0x56, 0x57, 0x48, 0x81, 0xec, 0x98, 0x00, 0x00, 0x00, 0x48, 0x8b, 0x41, 0x08, 0x48, 0x85, 0xc0, 0x75, 0x0a, 0x48, 0x81, 0xc4, 0x98, 0x00, 0x00}, 24},
    {"SUBTITLE_MGR_READ", 0x0116F102u, {0x48, 0x8b, 0x0d, 0x97, 0xfb, 0xa0, 0x09, 0x8b, 0x50, 0x10, 0xe8}, 11},
    {"SUBTITLE_REC_INIT", 0x02A91B50u, {0x41, 0x57, 0x41, 0x56, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x28, 0x8b, 0xac, 0x24, 0x88, 0x00, 0x00, 0x00, 0x44, 0x8b, 0xbc, 0x24, 0x80}, 24},
    {"SUBTITLE_ADD", 0x01419460u, {0x56, 0x57, 0x48, 0x83, 0xec, 0x28, 0x48, 0x89, 0xd6, 0x45, 0x84, 0xc0, 0x74, 0x0e, 0x48, 0x89, 0xcf, 0x48, 0x89, 0xf1, 0xe8, 0x37, 0x00, 0x00}, 24},
    {"SUBTITLE_REMOVE", 0x0116F130u, {0x8b, 0x41, 0x6c, 0x44, 0x8b, 0x49, 0x68, 0x44, 0x39, 0xc8, 0x74, 0x1c, 0x44, 0x8d, 0x50, 0x01, 0xf0, 0x44, 0x0f, 0xb1, 0x51, 0x6c, 0x75, 0xef}, 24},
};
constexpr uint32_t NH_UI_MSG_QUEUE = 0x078AEF28u, NH_SUBTITLE_MGR = 0x0AB7ECA0u;
constexpr uint32_t NH_VT_A = 0x066259A0u, NH_VT_B = 0x066259F8u, NH_VT_BASE = 0x06209118u;
bool g_nhChecked, g_nhText, g_nhTitled, g_nhSubs;
uint8_t* g_nhBase;
bool nhSiteOk(int i) {
    const NhSite& st = g_nhSites[i];
    uint8_t* a = g_nhBase + st.rva;
    if (!readable(uint64_t(a), size_t(st.n))) return false;
    for (int k = 0; k < st.n; ++k) if (a[k] != st.b[k]) return false;
    return true;
}
void nhCheck() {
    if (g_nhChecked) return;
    g_nhChecked = true;
    g_nhBase = vhsGameBase();
    char why[160] = "";
    if (!g_nhBase) scpy(why, "game image not found", sizeof why);
    else if (getGameVersion() != kVhsBuild) scpy(why, "not game build 1.0.2.1", sizeof why);
    else {
        bool ok[12];
        for (int i = 0; i < 12; ++i) {
            ok[i] = nhSiteOk(i);
            if (!ok[i] && !why[0]) { scpy(why, g_nhSites[i].name, sizeof why); }
        }
        g_nhText = ok[0] && ok[1] && ok[2];
        g_nhTitled = ok[0] && ok[3] && ok[4] && ok[5] && ok[6] && ok[7];
        g_nhSubs = ok[8] && ok[9] && ok[10] && ok[11];
    }
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str("nhud"); o.kb("text", g_nhText); o.kb("titled", g_nhTitled); o.kb("subs", g_nhSubs);
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
uint64_t nhQueue() {
    uint64_t a = uint64_t(g_nhBase) + NH_UI_MSG_QUEUE;
    if (!readable(a, 8)) return 0;
    return *reinterpret_cast<uint64_t*>(a);
}
// help text in the game's hint box for secs seconds
bool nhHelp(const char* text, float secs) {
    if (!g_nhText) return false;
    uint64_t q = nhQueue();
    if (!q) return false;
    char buf[252]; scpy(buf, text, sizeof buf);
    typedef void (*Fn)(uint64_t, float, const char*);
    __try { reinterpret_cast<Fn>(g_nhBase + 0x0225CAA0u)(q, secs, buf); return true; } __except (1) { g_nhText = false; return false; }
}
bool nhClearHelp() {
    if (!g_nhText) return false;
    uint64_t q = nhQueue();
    if (!q) return false;
    typedef void (*Fn)(uint64_t, uint32_t);
    __try { reinterpret_cast<Fn>(g_nhBase + 0x0225D2C0u)(q, 4u); return true; } __except (1) { return false; }
}
// a titled message (the game's own big notice), the way the game's own callers build and tear down the request
bool nhTitled(const char* title, const char* body, float secs) {
    if (!g_nhTitled) return false;
    uint64_t q = nhQueue();
    if (!q) return false;
    char t[122], b[252]; scpy(t, title, sizeof t); scpy(b, body, sizeof b);
    alignas(16) uint8_t req[256];
    for (auto& x : req) x = 0;
    uint64_t r = uint64_t(req);
    typedef uint64_t (*Ctor)(uint64_t);
    typedef uint32_t (*Push)(uint64_t, uint64_t);
    typedef void (*Dtor)(uint64_t);
    __try {
        reinterpret_cast<Ctor>(g_nhBase + 0x0237E6E0u)(r);
        *reinterpret_cast<float*>(r + 0x4C) = secs;
        *reinterpret_cast<uint64_t*>(r + 0x60) = uint64_t(t);
        *reinterpret_cast<uint64_t*>(r + 0x68) = uint64_t(b);
        reinterpret_cast<Push>(g_nhBase + 0x0225C6F0u)(q, r);
        *reinterpret_cast<uint64_t*>(r + 0x58) = 0;
        *reinterpret_cast<uint64_t*>(r + 0x60) = 0;
        *reinterpret_cast<uint64_t*>(r + 0x68) = 0;
        *reinterpret_cast<uint64_t*>(r) = uint64_t(g_nhBase) + NH_VT_A;
        *reinterpret_cast<uint64_t*>(r + 16) = uint64_t(g_nhBase) + NH_VT_B;
        uint64_t sub = *reinterpret_cast<uint64_t*>(r + 0x18);
        if (sub && readable(sub, 8)) {
            uint64_t vt = *reinterpret_cast<uint64_t*>(sub);
            if (vhsInGame(vt) && readable(vt, 8)) {
                typedef void (*Del)(uint64_t, uint8_t);
                reinterpret_cast<Del>(*reinterpret_cast<uint64_t*>(vt))(sub, 1);
            }
        }
        *reinterpret_cast<uint64_t*>(r) = uint64_t(g_nhBase) + NH_VT_BASE;
        reinterpret_cast<Dtor>(g_nhBase + 0x04FAF870u)(r);
        return true;
    } __except (1) { g_nhTitled = false; return false; }
}
// a subtitle line (no speaker, no position: drawn whatever the subtitle setting); returns its id or 0
uint32_t nhSubtitle(const char* text, int ms) {
    if (!g_nhSubs || !*text) return 0;
    uint64_t ma = uint64_t(g_nhBase) + NH_SUBTITLE_MGR;
    if (!readable(ma, 8)) return 0;
    uint64_t mgr = *reinterpret_cast<uint64_t*>(ma);
    if (!mgr || !readable(mgr, 0x80)) return 0;
    char buf[1001]; scpy(buf, text, sizeof buf);
    alignas(16) uint8_t rec[96];
    for (auto& x : rec) x = 0;
    typedef uint8_t* (*Init)(uint8_t*, int32_t, int32_t, const char*, uint32_t, uint32_t);
    typedef uint32_t (*Add)(uint64_t, uint8_t*, uint8_t);
    __try {
        reinterpret_cast<Init>(g_nhBase + 0x02A91B50u)(rec, 7, ms, buf, 0, 0xB5EE7624u);
        *reinterpret_cast<uint32_t*>(rec + 0x3C) = 1;            // shown without speakers
        *reinterpret_cast<uint32_t*>(rec + 0x4C) = 0x200 | 0x4000;  // no speaker, no position
        return reinterpret_cast<Add>(g_nhBase + 0x01419460u)(mgr, rec, 1);
    } __except (1) { g_nhSubs = false; return 0; }
}
bool nhRemoveSubtitle(uint32_t id) {
    if (!g_nhSubs || !id) return false;
    uint64_t ma = uint64_t(g_nhBase) + NH_SUBTITLE_MGR;
    if (!readable(ma, 8)) return false;
    uint64_t mgr = *reinterpret_cast<uint64_t*>(ma);
    if (!mgr) return false;
    typedef void (*Rm)(uint64_t, uint32_t, uint32_t);
    __try { reinterpret_cast<Rm>(g_nhBase + 0x0116F130u)(mgr, id, 0); return true; } __except (1) { return false; }
}



// ---------------------------------------------------------------- (2.0.21) blip names and lip sync on the face rig
// Layout facts from VIper's verified layout for this build (viper-layout game.rs): functions at RVAs, each checked
// byte for byte before ViceNet ever calls it; anything that doesn't match switches the feature off for the session.
const NhSite g_mmSites[] = {
    {"BLIP_MGR_READ", 0x00C1A840u, {0x48, 0x8b, 0x05, 0x89, 0x03, 0xd8, 0x08, 0xc3}, 8},
    {"BLIP_FROM_ID", 0x00C1A850u, {0x56, 0x48, 0x83, 0xec, 0x30, 0x48, 0x8d, 0x74, 0x24, 0x28, 0x49, 0x89, 0xf0, 0xe8, 0x0e, 0x00, 0x00, 0x00, 0x48, 0x8b, 0x06, 0x48, 0x83, 0xc4}, 24},
    {"BLIP_SET_NAME", 0x00C1B770u, {0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x20, 0x8a, 0x81, 0x4b, 0x01, 0x00, 0x00, 0x48, 0x89, 0xd7, 0x48, 0x89, 0xce, 0x3c, 0x01, 0x74, 0x4b, 0xb9}, 24},
    {"BLIP_NAME_FROM_TEXT", 0x0375E010u, {0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x28, 0x48, 0x89, 0xd6, 0x48, 0x89, 0xcf, 0x31, 0xc9, 0xba, 0xff, 0xff, 0xff, 0xff, 0x44, 0x89}, 24},
    {"BLIP_NAME_FREE", 0x00C1B950u, {0x56, 0x48, 0x83, 0xec, 0x20, 0x31, 0xd2, 0x48, 0x89, 0xce, 0xe8, 0x11, 0x00, 0x00, 0x00, 0x48, 0x8b, 0x0e, 0x48, 0x83, 0xc4, 0x20, 0x5e, 0xe9}, 24},
    {"SCRIPT_HANDLE_TO_ENTITY", 0x00350170u, {0x56, 0x48, 0x83, 0xec, 0x20, 0xe8, 0x56, 0x71, 0x0e, 0x00, 0x48, 0x85, 0xc0, 0x74, 0x1e, 0x48, 0x89, 0xc6, 0x48, 0x8b, 0x00, 0xba, 0x14, 0x96}, 24},
    {"CPED_GET_SKELETON", 0x04E258A0u, {0x56, 0x48, 0x83, 0xec, 0x20, 0x48, 0x89, 0xce, 0xe8, 0x43, 0x00, 0x00, 0x00, 0x48, 0x85, 0xc0}, 16},
    {"SKEL_CONVERT_BONE_ID_TO_IDX", 0x000746E0u, {0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x38}, 16},
};
constexpr uint32_t MM_BLIP_MGR = 0x0999ABD0u;
bool g_mmChecked, g_mmBlipName, g_mmFace, g_faceBroken;
uint8_t* g_mmBase;
void mmCheck() {
    if (g_mmChecked) return;
    g_mmChecked = true;
    g_mmBase = vhsGameBase();
    bool ok[8] = {};
    char why[64] = "";
    if (g_mmBase && getGameVersion() == kVhsBuild) {
        for (int i = 0; i < 8; ++i) {
            const NhSite& st = g_mmSites[i];
            uint8_t* a = g_mmBase + st.rva;
            ok[i] = readable(uint64_t(a), size_t(st.n));
            for (int k = 0; ok[i] && k < st.n; ++k) if (a[k] != st.b[k]) ok[i] = false;
            if (!ok[i] && !why[0]) scpy(why, st.name, sizeof why);
        }
    } else scpy(why, g_mmBase ? "not game build 1.0.2.1" : "game image not found", sizeof why);
    g_mmBlipName = ok[0] && ok[1] && ok[2] && ok[3] && ok[4];
    g_mmFace = ok[5] && ok[6] && ok[7];
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"mmem\""); o.kb("blipnames", g_mmBlipName); o.kb("face", g_mmFace); o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
bool blipName(int id, const char* text) {
    mmCheck();
    if (!g_mmBlipName || id == 0 || !text || !*text) return false;
    bool done = false;
    __try {
        uint64_t mgr = *reinterpret_cast<const uint64_t*>(g_mmBase + MM_BLIP_MGR);
        if (!readable(mgr, 16)) return false;
        auto fromId = reinterpret_cast<uint64_t (*)(uint64_t, uint32_t)>(g_mmBase + 0x00C1A850u);
        uint64_t b = fromId(mgr, uint32_t(id));
        if (!readable(b, 336) || *reinterpret_cast<const uint32_t*>(b + 320) != uint32_t(id)) return false;  // blip+320: its id
        alignas(16) uint8_t name[32] = {};
        char t[124]; scpy(t, text, sizeof t);
        reinterpret_cast<void* (*)(void*, const char*, uint8_t)>(g_mmBase + 0x0375E010u)(name, t, 1);
        reinterpret_cast<void (*)(uint64_t, void*)>(g_mmBase + 0x00C1B770u)(b, name);
        reinterpret_cast<void (*)(void*)>(g_mmBase + 0x00C1B950u)(name);
        done = true;
    } __except (1) { g_mmBlipName = false; }
    return done;
}

uint64_t blipPtr(int id) {  // the live blip with this id (0: none / not available)
    mmCheck();
    if (!g_mmBlipName || id == 0) return 0;
    uint64_t mgr = *reinterpret_cast<const uint64_t*>(g_mmBase + MM_BLIP_MGR);
    if (!readable(mgr, 16)) return 0;
    uint64_t b = reinterpret_cast<uint64_t (*)(uint64_t, uint32_t)>(g_mmBase + 0x00C1A850u)(mgr, uint32_t(id));
    if (!readable(b, 336) || *reinterpret_cast<const uint32_t*>(b + 320) != uint32_t(id)) return 0;
    if (*reinterpret_cast<const uint8_t*>(b + 330)) return 0;  // marked for removal
    return b;
}
bool blipLive(int id) {
    if (id == 0) return false;
    bool live = true;
    __try {
        mmCheck();
        if (g_mmBlipName) live = blipPtr(id) != 0;
        else if (nativeOk(N_BLIP_EXISTS)) live = vh::invoke<bool>(N_BLIP_EXISTS, id);
    } __except (1) { g_mmBlipName = false; }
    return live;
}
bool blipMove(int id, const Vector3& p) {
    bool ok = false;
    __try {
        uint64_t b = blipPtr(id);
        if (b) {
            uint64_t prov = *reinterpret_cast<const uint64_t*>(b + 176);
            if (readable(prov, 32) && *reinterpret_cast<const uint16_t*>(prov + 8) == 0x168) {
                float* f = reinterpret_cast<float*>(prov + 16);
                f[0] = p.x; f[1] = p.y; f[2] = p.z; f[3] = 0.f;
                ok = true;
            }
        }
    } __except (1) { g_mmBlipName = false; }
    return ok;
}

// Lip sync on the face rig (VIper facial.rs facts: crSkeleton buffer = local[active] | root | object[active] |
// bone-to-slot i16[total], 48-byte transforms {quat, translation, scale}; sub-skeleton data (bones +0x28, parent
// i16s +0x40, bone count +0x6C) at skeleton +0x18 (count at +0x14); active bones +0x1D8, total +0x1D4, primary +0x1D0;
// the jaw is FB_Jaw (or FB_Retargeting_Jaw), opened by a pitch turn of up to ~0.4 rad).
// The companion sends the loudness of the line it plays (JAW <ped> <ms per step> <levels 0-f>); every frame the jaw
// turns by that much on top of what the animation put there, and the jaw's children (lips, chin, tongue) follow.
struct Xf { float r[4]; float t[4]; float s[4]; };
void qmul(const float* a, const float* b, float* o) {
    float x = a[3] * b[0] + a[0] * b[3] + a[1] * b[2] - a[2] * b[1];
    float y = a[3] * b[1] - a[0] * b[2] + a[1] * b[3] + a[2] * b[0];
    float z = a[3] * b[2] + a[0] * b[1] - a[1] * b[0] + a[2] * b[3];
    float w = a[3] * b[3] - a[0] * b[0] - a[1] * b[1] - a[2] * b[2];
    float l = __builtin_sqrtf(x * x + y * y + z * z + w * w); if (l < 1e-6f) l = 1;
    o[0] = x / l; o[1] = y / l; o[2] = z / l; o[3] = w / l;
}
void qrot(const float* q, const float* v, float* o) {  // v' = v + 2w(q x v) + 2 q x (q x v)
    float cx = q[1] * v[2] - q[2] * v[1], cy = q[2] * v[0] - q[0] * v[2], cz = q[0] * v[1] - q[1] * v[0];
    float dx = q[1] * cz - q[2] * cy, dy = q[2] * cx - q[0] * cz, dz = q[0] * cy - q[1] * cx;
    o[0] = v[0] + 2 * (q[3] * cx + dx); o[1] = v[1] + 2 * (q[3] * cy + dy); o[2] = v[2] + 2 * (q[3] * cz + dz);
}
void compose(const Xf& p, const Xf& l, Xf& o) {
    qmul(p.r, l.r, o.r);
    float lt[3] = {l.t[0] * p.s[0], l.t[1] * p.s[1], l.t[2] * p.s[2]}, rt[3];
    qrot(p.r, lt, rt);
    o.t[0] = p.t[0] + rt[0]; o.t[1] = p.t[1] + rt[1]; o.t[2] = p.t[2] + rt[2]; o.t[3] = l.t[3];
    o.s[0] = p.s[0] * l.s[0]; o.s[1] = p.s[1] * l.s[1]; o.s[2] = p.s[2] * l.s[2]; o.s[3] = l.s[3];
}
bool xfOk(const Xf& x) {
    float l = x.r[0] * x.r[0] + x.r[1] * x.r[1] + x.r[2] * x.r[2] + x.r[3] * x.r[3];
    for (int i = 0; i < 3; ++i) if (!(x.t[i] == x.t[i]) || x.t[i] > 1e4f || x.t[i] < -1e4f) return false;
    return l > 0.5f && l < 1.5f;
}
struct JawRig {
    Entity p; uint8_t lv[1600]; int n, step; uint64_t start, until; float cur; bool on, restore;
    uint64_t skel; int jaw; int kids[24]; int nk; Xf base, wrote; bool haveWrote;
};
JawRig g_jaw[4];
constexpr uint32_t BONE_FB_JAW = 0x067C5ECAu, BONE_RT_JAW = 0x1BF67716u;
struct SkelView { uint8_t* buf; int active, total, primary; int nsub; uint64_t base[8]; int cnt[8]; const int16_t* par[8]; };
bool skelView(uint64_t sk, SkelView& v) {
    if (!readable(sk, 0x1E0)) return false;
    v.buf = *reinterpret_cast<uint8_t* const*>(sk);
    v.active = *reinterpret_cast<const int32_t*>(sk + 0x1D8); v.total = int(*reinterpret_cast<const uint32_t*>(sk + 0x1D4));
    v.primary = *reinterpret_cast<const int32_t*>(sk + 0x1D0);
    if (v.active <= 0 || v.active > 4096 || v.total <= 0 || v.total > 4096) return false;
    if (v.primary <= 0 || v.primary > v.total) v.primary = v.total;
    if (!readable(uint64_t(v.buf), size_t(48 * (2 * v.active + 1) + 2 * v.total))) return false;
    int ns = *reinterpret_cast<const int32_t*>(sk + 0x14); if (ns < 0) ns = 0; if (ns > 8) ns = 8;
    v.nsub = 0; int b = 0;
    for (int i = 0; i < ns; ++i) {
        uint64_t sd = *reinterpret_cast<const uint64_t*>(sk + 0x18 + i * 8);
        if (!readable(sd, 0x70)) continue;
        int c = *reinterpret_cast<const uint16_t*>(sd + 0x6C);
        uint64_t pp = *reinterpret_cast<const uint64_t*>(sd + 0x40);
        if (c <= 0 || c > 4096) continue;
        v.base[v.nsub] = uint64_t(b); v.cnt[v.nsub] = c; v.par[v.nsub] = readable(pp, size_t(c) * 2) ? reinterpret_cast<const int16_t*>(pp) : nullptr;
        ++v.nsub; b += c;
    }
    return true;
}
int skParent(const SkelView& v, int bone) {
    for (int i = 0; i < v.nsub; ++i) if (bone >= int(v.base[i]) && bone < int(v.base[i]) + v.cnt[i]) {
        if (!v.par[i]) return -1;
        int p = v.par[i][bone - int(v.base[i])];
        if (p < 0) return -1;
        p += int(v.base[i]);
        return (p < v.total && p != bone) ? p : -1;
    }
    return -1;
}
int skSlot(const SkelView& v, int bone) {
    if (bone < 0 || bone >= v.total) return -1;
    int16_t sl; memcpy(&sl, v.buf + 48 * (2 * v.active + 1) + bone * 2, 2);
    return (sl >= 0 && sl < v.active) ? sl : -1;
}
Xf* skLocal(const SkelView& v, int slot) { return reinterpret_cast<Xf*>(v.buf + 48 * slot); }
Xf* skObject(const SkelView& v, int slot) { return reinterpret_cast<Xf*>(v.buf + 48 * (v.active + 1 + slot)); }
bool skRecompute(const SkelView& v, int bone) {  // object[bone] = object[parent] . local[bone]
    int sl = skSlot(v, bone), pb = skParent(v, bone);
    if (sl < 0 || pb < 0) return false;
    int ps = skSlot(v, pb); if (ps < 0) return false;
    Xf po, lo, o; memcpy(&po, skObject(v, ps), 48); memcpy(&lo, skLocal(v, sl), 48);
    if (!xfOk(po) || !xfOk(lo)) return false;
    compose(po, lo, o); memcpy(skObject(v, sl), &o, 48);
    return true;
}
void jawResolve(JawRig& j, uint64_t sk, const SkelView& v) {
    j.skel = sk; j.jaw = -1; j.nk = 0; j.haveWrote = false;
    auto conv = reinterpret_cast<uint8_t (*)(uint64_t, uint32_t, int32_t*)>(g_mmBase + 0x000746E0u);
    int32_t idx = -1;
    if (!conv(sk, BONE_FB_JAW, &idx) || idx < 0) { idx = -1; if (!conv(sk, BONE_RT_JAW, &idx) || idx < 0) idx = -1; }
    if (idx < 0 || skSlot(v, idx) < 0) return;
    j.jaw = idx;
    // the jaw's descendants (lower lip, chin, tongue...), parents before children
    int depth[24];
    for (int b = 0; b < v.total && j.nk < 24; ++b) {
        if (b == idx) continue;
        int d = 0, x = b; bool under = false;
        while (d < 12) { x = skParent(v, x); if (x < 0) break; ++d; if (x == idx) { under = true; break; } }
        if (!under || skSlot(v, b) < 0) continue;
        int k = j.nk++; j.kids[k] = b; depth[k] = d;
        while (k > 0 && depth[k - 1] > depth[k]) { int t = j.kids[k]; j.kids[k] = j.kids[k - 1]; j.kids[k - 1] = t; t = depth[k]; depth[k] = depth[k - 1]; depth[k - 1] = t; --k; }
    }
}
void jawTick(uint64_t now) {
    if (g_faceBroken) return;
    bool any = false; for (auto& j : g_jaw) if (j.on) any = true;
    if (!any) return;
    mmCheck();
    if (!g_mmFace) { for (auto& j : g_jaw) j.on = false; return; }
    __try {
        for (auto& j : g_jaw) {
            if (!j.on) continue;
            uint64_t ent = reinterpret_cast<uint64_t (*)(const Entity*)>(g_mmBase + 0x00350170u)(&j.p);
            if (!ent) { j.on = false; continue; }
            uint64_t sk = reinterpret_cast<uint64_t (*)(uint64_t)>(g_mmBase + 0x04E258A0u)(ent);
            SkelView v;
            if (!sk || !skelView(sk, v)) { j.on = false; continue; }
            if (sk != j.skel) jawResolve(j, sk, v);
            if (j.jaw < 0) { j.on = false; continue; }
            int sl = skSlot(v, j.jaw);
            if (sl < 0) { j.on = false; continue; }
            // loudness now (attack fast, release slower)
            float target = 0;
            bool ended = now >= j.until;
            if (!ended && j.step > 0) { int k = int((now - j.start) / uint64_t(j.step)); if (k >= 0 && k < j.n) target = float(j.lv[k]) / 15.f; }
            j.cur += (target - j.cur) * (target > j.cur ? 0.6f : 0.35f);
            Xf* L = skLocal(v, sl);
            Xf curL; memcpy(&curL, L, 48);
            if (!xfOk(curL)) { j.on = false; continue; }
            // the animation rewrote the jaw this frame unless it still holds what ViceNet wrote last frame
            bool same = j.haveWrote; for (int b = 0; same && b < 12; ++b) if (reinterpret_cast<const uint32_t*>(&curL)[b] != reinterpret_cast<const uint32_t*>(&j.wrote)[b]) same = false;
            if (!same) j.base = curL;
            if (ended && j.cur < 0.02f) {  // done: the jaw back as it was
                memcpy(L, &j.base, 48);
                skRecompute(v, j.jaw); for (int k = 0; k < j.nk; ++k) skRecompute(v, j.kids[k]);
                j.on = false; j.haveWrote = false;
                continue;
            }
            float a = j.cur * 0.36f;  // radians
            float q[4] = {fsin(a * 0.5f), 0.f, 0.f, fsin(a * 0.5f + 1.5707963f)};
            Xf nl = j.base;
            qmul(j.base.r, q, nl.r);
            nl.t[2] = j.base.t[2] - 0.006f * j.cur;
            memcpy(L, &nl, 48);
            j.wrote = nl; j.haveWrote = true;
            skRecompute(v, j.jaw);
            for (int k = 0; k < j.nk; ++k) skRecompute(v, j.kids[k]);
        }
    } __except (1) {
        g_faceBroken = true;
        for (auto& j : g_jaw) j.on = false;
        Out& o = g_out; o.reset(); o.raw("{\"t\":\"mmem\",\"face_fault\":true}"); sendLine();
    }
}
void jawSet(const Entity& p, int step, const char* lv) {
    JawRig* slot = nullptr;
    for (auto& j : g_jaw) if (j.on && j.p == p) slot = &j;
    if (step <= 0 || !*lv) {  // stop: let it ease shut
        if (slot) slot->until = nowMs();
        return;
    }
    if (!slot) for (auto& j : g_jaw) if (!j.on) { slot = &j; break; }
    if (!slot) return;
    if (!(slot->on && slot->p == p)) { slot->skel = 0; slot->cur = 0; slot->haveWrote = false; }
    slot->p = p; slot->step = step; slot->n = 0;
    for (; lv[slot->n] && slot->n < int(sizeof(slot->lv)); ++slot->n) {
        char c = lv[slot->n];
        slot->lv[slot->n] = uint8_t(c >= '0' && c <= '9' ? c - '0' : (c >= 'a' && c <= 'f' ? c - 'a' + 10 : 0));
    }
    slot->start = nowMs(); slot->until = slot->start + uint64_t(slot->n) * uint64_t(step) + 100;
    slot->on = true;
}

// ---------------------------------------------------------------- (2.0.21) VIper mods, paired anims, car takeover
// The VIper bus (docs/architecture.md "The bus between mods", viper-rt bus.rs layout version 1): one 256 KiB block
// every VIper mod in the process shares, at the first free one of four fixed addresses, header magic "VIPRBUS1".
// ViceNet only READS it (under the block's own SRW lock, shared, never waiting): which mods run (their slot and
// heartbeat) and the events they post. It never takes a slot, posts or calls an export.
constexpr uint64_t kBusAddr[4] = {0x0000564950000000ull, 0x0000564960000000ull, 0x0000564970000000ull, 0x0000564980000000ull};
uint64_t g_bus; uint64_t g_busSeq; uint64_t g_busNext; bool g_busSeqInit;
uint64_t busMagic() { const char* m = "VIPRBUS1"; uint64_t v = 0; for (int i = 7; i >= 0; --i) v = (v << 8) | uint8_t(m[i]); return v; }
bool busFind() {
    if (g_bus) return true;
    for (uint64_t a : kBusAddr) {
        if (!readable(a, 64)) continue;
        const uint8_t* h = reinterpret_cast<const uint8_t*>(a);
        uint64_t magic = *reinterpret_cast<const uint64_t*>(h);
        uint32_t ver = *reinterpret_cast<const uint32_t*>(h + 8), size = *reinterpret_cast<const uint32_t*>(h + 12);
        uint32_t ready = *reinterpret_cast<const uint32_t*>(h + 24);
        if (magic != busMagic() || ver != 1 || size < 160000 || !ready) continue;
        if (!readable(a, 160000)) continue;
        g_bus = a; return true;
    }
    return false;
}
void busName(Out& o, const uint8_t* f, int cap) {
    char t[64]; int i = 0; for (; i < cap && i < 63 && f[i]; ++i) t[i] = (f[i] >= 0x20 && f[i] != '"' && f[i] != '\\') ? char(f[i]) : '?'; t[i] = 0; o.str(t);
}
void busArgs(Out& o, const uint8_t* b, int n) {  // bus Args: tag 1 i64, 2 f64, 3 bool, 4 str (u16 len), 5 vec3 (3 f32)
    o.ch('[');
    int i = 0, k = 0;
    while (i < n && k < 16) {
        uint8_t t = b[i++];
        if (k++) o.ch(',');
        if (t == 1 && i + 8 <= n) { int64_t v; memcpy(&v, b + i, 8); i += 8; o.i64(v); }
        else if (t == 2 && i + 8 <= n) { double v; memcpy(&v, b + i, 8); i += 8; o.f2(float(v)); }
        else if (t == 3 && i + 1 <= n) { o.raw(b[i++] ? "true" : "false"); }
        else if (t == 4 && i + 2 <= n) {
            int len = b[i] | (b[i + 1] << 8); i += 2; if (i + len > n) { o.raw("null"); break; }
            char tx[200]; int j = 0; for (; j < len && j < 199; ++j) { uint8_t c = b[i + j]; tx[j] = (c >= 0x20 || c >= 0x80) ? char(c) : ' '; } tx[j] = 0; o.str(tx); i += len;
        } else if (t == 5 && i + 12 <= n) { float v[3]; memcpy(v, b + i, 12); i += 12; o.ch('['); o.f2(v[0]); o.ch(','); o.f2(v[1]); o.ch(','); o.f2(v[2]); o.ch(']'); }
        else { o.raw("null"); break; }
    }
    o.ch(']');
}
void busPoll(uint64_t now) {
    if (now < g_busNext) return;
    g_busNext = now + 1000;
    if (!busFind()) {
        static int misses = 0;
        if (++misses > 60) g_busNext = now + 15000;  // (2.0.25) no VIper mods after a minute: look 4x a minute only
        if ((now / 1000) % 10 == 0) { Out& o = g_out; o.reset(); o.raw("{\"t\":\"vmods\",\"bus\":false,\"mods\":[]}"); sendLine(); }
        return;
    }
    void* lock = reinterpret_cast<void*>(g_bus + 16);
    if (!TryAcquireSRWLockShared(lock)) return;
    __try {
        const uint8_t* B = reinterpret_cast<const uint8_t*>(g_bus);
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"vmods\",\"bus\":true,\"mods\":[");
        int n = 0;
        for (int i = 0; i < 64; ++i) {
            const uint8_t* m = B + 64 + i * 88;
            if (!*reinterpret_cast<const uint32_t*>(m + 48) || !m[0]) continue;
            if (n++) o.ch(',');
            o.ch('{'); o.key("n"); busName(o, m, 48); o.key("v"); busName(o, m + 72, 16);
            o.key("hb"); o.u64(*reinterpret_cast<const uint64_t*>(m + 56)); o.ch('}');
        }
        o.raw("]}");
        sendLine();
        uint64_t next = *reinterpret_cast<const uint64_t*>(B + 32);
        if (!g_busSeqInit) { g_busSeq = next; g_busSeqInit = true; }  // only events from now on
        if (next > g_busSeq + 256) g_busSeq = next - 256;
        for (; g_busSeq < next; ++g_busSeq) {
            const uint8_t* e = B + 95808 + (g_busSeq % 256) * 512;
            if (*reinterpret_cast<const uint64_t*>(e) != g_busSeq) continue;
            uint16_t sender = *reinterpret_cast<const uint16_t*>(e + 8), len = *reinterpret_cast<const uint16_t*>(e + 10);
            if (len > 448) len = 448;
            Out& q = g_out; q.reset();
            q.raw("{\"t\":\"vev\",\"from\":");
            if (sender >= 1 && sender <= 64) busName(q, B + 64 + (sender - 1) * 88, 48); else q.str("");
            q.key("name"); busName(q, e + 16, 48);
            q.key("args"); busArgs(q, e + 64, len);
            q.ch('}');
            sendLine();
        }
    } __except (1) { g_bus = 0; }
    ReleaseSRWLockShared(lock);
}

// VKEY <vk> <mods> <holdms>: presses a key the way a player would (SendInput), for another mod's hotkey (the Crime
// Syndicate's backup / send home / scan keys read GetAsyncKeyState). Only while ViceNet's own text box is closed.
struct VKeyJob { uint16_t vk, mods; uint64_t at, up; bool down; } g_vkeys[8];
void vkSend(uint16_t vk, bool up) {
    INPUT_ in; memset(&in, 0, sizeof(in));
    in.type = 1; in.ki.wVk = vk; in.ki.wScan = uint16_t(MapVirtualKeyA(vk, 0)); in.ki.dwFlags = up ? 2 : 0;
    SendInput(1, &in, sizeof(in));
}
void vkTick(uint64_t now) {
    for (auto& j : g_vkeys) {
        if (!j.vk) continue;
        if (!j.down && now >= j.at) {
            // only into the game itself: never typed into another window the player switched to
            DWORD fpid = 0; void* fw = GetForegroundWindow(); if (fw) GetWindowThreadProcessId(fw, &fpid);
            if (g_capture || fpid != GetCurrentProcessId()) { j.vk = 0; continue; }
            if (j.mods & 1) vkSend(0x11, false);
            if (j.mods & 2) vkSend(0x10, false);
            if (j.mods & 4) vkSend(0x12, false);
            vkSend(j.vk, false); j.down = true;
        } else if (j.down && now >= j.up) {
            vkSend(j.vk, true);
            if (j.mods & 4) vkSend(0x12, true);
            if (j.mods & 2) vkSend(0x10, true);
            if (j.mods & 1) vkSend(0x11, true);
            j.vk = 0; j.down = false;
        }
    }
}
void vkQueue(uint16_t vk, uint16_t mods, uint64_t delay, uint64_t hold) {
    for (auto& j : g_vkeys) if (!j.vk) { j.vk = vk; j.mods = mods; j.at = nowMs() + delay; j.up = j.at + hold; j.down = false; return; }
}

// Paired animations (after the Paired Anim Player mod's verified PLAY_ENTITY_SCRIPTED_ANIM argument block: dict and
// clip hashes at +0x08/+0x0C, phase, rate, weight, filter, blend in/out, duration, flags at +0x2C, start phase +0x50).
constexpr uint64_t N_SCRIPTED_ANIM = 0xB818030E885E113Aull, N_DICT_EXISTS = 0xF280EAF2AC80BB34ull,
                   N_STOP_ANIM = 0x2BF15FF56800C95Eull, N_FREEZE_POS = 0x294E68AB82610485ull,
                   N_VEH_FWD_SPEED = 0x60ED09180606D50Bull, N_ON_SCREEN = 0x272487E09EC3EA2Aull,
                   N_ENT_VISIBLE = 0x37B27ED0E86B4B03ull, N_ENT_HEADING_SET = 0xBA3B9AE430D463F9ull,
                   N_IS_PLAYER_PED = 0x73934974EDACB3CBull, N_MISSION_ENT = 0xB24B442EEC7E6F09ull;
struct alignas(16) AnimBlock { uint8_t b[0x90]; };
void animBlock(AnimBlock& a, uint32_t dict, uint32_t clip, bool loop, int ms) {
    memset(a.b, 0, sizeof(a.b));
    auto u32 = [&](int off, uint32_t v) { memcpy(a.b + off, &v, 4); };
    auto f32 = [&](int off, float v) { memcpy(a.b + off, &v, 4); };
    u32(0x08, dict); u32(0x0C, clip); f32(0x10, 0.f); f32(0x14, 1.f); f32(0x18, 1.f); u32(0x1C, 0);
    f32(0x20, 8.f); f32(0x24, -8.f); int32_t d = ms > 0 ? ms : -1; memcpy(a.b + 0x28, &d, 4);
    uint64_t fl = loop ? 1 : 0; memcpy(a.b + 0x2C, &fl, 8);
}
struct PairJob { Entity a, b; uint32_t da, ca, db, cb; float fwd, side, hdg; bool loop; int ms; uint64_t until, stopAt; bool active, started; char req[24]; } g_pair;
void pairStop() {
    if (g_pair.started && nativeOk(N_STOP_ANIM)) {
        if (g_pair.a.valid() && ENTITY::DOES_ENTITY_EXIST(g_pair.a)) vh::invoke<void>(N_STOP_ANIM, g_pair.a, g_pair.da, g_pair.ca, -4.f);
        if (g_pair.b.valid() && ENTITY::DOES_ENTITY_EXIST(g_pair.b)) vh::invoke<void>(N_STOP_ANIM, g_pair.b, g_pair.db, g_pair.cb, -4.f);
    }
    g_pair.active = false; g_pair.started = false;
}
void pairReply(bool ok, const char* why) {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"paired\",\"req\":"); o.str(g_pair.req); o.kb("ok", ok); o.key("why"); o.str(why); o.ch('}');
    sendLine();
}
void pairTick(uint64_t now) {
    if (g_pair.started && g_pair.stopAt && now >= g_pair.stopAt) { pairStop(); return; }
    if (!g_pair.active || g_pair.started) return;
    if (!ENTITY::DOES_ENTITY_EXIST(g_pair.a) || !ENTITY::DOES_ENTITY_EXIST(g_pair.b)) { g_pair.active = false; pairReply(false, "someone left"); return; }
    vh::invoke<void>(N_REQ_DICT, g_pair.da); if (g_pair.db != g_pair.da) vh::invoke<void>(N_REQ_DICT, g_pair.db);
    bool loaded = vh::invoke<bool>(N_DICT_LOADED, g_pair.da) && vh::invoke<bool>(N_DICT_LOADED, g_pair.db);
    if (!loaded) { if (now > g_pair.until) { g_pair.active = false; pairReply(false, "the animation didn't load"); } return; }
    // B lines up in front of A, facing it (the mod's alignment: forward/side offsets, a heading turn)
    Vector3 pa = ENTITY::GET_ENTITY_COORDS(g_pair.a, FALSE);
    float h = ENTITY::GET_ENTITY_HEADING(g_pair.a);  // radians
    float fx = -fsin(h), fy = fsin(h + 1.5707963f), rx = fy, ry = -fx;
    Vector3 pb = v3(pa.x + fx * g_pair.fwd + rx * g_pair.side, pa.y + fy * g_pair.fwd + ry * g_pair.side, pa.z);
    if (nativeOk(N_SET_COORDS)) ENTITY::SET_ENTITY_COORDS(g_pair.b, pb, FALSE, FALSE, FALSE, FALSE, 0.f);
    if (nativeOk(N_ENT_HEADING_SET)) vh::invoke<void>(N_ENT_HEADING_SET, g_pair.b, h + g_pair.hdg / RAD2DEG);
    AnimBlock A, Bk;
    animBlock(A, g_pair.da, g_pair.ca, g_pair.loop, g_pair.ms);
    animBlock(Bk, g_pair.db, g_pair.cb, g_pair.loop, g_pair.ms);
    vh::invoke<void>(N_SCRIPTED_ANIM, g_pair.a, reinterpret_cast<Any>(&A));
    vh::invoke<void>(N_SCRIPTED_ANIM, g_pair.b, reinterpret_cast<Any>(&Bk));
    g_pair.started = true;
    g_pair.stopAt = g_pair.ms > 0 ? now + uint64_t(g_pair.ms) + 400 : (g_pair.loop ? now + 12000 : 0);
    pairReply(true, "");
}

// TAKECAR <req> <min m> <max m> <count>: up to <count> ordinary traffic cars (an ambient driver at the wheel, not the
// player's, not police, nobody's mission car) between min and max metres away and off screen; each is taken out of
// the world (frozen, hidden, below the street, left for the game to clean up) and where it was (position, heading,
// speed) goes back, so the visitor's own car takes its exact place in the traffic.
void takeCars(const char* req, float minD, float maxD, int count) {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"takecar\",\"req\":"); o.str(req); o.key("cars"); o.ch('[');
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 pc = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    int got = 0;
    if (count > 4) count = 4;
    if (nativeOk(N_NEARBY_VEHS) && nativeOk(N_SEAT_PED) && nativeOk(N_ON_SCREEN) && nativeOk(N_SET_COORDS)) {
        alignas(16) uint64_t vb[8] = {};
        vh::invoke<void>(N_NEARBY_VEHS, me, reinterpret_cast<Any>(vb));
        uint64_t arr = vb[0];
        Entity mine = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (readable(arr, 0x30)) {
            const uint64_t* q = reinterpret_cast<const uint64_t*>(arr);
            uint64_t cnt = q[2];
            if (cnt <= 256 && readable(arr + 0x28, size_t(cnt) * 16)) {
                for (uint64_t k = 0; k < cnt && got < count; ++k) {
                    Entity v; v.a = q[5 + k * 2]; v.b = q[6 + k * 2];
                    if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v) || v == mine) continue;
                    Vector3 vc = ENTITY::GET_ENTITY_COORDS(v, FALSE);
                    float d = dist3(vc, pc);
                    if (d < minD || d > maxD) continue;
                    if (vh::invoke<bool>(N_ON_SCREEN, v)) continue;
                    if (nativeOk(N_MISSION_ENT) && vh::invoke<bool>(N_MISSION_ENT, v)) continue;
                    if (nativeOk(N_VEH_CLASS)) { int c = vh::invoke<int>(N_VEH_CLASS, v); if (c == 8 || c == 13 || c == 14 || c == 15 || c == 16 || c == 18 || c == 21) continue; }  // bikes, boats, aircraft, emergency, trains
                    Entity drv = vh::invoke<Entity>(N_SEAT_PED, v, -1);
                    if (!drv.valid() || !ENTITY::DOES_ENTITY_EXIST(drv)) continue;
                    if (nativeOk(N_IS_PLAYER_PED) && vh::invoke<bool>(N_IS_PLAYER_PED, drv)) continue;
                    if (findComp(drv) || pedProtected(drv)) continue;
                    if (nativeOk(N_POP_TYPE)) { uint32_t pt = vh::invoke<uint32_t>(N_POP_TYPE, drv); if (pt == 6 || pt == 7) continue; }  // mission / permanent
                    float hd = ENTITY::GET_ENTITY_HEADING(v) * RAD2DEG, sp = ENTITY::GET_ENTITY_SPEED(v);
                    // out of the world: everyone inside, then the car
                    for (int seat = -1; seat < 6; ++seat) {
                        Entity x = vh::invoke<Entity>(N_SEAT_PED, v, seat);
                        if (x.valid() && ENTITY::DOES_ENTITY_EXIST(x) && nativeOk(N_ENT_VISIBLE)) vh::invoke<void>(N_ENT_VISIBLE, x, FALSE);
                    }
                    if (nativeOk(N_ENT_VISIBLE)) vh::invoke<void>(N_ENT_VISIBLE, v, FALSE);
                    ENTITY::SET_ENTITY_COORDS(v, v3(vc.x, vc.y, vc.z - 180.f), FALSE, FALSE, FALSE, FALSE, 0.f);
                    if (nativeOk(N_FREEZE_POS)) vh::invoke<void>(N_FREEZE_POS, v, TRUE);
                    if (got++) o.ch(',');
                    o.ch('{'); o.kf("x", vc.x); o.kf("y", vc.y); o.kf("z", vc.z); o.kf("h", hd); o.kf("sp", sp); o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(v) : 0, 16); o.ch('"'); o.ch('}');
                }
            }
        }
    }
    o.raw("]}");
    sendLine();
}

// ---------------------------------------------------------------- commands from the companion
char* nextField(char*& s) {  // tab-separated
    char* f = s;
    while (*s && *s != '\t') ++s;
    if (*s) *s++ = 0;
    return f;
}

// ---------------------------------------------------------------- the game's own UI (1.22)
// Hint box: VISE::_SHOW_HINT, a VISE native, called straight from here. Notices (tip, toast, banner, big, card,
// choice) and raw HUD messages: VISE hands its native Game UI table (vise_gameui_api_v1) only to the Luau plugin,
// so ViceNet writes a small Luau script (scripts\vicenet_ui.luau) at start. It reads this mailbox (its address
// is written into the script) with vise.memory.read each tick, calls vise.gameui, and writes acks and choice
// answers to its storage file (scripts\.data\vicenet_ui.json), which this plugin polls and passes on.
// Without the Luau bridge every notice falls back to the hint box.
constexpr uint64_t kShowHint = 0x56495345484E5431ull;  // "VISEHNT1": VISE::_SHOW_HINT
alignas(16) char g_hintT[256];
alignas(16) char g_hintB[256];
bool g_hintOk = true;
vise_native_ctx_v1 g_hintCtx;

bool showHint(const char* title, const char* body, float secs) {
    if (!g_host || !g_hintOk || !body || !*body) return false;
    scpy(g_hintT, title ? title : "", sizeof(g_hintT));
    scpy(g_hintB, body, sizeof(g_hintB));
    if (secs < 0.f || secs > 60.f) secs = 6.f;
    vise_native_ctx_v1& c = g_hintCtx;
    c.size = sizeof(c); c.arg_count = 7; c.return_count = 0; c.flags = 0;
    for (int i = 0; i < VISE_NATIVE_MAX_ARGS; ++i) c.args[i] = 0;
    c.args[0] = uint64_t(uintptr_t(g_hintT));
    c.args[1] = uint64_t(uintptr_t(g_hintB));
    uint32_t fb; memcpy(&fb, &secs, 4); c.args[2] = fb;
    vise_status_t st = g_host->invoke_native(g_host->ctx, kShowHint, &c);
    if (st == VISE_ERR_NOT_FOUND || st == VISE_ERR_NOT_SUPPORTED || st == VISE_ERR_INTERNAL) g_hintOk = false;
    return st == VISE_OK;
}

struct UiMail {
    char magic[8];
    volatile uint32_t seq;  // +8: the newest entry's number
    uint32_t pad;
    char text[4080];        // +16: entries "n\x1F kind\x1F title\x1F body\x1F secs\x1F answers(\x1E)\x1F pic\x1F req\n"
};
alignas(16) UiMail g_mail = {{'V', 'N', 'U', 'I', 'M', 'B', '1', 0}, 0, 0, {0}};
struct UiEntry { uint32_t n; char line[700]; };
UiEntry g_uiRing[8];
uint32_t g_uiSeq = 0;
bool g_uiReady = false;     // the Luau bridge answered for this session with vise.gameui available
char g_scriptsDir[520];     // ...\bin\scripts\ (empty: no Luau scripts folder)
char g_uiSession[32];

void uiRebuildMail() {
    // newest entries that fit, oldest first
    size_t total = 0; int first = 0;
    // collect in order n = seq-7 .. seq
    const UiEntry* order[8]; int k = 0;
    for (uint32_t n = (g_uiSeq > 7 ? g_uiSeq - 7 : 1); n <= g_uiSeq && n; ++n) {
        const UiEntry& e = g_uiRing[n % 8];
        if (e.n == n) order[k++] = &e;
    }
    first = k;
    for (int i = k - 1; i >= 0; --i) {
        size_t l = slen(order[i]->line);
        if (total + l + 1 >= sizeof(g_mail.text)) break;
        total += l; first = i;
    }
    size_t at = 0;
    for (int i = first; i < k; ++i) {
        size_t l = slen(order[i]->line);
        memcpy(g_mail.text + at, order[i]->line, l); at += l;
    }
    g_mail.text[at] = 0;
    g_mail.seq = g_uiSeq;
}

void appendU(char* d, size_t cap, uint64_t v) {
    char t[24]; int i = 0; do { t[i++] = char('0' + v % 10); v /= 10; } while (v);
    size_t n = slen(d); while (i && n + 1 < cap) d[n++] = t[--i]; d[n] = 0;
}
void appendS(char* d, size_t cap, const char* s) { size_t n = slen(d); scpy(d + n, s, cap - n); }

// UI kind title body secs answers pic req  (tabs; answers separated by '|')
void uiCommand(char* s) {
    char* kind = nextField(s);
    char* title = nextField(s);
    char* body = nextField(s);
    char* secs = nextField(s);
    char* answers = nextField(s);
    char* pic = nextField(s);
    char* req = nextField(s);
    float sec = parseF(secs);
    bool hint = sstarts(kind, "hint");
    if (sstarts(kind, "cancel") && !g_uiReady) return;
    if (!hint && !g_uiReady) {
        // (1.23) no Luau bridge: ViceNet.exe draws it itself (never the hint box: it covers half the screen)
        if (*req) { Out& o = g_out; o.reset(); o.raw("{\"t\":\"ui_answer\",\"req\":"); o.str(req); o.raw(",\"a\":-1}"); sendLine(); }
        return;
    }
    if (hint) { showHint(title, body, sec > 0 ? sec : 6.f); return; }
    UiEntry& e = g_uiRing[(g_uiSeq + 1) % 8];
    e.n = g_uiSeq + 1;
    e.line[0] = 0;
    char* L = e.line; size_t cap = sizeof(e.line);
    appendU(L, cap, e.n); appendS(L, cap, "\x1F"); appendS(L, cap, kind); appendS(L, cap, "\x1F");
    appendS(L, cap, title); appendS(L, cap, "\x1F"); appendS(L, cap, body); appendS(L, cap, "\x1F");
    appendS(L, cap, secs); appendS(L, cap, "\x1F");
    for (char* a = answers; *a; ++a) if (*a == '|') *a = '\x1E';
    appendS(L, cap, answers); appendS(L, cap, "\x1F"); appendS(L, cap, pic); appendS(L, cap, "\x1F");
    appendS(L, cap, req); appendS(L, cap, "\n");
    ++g_uiSeq;
    uiRebuildMail();
}

void uiWriteScript() {
    // ...\bin\plugins\ -> ...\bin\scripts\ ; only if the Luau scripts folder is there
    scpy(g_scriptsDir, g_dir, sizeof(g_scriptsDir));
    size_t n = slen(g_scriptsDir);
    if (n) --n;  // drop the trailing backslash
    while (n && g_scriptsDir[n - 1] != '\\') --n;
    g_scriptsDir[n] = 0;
    appendS(g_scriptsDir, sizeof(g_scriptsDir), "scripts\\");
    DWORD at = GetFileAttributesA(g_scriptsDir);
    if (at == INVALID_FILE_ATTRIBUTES || !(at & 0x10)) { g_scriptsDir[0] = 0; logLine("ViceNet: no scripts folder next to plugins: game notices use the hint box"); return; }
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), "vicenet_ui.luau");
    static char src[9000]; src[0] = 0;
    appendS(src, sizeof(src), "-- ViceNet " VN_VERSION ": written by ViceNet.asi at every game start (don't edit).\n"
        "-- Shows ViceNet's notices with the game's own UI (vise.gameui). Needs VISE 0.3.2+.\n"
        "local MAIL = ");
    appendU(src, sizeof(src), uint64_t(uintptr_t(&g_mail)));
    g_uiSession[0] = 0;
    appendU(g_uiSession, sizeof(g_uiSession), (uint64_t(uintptr_t(&g_mail)) ^ GetTickCount64()) & 0xFFFFFFFFFFull);
    appendS(src, sizeof(src), "\nlocal SESSION = \"");
    appendS(src, sizeof(src), g_uiSession);
    appendS(src, sizeof(src), "\"\n");
    appendS(src, sizeof(src), R"LUA(
local NOW = 0  -- ms since the script started, from the ticks' dt (VISE has no vise.uptime_ms; 2.0.28 stopped on it)
local last = -1
local ack = 0
local answers = {}
local pending = {}
local pics = {}
local picOrder = {}
local function avail()
  local ok, a = pcall(function() return vise.gameui ~= nil and vise.gameui.available() end)
  return ok and a == true
end
local function clean(s)
  s = string.gsub(s or "", "[|;\"\\%c]", " ")
  return s
end
local function save()
  local st = ""
  pcall(function() st = vise.gameui.status() end)
  vise.storage.set("out", SESSION .. "|" .. (avail() and "1" or "0") .. "|" .. tostring(ack) .. "|" .. table.concat(answers, ";") .. "|" .. string.sub(clean(st), 1, 300))
end
local function answer(req, a)
  if req == nil or req == "" then return end
  table.insert(answers, req .. ":" .. tostring(a))
  while #answers > 8 do table.remove(answers, 1) end
end
local function picture(path)
  if path == nil or path == "" then return nil end
  if pics[path] then return pics[path] end
  local ok, key = pcall(vise.gameui.picture_load, path)
  if not ok or not key then return nil end
  pics[path] = key
  table.insert(picOrder, path)
  if #picOrder > 12 then
    local old = table.remove(picOrder, 1)
    pcall(vise.gameui.picture_release, pics[old])
    pics[old] = nil
  end
  return key
end
local tags = {}
local tagGroup = {}
local function run(e)
  local kind, title, body, secs, ans, pic, req = e[2], e[3], e[4], tonumber(e[5]) or 0, e[6], e[7], e[8] or ""
  local tag = nil
  if string.sub(req, 1, 4) == "tag:" then
    tag = req; req = ""
    local slash = string.find(tag, "/", 1, true)  -- "tag:name/req": replaces the tagged one and answers too
    if slash then req = string.sub(tag, slash + 1); tag = string.sub(tag, 1, slash - 1) end
  end
  if tag ~= nil and tags[tag] ~= nil then
    local old = tags[tag]
    if tagGroup[tag] then pcall(vise.gameui.group_close, old) else pcall(vise.gameui.cancel, old) end
    tags[tag] = nil; tagGroup[tag] = nil
    for i = #pending, 1, -1 do if pending[i].id == old then table.remove(pending, i) end end
  end
  if kind == "cancel" then return end
  local list = nil
  if ans ~= nil and ans ~= "" then list = string.split(ans, "\30") end
  local key = picture(pic)
  local ok, id
  local raw = string.match(kind, "^hud(%d+)$")
  if kind == "group" then
    -- (2.0.26) the game's interaction group: one prompt per choice (1-4); the pick comes back like a choice's
    local why
    ok, id, why = pcall(vise.gameui.group, title, list or {})
    if not ok or not id then
      vise.log("ViceNet: vise.gameui.group refused (" .. tostring(title) .. "): " .. tostring(ok and (why or id) or id))
      answer(req, -1); return
    end
    if tag ~= nil then tags[tag] = id; tagGroup[tag] = true end
    pending[#pending + 1] = { id = id, req = req, group = true, till = NOW + math.max(secs, 8) * 1000 }
    return
  end
  if raw then
    ok, id = pcall(vise.gameui.hud, tonumber(raw), title, body, key, secs, list)
  else
    ok, id = pcall(vise.gameui.notice, kind, title, body, key, secs, list)
    if (not ok or not id) and key ~= nil then
      ok, id = pcall(vise.gameui.notice, kind, title, body, nil, secs, list)
    end
  end
  if not ok or not id then
    answer(req, -1)
    return
  end
  if tag ~= nil then tags[tag] = id end
  if list ~= nil and req ~= "" then
    pending[#pending + 1] = { id = id, req = req, till = NOW + math.max(secs, 8) * 1000 + 2000 }
  elseif req ~= "" then
    answer(req, 0)
  end
end
local saidReady = false
vise.on_tick(function(dt)
  NOW += (tonumber(dt) or 0) * 1000
  if not vise.native.available() then return end
  if not saidReady then saidReady = true; save() end
  local changed = false
  local b = vise.memory.read(MAIL + 8, 4)
  if b ~= nil then
    local seq = buffer.readu32(b, 0)
    if last < 0 then last = seq end
    if seq ~= last then
      local text = vise.memory.read_string(MAIL + 16) or ""
      for line in string.gmatch(text, "[^\n]+") do
        local e = string.split(line, "\31")
        local n = tonumber(e[1]) or 0
        if n > last then run(e); ack = n; changed = true end
      end
      last = seq
    end
  end
  for i = #pending, 1, -1 do
    local p = pending[i]
    local ok, a
    if p.group then ok, a = pcall(vise.gameui.group_poll, p.id) else ok, a = pcall(vise.gameui.hud_poll, p.id) end
    if ok and type(a) == "number" and a > 0 then
      if p.group then pcall(vise.gameui.group_close, p.id) end
      answer(p.req, a); table.remove(pending, i); changed = true
    elseif NOW > p.till then
      if p.group then pcall(vise.gameui.group_close, p.id) else pcall(vise.gameui.cancel, p.id) end
      answer(p.req, 0); table.remove(pending, i); changed = true
    end
  end
  if changed then save() end
end)
)LUA");
    HANDLE f = CreateFileA(path, GENERIC_WRITE, 1, nullptr, 2 /* CREATE_ALWAYS */, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) { g_scriptsDir[0] = 0; return; }
    DWORD w = 0; WriteFile(f, src, DWORD(slen(src)), &w, nullptr); CloseHandle(f);
    logLine("ViceNet: wrote scripts\\vicenet_ui.luau (game notices through vise.gameui)");
}

// Every ~0.5 s: the Luau bridge's storage file: ready flag, acks and choice answers, passed on to ViceNet.exe.
uint64_t g_uiNextPoll = 0;
char g_uiSent[8][48];
int g_uiSentN = 0;
void uiPoll() {
    if (!g_scriptsDir[0]) return;
    uint64_t now = nowMs();
    if (now < g_uiNextPoll) return;
    g_uiNextPoll = now + 500;
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), ".data\\vicenet_ui.json");
    HANDLE f = CreateFileA(path, GENERIC_READ, 7, nullptr, OPEN_EXISTING, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    char buf[2048]; DWORD rd = 0; ReadFile(f, buf, sizeof(buf) - 1, &rd, nullptr); CloseHandle(f);
    buf[rd] = 0;
    // {"out":"SESSION|ready|ack|req:a;req:a|status"}
    const char* p = buf;
    while (*p && !(p[0] == '"' && sstarts(p + 1, "out\""))) ++p;
    if (!*p) return;
    p += 5;
    while (*p && *p != '"') ++p;
    if (!*p) return;
    ++p;
    char v[1600]; size_t n = 0;
    while (*p && *p != '"' && n + 1 < sizeof(v)) v[n++] = *p++;
    v[n] = 0;
    char* s = v;
    char* fld[5] = {}; int k = 0;
    fld[k++] = s;
    for (; *s && k < 5; ++s) if (*s == '|') { *s = 0; fld[k++] = s + 1; }
    if (k < 4 || !sstarts(fld[0], g_uiSession) || slen(fld[0]) != slen(g_uiSession)) return;  // an old session's file
    bool ready = fld[1][0] == '1';
    static uint64_t nextState = 0;
    if (ready != g_uiReady || now >= nextState) {  // (2.0.29) and every 10 s: a line sent before ViceNet.exe was connected was lost
        g_uiReady = ready; nextState = now + 10000;
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"ui_bridge\",\"ready\":"); o.raw(ready ? "true" : "false");
        o.raw(",\"hint\":"); o.raw(g_hintOk ? "true" : "false");
        o.raw(",\"status\":"); o.str(k > 4 ? fld[4] : ""); o.ch('}');
        sendLine();
    }
    // answers "req:a;req:a"
    char* a = fld[3];
    while (*a) {
        char* e = a; while (*a && *a != ';') ++a;
        if (*a) *a++ = 0;
        char* c = e; while (*c && *c != ':') ++c;
        if (!*c) continue;
        *c = 0;
        bool seen = false;
        for (int i = 0; i < g_uiSentN; ++i) if (sstarts(g_uiSent[i], e) && slen(g_uiSent[i]) == slen(e)) seen = true;
        if (seen) continue;
        scpy(g_uiSent[g_uiSentN % 8], e, sizeof(g_uiSent[0]));
        if (g_uiSentN < 8) ++g_uiSentN; else { for (int i = 0; i < 7; ++i) scpy(g_uiSent[i], g_uiSent[i + 1], sizeof(g_uiSent[0])); scpy(g_uiSent[7], e, sizeof(g_uiSent[0])); }
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"ui_answer\",\"req\":"); o.str(e); o.raw(",\"a\":"); o.raw(c + 1); o.ch('}');
        sendLine();
    }
}


// ---------------------------------------------------------------- in-game apps (2.0.28)
// VISE 0.4's UI kit and phone app shell are Luau libraries (scripts\lib\ui_kit.luau, phone_app.luau), so a second
// small script (scripts\vicenet_apps.luau) puts ViceNet's settings page on the kit's shared Mods page and draws
// the ViceNet phone inside the game phone's screen. ViceNet.exe sends the page rows (APPSET) and the phone's
// current screen (APPPHONE); they wait here for the script, which reads them with vise.memory.read. What the
// player changes comes back through the script's storage file (scripts\.data\vicenet_apps.json). A VISE without
// those libraries: the script says so and nothing else changes (the F2 phone stays ViceNet's own overlay).
struct AppMail {
    char magic[8];
    volatile uint32_t setSeq;  // +8
    uint32_t setLen;           // +12
    volatile uint32_t phSeq;   // +16
    uint32_t phLen;            // +20
    volatile uint32_t openSeq; // +24: (2.0.30) open the settings page (Up in ViceNet's text box)
    uint32_t pad;              // +28
    char set[16384];           // +32
    char ph[16384];            // +32 + 16384
};
alignas(16) AppMail g_app = {{'V', 'N', 'A', 'P', 'P', 'S', '1', 0}, 0, 0, 0, 0, 0, 0, {0}, {0}};
char g_appSession[32];
bool g_appOn = false;  // the script was written
int g_appKit = -1, g_appPhone = -1;
char g_appInst[24];
uint32_t g_appLastEv = 0;
uint64_t g_appNextPoll = 0, g_appNextState = 0;

void appStore(bool phone, const char* s) {
    char* d = phone ? g_app.ph : g_app.set;
    size_t cap = phone ? sizeof(g_app.ph) : sizeof(g_app.set);
    size_t n = slen(s);
    if (n + 1 > cap) n = cap - 1;
    memcpy(d, s, n); d[n] = 0;
    if (phone) { g_app.phLen = uint32_t(n); ++g_app.phSeq; }
    else { g_app.setLen = uint32_t(n); ++g_app.setSeq; }
}

void appWriteScript() {
    if (!g_scriptsDir[0]) return;
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), "vicenet_apps.luau");
    static char src[16000]; src[0] = 0;
    appendS(src, sizeof(src), "-- ViceNet " VN_VERSION ": written by ViceNet.asi at every game start (don't edit).\n"
        "-- ViceNet's settings on the UI kit's Mods page (F10 / LB+RB) and the ViceNet phone in the game phone. Needs VISE 0.4+.\n"
        "local APP = ");
    appendU(src, sizeof(src), uint64_t(uintptr_t(&g_app)));
    g_appSession[0] = 0;
    appendU(g_appSession, sizeof(g_appSession), (uint64_t(uintptr_t(&g_app)) ^ (GetTickCount64() * 7919)) & 0xFFFFFFFFFFull);
    appendS(src, sizeof(src), "\nlocal SESSION = \"");
    appendS(src, sizeof(src), g_appSession);
    appendS(src, sizeof(src), "\"\n");
    appendS(src, sizeof(src), R"LUA(
local okKit, UI = pcall(require, "ui_kit")
if not okKit or type(UI) ~= "table" then UI = nil end
local okPh, PhoneApp = pcall(require, "phone_app")
if not okPh or type(PhoneApp) ~= "table" then PhoneApp = nil end
local INST = tostring(math.random(1, 999999999))
local NOW = 0  -- ms, from the ticks' dt
local evs, evn = {}, 0
local registered = false
local hudFrames, hudSeen, hudAt = 0, -1, -100000
local lastSave = 0
local function clean(s) return (string.gsub(tostring(s or ""), "[|;\"\\%c]", " ")) end
local function phoneOk() return PhoneApp ~= nil and NOW - hudAt < 3000 end
local function save()
  lastSave = NOW
  vise.storage.set("out", SESSION .. "|" .. INST .. "|" .. (registered and "1" or "0") .. "|" .. (phoneOk() and "1" or "0") .. "|" .. table.concat(evs, ";"))
end
local function event(s)
  evn += 1
  table.insert(evs, tostring(evn) .. ":" .. clean(s))
  while #evs > 12 do table.remove(evs, 1) end
  save()
end
local function readText(at, len)
  local parts, off = {}, 0
  while off < len do
    local n = math.min(4096, len - off)
    local b = vise.memory.read(at + off, n)
    if b == nil then return nil end
    table.insert(parts, buffer.readstring(b, 0, n))
    off += n
  end
  return table.concat(parts)
end
-- block: seq at +seqOff, length after it, text at +dataOff
local seen = {}
local function readBlock(seqOff, dataOff, cap)
  local h = vise.memory.read(APP + seqOff, 8)
  if h == nil then return nil end
  local seq, len = buffer.readu32(h, 0), math.min(buffer.readu32(h, 4), cap)
  if seen[seqOff] == seq then return nil end
  local t = readText(APP + dataOff, len)
  local h2 = vise.memory.read(APP + seqOff, 4)
  if t == nil or h2 == nil or buffer.readu32(h2, 0) ~= seq then return nil end
  seen[seqOff] = seq
  return t
end

-- Settings: a purple page, built fresh from the newest rows each time it's opened from the Mods page
local setModel = ""
local function fmt(v) return string.format("%g", tonumber(v) or 0) end
local function buildPage()
  local tabs, byTab = {}, {}
  for _, line in ipairs(string.split(setModel, "\29")) do
    local f = string.split(line, "\31")
    if #f >= 11 then
      local key, tab, kind, label, val, desc = f[1], f[2], f[3], f[4], f[5], f[11]
      local t = byTab[tab]
      if t == nil then t = { name = tab, rows = {} }; byTab[tab] = t; table.insert(tabs, t) end
      local row = nil
      if kind == "toggle" then
        row = UI.toggle(label, val == "1", function(on) event("s=" .. key .. "=" .. (on and "1" or "0")) end, { id = key, desc = desc })
      elseif kind == "slider" then
        local mn, mx, st = tonumber(f[8]) or 0, tonumber(f[9]) or 1, tonumber(f[10]) or 1
        row = UI.slider(label, { min = mn, max = mx, step = st, value = math.clamp(tonumber(val) or mn, mn, mx), id = key, desc = desc },
          function(v) event("s=" .. key .. "=" .. fmt(v)) end)
      elseif kind == "choice" then
        local opts, labels = string.split(f[6], "\30"), string.split(f[7], "\30")
        local idx = 1
        for i, o in ipairs(opts) do if o == val then idx = i end end
        row = UI.choice(label, labels, idx, function(_text, i) if opts[i] ~= nil then event("s=" .. key .. "=" .. opts[i]) end end, { id = key, desc = desc })
      end
      if row ~= nil then table.insert(t.rows, row) end
    end
  end
  if #tabs == 0 then
    tabs = { { name = "ViceNet", rows = { UI.info("ViceNet.exe", "not connected yet", { desc = "Start the game with ViceNet.exe running." }) } } }
  end
  return UI.page({ title = "ViceNet", tabs = tabs })
end
local function openPage()
  local p = buildPage()
  if p == nil then return end
  if p.open ~= nil then p:open() else UI.focus(p) end
end
if UI ~= nil then
  local ok, err = pcall(UI.register, "ViceNet", openPage, { desc = "AI people: subtitles, companions, the world. Everything else is on the dashboard." })
  registered = ok
  if not ok then vise.log("ViceNet: UI kit register failed: " .. tostring(err)) end
end

-- Phone: ViceNet.exe works the phone (same keys as the F2 phone); this draws its screen inside the game phone
local view = nil
local app = nil
if PhoneApp ~= nil then
  local ok, a = pcall(PhoneApp.create_app, { id = "vicenet", title = "Messages", subtitle = "", rows = {} })
  if ok then app = a else PhoneApp = nil end
end
local function parseView(text)
  if text == nil or text == "" then return nil end
  local items = string.split(text, "\29")
  local head = string.split(items[1], "\31")
  local v = { title = head[1] or "", sub = head[2] or "", hint = head[3] or "", status = head[4] or "", items = {}, thread = false }
  for i = 2, #items do
    local f = string.split(items[i], "\31")
    local it = { k = f[1] or "", a = f[2] or "", b = f[3] or "", c = f[4] or "" }
    if it.k == "i" then v.thread = true end
    table.insert(v.items, it)
  end
  return v
end
local WHITE, DIM, ACC, SEL, GOOD, WARN = { 0.95, 0.96, 0.99, 1 }, { 0.6, 0.64, 0.72, 1 }, { 0.98, 0.28, 0.56, 1 }, { 0.22, 0.18, 0.30, 0.98 }, { 0.55, 0.94, 0.66, 1 }, { 1, 0.72, 0.3, 1 }
local function text(x, y, s, c) vise.ui.draw_text(x, y, s, c[1], c[2], c[3], c[4]) end
local function tw(s) local w = vise.ui.measure_text(s); return tonumber(w) or (#s * 7) end
local function lineH() local _, h = vise.ui.measure_text("Ag"); return math.max(14, (tonumber(h) or 14)) + 3 end
local function wrap(s, maxw)
  local out, line = {}, ""
  for word in string.gmatch(s, "%S+") do
    local t = (line == "") and word or (line .. " " .. word)
    if line ~= "" and tw(t) > maxw then table.insert(out, line); line = word else line = t end
  end
  if line ~= "" then table.insert(out, line) end
  if #out == 0 then out[1] = "" end
  return out
end
local function fit(s, maxw)
  if tw(s) <= maxw then return s end
  while #s > 1 and tw(s .. "...") > maxw do s = string.sub(s, 1, #s - 1) end
  return s .. "..."
end
local function tail(s, maxw)
  while #s > 1 and tw(s) > maxw do s = string.sub(s, 2) end
  return s
end
local function noteCol(c) if c == "good" then return GOOD elseif c == "warn" then return WARN end return DIM end
local function drawList(x, y, w, h, items)
  local lh = lineH()
  local hs, sel = {}, 0
  for i, it in ipairs(items) do
    if it.k == "C" or it.k == "R" or it.k == "B" then sel = i end
    if it.k == "C" or it.k == "c" then hs[i] = lh * 2 + 12
    elseif it.k == "n" then hs[i] = #wrap(it.a, w - 16) * lh + 6
    elseif it.k == "f" then hs[i] = lh + 18
    else hs[i] = lh + 10 end
  end
  local first = 1
  if sel > 0 then
    local total = 0
    for i = sel, 1, -1 do
      total += hs[i]
      if total > h then first = i + 1; break end
    end
  end
  local cy = y
  for i = first, #items do
    local it, rh = items[i], hs[i]
    if cy + rh > y + h then break end
    local on = it.k == "C" or it.k == "R" or it.k == "B"
    if on then
      vise.ui.draw_rect(x, cy, w, rh - 2, SEL[1], SEL[2], SEL[3], SEL[4], 7)
      vise.ui.draw_rect(x, cy + 4, 3, rh - 10, ACC[1], ACC[2], ACC[3], ACC[4], 2)
    end
    if it.k == "C" or it.k == "c" then
      local badge = tonumber(it.c) or 0
      local right = 10
      if badge > 0 then
        local s = tostring(badge)
        local bw = tw(s) + 12
        vise.ui.draw_rect(x + w - bw - 6, cy + 6, bw, lh, ACC[1], ACC[2], ACC[3], 1, 8)
        text(x + w - bw, cy + 7, s, WHITE)
        right = bw + 14
      end
      text(x + 10, cy + 5, fit(it.a, w - 20 - right), WHITE)
      text(x + 10, cy + 5 + lh, fit(it.b, w - 20), badge > 0 and WHITE or (it.b == "typing..." and GOOD or DIM))
    elseif it.k == "R" or it.k == "r" then
      local rw = 0
      if it.b ~= "" then rw = tw(it.b) + 10; text(x + w - rw, cy + 5, it.b, ACC) end
      text(x + 10, cy + 5, fit(it.a, w - 20 - rw), WHITE)
    elseif it.k == "B" or it.k == "b" then
      text(x + (w - tw(it.a)) / 2, cy + 5, it.a, GOOD)
    elseif it.k == "n" then
      for k, l in ipairs(wrap(it.a, w - 16)) do text(x + 8, cy + 2 + (k - 1) * lh, l, noteCol(it.b)) end
    elseif it.k == "f" then
      vise.ui.draw_rect(x + 4, cy + 2, w - 8, lh + 12, 0.15, 0.16, 0.2, 1, 8)
      local caret = (math.floor(hudFrames / 30) % 2 == 0) and "|" or " "
      if it.a == "" then text(x + 12, cy + 8, it.b .. caret, DIM) else text(x + 12, cy + 8, tail(it.a, w - 30) .. caret, WHITE) end
    end
    cy += rh
  end
end
local function drawThread(x, y, w, h, items)
  local lh = lineH()
  local inp, ments, msgs, top = nil, {}, {}, nil
  for _, it in ipairs(items) do
    if it.k == "i" then inp = it
    elseif it.k == "@" or it.k == "@!" then table.insert(ments, it)
    elseif it.k == "n" then top = it
    else table.insert(msgs, it) end
  end
  local ih = lh + 12
  local iy = y + h - ih
  vise.ui.draw_rect(x + 2, iy, w - 4, ih, 0.15, 0.16, 0.2, 1, 9)
  local caret = (math.floor(hudFrames / 30) % 2 == 0) and "|" or " "
  if inp == nil or inp.a == "" then text(x + 10, iy + 6, ((inp and inp.b) or "Text message") .. caret, DIM)
  else text(x + 10, iy + 6, tail(inp.a, w - 28) .. caret, WHITE) end
  local miny = y + (top and lh + 4 or 0)
  if top then text(x + (w - tw(top.a)) / 2, y, top.a, DIM) end
  local cy = iy - 6
  local maxw = math.floor(w * 0.74)
  for i = #msgs, 1, -1 do
    local m = msgs[i]
    if m.k == "t" then
      if cy - lh - 8 < miny then break end
      cy -= lh + 8
      vise.ui.draw_rect(x + 4, cy, tw("...") + 18, lh + 6, 0.17, 0.18, 0.22, 1, 9)
      text(x + 13, cy + 2, "...", WHITE)
      cy -= 6
    elseif m.k == "e" then
      local ls = wrap(m.a, w - 20)
      local bh = #ls * lh
      if cy - bh < miny then break end
      cy -= bh
      for k, l in ipairs(ls) do text(x + (w - tw(l)) / 2, cy + (k - 1) * lh, l, DIM) end
      cy -= 6
    else
      local mine = m.k == "m>"
      local ls = wrap(m.a, maxw - 16)
      local bw = 0
      for _, l in ipairs(ls) do bw = math.max(bw, tw(l)) end
      local acts = m.c ~= "" and wrap(m.c, maxw - 16) or {}
      for _, al in ipairs(acts) do bw = math.max(bw, tw(al)) end
      bw += 16
      local bh = #ls * lh + 8 + #acts * lh
      local sh = m.b ~= "" and lh or 0
      if cy - bh - sh < miny then break end
      cy -= bh
      local bx = mine and (x + w - 4 - bw) or (x + 4)
      if mine then vise.ui.draw_rect(bx, cy, bw, bh, 0.17, 0.48, 0.94, 1, 10)
      else vise.ui.draw_rect(bx, cy, bw, bh, 0.17, 0.18, 0.22, 1, 10) end
      for k, l in ipairs(ls) do text(bx + 8, cy + 4 + (k - 1) * lh, l, WHITE) end
      for k, al in ipairs(acts) do text(bx + 8, cy + 4 + (#ls + k - 1) * lh, al, GOOD) end
      if sh > 0 then
        cy -= sh
        if mine then text(x + w - 6 - tw(m.b), cy, m.b, DIM) else text(x + 6, cy, m.b, DIM) end
      end
      cy -= 6
    end
  end
  if #ments > 0 then
    local mh = #ments * (lh + 4) + 8
    local my = iy - mh - 4
    vise.ui.draw_rect(x + 4, my, w - 8, mh, 0.12, 0.14, 0.18, 0.98, 8)
    for k, it in ipairs(ments) do
      local ry = my + 4 + (k - 1) * (lh + 4)
      if it.k == "@!" then vise.ui.draw_rect(x + 6, ry, w - 12, lh + 4, SEL[1], SEL[2], SEL[3], SEL[4], 6) end
      text(x + 12, ry + 2, fit("@" .. it.a, w - 24), WHITE)
    end
  end
end
local function drawBody(x, y, w, h)
  local v = view
  if v == nil then return end
  local lh = lineH()
  local foot = 0
  if v.hint ~= "" then foot += lh + 4 end
  if v.status ~= "" then foot += lh * 2 + 4 end
  local bh = h - foot
  if v.thread then drawThread(x, y, w, bh, v.items) else drawList(x, y, w, bh, v.items) end
  local fy = y + bh + 2
  if v.status ~= "" then
    for k, l in ipairs(wrap(v.status, w - 12)) do
      if k > 2 then break end
      text(x + (w - tw(l)) / 2, fy, l, WARN); fy += lh
    end
  end
  if v.hint ~= "" then text(x + 4, fy + 2, fit(v.hint, w - 8), DIM) end
end
if PhoneApp ~= nil and vise.ui ~= nil and vise.ui.on_hud ~= nil then
  vise.ui.on_hud(function()
    hudFrames += 1
    if view == nil or app == nil then return end
    app.title = view.title
    app.subtitle = view.sub
    app.visible = true
    app:draw(drawBody)
  end)
end

local wasPhone = false
local openSeen = nil
vise.on_tick(function(dt)
  NOW += (tonumber(dt) or 0) * 1000
  if UI ~= nil then pcall(UI.tick, dt) end
  local now = NOW
  if hudFrames ~= hudSeen then hudSeen = hudFrames; hudAt = now end
  local t = readBlock(8, 32, 16384)
  if t ~= nil then setModel = t end
  t = readBlock(16, 32 + 16384, 16384)
  if t ~= nil then view = parseView(t) end
  local ob = vise.memory.read(APP + 24, 4)
  if ob ~= nil then
    local oseq = buffer.readu32(ob, 0)
    if openSeen == nil then openSeen = oseq
    elseif oseq ~= openSeen then
      openSeen = oseq
      if UI ~= nil then
        local ok, err = pcall(openPage)
        if not ok then vise.log("ViceNet: settings page didn't open: " .. tostring(err)) end
      end
    end
  end
  local p = phoneOk()
  if p ~= wasPhone or now - lastSave > 5000 then wasPhone = p; save() end
end)
)LUA");
    HANDLE f = CreateFileA(path, GENERIC_WRITE, 1, nullptr, 2 /* CREATE_ALWAYS */, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    DWORD w = 0; WriteFile(f, src, DWORD(slen(src)), &w, nullptr); CloseHandle(f);
    g_appOn = slen(src) + 1 < sizeof(src);
    logLine(g_appOn ? "ViceNet: wrote scripts\\vicenet_apps.luau (settings page and phone app on VISE 0.4's UI kit)" : "ViceNet: vicenet_apps.luau didn't fit");
}

// Every ~0.5 s: what the apps script says: kit/phone there, and settings the player changed.
void appPoll() {
    if (!g_appOn) return;
    uint64_t now = nowMs();
    if (now < g_appNextPoll) return;
    g_appNextPoll = now + 500;
    char path[600]; scpy(path, g_scriptsDir, sizeof(path)); appendS(path, sizeof(path), ".data\\vicenet_apps.json");
    HANDLE f = CreateFileA(path, GENERIC_READ, 7, nullptr, OPEN_EXISTING, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    char buf[4096]; DWORD rd = 0; ReadFile(f, buf, sizeof(buf) - 1, &rd, nullptr); CloseHandle(f);
    buf[rd] = 0;
    // {"out":"SESSION|INST|kit|phone|n:ev;n:ev"}
    const char* p = buf;
    while (*p && !(p[0] == '"' && sstarts(p + 1, "out\""))) ++p;
    if (!*p) return;
    p += 5;
    while (*p && *p != '"') ++p;
    if (!*p) return;
    ++p;
    char v[3000]; size_t n = 0;
    while (*p && *p != '"' && n + 1 < sizeof(v)) v[n++] = *p++;
    v[n] = 0;
    char* s = v;
    char* fld[5] = {}; int k = 0;
    fld[k++] = s;
    for (; *s && k < 5; ++s) if (*s == '|') { *s = 0; fld[k++] = s + 1; }
    if (k < 5 || !sstarts(fld[0], g_appSession) || slen(fld[0]) != slen(g_appSession)) return;
    if (!(sstarts(fld[1], g_appInst) && slen(fld[1]) == slen(g_appInst))) {  // the script (re)loaded: its events count from 1 again
        scpy(g_appInst, fld[1], sizeof(g_appInst));
        g_appLastEv = 0;
    }
    int kit = fld[2][0] == '1', ph = fld[3][0] == '1';
    if (kit != g_appKit || ph != g_appPhone || now >= g_appNextState) {
        g_appKit = kit; g_appPhone = ph; g_appNextState = now + 10000;
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"app_bridge\",\"kit\":"); o.raw(kit ? "true" : "false");
        o.raw(",\"phone\":"); o.raw(ph ? "true" : "false"); o.ch('}');
        sendLine();
    }
    char* a = fld[4];
    uint32_t top = g_appLastEv;
    while (*a) {
        char* e = a; while (*a && *a != ';') ++a;
        if (*a) *a++ = 0;
        char* c = e; while (*c && *c != ':') ++c;
        if (!*c) continue;
        *c = 0;
        uint32_t num = uint32_t(parseF(e));
        if (num <= g_appLastEv) continue;
        if (num > top) top = num;
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"app_ev\",\"e\":"); o.str(c + 1); o.ch('}');
        sendLine();
    }
    g_appLastEv = top;
}

void handleLine(char* line) {
    char* s = line;
    char* cmd = nextField(s);
    if (cmd[0] == 'R' && cmd[1] == 0) {
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        DrawCmd& c = d.cmd[d.n++];
        c.type = 'R';
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.w = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 8));
    } else if (cmd[0] == 'T' && cmd[1] == 0) {
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        DrawCmd c;
        c.type = 'T';
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 8));
        c.align = uint8_t(parseI(nextField(s)));
        const char* txt = s;
        size_t n = slen(txt);
        if (d.tn + int(n) + 1 > int(sizeof(d.text))) return;
        c.text = uint16_t(d.tn);
        memcpy(d.text + d.tn, txt, n + 1);
        d.tn += int(n) + 1;
        d.cmd[d.n++] = c;
    } else if (cmd[0] == 'I' && cmd[1] == 0) {
        // I x y w h alpha(hex 2) path
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        DrawCmd c;
        c.type = 'I'; c.align = 0;
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.w = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 2));
        const char* txt = s;
        size_t n = slen(txt);
        if (n == 0 || n >= 200 || d.tn + int(n) + 1 > int(sizeof(d.text))) return;
        c.text = uint16_t(d.tn);
        memcpy(d.text + d.tn, txt, n + 1);
        d.tn += int(n) + 1;
        d.cmd[d.n++] = c;
    } else if (cmd[0] == 'A' && cmd[1] == 0) {
        // A id up dy size rgba text: overhead text above a ped's head
        DrawList& d = g_lists[g_front ^ 1];
        if (!g_building || d.n >= 600) return;
        Entity e = parseId(nextField(s));
        DrawCmd c;
        c.type = 'A'; c.align = 1;
        c.x = parseF(nextField(s)); c.y = parseF(nextField(s)); c.h = parseF(nextField(s));
        c.rgba = uint32_t(parseHex(nextField(s), 8));
        int k = 0;
        while (k < d.an && d.anchor[k] != e) ++k;
        if (k == d.an) { if (d.an >= 32) return; d.anchor[d.an++] = e; }
        c.w = float(k);
        const char* txt = s;
        size_t n = slen(txt);
        if (d.tn + int(n) + 1 > int(sizeof(d.text))) return;
        c.text = uint16_t(d.tn);
        memcpy(d.text + d.tn, txt, n + 1);
        d.tn += int(n) + 1;
        d.cmd[d.n++] = c;
    } else if (sstarts(cmd, "FRAME")) {
        DrawList& d = g_lists[g_front ^ 1];
        d.n = 0; d.tn = 0; d.an = 0; g_building = true;
    } else if (sstarts(cmd, "END")) {
        if (g_building) { g_front ^= 1; g_building = false; }
    } else if (sstarts(cmd, "CAPTURE")) {
        bool on = parseI(nextField(s)) != 0;
        // a CAPTURE 0 that was sent before the text box key was pressed doesn't undo the early capture
        if (on || !g_capturePendingUntil || nowMs() > g_capturePendingUntil) g_capture = on;
        if (on) g_capturePendingUntil = 0;
    } else if (sstarts(cmd, "KEYS")) {
        int n = 0, idx = 0;
        while (*s && n < 16) {
            char* f = s;
            while (*s && *s != ',') ++s;
            if (*s) *s++ = 0;
            int v = int(parseI(f)) & 0xFF;  // (1.23) combos: the modifiers are checked by ViceNet.exe
            if (idx == 0 && v > 0) g_menuKey = uint16_t(v);
            if (idx == 1) g_talkKey = uint16_t(v > 0 ? v : 0);
            ++idx;
            if (v > 0) g_watch[n++] = uint16_t(v);
        }
        g_watchCount = n;
    } else if (sstarts(cmd, "MUTE")) {
        bool sp = parseI(nextField(s)) != 0, pain = parseI(nextField(s)) != 0;
        char* mode = nextField(s);
        g_muteList = mode[0] == 'l';  // "list": only the peds in MUTEIDS
        if (g_muteSpeech && !sp) applyMute(false);
        if (g_mutePain && !pain && nativeOk(N_DISABLE_PAIN))
            for (int i = 0; i < g_pedCount; ++i) AUDIO::DISABLE_PED_PAIN_AUDIO(g_peds[i], FALSE);
        g_muteSpeech = sp; g_mutePain = pain;
    } else if (sstarts(cmd, "MUTEIDS")) {
        int n = 0;
        char* f = nextField(s);
        while (*f && *f != '-' && n < 64) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            g_muteIds[n++] = parseId(q);
        }
        g_muteN = n;
    } else if (sstarts(cmd, "RADIUS")) {
        float r = parseF(nextField(s));
        if (r >= 5.f && r <= 150.f) g_radius = r;
    } else if (sstarts(cmd, "SPEAK")) {
        Entity e = parseId(nextField(s));
        bool on = parseI(nextField(s)) != 0;
        for (auto& sp : g_speaking) if (sp == e) sp = Entity{};
        if (on) for (auto& sp : g_speaking) if (!sp.valid()) { sp = e; break; }
        // (1.30) whoever talks is seen: a ped the game left hidden (a spawn, a respawn at a meeting point) is made
        // visible again, unless ViceNet itself has them "inside" a building
        if (on && e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !pedProtected(e)) {
            bool inside = false;
            for (auto& x : g_inside) if (x.ped.valid() && x.ped == e) inside = true;
            if (!inside) { ENTITY::SET_ENTITY_VISIBLE(e, TRUE); ENTITY::RESET_ENTITY_ALPHA(e); g_reshow = e; g_reshowUntil = nowMs() + 4000; }
        }
        if (!on && e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !pedProtected(e)) {
            if (nativeOk(N_STOP_AMBIENT_SPEECH)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(e, 0);  // the silent line ends with ours
            if (g_lipsync && nativeOk(N_VOICE_VOLUME)) PED::_SET_PED_VOICE_VOLUME(e, 1.0f);       // muting (if any) is reapplied
        }
    } else if (sstarts(cmd, "CALMNEAR")) {
        g_calmNear = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "OVERHEAD")) {
        g_ohNear = parseF(nextField(s)); g_ohFar = parseF(nextField(s)); g_ohMinA = parseF(nextField(s));
    } else if (sstarts(cmd, "THREATEV")) {
        g_threatEv = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "VOICELOS")) {
        g_voiceLos = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "HEADLOOK")) {
        g_headLook = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "LIPSYNC")) {
        g_lipsync = parseI(nextField(s)) != 0;
    } else if (sstarts(cmd, "ACT")) {
        char* name = nextField(s);
        Entity p = parseId(nextField(s));
        Entity t = parseId(nextField(s));
        runAction(name, p, t, nextField(s));
    } else if (sstarts(cmd, "FACE")) {
        // FACE <id> <anim hash> <dict hash>: a facial clip on a ped ViceNet voices. GTA VI's anim natives take
        // name HASHES (REQUEST_ANIM_DICT / HAS_ANIM_DICT_LOADED / PLAY_FACIAL_ANIM: Hash slots in openrage's native DB).
        Entity p = parseId(nextField(s));
        uint32_t anim = uint32_t(parseI(nextField(s))), dict = uint32_t(parseI(nextField(s)));
        bool ifQuiet = parseI(nextField(s)) != 0;  // (1.31) only when the game's own lip sync isn't moving the mouth
        if (anim && dict && p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && !pedProtected(p) && nativeOk(N_PLAY_FACIAL) && nativeOk(N_REQ_DICT) && nativeOk(N_DICT_LOADED)) {
            if (ifQuiet && nativeOk(N_SPEECH_PLAYING) && AUDIO::IS_AMBIENT_SPEECH_PLAYING(p)) {
                // the silent vanilla line has the mouth already
            } else {
                vh::invoke<void>(N_REQ_DICT, dict);
                if (vh::invoke<bool>(N_DICT_LOADED, dict)) vh::invoke<void>(N_PLAY_FACIAL, p, anim, dict);
                else { g_facePend.p = p; g_facePend.anim = anim; g_facePend.dict = dict; g_facePend.until = nowMs() + 1500; }  // (1.31) loads async: retried
            }
        }
    } else if (sstarts(cmd, "NHUD")) {
        // (2.0.20) NHUD help secs text | title secs title body | sub ms text | subrm id | clear | check
        nhCheck();
        char* what = nextField(s);
        if (sstarts(what, "help")) { float secs = float(parseI(nextField(s))); char* t = nextField(s); nhHelp(t, secs > 0 ? secs : 5.f); }
        else if (sstarts(what, "title")) { float secs = float(parseI(nextField(s))); char* t = nextField(s); char* b = nextField(s); nhTitled(t, b, secs > 0 ? secs : 4.f); }
        else if (sstarts(what, "subrm")) nhRemoveSubtitle(uint32_t(parseI(nextField(s))));
        else if (sstarts(what, "sub")) { int ms = int(parseI(nextField(s))); char* t = nextField(s); nhSubtitle(t, ms > 0 ? ms : 3000); }
        else if (sstarts(what, "clear")) nhClearHelp();
        else if (sstarts(what, "check")) { g_nhChecked = false; nhCheck(); }
    } else if (sstarts(cmd, "FORM")) {
        // FORM kind spacing gait (2.0.19)
        int k = int(parseI(nextField(s))); float sp = float(parseI(nextField(s))) / 10.f; int gt = int(parseI(nextField(s)));
        g_formKind = (k >= 0 && k <= 4) ? k : 0;
        g_formSpacing = (sp >= 0.5f && sp <= 10.f) ? sp : 2.0f;
        g_formGait = (gt >= 0 && gt <= 3) ? gt : 0;
    } else if (sstarts(cmd, "PHONEANIM")) {
        // PHONEANIM 1|0: the player holds a phone (stand-cellphone scenario) while the ViceNet phone is open
        Entity me = PLAYER::PLAYER_PED_ID();
        bool on = parseI(nextField(s)) != 0;
        if (me.valid() && !PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) {
            if (on) {
                uint32_t h = uint32_t(parseI(nextField(s)));  // the companion's phone scenario (one the game was seen using)
                TASK::TASK_START_SCENARIO_IN_PLACE_HASH(me, h ? h : 0x924F0761u, -1, TRUE, 0, -1.0f, FALSE);
            }
            else TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
        }
    } else if (sstarts(cmd, "NEEDPEDS")) {
        // NEEDPEDS <id,id,...>: NPCs with no voice recording yet ("-" = none): left unmuted so they can be recorded
        int n = 0;
        char* f = nextField(s);
        while (*f && *f != '-' && n < 32) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            g_needPeds[n++] = parseId(q);
        }
        g_needPedCount = n;
    } else if (sstarts(cmd, "WPGET")) {
        // WPGET <req>: is there a map waypoint, and where (1.21: an NPC driving the player goes there)
        char* req = nextField(s);
        bool active = nativeOk(N_WAYPOINT_ACTIVE) && vh::invoke<bool>(N_WAYPOINT_ACTIVE);
        Vector3 at = v3(0, 0, 0);
        if (active && nativeOk(N_WAYPOINT_COORDS)) at = vh::invoke<Vector3>(N_WAYPOINT_COORDS);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("wpget"); o.key("req"); o.str(req); o.kb("active", active && (at.x != 0 || at.y != 0));
        o.kf("x", at.x); o.kf("y", at.y); o.kf("z", at.z); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "WAYPOINT")) {
        // WAYPOINT <req> <x,y,z> | WAYPOINT <req> off: the map waypoint (GPS route) the player follows
        char* req = nextField(s);
        char* a = nextField(s);
        bool ok = false;
        if (sstarts(a, "off")) { if (nativeOk(N_WAYPOINT_OFF)) { vh::invoke<void>(N_WAYPOINT_OFF); ok = true; } }
        else if (nativeOk(N_WAYPOINT_AT)) {
            Vector3 at = parseXYZ(a);
            if (nativeOk(N_WAYPOINT_OFF)) vh::invoke<void>(N_WAYPOINT_OFF);  // one waypoint at a time
            if (at.z == 0.f) at.z = ENTITY::GET_ENTITY_COORDS(PLAYER::PLAYER_PED_ID(), FALSE).z;
            vh::invoke<void>(N_WAYPOINT_AT, at.x, at.y, at.z, 0);
            ok = true;
        }
        bool active = nativeOk(N_WAYPOINT_ACTIVE) && vh::invoke<bool>(N_WAYPOINT_ACTIVE);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("waypoint"); o.key("req"); o.str(req); o.kb("ok", ok); o.kb("active", active); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "MHASH")) {
        // MHASH <req> <name,name,...>: the game's own 64-bit keys for names (model names -> model keys)
        char* req = nextField(s);
        char* f = nextField(s);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("mhash"); o.key("req"); o.str(req); o.key("k"); o.ch('[');
        bool first = true;
        while (*f) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            uint64_t k = nativeOk(N_HASH64) ? vh::invoke<uint64_t>(N_HASH64, reinterpret_cast<Any>(q)) : 0;
            if (!first) o.ch(',');
            first = false;
            o.ch('"'); o.hex(k, 16); o.ch('"');
        }
        o.ch(']'); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "NEEDVOICE")) {
        // NEEDVOICE <h,h,...>: game voices (unsigned decimal) with no recording yet; "-" = none
        int n = 0;
        char* f = nextField(s);
        while (*f && *f != '-' && n < 32) {
            char* q = f;
            while (*f && *f != ',') ++f;
            if (*f) *f++ = 0;
            g_needVoice[n++] = uint32_t(parseI(q));
        }
        g_needCount = n;
    } else if (sstarts(cmd, "SAMPLE")) {
        Entity p = parseId(nextField(s));
        char* name = nextField(s);
        startSample(p, name, PLAYER::PLAYER_PED_ID());
    } else if (sstarts(cmd, "BARK")) {
        // 1.16: a short real game line (laugh, huh, curse) while the AI reply is being made
        Entity p = parseId(nextField(s));
        char* name = nextField(s);
        if (p.valid() && ENTITY::DOES_ENTITY_EXIST(p) && !pedProtected(p) && nativeOk(N_PLAY_AMBIENT_SPEECH) && !isSampling(p)) {
            static char barkName[64];
            scpy(barkName, name, sizeof(barkName));
            alignas(16) SpeechParams sp{};
            sp.speechName = barkName;
            sp.voiceName = nullptr;
            sp.variation = 0;
            sp.paramsHash = joaat("SPEECH_PARAMS_FORCE_NORMAL");
            AUDIO::PLAY_PED_AMBIENT_SPEECH_NATIVE(p, reinterpret_cast<Any>(&sp));
        }
    } else if (sstarts(cmd, "PROMPT2")) {
        // PROMPT2 <ped id> <text>: the second interaction (PERSIST / MANAGE) on that ped ("" : none)
        Entity p = parseId(nextField(s));
        prompt2Set(p, s);
    } else if (sstarts(cmd, "PROMPT")) {
        // PROMPT <ped id> <text>: the game's world prompt on that ped ("" or no id: none)
        Entity p = parseId(nextField(s));
        promptSet(p, s);
    } else if (sstarts(cmd, "LMENU_CLOSE")) {
        lmenuClose();
    } else if (sstarts(cmd, "LMENU")) {
        // LMENU <highlight> <rows separated by 0x1F>
        int hi = int(parseI(nextField(s)));
        lmenuShow(s, hi);
    } else if (sstarts(cmd, "BLIP")) {
        // BLIP <slot> <x,y,z[,style hex]> | BLIP <slot> off
        int slot = int(parseI(nextField(s)));
        char* coords = nextField(s);
        char* name = nextField(s);
        blipSet(slot, coords, name);
    } else if (sstarts(cmd, "NATOFF")) {
        char* f = nextField(s);
        if (f[0] == '0' && (f[1] == 'x' || f[1] == 'X')) f += 2;
        nativeOff(parseHex(f, 16));
    } else if (sstarts(cmd, "LOADVH")) {
        // LOADVH <path>: load ViceHook.dll next to VISE (opt-in). ViceHook then runs its own script fibers, and
        // ViceNet spawns through ViceHook's spawnPed/spawnVehicle.
        char* path = nextField(s);
        if (!GetModuleHandleA("ViceHook.dll") && *path) {
            HMODULE m = LoadLibraryA(path);
            vnLog(m ? "ViceNet: loaded ViceHook.dll next to VISE" : "ViceNet: ViceHook.dll could not be loaded");
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"vicehook\",\"loaded\":"); o.raw(m ? "true" : "false"); o.raw("}");
            sendLine();
        }
    } else if (sstarts(cmd, "INTERIOR")) {
        // (1.28) INTERIOR <req> <x,y,z>: the game interior at that spot (0 = none: a facade you can't walk into)
        char* req = nextField(s);
        Vector3 c = parseXYZ(nextField(s));
        int id = nativeOk(0xA3B96F8F322C9361ull) ? vh::invoke<int>(0xA3B96F8F322C9361ull, v3(c.x, c.y, c.z)) : -1;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("interior"); o.key("req"); o.str(req); o.ki("id", int64_t(id)); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "NODE")) {
        // NODE <req> <x,y,z>: the closest road node there and its heading (where a car can appear)
        char* req = nextField(s);
        Vector3 c = parseXYZ(nextField(s));
        alignas(16) float np[4] = {0, 0, 0, 0}, hd[4] = {0, 0, 0, 0};
        bool ok = nativeOk(N_CLOSEST_NODE) && vh::invoke<bool>(N_CLOSEST_NODE, v3(c.x, c.y, c.z), reinterpret_cast<Any>(np), reinterpret_cast<Any>(hd), 1);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("node"); o.key("req"); o.str(req); o.kb("ok", ok && (np[0] != 0 || np[1] != 0));
        o.kf("x", np[0]); o.kf("y", np[1]); o.kf("z", np[2]); o.kf("h", hd[0]); o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "SPAWNVEH")) {
        // SPAWNVEH <req> <model key hex> <x,y,z> <heading>: a vehicle (an NPC's own car)
        char* req = nextField(s);
        uint64_t key = parseHex(nextField(s), 16);
        Vector3 at = parseXYZ(nextField(s));
        float h = parseF(nextField(s));
        vhsQueue(req, true, key, at, h);
    } else if (sstarts(cmd, "JAW")) {
        // JAW <ped> <ms per step> <levels 0-f> (step 0: stop)
        Entity p = parseId(nextField(s)); int step = int(parseI(nextField(s))); char* lv = nextField(s);
        if (p.valid() && !g_faceBroken) jawSet(p, step, lv);
    } else if (sstarts(cmd, "COMPBLIP")) {
        // COMPBLIP <type hex> <style hex>: the icon companions get on the map
        g_compBlipType = uint32_t(parseHex(nextField(s), 8)); g_compBlipStyle = uint32_t(parseHex(nextField(s), 8));
        if (!g_compBlipType) g_compBlipType = 0x9A7FB0BFu;
        for (int i = 0; i < 8; ++i) { if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); } g_compBlip[i] = 0; g_compBlipOn[i] = Entity{}; }
    } else if (sstarts(cmd, "VKEY")) {
        // VKEY <vk> <mods 1 ctrl 2 shift 4 alt> <delay ms> <hold ms>
        uint16_t vk = uint16_t(parseI(nextField(s))), md = uint16_t(parseI(nextField(s)));
        uint64_t dl = uint64_t(parseI(nextField(s))), hold = uint64_t(parseI(nextField(s)));
        if (vk > 0 && vk < 256) vkQueue(vk, md, dl, hold < 60 ? 160 : hold);
    } else if (sstarts(cmd, "TAKECAR")) {
        char* req = nextField(s);
        float mn = parseF(nextField(s)), mx = parseF(nextField(s));
        int n = int(parseI(nextField(s)));
        takeCars(req, mn, mx, n < 1 ? 1 : n);
    } else if (sstarts(cmd, "FWDSPEED")) {
        Entity v = parseId(nextField(s)); float sp = parseF(nextField(s));
        if (v.valid() && ENTITY::DOES_ENTITY_EXIST(v) && nativeOk(N_VEH_FWD_SPEED)) vh::invoke<void>(N_VEH_FWD_SPEED, v, sp, FALSE);
    } else if (sstarts(cmd, "ANIMDICTS")) {
        // ANIMDICTS <hash,hash,...>: which animation dictionaries this game has
        Out& o = g_out; o.reset();
        o.raw("{\"t\":\"animdicts\",\"have\":[");
        char* list = nextField(s); int n = 0;
        while (*list) {
            char* c = list; while (*c && *c != ',') ++c; char sv = *c; *c = 0;
            uint32_t h = uint32_t(parseI(list));
            if (h && nativeOk(N_DICT_EXISTS) && vh::invoke<bool>(N_DICT_EXISTS, h)) { if (n++) o.ch(','); o.u64(h); }
            if (!sv) break; list = c + 1;
        }
        o.raw("]}"); sendLine();
    } else if (sstarts(cmd, "PAIR")) {
        // PAIR <req> <a|player> <b|player> <dictA> <clipA> <dictB> <clipB> <fwd*100> <side*100> <heading deg> <loop> <ms> | PAIR stop
        char* req = nextField(s);
        if (sstarts(req, "stop")) { pairStop(); }
        else if (!nativeOk(N_SCRIPTED_ANIM) || !nativeOk(N_REQ_DICT) || !nativeOk(N_DICT_LOADED)) { scpy(g_pair.req, req, sizeof(g_pair.req)); pairReply(false, "this game build has no scripted-animation command"); }
        else {
            if (g_pair.started) pairStop();
            Entity me = PLAYER::PLAYER_PED_ID();
            char* fa = nextField(s); Entity a = sstarts(fa, "player") ? me : parseId(fa);
            char* fb = nextField(s); Entity b = sstarts(fb, "player") ? me : parseId(fb);
            g_pair = PairJob{};
            scpy(g_pair.req, req, sizeof(g_pair.req));
            g_pair.a = a; g_pair.b = b;
            g_pair.da = uint32_t(parseI(nextField(s))); g_pair.ca = uint32_t(parseI(nextField(s)));
            g_pair.db = uint32_t(parseI(nextField(s))); g_pair.cb = uint32_t(parseI(nextField(s)));
            g_pair.fwd = float(parseI(nextField(s))) / 100.f; g_pair.side = float(parseI(nextField(s))) / 100.f;
            g_pair.hdg = float(parseI(nextField(s))); g_pair.loop = parseI(nextField(s)) != 0; g_pair.ms = int(parseI(nextField(s)));
            bool okA = a.valid() && ENTITY::DOES_ENTITY_EXIST(a) && (a == me || !pedProtected(a));
            bool okB = b.valid() && ENTITY::DOES_ENTITY_EXIST(b) && (b == me || !pedProtected(b));
            if (!okA || !okB || a == b || !g_pair.da || !g_pair.ca) pairReply(false, "bad partners or animation");
            else { g_pair.active = true; g_pair.until = nowMs() + 3000; }
        }
    } else if (sstarts(cmd, "VEHCTL")) {
        // (2.0.6) VEHCTL <what>: the car the player sits in (any seat): windows_down / windows_up / lights_on /
        // lights_off. ViceNet's text box commands, so a passenger can work them too.
        char* what = nextField(s);
        Entity me = PLAYER::PLAYER_PED_ID();
        Entity v = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
        if (v.valid() && ENTITY::DOES_ENTITY_EXIST(v) && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) {
            if (sstarts(what, "windows_down") && nativeOk(N_ROLL_DOWN_ALL)) VEHICLE::ROLL_DOWN_WINDOWS(v);
            else if (sstarts(what, "windows_up") && nativeOk(N_ROLL_UP)) for (int i = 0; i < 4; ++i) VEHICLE::ROLL_UP_WINDOW(v, i);
            else if (sstarts(what, "lights_on") && nativeOk(N_VEH_LIGHTS)) VEHICLE::SET_VEHICLE_LIGHTS(v, 2);
            else if (sstarts(what, "lights_off") && nativeOk(N_VEH_LIGHTS)) VEHICLE::SET_VEHICLE_LIGHTS(v, 1);
            // (2.0.6) no native to jump straight to a named/numbered station - only to skip forward one
            else if (sstarts(what, "radio_next") && nativeOk(N_SKIP_RADIO)) vh::invoke<void>(N_SKIP_RADIO);
            // (2.0.8) VEHCTL radio_set <n>: the car-control menu picked a station; skip forward <n> times to
            // land on it (that's still the only way there is to reach a chosen one - see above).
            else if (sstarts(what, "radio_set") && nativeOk(N_SKIP_RADIO)) {
                int n = int(parseI(nextField(s)));
                if (n > 0 && n <= 64) for (int i = 0; i < n; ++i) vh::invoke<void>(N_SKIP_RADIO);
            }
        }
    } else if (sstarts(cmd, "INTOVEH")) {
        // INTOVEH <ped> <vehicle> <seat>: put a (just spawned) ped in a vehicle
        Entity p = parseId(nextField(s)); Entity v = parseId(nextField(s)); int seat = int(parseI(nextField(s)));
        if (p.valid() && v.valid() && ENTITY::DOES_ENTITY_EXIST(p) && ENTITY::DOES_ENTITY_EXIST(v) && nativeOk(N_INTO_VEH))
            vh::invoke<void>(N_INTO_VEH, p, v, seat);
    } else if (sstarts(cmd, "SPAWN")) {
        // SPAWN <req> <model key hex> <x,y,z> <heading>: a persistent NPC back in the world (1.19: ViceHook's spawner)
        char* req = nextField(s);
        uint64_t key = parseHex(nextField(s), 16);
        Vector3 at = parseXYZ(nextField(s));
        float h = parseF(nextField(s));
        if (!key) {
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"spawned\",\"req\":\""); o.raw(req); o.raw("\",\"ok\":false,\"id\":\"\",\"why\":\"no model key\"}");
            sendLine();
        } else {
            vhsQueue(req, false, key, at, h);
        }
    } else if (sstarts(cmd, "HASWPN")) {
        // (2.0.53) HASWPN <req> <ped> <hash,hash,...>: which of these weapons the ped really has in their game
        // inventory (HAS_PED_GOT_WEAPON, read only). ok=false when the native isn't there in this build.
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        char* list = nextField(s);
        bool can = nativeOk(N_HAS_WEAPON) && e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && ENTITY::IS_ENTITY_A_PED(e) && !PED::IS_PED_DEAD_OR_DYING(e, TRUE);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("haswpn"); o.key("req"); o.str(req); o.kb("ok", can); o.raw(",\"have\":[");
        int n = 0;
        while (can && *list) {
            char* c = list; while (*c && *c != ',') ++c; char sv = *c; *c = 0;
            uint32_t h = uint32_t(parseI(list));
            if (h && vh::invoke<bool>(N_HAS_WEAPON, e, h, 0, FALSE)) { if (n++) o.ch(','); o.u64(h); }
            if (!sv) break; list = c + 1;
        }
        o.raw("]}"); sendLine();
    } else if (sstarts(cmd, "EXISTS")) {
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        bool ex = e.valid() && ENTITY::DOES_ENTITY_EXIST(e);
        bool isPed = ex && ENTITY::IS_ENTITY_A_PED(e);  // (2.0.31) a car too: no ped natives on it
        if (isPed && PED::IS_PED_DEAD_OR_DYING(e, TRUE)) ex = false;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("exists"); o.key("req"); o.str(req); o.kb("exists", ex);
        if (ex) {
            Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE); o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z);
            // the model too: a handle can be reused by another ped after the first one despawned
            o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(e) : 0, 16); o.ch('"');
            if (isPed) o.kb("veh", PED::IS_PED_IN_ANY_VEHICLE(e, FALSE, FALSE, FALSE) != FALSE);  // (2.0.34)
            if (!isPed && nativeOk(N_SEAT_PED)) {
                Entity d = vh::invoke<Entity>(N_SEAT_PED, e, -1);
                if (d.valid() && ENTITY::DOES_ENTITY_EXIST(d)) { o.key("drv"); o.id(d); }
            }
        }
        o.ch('}');
        sendLine();
    } else if (sstarts(cmd, "PKG")) {
        Entity p = parseId(nextField(s));
        char* kind = nextField(s);
        Entity t = parseId(nextField(s));
        bool run = sstarts(nextField(s), "run");
        if (sstarts(kind, "clear")) pkgClear(p);
        else pkgApply(p, kind, t, run);
    } else if (sstarts(cmd, "COMPNAME")) {
        Entity p = parseId(nextField(s));
        compName(p, s);
    } else if (sstarts(cmd, "APPSET")) {
        appStore(false, s);
    } else if (sstarts(cmd, "APPPHONE")) {
        appStore(true, s);
    } else if (sstarts(cmd, "APPOPEN")) {
        ++g_app.openSeq;
    } else if (sstarts(cmd, "UI")) {
        uiCommand(s);
    } else if (sstarts(cmd, "NOTIFY")) {
        showNotification(s);
    } else if (sstarts(cmd, "LOG")) {
        logLine(s);
    }
}

void readPipe() {
    if (g_pipe == INVALID_HANDLE_VALUE) return;
    flushPipe();
    for (int loops = 0; loops < 2; ++loops) {  // at most ~512 KB a frame: a backlog is worked off over frames
        DWORD avail = 0;
        if (!PeekNamedPipe(g_pipe, nullptr, 0, nullptr, &avail, nullptr)) { closePipe("peek failed"); return; }
        if (!avail) return;
        size_t space = sizeof(g_inbuf) - 1 - g_inlen;
        if (space == 0) { g_inlen = 0; space = sizeof(g_inbuf) - 1; }  // a runaway line: drop it
        DWORD want = avail < space ? avail : DWORD(space), got = 0;
        if (!ReadFile(g_pipe, g_inbuf + g_inlen, want, &got, nullptr)) {
            if (GetLastError() == 109) closePipe("read: broken pipe");  // broken pipe (232 = nothing to read right now)
            return;
        }
        g_inlen += got;
        size_t start = 0;
        for (size_t i = 0; i < g_inlen; ++i) {
            if (g_inbuf[i] == '\n') {
                g_inbuf[i] = 0;
                if (i > start && g_inbuf[i - 1] == '\r') g_inbuf[i - 1] = 0;
                handleLine(g_inbuf + start);
                start = i + 1;
            }
        }
        if (start) { for (size_t i = start; i < g_inlen; ++i) g_inbuf[i - start] = g_inbuf[i]; g_inlen -= start; }
    }
}

void forwardKeys() {
    uint32_t t = __atomic_load_n(&g_keyTail, __ATOMIC_RELAXED);
    uint32_t h = __atomic_load_n(&g_keyHead, __ATOMIC_ACQUIRE);
    for (; t != h; ++t) {
        KeyEv k = g_keys[t & 255];
        if (g_pipe == INVALID_HANDLE_VALUE) continue;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("key"); o.ki("vk", k.vk); o.kb("down", k.down);
        o.kb("shift", (GetAsyncKeyState(VK_SHIFT) & 0x8000) != 0); o.ki("ch", k.ch);
        o.kb("ctrl", (GetAsyncKeyState(0x11) & 0x8000) != 0); o.kb("alt", (GetAsyncKeyState(0x12) & 0x8000) != 0); o.ch('}');
        sendLine();
    }
    __atomic_store_n(&g_keyTail, t, __ATOMIC_RELEASE);
}


uint64_t g_lastWaitNote, g_startedAt;

// The world is ready when the player exists, no loading screen is up and the screen has been faded in for a
// few seconds. Until then ViceNet calls no ped natives at all: natives called while the game is still loading
// can fault (Kerosene saw GET_CLOSEST_VEHICLE do it), and a fault there can leave the game stuck on black.
uint64_t g_readySince;
bool g_wasReady;
bool worldReady(uint64_t now) {
    Entity me = PLAYER::PLAYER_PED_ID();
    bool ok = me.valid() && ENTITY::DOES_ENTITY_EXIST(me);
    if (ok && nativeOk(N_LOADING_SCREEN) && DLC::GET_IS_LOADING_SCREEN_ACTIVE()) ok = false;
    if (ok && nativeOk(N_FADED_IN) && !CAM::IS_SCREEN_FADED_IN()) ok = false;
    if (!ok) { g_readySince = 0; return false; }
    if (!g_readySince) g_readySince = now;
    uint64_t warm = g_wasReady ? 1500 : 8000;
    if (now - g_readySince < warm) return false;
    g_wasReady = true;
    return true;
}

// One game frame of ViceNet (VISE calls it on the script thread every tick).
uint64_t nextSnap = 0, nextScripts = 0, nextComps = 0, nextSpos = 0, lastSlowLog = 0, g_nextBlipMove = 0;
bool ready = false;
// (2.0.14) The pause menu / map and the game's own phone: ViceNet steps back so the game's UI transitions get the
// frame time. Paused = the game timer hasn't moved for 3 ticks (it stops in the pause menu). While paused or the
// phone is out: a slow snapshot only (ViceNet.exe still sees the state), no head positions, no speaker positions,
// no TALK prompt, no menu polling, no lip-sync lines.
int32_t g_lastGT = -1; int g_gtSame; bool g_quiet, g_phoneOut; uint64_t g_phoneCheckAt;
void quietSense(uint64_t now) {
    if (nativeOk(N_GAME_TIMER)) {
        int32_t gt = int32_t(MISC::GET_GAME_TIMER());
        if (gt == g_lastGT) { if (g_gtSame < 100) ++g_gtSame; } else g_gtSame = 0;
        g_lastGT = gt;
    }
    if (now >= g_phoneCheckAt) {
        g_phoneCheckAt = now + 200;
        Entity me = PLAYER::PLAYER_PED_ID();
        g_phoneOut = nativeOk(N_PHONE_TASK) && me.valid() && PED::IS_PED_RUNNING_MOBILE_PHONE_TASK(me, FALSE);
    }
    bool q = g_gtSame >= 3 || g_phoneOut;
    if (q && !g_quiet) promptClear();
    g_quiet = q;
}
// (1.31) Hop in, don't jack: when the player goes for the driver's door of a car that one of ViceNet's people is
// driving (a follower, a ride, a visitor), the game would pull them out. Instead the player is sent to a free
// passenger seat (or stopped when there's none). Checked every frame while the player is getting into a car.
Entity g_guardVeh, g_guardDriver; uint64_t g_guardUntil;  // (2.0.41)
Entity g_hopVeh; int g_hopSeat = -3; uint64_t g_hopUntil, g_hopScanAt, g_lastInVeh; bool g_hopKeyWas, g_hopFixed;
// (2.0.52) you're getting into this companion's car right now (E pressed, or the game's own get-in)
bool boardingCarOf(const Entity& p) {
    uint64_t now = nowMs();
    if (g_guardUntil && now < g_guardUntil && g_guardDriver == p) return true;
    if (g_hopUntil && now < g_hopUntil && g_hopVeh.valid() && vh::invoke<Entity>(N_SEAT_PED, g_hopVeh, -1) == p) return true;
    return false;
}
volatile bool g_nearOurCar;  // (2.0.6) on foot next to a car ViceNet's people drive: E/F are kept from the game
// ourDriverCar: the car this ped drives if the driver is one of ViceNet's people (else none)
bool ourDriven(const Entity& veh) {
    if (!veh.valid() || !ENTITY::DOES_ENTITY_EXIST(veh) || !nativeOk(N_SEAT_PED)) return false;
    Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!drv.valid() || drv == me || !ENTITY::DOES_ENTITY_EXIST(drv) || PED::IS_PED_DEAD_OR_DYING(drv, TRUE)) return false;
    return findComp(drv) || isOurs(drv);
}
// nearestOurCar (2.0.6): the closest car (within 7 m of the player) that one of ViceNet's people is driving,
// found from those people themselves: GET_CLOSEST_VEHICLE can skip cars that have someone in them.
Entity nearestOurCar(const Entity& me) {
    Vector3 m = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    Entity best; float bd = 7.f;
    auto consider = [&](const Entity& ped) {
        if (!ped.valid() || !ENTITY::DOES_ENTITY_EXIST(ped) || !PED::IS_PED_IN_ANY_VEHICLE(ped, FALSE, FALSE, FALSE)) return;
        Entity v = PED::GET_VEHICLE_PED_IS_USING(ped, FALSE);
        if (!v.valid() || vh::invoke<Entity>(N_SEAT_PED, v, -1) != ped) return;
        float d = dist3(ENTITY::GET_ENTITY_COORDS(v, FALSE), m);
        if (d < bd) { bd = d; best = v; }
    };
    for (auto& c : g_comp) consider(c.ped);
    for (auto& o : g_ours) consider(o);
    // (2.0.42) another car closer to you than theirs (your own car parked beside your companion's): that's the
    // one you're going for - hands off, E/F go to the game. It was "near their car" anyway, so F was swallowed and
    // you were sent to their passenger seat every time.
    if (best.valid() && nativeOk(N_CLOSEST_VEH)) {
        Entity other = VEHICLE::GET_CLOSEST_VEHICLE(m, bd + 0.5f, 0, 70);
        if (other.valid() && other != best && ENTITY::DOES_ENTITY_EXIST(other) &&
            dist3(ENTITY::GET_ENTITY_COORDS(other, FALSE), m) < bd - 2.0f) return Entity{};  // (2.0.44) clearly closer only
    }
    return best;
}

// passengerRadioTick (2.0.7, menu added 2.0.8): the game only answers vehicle controls (radio, windows,
// lights...) for the driver. When the player is sitting in any other seat:
//   - the dedicated next-station control is read directly and the station skipped on their behalf (tap:
//     quick skip, same as it would do for the driver);
//   - the control that normally opens the game's own radio wheel instead tells ViceNet.exe to open ITS OWN
//     car-control menu (companion/carmenu.go draws it; this plugin only reports what's needed to build it -
//     how many stations are unlocked and which one is playing now - and later carries out whatever the menu
//     settles on). The real scaleform wheel can't be opened for a non-driver by any native available here
//     (it's wired into the game's own driver-only input handling), so this is ViceNet's own replacement for
//     it, covering the same ground (radio, windows, lights) a passenger can actually use.
void passengerRadioTick() {
    if (!nativeOk(N_IS_CTRL_JP) || !nativeOk(N_SEAT_PED)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) return;
    Entity v = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    if (!v.valid() || !ENTITY::DOES_ENTITY_EXIST(v) || vh::invoke<Entity>(N_SEAT_PED, v, -1) == me) return;  // driving: the game already handles it
    if (nativeOk(N_SKIP_RADIO) && vh::invoke<bool>(N_IS_CTRL_JP, 0, C_VEH_NEXT_RADIO)) {
        vh::invoke<void>(N_SKIP_RADIO);
    }
    if (vh::invoke<bool>(N_IS_CTRL_JP, 0, C_VEH_RADIO_WHEEL)) {
        int n = nativeOk(N_NUM_STATIONS) ? vh::invoke<int>(N_NUM_STATIONS) : 0;
        int idx = nativeOk(N_STATION_IDX) ? vh::invoke<int>(N_STATION_IDX) : -1;
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("radiomenu"); o.ki("n", int64_t(n)); o.ki("i", int64_t(idx)); o.ch('}');
        sendLine();
    }
}
int freePassengerSeat(const Entity& veh) {
    int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 1;
    if (maxp < 1 || maxp > 15) maxp = 1;
    for (int i = 0; i < maxp; ++i)
        if (nativeOk(N_SEAT_FREE) ? vh::invoke<bool>(N_SEAT_FREE, veh, i) : !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid()) return i;
    return -3;
}
// freeSeatN (2.0.15): the n-th free passenger seat (each companion its own), else the last free one, else -3
int freeSeatN(const Entity& veh, int n) {
    int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 1;
    if (maxp < 1 || maxp > 15) maxp = 1;
    int last = -3, k = 0;
    for (int i = 0; i < maxp; ++i) {
        bool fr = nativeOk(N_SEAT_FREE) ? vh::invoke<bool>(N_SEAT_FREE, veh, i) : !vh::invoke<Entity>(N_SEAT_PED, veh, i).valid();
        if (!fr) continue;
        if (k++ == n) return i;
        last = i;
    }
    return last;
}
// (2.0.40) resume if interrupted + don't jack anyone (GTA V's enter flag 1<<19): with the passenger door blocked
// the game took you in through the driver's door and pulled your companion out from behind the wheel
constexpr int kHopFlags = 1;  // (2.0.41) back to plain "resume": 2.0.40's GTA V "don't jack" bit didn't stop it
void hopSend(const Entity& veh) {
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"hop_in\",\"driver\":"); o.id(vh::invoke<Entity>(N_SEAT_PED, veh, -1)); o.raw("}");
    sendLine();
}
// (2.0.6, E only since 2.0.49) E (pressed or held) next to a car one of ViceNet's people drives: the player is sent to a free
// passenger seat at once, before the game's own enter-vehicle (which would jack the driver) gets going, and it's
// enforced for as long as the key is held and 1.5 s after. Also catches the game's own attempt on the driver's door.
void hopInNotJack() {
    if (!nativeOk(N_ENTER_VEHICLE) || !nativeOk(N_SEAT_PED)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    uint64_t now = nowMs();
    // (2.0.44) an E or F typed into the text box (or the Enter/E right after it closes) is a letter, not "get in"
    bool typing = g_capture || nowMs() - g_captureOffAt < 900;
    // (2.0.49) E only: F is left alone next to their car (F is the game's talk key, it only opens the text box)
    bool key = !typing && g_keyDown[0x45];
    // (2.0.6) in a car, or just got out (the exit key is still down, or 2.5 s haven't passed): hands off, so the
    // key that gets you OUT is never turned into getting back in. Also while the game is moving you out.
    bool inVeh = me.valid() && PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE);
    // (2.0.41) the jack still happened (a controller's button, a blocked door, the game's own path through the
    // driver's door): whenever you're getting into a car one of ViceNet's people is driving, that car and driver
    // are remembered for 8 s. If you end up behind the wheel, or they end up out of it, it's put right at once:
    // you into a free passenger seat, them back behind the wheel (SET_PED_INTO_VEHICLE, no animation).
    if (me.valid() && !inVeh && nativeOk(N_GETTING_IN) && vh::invoke<bool>(N_GETTING_IN, me)) {
        Entity v = nativeOk(N_VEH_ENTERING) ? vh::invoke<Entity>(N_VEH_ENTERING, me, FALSE) : Entity{};
        if (!v.valid()) v = g_hopVeh;
        if (v.valid() && ourDriven(v)) { g_guardVeh = v; g_guardDriver = vh::invoke<Entity>(N_SEAT_PED, v, -1); g_guardUntil = now + 8000; joinGroupNow(g_guardDriver); }
    }
    if (g_guardUntil && now < g_guardUntil && g_guardVeh.valid() && g_guardDriver.valid() && nativeOk(N_INTO_VEH) &&
        ENTITY::DOES_ENTITY_EXIST(g_guardVeh) && ENTITY::DOES_ENTITY_EXIST(g_guardDriver) && !PED::IS_PED_DEAD_OR_DYING(g_guardDriver, TRUE)) {
        bool meIn = inVeh && PED::GET_VEHICLE_PED_IS_USING(me, FALSE) == g_guardVeh;
        Entity atWheel = vh::invoke<Entity>(N_SEAT_PED, g_guardVeh, -1);
        bool drvIn = PED::IS_PED_IN_ANY_VEHICLE(g_guardDriver, FALSE, FALSE, FALSE) && PED::GET_VEHICLE_PED_IS_USING(g_guardDriver, FALSE) == g_guardVeh;
        bool near = dist3(ENTITY::GET_ENTITY_COORDS(g_guardDriver, FALSE), ENTITY::GET_ENTITY_COORDS(g_guardVeh, FALSE)) < 15.f;
        if (meIn && near && (atWheel == me || !drvIn)) {
            if (atWheel == me) {
                int ps = freePassengerSeat(g_guardVeh);
                if (ps != -3) vh::invoke<void>(N_INTO_VEH, me, g_guardVeh, ps);
            }
            if (!vh::invoke<Entity>(N_SEAT_PED, g_guardVeh, -1).valid()) {
                TASK::CLEAR_PED_TASKS(g_guardDriver, TRUE, FALSE);
                vh::invoke<void>(N_INTO_VEH, g_guardDriver, g_guardVeh, -1);
            }
            logLine("hop-in: you were taken in through the driver's door; put back as the passenger, the driver back at the wheel");
            hopSend(g_guardVeh);
            g_guardUntil = 0;
        } else if (meIn && atWheel == g_guardDriver && drvIn) {
            g_guardUntil = 0;  // in as the passenger, they're at the wheel: all good
        }
    }
    if (!me.valid() || inVeh) {
        g_lastInVeh = now; g_hopUntil = 0; g_nearOurCar = false; g_hopKeyWas = key; g_hopFixed = false;
        return;
    }
    if (now - g_lastInVeh < 2500 || (key && g_hopKeyWas && !g_hopUntil)) {
        g_nearOurCar = false; g_hopKeyWas = key;
        return;
    }
    if (g_hopUntil && now >= g_hopUntil) { g_hopUntil = 0; g_hopFixed = false; }
    if (now >= g_hopScanAt) {
        g_hopScanAt = now + 100;
        Entity oc = nearestOurCar(me);
        g_nearOurCar = oc.valid();  // (2.0.52) no group join for just standing by their car: only E or getting in does it
    }
    if (key && !g_hopKeyWas) {
        Entity veh = nearestOurCar(me);
        if (ourDriven(veh)) {
            g_hopVeh = veh; g_hopSeat = freePassengerSeat(veh); g_hopUntil = now + 1500; g_hopFixed = false;
            joinGroupNow(vh::invoke<Entity>(N_SEAT_PED, veh, -1));  // (2.0.48) riding with them, not jacking them
            TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
            if (g_hopSeat == -3) { showNotification("No free seat in there"); g_hopUntil = 0; }
            else { TASK::TASK_ENTER_VEHICLE(me, veh, -1, g_hopSeat, 1.0f, kHopFlags); hopSend(veh); }
        }
    }
    g_hopKeyWas = key;
    if (key && g_hopUntil) g_hopUntil = now + 1500;
    // the game went for the driver's door anyway (this frame or a later one): back to the passenger seat
    if (nativeOk(N_GETTING_IN) && vh::invoke<bool>(N_GETTING_IN, me)) {
        int seat = nativeOk(N_SEAT_TRYING) ? vh::invoke<int>(N_SEAT_TRYING, me) : -1;
        Entity veh = nativeOk(N_VEH_ENTERING) ? vh::invoke<Entity>(N_VEH_ENTERING, me, FALSE) : Entity{};
        if (!veh.valid()) veh = g_hopVeh;
        bool ours = (g_hopUntil && now < g_hopUntil && veh == g_hopVeh) || ourDriven(veh);
        // (2.0.38) only when the game really reports the driver's seat (the seat query answering), and only once
        // per attempt (1.5 s): correcting every frame restarted the player's get-in over and over - the
        // "keeps pulling them out, again and again" - and a correction to the seat we already sent them to is none
        bool seatKnown = nativeOk(N_SEAT_TRYING);
        bool fresh = !(veh == g_hopVeh && g_hopUntil && now < g_hopUntil && g_hopFixed);
        if (ours && seatKnown && seat == -1 && fresh) {
            int ps = (veh == g_hopVeh && g_hopSeat != -3) ? g_hopSeat : freePassengerSeat(veh);
            TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
            if (ps == -3) { if (now > g_hopUntil) showNotification("No free seat in there"); g_hopUntil = now + 1500; g_hopVeh = veh; g_hopSeat = -3; return; }
            TASK::TASK_ENTER_VEHICLE(me, veh, -1, ps, 1.0f, kHopFlags);
            if (now > g_hopUntil) hopSend(veh);
            g_hopVeh = veh; g_hopSeat = ps; g_hopUntil = now + 1500; g_hopFixed = true;
        }
    }
}

void frameTick() {
    if (g_wasReady) { vhsStep(); vhsPollViceHook(); }
    if (!g_running) {
        g_running = true;
        g_startedAt = nowMs();
        logLine("ViceNet " VN_VERSION " loaded (VISE)");
    }
    {
        uint64_t now = nowMs();
        uint64_t tRead = 0, tSnap = 0;
        if (g_pipe == INVALID_HANDLE_VALUE) tryConnect();
        readPipe();
        tRead = nowMs() - now;

        // The menu key while the companion isn't connected (yet): one short corner message, nothing drawn over
        // the text box.
        if (g_pipe == INVALID_HANDLE_VALUE && g_discSince && now - g_discSince < 8000) {
            // a short reconnect: keep the keys, they go out once it's back
        } else if (g_pipe == INVALID_HANDLE_VALUE) {
            uint32_t t = __atomic_load_n(&g_keyTail, __ATOMIC_RELAXED), h = __atomic_load_n(&g_keyHead, __ATOMIC_ACQUIRE);
            for (; t != h; ++t)
                if (g_keys[t & 255].vk == g_menuKey && g_keys[t & 255].down && now - g_lastWaitNote > 4000 && now > 15000 + g_startedAt) {
                    g_lastWaitNote = now;
                    showNotification(g_launches ? "ViceNet is still connecting... try again in a moment" : "ViceNet is starting...");
                }
            __atomic_store_n(&g_keyTail, t, __ATOMIC_RELEASE);
        } else {
            forwardKeys();
            ready = worldReady(now);
            if (g_facePend.until) {
                if (now > g_facePend.until || !g_facePend.p.valid() || !ENTITY::DOES_ENTITY_EXIST(g_facePend.p)) g_facePend.until = 0;
                else if (vh::invoke<bool>(N_DICT_LOADED, g_facePend.dict)) { vh::invoke<void>(N_PLAY_FACIAL, g_facePend.p, g_facePend.anim, g_facePend.dict); g_facePend.until = 0; }
            }
            if (ready && !g_nhChecked) nhCheck();
            if (ready && !g_mmChecked) mmCheck();
            if (ready) { busPoll(now); vkTick(now); pairTick(now); jawTick(now); }
            if (ready && g_pendRm.at && now >= g_pendRm.at) {  // (2.0.20) the handed-over gun leaves the inventory
                if (g_pendRm.ped.valid() && ENTITY::DOES_ENTITY_EXIST(g_pendRm.ped)) vh::invoke<void>(N_REMOVE_WEAPON, g_pendRm.ped, g_pendRm.w);
                g_pendRm.at = 0;
            }  // (2.0.20) native HUD available on this build?
            if (ready) quietSense(now);
            if (ready && g_quiet) {
                // (2.0.14) pause menu / map / phone: a slow snapshot only
                if (now >= nextSnap) { nextSnap = now + (g_gtSame >= 3 ? 2500 : 500); uint64_t t0 = nowMs(); sendSnapshot(); tSnap = nowMs() - t0; }
                // phone out (not paused): vanilla lines stay muted, every 4th tick
                if (g_gtSame < 3 && (g_frame & 3) == 0 && g_muteSpeech && nativeOk(N_STOP_AMBIENT_SPEECH))
                    for (int i = 0; i < g_pedCount; ++i) if (!isSampling(g_peds[i]) && !g_pedProt[i] && !voiceNeeded(i) && shouldMute(i)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(g_peds[i], 0);
                ++g_frame;
                return;
            }
            if (ready && now >= nextSnap) { nextSnap = now + 250; uint64_t t0 = nowMs(); sendSnapshot(); tSnap = nowMs() - t0; }
            else if (ready && now >= nextSpos) { nextSpos = now + 40; sendSpeakerPos(); }
            if (ready) { hopInNotJack(); settleTick(); passengerRadioTick(); }
            if (ready && now >= nextScripts) { nextScripts = now + 1000; sendScripts(); }
            if (ready && g_reshow.valid() && now < g_reshowUntil && (g_frame & 15) == 0 && ENTITY::DOES_ENTITY_EXIST(g_reshow)) {
                ENTITY::SET_ENTITY_VISIBLE(g_reshow, TRUE);  // the game can hide a ped it just made for a moment
                ENTITY::RESET_ENTITY_ALPHA(g_reshow);
            }
            drawFront();
        }
        if (g_capturePendingUntil && now > g_capturePendingUntil) { g_capturePendingUntil = 0; g_capture = false; }  // never confirmed
        if (g_capture) blockGameInput(VH_BLOCK_KEYBOARD | VH_BLOCK_PAD_NAV);
        ++g_frame;
        if (!ready) { g_pedCount = 0; return; }
        if (g_pipe != INVALID_HANDLE_VALUE && nativeOk(N_SPEECH_PLAYING)) {
            trackSpeech(PLAYER::PLAYER_PED_ID(), true);
            for (int i = 0; i < g_pedCount; ++i) {
                bool ours = false;
                if (g_lipsync) for (auto& sp : g_speaking) if (sp.valid() && sp == g_peds[i]) ours = true;
                if (!ours) trackSpeech(g_peds[i], false);  // the silent lip-sync lines aren't vanilla lines
            }
        }
        if (g_pipe != INVALID_HANDLE_VALUE) { lookNames(); promptPoll(); prompt2Poll(); lmenuPoll(); }  // decorTest(): off (1.16.1, too risky for what it gives)
        if (now >= nextComps) { nextComps = now + 2000; maintainComps(); compBlips(); }
        if (now >= g_nextBlipMove) { g_nextBlipMove = now + 250; compBlipMove(); }
        maintainInside(now);
        if (g_pipe != INVALID_HANDLE_VALUE) { maintainPkgs(now); maintainPendingFollow(now); maintainChasers(now); }
        // Vanilla lines off: every frame for nearby peds (cheap), always for peds ViceNet is voicing.
        if (nativeOk(N_STOP_AMBIENT_SPEECH)) {
            if (g_muteSpeech) for (int i = 0; i < g_pedCount; ++i) if (!isSampling(g_peds[i]) && !g_pedProt[i] && !voiceNeeded(i) && shouldMute(i)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(g_peds[i], 0);
            if (!g_lipsync) for (auto& sp : g_speaking) if (sp.valid() && !pedProtected(sp)) AUDIO::STOP_CURRENT_PLAYING_AMBIENT_SPEECH(sp, 0);
        }
        // Lip sync from the game itself: while ViceNet voices a ped, the ped "says" its own chatter lines with its
        // voice at volume 0. The game plays those lines' recorded visemes and facial animation, so the mouth, jaw
        // and face move like a real line (the AI audio plays over it). A new silent line starts when one ends.
        if (g_lipsync && nativeOk(N_PLAY_AMBIENT_SPEECH) && nativeOk(N_VOICE_VOLUME)) {
            for (auto& sp : g_speaking) {
                if (!sp.valid() || pedProtected(sp) || !ENTITY::DOES_ENTITY_EXIST(sp)) continue;
                PED::_SET_PED_VOICE_VOLUME(sp, 0.0f);
                if (!AUDIO::IS_AMBIENT_SPEECH_PLAYING(sp) && now >= g_lipNext) {
                    static const char* ctx[] = {"CHAT_STATE", "CHAT_RESP", "GENERIC_HOWS_IT_GOING", "CHAT_STATE", "GENERIC_WHATEVER"};
                    static char nm[40];
                    scpy(nm, ctx[(g_lipN++) % 5], sizeof nm);
                    alignas(16) SpeechParams lp{};
                    lp.speechName = nm; lp.voiceName = nullptr; lp.variation = 0;
                    lp.paramsHash = joaat("SPEECH_PARAMS_FORCE_NORMAL");
                    AUDIO::PLAY_PED_AMBIENT_SPEECH_NATIVE(sp, reinterpret_cast<Any>(&lp));
                    g_lipNext = now + 150;
                }
            }
        }
        // A slow ViceNet frame is logged (ViceHook.log), so a hitch can be traced to what caused it.
        uint64_t took = nowMs() - now;
        if (took > 40 && nowMs() - lastSlowLog > 5000) {  // (2.0.25) 40 ms: a hitch you can feel
            lastSlowLog = nowMs();
            char m[160]; Out& o = g_out; o.reset();
            o.raw("ViceNet: slow frame "); o.u64(took); o.raw(" ms (pipe "); o.u64(tRead); o.raw(", snapshot "); o.u64(tSnap);
            o.raw(", peds "); o.u64(uint64_t(g_pedCount)); o.raw(")"); o.ch(0);
            scpy(m, o.buf, sizeof(m)); logLine(m);
        }
    }
}

}  // namespace

// ================================================================ VISE host (1.15)
// ViceNet.asi is a VISE plugin (github.com/letilav0/VISE, MIT): VISE loads it from its plugins\ folder, calls
// vise_plugin_init, then frameTick() every game tick on the script thread. The ViceHook-style functions the
// rest of this file uses (natives, log, key handling) are implemented here on top of VISE's C ABI 1.1.
// (g_host is defined in the namespace above, with the native UI code that uses it.)
vise_handle_t g_tickHandle;

// natives: nativeInit / nativePush64 / nativeCall -> host->invoke_native with a vise_native_ctx_v1
vise_native_ctx_v1 g_nc;
uint64_t g_faults[8]; int g_faultN;  // natives that faulted, reported to ViceNet.exe at the next tick
uint64_t g_ncHash;
uint64_t g_ncZero[4];
bool g_nativesLive;

void hostLog(const char* s) { if (g_host) g_host->log(g_host->ctx, VISE_LOG_INFO, vise_str_view_t{s, slen(s)}); }

// The keyboard (VISE has no key callback for C plugins, and no way to keep keys from the game): a low-level
// keyboard hook on its own thread. Every key goes into the ring OnKeyboard fills (with ViceHook's semantics);
// while ViceNet's text box or menu has the keyboard (g_capture), the keys are swallowed so the game doesn't
// see them. Only while the game window is in front.
void* g_hook;
volatile DWORD g_hookThread;
bool gameInFront() {
    void* w = GetForegroundWindow();
    DWORD pid = 0;
    if (w) GetWindowThreadProcessId(w, &pid);
    return pid == GetCurrentProcessId();
}
intptr_t WINAPI llKeyProc(int code, uintptr_t wp, intptr_t lp) {
    if (code == 0 && lp) {
        const KBDLLHOOKSTRUCT* k = reinterpret_cast<const KBDLLHOOKSTRUCT*>(lp);
        bool down = wp == 0x0100 || wp == 0x0104;  // WM_KEYDOWN, WM_SYSKEYDOWN
        DWORD vk = k->vkCode & 0xFF;
        if (gameInFront() && !(k->flags & 0x10)) {  // not injected
            bool was = g_keyDown[vk];
            g_keyDown[vk] = down;
            OnKeyboard(vk, 1, BYTE(k->scanCode), (k->flags & 1) != 0, (k->flags & 0x20) != 0, was, !down);
            // typing: the game must not see the keys (Alt-Tab, the Windows key and Ctrl-Alt-Del still work)
            bool sys = vk == 0x5B || vk == 0x5C || vk == 0x12 || vk == 0xA4 || vk == 0xA5 || (k->flags & 0x20);
            if (g_capture && !sys) return 1;
            // (2.0.6) E / F next to a car one of ViceNet's people drives: ViceNet seats the player as a passenger,
            // so the game doesn't get the key (it would pull the driver out)
            // (2.0.49) E only: F goes to the game as always (talking to someone next to the car)
            if (vk == 0x45 && g_nearOurCar && !g_capture) return 1;
        } else if (!down) {
            g_keyDown[vk] = false;
        }
    }
    return CallNextHookEx(nullptr, code, wp, lp);
}
DWORD WINAPI hookThread(LPVOID) {
    g_hookThread = GetCurrentThreadId();
    g_hook = SetWindowsHookExW(13 /* WH_KEYBOARD_LL */, llKeyProc, g_module, 0);
    MSG m;
    while (GetMessageW(&m, nullptr, 0, 0) > 0) {}
    if (g_hook) UnhookWindowsHookEx(g_hook);
    g_hook = nullptr;
    return 0;
}

void VISE_CALL onTick(void*, double) {
    if (!g_nativesLive) {
        int32_t present = 0;
        const char cap[] = "natives";
        g_host->query_capability(g_host->ctx, vise_str_view_t{cap, sizeof(cap) - 1}, &present);
        if (!present) return;
        g_nativesLive = true;
    }
    if (g_faultN && g_pipe != INVALID_HANDLE_VALUE) {
        for (int i = 0; i < g_faultN; ++i) {
            Out& o = g_out; o.reset();
            o.raw("{\"t\":\"natfault\",\"h\":\""); o.hex(g_faults[i], 16); o.raw("\"}");
            sendLine();
        }
        g_faultN = 0;
    }
    frameTick();
    uiPoll();
    appPoll();
}

// ---- the ViceHook-style API the code above was written against, on VISE
// Crash breadcrumb (1.16.1): VISE can't always catch a native that crashes under larp. The hash of the native
// running right now sits in a file-backed mapping (plugins\ViceNet\lastnative.bin); the OS keeps it if the game
// dies. At the next start a non-zero value is the native that took the game down: off for good.
uint64_t g_crumbDummy[32];
volatile uint64_t* g_crumb = g_crumbDummy;  // [0] the native running now, [1..31] natives that faulted before
void crumbRemember(uint64_t id) {
    for (int i = 1; i < 32; ++i) {
        if (g_crumb[i] == id) return;
        if (g_crumb[i] == 0) { g_crumb[i] = id; return; }
    }
}
void crumbInit() {
    char p[600];
    scpy(p, g_dir, sizeof(p));
    size_t n = slen(p);
    scpy(p + n, "ViceNet\\lastnative.bin", sizeof(p) - n);
    HANDLE f = CreateFileA(p, 0xC0000000u /* read, write */, 3, nullptr, 4 /* OPEN_ALWAYS */, 0x80, nullptr);
    if (f == INVALID_HANDLE_VALUE) return;
    uint64_t old[32] = {}; DWORD rd = 0;
    ReadFile(f, old, sizeof(old), &rd, nullptr);
    for (int i = 0; i < 32 && i * 8 + 8 <= int(rd); ++i) {
        if (!old[i]) continue;
        nativeOff(old[i]);
        if (i == 0) {
            if (g_faultN < 8) g_faults[g_faultN++] = old[0];
            Out& o = g_out; o.reset();
            o.raw("ViceNet: the game closed while native 0x"); o.hex(old[0], 16); o.raw(" was running; switched off for good"); o.ch(0);
            hostLog(o.buf);
        }
    }
    HANDLE m = CreateFileMappingA(f, nullptr, 4 /* PAGE_READWRITE */, 0, sizeof(old), nullptr);
    if (!m) return;
    void* v = MapViewOfFile(m, 2 /* FILE_MAP_WRITE */, 0, 0, sizeof(old));
    if (!v) return;
    g_crumb = reinterpret_cast<volatile uint64_t*>(v);
    // keep every native that ever faulted (the one running at the crash joins them)
    int k = 1;
    uint64_t keep[32] = {};
    for (int i = 0; i < 32 && i * 8 + 8 <= int(rd); ++i) {
        if (!old[i]) continue;
        bool dup = false;
        for (int j = 1; j < k; ++j) if (keep[j] == old[i]) dup = true;
        if (!dup && k < 32) keep[k++] = old[i];
    }
    for (int i = 0; i < 32; ++i) g_crumb[i] = keep[i];
}

extern "C" void nativeInit(uint64_t id) {
    g_ncHash = id;
    g_nc.size = sizeof(g_nc);
    g_nc.arg_count = 0;
    g_nc.return_count = 0;
    g_nc.flags = 0;
    g_nc.returns[0] = g_nc.returns[1] = g_nc.returns[2] = g_nc.returns[3] = 0;
}
extern "C" void nativePush64(uint64_t cell) {
    if (g_nc.arg_count < VISE_NATIVE_MAX_ARGS) g_nc.args[g_nc.arg_count++] = cell;
}
// Natives that took the game down under larp + VISE on some install. Never called, whatever config.json says.
// A fault VISE catches still leaves the game broken (it froze and died 20 s later), so these can't be "tried".
constexpr uint64_t kNeverCall[] = {
    0xAB0564C417F0A05Full,  // GET_AMBIENT_VOICE_NAME_HASH
    0x0B475DEBACF6BB09ull,  // IS_PED_STOPPED
    0xA8DDB87144F9D4D4ull,  // IS_PED_GETTING_INTO_A_VEHICLE
    0xDFBB49C9BCC22001ull,  // IS_PED_JUMPING_OUT_OF_VEHICLE
    0xD37EFD1FF61FC00Aull,  // _GET_SCRIPT_HASH_KEY_64
    0x7D37D33C55ECA06Bull,  // IS_PED_ACTIVE_IN_SCENARIO (same family; not risked)
    0xDD4463DDB0170BA1ull,  // _IS_PED_LYING_DOWN (same family; not risked)
};
void crumbRemember(uint64_t id);
extern "C" uint64_t* nativeCall() {
    if (!g_host || !g_ncHash) return g_ncZero;
    for (uint64_t b : kNeverCall) if (b == g_ncHash) { g_ncZero[0] = g_ncZero[1] = 0; return g_ncZero; }
    if (nativeIsOff(g_ncHash)) { g_ncZero[0] = g_ncZero[1] = 0; return g_ncZero; }
    *g_crumb = g_ncHash;
    vise_status_t st = g_host->invoke_native(g_host->ctx, g_ncHash, &g_nc);
    *g_crumb = 0;
    if (st == VISE_ERR_NOT_FOUND || st == VISE_ERR_NOT_SUPPORTED) nativeOff(g_ncHash);
    if (st == VISE_ERR_INTERNAL) {  // VISE caught a fault inside the native: never again, and ViceNet.exe remembers
        nativeOff(g_ncHash);
        if (g_faultN < 8) g_faults[g_faultN++] = g_ncHash;
        crumbRemember(g_ncHash);  // on disk too: the game may still die from it
    }
    if (st != VISE_OK) { g_ncZero[0] = g_ncZero[1] = 0; return g_ncZero; }
    return g_nc.returns;
}
extern "C" BOOL nativeExists(uint64_t) { return TRUE; }  // VISE answers NOT_FOUND on the first call instead
extern "C" void logLine(const char* utf8) { hostLog(utf8); }
extern "C" void showNotification(const char* utf8) { hostLog(utf8); }  // ViceNet.exe shows notifications
extern "C" uint32_t getGameVersion() { return 1794606036u; }           // Xbox Series 1.0.2.1 (VISE's build)
extern "C" uint32_t getHookVersion() { return (VISE_ABI_MAJOR << 16) | (VISE_ABI_MINOR << 8); }
extern "C" void blockGameInput(uint32_t) {}                            // the keyboard hook swallows the keys

extern "C" __declspec(dllexport) vise_status_t VISE_CALL vise_plugin_init(const vise_host_api_v1* host, vise_plugin_info_v1* info) {
    if (!vise_host_compatible(host)) return VISE_ERR_ABI_MISMATCH;
    g_host = host;
    if (info) {
        info->size = sizeof(*info);
        info->abi_major = VISE_ABI_MAJOR;
        info->abi_minor = VISE_ABI_MINOR;
        static const char nm[] = "ViceNet", ver[] = VN_VERSION, au[] = "ViceNet";
        info->name = vise_str_view_t{nm, sizeof(nm) - 1};
        info->version = vise_str_view_t{ver, sizeof(ver) - 1};
        info->author = vise_str_view_t{au, sizeof(au) - 1};
    }
    crumbInit();
    uiWriteScript();
    appWriteScript();
    vise_status_t st = host->register_tick(host->ctx, onTick, nullptr, &g_tickHandle);
    if (st != VISE_OK) return st;
    CreateThread(nullptr, 0, hookThread, nullptr, 0, nullptr);
    hostLog("ViceNet " VN_VERSION ": loaded; starting ViceNet.exe from plugins\\ViceNet");
    return VISE_OK;
}

extern "C" __declspec(dllexport) void VISE_CALL vise_plugin_shutdown(const vise_host_api_v1* host) {
    g_running = false;
    if (host && vise_handle_valid(g_tickHandle)) host->unregister_tick(host->ctx, g_tickHandle);
    if (g_hookThread) PostThreadMessageW(g_hookThread, 0x0012 /* WM_QUIT */, 0, 0);
    closePipe();
}

extern "C" BOOL WINAPI DllMain(HMODULE module, DWORD reason, LPVOID) {
    if (reason == DLL_PROCESS_ATTACH) {
        g_module = module;
        DisableThreadLibraryCalls(module);
        DWORD n = GetModuleFileNameA(module, g_dir, sizeof(g_dir));
        while (n && g_dir[n - 1] != '\\') --n;
        g_dir[n] = 0;
    }
    return TRUE;
}

// Every SDK native call asks this first (nativecaller.h): natives switched off with NATOFF are skipped.
bool vnNativeOff(uint64_t id) { return nativeIsOff(id); }
