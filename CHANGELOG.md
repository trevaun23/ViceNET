# ViceNet changelog

## 2.0.16

- **Everyone following you is a bodyguard:** FollowPlayer (and anyone who joins you after a visit, an errand or a session restore) gets the bodyguard package: has your back in a fight, follows, rides along. The plain follow package isn't used for the player any more.
- **No more re-asking:** every person keeps what you've told them about yourself ("I'm a banker", "I do offshore banking for the government", where you're from, single...) in your words, and the questions they've already asked you. Both are in their prompt while they talk or text with you ("you KNOW this; never ask again") and in the Agency prompt. Kept on their record across sessions.
- **Agency calmed way down (it was firing a topic every ~30 s):** each lens asks every 8 real minutes (was 2), waits 15 after a topic lands (was 3), at least 3 minutes between any two cues (was 25 s), forcing 0.1 (was 0.5). New: one person brings something up at most every 8 real minutes, and only in a lull (nobody's said anything to them for 75 s); never a question they already have the answer to, never a plan right after another plan. Your saved Agency pacing settings are reset to the new defaults once.
- **Companion chatter waits for a quiet moment:** the Game Master's companion check-ins skip while you've talked in the last 45 s, and no longer nudge toward "what's next".
- **Timing:** all of these (Agency, chatter, cooldowns) run on real time; meetings, plans and other scheduled things run on the game clock.
- **Contacts stop whining about being ignored:** texts never complain about being ignored, left on read or not hearing back, and a text that needs no answer can get none (NO REPLY). Vice Hearts: affection only starts dropping after 8 real hours of play without contact (was 2).
- **Their own car or not:** anyone in a vehicle knows whether it's theirs (the car ViceNet spawned/tagged for them, or the same make and model as theirs), the player's, or someone else's (and what theirs is).

## 2.0.15

- **Dashboard buttons work while the game is paused or closed:** anything you click on the dashboard (Design Bio with AI, regenerate, voice cataloguing, bulk clone...) runs its AI calls right away; only the game's own background calls wait for you to play.
- **Account voices, done properly (a window, step by step):** Voices → Designed → "Inworld voices…" / "ElevenLabs voices…" opens a window. 1) It reads every voice in your account and shows which ViceNet doesn't know yet (filters: not in ViceNet / already in / made by me / everything, search, samples to play). 2) The AI writes a description and a speech style for the ones you tick (how that voice talks: that's what NPCs are matched on), in batches, with a progress bar. 3) You review and edit sex, age, accent, speech style and description, untick any. 4) They're imported into the voice library. Deleting voices from your account is in the same window. 
- **Bulk clone in a window too:** which game voices are ready, cloned or still recording; then cloning one by one with progress and each voice's result, with the provider's whole error and the usual causes. Failed voices are retried when you ask.
- **Errors are shown in full:** error popups wrap, stay up longer and close on click; clone errors in the voice tables show the whole message.
- **Followers stay with you:** someone following you only picks things to do near you and in the same building (never the bins out back). While they're off doing it: if you're not within 6 m when they get there, or you walk off (12 m), or you go inside without them, they come back to following you.
- **Getting out at the destination:** a follower riding with you who gets out (LeaveVehicle) is let go of for a few minutes instead of being put straight back in your car, and walks into the place the GPS was set to. Companions now only ever get into a free passenger seat (never one someone is in), so nobody gets dragged out of the car.
- **Overlay flicker with the game's phone out:** fixed (the phone slowed ViceNet's updates enough that it briefly thought the game was paused, hiding and showing the overlay). The overlay also waits half a second before hiding.
- **Pause menu / map:** ViceNet.asi now sends only a tiny update every 2.5 s while the game is paused, and Omnisight never grabs the screen while paused, on the map or with the phone out (a screen grab makes Windows read the frame back from the GPU).
- **Less sanitized NPCs:** everyone has their own specific kind of crazy (a fixation, a habit in how they talk, a thing that sets them off), built from large lists and checked so people almost never share one; gang members, addicts and street people get darker ones. The dialogue rules now ask for crude, funny, petty people who swear a lot and throw insults around casually (friends roast each other hardest), and ban greeting-card wisdom, praying, "God's plan" and Bible lines unless someone is actually religious. Starting traits are less polite (patience, propriety and respect lower; humour, judgment and confrontation higher). Women's delivery is no longer "warm and sweet" by default.
- **Less moaning about aches:** the "you're hurt" note now only applies to someone ViceNet actually saw get hurt (or who's near death); plenty of people spawn below full health and they were all complaining about being sore.

## 2.0.14

- **Friends stop texting the same openers:** every contact's line for the Game Master now lists the conversations that person already started (their earlier opening texts), and they must bring up something new. A new text that's still too close to an earlier opener (same content words) is thrown out and asked for again once; if it repeats again, nobody texts that time.
- **Traits fit the ped type:** gang members (g_ models, gang and criminal groups) are kept short-fused, aggressive, confrontational, vengeful, distrustful and impatient; addicts (tweakers, junkies) twitchy, erratic and quick to snap; vagrants (`a_f_x_aa_vagrant_...`, homeless groups) rough, suspicious, quick to anger and usually using. Whatever the trait writer says, their values stay inside those bounds (with some spread). Bios and the quick bio are told it too, and a stranger walking up to them is met in kind (suspicion, a hustle, a "the fuck you want?") instead of a friendly chat. Traits you set by hand on the dashboard are left alone.
- **Text box:** Left/Right pick who you're talking to straight away (no Down first); Up opens the menu.
- **The game's phone and the map are fast again (should be):** ViceNet's overlay window is now only on screen while there's something to show. An empty full-screen overlay kept Windows compositing every game frame, which slows heavy UI like the phone and the map transition. While the pause menu/map or the game's phone is up, ViceNet.asi steps back to a slow snapshot only: no head or speaker positions, no TALK prompt, no menu polling, no lip-sync lines. The "ViceNet Messages" hint shows once a session instead of each time the phone comes out.

## 2.0.13

- **Voice import, finished:** Voices → Designed → "Voices in your account" now loads your whole account by itself, page by page (both Inworld and ElevenLabs page their lists; before, only the first page was read). Each voice shows its kind (Inworld system / instant clone / designed / pro clone; ElevenLabs premade / cloned / generated), sex, age group, accent, language, a playable sample where the provider gives one, and whether it's in the library, with a filter and "only my voices". Import runs in the background with a progress window (reading pages, then adding, a bar and counts) and ends with the list of what came in, what was already there and what was skipped and why (non-English voices). Three ways in: my voices (cloned/designed), selected, or everything including stock. Imported voices show in The voice library table (with their sample and a "remove from library" button that leaves the account alone). Sex and age now come from the provider's own fields first. Every import and delete is written to ViceNet.log.
- **Posture and place shape who people are:** the first time someone is seen, ViceNet notes what they're doing and where. Twerking or dancing (`lite stand joh makeitrain far`), partying, drinking with others, or being in a bar or club (Bar Jack of Hearts) makes them very social: their seeded traits, the trait-writing prompt and a floor afterwards keep them friendly, talkative and extroverted; the quick bio hears it too. People who work somewhere social (bartenders, servers, dancers, bar/club jobs on their usual day) are used to chatting with strangers. They chime in more, and dancing right now makes anyone chattier.
- **Game-named characters keep their names:** story, cutscene and unique characters (cs_, csb_, ig_, u_ ... models) get a name check first: `cs_jada_watts` is Jada Watts from the start, everywhere, and no model renames them. Generic models (`ig_bartender_01`, `cs_cop_02`) still get a generated name.
- **Ages fit the game's group:** models with no age letter (`a_f_x_...`) now take the age band from the population group: OLDER_POP is 50-80 (it was coming out 21), TOURIST_MID_OLD 40-75, TOURIST_YOUNG 18-30, OLD_MONEY 40-80. Existing people are moved into the band.
- **New plugin: Drunkness** (on by default; Plugin Hub). Each NPC who has said a line has a drunkness 0-100. Actions IncreaseDrunkness (they drank), DecreaseDrunkness (water, food, coffee, time), ClearDrunkness, SetDrunkness. The drunker, the more talkative, louder, funnier and sloppier they are, with slurred words in their lines (so the voice slurs too); they also chime in more. They sober up over time (setting). ViceNet_DrunkPackage tags the drunk ones. People ViceNet doesn't keep lose it when they leave the area. Their walk can't stagger: GTA VI's movement-clipset natives aren't known.
- **Plugin metadata API:** plugins and mods define their own per-NPC fields (`POST /api/fw/meta/define`), read and write them (`GET/POST /api/fw/npc/meta`), with min lines spoken, clear-on-leave and ranges; `get_meta()` in templates; a "Plugin data" table on each NPC's page to set them by hand. A talking NPC missing a field gets its default. docs/API.md has it.
- **Who reacts:** the people the speaker is with go to the top of the list and usually react (sometimes even to a line said to you); people on another floor (more than a few stairs up or down, steeper than a ramp) go last and rarely join in. Being out with friends is no excuse to brush off someone new.
- **At work = with nobody:** someone standing at their own workplace when their usual day is written is working, not "with" the customers around them; staff only count as with someone the game groups them with or who shares their car. The NPC page's "with" names are links to each person's page, with their IDs.
- **Unique characters are moved, not duplicated:** when VisitPlayer, a meeting, a recall or a story visit needs a story/unique character who's somewhere in the loaded world, that one copy is moved out of view near you instead of a second one being spawned; a character tied up in a mission can't come.

## 2.0.12

- **Passengers know where you're driving:** while you drive with someone riding along, ViceNet reads your map waypoint every 3 s. Whenever it's set, moved or cleared, it's named locally (the nearest named place and its district, else the street) and everyone in the car has it in mind for the whole drive: where to, how far, roughly how long ("heading to Podium Sports (Tequesta): about 1.4 miles away, roughly 3 min"). No GPS set: they may ask once, then just ride along. A place an NPC put on your GPS keeps the name they used. New `player_destination` event.
- **People out near you aren't coming at you:**
  - The ambient run-in (someone persistent in their usual part of town) no longer walks up to whoever is next to you. They walk to a spot off to the side, about 15 m away, and then either talk to themselves about something in their life, take a phone call about a problem, show up with a friend and talk with them, or (if someone they know is around and not right next to you) go over to that person. Then they wander on. Walk up to them and it's a chance run-in.
  - Someone coming by to see a person near you no longer runs the full "visit the player" routine (spawned behind you, walking past you, shouting across). They come from the far side of the person they're seeing, walk over, and the two talk.
- **Crashes:** the last eight game crashes (including the gunfight and the police chase) are all the same thing in the crash log: `host GPU failure: device removed (0x887A0005)` - the graphics driver dropped the GPU under the game's renderer. That includes the 01:28 crash that 2.0.10 blamed on the gun hand-off. No ViceNet code is in any of those reports. As a precaution, ViceNet's overlay now redraws at most 30 times a second instead of 60 (each redraw makes Windows re-blend it over the game on the GPU).

## 2.0.11

- **Leonida world knowledge, the full pipeline:** your world_knowledge pack (global lore, regions and counties, the entity registry of brands, businesses, institutions, car makers, public figures, crews and jobs, plus the live-world-state files) is built into ViceNet.exe: 133 records.
  - **Retrieval happens locally, per NPC, per line.** Nothing is sent wholesale. Access comes first: private records (the story characters' backgrounds) never reach ordinary NPCs, gang records only reach gang members, and unverified names only count when someone says them. Then each record is scored on whether it was just named (counted whole-word, and capitalised for names that are also everyday words like Western or Patriot), the NPC's job, and where they are. That score is weighted by familiarity: locals know their area well, the same county less, the rest of Leonida only vaguely ("Only vaguely, from what you've heard:"). At most two records come from any one source.
  - **The whole prompt's knowledge is cut to a budget:** 1,600 characters and 12 entries by default, both on the Settings and World Knowledge pages. Typical small talk carries a couple of local facts; naming a brand or the cops brings those in.
  - **Live world state (time, weather, events) still comes from the game.** The pack's dynamic/ files (news, rumours...) are read when filled, rumours are marked as such, and expiry follows the game clock.
  - **Texts get world knowledge too**, but only what the texts bring up (they're somewhere else).
  - **Bios** draw on the jobs typical of the region they're met in.
  - **The pack's awareness rules** (what you know and don't, local names, no invented officials or gangs, your own life and limits) are in the cached part of every dialogue prompt.
  - **Developer-only material never reaches NPCs:** the real-world car analogues, status notes, "verify" remarks and game-meta text are left out.
  - **Your own edited copy wins:** put the pack folder at `plugins\ViceNet\world_knowledge\` and press Reload on the World Knowledge page. That page's tester now shows exactly what one NPC would get for a given line.
- **Gun hand-off:** confirmed there's no native available here that gives a ped a weapon. Left as the ledger-only hand-off from 2.0.10.

## 2.0.10

- **Crash fix (giving an NPC your gun):** the hand-off pulled the gun object out of your character's hands while you held it, and the game crashed about 10 s later. It no longer touches your loadout at all. There's also no native available to plugins that puts a gun into an NPC's hands, so the hand-off is now honestly a ViceNet-ledger one: they "have" it (and remember they can't draw it), you keep yours in the game.
- **Making friends is a real pathway now:**
  - Talking used to move how much someone likes you by half a point a line, however it went. Now every line an NPC says back to you carries how your line landed with them (-3..+3, never spoken), and that moves their affinity for real.
  - Each person has a way they like to be talked to, from their traits: what wins them over (banter, being asked how they are, a nice car, manners, flirting back...) and what puts them off (cheesy lines, nosy questions, crude talk...). They don't say it; they show it and leave hints.
  - Everyone is open to a conversation in their own way: a shy one gives short answers but doesn't shut a friendly stranger down; a guarded one makes you work for it.
  - Right after an introduction they end with one question or remark that hints at who they are ("You always walk up to strangers like that?", "Is that your car?").
  - Warmed up enough, they may offer their number themselves; asked too early, they deflect in their own way.
- **Cars people get in and out of:** events now say which car (make, model, kind) the player or an NPC got into or out of. Getting out of the driver's seat with no sign it was taken from anyone (nobody got out of that driver's seat just before, nobody was pulled out) means people assume it's that person's car; getting behind the wheel right after someone else got out of it reads as "doesn't look like theirs". (Colour isn't reported to plugins, so it isn't described.)
- **"Put it in the GPS" sets your GPS:** riding in your car, an NPC can no longer use DriveToLocation (they'd try to drive there themselves); ChangeDestination - which puts the place on your map while you keep driving - is described for exactly "put it in the GPS / put the destination in / give me directions".
- **Text timestamps:** every text is stamped in game time: "just now", "12 min ago", "3 hours ago" within 12 hours, "Today, 9:41 AM", the weekday and time within a week ("Saturday, 9:41 PM"), the full date before that. On the in-game phone (above each run of messages) and the dashboard.
- **Nobody left frozen after getting out of your car:** someone who isn't following you gets on with their day once they're done talking - their usual spot for this hour, else they wander off.
- **Fuel:** not possible - there's no native here that reads a vehicle's fuel level, so NPCs can't know it.

## 2.0.9

- **Drivers know when they keep crashing:** every new hit a driver's car takes is counted. Two in the last 90 s goes in their prompt; the third makes them say something about it (new `npc_keeps_crashing` event), and they remember it.
- **"Close enough", the way people judge it:** 100 ft from a place is there; 200 ft is close and counts once the car's been crawling a few seconds; 300 ft is good enough when traffic is bad (lots of cars around and barely moving). Drivers also have how far they are, in feet, in their prompt.
- **Park, then walk in:** a place's point is often inside the building, so drivers aimed straight at it and drove up onto it. They now aim for the road in front of the place, pull over and brake to a stop (new `park` action) by the distances above, get out and walk the rest. Applies to rides, DriveToLocation, and NPCs travelling in their own car. On a ride, an NPC passenger gets out and walks in; the driver does too when it was their own destination, and otherwise waits parked.
- **Talking takes one press:** the TALK prompt is re-armed the moment it's used (the game could leave a used one "done", so the next press did nothing), it no longer drops and re-registers on every small turn or when a name arrives, and an F press the game misses while the prompt is up still counts after 350 ms.
- **Hostile people don't fight on your side:** FightAlongsidePlayer is never offered to someone fighting you, whom the game has hating/disliking you, whom ViceNet has as an enemy, or who's on a visit to hurt you (new `is_hostile_to_player` decorator).
- **Bringing a friend after arriving works:** the friend kept the name they were called by ("Lainy" was being renamed by the persist step, so the NPC kept waiting for someone who'd already shown up), a friend coming from elsewhere is no longer given up on the first second they're out of range, and when they get there it's said: the host introduces them and they say hi (new `friend_arrived` event).
- **"Let's go do something" is rare now:** the Agency activity lens asks only 30% of the times it's due, at most once every 20 minutes (both on the Agency settings page), never as a forced filler line, and not while an earlier suggestion is still open, a ride or visit is in progress, a plan's coming up in the next two hours, or you're wanted or fighting. Only one Agency ask runs at a time now (several used to land within seconds of each other).

## 2.0.8

- **A real car-control menu for passengers, not just a station skip:** holding the hotkey that opens the game's own radio wheel (it only opens for the driver - no native here can force the real one open for anyone else) now opens ViceNet's own small menu instead: pick a radio station directly (it jumps straight there, worked out as a number of forward skips, since there's still no native to tune to one by name), or windows up/down, or lights on/off. Up/Down to choose, Enter to apply, Esc to back out. The dedicated next-station control still does a quick single skip, tap-style, same as before.
- **NPCs stop pitching a new plan mid-trip:** the background "something's on their mind" system (Agency) was suggesting a fresh activity on its own clock, with no idea the player might already be mid-ride to somewhere. It now skips the "suggest something to do" lens entirely while a ride's in progress, and everyone in the car (not just the driver, who already got this) is told they're already committed to the current trip, so conversation stays with it instead of jumping to something else. Normal chatting, bringing up what's on their mind, and phone-based plans are untouched - this only stops a new activity getting pitched over the top of one already underway.

## 2.0.7

- **Passenger radio control, for real this time:** the typed `/radio` command is gone. Instead, the plugin now reads the game's own radio control (whatever key, mouse button or pad button it's bound to - the same one the driver uses) directly, every tick, while you're in any seat other than the driver's, and skips to the next station on your behalf. The game itself only answers that control for the driver; this reads it independently so pressing or holding it as a passenger does something. Still only a "next station" skip (no native exists to jump to one by name), same limit as before - but now it's the actual hotkey instead of a typed workaround.

## 2.0.6

- **Dead or unconscious NPCs don't talk:** someone down and barely conscious only groans (no dialogue) until they're back up.
- **Picked up / put down, and guns pointed:** new events for the player picking an NPC up and setting them back down, and for a gun (player's or another NPC's) pointed at someone — they react to it.
- **"Hot" words get dissuaded:** a distinctive word 3+ people have used in the last 30 minutes is stored as a real memory for everyone nearby ("people keep saying this, say it your own way"), not just a standing prompt note, so it's recalled and fades the normal way.
- **Meetings can be planned for a named day, not just a time:** "Saturday at 9", "next Tuesday evening" now work for individual meets, group meets, visits and rides, not just "in 2 hours" or "tomorrow at noon".
- **A "no" is a no:** if an NPC's reply (by text or in person) is actually turning a meet-up/visit/ride/group-meet down, the action no longer fires anyway. Prompts also now tell the model explicitly not to attach the ACTION line when declining.
- **Passenger seat: who's really driving:** crash and accident reactions, and the world-state text, now correctly name whichever of you (player or NPC) is actually behind the wheel, instead of always blaming the player. A duplicate "a car just crashed nearby" event for your own crash is suppressed.
- **Car controls work as a passenger too:** `/windows down`, `/windows up`, `/lights on`, `/lights off`, and `/radio` (skip to the next station — there's no native to tune to one by name, so that's the limit) work from the text box no matter which seat you're in.
- **NPCs know their own health:** low health now comes with specific hurt body parts and a dislike of running, fed into every line nearby, not just a one-off note.
- **Greeted, not randomly chatted at, on return:** an NPC who walked off or finished an action that took them out of range now greets you (or responds normally about what they just did) instead of opening with an unrelated topic.
- **Less fixation on one topic:** an NPC repeating the same word/interest across their last several lines is now told to drop it (separate from, and in addition to, the existing no-repeats guardrails).
- **Character Generation LLM actually used:** quick bios, schedules, traits and persona names now route through the Character Generation role exclusively (falling back to Meta only if Character Generation has no provider configured), instead of defaulting to Meta.
- **Dashboard: import / mass-delete voices:** a new card on the Voices page lists every voice already in your Inworld or ElevenLabs account, lets you import the ones ViceNet doesn't know about yet (so they can be assigned to NPCs), and lets you bulk-delete voices from the provider itself.
- **NPCs showing up in a car for visits, more reliably:** the road-node lookup this depends on can go unavailable for a whole session (an unhooked or faulted native); when that happens, car visits now fall back to spawning the car along a straight line out of sight instead of giving up and walking the NPC in on foot. Also stops burning a 3-second wait per attempt once that lookup is confirmed dead for the session.
- **Pulled out of the car vs. got out:** a new `player_pulled_out` event fires when you're yanked out, distinct from a normal exit.
- **Aware of your wanted level:** NPCs near you now carry an ongoing note of your current wanted stars (cops may show up, risky to be seen with you), not just a one-off reaction at the moment you're busted or wasted.

## 2.0.5

- **Persistent NPCs can die for good ("Persist after death", on by default; Settings, and per NPC on their page):** when the game reports a persistent NPC dead (not despawned):
  - they're marked deceased: highlighted in red on the dashboard (NPC list, a "Deceased" filter, a banner on their page with how and when);
  - the new `npc_death` event goes out on ViceNet's event bus (vn_id, name, cause, by_player, place) for triggers and mods;
  - the narrator always says it (direct narration), and the people around react out loud;
  - they and everyone who knew them get a memory of it;
  - nobody brings them back: no respawns, recalls, visits, rides or texts;
  - their chat moves to **Archived chats** on the phone (in game: a row at the bottom of Messages; on the dashboard's Phone page). Texts to them aren't delivered.
  With it off, a death is handled like a despawn, as before.
- **Bodyguards are wanted with you:** they no longer get the "no law role" flag, and they join your partner's relationship group (Lucia's / Jason's, learned when the partner is with you; yours until then). When you're wanted, the police treat them like your partner.
- **Passenger seat, take 3:** the car next to you is now found from ViceNet's own drivers (the game's "closest vehicle" lookup can skip cars with someone in them, so E/F still went to the game and you jacked the driver).

## 2.0.4

- **Dismissed means dismissed:** stopping a follower now undoes everything that could keep them on your tail, even when ViceNet had lost track of them as a companion: your ped group, a pending get-in-the-car-and-follow, a car escort behind you, their ride. Someone in a car drives off; on foot they wander off. An errand that ends later no longer puts a dismissed follower back on your tail.
- **Hit by a car, they say something, every time:** when someone you know (a follower, a companion, anyone ViceNet knows) gets hit, they always react out loud, in pain and shock (and at you, if you were driving). The narrator still describes it when narration is on.
- **Accident scenes get a reaction:** when someone gets hit, a car or bike crashes, a car rolls over or catches fire near you, the people who saw it react out loud: your companions first, then whoever is closest. The first one always speaks, a second one half the time, and they remember what they saw.

## 2.0.3

- **You can get out again:** the key that gets you out of a ViceNet driver's car was being caught by the "hop in, don't carjack" handling and put you straight back in. It now leaves you alone while you're in a car, while the exit key is still held, and for 2.5 s after you get out.
- **No more floating NPCs and cars:** someone (or a car) spawned away from you could hang in the air because the ground there wasn't loaded yet. Spawns now load the world's collision around themselves and drop, and cars are set on their wheels once the ground is there.
- **Riding in their car, they know where they're going:**
  - When you get in as their passenger and you've marked a place on the map, they drive you there.
  - Otherwise they ask where you want to go; if you don't say (or mark it) within about 25 s, they go where their day takes them (their usual spot for this hour, else home) and tell you where that is.
  - New `SetRideDestination` action: the driver sets or changes where the two of you are going (what you asked for, or where they're headed) and drives there; your map waypoint follows.
  - Their prompt says who they're driving and where, so they always know.
  - Get out on the way and the ride ends: they stop and say something.

## 2.0.2

- **No more carjacking your friends:** E or F (tapped or held) next to a car one of ViceNet's people is driving now never reaches the game: ViceNet seats you in a free passenger seat itself, and keeps steering you there for as long as you hold the key. Strangers' cars work as before.
- **Seats:** new `SwitchSeat` (another passenger seat, or a given one) and `TakeDriverSeat` (slide over to the wheel when nobody's driving) actions. `LeaveVehicle` (get out of the car) says so more clearly, and stops first when driving.
- **Following you by car:** `FollowPlayerInCar` gets their own car first (spawned if it isn't nearby) and drives it, so one ask is enough.
- **Waiting in their car, and you take another one:** they stop waiting, assume you're going where the map says and follow you there.
- **Friends come along as companions:** when a friend (or someone who knows and likes you) follows you, they get the companion/bodyguard package instead of the plain follow package.
- **NPCs know what they're doing:** their prompt lists their current packages more plainly and the actions they took in the last 45 minutes (with details), so they don't repeat them or forget them.
- **Their car is on record:** a car spawned for an NPC (or tagged as theirs) is stored on their persistent record, so they go back to that car.
- **Visits:**
  - Coming after you: VisitPlayer has `"intent": "hostile"` (only for someone who really has it in for you), and the Intel Director has a new story (off by default): an enemy comes looking for you. They start further off (150-260 m by car, 65 m on foot), send no texts, and attack when they reach you.
  - Off-road: when you're far from any road, their car is parked by the nearest road and they walk the rest of the way from closer by. Near a road, they drive up and park next to you, as before.

## 2.0.1

- **README rewritten in SkyrimNet's layout:** what ViceNet is, a five-step install (download from GitHub Releases, run `install.bat`, start your game in your usual launcher, open http://localhost:8080 and follow the Setup Wizard, press F3), choosing an AI (OpenRouter, your own cloud account, or local), highlights, then the full reference. New contributing and support section. INSTALL.txt has the same short steps.

## 2.0.0

- **Pick who you're talking to, under the text box:** everyone near you is listed by name under the text box. Press Down to select the row, then Left/Right to pick someone (highlighted teal). Your message goes to them, even after they walk away (they answer from up to the snapshot range; out of range, you're told they're too far to hear you). "Auto" lets ViceNet decide again. The pick stays until you change it.
- **The version shows in game:** on the phone's status bar and above the text box (and in the F3 menu header, as before).
- From now on every change request gets its own version number.

## 1.31.0

- **Roleplay stays roleplay:** asterisks are checked and fixed before anything is shown or sent to the voice engine (doubled `**`, empty pairs and a stray last `*` are cleaned up). A `*beat*` that wraps onto the next line is closed and reopened on each line, so the colours can't flip any more (pink italics = roleplay, white = spoken).
- **Less roleplay:** beats only when they add something. Most lines have none, and two lines in a row with beats drop the next one.
- **Tone isn't spoken:** a tone word that leaked into a line ("Dry *checks phone*…") is removed. The tone still drives the delivery (Inworld markup, ElevenLabs settings).
- **Dismissing followers works:** StopFollowing, removing a follow or bodyguard package on the dashboard, or dismissing them now really stops them. The conversation package no longer walks them after you, and packages aren't re-added for someone who was dismissed.
- **Their own car:** a new `UseOwnCar` action. If their car can't be had, they say why in their own words instead of grabbing any car (or a bike on the beach).
- **Visits by car:** several starting points are tried, and the car and driver must really appear in the game. A visitor who never shows up is spawned again on foot, out of sight. If the visit still fails, they text you that they can't make it and remember they're not there. No more "I'm here, waiting" with nobody there.
- **NPC-to-NPC meetups:** when two NPCs agree to meet each other, it's their plan (`PlanMeetup`), not a meeting with you. MeetPlayer, VisitPlayer and PickUpPlayer aren't offered when a line is said to another NPC. If you come within the meetup radius of the place in the hours after the time, both are there from their persistent profiles, one walking with the other. Radius and window are in Settings; the list is at `GET /api/meetups`.
- **Chance run-ins:** a persistent NPC who knows you and is out living their day knows they didn't come to see you. They greet you like a run-in ("Oh hey! Didn't expect to see you here. What's up?").
- **Agency doesn't assume:** proposals are questions; nobody acts as if you agreed. Every topic raised is buried: no companion raises it (or a reworded version) again. The buried list is kept per save chain.
- **Intel Director doesn't repeat itself:** gossip about the same event, the same phone call and the same visit happen once. Chance encounters treat last time as settled background.
- **Live Feed → AI call:** click a spoken line or text in the Live Feed to see the AI call that wrote it: the request, the reply, tokens (prompt, completion, cached), cost and latency.
- **Phone:**
  - Remove a contact or delete a group chat: Delete twice on the in-game phone, or the buttons on the dashboard's Phone page (`DELETE /api/v1/phone/contacts/{id}`, `GET`/`DELETE /api/v1/phone/groups`).
  - The status bar shows the day of the week from the game ("Wed 18:45"), and NPCs see it in their phone context.
- **Calling the police takes time:** CallPolice now says they're calling, and the report (your star) comes in 6-30 seconds later. It doesn't come if they're killed first or you're already wanted. A `police_called` event is fired when it goes through.
- **No nagging about the car:** a driver waiting for you to get in reminds you at the Game Master's follower pace (at least every 45 s), not every 10 s, and not while you're walking up.
- **Less repetition (guardrails):**
  - Their own last 25 lines are checked (was 12) with a lower bar. A distinctive four-word phrase from one of their last 10 lines counts as a repeat, so the line is rewritten or dropped.
  - An opener they used in their last 4 lines ("Look,", "Man,", "Yo,") is dropped.
  - Each dialogue call gets their last few lines with an instruction to say something new: no reused openings, phrases, jokes, questions or topics.
- **Group chats come up in person:** NPCs know what was just said in their group chats (the last 45 minutes) and can bring it up when you talk, or talk about it with another member of the group. A member who's with you when a text comes in sometimes reacts out loud ("did you see what Dani just sent?").
- **Hop in, don't carjack:** pressing the enter key at the car of someone ViceNet is driving (a follower, a ride, a visitor, any persistent NPC) puts you in a free passenger seat instead of pulling them out. Strangers' cars work as before.
- **Long lines over heads page through:** an overhead subtitle longer than three lines shows the next part as it's spoken.
- **Lip sync:** the talking facial clip (`PLAY_FACIAL_ANIM`) now fills in whenever the game's own silent line isn't moving the mouth, and it's retried once its animation dictionary loads. Still experimental.
- **Voice design limits (Inworld):** designs are spaced 65 s apart, a 429 waits as long as Inworld says, and when the account's custom-voice limit is reached the closest existing voice is used. One notice instead of a stream of errors.
- **Plugins:** all plugins are marked experimental. Sever and Intel actions show their real eligibility and have the parameters they need (DemandPayment `deadline_min`, partial ForgiveDebt `amount`; BorrowFromPlayer only after you've sent them money). Vice Hearts: far fewer couples, fewer engagements and marriages (none for the young), and varied ways they met.
- **Docs:** the README covers installation, how ViceNet works and exactly what leaves your computer. New [docs/ACTIONS.md](docs/ACTIONS.md), [docs/TRIGGERS.md](docs/TRIGGERS.md) (generated from the code) and [docs/API.md](docs/API.md). ViceNet is now MIT-licensed ([LICENSE](LICENSE)).

## 1.30.0

- **Roleplay in asterisks:** `*looks Jason up and down*` in a line is acted, not said. NPCs use short beats in most lines to show how they feel and what they do.
  - Shown in italics, light pink, in game (subtitles, overhead lines, the phone) and on the dashboard (Live Feed, conversations, phone threads, NPC history). A line that's only a beat has the speaker's name in pink too.
  - Never voiced: a beat-only line has no audio. Beat-only lines can still carry actions.
  - The player's own *beats* (typed or texted) are understood as things they do.
- **Never heard but not seen:** whoever talks is made visible (the game sometimes left a spawned or respawned ped hidden), and ViceNet's own people near you are kept visible.
- **Late for a meeting:** when you've been at the meeting point for over a minute and they aren't there, they drive over (spawned out of sight, park, walk up) and then follow you. Nobody is placed or spawned at the meeting point in front of you any more.
- **Plans for later remember what they're for:** when a plan is made, the conversation is boiled down to the plan ("a day or two in the Keys") and, for a ride, the destination. It's kept on the plan and in their memory, and used when the pickup or visit starts.
- **LocalInteraction:**
  - Something done is done: the person remembers it, it shows as done in their list for 25 minutes, and they can't do it again.
  - At a counter with staff (or someone working there) they walk up and order out loud from that person, who answers.
  - Nobody disappears where people are around: open-air places with staff and customers count as places you can walk into.
  - Followers who step away know you're waiting and that it's fine: no guilt or tension about it. The Agency lenses know too.

## 1.29.0

- **Pick up where you left off:** when the game is started again, the people who were following you or guarding you come back. They're brought back out of sight next to you, walk up and keep following or guarding. A follower becomes a persistent character after two minutes of following, so they can be restored. A persistent follower the game drops during play (despawned, not dead) is brought back too, once every 3 minutes at most.
- **Visits while you're driving:** if you're going faster than 10 mph, the visitor comes in their own car and drives after you, shouting out of the window to get you to pull over. Once you slow down, they pull up next to you, get out and walk up.
- **VisitPlayer `by`:** a new optional parameter (phone action, API). With `"car"` they're spawned in their car out of sight, drive to a spot at the curb near you, park, get out and walk up; with `"foot"` they walk. Someone already within 250 m isn't spawned again: they come as they are. Visitors in a car now park at the curb instead of using the "any means" task.
- **Where they came from:** visitors know where their usual day had them when they set off ("coming from work at Vice Bank"). Everyone's schedule block also says where they were before the current part of their day.

## 1.28.1

- **Bring a friend over by name ("go get Jen"):** BringFriend now takes the friend's name.
  - Jen is around (anyone with that first name within 70 m): the NPC walks over, tells her you want to meet her, and they come back together. Jen then joins the conversation with you (the talk package).
  - Jen is someone they know who isn't here: she comes over.
  - Otherwise a friend by that name walks in.
- **Out of sight:** friends who are spawned appear behind the camera, 25-30 m off, and walk in. Nobody pops into existence in front of you. FetchPerson's target also joins the conversation when they arrive.

## 1.28.0

- **Universal Translator** is off by default and has its own page (AI > Universal Translator). It has an on/off switch, Game Master scenes, the model, your own additional instructions (added to every translation), and a "Try it" box.
- **Traits in the dialogue call:** each NPC's strongest traits (and how talkative they are) now go into the dynamic part of every dialogue and reaction call, not only the cached character block.
- **Meta calls:** quick bios, traits, schedules, names and public profiles get the room they need (up to 3000 tokens). The meta role's 100-token limit cut their JSON off, so they came back as nothing and were asked for again every 1.5 seconds. A failed quick bio now waits 2, 4, then 6 minutes before another try and stops after three. A quick bio already written meanwhile isn't asked for again.
- **Chance encounters** (Intel Director):
  - The NPC knows they ran into you by chance (nothing planned), when they last saw you, what they remember of last time, and your last text. No more "come take a picture of me" out of the blue.
  - Who shows up depends on how long it's been: never someone you saw in the last 15 minutes, and never the same person twice in a row.
- **No aggression up close:** ViceNet's own people (persistent NPCs it brought back, visitors) are calmed within 4.5 m like ambient people. Before, they were skipped and could take you standing close as a provocation.
- **LocalInteraction:**
  - Someone only disappears "inside" when the game has no interior there (a facade). A real walk-in interior is walked into and used.
  - Every other interaction lasts 60-90 seconds with the fitting animation, then they go back to what they were doing (a follower follows again).
- **Voices:** the room and street colouring (echo, slapback, band-limiting) fades out as the speaker comes closer. From 10 m in to 1.5 m the voice goes from fully coloured to clear.

## 1.27.0

- **Own cars spawn now.** Car model keys were stored wrongly (the hex of the key's text), so no NPC's own car could ever be spawned. Keys are now taken from the game's vehicle list, and existing records are repaired on start. Game Assets has a **Vehicles** tab (327 vehicles: model, name, class, model key, tier, whose car), and the NPC page shows each car's model and key. Paint colour can't be set: this build exposes no colour native, so the game picks one.
- **Chairs:** ViceNet's TALK prompt took the game's one interaction slot. It no longer shows on seated people or when someone within 3 m is using a seat or scenario.
- **Conversation package:** seated, lying or still people are never made to stand up. Within 4 m only the head turns.
- **LocalInteraction:** the person lets go of the conversation and goes. Shops: they go inside (out of the world for the visit, 45-90 s) instead of touching the door and walking off.
- "Okay sure, lead the way" (or any yes to "come with me / let's go inside") starts following.
- **Who you're talking to:** the person riding with you, or who just got out of your car with you, answers. Before, a random bystander could answer.
- Nobody answers their own lines.
- **Sounds:** music captions ("(upbeat music)"), lyrics and radio sound are kept out of the written-down game lines, the log and the feed.
- **Phone:**
  - **GroupMeet:** one action sets up a group's meet-up for everyone who's in (members array, time, the player or a place), and only once the chat has settled it.
  - MeetPlayer and VisitPlayer wait until the when (and where) are agreed.
  - Duplicate actions and duplicate messages right after each other are skipped.
  - **GiveDirections** (private or group, only while you're driving) puts the place on your map.
  - Groups talk on their own now and then (Settings). Group messages only notify you when they @mention you.
  - Renaming a group: `/name New name` in the thread, or Tab.
  - The @ list is drawn in front of the messages.
  - Unprompted texts rotate their subject (their day, plans, memories with you, gossip, favours...), chosen with their traits; the news is rare.
- Spawning never makes a second copy of someone who's already around (same record, or same first name and look). A friend someone brings never shares a first name with anyone there.
- **Talkative trait** sets line length and how often they ask questions back.
- "Sweet" no longer means pet names: sweetheart, honey and the like are capped like the other fillers.
- **New events:** player_entered_vehicle and player_left_vehicle (seat), and entered_vehicle and left_vehicle for NPCs (seat driver/passenger, player_vehicle).

## 1.26.1

- Universal Translator role: `google/gemini-3-flash-preview` instead of `google/gemini-2.5-flash` (existing configs are switched too, unless you chose another model).

## 1.26.0

- **Companion packages:** following, bodyguarding, waiting, stepping out of the car, a local detour and being busy with something else are now packages (they show on NPC Packages and can be removed there). The actions only apply or remove them.
- **Follower leash:** a follower or bodyguard busy with another action (a car they got into, a seat, an errand) is free within 100 m (Settings: follower_leash_m). They're no longer pulled back to your side or dragged out of a car. They rejoin when it's over or when you're further away than the leash.
- **Own cars:** when someone's own car can't be spawned, ViceNet tries more spots, a spot right beside them and then a basic model. If all of that fails, they walk. They never take the closest car, and the game's "closest car" can no longer be your car or one with a driver.
- **Social Media trait** (Social-Media-Obsessed / Offline): most people are neutral or negative.
- **Thoughts, memories and diaries** are written in plain standard English. Speech style is only for what people say out loud; traits are the lens.
- The NPC page shows memories, thoughts and conversation history as lists, each with its own scrollbar.
- Emojis show in phone messages (Segoe UI Emoji, drawn in the text colour).
- **Paused or alt-tabbed game:** background AI calls stop at once instead of queuing, and nothing bursts out on resume. Only the reply to your own line waits.
- The Game Master's "nobody nearby to start a conversation" notice no longer shows.

## 1.25.0

- **Traits:** 54 opposing traits on a -100 to +100 scale (the 50 from the trait sheet plus Patient/Impatient, Proper/Crude, Sexual/Chaste and Perverted/Decent; Extroverted/Introverted was already on the sheet). They're written with the quick bio, or on their own for people met before 1.25. They shape how a person talks, what they say, their thoughts, their memories and their diary. The NPC page has a new **Traits** tab with draggable sliders that save as you drag, plus Write/Rewrite with AI.
- **Follower check-ins:** every 45 s (configurable), each follower rolls a chance to speak (50% by default, adjustable in Settings). Talkative, extroverted people speak up more often and reserved, introverted ones less. When nobody's roll passes, there's no AI call.
- **Car radio:** people riding in your car talk louder while the radio is on (125% by default, Settings).
- **Speech:** fillers and pet names (literally, high-key, lowkey, bro, bruh, babe...) are rare. A line has none if the speaker used one in either of their last two lines, and never more than one. "Bro" is only removed where it's a form of address. NPC-to-NPC scenes follow the same limits. The location-based speech styles are toned down, especially Miami's. Women's delivery is warm and sweet (designed voices too), and men sound their age.
- **Demeanour:** most people are calm, friendly and decent, city locals especially; hard cases are the exception and come from their traits. Friends of your friends are extremely nice to you.
- **Nicknames:** friends call each other by first names, short forms or nicknames. The new GiveNickname action gives someone (or you) a nickname, and both sides keep a memory of why.
- **StepOutOfCar** (new action): someone in your car gets out and waits beside it, still with you. They get back in when you drive off, get out, or ask them back in (GetInPlayerVehicle).
- **Friend spawns:** a friend brought along with BringFriend is made a persistent character right away; they used to vanish shortly after showing up.
- **Phone fix:** Enter on "+ New group" or "+ Add contact by number" opened the text box. Both pages now stay in the phone.

## 1.24.0

- First-time Setup Wizard (language models, voices, keybinds); skip it or rerun it any time from the Setup Wizard page.
- Keybinds are recorded: click a key button and press any key or combination (Ctrl / Shift / Alt + key).
- Settings: every description is written out under its setting, rows are shaded and divided, and a search box filters all settings.
- Subtitles: Off and NPC-lines-only modes.
- NanoGPT as an LLM provider.
- ViceNet's designed Inworld voices ship with it (voices\bundled); on another Inworld account they are cloned again from their samples on first use.
- New README for GitHub; the old notes moved here.

## 1.23.0

- Notices never use the game's hint box (it covered the bottom half of the screen): they're cards like the phone's notifications, with icons per kind (text, money, place, car, people, alert, clock, info). Without VISE's Game UI bridge ViceNet draws its own feed card.
- Awareness: what each person is doing (their emote / scenario, a dog on a leash), cars that pull up, park or drive off and who gets in or out, everything that just happened within sight (last 2 minutes), indoors / in a car (the weather outside is known but doesn't touch them: no complaining about heat or rain). Followers turn to face the NPC they talk to. Direct narration makes up to two more people nearby react. Animals never talk.
- LLM roles: Universal Translator (google/gemini-2.5-flash; the speech-style pass) and Diary Generation (qwen/qwen3-235b-a22b-2507) are used now. NPCs write diaries like SkyrimNet (NPC page > Memories & Thoughts); a diary entry refreshes their public profile.
- Speech: how people talk comes from their speech style only (no invented slang); signature fillers (literally, babe, high-key...) at most once a line and not two lines in a row; a line that repeats what they said or what was just said around them is rewritten or dropped. New/old money knowledge no longer makes people talk about their money.
- Actions: Brawl (fists, stops at half health, the winner is narrated and remembered; a follower asks first in the text box), PerformActivity (drink, sunscreen, selfie, smoke... the best game animation by group and name), BringFriend (a friend of the kind asked for spawns and tags along: sex first, then age group, then style; also "bring one of your girlfriends" on VisitPlayer), ChangeDestination (riding with you, after you ask), ShareNumber, LocalInteraction endTime (the follower says how long, leaves, and comes back or texts and visits). BecomeBodyguard is BecomeCompanion. Followers can quit. Better emote search (phone means a phone animation). Every action YAML has an event string.
- Phone: group chats (name, add/remove members, @ mentions with a picker, members react to each other, the phone comes out in person), add a contact by number (digits only; "Save failed" if nobody has it). Every NPC has a phone number with a Leonida area code from where they live (visitors: out-of-state or foreign codes); friends out together and a friend someone brought know each other's numbers.
- Plans: coming over replaces a meeting elsewhere; the arrival line follows the newest texts.
- Followers: check-ins every 45 s by default (10-300, Settings), a named blip on the map for each follower and bodyguard.
- Intel Director: persistent NPCs turn up around their home, work or usual spots and have scenes with people there. API: /api/v1/persistent-places, /api/v1/persistent-near.
- Voices: designed voices get a sample (their preview line) when they have none.
- Dashboard: NPCs page with your character (bio, items, Design Bio with AI) on top, search and filters, portraits for persistent people; one NPC page with tabs (Meta Data, Voices, Character Bios, Memories & Thoughts, Actions), read-only bio with Edit (7-line editors) and Design Bio with AI; Persistent NPCs, Characters & Bios and Player & Items are merged into it. Pages no longer refresh under a selection, open at the top, and have one Back button only when there's a page above them. Live Feed names and Memory rows open the NPC page. World Knowledge is a title list that expands. Long model lists fold away.

## 1.22.0

- The game's own UI. Notices now use GTA VI's real UI instead of ViceNet's overlay: the hint box (VISE::_SHOW_HINT, called by ViceNet.asi) for instructions, and the HUD notices (tip, toast, banner, big, card, choice) through VISE's Game UI bridge (vise.gameui). VISE gives that bridge only to its Luau plugin, so ViceNet.asi writes `scripts\vicenet_ui.luau` at every start; it reads ViceNet's messages each tick and answers choices back. Needs VISE 0.3.2+ with a `scripts` folder next to `plugins`. Without the bridge everything falls back to the hint box. Kept as they were: the text box, the F2 phone, subtitles and overhead lines.
  Uses: status (listening, transcribing) = tip; money, gifts, waypoints = toast; attacked, breakups, caught cheating = big; "is here" = banner; texts and contacts = card; reminders and proposals = choice.
- The bottom-right name tag (black box) is gone; the phone-out pill is a hint now.
- Followers on a local interaction (sit, buy, use something nearby) really walk off to do it and only rejoin after 2 minutes (follower_detour_s), sooner if a fight starts, you get in a car or you get 90 m away. They leave your ped group meanwhile so the group AI doesn't pull them back.
- How people talk follows their money and job (manner.go): a corporate lawyer is educated and concise, complains about a case, eats somewhere good and keeps her money quiet; a cook swears and talks about the shift; a retiree about his knees. Women talk about work less than men but act like their job made them. No more "babe" for everyone, and social media and followers only for the people who'd care. The old "women talk about looks and gossip" rule is gone from the prompts.
- Groups: everyone nearby is listed with who they're with, and the player's followers and bodyguards as the player's crew.
- Phone and in-person: meeting up, a visit or a ride with a contact goes into the text thread as a grey note, what was said in person since the last text goes into the texting prompt, and when you part the encounter is summed up into the thread and their memory. The next text follows from what happened instead of trying to reschedule it.
- Later times: "at 9", "in two hours", "tomorrow at noon" in MeetPlayer, VisitPlayer or PickUpPlayer (the action's time, else what was texted) plans it for that game time instead of now. 30 game minutes before, a reminder in the game's HUD (OK / Call it off).
- Vice Hearts (plugin, after M.A.R.A.S.): romance, dating, engagement, marriage, breakups and divorce with anyone and between NPCs; affection with moods and a daily cap; dates out together; neglect; an estranged partner leaves after 3 game days; proposals from NPCs are a choice in the game's HUD; exclusive or open relationships; secret affairs that get caught when your partner sees you with someone else, confessed or exposed; divorce settlements (a Sever debt when Sever is on); couples the game spawned together become couples; background matchmaking; couple scenes. Everything an NPC knows about relationships goes into their prompt from their own perspective. No houses, children or buffs: GTA VI has nothing for those.

## 1.21.1

- The NPC page shows the voice that is really used (designed, cloned, matched or stock); a person whose own voice is still being designed borrows the closest designed voice instead of a stock one.

## 1.21.0

- Rides. GiveRide (in person) and PickUpPlayer (texted: "come get me"): the NPC gets their own car (the one in their record, or a basic one for people met before cars were assigned), drives to you if they're away (someone not in the world is spawned at the wheel out of sight), pulls up and waits in the driver's seat; every 10 s they say something to hurry you up. Once you're in: the destination you named, else the map waypoint (set it after getting in: they ask and wait; moving it on the way re-routes). They drive there with TASK_VEHICLE_DRIVE_TO_COORD (stopping at the wheel) and say when you've arrived. A texted pickup knows the conversation (a crash: they check on you).
- GiveRideToPerson: the same for an NPC passenger, with a destination given; the passenger is sent to the car and both drive off once they're in; the passenger gets out on arrival.
- GetInCar: get in a car as a passenger (yourself or someone with you); prompts list the cars around with IDs.
- VisitPlayer: on arrival they say something that follows from the text conversation, then follow you. The call-out on approach is a directed line too (it didn't always come).
- First names: three times as many, by background (Black, white, Latino, Caribbean/Haitian, Asian), picked from the district and the game's group; the old last-name list works as first names too.
- Game threat reactions (experimental, off by default): IS_PED_RESPONDING_TO_THREAT from ViceHook's native database, for people within 25 m: each new reaction is an event others react to.
- GET /api/v1/rides.

## 1.20.0

- NPCs travel in their own cars: anything that sends someone more than 250 m (GoToLocation, DriveToLocation, meetings, Intel meetings, their usual day, a visit by someone already around) spawns their own car (the model, colour and plate in their record) on the closest road next to them; they walk over, get in and drive. The car stays theirs for the session and is reused. Closer than 250 m they walk. If the car can't be spawned they take the closest car, as before. Visits by someone not in the world still start with them at the wheel of their own car out of sight.

## 1.19.0

- Spawning works under VISE: ViceNet.asi carries ViceHook's spawner (github.com/0x000NULL/vicehook, src/spawn.cpp, MIT; credited in the source), run on VISE's tick: the game's async create natives with the calling script program's task token, the task pinned until done, the entity read out. Peds and vehicles. Every step is guarded; a failure answers "spawn failed: <why>". Persistent NPCs are spawned for real first (a same-look passer-by only if that fails); visits spawn the NPC in their own car on a road out of sight, at the wheel, else on foot behind you.
- ViceHook next to VISE (opt-in, Settings: "Load ViceHook next to VISE"): put ViceHook.dll in plugins\ViceNet\vicehook\. ViceNet.asi loads it and spawns through ViceHook's own spawnPed/spawnVehicle in a ViceHook script fiber. ViceNet's own work stays on VISE.
- LocalInteraction: the list now starts with what the people around are doing ("do what the guy by the wall is doing: leaning, smoking") and LocalInteraction does it for real (the game's activity in place, or the free spot next to theirs). The Intel Director has people join in on their own.
- Voices: people without a quick bio/bio get a speech style from where they are, their group and ped model, so they get a designed voice (or a close one from the library) instead of a stock one. The voice library (Voices > Designed voices) keeps every Inworld/ElevenLabs voice made, designed or cloned, with its speech pattern and audio (a preview WAV of each design, the sample WAVs of each clone); clones are shared by speech pattern too. Design descriptions are plain ASCII (no em-dashes, asterisks).
- Schedules: people met before 1.18 and persistent NPCs get their usual day (and public block) written in the background; "Write their usual day now" on the character pages.
- Volume: NPC voices 30% louder by default (your setting x1.3 once); sliders for NPC voice and narrator volume on Settings > Game audio.
- Followers and bodyguards: WaitHere (stay put until called) and ComeAlong actions.

## 1.18.0

- Elevators/doors: the TALK prompt took the game's one interaction slot. It now shows only when you're turned to someone within 2.6 m and nearly still, and if you press E while it's up and it doesn't fire (the game used the press: an elevator, a door, a counter), it steps aside for 20 s.
- Names: people start with a first name ("TALK - ROSA"). The Meta role's quick-bio call (all the game's metadata) picks a fitting first name, the last name and sometimes a middle name (about 3 in 10, Hispanic people far more often; the roll is ViceNet's, not the model's). After they've said 2 lines their full name shows everywhere. Persistent NPCs show their full name; story characters keep the game's.
- Public profile: quick bios and bios have a "public" block (the mood on their face, what they're into, tone, how old they look, how they talk, a description from the ped type). The people close by are listed with it in every NPC's prompt, plus their name and job for those who know them; the person you talk to gets "What you can tell about ...". Game Master scenes too.
- Schedule: quick bios and bios have a usual day: [{startTime, category (work|relax|errands|home), locationName, locationCoords}] from real places near where they were met; home is their residential address (quick-bio NPCs get one now), work fits the job, ped type and hours; weekdays/weekends. NPCs see their day and where they'd usually be now. Intel Director "people go about their day": someone heads to where their schedule says they should be.
- Out of their area: away from home, work and their usual spots (1.5 km; visitors 2.5 km) NPCs talk like it.
- "Today is Tuesday, March 4, 2026 (a weekday)" in every dialogue prompt (it was in the time line already).
- Vanilla lines over heads: on by default; the kind of line shows right away and its real words replace it once written down.
- Inworld: voices are designed ahead of time for people near you (closest first), a line waits up to 7 s for a voice being designed, hourly cap 60. Bridge lines (a game line in the NPC's game voice before the AI reply) are off by default now: that was the voice that didn't match.

## 1.17.0

- Inner thoughts: every line comes with a private THOUGHT (same AI call): the honest basis for what's said. Strangers get the guarded version out loud. The last 15 per person are kept (setting), indexed in memory, shown back to them in the next prompt, on the Live Feed and the character pages. Game Master scenes and witness reactions have thoughts too.
- Speech style as a translator: each line is re-said through the speaker's speech style by a fast model (Meta role if set), Game Master scenes in one call; the style is also the last thing in the dialogue prompt.
- Shout / whisper / mutter / phone: shouting ends with "!", the name shows in orange, reaches 40 m (setting); everyone in range remembers it and the closest react (strangers too, not necessarily to the shouter). Whispers are only for who they're said to (dim, small, quiet and thin). People on their own mutter to themselves; others know it and may remark on it. Intel can have someone take a phone call (their side only).
- Who hears what: people in a car with the windows up or in another building don't react to chatter from outside; real game events (crashes, shots, importance 3+) still get through. Reactions to someone's line go closest-first, and how well they know the speaker decides whether they answer at all. Witness reactions can carry an action.
- Talkativeness: social places (bars, restaurants, beaches, shops...) far more, indoors more, banks/offices/government quiet; staff at work talk more and start conversations with you; guards and wardens little. Game Master scenes come more often in chatty places.
- Followers and bodyguards: check-in every 12 s (was 30), the Game Master and the Agency lenses lean to talking (Agency: every 2 min, forcing 0.5, friends included). Max recent speech 10 per window.
- Weather: changes get comments, more and from more people when it gets worse or starts raining.
- Intel Director: stories that aren't about you: an argument nearby (optionally a fist fight), someone takes a phone call, a persistent NPC comes to see someone near you, someone runs an errand to a shop; a carjacking (off by default). Director every 4 min, chance 0.65.
- Actions: FindSeat (nearest chair/bench within 30 m), GoToNearestCar, HijackNearestCar. New decorators: empty_car_nearby, driven_car_nearby, is_at_work.
- Posture: leaning is not sitting: what someone is doing comes from the game's scenario name, in their own prompt and in how others see them.
- Voice effects: occlusion (another interior = wall/door, closed car windows, the player in a car, no line of sight), outdoor street slapback, a boxy cabin when you ride together, shouts louder and pushed, whispers quiet and thin.

## 1.16.3

- Crash fix: the game died ~45 s in after IS_PED_STOPPED faulted (a fresh install has no list of switched-off natives). That native and the others that crashed before (GETTING_INTO / JUMPING_OUT, _GET_SCRIPT_HASH_KEY_64, GET_AMBIENT_VOICE_NAME_HASH) are now never called by the plugin itself, whatever config.json says; the two new 1.16.2 ped-task checks (active in scenario, lying down) are dropped too. "Standing still" now comes from the ped's speed.
- Any native VISE catches faulting is written to lastnative.bin and stays off on every later start (the game can still die from a caught fault).
- Heads turn to who they talk to (TASK_LOOK_AT_ENTITY by name, or the head IK target), also for seated and busy people. Setting: Voices → "Heads turn to who they talk to".
- Phone: Backspace is shown as the key to go back / close (Esc can pause the game).

## 1.16.2

- Voices: clone samples are pitch-checked against the NPC's sex (wrong-pitch samples and clones are dropped); Inworld voice design no longer fails on non-ASCII text, so it stops falling back to bad clones.
- Native prompt reads "TALK - NAME"; the overlay name tag hides while it shows.
- People sitting, lying or in a scenario keep their animation while talking. Only a standing person more than 10 m away walks over (runs only when urgent/tense).
- Target pick uses the screen centre (camera), closest on screen wins, within 20 m.
- Men lean to work talk, women to looks/clothes/gossip and speak softer; more swearing. Conspiracy talk removed from prompts, game topic data and traits, and filtered from output.
- Recast persistent NPCs are made visible again after placement.
- New action LocalInteraction: a list of usable things around each person (nearest seat/spot, nearby shops and stands, positioned game things), with IDs.
- Game Master runs twice as often; reactions at full chance by default; witness reactions and combat chatter on.
- New subtitle lines from a speaker replace their earlier ones.
- Combat: more shouts, aimed at foes and allies, kept to one short line.
- Persisted NPCs get a car (model, colour, plate, condition, trunk) matched to ped type and income; tourists get rentals unless rich.
- Visits (GoSeePerson action, phone VisitPlayer, dashboard "Come visit me"): drive in if far, walk/run if near, text the player, call out when close.

## 1.16.1

- Crash fix: GET_AMBIENT_VOICE_NAME_HASH crashed the game under VISE a few seconds after loading (it reads a
  ped's audio data without checking it exists). It is no longer called; voices come from the ViceNet ID.
- Crash breadcrumb: the native running at any moment is kept in plugins\ViceNet\lastnative.bin. If the game
  dies inside one, the next start switches that native off for good (Settings > Game safety lists it).
- Two experiments are off: the buddy-group check and the entity decorator test.

## 1.16.0

- Who's with whom: people know who stands right next to them and who they came with. Together = the game's
  buddy group or ped group, the same vehicle, or 6 of the last 8 seconds side by side moving the same way.
  Distances in prompts are from the speaker now, and companions are listed first by name.
- Senses (plan phases 1-2): walking, running, sprinting, swimming, climbing, falling, aiming, fist fights;
  road / sidewalk / away from the road / in the water; the weapon in each nearby hand; vehicles' siren,
  passengers, engine, damage, parked, at the lights, locked; the player's radio station; what the camera
  looks at (a line-of-sight probe), with names for objects learned from the vision role.
- Decorators and events (phase 3): movement_state, footing, interior_name, weapon_in_hand, is_armed,
  player_aiming_at, vehicle_class, vehicle_passengers, companions_of, is_with, siren_near,
  player_looking_at, radio_station; events weapon_drawn/holstered, entered/left_vehicle, started_running,
  fell, went_swimming, siren_passing, walked_inside/outside, ran_red_light, with default triggers.
- Audio (phase 4): a real game line (hi, a curse, a gasp) covers the wait when the reply uses a clone of
  their game voice; passengers know the radio station.
- The game's own UI (phase 5, route A): a TALK world prompt on the person you face; the F3 menu in the
  game's list menu (off by default); map blips for contacts and meetings (experimental, off by default).

## 1.15.2

- The ped model is the truth everywhere: age stays in the model's band (young 18-29, middle-aged 30-54,
  older 55-82) for quick bios, full bios, dates of birth, names and voices; the job guessed before any bio
  comes from the model's style and wealth (a tourist model is "tourist on vacation", not a line cook); every
  bio and naming prompt gets the model's facts and is told they outrank everything else.
- Kerosene isn't needed: the ped model name list is built into ViceNet.exe, place names ship with ViceNet,
  and the installer no longer looks for Kerosene. ViceNet runs on VISE alone.

## 1.15.1

- Homes make sense: houses only on residential streets (never a business's address), apartments, motels
  for the broke. Tourist peds are visitors on purpose: they're staying at a hotel that fits their money and
  their bio gives a hometown out of state or abroad (a snowbird or the odd tourist may rent a condo).
- Quick bios get the model's wealth band spelled out, so jobs fit (middle class isn't a line cook), and a
  nearby business isn't made their workplace unless the game says they work there.
- Designed voices: each person's speech style becomes an Inworld / ElevenLabs voice design. Similar styles
  (same sex, similar age, same accent, shared words) share a voice on a score; anyone who doesn't fit gets a
  new one. Voices & Cloning > Designed voices; settings for the fit needed and an hourly cap.

## 1.15.0

- Built on VISE (letilav0/VISE, C ABI 1.1): ViceNet.asi is a VISE plugin in bin\plugins. Natives go through
  the host's invoke_native; a native that faults is switched off and remembered. ViceNet.exe draws the text
  box, subtitles and name tags in its own click-through overlay window (VISE has no drawing for plugins).
- Runtime data from gta6-runtime-hashes (game build 1.0.2.1): street names, vehicle names and classes,
  districts, 1,259 shops and places. NPCs know the cars around them, the one they're in, places nearby.
- DriveUsThere: a passenger in your car takes the wheel and drives you both to where they're going.
- Handing over a gun removes it from your loadout (weapon GUID); NPCs get it in ViceNet's inventory.
- NPCs don't know your name until they hear it or have your number. Texting someone next to you: they
  answer out loud. Meeting at your spot: no waypoint; the old waypoint is cleared before a new one.
- Quick bios: the Meta role sketches each person from the game's data; full bios build on it.
- Dashboard reworked with the unslop skill (by Damir Sokolovsky, @heydamir, CC BY 4.0): graphite neutrals,
  one Vice pink accent, no gradients, glows, emoji or uppercase labels.

## 1.14.0
- **Meetings set a map waypoint.** When an NPC agrees to meet you (by text, or in person with the new MeetPlayer action), the in-game waypoint is set to the place (Settings: `meeting_waypoint`). They head there; a despawned persistent NPC shows up when you arrive.
- **Respawned NPCs aren't invisible.** "Bring here" first takes over an ambient ped of the same model nearby (made by the game itself, so dressed and visible); only if there's none is a new ped spawned, now forced visible and fully opaque.
- **Ped type.** GTA VI has no GET_PED_TYPE; the type is in the model name (`a_m_m_aa_corporate_formal_mixed_high_00`: ambient, male, middle-aged, corporate, formal, high wealth). ViceNet asks the game for the 64-bit key of each known model name (public GTA VI name list, plus Kerosene's peds.txt if present), checks the hash against the protagonist's known key, and saves model name, ped type and population type per NPC.
- **Voice id is stable.** The game's "voice" value changes on every read in this build (it isn't an id), so each NPC's voice id is now ViceNet's own, from their UUID. Recordings and clones belong to that person. Old recordings under the changing ids stay on the Voices page but no longer match anyone.
- **Date of birth and home address with the bio.** Picked from real places in the game's place data (apartments, condos, streets, motels, trailer parks, cabins), to fit wealth (model, cash, job, items), district and type of ped, or homeless. Each one has a map position and an "Add Destination" button that sets the in-game waypoint.
- **NPC page bio.** SkyrimNet-style colour-coded bio blocks on the NPC's page: edit them, write one yourself, or (re)generate with AI. The bio is still written once on its own; `POST /api/v1/actors/{id}/bio/regenerate` rewrites it (the home stays unless `new_address`).
- **Every NPC has a UUID** and their own dashboard URL: `/#npc/<uuid>`.
- **Typing is reliable.** Capturing the keyboard now starts the moment the text box key goes down, instead of a round trip later (the first letters used to get lost). Letters the plugin can't translate fall back to plain letters, digits and space.

## 1.13.0
- **World events.** A catalogue of street events NPCs react to: your crashes (hard stop, big crash/rollover/wrecked engine, hitting someone, your car on fire), other drivers' crashes, bikers coming off, people hit by cars, burnouts, horns, cars on fire, rollovers, speeding. Serious ones get direct narration and the passenger in your car reacts. Each one can be switched off (Settings → World events).
- **Standing close isn't a provocation.** Ambient people within ~3 m of you (unarmed, not aiming) no longer turn hostile from the game's own "in my space" reaction; hostility comes from what they decide in the conversation. Settings → World events.
- **Who's being addressed, for NPCs too.** When an NPC speaks, the person they address (or face) answers; otherwise only named people or your companions may chime in: no more random bystanders replying.
- **Game Master follower check-in.** Every 30 s (10–60 s on Settings → Game Master) the Game Master decides whether your followers/bodyguards talk to each other, to you, or not at all. The Game Master can be switched off entirely.
- **Texting.** NPCs know where they are relative to you (distance, direction), call it out when you text from right next to them (or play along if you're hiding), can answer in person when close, and text replies carry their game actions (a follower can be told by text to do something).
- **NPC vs NPC fights.** AttackPerson makes the attack stick and the target fights back; brawls (fists only) and combat styles.
- **Plugin Hub** (all off by default, each with its own settings page): Agency (companions bring things up on their own), Intel (fetch someone, deliver a message, meet somewhere; a Director with small stories), Sever (debts, tabs, extortion paid over BuckMe; brawls; follower rapport/trust/loyalty; optional fatigue).
- **Voices clone automatically.** With Inworld/ElevenLabs and cloning on, every game voice with enough recorded speech is cloned in the background (Inworld from 3 s). The Voices page shows sampling progress / cloning; "Clone now" only appears after a failed clone.
- **Voice id doesn't flicker.** The game's voice value for a ped jumps between reads; the first one sticks unless a different one holds for 30 s.
- **No more "(says something (game line))".** Game lines that couldn't be written down aren't shown anywhere (log file only). Conversation-package +/− notices are off in the Live Feed by default.
- **Overhead text fades by distance from the player** (not the camera).
- **AI voices pan with the camera.** The camera direction now comes from where the camera looks at the player, so voices move as you turn the camera.

## 1.12.0

- **No more "(says something)" lines in the context.** A game line whose words couldn't be written down no longer
  goes into the conversation log, NPC histories or any prompt (only the Live Feed notes it). More lines get
  written down: also when two NPCs overlap, only for speakers within Nearby, at most 3 at once. If game lines
  can't be written down at all, ViceNet says why once (in game and in Settings → Game audio: usually no
  speech-to-text provider, or local Whisper not running).
- **AI voices follow the game's own loudness curve.** ViceNet measures how loud the game plays NPC dialogue at each
  distance (from the game lines it hears) and fits a curve; AI lines are levelled to the game's level at 1 m and
  lose exactly what a game line loses at their distance, fading out past Nearby. Until 8 lines are measured it
  uses RAGE-like inverse-distance rolloff (-23 dBFS at 1 m). Settings → Game audio shows the curve.
- **Overhead text fades with distance** (solid up to 3 m, then down to the opacity set in Settings → Subtitles at the
  max overhead distance), every frame in ViceNet.asi.

## 1.11.0

- **Sneaking is detected now.** The native ViceNet used for "crouched" was a different function in GTA VI
  (found by checking every native ViceNet calls against openrage's GTA VI native database); stealth uses the real
  IS_PED_DUCKING.
- **Facial clips use hashes** (GTA VI's anim natives take name hashes, not strings).
- docs/GAME_FILES.md: what openrage's name lists add (script event names, the native audit).

## 1.10.0

- **NPCs' own recorded lines** (Settings → Voices: tone and faces). GTA VI makes no speech on the fly: every NPC
  line is a recording with its lip sync baked in, chosen by a speech context. ViceNet can now have an NPC say a
  real recorded line of theirs instead of TTS: Short (greetings, thanks, goodbyes, yes/no, insults, fear) or All
  (the closest recorded line for every line; the words then differ from the AI's). The real words are written down
  from the game's audio and shown as the subtitle. Off by default.

## 1.9.0

- **Mouths move like the game's.** While an AI line plays, the NPC silently "says" their own chatter lines (voice
  volume 0): the game plays those recorded lines' visemes and facial animation, so mouth, jaw and face move for
  real under the AI voice. Settings → Voices: tone and faces → Lip sync from the game (on). These silent lines
  aren't logged or recorded as vanilla lines.
- **GTA VI's own data.** ViceNet read the game's relationship groups, ambient conversation topics and speech event
  types out of `common.rpf` (plain zlib payloads; see docs/GAME_FILES.md):
  - all 64 groups are recognised: a ped's group now says if they're staff (REL_SERVICE), a tourist, old/new money,
    a Vice City local, a redneck, homeless, a tweaker, a bouncer, construction, boat people, or in one of the
    game's 15 named gangs. Bios, speech style, World Knowledge (12 new group entries) and workplace hints use it;
    REL_PLAYER_COP counts as police;
  - vanilla lines are labelled with the game's own conversation topics and speech rule sets (425 more labels).

## 1.8.0

- **Only NPCs nearby talk.** A new Nearby radius (Settings → Nearby, a slider; also in game: F3 → Settings) sets
  how close an NPC must be to make AI lines (replies, reactions, Game Master scenes) and to be heard. Default
  16 m, about a street and its sidewalks. Further away: no API call, and a line whose speaker walked off is not
  played.
- **Faster first replies.** A line never waits for voice sampling or a first voice clone any more (both happen in
  the background; the cloned voice is used from a later line on). The person you face close up answers without a
  decision call (unless you name someone else or address them by role, like "officer"). If the NPC is busy in a
  Game Master scene or a reaction, your line still gets answered after 1.5 s instead of being dropped after 10 s.
- **Bring them here** works from the dashboard while the game is in the background: it happens as soon as you're
  back in the game (the game doesn't run while alt-tabbed). It checks that the entity is still the same person
  (a despawned NPC's handle can be reused by another ped), spawns closer, and spawns again if the game drops the ped.

## 1.7.0

- **Overhead subtitles.** An NPC who is on screen and close gets their AI line above their head, following them
  as they move (ViceNet.asi places it every frame); everyone else's line goes to the bottom. Settings →
  Subtitles: overhead or all at the bottom, height above the NPC, text size, max distance, and whether the
  game's own (written-down) lines show overhead too.
- **Emotes that are wrong get fixed.**
  - Emotes → Corrections: rename any emote or mark it wrong (never played).
  - Vision check (on): when an emote plays on an NPC on screen, the vision role looks a moment later and corrects
    the name if they aren't doing what it says.
  - The game itself: every ambient ped's scenario is reported, and whether they're on their phone at the time.
    A scenario the game shows in use with a phone becomes the phone emote (and the player's phone animation,
    if you turn it on).
- **Story conversations.** While the game plays a scripted conversation, AI voices, triggers and the Game Master
  wait, and story characters in it aren't picked as the one you talk to.
- `docs/GAME_FILES.md`: what the game files and natives tell us about dialogue, events and UI.

## 1.6.0

- **Stealth.** While you sneak (crouched), an NPC only knows you're there once the game has you in their sight
  (facing you with a clear line of sight) or they fight you. Until then their prompts give no name, look, gear or
  items for you in replies, action choices and thoughts, and what you do to them arrives without your name. What
  they saw before you hid, they remember.
  - Speak while hidden: NPCs in earshot who haven't spotted you hear your exact words from someone out of sight and
    can answer (the one you aim at or name, else the nearest). If someone who can see you (a follower) heard it,
    they answer and the others only react. Start a line with `*whisper*` or `/w` to whisper: the unaware hear only a
    whisper, and it carries a few metres.
  - NPCs who heard you speak in the last few game days recognise your voice (Settings → Stealth).
  - Speaking makes noise (off by default): unaware NPCs near the voice turn to it and may come looking.
- **Fight sides.** The prompt names who the NPC is fighting, who fights beside them and who turned on them.
- **Mouths follow the audio.** With Inworld or ElevenLabs, the engine's word timing (and Inworld's mouth shapes when
  sent) drives the mouth instead of a guess from the text. Settings → Voices: tone and faces → Visemes from TTS
  (on). Other engines still follow the text.
- **Speech turns.** Triggers, narration, reactions and NPC-to-NPC replies are now requests to speak: at most one line
  playing and one being prepared, ranked P0 player · P1 directed · P2 trigger · P3 reaction · P4 continuation, with
  merging, expiry and a cap (Settings → Conversations). API: `/dialogue/purge`, `/dialogue/turns`; templates get
  `speech_turn` and `submodules/merged_events`.
- **Decisions.** Jev (the Decisions role) chooses who you address, who speaks next and NPC moods; if a decision
  request fails, the chat-based Meta role decides instead. When it's unclear who you address, the one you look at
  answers, else the nearest. Continue the scene from F3 → Continue or a key you set (none by default).
- **Speaker selector strictness:** Chatty / Balanced (default) / Strict, and in running exchanges bystanders join only
  when named, spoken to or their interjection text matches.
- **Memory embedding model** picker on the Memory page: ViceNet offline, Granite Embedding 278M Multilingual, BGE-M3,
  nomic-embed-text (all via Ollama) or OpenAI. Save Changes downloads, checks, then re-embeds every memory in the
  background with progress; on failure the previous model stays and the page says why. Existing installs aren't switched.
- **Speech-to-text name hints** (nearby names sent so Whisper spells them): off by default for local Whisper (it
  could turn a line into "3."), on for external services. Toggles on the Whisper page.
- **Bulk voice cloning** (Voices → Inworld/ElevenLabs → Clone all ready voices): only from the dashboard on this PC.
- **Phone:** F2 no longer plays the phone animation (it brought up the game's own phone, which stays blank). The
  "ViceNet Messages: F2" card on the right stays. Settings → Game audio → Phone animation on F2 brings it back.

## 1.5.0

- **Vanilla lines are heard again and written down.** The game's own NPC lines play normally; by default only
  persistent NPCs (who speak with their AI voice) are muted. Settings → Game audio → "Mute the game's own lines of":
  persistent NPCs / NPCs you've talked to / everyone / nobody (also in game: F3 → Settings).
- **What vanilla lines actually say.** Each game line is cut from the game's audio and run through speech-to-text, so
  the logs show the real words ("Watch it, pendejo!") instead of "(says something)". Nearby NPCs hear it as an event and
  can answer or comment. Needs a speech-to-text provider; "Write down what game lines say" switches it off.
- **NPCs act on their own again.** Besides NPC-to-NPC chats, the Game Master now lets someone nearby react to game
  lines and events by themselves (chance and minimum gap in Settings → Game Master). The story-character check no
  longer blocks the Game Master whenever a story character is around.
- **Talking to who you face.** Turn from the person you were dealing with to someone else and speak: the one you
  now face answers (unless you name someone else). The decision prompt knows this too.
- **Tone on every line.** The AI tags each line (annoyed, bored, suspicious, scared, flirty…) and the tone changes the
  delivery: ElevenLabs voice settings (or v3 audio tags), Inworld emotion markup and speaking rate, OpenAI
  gpt-4o-mini-tts instructions, Windows voice rate/pitch, Piper speed. Lines without a tone use the default tone
  (neutral = flat and unimpressed, not cheerful).
- **Speech style everywhere.** Each NPC's speech style is in every prompt and must be written as they sound
  (Spanglish in Little Cuba, kreyòl/patois in La Perle, AAVE, Southern drawl…), with a first guess from district and
  group before a bio exists. Game Master conversations follow it too.
- **Bios from place and job.** Profiles use where the NPC stands (district lore, nearby places, the vision scene)
  and a workplace hint (staff behind a counter work there).
- **World Knowledge overhaul.** About 60 built-in entries: Leonida, every Vice City district, small towns, prices,
  relationship groups (COP, gangs, dealers, security, medics…) and occupations (clerks, bartenders, hotel staff,
  mechanics…). New filters (groups, occupations, places, priority), plus NPCs know the named places around them.
  Its own dashboard page: search, categories, duplicate, import/export, restore defaults, "which entries apply" test.
- **Things around here.** Omnisight now also lists 20+ objects, goods and readable prices around you (kept per spot)
  and NPCs there know them.
- **Faces.** While an AI line plays, ViceNet plays a mood face for the tone and the talking clip (GTA V clip names;
  best effort: GTA VI's names aren't known, a wrong one does nothing).
- **Audio.** AI voices are levelled to the measured loudness of the game's own dialogue (quieter than before);
  indoors the voice pans and fades more clearly with where the NPC stands.
- **Look.** Notices, subtitles, the name tag, the phone card and the menu use the game's HUD look: dark navy
  bordered help box, rounded dark feed cards, white shadowed text, the HUD's teal accent. "Is thinking" is gone.
- **Phone.** F2 plays a phone animation for the player (on foot).
- **Followers.** Staff and other scenario peds now drop what they're doing to follow; if a story scene blocks an
  action, a notice says so instead of nothing happening.
- **Prompt and trigger editors** colour Jinja, Markdown and YAML.

## 1.4.5

- **Typing:** Shift, Caps Lock and AltGr now work in the text box and the phone (capitals, ! ? and the rest): the
  modifier keys are tracked from the keyboard events themselves, since the game hides them from the usual calls.
- **Replies first:** an NPC's reply is formed before its character profile is written; profiles run in the
  background, two at a time, and wait while anyone is answering.
- **Who can hear you:** inside a building only people in the same building (plus your followers and bodyguards);
  outside, nobody who's inside a building.
- **Prompts:** gritty and short. Replies match what was said ("hi" gets a few words), strangers give little, no life
  stories; adult content: swearing, crude humour, innuendo, crime and drug talk are part of the game (no slurs).
  Each game voice's own vanilla lines are transcribed as they're recorded (voices\game\<VOICE>\lines.txt) and
  every NPC with that voice gets them as examples of how they talk. Character profiles are rougher too.
- **AI voices in the game's sound:** band-limited, compressed and levelled like GTA's dialogue, with a small room
  indoors and faint reflections outside (Settings > Game audio > Make AI voices sound like the game).
- **Voices page:** tabs: Game voices (pools, try a voice, game voices seen), ElevenLabs and Inworld (key, model,
  cloning, Save and Save & test, the harvester, searchable reference voices with Clone now).
- **Harvester:** on by default; its switch shows the real setting.
- **"ViceNet is connecting":** only after 8 s without a connection (a short reconnect keeps your keys and says
  nothing), never in the first 15 s. Every lost connection is logged with its reason in ViceHook.log, and a slow
  ViceNet frame (over 120 ms) is logged with what took the time, to track down the remaining hitches.

## 1.4.4

- **Voice recordings from the game only:** the harvester used to record everything the PC played (a YouTube video in
  the background ended up in NPC voice samples). It now uses WASAPI process loopback on the game's process (and its
  child processes): other programs and ViceNet's own AI voices are never recorded. Needs Windows 10 version 2004 or
  newer; on older Windows it records nothing and says so (Voices page), rather than falling back to all PC audio.
  Samples recorded before 1.4.4 may contain other audio: delete them on the Voices page (and Clone now).

## 1.4.3

- **API keys kept for good:** the settings copy every part of ViceNet reads was shallow, so when the session log
  hid the keys in *its* copy ("••••abcd"), it hid them in the real settings too, and the next save wrote them to
  config.json that way. Keys looked saved but were gone, and the services answered HTTP 401. Settings copies are
  now deep, a masked key is never written, config.json is saved even when Windows won't replace it (written in
  place) and a config.json.bak is kept. Keys damaged by the old bug can't be recovered: the dashboard's To do list
  names them once; paste them again and they stay. Everything on the dashboard now saves as you change it.
- **Test buttons:** the provider Test waited for the game (AI calls are held while the game is paused or in the
  background, and the dashboard is in the background). Tests now always run. The Decisions API provider gets a
  decision test; every dashboard request gives up with a message instead of spinning forever.

## 1.4.2

- **Stuck after unpausing:** ViceNet.asi wrote to the pipe with blocking writes on the game's script thread. If
  ViceNet.exe stopped reading (one of its handlers waiting, e.g. an AI call held while paused), the pipe filled and
  the game froze. Now: the pipe is non-blocking on the game side (lines queue, and are dropped if ViceNet.exe falls
  far behind); ViceNet.exe reads the pipe on its own and hands lines to a separate worker (a slow handler is logged
  with every goroutine's stack); a backlog is worked off over several frames; AI calls held during a pause go out
  spread over a few seconds after you resume, and ones older than two minutes are dropped; nothing that moves or
  spawns people is sent while paused. Also fixed: overlapping copies in the pipe buffers.
- **Inworld voice clones:** every game voice (shared by all NPCs who have it) is cloned once with Inworld's Instant
  Voice Clone (POST /voices/v1/voices:clone) and its voiceId is used for every line in that voice. A voice ViceNet
  already cloned (found by name in your workspace) is reused instead of cloned again. A failed clone is retried after
  10 minutes; a read-only key gets a clear message (cloning needs Write access to voices). Voices page: Clone now.
- **Getting the recordings:** NPCs nearby whose game voice has no recording yet are left unmuted, so the lines they
  say anyway are recorded (on top of the voice sampling lines). Once a voice has 5 s, it's cloned and muted again.

## 1.4.1

- **Story-mode safety:** story characters (they have a persistent-character record) and peds owned by a mission
  script (mission entities ViceNet didn't make) are never muted, tasked, given packages, voice-sampled, moved or made
  persistent. ViceNet.asi refuses those commands itself and the companion doesn't send them. You can still talk to
  them. The Game Master stays out of scenes with story characters nearby.
- **People in cars:** an NPC in a car with the windows up (window intact at their seat; bikes count as open) is
  tagged IN A CAR, WINDOWS UP, goes last, and is only chosen if you look at them or say their name.
- **Keys:** F4 is the game's, so F3 alone opens the text box. Every key (text box, phone, push-to-talk, an optional
  extra text-box key) can be changed on the dashboard (Settings > Keys) or in game (F3, arrows, Settings).
  While ViceNet.exe isn't connected yet, F3 shows a short corner message instead of a box over the text box.
- **HTTP 401:** keys are cleaned of what gets pasted around them (spaces, line breaks, quotes, "Bearer"). A 401/403
  now says which service refused which key and where to fix it.
- **The game's phone:** while it's out, a small card at the right shows ViceNet Messages (F2) and your unread texts.
  GTA VI's phone, its notification feed and the ped name in the interaction prompt can't be changed by mods yet:
  no native for them is known in build 1.0.2.1 (the gta6-modding-sdk native list has none either).

## 1.4.0

- **Game-style notices:** GTA VI has no script natives for its help box or phone feed, so ViceNet draws look-alikes
  with ViceHook's overlay: the help box at the top left (someone attacks you, a contact shares their number, a
  meeting is planned, an NPC arrives...) and phone notifications with the contact's round picture and an app badge:
  "Kenton / Bucked You $1,000" when an NPC sends you money, and new texts while your phone is closed.
  Pictures come from the persistent NPC's portrait (ViceHook's createTexture / drawImage; older ViceHook: no pictures).
- **ViceNet phone (F2):** a Messages app drawn by ViceNet (the game's own phone can't be extended). Your contacts
  (persistent NPCs who gave you their number), unread counts, and a text box. NPCs answer in their own voice and
  can use phone actions: MeetPlayer (they walk or drive there; if despawned, they respawn there under their ViceNet
  ID when you get close), BuckPlayer, CancelMeeting.
- **Game Master texts:** every N minutes at most (default 15) while you play, the Game Master looks at your contacts
  and what they remember and may have one of them text you, possibly with a place to meet. Also on the API:
  `/api/v1/phone/...` (contacts, threads, npc-text, player-text, gamemaster, meetings). Dashboard: Phone & Texts.

## 1.3.4

- **Real NPC voices (voice sampling):** until now nothing recorded NPC voices unless you turned on the harvester
  *and* unmuted vanilla speech, so Inworld/ElevenLabs had nothing to clone and used stock voices. Now, when an
  NPC whose game voice isn't recorded yet is within 8 m and you look at it or talk to it, ViceNet.asi has it say
  a few of its own vanilla lines (GENERIC_HI, GENERIC_HOWS_IT_GOING, CHAT_STATE...), unmuted for that NPC
  only. They're recorded from the PC's audio output, levelled, and once a game voice has 5 s it is cloned. Every
  NPC with that game voice then speaks with it, accent included. GTA VI's own voice files can't be read (they
  are in encrypted archives with no public tools), so recording live is the only way. You hear those lines.
- **Piper:** a free local neural TTS engine. One click installs piper.exe and a starter set of voices (4 US voices
  plus L2-ARCTIC with Spanish, Arabic, Mandarin, Hindi, Korean and Vietnamese accents, used for NPCs whose look
  says where they're from). More voices can be downloaded by name.

## 1.3.3 fixes

- **No AI while you're not playing:** ViceNet.asi reports the game timer (it stops in the pause menu) and whether
  the game window has focus. While the game is paused, alt-tabbed or closed, every AI call (LLM, decisions,
  voices, cloning, speech-to-text, remote embeddings) waits, and starts again when you're back. AI voices pause
  mid-line and resume. Dashboard tests (Test buttons, test voice, Generate bio) still work.
- **In-game UI at the bottom:** F3 or F4 opens the text box at the bottom of the screen first. The arrow keys open
  the menu right above it: talk to someone specific, start an NPC conversation, every setting, and the
  instructions beside them. Backspace goes back, Esc closes. The "waiting for ViceNet.exe" note is at the bottom too.

## 1.3.2 fixes

- **Voices:** the Text-to-speech box on LLM Roles & Providers has its own Save button. Picking Inworld or ElevenLabs
  fills in the provider and its model, and shows that service's key field. Type any model id; Inworld defaults to
  `inworld-tts-2-flash`. "Save & play a test line" checks it works.
- **Name tag:** the NPC's ViceNet name now covers the game's own STRANGER label at the bottom right
  ("MATEO QUINTERO, STRANGER"). It moves with `name_tag_x` / `name_tag_y` in config.json.
- **Positional voices:** while an NPC speaks, ViceNet.asi sends its position and the camera 25 times a second.
  The voice pans as they or the camera move. It gets quieter and duller with distance, like the game's own voices,
  and goes silent past the hearing radius.

## 1.3.1 fixes

- **Black screen in game:** ViceNet no longer reads cash with `GET_PED_MONEY` (it crashed in game build 1.0.2.1 and
  left the game black). Nothing touches peds until the world has loaded (player ped, no loading screen, screen faded
  in, a few seconds of warm-up). Out-parameters are 64-bit aligned. The companion reads `ViceHook.log`; any native
  that crashes is switched off for good (`NATOFF`, `config.json` → `disabled_natives`, Settings → Game safety).
  BuckMe money is a ViceNet ledger only.
- **Whisper install:** newer whisper.cpp releases don't always ship the Windows zip. The installer now picks the newest
  release that has one and falls back to v1.8.2.
- **Dashboard:** a To do list on the home page with quick buttons (paste a key, install Whisper); the Events page
  error is fixed; a temperature slider for each model; "i" help icons everywhere; "← Back" buttons; API Keys grouped
  into LLM, Decisions, Text-to-speech and Speech-to-text.

