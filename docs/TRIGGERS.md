# ViceNet triggers

Generated from the code (`companion/docs_gen_test.go`). Back to the [README](../README.md).

Triggers use SkyrimNet's trigger format: YAML files in `ViceNet\triggers\` that watch the event bus, match an
event type plus conditions on its fields, and respond. Edit, test and enable them on the dashboard's **Triggers**
page, or register them from a mod with `POST /api/v1/triggers` ([API.md](API.md)).

```yaml
name: my_trigger
description: Followers comment when the player crashes.
eventCriteria:
  eventType: vehicle_crash
  schemaConditions:
    - fieldPath: importance
      operator: greater_equal
      value: 2
response:
  type: npc_dialogue
  content: "*{{ player.name }} just crashed the car with you in it.*"
  targetScope: followers
audience: followers
enabled: true
probability: 0.7
cooldownSeconds: 90
priority: 2
```

## Fields

| Field | Meaning |
|---|---|
| `eventCriteria` | One criterion or a list: `eventType` (or `*`), `schemaConditions`, `logicalOperator` (`AND`/`OR`). |
| `response.type` | What happens (below). `content` is a Jinja template with `event`, `event_json`, `player`, `target`... |
| `response.targetScope` | Who responds: `target`, `originator`, `followers`, `nearby` (with `nearbyRadius`), `named` (with `targetName`). |
| `audience` | Who it's for: `player`, `followers`, `target`, `nearby_npcs`. |
| `probability`, `cooldownSeconds`, `priority`, `interrupt` | Chance to fire, minimum gap, order among matches, whether it may cut off a line. |

## Operators

`equals`, `not_equals`, `contains`, `not_contains`, `starts_with`, `ends_with`, `regex`, `greater_than`, `less_than`, `greater_equal`, `less_equal`, `length_equals`, `length_greater`, `length_less`, `has_field`, `not_has_field`.

## Response types

| Type | What it does |
|---|---|
| `direct_narration` | The narrator says `content` (rendered) as is. |
| `npc_dialogue` | The responding NPC(s) say a line prompted by `content`. |
| `player_thought` | The player has a thought (shown, and kept as context). |
| `player_dialogue` | The player says a line out loud (voiced if a player voice is set). |
| `npc_thought` | The responding NPC(s) think something; kept as a memory. |
| `persistent_generic` | A lasting event other NPCs can hear about later. |
| `diary_entry` | The responding NPC writes a diary entry (diaries become memories). |
| `dynamic_bio_update` | The responding NPC's bio is updated from `content`. |
| `short_lived_event` | A short-lived event on the bus (other triggers and prompts see it for a while). |
| `notification` | A notice on screen with `content`. |

SkyrimNet's `enable_virtual_npc`, `disable_virtual_npc`, `activate_voice_effect` and `deactivate_voice_effect` are recognised but not supported in ViceNet (the trigger records an error).

## Event types

Every event has `originator`, `originator_name`, `target`, `target_name`, `text` and `importance` (1-5). Extra fields per type:

