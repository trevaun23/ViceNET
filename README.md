![ViceNet](assets/cover.png)

<div align="center">

# ViceNet

**Give the people of Leonida a life of their own.**

AI-powered NPC conversations, persistent relationships, companions, missions, businesses and a living world for GTA VI story mode.

[![Latest release](https://img.shields.io/github/v/release/trevaun23/ViceNET?style=for-the-badge&label=Version&color=0078D4)](https://github.com/trevaun23/ViceNET/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/trevaun23/ViceNET/total?style=for-the-badge&label=Downloads&color=brightgreen)](https://github.com/trevaun23/ViceNET/releases)
[![Community](https://img.shields.io/badge/Fluxer-Join%20Community-8557D3?style=for-the-badge)](https://fluxer.gg/49hlHnbi)

<a href="https://aviary.at/open/?mod=vicenet"><img src="https://aviary.at/img/install-badge.svg" alt="Install with aVIary" height="36"></a>

**[Download ViceNet](https://github.com/trevaun23/ViceNET/releases/latest) · [Setup](#quick-start) · [Gameplay guide](#gameplay-features) · [Dashboard guide](#where-to-find-everything) · [API](docs/API.md) · [Changelog](CHANGELOG.md)**

</div>

---

## What is ViceNet?

This guide reflects the **2.5.16** codebase. The latest downloadable build is shown by the release badge above.

ViceNet turns ordinary NPCs into characters you can get to know, work with and build a history with. Walk up to almost anyone, type or speak naturally, and they respond in a fitting voice. Their personality, surroundings, relationships and experiences influence what they say and what they actually do in the game.

Make a friend at the beach. Text them to pick you up later. Hire an employee, buy a business from its owner, manage a property portfolio, arrange meetings at your headquarters or take on a mission from a contact. Those interactions carry forward between sessions through persistent characters, memories, relationships and world records.

ViceNet is also an extensible **AI gameplay framework**. Other mods can register actions, events, triggers and NPC packages, or use the local HTTP API.

> [!IMPORTANT]
> ViceNet is an unofficial, experimental **story-mode mod**, not an online mod. Gameplay features depend on the game build, VISE, installed plugins, AI providers and native game capabilities.

<details>
<summary><b>Watch the gameplay showcase</b></summary>

[![ViceNet gameplay showcase](https://img.youtube.com/vi/fKSPGksc2Ko/maxresdefault.jpg)](https://youtu.be/fKSPGksc2Ko)

[Watch on YouTube](https://youtu.be/fKSPGksc2Ko)

</details>

## Contents

- [Quick start](#quick-start)
- [Controls](#controls)
- [Gameplay features](#gameplay-features)
  - [Conversations, memories & personality](#conversations-memories--personality)
  - [Companions, activities & movement](#companions-activities--movement)
  - [Vehicles, rides & directions](#vehicles-rides--directions)
  - [Phone, contacts & visits](#phone-contacts--visits)
  - [Missions & hangouts](#missions--hangouts)
  - [Relationships & Vice Hearts](#relationships--vice-hearts)
  - [World Registry & real estate](#world-registry--real-estate)
  - [Business ownership & employees](#business-ownership--employees)
  - [Outfits, items & money](#outfits-items--money)
  - [World activity, events & integrations](#world-activity-events--integrations)
- [Where to find everything](#where-to-find-everything)
- [AI models & voices](#ai-models--voices)
- [Save chains, updates & privacy](#save-chains-updates--privacy)
- [Troubleshooting](#troubleshooting)
- [For mod developers](#for-mod-developers)
- [Credits & licence](#credits--licence)

## Quick start

### Requirements

| Requirement | Details |
| --- | --- |
| GTA VI story mode | Supported game build: **1.0.2.1**. |
| VIctory-based build + VISE | VISE **0.3.2+** for the Game UI bridge; native phone/settings support requires a compatible newer VISE version (0.4.0+). |
| Windows 10/11 (64-bit) | ViceNet runs alongside the game. |
| Language model (LLM) | OpenRouter is the easiest starting point. Other hosted or compatible local providers work too. |
| Optional: voice engine | Cloud TTS or free local TTS. Without it, NPCs use subtitles. |
| Optional: microphone | For push-to-talk using Whisper. |
| Borderless/windowed mode | Required when using ViceNet's external overlay. |

### Install in five steps

1. Download the ZIP from [**Releases**](https://github.com/trevaun23/ViceNET/releases/latest), or use [aVIary](https://aviary.at/open/?mod=vicenet).
2. **Close the game**, extract the ZIP and run `install.bat`. If the installer cannot detect your build, drag the game/build folder onto its window or enter the path.
3. Start GTA VI the way you normally do.
4. Open **[http://localhost:8080](http://localhost:8080)** and complete the Setup Wizard. Choose your language model, API key, voices and microphone options.
5. Walk up to an NPC, press **F3**, and say something. Alternatively, hold **N** to speak and release to send.

> [!TIP]
> For the simplest first session, use OpenRouter for dialogue, enable subtitles and choose either a configured cloud voice engine or a free local one. You can change providers later without restarting your playthrough. If port 8080 is occupied, open the F3 menu to find the actual dashboard address.

<details>
<summary>Manual installation and updating</summary>

Find `vise_core.dll` in your game/build folder. The `plugins` directory next to it is the target, whether it is in the build root, `bin`, a fork directory, or a custom location in `vise.ini`.

Copy the contents of the release archive's `bin\plugins\` into that directory:

```text
<plugins folder>/
  ViceNet.asi
  ViceNet/
    ViceNet.exe
    prompts/
    actions/
    triggers/
    ...
```

For updates, close the game and run the new installer again. The installer retains configuration, API keys, save chains and voices. Back up your save chain before any major update. To remove ViceNet, use **System → Uninstall** in the dashboard.

</details>

### First conversation

Start with a simple greeting, then ask about the person's day, job or name. If the conversation goes well, ask for their phone number. You can then contact them again, meet them later or invite them to join you.

NPCs are **not command-line tools**. Your words are interpreted in context, and an action only happens if the NPC agrees or it is appropriate, the action is enabled and the game supports it.

## Controls

| Default control | Function |
| --- | --- |
| `F3` | Open the conversation textbox; type and press Enter to send. |
| Arrow keys: `Down`, then `Left` / `Right` | Select the intended listener from people nearby. **Auto** selects based on conversational context. |
| `Up` | Open the ViceNet menu from the textbox. |
| `Backspace` / `Esc` | Go back / close the menu or textbox. |
| Hold `N` | Push-to-talk. Release the key to submit your speech. |
| In-game Companion / Interact menu | Context-sensitive interactions with nearby NPCs when enabled and supported. |
| ViceNet app on the in-game phone | Text contacts, respond to mission offers, manage group chats and arrange meetings. |
| `Enter` / `Esc` in the phone | Open or send / go back. Use `@` to address someone in a group chat. |

Every key can be rebound under **System → Settings → Keys** or in the Setup Wizard. Incompatible native UI functions may fall back to ViceNet's own overlay.

---

## Gameplay features

All examples below are ordinary sentences you can **type with F3 or speak with push-to-talk** unless labelled **Phone**. They are not fixed commands. Replace names, places and prices with the ones in your own save, and confirm any in-game forms before a transaction or employment change is final.

### Conversations, memories & personality

Every NPC can have a generated identity, occupation, speaking style, traits, mood and personal history. They react to the situation: where they are, nearby people and vehicles, the time of day, what they witnessed, their relationship with you and what they remember.

- Talk one-on-one or with a group. ViceNet determines who is being addressed, who can hear you and who should answer.
- NPCs can remember conversations and important events, develop opinions, use nicknames, write diaries and become persistent contacts.
- Persistent NPCs have schedules, homes, workplaces and relationships. You can encounter them again or bring them back through visits.
- The Game Master can initiate natural NPC-to-NPC conversations. Background activity, events and inner thoughts can be configured.
- Edit characters and their biographies, personality traits, memories and schedules if you want to build a particular roleplay world.

| What to say | What can happen |
| --- | --- |
| “Hey, what's your name? What do you do for work?” | Learn who the NPC is. |
| “How's work been going lately?” | Conversation grounded in their job and history. |
| “Do you remember when we went to the beach?” | Recall relevant shared memories, if recorded. |
| “Can I get your number? I'd like to keep in touch.” | An agreeable NPC becomes a persistent contact. |
| “Everyone, what do you think about this?” | Address the group rather than one person. |

**Find it:** **World → NPCs** (Identity, Character Bios, Memories & Thoughts, Traits, Usual day, Conversation, Texts and World) · **World → Memory** · **Monitor → Conversations**.

### Companions, activities & movement

![ViceNet companion system](assets/companions.png)

Invite people to travel with you, hang out, protect you or join your crew for a job. Companions follow on foot or in vehicles, can wait, use formations, ride along and defend their group depending on configuration. They retain their own memories and personalities, rather than becoming interchangeable followers.

NPCs can also approach someone, go to a nearby point of interest, sit down or perform a supported gesture or activity. Different actions require different situations and some animations/pathing are experimental.

| What to say | What can happen |
| --- | --- |
| “Come with me, let's spend the day together.” | Recruit a companion. |
| “Wait right here until I come back.” | Stay at the current spot. |
| “Wait in the car for me.” | Return to the last vehicle and wait. |
| “Come along, we're leaving.” | Resume following after waiting. |
| “Everyone, single file behind me.” | Set the group's formation. |
| “Spread out a little and keep close.” | Adjust formation and spacing. |
| “Relax, guys. We're good now, stand down.” | Companions stop fighting and resume following. |
| “Go over to that person and check on them.” | Approach a nearby person. |
| “Let's sit down for a minute.” | Use a compatible nearby seat or activity. |
| “Give me a hug.” | Perform a supported paired animation if appropriate. |
| “That's all for today. You can head home.” | Dismiss a companion back to their own life. |

**Find it:** **System → Settings** (search for companion, formation, bodyguard, combat or pathing) · **Framework → Actions** · **World → NPCs → Actions / Packages**. See [Pathing](docs/PATHING.md) for native navigation details.

### Vehicles, rides & directions

NPCs can drive their own vehicles, pick you up, take you somewhere, follow your vehicle or join you in a passenger seat. They can also drive your car or follow a destination you set, depending on the situation. Persistent vehicle information allows familiar characters to use their recorded vehicles where supported.

| What to say | What can happen |
| --- | --- |
| “Get in my car, you're coming with me.” | Companion enters as a passenger. |
| “Follow me in your own car.” | Companion escorts you using their own vehicle. |
| “Park here and let's walk.” | Return to following on foot. |
| “Can you give me a ride to Ocean Beach?” | NPC offers a ride to a recognised destination. |
| “Can you take the wheel? You drive.” | NPC drives your car when the driving task is available. |
| “Take me to my waypoint.” | Set a ride destination using your map marker. |
| “Come pick me up and take me to the beach.” **(Phone)** | A contact drives to you. |
| “Put Ocean Beach on my GPS.” **(Phone)** | Mark a recognised destination on the map. |

Use an exact recognised place name, or set a waypoint. Wait for the driver to arrive and enter their car; not every NPC or vehicle has a valid route or usable seat.

**Find it:** **World → Phone & Texts** · **World → World Registry → Vehicle profiles** · **Framework → Actions** · **System → Settings**.

### Phone, contacts & visits

The ViceNet phone connects you with persistent people even when they are not standing beside you. Chat privately or in groups, share numbers, request someone's location, arrange a visit, plan a pickup or organise a future meeting.

Contacts remember past encounters and can act on texts, so a visit or pickup is more than a simulated chat message. A friend may introduce you to another person. Group meetings depend on the participants agreeing to who is coming, where and when.

| What to say | What can happen |
| --- | --- |
| “Drop me a pin. Where are you right now?” **(Phone)** | Show the contact's location on your map. |
| “Can you come over to where I am now?” **(Phone)** | Arrange a visit. |
| “Meet me at the café at 5 PM.” **(Phone)** | Schedule a meeting for a game time. |
| “Bring one of your friends with you.” **(Phone)** | Ask a visiting contact to bring someone. |
| “Can you give me your friend's number?” | Obtain a contact another NPC is willing to share. |
| “Introduce me to one of your friends.” | Invite a friend over for an introduction. |
| “@Everyone, shall we all meet at the club tonight?” **(Group chat)** | Start planning a group meetup. |

**Find it:** In-game **ViceNet phone app** · **World → Phone & Texts** · **World → NPCs → Texts**.

### Missions & hangouts

The IntelEngine builds missions from the people you know, their circumstances, your reputation and your previous choices. Missions have actual objectives, locations, participants and outcomes, not just a line of dialogue. They may involve requests for help, business visits, transport, meetings and other jobs.

- Contact offers arrive by phone with **Accept**, **Deny** and **Deny (Silent)**. Accept starts the mission when appropriate; Deny declines the offer.
- Active missions track the current objective and can direct you to its location.
- Friends can propose hangouts such as food, drinks, a day at the beach or meeting friends. **Hangouts do not pay** and are intended for social roleplay.
- Offers take prior mission outcomes, familiarity, business ownership and staff into account. The pickup/delivery cap is configurable to keep mission types varied.
- Use the Mission maker and test tools to create or troubleshoot scenarios. World events can generate property-based business or tenant missions.

| What to say | What can happen |
| --- | --- |
| “Is there anything you need help with?” | An NPC may propose a context-appropriate favor. |
| “Sure, I'll help you with that.” | Accept an open face-to-face request. |
| “Let's grab something to eat. Pick a place.” | A friend proposes a hangout with a location and plan. |
| “Sounds good, let's do it.” | Accept a proposed outing. |
| “Can we do that later and bring your friend?” | Modify an open hangout plan. |
| “Remind me what I need to do next.” | Clarify the current objective and mark its location. |
| “Who's supposed to be here?” | Identify participants for the current objective. |
| “Can you call them again? They haven't arrived.” | Recover missing participants when the quest permits it. |

**Find it:** **World → Missions & Hangouts** (Active, Offers, Hangouts, Business visits, History, Mission maker, Offer a test mission, Objective types, Settings, Debugger) · **Framework → Plugin Hub → Intel Engine**.

### Relationships & Vice Hearts

With the optional Vice Hearts plugin enabled, NPCs can build friendships and romantic relationships that persist. Dating, exclusivity, moving in together, engagements, marriage, disagreements, separations and breakups are handled through conversation and tracked in the relationship system. NPC-to-NPC relationships can also exist in the world.

Character feelings, history and trust matter. A stranger does not automatically become a partner because you ask, and an NPC can decline.

| What to say | What can happen |
| --- | --- |
| “Would you like to go out for dinner with me?” | Propose a date. |
| “I really like you. Would you like to be together?” | Discuss or establish a relationship if mutual. |
| “I'd like us to be exclusive.” | Agree on exclusivity if both parties want it. |
| “Would you like to move in with me?” | Discuss sharing a home. |
| “I want to talk about what happened between us.” | Work through a relationship issue. |
| “I think we need some time apart.” | Discuss a separation or change in the relationship. |

**Find it:** **Framework → Plugin Hub → Vice Hearts** · **World → NPCs** for relevant personal records and history.

### World Registry & real estate

The World Registry maintains a persistent simulation of properties, businesses, owners, tenants, people, organisations, governments, politics, gangs, crews, territories and vehicle profiles. These facts influence NPC conversations and the kinds of events they can generate.

**Building ownership and business ownership are separate.** You can own the building without owning the shop inside it, acquire the business without its building, or own both. Properties can have different uses: a residence, private office, corporate headquarters, warehouse, investment property or entertainment venue.

- Acquire and sell property through supported dialogue, missions and ownership management.
- Receive daily rent from eligible tenants in owned buildings. Configure rent, inspect estimated valuation and acquisition history, and check what your properties earn.
- NPC tenants and staff recognise the landlord or owner where relevant. Property descriptions and designations influence conversations, customer activity and missions.
- Discover previously unregistered residences. Verify premises and correct property records in the dashboard.
- Since 2.5.0, alternate names and old IDs point to the same property. Conflicting records wait for your decision rather than silently changing ownership.

| What to say | What can happen |
| --- | --- |
| “Who owns this building?” | Learn who owns the property if known. |
| “Who owns the business operating here?” | Distinguish the business owner from the landlord. |
| “I'd like to buy this property. Is the owner available?” | Start an ownership discussion or acquisition opportunity. |
| “I'm interested in selling my building. Would you make an offer?” | Negotiate a sale with an eligible buyer. |
| “Meet me at my office at 3 PM and bring the property manager.” | Arrange a meeting at a recognised owned property. |
| “This is your new home, you can live here now.” | Update a companion's home to your current location. |

**Find it:** **World → World Registry → Properties** (search, filters, ownership, designations, duplicate review) · **World → Enterprises, Debt, Extortion → Ownership** (your portfolio, occupancy, valuation, rent and staff) · **World Registry → Events & history**.

Use the Registry's **Review duplicate properties** button for uncertain matches and unmatched employee workplaces.

### Business ownership & employees

Approach a worker, ask about the business and request a meeting with its manager or owner. Negotiate a purchase, then review the actual **Purchase / Cancel** popup. Confirming it updates ownership in ViceNet. A business and its building are identified separately.

Once a business is yours, create a workforce. Hiring, role changes, pay, dismissal and training have dedicated forms. Employees occupy workplace locations, carry out applicable work tasks, can serve customers, and may generate revenue based on their workplace and roles. Managers can report and release business earnings.

#### Example: buy a coffee shop and hire a manager

1. Ask a worker: **“Which business do you work for, and who owns it?”**
2. Ask: **“Can you call the owner over? I'd like to make an offer to buy the business.”**
3. When the owner or authorised manager arrives: **“I'm interested in buying this business. What's your asking price? Does the building come with it?”**
4. Review the purchase popup. Select **Purchase** to confirm the transaction, or **Cancel**.
5. Approach someone you want to employ: **“I want you to work for me as the manager of this coffee shop.”**
6. Complete the hiring form (role, workplace, pay, hours). The employee is assigned to that business.
7. Return later and ask your manager: **“How much have we made? I'd like to collect the earnings.”**

| Other things to say | What can happen |
| --- | --- |
| “I'd like you on security here.” | Open a hiring or role-change form. |
| “You're working the night shift from now on.” | Update an employee's job or schedule. |
| “I'm raising your pay to $300 per day.” | Open the wage-change form. |
| “I'm sending you for training.” | Open employee training. |
| “Fix your uniform and get back to work.” | Restore the assigned role outfit when available. |
| “Make this outfit the uniform for everyone in your role.” | Save the current look as the appropriate role uniform. |
| “You don't work for me anymore.” | Open dismissal confirmation. |

**Employee placement:** ViceNet records original workplace staff positions, floors and interiors, assigns available spots, and keeps interior-only employees within their premises. Large owned buildings may be recognised by their native interior. If automatic detection is insufficient, record entrances, boundaries, floors and stair connections yourself.

**Find it:** **World → Enterprises, Debt, Extortion**:

| Tab | Use it for |
| --- | --- |
| Employees | Staff assignments, duties, pay, training and dismissal. |
| Locations & ledger | Locations, stationing, interior/premises, daily activity and finances. |
| Ownership | Property and business portfolio, owners, purchases, rent and designations. |
| Roles | Role definitions and employee uniforms. |
| Work log | Track workplace activity. |
| Settings & actions | Configure the enterprise system, debt and associated actions. |

For a business's indoor staff, open **Locations & ledger → Interior and premises…**. Use automatic placement by default, record manual boundaries only when needed, and set the primary entrance for better placement priority. Some locations and actions remain subject to the game's accessible interiors.

> [!NOTE]
> These are ViceNet's simulated ownership and economy systems. In 2.5.2, the business purchase popup records the agreed price on the books; it does **not** deduct it from the player's native balance. Other transfers affect native money only where supported. Check confirmations and ledgers rather than assuming every transaction changes the original game's balance.

### Outfits, items & money

NPCs can use supported in-game animations to change outfits, put on clothing, restore their previous clothes, exchange certain items and interact with money. Role uniforms support appropriate male/female clothing rigs. The game catalogue determines which clothing pieces can actually be applied.

Money can be sent through BuckMe and tracked in ViceNet's ledger. The optional **Enterprises, Debt, Extortion** plugin enables loans, obligations, debt repayments and related encounters. Item transfers use ViceNet's inventory and, for applicable native handovers, supported game mechanics.

| What to say | What can happen |
| --- | --- |
| “Wear something formal and black for the meeting.” | Choose and apply a supported outfit. |
| “Put on a white shirt and black trousers.” | Find compatible catalogue clothing. |
| “Put your own clothes back on.” | Restore their previous outfit. |
| “Here, take my sunglasses.” | Offer an item from the player's inventory. |
| “Can you give me my bag back?” | Request the carried item if the NPC has it. |
| “Can you lend me $100? I'll pay you back.” | Request a loan when the debt plugin is enabled. |
| “Can you send me $50 on BuckMe?” | Request a transfer, if the NPC agrees and can afford it. |

Direct commands such as `/buck 50` and `/give sunglasses` are also available in the conversation textbox. Use the game's own handover and companion menus where appropriate. NPCs can respond to gifts differently depending on your relationship.

**Find it:** **World → NPCs → Outfit** · **Framework → Actions** · **World → Enterprises, Debt, Extortion → Roles / Settings & actions** · **Framework → Game Assets**.

### World activity, events & integrations

ViceNet reads the local game state and generates context-aware reactions to major events, such as crashes, fights, nearby gunfire, police activity, robberies and deaths. NPC behaviours, memories and dialogue can reflect what they witnessed. Environmental context includes nearby people, vehicles, places, weather and the time of day.

- **World Registry:** persistent organisations, public officials, governments, territories and relationships between people and groups provide context to conversations and events.
- **Intel Engine:** persistent visits, NPC-to-NPC activities, missions and world events.
- **Vice Hearts:** relationship progression and related events.
- **Enterprises, Debt, Extortion:** businesses, employees, property, finances and debt encounters.
- **Omnisight:** optional visual context from game screenshots, using your configured vision provider.
- **Actions & triggers:** configure the actions NPCs can perform and their reactions to specific events. Optional integrations depend on the installed mod and build.

**Find it:** **World → World Registry / World Knowledge / Omnisight** · **Framework → Plugin Hub / Actions / Triggers** · **Monitor → Event Bus / Live Feed**.

---

## Where to find everything

The local dashboard is ViceNet's control centre: **[http://localhost:8080](http://localhost:8080)**. If the address differs, look in the F3 menu.

| Sidebar section | Page | What you'll find |
| --- | --- | --- |
| Monitor | **Dashboard / Live Feed** | Connection status, nearby people, conversations, recent activity and save chain. |
| Monitor | **AI Requests** | AI prompts, replies, timings, token usage, errors and estimated costs. |
| Monitor | **Conversations / Event Bus / Short-lived Events** | Dialogue history and game events. |
| World | **NPCs** | Searchable character records; bios, traits, memories, outfits, voices, contacts, schedules and actions. |
| World | **Phone & Texts** | Contact list and phone threads. |
| World | **Missions & Hangouts** | Offers, active objectives, social outings, business visits, settings and testing. |
| World | **NPC Packages** | NPC behaviour packages. |
| World | **Memory / World Knowledge** | Memory management, recall and world information used by prompts. |
| World | **World Registry** | Properties, Organizations, Government, Politics, Gangs & Crews, Territories, People, Vehicle profiles, External providers, Events & history. |
| World | **Enterprises, Debt, Extortion** | Employees, roles, businesses, premises, income, property ownership and debt options. |
| World | **Omnisight** | Visual context and screenshot analysis. |
| Framework | **Actions / Triggers / Prompts** | Edit behaviour rules, event responses and AI prompt templates. |
| Framework | **Plugin Hub** | Enable and configure optional ViceNet gameplay plugins. |
| Framework | **Game Assets / Debug / Emote Searches / Game Scripts** | Browse game data and tools for advanced testing. |
| Framework | **ViceNet API** | API reference and request tester for integrations. |
| AI & Voice | **LLM Roles & Providers / API Keys** | Models, provider settings, TTS, model presets and credentials. |
| AI & Voice | **Universal Translator** | Optional speech-style/translation pass. |
| AI & Voice | **Voices & Cloning** | Game voice mapping, designed voices, cloning providers and voice references. |
| AI & Voice | **Whisper (speech-to-text)** | Local microphone recognition and diagnostics. |
| System | **Settings / Setup Wizard** | Controls, gameplay, audio/voice, world simulation, setup. |
| System | **Log / Uninstall** | Diagnostics and removal. |

### Useful settings to search for

- **Keys:** rebind conversation, microphone and secondary controls.
- **Companions, formation, bodyguard:** behaviour, spacing and combat.
- **Subtitles, nearby, stealth:** display and audibility of speech.
- **World Registry:** automatic residence discovery, native staff removal and owned-property security.
- **Memory, diaries, bios, Game Master:** NPC context, autonomous conversation and background generation.
- **Voice cloning, lip sync, game audio:** voice delivery and experimental animation.

Use **Missions & Hangouts → Settings** for invitation frequency, mission generation and the pickup/delivery limit. Use the plugin's own settings for optional gameplay systems instead of searching global Settings for every feature.

---

### System Prefixes (your own AI instructions)

Dashboard → **Prompts** → **System Prefixes**. Write standing instructions for the AI ("speak more casually", "never say Florida, say Leonida") and choose who and what they apply to:

- everyone, chosen people, groups or companions only;
- all dialogue and writing, or specific AI tasks.

You can also ban words or phrases (replace, ask again, or leave the sentence out), preview the effective system prompt for anyone, and import or export your list. The built-in presets come switched off. Full guide: `docs/SYSTEM_PREFIXES.md`.

---

## AI models & voices

### Choosing a language model

ViceNet requires an LLM to produce dialogue and interpret intent. OpenRouter is recommended for a first-time setup because a single API key can cover the different roles. Other supported options include OpenAI, DeepSeek, Groq, NVIDIA NIM, NanoGPT and OpenAI-compatible custom endpoints. The Decisions role can use a normal chat provider or a compatible structured Decisions API. Local servers such as LM Studio, Ollama, KoboldCpp and llama.cpp can be used instead.

**AI & Voice → LLM Roles & Providers** lets advanced users select different models, limits and timeouts per role.

| LLM role | Function |
| --- | --- |
| default | NPC dialogue. |
| combat | Combat dialogue. |
| meta | Identity, quick bios, schedules and speech styles. |
| action_evaluation / decisions | Evaluate eligible actions, address selection and yes/no decisions. |
| gamemaster_evaluation | NPC scenes and Intel Director activity. |
| memory / Diary Generation | Memories and personal diaries. |
| CharacterProfileGeneration | Full character profiles. |
| vision | Optional Omnisight screenshot context. |
| Universal Translator | Optional additional speech-style pass. |

Use **Monitor → AI Requests** to identify slow models, errors and token usage before switching providers. Hosted AI and TTS may incur costs; local models need suitable hardware.

### Voice engines

NPC voices use positional playback, including VISE spatial audio where supported and Windows stereo positioning as a fallback. Subtitles are available independently. Options include:

| Engine | What it offers |
| --- | --- |
| **Inworld / ElevenLabs** | Hosted expressive voices, designed voices and game voice-reference cloning. |
| **Fish Audio** | S3 Pro (default), S2 Pro, S1 and Speech models; expressive audio cues, cached cloning and public voice fallback. |
| **Google Gemini TTS** | Hosted multi-voice synthesis with tone-based instructions. |
| **OpenAI-compatible TTS / Kokoro** | Configurable hosted or local synthesis. |
| **Piper / Windows voices** | Free offline speech options. |
| **Pocket-TTS** | Local CPU synthesis, including cloning where enabled and available. |
| **Qwen3-TTS** | Local synthesis/cloning with compatible hardware. |
| **Off** | Subtitles only. |

To configure: **AI & Voice → LLM Roles & Providers → Text-to-speech**. Enter any required key under **API Keys**. Voice diagnostics, mappings and cloning controls are also under **Voices & Cloning**.

### Game voice references and cloning

ViceNet can map compatible TTS voices to the NPC's native game voice bank, using reference WAV files. Where a voice engine supports cloning, a voice can be reused by NPCs sharing that bank.

- Open **LLM Roles & Providers → Text-to-speech → Game voice banks**.
- Use the download/install or local-file option with authorised references, and choose a supported cloning engine. For manual installation, put an authorised `npc_refs.rar` in `ViceNet\voices\bank` or unpack its WAVs into `ViceNet\voices\bank\refs`; retain the original filenames.
- Review voice assignments in **Voices & Cloning** (including the new Fish Audio tab). Existing designed voices and harvested references may also be used.
- Reference audio sent to a hosted cloning service is subject to that provider's policies. Only use recordings and voices you have permission to use.

Cloning is optional. A supported public, designed or local voice can be used when a clone is unavailable. ViceNet also includes a bundled designed-voice library and supports harvesting reference samples where permitted.

### Push-to-talk and automatic speech detection

Open **AI & Voice → Whisper (speech-to-text)** to install local Whisper or configure an available hosted speech-to-text provider, such as OpenAI Whisper, Groq Whisper or an OpenAI-compatible service. Hold the assigned PTT key (default **N**), speak naturally and release to submit.

For hands-free input, enable **Automatic speech detection** on the Whisper page. It defaults to off. While AI is on and the game has focus, the microphone listens for speech. Pause for about 0.7 seconds to send a line. Clips are capped at 20 seconds. Push-to-talk takes priority and discards any unfinished automatic line.

Detection runs locally and pauses during ViceNet voice playback. Use headphones, since loud game audio or nearby conversations can also trigger it. The selected speech-to-text provider receives detected clips, which may incur charges. Transcripts follow the usual voice chat and logging settings. Turn the switch off to stop automatic capture.

---

## Save chains, updates & privacy

ViceNet stores persistent people, histories, contacts, relationships and world records in a **save chain**. The game does not expose which save is loaded, so select the appropriate chain for each playthrough under **Monitor → Dashboard → Save chain**.

Everything is stored beneath the plugin directory next to `vise_core.dll`:

```text
plugins/
  ViceNet.asi
  ViceNet/
    ViceNet.exe
    config.json
    prompts/
    actions/
    triggers/
    saves/<chain>/
    voices/
    logs/
    whisper/
    piper/
```

Session logs are also available in `Documents\GTA VI Mods\ViceNet-logs`. The native UI bridge is written to the adjacent `scripts\vicenet_ui.luau` location when supported.

**Privacy:** The dashboard and framework API are local by default. ViceNet sends the information needed by the AI services you configure: conversation text and context to LLMs, speech text/reference audio to applicable TTS services, microphone input to your chosen STT engine, and game screenshots only for enabled vision functions. Configured cloud providers have their own privacy and billing policies. Local inference and speech engines can reduce external data sharing. Review logs before sharing them publicly; they may contain dialogue, personalisation or configuration details.

**Updates:** Close the game and install the latest version over the existing installation. Keep a backup of the save chain. Version 2.5.0 and later automatically backs up records before property migration; unresolved duplicates can be reviewed in the World Registry.

## Troubleshooting

| Problem | What to check |
| --- | --- |
| F3 does nothing | Ensure ViceNet.asi is loaded by VISE and ViceNet.exe is running. Check `vise.log`, then **System → Log**. |
| Dashboard will not open | Check the dashboard address from the F3 menu. Ensure the companion is running. |
| NPCs don't answer | Check the AI switch, provider/key, game focus, **AI Requests**, target selection and error log. |
| NPCs reply but are silent | Check **LLM Roles & Providers → Text-to-speech** and **Voices & Cloning**. Enable subtitles while debugging. |
| Push-to-talk does not work | Check the microphone, PTT key and Whisper installation/server. |
| A requested action doesn't happen | Check the NPC's eligibility on **Framework → Actions**, relationship, location, combat state and that the necessary plugin is enabled. |
| A quest participant hasn't arrived | Ask the quest contact to recall missing participants; check **Missions & Hangouts → Debugger**. |
| Staff appear in the wrong location | Use **Enterprises → Locations & ledger → Interior and premises…**; check recorded spots, floors and primary entrance. |
| A duplicate property or unknown workplace appears | Review **World Registry → Properties → Review duplicate properties**. |
| UI notices are missing | Check VISE compatibility and whether the scripts folder exists; try borderless/windowed mode for the overlay fallback. |

### Known limitations

- Some native actions, vehicle navigation, interiors, animation combinations and outfit pieces are experimental or depend on the game build. NPCs can refuse or fail actions.
- External AI voices use VISE spatial audio where available or Windows playback. Lip-sync support is experimental, not guaranteed to match external audio exactly.
- ViceNet's inventory, ownership and economy are not a complete replacement for game-native inventories, ownership or money. Native money/weapon interactions only work where supported.
- The game doesn't identify the loaded save to the mod. Choose the correct save chain yourself.
- In-game overlays, native UI and other mod integrations depend on VISE compatibility. Story and mission characters are protected where possible by ViceNet's own staff-handling logic, but use backups.
- ViceNet supports mature crime-fiction roleplay. AI providers can apply their own content rules; individual models may behave differently.

Report bugs and feature requests in [GitHub Issues](https://github.com/trevaun23/ViceNET/issues), or join the [community](https://fluxer.gg/3O0Ld3NX). Include your ViceNet version, game/VISE build, steps to reproduce and relevant logs with credentials removed.

---

## For mod developers

ViceNet implements a SkyrimNet-inspired framework: LLM roles, editable Jinja prompts, YAML actions and triggers, decorators, an event bus, memory and per-save persistence. It gives external mods a way to interact with the existing AI world instead of building their own dialogue engine.

The local HTTP API is available at:

```text
http://localhost:8080/api/v1
```

External mods can:

- Register or inspect actions, decorators, events, triggers and NPC packages.
- Read and update supported actor records, bios, memories, relationships and phone data.
- Send custom prompts, request dialogue or narration and interact with persistent NPCs.
- Read properties, businesses, leadership, ownership, organisations and other registry records.
- Resolve old property/business IDs to canonical identities and review potential duplicates through the documented identity endpoints.

The **Framework → ViceNet API** page provides an interactive reference and request tester. Use the full API documentation for payloads, permissions/eligibility constraints and endpoint details.

| Documentation | Purpose |
| --- | --- |
| [API.md](docs/API.md) | HTTP endpoints, request formats and developer integration. |
| [ACTIONS.md](docs/ACTIONS.md) | NPC actions, parameters, experimental actions and eligibility rules. |
| [TRIGGERS.md](docs/TRIGGERS.md) | Event types, conditions and NPC responses. |
| [GAME_FILES.md](docs/GAME_FILES.md) | Game data used by ViceNet. |
| [PATHING.md](docs/PATHING.md) | NPC navigation and pathing details. |
| [NATIVE_EVENT_COVERAGE.md](docs/NATIVE_EVENT_COVERAGE.md) | Native event coverage. |
| [CHANGELOG.md](CHANGELOG.md) | Complete version history, migration and fixes. |

<details>
<summary>Architecture and building from source</summary>

```text
GTA VI → VISE → ViceNet.asi ⇄ local named pipe ⇄ ViceNet.exe
                                                     ├─ NPC simulation / memory
                                                     ├─ LLM / TTS / STT providers
                                                     └─ Local dashboard / HTTP API
```

- `plugin/`: C++ game-side plugin, reads game state and carries out supported native tasks.
- `companion/`: Go companion, AI roles, action/trigger execution, memory, world simulation, dashboard and API.
- `tests/`: end-to-end simulated game and mock LLM integration tests.
- `package/`: installer and distribution files, licences and bundled voices.

On Linux, with Go 1.22+, clang, lld and Python 3:

```sh
bash build.sh
```

The build runs unit/integration checks, cross-compiles the Windows companion and plugin, and packages the release ZIP.

For plugin-only builds: `sh plugin/build.sh`. For companion-only Windows builds: `cd companion && GOOS=windows GOARCH=amd64 go build -o ViceNet.exe`.

</details>

## Credits & licence

- **Trevaun Solomon / [@trevaun23](https://github.com/trevaun23)** — project creator and development.
- **[@oj92](https://github.com/oj92)** — Fish Audio TTS, cloning, public voice fallback and dashboard integration ([#167](https://github.com/trevaun23/ViceNET/pull/167)).
- **[@shyncf-source](https://github.com/shyncf-source)** — large-save performance and listener-resolution improvements ([#169](https://github.com/trevaun23/ViceNET/pull/169)).
- [SkyrimNet](https://github.com/FatelessAI/SkyrimNet-GamePlugin) — inspiration for the framework, architecture, LLM roles, prompts and API design.
- **VISE** — plugin loader and APIs.
- **ViceHook** — native headers and adapted spawner (MIT; natives database CC BY 4.0).
- **Kerosene** — weather names, locations and nearby-ped scanning approach (MIT).
- The developers of whisper.cpp, Piper, Kokoro and other optional speech engines, and all of ViceNet's [contributors](https://github.com/trevaun23/ViceNET/graphs/contributors), testers and bug reporters.

ViceNet is open source under the [MIT licence](LICENSE). Third-party components retain their own licences; see [package/licenses](package/licenses/).

Grand Theft Auto VI and GTA VI are trademarks of Take-Two Interactive / Rockstar Games. ViceNet is an unofficial fan project and is not affiliated with or endorsed by them.

---

<div align="center">

**[Download](https://github.com/trevaun23/ViceNET/releases/latest) · [Community](https://fluxer.gg/3O0Ld3NX) · [Report an issue](https://github.com/trevaun23/ViceNET/issues) · [Developer API](docs/API.md)**

</div>
