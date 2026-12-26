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
| `activity_abandoned` | Activity abandoned | An activity was dropped. | none |
| `activity_completed` | Activity completed | An activity ended as it should. | none |
| `activity_interrupted` | Activity interrupted | An activity paused (left the place, a stop on the way). | none |
| `activity_participant_added` | Activity participant added | Someone became part of an activity (participant, passenger, witness...). | none |
| `activity_recognized` | Activity recognized | ViceNet recognised what's going on (dining, shopping, a ride, a suspected robbery...). | none |
| `activity_resumed` | Activity resumed | An interrupted activity went on. | none |
| `activity_started` | Activity started | An activity began (an invitation or favor was accepted). | none |
| `activity_updated` | Activity updated | A recognised activity became more certain. | none |
| `actor_goto_finished` | goto finished | (2.2.7) A goto sent through the API ended. Data: gotoId, result (arrived \| failed \| timeout), reason, vn_id, entity, x, y, z. | `gotoId` (string): the id the goto call returned; `result` (string): arrived \| failed \| timeout; `reason` (string): ; `vn_id` (string): their ViceNet ID; `entity` (string): their ped id |
| `area_change` | Entered another town or city | The player left one town or city (Vice City, Vice Beach, Port Gellhorn, the Leonida Keys...) for another (2.1.2). | `from` (string): the place they left; `to` (string): the place they're in now |
| `assault` | Assault | The player attacked someone. | none |
| `car_hit` | Hit by a car | Someone got hurt by the player's car (a crash with them riding along, their car hit, run into): not an attack (2.1.32). | none |
| `car_refueled` | Gas stop | The player stopped for gas and filled up their car (2.0.90). | `from` (number): tank before (0-1); `to` (number): tank after (0-1) |
| `car_repaired` | Car repaired | The player had their car repaired (2.0.90). | none |
| `car_resprayed` | Car resprayed | The player had their car resprayed, maybe repaired too or to lose the cops (2.0.90). | `repaired` (bool): repaired as well; `lost_cops` (bool): the wanted level dropped with it |
| `county_change` | Entered another county | The player crossed into another county (county lines from the lore pack) (2.1.2). | `from` (string): the county they left; `to` (string): the county they're in now |
| `death` | Death | Someone died nearby. | none |
| `dialogue` | NPC dialogue | An NPC said something (AI line). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla |
| `dialogue_background` | Background dialogue | Two NPCs talked to each other (Game Master scene). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla |
| `dialogue_npc` | Vanilla speech | The game played one of its own voice lines (the speech context; the words aren't readable). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla; `context` (string): speech context label |
| `dialogue_player` | Player dialogue | The player said something (typed or spoken). | `speaker` (string): who spoke; `dialogue` (string): the line; `listener` (string): who it was for; `source` (string): ai \| text \| voice \| vanilla |
| `diary_entry_created` | Diary entry | An NPC wrote a diary entry. | `actor` (string): ; `entry_contents` (string): ; `emotion` (string): ; `importance_score` (number): |
| `direct_narration` | Direct narration | A narration line was spoken (DirectNarration). | none |
| `district_change` | Entered another district | The player moved into another district or neighbourhood (Downtown, Little Cuba, Ocean Beach...) (2.1.2). | `from` (string): the district they left; `to` (string): the district they're in now; `area` (string): the town or city |
| `entered_vehicle` | Got in a vehicle | Someone nearby got into a vehicle (seat: driver or passenger; player_vehicle: the player's car). | `seat` (string): driver or passenger; `driver` (bool): ; `player_vehicle` (bool): |
| `explosion` | Explosion | An explosion near the player. | none |
| `ext_interaction` | Ext interaction | An interaction a mod detected and reported. | none |
| `fell` | Fell | Someone nearby fell. | none |
| `fight` | Fight | A ped started fighting. | none |
| `follower_changed` | Follower changed | An NPC started or stopped following the player. | `following` (bool): ; `bodyguard` (bool): |
| `government.department_changed` | government.department changed | (2.2.56) World Registry: government: department changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `government.office_created` | government.office created | (2.2.56) World Registry: government: office created. Administrative: no dialogue or memory comes of it by itself. | none |
| `government.official_assigned` | government.official assigned | (2.2.56) World Registry: government: official assigned. Administrative: no dialogue or memory comes of it by itself. | none |
| `government.official_removed` | government.official removed | (2.2.56) World Registry: government: official removed. Administrative: no dialogue or memory comes of it by itself. | none |
| `government.official_visit_completed` | government.official visit completed | (2.2.56) World Registry: government: official visit completed. Administrative: no dialogue or memory comes of it by itself. | none |
| `government.official_visit_started` | government.official visit started | (2.2.56) World Registry: government: official visit started. Administrative: no dialogue or memory comes of it by itself. | none |
| `government.property_assigned` | government.property assigned | (2.2.56) World Registry: government: property assigned. Administrative: no dialogue or memory comes of it by itself. | none |
| `gun_given` | Gun given | The player handed a companion a gun (the game's hand-over). | `gun` (string): the gun |
| `gun_received` | Gun received | A companion handed the player a gun (the game's hand-over). | `gun` (string): the gun |
| `gunfire` | Gunfire | Someone fired a gun. | none |
| `gunfire_silenced` | Silenced shots | Someone fired a silenced gun: only companions (and anyone right next to it) heard. | none |
| `hand_hold` | Holding hands | The player took someone's hand (they walk hand in hand). | `via_menu` (bool): from the companion menu (not chosen in a line) |
| `hand_hold_end` | Hands let go | The player and someone stopped holding hands. | `why` (string): |
| `hotkey` | Hotkey | A ViceNet hotkey was pressed (talk, push-to-talk, menu, GM). | `name` (string): hotkey name |
| `item_given` | Item given | Someone handed an item to someone. | `item` (string): |
| `item_handed` | Handed over | The player handed a companion something from their hand (the game's hand-over), from the companion menu or said in talk. | `item` (string): ; `via_menu` (bool): from the companion menu (not said in talk) |
| `knockdown` | Knocked down | A ped got knocked to the ground. | none |
| `laying_low` | Laying low | The player is still wanted but the police lost sight of them: they're hiding inside the search area (2.1). | `stars` (number): stars now |
| `left_vehicle` | Got out of a vehicle | Someone nearby got out of a vehicle (seat: driver or passenger; player_vehicle: it was the player's). | `seat` (string): driver or passenger; `driver` (bool): ; `player_vehicle` (bool): |
| `location_change` | Location change | The player moved to a new district or interior. | `from_location` (string): ; `to_location` (string): |
| `locomotion_completed` | Walk done | Someone got where ViceNet sent them (stopped short of the person, or at the spot). | `owner` (string): what sent them (approach, goto, talk_follow); `why` (string): ; `distance` (number): metres left |
| `locomotion_failed` | Walk failed | Someone couldn't get where ViceNet sent them (no progress for 20 s, timed out, or the person was gone). | `owner` (string): what sent them (approach, goto, talk_follow); `why` (string): ; `distance` (number): metres left |
| `locomotion_recovery_started` | Walk recovery | Someone made no progress: the route was asked for again, or a spot beside the goal was tried. | `owner` (string): what sent them (approach, goto, talk_follow); `why` (string): ; `distance` (number): metres left |
| `locomotion_started` | Walk started | Someone set off somewhere for ViceNet (to a person or a spot) on the game's route planner. | `owner` (string): what sent them (approach, goto, talk_follow); `why` (string): ; `distance` (number): metres left |
| `locomotion_suspended` | Walk taken over | Another walk took over someone's walk (a higher or equal priority). | `owner` (string): what sent them (approach, goto, talk_follow); `why` (string): ; `distance` (number): metres left |
| `locomotion_target_unreachable` | Walk refused | A lower-priority walk wasn't given to someone already walking for something more important. | `owner` (string): what sent them (approach, goto, talk_follow); `why` (string): ; `distance` (number): metres left |
| `meeting_planned` | Meeting planned | A contact agreed to meet the player somewhere (phone). | `vn_id` (string): ; `place` (string): |
| `meeting_started` | Meeting | A contact met the player at the agreed place. | `vn_id` (string): ; `place` (string): |
| `memory_created` | Memory created | An NPC formed a new memory. | `content` (string): |
| `mod_event` | Mod event | An event a mod sent through the ViceNet API (SkyrimNet's mod_event). | `event_name` (string): the mod's event name; `str_arg` (string): ; `num_arg` (number): ; `sender_name` (string): the mod |
| `money_sent` | Money sent | Money changed hands on BuckMe. | `amount` (number): dollars |
| `mood_change` | Mood changed | Something in the game just changed how someone feels: sudden (threatened, terrified, in pain, hurt, shocked, panicked, angry, scared, worried, shaken, alarmed, startled, suspicious, nervous) or a lasting state (impatient, excited, reckless, hurried, distracted, tipsy, relaxed, busy, desperate, tense, hostile, wary, friendly). | `mood` (string): the new mood; `why` (string): what happened; `loud` (bool): a sudden mood (true) or a lasting state (false) |
| `npc_arrived` | Got there | A person ViceNet keeps got to where their day has them (relax, errands, a day on hold). | `vn_id` (string): ; `key` (string): ; `name` (string): ; `category` (string): work, home, relax, errands; `place` (string): where; `x` (number): ; `y` (number): ; `from` (string): the part of the day before; `from_place` (string): ; `on_hold` (bool): their day is on hold (an override); `by` (string): seen or schedule |
| `npc_arrived_at_work` | Got to work | A person ViceNet keeps got to work (by: seen in the game, or schedule). | `vn_id` (string): ; `key` (string): ; `name` (string): ; `category` (string): work, home, relax, errands; `place` (string): where; `x` (number): ; `y` (number): ; `from` (string): the part of the day before; `from_place` (string): ; `on_hold` (bool): their day is on hold (an override); `by` (string): seen or schedule |
| `npc_arrived_home` | Got home | A person ViceNet keeps got home (by: seen in the game, or schedule). | `vn_id` (string): ; `key` (string): ; `name` (string): ; `category` (string): work, home, relax, errands; `place` (string): where; `x` (number): ; `y` (number): ; `from` (string): the part of the day before; `from_place` (string): ; `on_hold` (bool): their day is on hold (an override); `by` (string): seen or schedule |
| `npc_bond_set` | Bond | Two people were bonded (family, partners, roommates...). | `a` (string): ; `b` (string): ; `kind` (string): ; `label` (string): |
| `npc_death` | Persistent NPC died | A persistent NPC died for good (Persist after death on). | `vn_id` (string): their ViceNet ID; `name` (string): their name; `cause` (string): how they died; `by_player` (bool): the player killed them; `place` (string): where |
| `npc_flee_changed` | Started or stopped fleeing | (2.2.4) The game's own flee flag on someone changed: they started running away in fear, or stopped. | `fleeing` (bool): true: started fleeing; false: stopped; `name` (string): who |
| `npc_household_set` | Household | A household was set up or changed. | `id` (string): ; `name` (string): ; `kind` (string): ; `members` (array): |
| `npc_left_for_work` | Left for work | A person ViceNet keeps set off for work. | `vn_id` (string): ; `key` (string): ; `name` (string): ; `category` (string): work, home, relax, errands; `place` (string): where; `x` (number): ; `y` (number): ; `from` (string): the part of the day before; `from_place` (string): ; `on_hold` (bool): their day is on hold (an override) |
| `npc_left_home` | Left home | A person ViceNet keeps left home (by their day). | `vn_id` (string): ; `key` (string): ; `name` (string): ; `category` (string): work, home, relax, errands; `place` (string): where; `x` (number): ; `y` (number): ; `from` (string): the part of the day before; `from_place` (string): ; `on_hold` (bool): their day is on hold (an override) |
| `npc_name_learned` | Name learned | Someone learned another person's name (heard it said, was told it). | `name` (string): whose name; `how` (string): where it came from |
| `npc_persisted` | NPC persisted | An NPC became a persistent character (contact, friendship). | `vn_id` (string): ViceNet ID; `reason` (string): |
| `npc_respawned` | NPC respawned | A persistent NPC was brought back after the game despawned them. | `vn_id` (string): |
| `npc_schedule_changed` | Their day moved on | A person ViceNet keeps moved to the next part of their day (or a day on hold started or ended). | `vn_id` (string): ; `key` (string): ; `name` (string): ; `category` (string): work, home, relax, errands; `place` (string): where; `x` (number): ; `y` (number): ; `from` (string): the part of the day before; `from_place` (string): ; `on_hold` (bool): their day is on hold (an override) |
| `npc_schedule_override` | Day on hold | A mod put someone's day on hold (a visit at home...) until a game time. | `vn_id` (string): ; `key` (string): ; `category` (string): ; `place` (string): ; `until` (string): ; `reason` (string): |
| `npc_schedule_resumed` | Day goes on | Someone's day on hold ended; their usual day goes on. | `vn_id` (string): ; `key` (string): ; `why` (string): |
| `npc_thoughts` | NPC thought | A thought generated for an NPC (trigger response). | `dialogue` (string): ; `speaker` (string): |
| `omnisight` | Omnisight | The vision model described the screen. | `description` (string): |
| `organization.alliance_ended` | organization.alliance ended | (2.2.56) World Registry: organization: alliance ended. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.alliance_formed` | organization.alliance formed | (2.2.56) World Registry: organization: alliance formed. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.created` | organization.created | (2.2.56) World Registry: organization: created. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.event_completed` | organization.event completed | (2.2.56) World Registry: organization: event completed. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.event_started` | organization.event started | (2.2.56) World Registry: organization: event started. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.leader_changed` | organization.leader changed | (2.2.56) World Registry: organization: leader changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.leadership_vacant` | organization.leadership vacant | (2.2.56) World Registry: organization: leadership vacant. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.member_died` | organization.member died | (2.2.56) World Registry: organization: member died. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.member_identified` | organization.member identified | (2.2.56) World Registry: organization: member identified. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.member_joined` | organization.member joined | (2.2.56) World Registry: organization: member joined. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.member_left` | organization.member left | (2.2.56) World Registry: organization: member left. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.member_role_changed` | organization.member role changed | (2.2.56) World Registry: organization: member role changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.native_detected` | organization.native detected | (2.2.56) World Registry: organization: native detected. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.property_acquired` | organization.property acquired | (2.2.56) World Registry: organization: property acquired. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.property_released` | organization.property released | (2.2.56) World Registry: organization: property released. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.registered` | organization.registered | (2.2.56) World Registry: organization: registered. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.relationship_changed` | organization.relationship changed | (2.2.56) World Registry: organization: relationship changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.territory_contested` | organization.territory contested | (2.2.56) World Registry: organization: territory contested. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.territory_influence_changed` | organization.territory influence changed | (2.2.56) World Registry: organization: territory influence changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `organization.territory_registered` | organization.territory registered | (2.2.56) World Registry: organization: territory registered. Administrative: no dialogue or memory comes of it by itself. | none |
| `outfit_changed` | Changed outfit | Someone changed into a different outfit on purpose (ChangeOutfit) (2.1.8). | none |
| `package_apply` | Package applied | A package (short-term behaviour) was given to an actor. | `actor` (string): ; `package_type` (string): |
| `package_remove` | Package removed | A package was removed from an actor. | `actor` (string): ; `package_type` (string): |
| `paired_anim` | Two-person animation | Two people did a two-person animation together (a hug, a kiss, a handshake...). | `anim` (string): which one; `with_player` (bool): one of them is the player; `via_menu` (bool): started from the companion menu (not chosen in a line) |
| `panic` | Panic | A ped ran off in a panic. | none |
| `persistent_generic` | Persistent event | A lasting event (trigger response): becomes memories for the audience. | `line` (string): |
| `phone_message` | Text message | A text between the player and a contact on the ViceNet phone. | `from` (string): player or the NPC's vn_id; `to` (string): |
| `player_activity` | Player activity | Something the player did: changed clothes, ate or drank, walked into a shop, got into another car, or a labelled activity script. | `activity` (string): ; `detail` (string): |
| `player_building` | Player building | The player went into a building or outside. | none |
| `player_entered_vehicle` | Player got in a vehicle | The player got into a vehicle (seat: driver or passenger). | `seat` (string): driver or passenger |
| `player_hurt` | Player hurt | The player took damage. | none |
| `player_left_vehicle` | Player got out of a vehicle | The player got out of a vehicle (seat: driver or passenger). | `seat` (string): driver or passenger |
| `player_movement` | Player movement | The player started running or sprinting, or stopped. | none |
| `player_thoughts` | Player thought | A thought generated for the player (trigger response). | `dialogue` (string): |
| `player_vehicle` | Player vehicle | The player got into or out of a vehicle. | none |
| `player_weapon` | Player weapon | The player drew, put away or switched a weapon. | none |
| `police_called` | Police called | Someone reported the player to the police (CallPolice), after the call went through. | none |
| `politics.campaign_event_completed` | politics.campaign event completed | (2.2.56) World Registry: politics: campaign event completed. Administrative: no dialogue or memory comes of it by itself. | none |
| `politics.campaign_event_started` | politics.campaign event started | (2.2.56) World Registry: politics: campaign event started. Administrative: no dialogue or memory comes of it by itself. | none |
| `politics.official_appointed` | politics.official appointed | (2.2.56) World Registry: politics: official appointed. Administrative: no dialogue or memory comes of it by itself. | none |
| `politics.party_leader_changed` | politics.party leader changed | (2.2.56) World Registry: politics: party leader changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `politics.party_membership_changed` | politics.party membership changed | (2.2.56) World Registry: politics: party membership changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `politics.party_registered` | politics.party registered | (2.2.56) World Registry: politics: party registered. Administrative: no dialogue or memory comes of it by itself. | none |
| `politics.public_announcement` | politics.public announcement | (2.2.56) World Registry: politics: public announcement. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.classification_changed` | property.classification changed | (2.2.56) World Registry: property: classification changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.external_override_applied` | property.external override applied | (2.2.56) World Registry: property: external override applied. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.external_override_removed` | property.external override removed | (2.2.56) World Registry: property: external override removed. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.management_changed` | property.management changed | (2.2.56) World Registry: property: management changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.occupant_added` | property.occupant added | (2.2.56) World Registry: property: occupant added. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.occupant_removed` | property.occupant removed | (2.2.56) World Registry: property: occupant removed. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.owner_changed` | property.owner changed | (2.2.56) World Registry: property: owner changed. Administrative: no dialogue or memory comes of it by itself. | none |
| `property.registered` | property.registered | (2.2.56) World Registry: property: registered. Administrative: no dialogue or memory comes of it by itself. | none |
| `quest_abandoned` | abandoned | (2.2.5) The player dropped a job. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_accepted` | accepted | (2.2.5) The player accepted a job. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_cancelled` | cancelled | (2.2.5) A quest was called off. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_completed` | completed | (2.2.5) The player finished a job. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_declined` | declined | (2.2.5) The player said no to a job (explicit). | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_expired` | expired | (2.2.5) An offer ran out before the player answered. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_failed` | failed | (2.2.5) A job fell through. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_generated` | generated | (2.2.5) A quest was made (a draft, not offered yet). | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_objective_completed` | objective completed | (2.2.5) A quest's step was done. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_objective_failed` | objective failed | (2.2.5) A quest's step failed. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_objective_skipped` | objective skipped | (2.2.5) An optional step was skipped. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_objective_started` | objective started | (2.2.5) A quest's step is live. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_objective_updated` | objective updated | (2.2.5) A quest's step changed. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_offered` | offered | (2.2.5) Someone texted the player a job (waiting on Accept / Deny / Deny (Silent)). | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_resumed` | resumed | (2.2.5) A quest went on. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_reward_failed` | reward failed | (2.2.5) A quest's reward couldn't be paid (still owed). | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_reward_paid` | reward paid | (2.2.5) A quest's reward was paid (BuckMe, ViceNet's ledger), once, by its transaction id. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_reward_pending` | reward pending | (2.2.5) A quest's reward is due. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_reward_reserved` | reward reserved | (2.2.5) A quest's reward was set aside. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_silently_declined` | silently declined | (2.2.5) The player declined without answering (internal: never told to NPCs). | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_started` | started | (2.2.5) A quest began (its first step is live). | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_suspended` | suspended | (2.2.5) A quest was put on hold. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_updated` | updated | (2.2.5) A quest changed. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `quest_withdrawn` | withdrawn | (2.2.5) The giver withdrew an offer. | `questId` (string): the quest; `questType` (string): its template or category; `questTitle` (string): its title; `objectiveId` (string): the step, where it's about one; `previousState` (string): ; `newState` (string): ; `reason` (string): ; `gameMinute` (number): the game clock, in minutes; `saveChain` (string): the save chain |
| `ran_red_light` | Ran a red light | The player drove through while traffic waited at the lights. | none |
| `random_event` | Random event | A labelled game script (random event / ambient scene) started nearby. | `label` (string): the script label |
| `relationship_changed` | Relationship changed | Someone's view of the player changed (a ledger entry). | none |
| `robbery` | Robbery | A ped is being robbed. | none |
| `shared_experience_created` | Shared experience created | A shared experience was remembered. | none |
| `short_lived_event` | Short-lived event | A custom short-lived event (RegisterShortLivedEvent). | none |
| `siren_passing` | Siren | A vehicle with its siren on is near. | none |
| `started_running` | Started running | Someone nearby broke into a run. | none |
| `syndicate` | Crime syndicate news | News from the Crime Syndicate mod (recruits, arrests, releases, losses, jobs back, morale, Rep, the Ops Log) (2.0.21; kind 2.1.58). | `news` (string): the news; `kind` (string): recruit, arrest, released, job_back, loss, morale, rep, ops_log, other |
| `vehicle.official_profile_assigned` | vehicle.official profile assigned | (2.2.56) World Registry: vehicle: official profile assigned. Administrative: no dialogue or memory comes of it by itself. | none |
| `vehicle.official_transport_arrived` | vehicle.official transport arrived | (2.2.56) World Registry: vehicle: official transport arrived. Administrative: no dialogue or memory comes of it by itself. | none |
| `vehicle.official_transport_spawned` | vehicle.official transport spawned | (2.2.56) World Registry: vehicle: official transport spawned. Administrative: no dialogue or memory comes of it by itself. | none |
| `vehicle_crash` | Crash | The player crashed their vehicle. | none |
| `walked_inside` | Went inside | The player went into a building. | `place` (string): where |
| `walked_outside` | Went outside | The player came out of a building. | none |
| `wanted_level_changed` | Wanted level | The police started or stopped chasing the player. | `stars` (number): wanted stars now |
| `wanted_lost` | Lost the cops | The player shook off the police: the stars went to zero without an arrest or death (2.1). | `stars` (number): the most stars that chase |
| `weapon_drawn` | Weapon drawn | Someone nearby took out a weapon. | `weapon` (string): the weapon |
| `weapon_holstered` | Weapon put away | Someone nearby put their weapon away. | none |
| `weapon_threat` | Gun pointed | The player is pointing a gun at someone. | none |
| `weather_change` | Weather change | The weather changed. | `from` (string): ; `to` (string): |
| `went_swimming` | In the water | Someone nearby went into the water. | none |
| `world.provider_registered` | world.provider registered | (2.2.56) World Registry: world: provider registered. Administrative: no dialogue or memory comes of it by itself. | none |
| `world.provider_removed` | world.provider removed | (2.2.56) World Registry: world: provider removed. Administrative: no dialogue or memory comes of it by itself. | none |
| `world.record_overridden` | world.record overridden | (2.2.56) World Registry: world: record overridden. Administrative: no dialogue or memory comes of it by itself. | none |
| `world.record_restored` | world.record restored | (2.2.56) World Registry: world: record restored. Administrative: no dialogue or memory comes of it by itself. | none |
| `world.record_updated` | world.record updated | (2.2.56) World Registry: world: record updated. Administrative: no dialogue or memory comes of it by itself. | none |

## Triggers that ship with ViceNet

| Name | What it does | Event | Response | On by default |
|---|---|---|---|---|
| `vicenet_companion_reacts_to_crash` | Followers in the car say something when the player crashes. | `vehicle_crash` | `npc_dialogue` | yes |
| `vicenet_wanted_player_thought` | The player has a thought when the police chase heats up. | `wanted_level_changed` | `player_thought` | no |
| `vicenet_gift_diary` | An NPC who receives a gift writes about it in their diary (diaries become memories). | `item_given` | `diary_entry` | yes |
| `vicenet_hand_hold_reacts` | Someone whose hand the player takes says something about it. | `hand_hold` | `npc_dialogue` | yes |
| `vicenet_item_given_reacts` | A companion the player hands something to (companion menu) says something about it. | `item_handed` | `npc_dialogue` | yes |
| `vicenet_gun_given_reacts` | A companion the player hands a gun to says something about it. | `gun_given` | `npc_dialogue` | yes |
| `vicenet_gun_received_reacts` | A companion who hands the player a gun says something as they do. | `gun_received` | `npc_dialogue` | yes |
| `vicenet_paired_anim_reacts` | After a two-person animation with the player from the companion menu (a hug, a kiss, a handshake...), the other one says something. | `paired_anim` | `npc_dialogue` | yes |
| `vicenet_death_thought` | People who see someone die nearby have a dark thought about it (kept as a memory). | `death` | `npc_thought` | yes |
| `vicenet_mod_event_narration` | Example for mod authors: POST /api/v1/events/mod with event_name "ViceNet_Narrate" and str_arg as the text. | `mod_event` | `direct_narration` | yes |
| `vicenet_mood_threatened` | (2.2.1) Someone who just became threatened (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_terrified` | (2.2.1) Someone who just became terrified (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_in_pain` | (2.2.1) Someone who just became in pain (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_hurt` | (2.2.1) Someone who just became hurt (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_shocked` | (2.2.1) Someone who just became shocked (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_panicked` | (2.2.1) Someone who just became panicked (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_angry` | (2.2.1) Someone who just became angry (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_scared` | (2.2.1) Someone who just became scared (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_worried` | (2.2.1) Someone who just became worried (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_shaken` | (2.2.1) Someone who just became shaken (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_jolted` | (2.2.1) Someone who just became jolted (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_alarmed` | (2.2.1) Someone who just became alarmed (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_startled` | (2.2.1) Someone who just became startled (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_suspicious` | (2.2.1) Someone who just became suspicious (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_nervous` | (2.2.1) Someone who just became nervous (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_impatient` | (2.2.1) Someone who just became impatient (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_excited` | (2.2.1) Someone who just became excited (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_reckless` | (2.2.1) Someone who just became reckless (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_hurried` | (2.2.1) Someone who just became hurried (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_distracted` | (2.2.1) Someone who just became distracted (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_tipsy` | (2.2.1) Someone who just became tipsy (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_relaxed` | (2.2.1) Someone who just became relaxed (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_busy` | (2.2.1) Someone who just became busy (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_desperate` | (2.2.1) Someone who just became desperate (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_tense` | (2.2.1) Someone who just became tense (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_hostile` | (2.2.1) Someone who just became hostile (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_wary` | (2.2.1) Someone who just became wary (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_mood_friendly` | (2.2.1) Someone who just became friendly (from what the game shows is happening to them) reacts out loud. | `mood_change` | `npc_dialogue` | yes |
| `vicenet_flee_stopped` | (2.2.4) Someone who was running away in fear stopped (the game's flee flag): they react out loud. | `npc_flee_changed` | `npc_dialogue` | yes |
| `vicenet_syndicate_loss_thought` | Your companions take it hard when the crime syndicate loses someone (Crime Syndicate mod). | `syndicate` | `npc_thought` | yes |
| `vicenet_armed_nearby_nervous` | People near someone who pulls a weapon get nervous and say so. | `weapon_drawn` | `npc_dialogue` | yes |
| `vicenet_aimed_at_reacts` | Someone the player points a gun at reacts before the player says anything. | `weapon_threat` | `npc_dialogue` | yes |
| `vicenet_passenger_red_light` | A passenger comments when the player runs a red light. | `ran_red_light` | `npc_dialogue` | yes |
| `vicenet_siren_comment` | People near a passing siren sometimes remark on it. | `siren_passing` | `npc_thought` | yes |
