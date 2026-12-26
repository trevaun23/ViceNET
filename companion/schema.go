package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Event Schema Registry (SkyrimNet's RegisterEventSchema): every event type ViceNet knows, its fields and
// how to write it as text. All events flow through dispatchEvent: triggers, the memory segmenter, the
// ViceNet API event stream and the session log all see the same events.

type SchemaField struct {
	Name        string `json:"name"`
	Type        string `json:"type"` // string, number, bool, actor, object
	Description string `json:"description"`
	Required    bool   `json:"required,omitempty"`
}

type EventSchema struct {
	Type            string            `json:"type"`
	DisplayName     string            `json:"displayName"`
	Description     string            `json:"description"`
	Fields          []SchemaField     `json:"fields"`
	FormatTemplates map[string]string `json:"formatTemplates,omitempty"` // compact, verbose, recent_events (Jinja)
	IsEphemeral     bool              `json:"isEphemeral"`
	DefaultTTLMs    int64             `json:"defaultTTLMs"`
	Source          string            `json:"source"`
}

var (
	schemaMu sync.RWMutex
	schemas  = map[string]*EventSchema{}
)

func sf(name, typ, desc string) SchemaField {
	return SchemaField{Name: name, Type: typ, Description: desc}
}

var actorFields = []SchemaField{sf("originator", "actor", "UUID of who did it"), sf("originator_name", "string", "their name"),
	sf("target", "actor", "UUID of who it was done to"), sf("target_name", "string", "their name"), sf("text", "string", "the event as a sentence"),
	sf("importance", "number", "1 small .. 5 big")}

func schema(typ, name, desc string, ephemeral bool, ttl time.Duration, compact string, extra ...SchemaField) {
	fs := append(append([]SchemaField{}, actorFields...), extra...)
	schemas[typ] = &EventSchema{Type: typ, DisplayName: name, Description: desc, Fields: fs, IsEphemeral: ephemeral,
		DefaultTTLMs: ttl.Milliseconds(), Source: "builtin", FormatTemplates: map[string]string{"compact": compact, "recent_events": compact}}
}

func init() {
	m := time.Minute
	schema("wanted_level_changed", "Wanted level", "The police started or stopped chasing the player.", true, 8*m, "{{ text }}", sf("stars", "number", "wanted stars now"))
	schema("npc_death", "Persistent NPC died", "A persistent NPC died for good (Persist after death on).", false, 0, "{{ text }}",
		sf("vn_id", "string", "their ViceNet ID"), sf("name", "string", "their name"), sf("cause", "string", "how they died"), sf("by_player", "bool", "the player killed them"), sf("place", "string", "where"))
	schema("police_called", "Police called", "Someone reported the player to the police (CallPolice), after the call went through.", true, 10*m, "{{ text }}")
	schema("gunfire", "Gunfire", "Someone fired a gun.", true, 8*m, "{{ text }}")
	schema("gunfire_silenced", "Silenced shots", "Someone fired a silenced gun: only companions (and anyone right next to it) heard.", true, 8*m, "{{ text }}") // (2.1.91)
	schema("player_vehicle", "Player vehicle", "The player got into or out of a vehicle.", true, 3*m, "{{ text }}")
	schema("player_hurt", "Player hurt", "The player took damage.", true, 4*m, "{{ text }}")
	schema("vehicle_crash", "Crash", "The player crashed their vehicle.", true, 6*m, "{{ text }}")
	schema("wanted_lost", "Lost the cops", "The player shook off the police: the stars went to zero without an arrest or death (2.1).", true, 10*m, "{{ text }}", sf("stars", "number", "the most stars that chase"))
	schema("laying_low", "Laying low", "The player is still wanted but the police lost sight of them: they're hiding inside the search area (2.1).", true, 10*m, "{{ text }}", sf("stars", "number", "stars now"))
	schema("county_change", "Entered another county", "The player crossed into another county (county lines from the lore pack) (2.1.2).", true, 10*m, "{{ text }}", sf("from", "string", "the county they left"), sf("to", "string", "the county they're in now"))
	schema("area_change", "Entered another town or city", "The player left one town or city (Vice City, Vice Beach, Port Gellhorn, the Leonida Keys...) for another (2.1.2).", true, 10*m, "{{ text }}", sf("from", "string", "the place they left"), sf("to", "string", "the place they're in now"))
	schema("district_change", "Entered another district", "The player moved into another district or neighbourhood (Downtown, Little Cuba, Ocean Beach...) (2.1.2).", true, 10*m, "{{ text }}", sf("from", "string", "the district they left"), sf("to", "string", "the district they're in now"), sf("area", "string", "the town or city"))
	schema("car_refueled", "Gas stop", "The player stopped for gas and filled up their car (2.0.90).", true, 10*m, "{{ text }}", sf("from", "number", "tank before (0-1)"), sf("to", "number", "tank after (0-1)"))
	schema("car_repaired", "Car repaired", "The player had their car repaired (2.0.90).", true, 10*m, "{{ text }}")
	schema("car_resprayed", "Car resprayed", "The player had their car resprayed, maybe repaired too or to lose the cops (2.0.90).", true, 10*m, "{{ text }}", sf("repaired", "bool", "repaired as well"), sf("lost_cops", "bool", "the wanted level dropped with it"))
	schema("explosion", "Explosion", "An explosion near the player.", true, 10*m, "{{ text }}")
	schema("weapon_threat", "Gun pointed", "The player is pointing a gun at someone.", true, 8*m, "{{ text }}")
	schema("death", "Death", "Someone died nearby.", true, 15*m, "{{ text }}")
	schema("assault", "Assault", "The player attacked someone.", true, 10*m, "{{ text }}")
	schema("car_hit", "Hit by a car", "Someone got hurt by the player's car (a crash with them riding along, their car hit, run into): not an attack (2.1.32).", true, 8*m, "{{ text }}")
	schema("fight", "Fight", "A ped started fighting.", true, 6*m, "{{ text }}")
	schema("panic", "Panic", "A ped ran off in a panic.", true, 4*m, "{{ text }}")
	schema("knockdown", "Knocked down", "A ped got knocked to the ground.", true, 4*m, "{{ text }}")
	schema("robbery", "Robbery", "A ped is being robbed.", true, 10*m, "{{ text }}")
	schema("random_event", "Random event", "A labelled game script (random event / ambient scene) started nearby.", true, 10*m, "{{ text }}", sf("label", "string", "the script label"))
	schema("weather_change", "Weather change", "The weather changed.", true, 20*m, "{{ text }}", sf("from", "string", ""), sf("to", "string", ""))
	schema("action", "NPC action", "An NPC carried out an action (ViceNet action registry).", true, 8*m, "{{ text }}",
		sf("action", "string", "action name"), sf("params", "object", "action parameters"))
	dl := []SchemaField{sf("speaker", "string", "who spoke"), sf("dialogue", "string", "the line"), sf("listener", "string", "who it was for"), sf("source", "string", "ai | text | voice | vanilla")}
	schema("dialogue", "NPC dialogue", "An NPC said something (AI line).", false, 0, "{{ data.speaker }} to {{ data.listener }}: \"{{ data.dialogue }}\"", dl...)
	schema("dialogue_player", "Player dialogue", "The player said something (typed or spoken).", false, 0, "{{ data.speaker }} to {{ data.listener }}: \"{{ data.dialogue }}\"", dl...)
	schema("dialogue_background", "Background dialogue", "Two NPCs talked to each other (Game Master scene).", false, 0, "{{ data.speaker }} to {{ data.listener }}: \"{{ data.dialogue }}\"", dl...)
	schema("dialogue_npc", "Vanilla speech", "The game played one of its own voice lines (the speech context; the words aren't readable).", false, 0, "{{ data.speaker }}: ({{ data.context }})",
		append(dl, sf("context", "string", "speech context label"))...)
	schema("package_apply", "Package applied", "A package (short-term behaviour) was given to an actor.", false, 0, "{{ data.actor }} got package {{ data.package_type }}", sf("actor", "string", ""), sf("package_type", "string", ""))
	schema("package_remove", "Package removed", "A package was removed from an actor.", false, 0, "{{ data.actor }} lost package {{ data.package_type }}", sf("actor", "string", ""), sf("package_type", "string", ""))
	schema("item_given", "Item given", "Someone handed an item to someone.", true, 10*m, "{{ text }}", sf("item", "string", ""))
	// (2.2.26) the companion menu and the two-person animations, so triggers can react to them
	schema("gun_given", "Gun given", "The player handed a companion a gun (the game's hand-over).", true, 10*m, "{{ text }}", sf("gun", "string", "the gun"))
	schema("gun_received", "Gun received", "A companion handed the player a gun (the game's hand-over).", true, 10*m, "{{ text }}", sf("gun", "string", "the gun"))
	// (2.2.26) the locomotion controller: for triggers and plugins (never NPC memory or prompt context)
	for _, ev := range []struct{ t, name, desc string }{
		{"locomotion_started", "Walk started", "Someone set off somewhere for ViceNet (to a person or a spot) on the game's route planner."},
		{"locomotion_completed", "Walk done", "Someone got where ViceNet sent them (stopped short of the person, or at the spot)."},
		{"locomotion_failed", "Walk failed", "Someone couldn't get where ViceNet sent them (no progress for 20 s, timed out, or the person was gone)."},
		{"locomotion_suspended", "Walk taken over", "Another walk took over someone's walk (a higher or equal priority)."},
		{"locomotion_recovery_started", "Walk recovery", "Someone made no progress: the route was asked for again, or a spot beside the goal was tried."},
		{"locomotion_target_unreachable", "Walk refused", "A lower-priority walk wasn't given to someone already walking for something more important."},
	} {
		schema(ev.t, ev.name, ev.desc, true, 2*m, "{{ text }}", sf("owner", "string", "what sent them (approach, goto, talk_follow)"), sf("why", "string", ""), sf("distance", "number", "metres left"))
	}
	schema("activity_started", "Activity started", "An activity began (an invitation or favor was accepted).", true, 10*m, "{{ text }}")
	schema("activity_recognized", "Activity recognized", "ViceNet recognised what's going on (dining, shopping, a ride, a suspected robbery...).", true, 10*m, "{{ text }}")
	schema("activity_updated", "Activity updated", "A recognised activity became more certain.", true, 10*m, "{{ text }}")
	schema("activity_interrupted", "Activity interrupted", "An activity paused (left the place, a stop on the way).", true, 10*m, "{{ text }}")
	schema("activity_resumed", "Activity resumed", "An interrupted activity went on.", true, 10*m, "{{ text }}")
	schema("activity_completed", "Activity completed", "An activity ended as it should.", true, 10*m, "{{ text }}")
	schema("activity_abandoned", "Activity abandoned", "An activity was dropped.", true, 10*m, "{{ text }}")
	schema("activity_participant_added", "Activity participant added", "Someone became part of an activity (participant, passenger, witness...).", true, 10*m, "{{ text }}")
	schema("relationship_changed", "Relationship changed", "Someone's view of the player changed (a ledger entry).", true, 10*m, "{{ text }}")
	schema("shared_experience_created", "Shared experience created", "A shared experience was remembered.", true, 10*m, "{{ text }}")
	schema("player_movement", "Player movement", "The player started running or sprinting, or stopped.", true, 10*m, "{{ text }}")
	schema("player_building", "Player building", "The player went into a building or outside.", true, 10*m, "{{ text }}")
	schema("player_weapon", "Player weapon", "The player drew, put away or switched a weapon.", true, 10*m, "{{ text }}")
	schema("ext_interaction", "Ext interaction", "An interaction a mod detected and reported.", true, 10*m, "{{ text }}")
	schema("npc_name_learned", "Name learned", "Someone learned another person's name (heard it said, was told it).", true, 10*m, "{{ text }}", sf("name", "string", "whose name"), sf("how", "string", "where it came from"))
	schema("item_handed", "Handed over", "The player handed a companion something from their hand (the game's hand-over), from the companion menu or said in talk.", true, 10*m, "{{ text }}", sf("item", "string", ""), sf("via_menu", "bool", "from the companion menu (not said in talk)"))
	schema("hand_hold", "Holding hands", "The player took someone's hand (they walk hand in hand).", true, 10*m, "{{ text }}", sf("via_menu", "bool", "from the companion menu (not chosen in a line)"))
	schema("hand_hold_end", "Hands let go", "The player and someone stopped holding hands.", true, 10*m, "{{ text }}", sf("why", "string", ""))
	schema("paired_anim", "Two-person animation", "Two people did a two-person animation together (a hug, a kiss, a handshake...).", true, 10*m, "{{ text }}", sf("anim", "string", "which one"), sf("with_player", "bool", "one of them is the player"), sf("via_menu", "bool", "started from the companion menu (not chosen in a line)"))
	schema("money_sent", "Money sent", "Money changed hands on BuckMe.", true, 10*m, "{{ text }}", sf("amount", "number", "dollars"))
	schema("follower_changed", "Follower changed", "An NPC started or stopped following the player.", true, 10*m, "{{ text }}", sf("following", "bool", ""), sf("bodyguard", "bool", ""))
	schema("hotkey", "Hotkey", "A ViceNet hotkey was pressed (talk, push-to-talk, menu, GM).", false, 0, "{{ data.name }}", sf("name", "string", "hotkey name"))
	schema("omnisight", "Omnisight", "The vision model described the screen.", false, 0, "{{ data.description }}", sf("description", "string", ""))
	schema("memory_created", "Memory created", "An NPC formed a new memory.", false, 0, "{{ originator_name }} remembers: {{ data.content }}", sf("content", "string", ""), sf("importance", "number", "0-1"))
	schema("mod_event", "Mod event", "An event a mod sent through the ViceNet API (SkyrimNet's mod_event).", true, 5*m, "{{ text }}",
		sf("event_name", "string", "the mod's event name"), sf("str_arg", "string", ""), sf("num_arg", "number", ""), sf("sender_name", "string", "the mod"))
	schema("player_thoughts", "Player thought", "A thought generated for the player (trigger response).", false, 0, "{{ text }}", sf("dialogue", "string", ""))
	schema("npc_thoughts", "NPC thought", "A thought generated for an NPC (trigger response).", false, 0, "{{ text }}", sf("dialogue", "string", ""), sf("speaker", "string", ""))
	schema("diary_entry_created", "Diary entry", "An NPC wrote a diary entry.", false, 0, "{{ data.actor }} wrote in their diary", sf("actor", "string", ""), sf("entry_contents", "string", ""), sf("emotion", "string", ""), sf("importance_score", "number", ""))
	schema("persistent_generic", "Persistent event", "A lasting event (trigger response): becomes memories for the audience.", false, 0, "{{ text }}", sf("line", "string", ""))
	schema("outfit_changed", "Changed outfit", "Someone changed into a different outfit on purpose (ChangeOutfit) (2.1.8).", true, 6*m, "{{ text }}")
	schema("player_activity", "Player activity", "Something the player did: changed clothes, ate or drank, walked into a shop, got into another car, or a labelled activity script.", true, 6*m, "{{ text }}", sf("activity", "string", ""), sf("detail", "string", ""))
	schema("npc_persisted", "NPC persisted", "An NPC became a persistent character (contact, friendship).", false, 0, "{{ text }}", sf("vn_id", "string", "ViceNet ID"), sf("reason", "string", ""))
	schema("phone_message", "Text message", "A text between the player and a contact on the ViceNet phone.", false, 30*60000, "{{ text }}", sf("from", "string", "player or the NPC's vn_id"), sf("to", "string", ""), sf("text", "string", ""))
	schema("meeting_planned", "Meeting planned", "A contact agreed to meet the player somewhere (phone).", false, 60*60000, "{{ text }}", sf("vn_id", "string", ""), sf("place", "string", ""))
	schema("meeting_started", "Meeting", "A contact met the player at the agreed place.", false, 30*60000, "{{ text }}", sf("vn_id", "string", ""), sf("place", "string", ""))
	schema("npc_respawned", "NPC respawned", "A persistent NPC was brought back after the game despawned them.", false, 0, "{{ text }}", sf("vn_id", "string", ""))
	schema("location_change", "Location change", "The player moved to a new district or interior.", true, 10*m, "{{ text }}", sf("from_location", "string", ""), sf("to_location", "string", ""))
	schema("short_lived_event", "Short-lived event", "A custom short-lived event (RegisterShortLivedEvent).", true, 5*m, "{{ text }}")
	schema("direct_narration", "Direct narration", "A narration line was spoken (DirectNarration).", false, 0, "{{ text }}")
}

func kindToType(kind string) string {
	switch kind {
	case "wanted":
		return "wanted_level_changed"
	case "vehicle":
		return "player_vehicle"
	case "hurt":
		return "player_hurt"
	case "crash":
		return "vehicle_crash"
	case "threat":
		return "weapon_threat"
	case "random-event":
		return "random_event"
	case "weather":
		return "weather_change"
	}
	return strings.ReplaceAll(kind, "-", "_")
}

func registerEventSchema(sc EventSchema) error {
	if sc.Type == "" {
		return fmt.Errorf("eventType is required")
	}
	schemaMu.Lock()
	defer schemaMu.Unlock()
	if old := schemas[sc.Type]; old != nil && old.Source == "builtin" {
		return fmt.Errorf("%q is a built-in event type", sc.Type)
	}
	for k, t := range sc.FormatTemplates {
		if _, err := parseTemplate(k, t); err != nil {
			return err
		}
	}
	if sc.Source == "" {
		sc.Source = "api"
	}
	schemas[sc.Type] = &sc
	return nil
}

func schemaList() []*EventSchema {
	schemaMu.RLock()
	defer schemaMu.RUnlock()
	out := make([]*EventSchema, 0, len(schemas))
	for _, s := range schemas {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

func getSchema(t string) *EventSchema {
	schemaMu.RLock()
	defer schemaMu.RUnlock()
	return schemas[t]
}

// validateEventData checks required fields and simple types.
func validateEventData(t string, data map[string]any) []string {
	sc := getSchema(t)
	if sc == nil {
		return []string{"unknown event type " + t}
	}
	var errs []string
	for _, fd := range sc.Fields {
		v, ok := data[fd.Name]
		if !ok {
			if fd.Required {
				errs = append(errs, "missing "+fd.Name)
			}
			continue
		}
		switch fd.Type {
		case "number":
			switch v.(type) {
			case float64, int64, int, json.Number:
			default:
				errs = append(errs, fd.Name+" should be a number")
			}
		case "bool":
			if _, ok := v.(bool); !ok {
				errs = append(errs, fd.Name+" should be true/false")
			}
		}
	}
	return errs
}

// formatEvent writes an event with one of its schema's format templates.
func formatEvent(e Event, format string) string {
	sc := getSchema(e.Type)
	if sc != nil {
		if t := sc.FormatTemplates[format]; t != "" {
			if out, err := renderString(e.Type+"."+format, t, e.public()); err == nil && strings.TrimSpace(out) != "" {
				return strings.TrimSpace(out)
			}
		}
	}
	return e.Text
}

type EmitOpts struct {
	Text       string
	Importance int
	TTL        time.Duration
	ShortLived bool // store it so NPCs get it as recent context
	Source     string
}

// emitEvent creates an event of any type (built-in or registered) and dispatches it.
func emitEvent(typ string, data map[string]any, originator, target string, o EmitOpts) Event {
	if data == nil {
		data = map[string]any{}
	}
	if originator == "player" && target != "" {
		o.Text = hidePlayerName(o.Text, target)
	}
	if o.Importance == 0 {
		o.Importance = 2
	}
	if o.Source == "" {
		o.Source = "builtin"
	}
	sc := getSchema(typ)
	if o.TTL == 0 && sc != nil && sc.DefaultTTLMs > 0 {
		o.TTL = time.Duration(sc.DefaultTTLMs) * time.Millisecond
	}
	if o.TTL == 0 {
		o.TTL = 5 * time.Minute
	}
	data["originator"], data["target"] = originator, target
	if _, ok := data["originator_name"]; !ok {
		data["originator_name"] = nameOrEmpty(originator)
	}
	if _, ok := data["target_name"]; !ok {
		data["target_name"] = nameOrEmpty(target)
	}
	evMu.Lock()
	evID++
	e := Event{ID: evID, Time: time.Now(), Kind: typ, Type: typ, Data: data, Originator: originator, Target: target,
		Importance: o.Importance, Expires: time.Now().Add(o.TTL), ShortLived: o.ShortLived, Source: o.Source}
	evMu.Unlock()
	if o.Text != "" {
		e.Text = o.Text
	} else {
		e.Text = formatEvent(e, "compact")
	}
	data["text"] = e.Text
	data["importance"] = o.Importance
	if s := currentWorld(); s != nil {
		x, y, z, ok := posOf(originator)
		if !ok {
			x, y, z = s.Player.X, s.Player.Y, s.Player.Z
		}
		e.X, e.Y, e.Z = x, y, z
		if o.ShortLived {
			e.Witnesses = s.witnessesOf(x, y, z, 25+float64(o.Importance)*12)
		}
	}
	for _, a := range []string{originator, target} {
		if a != "" {
			e.Actors = append(e.Actors, a)
		}
	}
	if o.ShortLived {
		evMu.Lock()
		events = append(events, e)
		if len(events) > 300 {
			events = events[len(events)-300:]
		}
		evMu.Unlock()
		publish("event", "", e.Text, map[string]any{"kind": typ, "importance": o.Importance, "source": o.Source})
	}
	go noteTogether(e) // (2.1.90)
	go wmNote(e)       // (2.2.28)
	dispatchEvent(e)
	return e
}

// ---------------------------------------------------------------- the bus

var (
	busMu   sync.Mutex
	busSubs = map[chan Event]bool{}
)

func subscribeEvents() chan Event {
	ch := make(chan Event, 256)
	busMu.Lock()
	busSubs[ch] = true
	busMu.Unlock()
	return ch
}

func unsubscribeEvents(ch chan Event) {
	busMu.Lock()
	delete(busSubs, ch)
	busMu.Unlock()
}

func dispatchEvent(e Event) {
	busMu.Lock()
	for ch := range busSubs {
		select {
		case ch <- e:
		default:
		}
	}
	busMu.Unlock()
	logBus(e)
	b, _ := json.Marshal(map[string]any{"type": e.Type, "originator": e.Originator, "target": e.Target, "text": e.Text, "source": e.Source})
	docWrite("event", string(b))
	go memoryObserve(e)
	switch e.Type { // (2.2.41) a hangout's refreshments; (2.2.42) a purchase, or food handed over / eaten together
	case "player_bought", "item_given", "item_handed", "activity_recognized", "player_activity":
		go notePurchase(e)
	case "dialogue", "dialogue_player":
		bizNoteDialogue(e) // (2.2.44) a business visit's lines, by any of them
	}
	go relationsFromEvent(e)
	go fireTriggers(e)
}
