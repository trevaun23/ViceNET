# ViceNet changelog

## Unreleased

**Paired animations for mods: `POST /api/v1/animations/paired`**
- Mods can have any two people, NPCs or the player, play a two-person animation with their own dictionaries and
  clips. It uses the same lining-up and playback as PairedAnimWithPlayer / PairedAnimWithPerson.
- The animations don't go into the Settings list, so the AI doesn't get them as gestures.
- `maxApart` refuses two people too far apart; `POST /api/v1/animations/paired/stop` stops it.
- For Hot-CofVIeNet's scenes between two NPCs. API.md has the details.

**Status tags for mods: `POST /api/v1/actors/{id}/status`**
- A mod can keep a few words on a person ("topless", "in a scene with Jason, playful").
- They show after that person's line in everyone's nearby list, and in their own prompt as "Right now: ...".
- One short, always-current line instead of events that pile up. Empty text removes it; `ttlMs` lets it run out.

Not tested in the game yet.

## 2.1.24 - NPCs stop dwelling on old memories

Your log from tonight (Wanda's prompts) showed why NPCs kept circling back to old events: every single prompt carried the same long "what you've been up to" summary from two hours earlier (the Harrelson Building, the sidewalk), and the memory search kept pulling the same old memories line after line. Nearby NPCs were also being handed their own "I thought:" notes from a minute ago, which fed loops like the Rebla-in-the-rain and follower-count talk.

- Memory retrieval: a memory that already came up in the last 20 minutes is ranked much lower unless it closely matches what's being said now, so the same event doesn't resurface every line.
- An NPC's own "I thought:" notes from the last 15 minutes are no longer fed back to them as memories.
- "What you've been up to" now covers the last 6 hours (was 12), at most 2 entries, each cut to 200 characters, and is labelled as background: NPCs know what you've been doing together but are told not to retell it or steer back to it.
- New prompt rule: stay in the present; once an earlier event has been brought up in the last few lines, drop it unless you ask about it.
- The "Memories that come to mind" section now tells NPCs to use a memory only if it fits what's being said right now.
- Prompt files you haven't edited update automatically; edited ones keep your text.

## 2.1.23

**Game Assets > Clothing**
- A new Clothing tab lists all 4,859 clothing pieces in the game. Each one has:
  - its id (the 8 hex digits Hot-CofVIe's menu shows)
  - its category (T-shirts & shirts, shoes, hats & caps…)
  - its name and style, plus the Brazilian Portuguese name and style
- You can pick a category or search any word: an id, a name, a color, or a Portuguese word.
- The lists ship with ViceNet in `gamedata\runtime\items`: `clothing.tsv`, and Hot-CofVIeNet's `clothing_names.tsv`.
- All 4,813 pieces named in `clothing_names.tsv` are in `clothing.tsv`, with the same names.
- A `clothing_names.tsv` you keep next to ViceNet.exe (names you gave pieces at http://127.0.0.1:5140/clothing) is read last. Its names are shown as each piece's menu name, and a piece only it has is added.
- Six categories have no name in the game's data. They show as "Other (category <id>)".

## 2.1.22

**Every mod using the API is on the Plugin Hub**
- **The problem:** the Plugin Hub only listed ViceNet's own packs. A mod like PandaMart, which adds its actions through the API without registering itself, showed up only as `api:PandaMartViceNet` tags on the Actions page. Registered mods weren't shown anywhere, and were forgotten when ViceNet restarted.
- **Now there's a "Mods using the ViceNet API" section under the packs.** It lists every outside mod that registered itself or added actions, triggers, prompt values or event types under its name. Each card shows:
  - its version, author and description (when it gave them)
  - connected or not
  - when it was last heard from and first seen
  - how many actions (and how many are on), triggers, prompt values and event types it added, with the full list under "What it added"
  - a switch that turns all its actions and triggers on or off at once
- Mods are remembered in `mods.json`, so one that isn't running stays listed as not connected instead of vanishing.
- ViceNet's own Plugin Hub packs aren't repeated in this list.

Tested on the dashboard here, with a mod that only added an action and a mod that registered itself. Both showed up, and the switch turned the action off.

## 2.1.21

**Companions on a boat with no seat left for them**
- They used to stay behind on the dock or in the water. Now, once you're aboard a boat that has no free seat for someone, they're brought aboard wherever they are: on the dock, far behind, or in the water.
- They ride standing on deck, near you, a little toward the middle of the boat, side by side when there are more of them. They're held to the boat so they don't fall off at speed.
- When you get off (or into another vehicle), they're let go where they stand and follow you as usual.
- Companions who do have a seat still get put in it, as before.
- Not tested in the game: where "on deck" lands depends on the boat's shape. On a very small boat they may stand partly in the hull or over the water at the back. Tell me which boat if so.

**RageMC's PR #5: Leonida Living World, merged and wired in**
- **Its 15 triggers are added to your triggers once**: companions checking on you when you're hurt, gas-stop and respray banter, comments on walking inside, relief after losing the cops, a chase bond written into companions' bios, police calls and robberies remembered, and witnesses' inner thoughts.
  - Six start off, each with the reason in its description, and you can switch them on on the Triggers page:
    - Town, district and weather comments: ViceNet's own Area and Weather reactions already do these, so you'd hear two.
    - Bystanders at fights and explosions: ViceNet's own witness reactions already do these.
    - The brawl-rivalry bio: a fight's target can be one of your companions, and it would write a grudge against you into their bio.
  - All 15 load: their event types and fields all exist in ViceNet.
- **Its script runs when you turn it on (Triggers page, off by default).** ViceNet starts it with uv and its own Python, downloaded the first time.
  - It includes the drama director (texts from contacts in quiet stretches), the nemesis system (threat texts and visits), street rumors and reputation, "take me to…" voice GPS, and your voice's loudness from the microphone (volume only, nothing recorded).
  - One change: a fight with one of your companions never makes them a nemesis.
  - I ran it here against ViceNet: it registers, connects to the event stream, indexes the GPS locations and sets its prompt values.
- **Its prompt lines are now in the world-awareness prompt.** They're guarded, so they only appear while the script runs: grudges, rumors, reputation, nemeses, promises, moods, voice tone.
  - The PR's snippet wrote them as function calls (`street_rumors()`), which errors in ViceNet's templates once the values exist. Here they're plain values.
- `tools/leonida_living_world` is kept exactly as in the PR.

## 2.1.20

**Companions never fight you, every frame**
- **What happened:** your log has Tamika fighting Otis at 15:56:32, then "you're fighting Jason now" two seconds later. The game's combat AI turned her on you. ViceNet's only guard (2.1.9) was on the orders it gives itself (actions, brawls, fight-alongside); the game turning a companion on you by itself wasn't checked.
- **Now, every frame:**
  - A companion who is in combat with you, or with another companion, has that fight dropped on the spot.
  - They don't react to anything for 2 seconds, so the game's combat AI can't pull them straight back in.
  - After that, the usual check puts them on whoever is really after you, or back to following you.
  - Each time it happens, it's written to the log.

Not tested in the game yet.

## 2.1.19

**Pocket-TTS: no more British accent for everyone new**
- **Why it happened:** your session log (14:47) has about 90 Pocket-TTS lines and not one clone. Everyone spoke with Pocket TTS's own voices, and those are almost all British: they come from UK speech recordings. Friends from BringFriend are new, so they always got one.
- **Now, people who haven't been recorded get a clone of one of ViceNet's bundled voice recordings instead.**
  - These are the 16 American voices made for Vice City people that ship in `voices\bundled`; the Polish one is left out.
  - Each person gets one of their sex, from the three closest to their age, and it stays theirs.
  - Once they've been recorded, they switch to a clone of their own game voice.
  - Pocket TTS's own voices are only used when cloning isn't available.
- **People already locked to a Pocket TTS stock voice** move up to a bundled voice, or to their own recording, on their next line.
- **Why there were no clones:** the Voice Sample Harvester is off in your settings (`harvest_samples: false`), so nobody was being recorded.
  - The Pocket-TTS box now says so and has a button to turn it on.
  - Voice sampling (NPCs you look at say a line to be recorded) now waits for the harvester. Your log has 110 of those requests with nothing recording them.

Not tested in the game yet.

## 2.1.18

**TALK (F) firing when it shouldn't**
- **The cause:** since 2.0.9, ViceNet counted any F press as a TALK press when someone's TALK prompt was up. This was a backup for presses the game's prompt sometimes misses. It counted 350 ms after the press, whether or not you'd let go, whatever the game did with that F, and with no check for the phone. So:
  - F to get into a car next to someone opened the text box.
  - F on the phone did too.
  - Holding F with TALK selected fired it.
- **Now TALK is a tap:**
  - A press that's held past 0.45 s is left to the game and never opens the text box. That covers hold-to interactions, getting in a car and the phone.
  - When the game's own TALK fires while you're still holding the key, ViceNet waits for the release, and drops it if it was a hold.
- **The backup is narrower:**
  - It only counts a quick tap (let go within 0.35 s).
  - Never while the game's phone is out.
  - Never with any car within 6 m, or while you're getting into one: F there is always the game's get-in.
- **ViceNet.exe also ignores TALK while the game's phone is out**, as a second check.

Not tested in the game yet.

## 2.1.17

- **Voices & Cloning, reference recordings:** people with no recording yet are hidden by default. A checkbox shows them again.
  - These rows were never voices: there is one for every person ViceNet knows whose voice hasn't been recorded yet. The "game:" number is the voice ID ViceNet gives each person, which the harvester's recordings are stored under.
  - Nothing to delete there: they disappear by themselves once that person is recorded, or with the people (NPCs page).
- **Pocket-TTS box:** once cloning works, it says where the recordings are listed.
- **Fixed: "Pocket-TTS HTTP 500: ImportError: soundfile is required…".**
  - Your server.log shows Pocket-TTS itself works: cloning is on and dozens of lines were spoken. It failed on a voice that wasn't one of Pocket TTS's own and wasn't a recording; Pocket TTS then tries to read it as an audio file and needs soundfile, which 2.1.14's setup didn't install.
  - Now soundfile is installed, once, the next time the server starts; new setups get it from the start.
  - A voice Pocket TTS doesn't have (an override left from another engine, such as an Inworld or Windows voice name) gets a matched stock voice, or the person's clone, instead of an error.

## 2.1.16

**RageMC's PR #3 (GTA VI 1.0.2.1 catalogs), merged and used**
- **Two-person animations now come from the game's own files.**
  - The old default list used GTA V dictionary names this game doesn't have, so none of them were offered.
  - The new default is the PR's 32-entry catalog, decoded from GTA VI 1.0.2.1's anim.rpf: hug, side hug, arm around, kiss, slap, headbutt, chest bump, flex, pose, stare-down, flip off, handshake, thumbs up, peace sign, heart hands, hang ten, call me, wave, dance, cheer, laugh, flirt, shrug, cry, drink, smoke, greet, calm down, dismiss, agree, disagree, push-up.
  - As before, ViceNet asks the game which dictionaries it has and only offers those.
- **Updating keeps your list.**
  - If your list was the untouched old default, it becomes the catalog.
  - If you changed it, your lines stay and the catalog entries you don't have are added after them.
- **Settings > Two-person animations:**
  - "Add the GTA VI 1.0.2.1 catalog" and "Replace the list with the catalog" buttons.
  - Lines in the catalog file's own format (`name = dict, clip A, clip B, ms, distance, heading`) can be pasted as they are.
- **Not wired in, with the reasons:**
  - The 1,555 official location names have no map positions, so ViceNet can't place them and `locations.txt` stays the position source.
  - The world metadata's animal models are all `a_c_` models, which ViceNet already filters out.
  - The rest of the metadata (anim scenes, poses, conversation types, interior groups) has no ViceNet feature to feed yet.
