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

#define VN_VERSION "2.0.1"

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
    char buf[64 * 1024];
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
constexpr uint64_t N_INTO_VEH = 0x61E3F9C208A4F29Dull;      // SET_PED_INTO_VEHICLE (ped, vehicle, seat)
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
    o.ki("pid", GetCurrentProcessId()); o.ki("game", getGameVersion()); o.ki("hook", getHookVersion()); o.ch('}');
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
constexpr int MAXPEDS = 32;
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
Entity g_ours[48];
void markOurs(const Entity& e) {
    for (auto& o : g_ours) if (o == e) return;
    for (auto& o : g_ours) if (!o.valid() || !ENTITY::DOES_ENTITY_EXIST(o)) { o = e; return; }
    g_ours[nowMs() % 48] = e;
}
bool isOurs(const Entity& e) {
    for (auto& o : g_ours) if (o.valid() && o == e) return true;
    return false;
}
uint32_t persCharOf(const Entity& p);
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
    for (uint64_t i = 0; i < count && g_pedCount < MAXPEDS; ++i) {
        Entity e; e.a = q[5 + i * 2]; e.b = q[6 + i * 2];
        if (!e.valid() || e == self) continue;
        bool dup = false;
        for (int k = 0; k < g_pedCount; ++k) if (g_peds[k] == e) dup = true;
        if (dup) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(e) || !ENTITY::IS_ENTITY_A_PED(e) || PED::IS_PED_A_PLAYER(e)) continue;
        if (dist3(ENTITY::GET_ENTITY_COORDS(e, FALSE), c) > g_radius) continue;
        g_peds[g_pedCount++] = e;
    }
    // story characters first, then who is protected
    Entity me = PLAYER::PLAYER_PED_ID();
    Vector3 mp = ENTITY::GET_ENTITY_COORDS(me, FALSE);
    g_storyNear = false;
    for (int i = 0; i < g_pedCount; ++i) {
        if (persCharOf(g_peds[i]) == 0) continue;
        Vector3 q = ENTITY::GET_ENTITY_COORDS(g_peds[i], FALSE);
        float dx = q.x - mp.x, dy = q.y - mp.y;
        if (dx * dx + dy * dy < 30.f * 30.f) g_storyNear = true;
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
struct Companion { Entity ped; bool guard = false; uint32_t origGroup = 0, origHome = 0; bool waiting = false; uint64_t nextHold = 0; uint64_t freeUntil = 0; uint64_t outUntil = 0; uint64_t busyUntil = 0; float leash = 100.f; };
Companion g_comp[8];

Companion* findComp(const Entity& p) {
    for (auto& c : g_comp) if (c.ped.valid() && c.ped == p) return &c;
    return nullptr;
}

void followTask(const Entity& p, const Entity& me, int slot) {
    Vector3 off; off.x = (slot % 2 ? 1.2f : -1.2f); off.y = -1.5f - 0.8f * float(slot / 2);
    TASK::TASK_FOLLOW_TO_OFFSET_OF_ENTITY(p, me, off, 2.0f, -1, 0.75f, TRUE, FALSE, FALSE, FALSE, FALSE);
    PED::SET_PED_KEEP_TASK(p, TRUE);
}

// A bodyguard is one of yours: Kerosene's enlist() (MIT) - kept alive, no law role, your relationship group,
// shielded from your side, in your ped group (no teleport-to-leader pop), events blocked, fights to the end.
void makeGuard(const Entity& p, const Entity& me) {
    ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
    if (nativeOk(N_LAW_BEHAVIOUR)) LAW::_SET_PED_LAW_BEHAVIOUR(p, 0);
    uint32_t side = PED::GET_PED_RELATIONSHIP_GROUP_HASH(me);
    if (side) {
        PED::SET_PED_RELATIONSHIP_GROUP_HASH(p, side);
        PED::SET_PED_RELATIONSHIP_GROUP_DEFAULT_HASH(p, side);
        ENTITY::SET_ENTITY_CAN_BE_DAMAGED_BY_RELATIONSHIP_GROUP(p, FALSE, side);
    }
    Entity group = PED::GET_PED_GROUP_INDEX(me);
    if (group.valid()) {
        PED::SET_PED_AS_GROUP_MEMBER(p, group);
        PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(p, group, FALSE);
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
        if (c.freeUntil) {
            // (1.22) off doing something nearby (LocalInteraction): out of the follow loop and out of your ped group
            // (the group AI would pull them straight back) until the time is up, a fight starts, you get in a car
            // or you're far away. Then they rejoin and catch up.
            uint64_t now = nowMs();
            bool far = dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 90.f;
            if (now < c.freeUntil && !inCombat && !veh.valid() && !far) { ++slot; continue; }
            c.freeUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { PED::SET_PED_AS_GROUP_MEMBER(c.ped, group); PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(c.ped, group, FALSE); }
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
            if (now < c.busyUntil && !(inCombat && c.guard) && !far) { ++slot; continue; }
            c.busyUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { PED::SET_PED_AS_GROUP_MEMBER(c.ped, group); PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(c.ped, group, FALSE); }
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
            if (group.valid()) { PED::SET_PED_AS_GROUP_MEMBER(c.ped, group); PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(c.ped, group, FALSE); }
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
        if (veh.valid() && !pedInVeh && !inCombat) {
            if (nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(c.ped, veh, -1, slot, 2.0f, 1);
        } else if (!veh.valid() && !inCombat && dist3(ENTITY::GET_ENTITY_COORDS(c.ped, FALSE), mc) > 6.f) {
            if (pedInVeh) TASK::TASK_LEAVE_ANY_VEHICLE(c.ped, 0, 0);
            else followTask(c.ped, me, slot);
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
bool g_promptWas;
void promptPoll() {
    if (!g_prompt || !nativeOk(N_INTERACTION_DONE)) return;
    bool now = vh::invoke<bool>(N_INTERACTION_DONE, g_prompt);
    // (1.18) E pressed with our TALK prompt up but it didn't fire: the game used the press for its own
    // interaction (an elevator, a door, a counter). Step aside for 20 s.
    bool e = g_keyDown[0x45];
    if (e && !g_eWas) { g_ePressAt = nowMs(); g_doneSinceE = false; }
    g_eWas = e;
    if (now) g_doneSinceE = true;
    if (g_ePressAt && nowMs() - g_ePressAt > 450) {
        if (!g_doneSinceE) {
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
    }
    g_promptWas = now;
    if (!ENTITY::DOES_ENTITY_EXIST(g_promptOn)) promptClear();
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
int g_blips[16];
void blipSet(int slot, const char* arg) {
    if (slot < 0 || slot >= 16) return;
    if (g_blips[slot] && nativeOk(N_BLIP_REMOVE)) { int b = g_blips[slot]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
    g_blips[slot] = 0;
    if (!*arg || sstarts(arg, "off") || !nativeOk(N_BLIP_ADD_COORDS)) return;
    // "x,y,z,stylehash"
    Vector3 at = parseXYZ(arg);
    const char* st = arg; int commas = 0;
    while (*st && commas < 3) { if (*st == ',') ++commas; ++st; }
    uint32_t style = *st ? uint32_t(parseHex(st, 8)) : 0x9A7FB0BFu;  // BLIP_STYLE_DEBUG_PINK (the one VISE verified)
    g_blips[slot] = vh::invoke<int>(N_BLIP_ADD_COORDS, style, v3(at.x, at.y, at.z));  // u32 style + packed v3 (VISE Map::add_blip_for_coords)
}

// (1.23) followers and bodyguards on the map: a blip that follows each one, named after them (the name borrows a
// game text label VISE can rewrite; if none of the candidates exists the blip has no name).
constexpr uint64_t N_BLIP_ADD_ENTITY = 0x2591839EDC08B3D0ull, N_BLIP_EXISTS = 0xBF7F4C4E327D05E8ull,
                   N_BLIP_TEXT = 0xDDBB343E2839E45Eull, N_BLIP_COLOUR = 0xB8122E322D15FD34ull;
int g_compBlip[8];
Entity g_compBlipOn[8];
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
        scpy(g_compName[i], name, sizeof(g_compName[i])); g_compNameFor[i] = p; g_compLabel[i] = 0;
    }
}
void compBlips() {
    if (!nativeOk(N_BLIP_ADD_ENTITY)) return;
    lookNames();
    for (int i = 0; i < 8; ++i) {
        Entity e = g_comp[i].ped;
        bool want = e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !g_comp[i].waiting;
        bool have = g_compBlip[i] && g_compBlipOn[i] == e && (!nativeOk(N_BLIP_EXISTS) || vh::invoke<bool>(N_BLIP_EXISTS, g_compBlip[i]));
        if (!want) {
            if (g_compBlip[i] && nativeOk(N_BLIP_REMOVE)) { int b = g_compBlip[i]; vh::invoke<void>(N_BLIP_REMOVE, reinterpret_cast<Any>(&b)); }
            g_compBlip[i] = 0; g_compBlipOn[i] = Entity{};
            continue;
        }
        if (!have) {
            g_compBlip[i] = vh::invoke<int>(N_BLIP_ADD_ENTITY, 0x9A7FB0BFu, e, 0u, 0, v3(0.f, 0.f, 0.f), FALSE);
            g_compBlipOn[i] = e;
            g_compLabel[i] = 0;
            if (g_compBlip[i] && nativeOk(N_BLIP_COLOUR)) vh::invoke<bool>(N_BLIP_COLOUR, g_compBlip[i], TRUE, int(0x96085F9Cu));  // yellow
        }
        if (g_compBlip[i] && !g_compLabel[i] && g_compName[i][0] && g_compNameFor[i] == e && g_nSetLabel && nativeOk(N_BLIP_TEXT)) {
            // find a label that exists for this slot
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
            if (!g_compLabel[i]) g_compLabel[i] = 1;  // none exists: no name, don't retry every tick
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

// car_follow: once the ped is in the car, start escorting the player's car.
void maintainPendingFollow(uint64_t now) {
    PendingFollow& f = g_pendingFollow;
    if (!f.ped.valid() || now > f.until) { f = PendingFollow{}; return; }
    if (!ENTITY::DOES_ENTITY_EXIST(f.ped) || !PED::IS_PED_IN_ANY_VEHICLE(f.ped, FALSE, FALSE, FALSE)) return;
    Entity mine = PED::GET_VEHICLE_PED_IS_USING(PLAYER::PLAYER_PED_ID(), FALSE);
    if (mine.valid() && nativeOk(N_ESCORT)) {
        TASK::TASK_VEHICLE_ESCORT(f.ped, f.veh, mine, -1, 30.f, 786603u, 8.f);
        PED::SET_PED_KEEP_TASK(f.ped, TRUE);
    }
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
    // Player-level actions don't need a living NPC.
    if (sstarts(name, "clear_wanted")) { PLAYER::CLEAR_PLAYER_WANTED_LEVEL(me); return; }
    if (sstarts(name, "raise_wanted")) {
        int cur = PLAYER::GET_PLAYER_WANTED_LEVEL(me), want = int(parseI(arg));
        if (want <= cur) want = cur + 1;
        if (want > 5) want = 5;
        if (nativeOk(N_RAISE_WANTED)) PLAYER::VI_RAISE_PLAYER_WANTED_LEVEL(me, want);
        return;
    }
    if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) return;
    if (pedProtected(p)) return;  // story characters and mission peds: no tasks from ViceNet
    Entity t = target.valid() ? target : me;
    if (sstarts(name, "follow")) {
        if (!addComp(p, false)) return;
        if (Companion* c = findComp(p)) c->freeUntil = 0;
        Entity group = PED::GET_PED_GROUP_INDEX(me);
        if (group.valid()) { PED::SET_PED_AS_GROUP_MEMBER(p, group); PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(p, group, FALSE); }
        ENTITY::SET_ENTITY_AS_MISSION_ENTITY(p, TRUE, TRUE);
        // staff and loiterers are in a scenario (behind the counter, leaning): end it, or they never move
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        followTask(p, me, 0);
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "bodyguard")) {
        if (!addComp(p, true)) return;
        makeGuard(p, me);
        TASK::CLEAR_PED_TASKS(p, TRUE, FALSE);
        followTask(p, me, 0);
    } else if (sstarts(name, "stop_following") || sstarts(name, "dismiss")) {
        releaseComp(p);
        pkgClear(p);  // (1.31) and no conversation package keeps them walking after you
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
            uint64_t ms = 120000;
            if (arg && *arg) { uint64_t v = 0; for (const char* q = arg; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0'); if (v >= 5000) ms = v; }
            if (ms > 600000) ms = 600000;
            c->freeUntil = nowMs() + ms;
            PED::REMOVE_PED_FROM_GROUP(p);
        }
    } else if (sstarts(name, "come_along")) {
        if (Companion* c = findComp(p)) {
            c->freeUntil = 0;
            Entity group = PED::GET_PED_GROUP_INDEX(me);
            if (group.valid()) { PED::SET_PED_AS_GROUP_MEMBER(p, group); PED::SET_PED_CAN_TELEPORT_TO_GROUP_LEADER(p, group, FALSE); }
            c->waiting = false; followTask(p, me, 0);
        }
    } else if (sstarts(name, "wait") || sstarts(name, "stand_still")) {
        TASK::TASK_STAND_STILL(p, 15000);
    } else if (sstarts(name, "face")) {
        if (nativeOk(N_TURN_TO_FACE)) TASK::TASK_TURN_PED_TO_FACE_ENTITY(p, t, 3000, 0.f, 0.f, 0.f);
    } else if (sstarts(name, "approach")) {
        // walk over; run only when asked (arg "run")
        if (nativeOk(N_GO_TO_ENTITY)) TASK::TASK_GO_TO_ENTITY(p, t, -1, 2.0f, sstarts(arg, "run") ? 2.0f : 1.0f);
    } else if (sstarts(name, "calm_down")) {
        // Talked down: stop fighting, and ignore the fight around them for a while (the companion sends
        // "unblock" later) so they don't jump straight back in.
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        if (nativeOk(N_BLOCK_EVENTS)) PED::SET_BLOCKING_OF_NON_TEMPORARY_EVENTS(p, TRUE);
        if (nativeOk(N_TURN_TO_FACE)) TASK::TASK_TURN_PED_TO_FACE_ENTITY(p, t, 4000, 0.f, 0.f, 0.f);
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
        if (wh && wh != joaat("weapon_unarmed") && nativeOk(N_CUR_WEAPON_GUID) && nativeOk(N_REMOVE_WEAPON_GUID)) {
            alignas(16) uint64_t guid[8] = {};
            if (vh::invoke<bool>(N_CUR_WEAPON_GUID, giver, reinterpret_cast<Any>(guid))) {
                vh::invoke<int>(N_REMOVE_WEAPON_GUID, giver, reinterpret_cast<Any>(guid), 0x8F86DE4Fu);
                ok = true;
            }
        }
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("weapon"); o.key("from"); if (giver == me) o.str("player"); else o.id(giver); o.key("to"); o.id(p); o.ki("hash", int64_t(wh)); o.kb("ok", ok); o.ch('}');
        sendLine();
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
        if (!veh.valid() && nativeOk(N_CLOSEST_VEH)) {
            veh = VEHICLE::GET_CLOSEST_VEHICLE(ENTITY::GET_ENTITY_COORDS(p, FALSE), 30.f, 0, 70);
            if (veh.valid() && veh == mine) veh = Entity{};
        }
        if (!veh.valid()) return;
        if (!PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
            if (nativeOk(N_ENTER_VEHICLE)) TASK::TASK_ENTER_VEHICLE(p, veh, 20000, -1, 2.0f, 1);
            g_pendingFollow.ped = p; g_pendingFollow.veh = veh; g_pendingFollow.until = nowMs() + 25000;
        } else if (mine.valid() && nativeOk(N_ESCORT)) {
            TASK::TASK_VEHICLE_ESCORT(p, veh, mine, -1, 30.f, 786603u, 8.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        }
    } else if (sstarts(name, "place")) {
        Vector3 d = parseXYZ(arg);
        if (nativeOk(N_SET_COORDS)) ENTITY::SET_ENTITY_COORDS(p, d, FALSE, FALSE, FALSE, FALSE, 0.f);
        // (1.16.2) a moved ped can come out hidden: visible and opaque again for the next seconds
        ENTITY::SET_ENTITY_VISIBLE(p, TRUE);
        ENTITY::RESET_ENTITY_ALPHA(p);
        g_reshow = p; g_reshowUntil = nowMs() + 4000;
    } else if (sstarts(name, "clear") || sstarts(name, "stop_emote")) {
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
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
            uint64_t ms = 120000; float leash = 100.f;
            if (arg && *arg) {
                uint64_t v = 0; const char* q = arg; for (; *q >= '0' && *q <= '9'; ++q) v = v * 10 + uint64_t(*q - '0');
                if (v >= 5000) ms = v;
                if (*q == ',') { int l = 0; for (++q; *q >= '0' && *q <= '9'; ++q) l = l * 10 + (*q - '0'); if (l >= 10 && l <= 1000) leash = float(l); }
            }
            if (ms > 1800000) ms = 1800000;
            c->busyUntil = nowMs() + ms; c->leash = leash;
            PED::REMOVE_PED_FROM_GROUP(p);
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
            PED::REMOVE_PED_FROM_GROUP(p);
        }
        TASK::TASK_LEAVE_ANY_VEHICLE(p, 0, 0);
    } else if (sstarts(name, "enter_vehicle")) {
        if (Companion* c = findComp(p)) { c->outUntil = 0; c->busyUntil = 0; Entity group = PED::GET_PED_GROUP_INDEX(me); if (group.valid()) PED::SET_PED_AS_GROUP_MEMBER(p, group); }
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
    } else if (sstarts(name, "seat_near")) {
        // (1.17) FindSeat: the nearest seat-like scenario point within 30 m (the game picks the closest point it
        // has: a chair, a bench, a stool; where there's none, maybe a wall to lean on)
        Vector3 c = ENTITY::GET_ENTITY_COORDS(p, FALSE);
        if (nativeOk(N_NEAREST_SCENARIO)) { TASK::TASK_USE_NEAREST_SCENARIO_TO_COORD(p, c, 30.f, -1, FALSE, TRUE, FALSE, FALSE); PED::SET_PED_KEEP_TASK(p, TRUE); }
    } else if (sstarts(name, "drive_car")) {
        // (1.21) "x,y,z[,stop m]": drive the car they're in there and stop at the wheel (no getting out to walk
        // the last bit, like the any-means task does); not in a car: walk there
        Vector3 d = parseXYZ(arg);
        float stop = 8.f;
        int commas = 0;
        for (const char* q = arg; *q; ++q) if (*q == ',' && ++commas == 3) { stop = parseF(q + 1); break; }
        Entity veh = PED::GET_VEHICLE_PED_IS_USING(p, FALSE);
        if (veh.valid() && nativeOk(N_DRIVE_TO_COORD)) {
            vh::invoke<void>(N_DRIVE_TO_COORD, p, veh, d, 18.f, 1, 0u, 786603, stop < 2.f ? 2.f : stop, -1.f);
            PED::SET_PED_KEEP_TASK(p, TRUE);
        } else if (nativeOk(N_GO_ANY_MEANS)) {
            TASK::TASK_GO_TO_COORD_ANY_MEANS(p, d, veh.valid() ? 18.f : 1.2f, veh, veh.valid(), 786603u, -1.f);
        }
    } else if (sstarts(name, "ride_in")) {
        // (1.21) get in a car as a passenger: the target is the vehicle; "run" hurries
        if (!target.valid() || !ENTITY::DOES_ENTITY_EXIST(target) || !nativeOk(N_ENTER_VEHICLE)) return;
        bool runIt = false;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        TASK::TASK_ENTER_VEHICLE(p, target, 30000, -2, runIt ? 2.0f : 1.0f, 1);  // -2: any free passenger seat
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "take_car") || sstarts(name, "jack_car")) {
        // (1.17) GoToNearestCar / HijackNearestCar: the target is the vehicle (the companion picked it). Taking a
        // car: walk (or run) over and get in the driver's seat. Jacking: run over and pull whoever drives out.
        if (!target.valid() || !ENTITY::DOES_ENTITY_EXIST(target) || !nativeOk(N_ENTER_VEHICLE)) return;
        bool jack = sstarts(name, "jack_car");
        bool runIt = jack;
        for (const char* q = arg; *q; ++q) if (q[0] == 'r' && q[1] == 'u' && q[2] == 'n') { runIt = true; break; }
        TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        TASK::TASK_ENTER_VEHICLE(p, target, 30000, -1, runIt ? 2.0f : 1.0f, jack ? 9 : 1);  // 1 resume if interrupted, 8 jack anyone
        PED::SET_PED_KEEP_TASK(p, TRUE);
    } else if (sstarts(name, "scenario")) {
        // arg: "<hash>:<ms>"
        uint32_t h = uint32_t(parseI(arg));
        int ms = 10000;
        for (const char* q = arg; *q; ++q) if (*q == ':') { ms = int(parseI(q + 1)); break; }
        if (h) TASK::TASK_START_SCENARIO_IN_PLACE_HASH(p, h, ms, TRUE, 0, -1.0f, FALSE);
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
        if (!findComp(p) && !k->busy && ENTITY::GET_ENTITY_SPEED(p) > 0.4f) TASK::CLEAR_PED_TASKS(p, FALSE, FALSE);
        else if (!findComp(p) && ENTITY::GET_ENTITY_SPEED(p) <= 0.4f) k->busy = k->scen = true;
    }
}

void pkgClear(const Entity& p) {
    Pkg* k = findPkg(p);
    if (!k) return;
    headLookClear(p);
    if (ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && !findComp(p) &&
        !PED::IS_PED_IN_COMBAT(p, Entity{}) && !k->scen && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE)) {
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
        if (findComp(k.ped) && k.kind != 'h') {
            // (1.23) a follower talking to someone keeps following, but turns their head to them (and, standing
            // still next to you, turns to face them): before, followers never looked at the NPC they talked to
            if (k.kind == 't' && now >= k.nextTask && k.target.valid() && ENTITY::DOES_ENTITY_EXIST(k.target)) {
                k.nextTask = now + 1500;
                float dd = dist3(ENTITY::GET_ENTITY_COORDS(k.ped, FALSE), ENTITY::GET_ENTITY_COORDS(k.target, FALSE));
                if (dd < 25.f) headLook(k.ped, k.target);
                if (dd < 8.f && ENTITY::GET_ENTITY_SPEED(k.ped) < 0.3f && !PED::IS_PED_IN_ANY_VEHICLE(k.ped, FALSE, FALSE, FALSE) && nativeOk(N_TURN_TO_FACE))
                    TASK::TASK_TURN_PED_TO_FACE_ENTITY(k.ped, k.target, 1500, 0.f, 0.f, 0.f);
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
                if (nativeOk(N_TURN_TO_FACE)) TASK::TASK_TURN_PED_TO_FACE_ENTITY(k.ped, t, 2000, 0.f, 0.f, 0.f);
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

struct VhsJob { char req[40]; bool veh, active, pinned, viaVH; uint64_t holder[4]; int frames; uint64_t key; float x, y, z, h; char why[96]; };
VhsJob g_vhsJobs[6];

void vhsReply(VhsJob& j, bool ok, const Entity& out, const char* why) {
    Out& o = g_out; o.reset();
    o.ch('{'); o.key("t"); o.str(j.veh ? "spawnedveh" : "spawned"); o.key("req"); o.str(j.req); o.kb("ok", ok);
    o.key("id"); if (ok) o.id(out); else o.str("");
    o.key("why"); o.str(why); o.ch('}');
    sendLine();
    j.active = false;
}

// start one spawn: the create native now, the task pinned; vhsStep finishes it frames later
void vhsStart(VhsJob& j) {
    if (!vhsGameBase()) { vhsReply(j, false, Entity{}, "spawn: the game image wasn't found"); return; }
    if (getGameVersion() != kVhsBuild) { vhsReply(j, false, Entity{}, "spawn: only build 1.0.2.1 is known"); return; }
    uint32_t token = vhsTokenFor(j.veh ? kVhsVehTask : kVhsPedTask);
    if (!token) { vhsReply(j, false, Entity{}, "spawn: no script program on VISE's tick to create it from"); return; }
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
        vhsReply(j, false, Entity{}, "spawn: the create native gave no task to hold");
        return;
    }
    j.pinned = true; j.frames = 0;
}

void vhsStep() {
    for (auto& j : g_vhsJobs) {
        if (!j.active || j.viaVH) continue;  // ViceHook's own fiber does those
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
            vhsReply(j, true, out, "");
        } else {
            vhsReply(j, false, Entity{}, j.why);
        }
    }
    g_vhJob = -1;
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
    static char src[6000]; src[0] = 0;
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
local function run(e)
  local kind, title, body, secs, ans, pic, req = e[2], e[3], e[4], tonumber(e[5]) or 0, e[6], e[7], e[8] or ""
  local tag = nil
  if string.sub(req, 1, 4) == "tag:" then tag = req; req = "" end
  if tag ~= nil and tags[tag] ~= nil then pcall(vise.gameui.cancel, tags[tag]); tags[tag] = nil end
  if kind == "cancel" then return end
  local list = nil
  if ans ~= nil and ans ~= "" then list = string.split(ans, "\30") end
  local key = picture(pic)
  local ok, id
  local raw = string.match(kind, "^hud(%d+)$")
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
    pending[#pending + 1] = { id = id, req = req, till = vise.uptime_ms() + math.max(secs, 8) * 1000 + 2000 }
  elseif req ~= "" then
    answer(req, 0)
  end
end
local saidReady = false
vise.on_tick(function(_dt)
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
    local ok, a = pcall(vise.gameui.hud_poll, p.id)
    if ok and type(a) == "number" and a > 0 then
      answer(p.req, a); table.remove(pending, i); changed = true
    elseif vise.uptime_ms() > p.till then
      pcall(vise.gameui.cancel, p.id)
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
    if (ready != g_uiReady) {
        g_uiReady = ready;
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
        blipSet(slot, s);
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
    } else if (sstarts(cmd, "EXISTS")) {
        char* req = nextField(s);
        Entity e = parseId(nextField(s));
        bool ex = e.valid() && ENTITY::DOES_ENTITY_EXIST(e) && !PED::IS_PED_DEAD_OR_DYING(e, TRUE);
        Out& o = g_out; o.reset();
        o.ch('{'); o.key("t"); o.str("exists"); o.key("req"); o.str(req); o.kb("exists", ex);
        if (ex) {
            Vector3 c = ENTITY::GET_ENTITY_COORDS(e, FALSE); o.kf("x", c.x); o.kf("y", c.y); o.kf("z", c.z);
            // the model too: a handle can be reused by another ped after the first one despawned
            o.key("mk"); o.ch('"'); o.hex(nativeOk(N_ENTITY_MODEL) ? modelKey(e) : 0, 16); o.ch('"');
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
uint64_t nextSnap = 0, nextScripts = 0, nextComps = 0, nextSpos = 0, lastSlowLog = 0;
bool ready = false;
// (1.31) Hop in, don't jack: when the player goes for the driver's door of a car that one of ViceNet's people is
// driving (a follower, a ride, a visitor), the game would pull them out. Instead the player is sent to a free
// passenger seat (or stopped when there's none). Checked every frame while the player is getting into a car.
constexpr uint64_t N_GETTING_IN = 0xA8DDB87144F9D4D4ull, N_VEH_ENTERING = 0x27C85A0306D96E51ull,
    N_SEAT_TRYING = 0x29BE432D90B37A53ull, N_SEAT_FREE = 0x355B131B1FAD3E4Eull, N_MAX_PASS = 0xEA19D1F9563AA0E3ull;
uint64_t g_hopUntil;
void hopInNotJack() {
    if (!nativeOk(N_GETTING_IN) || !nativeOk(N_SEAT_TRYING) || !nativeOk(N_SEAT_PED) || !nativeOk(N_ENTER_VEHICLE)) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || nowMs() < g_hopUntil) return;
    if (!vh::invoke<bool>(N_GETTING_IN, me)) return;
    if (vh::invoke<int>(N_SEAT_TRYING, me) != -1) return;  // already going for a passenger seat
    Entity veh = nativeOk(N_VEH_ENTERING) ? vh::invoke<Entity>(N_VEH_ENTERING, me, FALSE) : Entity{};
    if (!veh.valid()) veh = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    if (!veh.valid() || !ENTITY::DOES_ENTITY_EXIST(veh)) return;
    Entity drv = vh::invoke<Entity>(N_SEAT_PED, veh, -1);
    if (!drv.valid() || drv == me || !ENTITY::DOES_ENTITY_EXIST(drv) || PED::IS_PED_DEAD_OR_DYING(drv, TRUE)) return;
    if (!findComp(drv) && !isOurs(drv)) return;  // a stranger's car: the game's own carjack, as usual
    int seat = -3;
    int maxp = nativeOk(N_MAX_PASS) ? vh::invoke<int>(N_MAX_PASS, veh) : 1;
    if (maxp < 1 || maxp > 15) maxp = 1;
    for (int i = 0; i < maxp && seat == -3; ++i)
        if (!nativeOk(N_SEAT_FREE) || vh::invoke<bool>(N_SEAT_FREE, veh, i)) seat = i;
    TASK::CLEAR_PED_TASKS(me, TRUE, FALSE);
    g_hopUntil = nowMs() + 1500;
    if (seat == -3) { showNotification("No free seat in there"); return; }
    TASK::TASK_ENTER_VEHICLE(me, veh, -1, seat, 1.0f, 1);
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"hop_in\",\"driver\":"); o.id(drv); o.raw("}");
    sendLine();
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
            if (ready && now >= nextSnap) { nextSnap = now + 250; uint64_t t0 = nowMs(); sendSnapshot(); tSnap = nowMs() - t0; }
            else if (ready && now >= nextSpos) { nextSpos = now + 40; sendSpeakerPos(); }
            if (ready) hopInNotJack();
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
        if (g_pipe != INVALID_HANDLE_VALUE) { lookNames(); promptPoll(); lmenuPoll(); }  // decorTest(): off (1.16.1, too risky for what it gives)
        if (now >= nextComps) { nextComps = now + 2000; maintainComps(); compBlips(); }
        maintainInside(now);
        if (g_pipe != INVALID_HANDLE_VALUE) { maintainPkgs(now); maintainPendingFollow(now); }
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
        if (took > 120 && nowMs() - lastSlowLog > 5000) {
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