| Event type | Name | What it is | Extra fields |
|---|---|---|---|
| `action` | NPC action | An NPC carried out an action (ViceNet action registry). | `action` (string): action name; `params` (object): action parameters |
| `assault` | Assault | The player attacked someone. | none |
| `death` | Death | Someone died nearby. | none |
| `dialogue` | NPC dialogue | An NPC said something (AI line). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla |
| `dialogue_background` | Background dialogue | Two NPCs talked to each other (Game Master scene). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla |
| `dialogue_npc` | Vanilla speech | The game played one of its own voice lines (the speech context; the words aren't readable). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla; `context` (string): speech context label |
| `dialogue_player` | Player dialogue | The player said something (typed or spoken). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla |
| `diary_entry_created` | Diary entry | An NPC wrote a diary entry. | `actor` (string): ; `entry_contents` (string): ; `emotion` (string): ; `importance_score` (number): |
| `direct_narration` | Direct narration | A narration line was spoken (DirectNarration). | none |
| `entered_vehicle` | Got in a vehicle | Someone nearby got into a vehicle (seat: driver or passenger; player_vehicle: the player's car). | `seat` (string): driver or passenger; `driver` (bool): ; `player_vehicle` (bool): |
| `explosion` | Explosion | An explosion near the player. | none |
| `fell` | Fell | Someone nearby fell. | none |
| `fight` | Fight | A ped started fighting. | none |
| `follower_changed` | Follower changed | An NPC started or stopped following the player. | `following` (bool): ; `bodyguard` (bool): |
| `gunfire` | Gunfire | Someone fired a gun. | none |
| `hotkey` | Hotkey | A ViceNet hotkey was pressed (talk, push-to-talk, menu, GM). | `name` (string): hotkey name |
| `item_given` | Item given | Someone handed an item to someone. | `item` (string): |
| `knockdown` | Knocked down | A ped got knocked to the ground. | none |
| `left_vehicle` | Got out of a vehicle | Someone nearby got out of a vehicle (seat: driver or passenger; player_vehicle: it was the player's). | `seat` (string): driver or passenger; `driver` (bool): ; `player_vehicle` (bool): |
| `location_change` | Location change | The player moved to a new district or interior. | `from_location` (string): ; `to_location` (string): |
| `meeting_planned` | Meeting planned | A contact agreed to meet the player somewhere (phone). | `vn_id` (string): ; `place` (string): |
| `meeting_started` | Meeting | A contact met the player at the agreed place. | `vn_id` (string): ; `place` (string): |
| `memory_created` | Memory created | An NPC formed a new memory. | `content` (string): |
| `mod_event` | Mod event | An event a mod sent through the ViceNet API (SkyrimNet's mod_event). | `event_name` (string): the mod's event name; `str_arg` (string): ; `num_arg` (number): ; `sender_name` (string): the mod |
| `money_sent` | Money sent | Money changed hands on BuckMe. | `amount` (number): dollars |
| `npc_death` | Persistent NPC died | A persistent NPC died for good (Persist after death on). | `vn_id` (string): their ViceNet ID; `name` (string): their name; `cause` (string): how they died; `by_player` (bool): the player killed them; `place` (string): where |
| `npc_persisted` | NPC persisted | An NPC became a persistent character (contact, friendship). | `vn_id` (string): ViceNet ID; `reason` (string): |
| `npc_respawned` | NPC respawned | A persistent NPC was brought back after the game despawned them. | `vn_id` (string): |
| `npc_thoughts` | NPC thought | A thought generated for an NPC (trigger response). | `dialogue` (string): ; `speaker` (string): |
| `omnisight` | Omnisight | The vision model described the screen. | `description` (string): |
| `package_apply` | Package applied | A package (short-term behaviour) was given to an actor. | `actor` (string): ; `package_type` (string): |
| `package_remove` | Package removed | A package was removed from an actor. | `actor` (string): ; `package_type` (string): |
| `panic` | Panic | A ped ran off in a panic. | none |
| `persistent_generic` | Persistent event | A lasting event (trigger response): becomes memories for the audience. | `line` (string): |
| `phone_message` | Text message | A text between the player and a contact on the ViceNet phone. | `from` (string): player or the NPC's vn_id; `to` (string): |
| `player_activity` | Player activity | Something the player did: changed clothes, ate or drank, walked into a shop, got into another car, or a labelled activity script. | `activity` (string): ; `detail` (string): |
| `player_entered_vehicle` | Player got in a vehicle | The player got into a vehicle (seat: driver or passenger). | `seat` (string): driver or passenger |
| `player_hurt` | Player hurt | The player took damage. | none |
| `player_left_vehicle` | Player got out of a vehicle | The player got out of a vehicle (seat: driver or passenger). | `seat` (string): driver or passenger |
| `player_thoughts` | Player thought | A thought generated for the player (trigger response). | `dialogue` (string): |
| `player_vehicle` | Player vehicle | The player got into or out of a vehicle. | none |
| `police_called` | Police called | Someone reported the player to the police (CallPolice), after the call went through. | none |
| `ran_red_light` | Ran a red light | The player drove through while traffic waited at the lights. | none |
| `random_event` | Random event | A labelled game script (random event / ambient scene) started nearby. | `label` (string): the script label |
| `robbery` | Robbery | A ped is being robbed. | none |
| `short_lived_event` | Short-lived event | A custom short-lived event (RegisterShortLivedEvent). | none |
| `siren_passing` | Siren | A vehicle with its siren on is near. | none |
| `started_running` | Started running | Someone nearby broke into a run. | none |
| `vehicle_crash` | Crash | The player crashed their vehicle. | none |
| `walked_inside` | Went inside | The player went into a building. | `place` (string): where |
| `walked_outside` | Went outside | The player came out of a building. | none |
| `wanted_level_changed` | Wanted level | The police started or stopped chasing the player. | `stars` (number): wanted stars now |
| `weapon_drawn` | Weapon drawn | Someone nearby took out a weapon. | `weapon` (string): the weapon |
| `weapon_holstered` | Weapon put away | Someone nearby put their weapon away. | none |
| `weapon_threat` | Gun pointed | The player is pointing a gun at someone. | none |
| `weather_change` | Weather change | The weather changed. | `from` (string): ; `to` (string): |
| `went_swimming` | In the water | Someone nearby went into the water. | none |

## Triggers that ship with ViceNet

| Name | What it does | Event | Response | On by default |
|---|---|---|---|---|
| `vicenet_companion_reacts_to_crash` | Followers in the car say something when the player crashes. | `vehicle_crash` | `npc_dialogue` | yes |
| `vicenet_wanted_player_thought` | The player has a thought when the police chase heats up. | `wanted_level_changed` | `player_thought` | no |
| `vicenet_gift_diary` | An NPC who receives a gift writes about it in their diary (diaries become memories). | `item_given` | `diary_entry` | yes |
| `vicenet_death_thought` | People who see someone die nearby have a dark thought about it (kept as a memory). | `death` | `npc_thought` | yes |
| `vicenet_mod_event_narration` | Example for mod authors: POST /api/v1/events/mod with event_name "ViceNet_Narrate" and str_arg as the text. | `mod_event` | `direct_narration` | yes |
| `vicenet_armed_nearby_nervous` | People near someone who pulls a weapon get nervous and say so. | `weapon_drawn` | `npc_dialogue` | yes |
| `vicenet_aimed_at_reacts` | Someone the player points a gun at reacts before the player says anything. | `weapon_threat` | `npc_dialogue` | yes |
| `vicenet_passenger_red_light` | A passenger comments when the player runs a red light. | `ran_red_light` | `npc_dialogue` | yes |
| `vicenet_siren_comment` | People near a passing siren sometimes remark on it. | `siren_passing` | `npc_thought` | yes |
