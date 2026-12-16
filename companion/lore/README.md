# ViceNet: Leonida World Knowledge Pack

A modular world-context and NPC knowledge dataset for a GTA VI AI framework. This package preserves and organizes the preceding world-context proposal. It is a starter dataset, not a Rockstar publication or a verified drop-in ViceNet configuration.

## Contents
- `global/`: setting, geography, national context, government, economy, culture, environment and criminal underworld.
- `regions/` and `counties/`: regional profiles and provisional county assignments.
- `entities/`: machine-readable brands, vehicle manufacturers, businesses, public figures, factions, occupations, institutions and proposed telephone area codes.
- `dynamic/`: empty starter registries for live news, events, rumours, faction activity and economic conditions.
- `rules/`: character awareness, access limitations and continuity.
- `developer/`: architecture, schema example and suggested retrieval logic.

## Provenance and usage
The six principal regions and selected characters and businesses are based on the prior discussion of Rockstar's promotional descriptions. County assignments, additional place names, brand availability, area codes, income ranges and other expansions are provisional and have not been independently verified for this archive. The source descriptions are retained as a draft; they must not be treated as comprehensive official canon. In particular, no claim is made that a particular area code, application or business has been confirmed in-game. Consult https://www.rockstargames.com/VI and your actual game asset registries before promoting entries to confirmed status.

`canonStatus` values: `official_material` (attributed to official promotional material in the preceding discussion; recheck before production), `established_hd_lore` (wider GTA HD universe, not necessarily locally available), `unverified` (requires evidence), and `simulation` (developer-created context). All simulation entries are optional. Do not expose real-world analogues or developer metadata in NPC dialogue. The county and telephone datasets preserve competing suggestions from the preceding conversation only as provisional assignments, not verified geography.

## Integration
Load `rules/world_awareness.md` and a concise global summary into character prompts. Retrieve regional, entity and dynamic entries only when relevant and permitted. The JSON format and folder names are proposed; no ViceNet loader or API compatibility has been tested. Dynamic files intentionally contain no invented live events. All files are UTF-8.
