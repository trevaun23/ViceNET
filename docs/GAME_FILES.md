# What the GTA VI files tell us (build 1.0.2.1, read-only look, Dec 2026)

## Update (1.11): openrage's name lists

openrage ships name lists for GTA VI (read as plain text, nothing decrypted): `gta6_names/vocabulary.txt`
(522k archive entry names, incl. ~31k animation dictionaries), `gta6_script_names/*` (script strings, event
type names, a native database with argument layouts and confidence).
- **Native audit.** Every native ViceNet.asi calls was checked against openrage's database (name, argument cells,
  return cells). One was wrong: `0x4A3A181499F79EF6` is not IS_PED_DUCKING (it's an "is ped effect active"
  query), so sneaking was never detected. 1.11 uses IS_PED_DUCKING `0xD694CD2B5ED980B4`.
- **Anim natives take hashes.** REQUEST_ANIM_DICT / HAS_ANIM_DICT_LOADED / PLAY_FACIAL_ANIM take name hashes in
  GTA VI (Hash argument slots with resolved constants), not strings: FACE sends joaat hashes again.
- **Script events.** GTA VI has RDR2-style script events with readable type names: EVENT_PLAYER_GREETED_PED,
  EVENT_PLAYER_ANTAGONIZED_PED, EVENT_PLAYER_ESCALATED_PED, EVENT_PLAYER_ROBBED_PED, EVENT_CRIME_REPORTED,
  EVENT_ENTITY_DAMAGED_BY_PLAYER, EVENT_RAN_OVER_PED, EVENT_CONVERSATION_STATE_CHANGED,
  EVENT_TEXT_MESSAGE_RECEIVED, EVENT_KNOCKEDOUT, EVENT_LOOT (92 in all). `_GET_NUMBER_OF_EVENTS`
  (0x4566E7F729CA9638) and `GET_EVENT_DATA` (0xB43C52820BB931FC) are known; the native that reads the event type
  at an index is not named yet, so ViceNet can't read the queue safely yet. When it is, greeting/antagonizing/
  robbing an NPC can come straight from the game.
- **Emote names.** Only 17 of the 1,424 scenario hashes match a name in the lists (internal names like
  `dps_lean_railing_onright`), so the scenario labels stay Kerosene's, with the corrections from 1.7.

## Update (1.10): does the game make speech on the fly?

No. Every NPC line is a recording (audio.rpf: `SPEECH_VOCALIZATIONS_BANK_*`, `audSpeechSound`) with its viseme
and facial data baked in (`Viseme animation data`, `VisemeContinuePostAudio`); script picks a line by speech
context and the game plays the recording and its mouth movement. The SSML `<speak><prosody>` template in the exe is
the platform accessibility narrator (menus, chat), which is the same Windows TTS ViceNet already offers as
"Windows voices". So there is no in-game generator to feed text to. What ViceNet uses instead:
- lip sync: a silent recorded line under the AI voice (1.9);
- "NPCs' own recorded lines" (1.10): the NPC says a real recorded line of the right kind in their own voice.

The rpf9-explorer extraction in `C:\Games\extracted data` (data.rpf) holds 1,045 PSIN files and ~950 models.
PSIN is binary metadata with hashed field names; the readable parts are camera tuning (`cam_*` flags). The models
are particle-effect props and weapons. No scenario names, facial clips or UI data came out of it.

## Update (1.9): what's inside common.rpf

The archives' table of contents is encrypted, but the files themselves are stored as plain zlib-compressed
streams (this is how rpf9-explorer's "Scan entire archive" finds them too: it carves payloads and never decodes the
directory). Carving `common.rpf` gives 111 kinds of XML data, among them:
- `Relationships__GroupsData`: the 64 relationship groups the game puts peds in (CIV, COP, REL_SERVICE, TOURIST,
  OLD_MONEY, NEW_MONEY, VICECITY_LOCALS, REDNECKS, SHABBY_HOMELESS, TWEAKERS, 15 named gangs...). ViceNet now knows
  them all (gamedata_vi.go): they feed bios, speech style, World Knowledge, workplace hints (REL_SERVICE = staff)
  and police detection.
- `CConversationList` / `CConversationDictionary`: how ambient peds talk to each other: topics (199), with
  adjectives, mindsets and speech rule sets (226). They label vanilla lines now.
- `naSpeechEventTypeBatchRequestParams`: the 80 speech event types (`naSET_*`: bumps, honking, collisions,
  targeting, phone while driving...).
- `WalkAndTalkProfileData`, `CPedScheduleInfoManager` (ped schedules, incl. cellphone schedules),
  `GameShape__Data__LocationNameLoopkup` (location labels), combat, cover, climbing, weather, timecycle data.
- Facial clip names and scenario names are not in common.rpf (they live in anim.rpf / data.rpf, too big to read
  here). Lip sync now uses the game's own visemes instead: see README 1.9.0.

## The archives (first look)
- Every `.rpf` uses a new **RPF9** format (`9FPR` magic) with an **encrypted table of contents**, and the
  `.ttpf` texture/UI packs (`RDS5` magic) are compressed or encrypted too. Nothing inside them can be read
  without the game's keys, and ViceNet does not try to get around that. So the dialogue lines, conversation
  lists, scenario names and UI movies stay unreadable on disk.
- What *is* readable is the executable's string table, plus the ViceHook SDK's native list. Everything below
  comes from those and from what the running game reports through natives.

## NPC dialogue
- Data the game loads (paths from the exe): `common:/data/ai/conversations`, `common:/data/ai/conversationlist`,
  `common:/data/audio/speechevents.meta`, `common:/data/walkandtalk` (NPCs talking while walking),
  `metadataPaths_Speech2`, `SPEECH_VOCALIZATIONS_BANK_*`, `SCRIPT_SPEECH_%d`.
- The engine has **viseme animation data** for speech (`Viseme animation data`, `VisemeContinuePostAudio`):
  mouths are driven by visemes that ship with each recorded line. Script can't feed its own visemes, so
  ViceNet times the facial clips to the TTS engine's word timing instead.
- Natives ViceNet can use:
  - ambient lines: `GET_AMBIENT_VOICE_NAME_HASH`, `_GET_LAST_PLAYED_SPEECH_FOR_PED`, `IS_ANY_SPEECH_PLAYING`,
    `IS_AMBIENT_SPEECH_PLAYING`, `PLAY_PED_AMBIENT_SPEECH_NATIVE`, `STOP_CURRENT_PLAYING_AMBIENT_SPEECH`
    (already used: vanilla line detection, muting, voice sampling);
  - **scripted (story) conversations**: `_IS_ANY_CONVERSATION_PLAYING`, `_IS_PED_IN_ANY_CONVERSATION`,
    `IS_SCRIPTED_CONVERSATION_PLAYING`, `GET_CURRENT_SCRIPTED_CONVERSATION_LINE`. 1.7 reads the first two:
    AI voices, triggers and the Game Master wait while a story conversation plays, and story characters in
    one aren't picked as the one you talk to.
  - building conversations of its own (`CREATE_NEW_SCRIPTED_CONVERSATION`, `ADD_PED_TO_CONVERSATION`) needs
    line labels from the encrypted data, so ViceNet keeps playing its own audio.
- The written words of a vanilla line aren't in any readable file. ViceNet writes them down from the game's
  audio (speech-to-text), and that stays the only way.

## Events
- The natives follow RDR2's model: per-ped **event trackers** (`_SET_EVENT_TRACKER_FOR_PED`,
  `_EVENT_GET_SOURCE_ENTITY_FROM_EVENT`, `_EVENT_GET_TIME_SINCE_EVENT`, `_EVENT_FLUSH_ALL_EVENT_TRACKERS`),
  **shocking events** (`_CREATE_SHOCKING_EVENT`, `IS_SHOCKING_EVENT_IN_SPHERE`, `TASK_SHOCKING_EVENT_REACT`),
  `IS_PED_RESPONDING_TO_EVENT`, `HAS_ANIM_EVENT_FIRED`, `platform:/data/events`.
  - Event type hashes are needed to use the trackers. They live in the encrypted data and their names aren't
    in the exe, so they would have to be found by trial in game. A candidate for a later version.
- Readable from natives and already used: damage by the player, combat targets (1.6), line of sight (1.6),
  crouching (1.6), scenario type in use (1.7), phone task (1.4/1.7), interiors, explosions, wanted level, scripts.

## UI
- The HUD is **Scaleform** (`scaleform.gfx`, `gamepad_icons.gfx`, `hud_textures`), with data in
  `platform:/data/ui/loose/...`: `main_colortable` (the HUD colours), `feeds/uiFeedConditions` (the
  notification feed), `helpDataset_core` (help text), `uiConditionStore`, map data. All of it is in the
  encrypted archives.
- Natives: `EVENTS_UI_IS_PENDING / PEEK_MESSAGE / POP_MESSAGE` (RDR2's UI event queue: reading the game's own
  UI messages, by channel hash) and `GET_HUD_SCREEN_POSITION_FROM_WORLD_POSITION`. There are no native feed,
  help-text or subtitle *display* functions in the list, so the game's own feed and phone still can't be
  written to. ViceNet keeps drawing its own, in the game's look.
  - The UI channel hashes for `EVENTS_UI_*` are unknown, just like the event types. A candidate for in-game
    probing.
- Screen placement: `GET_SCREEN_COORD_FROM_WORLD_COORD` works in this build. 1.7 uses it every frame for the
  overhead subtitles.

## Emotes
- Scenario names come from Kerosene's labels (generated from clip dictionaries). Some are wrong.
- 1.7 learns from the game: every ambient ped's scenario type (`_GET_SCENARIO_POINT_TYPE_PED_IS_USING`) is
  reported, and so is whether they're on their phone at the time (`IS_PED_RUNNING_MOBILE_PHONE_TASK`). A
  scenario the game itself shows with a phone in use becomes the phone emote. A vision check also corrects
  labels as emotes play.
