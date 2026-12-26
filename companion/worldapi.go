package main

// (2.2.56) The World Registry on the external mod API (/api/v1/...), with the API's usual conventions: JSON in
// and out, a mod names itself with the X-ViceNet-Mod header (or "modId" in the body). A change without a mod name
// is the player's own (the dashboard): it has the last word.
//
// Records a mod creates are its own (source mod:<name>); a change to anyone else's record is a field-level
// override, kept with the original value, removed again when the mod is.

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// callerMod: the mod making the call ("dashboard" when nobody says).
func callerMod(r *http.Request, body map[string]any) string {
	if m := strings.TrimSpace(r.Header.Get("X-ViceNet-Mod")); m != "" {
		return m
	}
	if body != nil {
		if m, ok := body["modId"].(string); ok && strings.TrimSpace(m) != "" {
			return strings.TrimSpace(m)
		}
	}
	return "dashboard"
}

func readMap(r *http.Request) (map[string]any, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	if len(strings.TrimSpace(string(b))) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// effectiveAll: every record of a type, as it is now (overrides applied), with where each came from.
func effectiveAll(typ string) []map[string]any {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	var ids []string
	switch typ {
	case "property":
		for id := range wr.Props {
			ids = append(ids, id)
		}
	case "organization":
		for id := range wr.Orgs {
			ids = append(ids, id)
		}
	case "government_office":
		for id := range wr.Offices {
			ids = append(ids, id)
		}
	case "actor":
		for id := range wr.Actors {
			ids = append(ids, id)
		}
	case "territory":
		for id := range wr.Terrs {
			ids = append(ids, id)
		}
	case "vehicle_profile":
		for id := range wr.VehProfiles {
			ids = append(ids, id)
		}
	case "affiliation":
		for id := range wr.Affils {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, effectiveMapLocked(typ, id))
	}
	return out
}

// effectiveMapLocked: one record as it is now, plus "_overrides" (who changed which fields) and readable names.
func effectiveMapLocked(typ, id string) map[string]any {
	var v any
	switch typ {
	case "property":
		var e WRProperty
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		m["ownerName"] = ownerWordsLocked(e)
		if o := wr.Orgs[e.ManagedBy]; o != nil {
			m["managedByName"] = o.Name
		}
		if a, ok := actorViewLocked(e.ResponsibleID); ok {
			m["responsibleName"] = a.Name
		}
		if o := wr.Orgs[e.OccupyingOrgID]; o != nil {
			m["occupyingOrganizationName"] = o.Name
		}
		v = m
	case "organization":
		var e WROrg
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		if a, ok := actorViewLocked(e.LeaderID); ok {
			m["leaderName"] = a.Name
		}
		if p := wr.Orgs[e.ParentID]; p != nil {
			m["parentName"] = p.Name
		}
		v = m
	case "government_office":
		var e WROffice
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		if a, ok := actorViewLocked(e.HolderID); ok {
			m["holderName"] = a.Name
			m["holderParty"] = partyOfLocked(e.HolderID)
		}
		if o := wr.Orgs[e.OrgID]; o != nil {
			m["organizationName"] = o.Name
		}
		if p := wr.Props[e.PropertyID]; p != nil {
			m["officePropertyName"] = p.Name
		}
		v = m
	case "actor":
		var e WRActor
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		m["name"] = e.Name()
		m["party"] = partyOfLocked(id)
		v = m
	case "territory":
		var e WRTerritory
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		if o := wr.Orgs[e.OrgID]; o != nil {
			m["organizationName"] = o.Name
		}
		v = m
	case "vehicle_profile":
		var e WRVehProfile
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		loadRuntimeData()
		var avail []string
		for _, md := range e.Models {
			if len(rtVehicles) == 0 || rtHas(modelKeyOf(md)) {
				avail = append(avail, md)
			}
		}
		m["availableModels"] = avail
		v = m
	case "affiliation":
		var e WRAffiliation
		effectiveLocked(typ, id, &e)
		m := toMap(e)
		if a, ok := actorViewLocked(e.ActorID); ok {
			m["actorName"] = a.Name
		}
		if o := wr.Orgs[e.OrgID]; o != nil {
			m["organizationName"] = o.Name
		}
		v = m
	}
	m, _ := v.(map[string]any)
	if m == nil {
		return nil
	}
	var ovs []map[string]any
	for _, o := range overridesForLocked(typ, id) {
		ovs = append(ovs, map[string]any{"modId": o.ModID, "fields": o.Fields, "original": o.Original, "priority": o.Priority, "rank": overrideRankLocked(o), "timestamp": o.At, "revision": o.Revision, "persistent": o.Persistent})
	}
	if ovs == nil {
		ovs = []map[string]any{}
	}
	m["_overrides"] = ovs
	return m
}

func filterRecords(l []map[string]any, r *http.Request, keys ...string) []map[string]any {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var out []map[string]any
	for _, m := range l {
		ok := true
		for _, k := range keys {
			want := r.URL.Query().Get(k)
			if want == "" {
				continue
			}
			got := fmt.Sprint(m[k])
			if k == "type" && want == "gang" {
				if !isGangType(got) {
					ok = false
				}
				continue
			}
			if !strings.EqualFold(got, want) {
				ok = false
			}
		}
		if ok && q != "" {
			b, _ := json.Marshal(m)
			if !strings.Contains(strings.ToLower(string(b)), q) {
				ok = false
			}
		}
		if ok {
			out = append(out, m)
		}
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

// createRecord: a new record from a mod or the player (its source is theirs). The ID may be given.
func createRecord(typ string, body map[string]any, mod string) (string, error) {
	worldEnsure()
	src := "player"
	if mod != "dashboard" {
		src = "mod:" + mod
	}
	delete(body, "modId")
	b, _ := json.Marshal(body)
	wrMu.Lock()
	defer wrMu.Unlock()
	idOf := func(given, prefix string) (string, error) {
		given = strings.TrimSpace(given)
		if given == "" {
			return wrNewIDLocked(prefix), nil
		}
		if wrBaseLocked(typ, given) != nil {
			return "", fmt.Errorf("%s %q exists already: change it with PATCH (a field-level override)", typ, given)
		}
		return given, nil
	}
	var id string
	var err error
	switch typ {
	case "property":
		var p WRProperty
		if err = json.Unmarshal(b, &p); err != nil {
			return "", err
		}
		if id, err = idOf(p.ID, "prop"); err != nil {
			return "", err
		}
		p.ID, p.Source, p.Persistent, p.CreatedAt = id, src, true, wrNow()
		if p.OwnerType == "" {
			p.OwnerType = "unknown"
		}
		if p.OwnerID != "" && !actorExistsLocked(p.OwnerID) && wr.Orgs[p.OwnerID] == nil {
			return "", fmt.Errorf("ownerId %q doesn't exist", p.OwnerID)
		}
		p.OwnerConfirmed = p.OwnerID != ""
		if p.X == 0 && p.Y == 0 {
			if s := currentWorld(); s != nil {
				p.X, p.Y, p.Z = s.Player.X, s.Player.Y, s.Player.Z // where the player is
			}
		}
		if p.District == "" && (p.X != 0 || p.Y != 0) {
			p.District = districtAt(p.X, p.Y)
		}
		wr.Props[id] = &p
		go worldEvent("property.registered", map[string]any{"propertyId": id, "source": src}, "")
	case "organization":
		var o WROrg
		if err = json.Unmarshal(b, &o); err != nil {
			return "", err
		}
		if strings.TrimSpace(o.Name) == "" || o.Type == "" {
			return "", fmt.Errorf("name and type are needed")
		}
		if id, err = idOf(o.ID, "org"); err != nil {
			return "", err
		}
		// the game's own gangs are never registered twice
		for _, g := range o.NativeGroups {
			for _, x := range wr.Orgs {
				if x.Source == "native_game" {
					for _, xg := range x.NativeGroups {
						if strings.EqualFold(xg, g) {
							return "", fmt.Errorf("the game's gang %s is %s already: map to it (PATCH %s) instead of making another", g, x.ID, x.ID)
						}
					}
				}
			}
		}
		o.ID, o.Source = id, src
		if o.Roles == nil {
			o.Roles = map[string]string{}
		}
		if o.LeaderID != "" && !actorExistsLocked(o.LeaderID) {
			return "", fmt.Errorf("leaderId %q doesn't exist", o.LeaderID)
		}
		if o.ParentID != "" && wr.Orgs[o.ParentID] == nil {
			return "", fmt.Errorf("parentOrganizationId %q doesn't exist", o.ParentID)
		}
		wr.Orgs[id] = &o
		go worldEvent("organization.registered", map[string]any{"organizationId": id, "type": o.Type, "source": src}, "")
		if o.Type == "political_party" {
			go worldEvent("politics.party_registered", map[string]any{"partyId": id, "source": src}, "")
		}
	case "government_office":
		var o WROffice
		if err = json.Unmarshal(b, &o); err != nil {
			return "", err
		}
		if o.Title == "" || wr.Orgs[o.OrgID] == nil {
			return "", fmt.Errorf("title and an existing organizationId are needed")
		}
		if id, err = idOf(o.ID, "office"); err != nil {
			return "", err
		}
		o.ID = id
		if _, has := body["unique"]; !has {
			o.Unique = true
		}
		wr.Offices[id] = &o
		if o.HolderID != "" {
			if e := officeConflictLocked(id, o.HolderID); e != nil {
				delete(wr.Offices, id)
				return "", e
			}
		}
		go worldEvent("government.office_created", map[string]any{"officeId": id, "source": src}, "")
	case "territory":
		var t WRTerritory
		if err = json.Unmarshal(b, &t); err != nil {
			return "", err
		}
		if wr.Orgs[t.OrgID] == nil {
			return "", fmt.Errorf("an existing organizationId is needed")
		}
		if id, err = idOf(t.ID, "terr"); err != nil {
			return "", err
		}
		t.ID, t.Source = id, src
		if t.R <= 0 {
			t.R = 200
		}
		if t.X == 0 && t.Y == 0 {
			if s := currentWorld(); s != nil {
				t.X, t.Y = s.Player.X, s.Player.Y
			}
		}
		if t.District == "" && (t.X != 0 || t.Y != 0) {
			t.District = districtAt(t.X, t.Y)
		}
		wr.Terrs[id] = &t
		go worldEvent("organization.territory_registered", map[string]any{"territoryId": id, "organizationId": t.OrgID, "source": src}, "")
	case "vehicle_profile":
		var v WRVehProfile
		if err = json.Unmarshal(b, &v); err != nil {
			return "", err
		}
		if len(v.Models) == 0 {
			return "", fmt.Errorf("models are needed (the game's model names)")
		}
		if id, err = idOf(v.ID, "veh"); err != nil {
			return "", err
		}
		v.ID, v.Source = id, src
		wr.VehProfiles[id] = &v
	case "actor":
		var a WRActor
		if err = json.Unmarshal(b, &a); err != nil {
			return "", err
		}
		if strings.TrimSpace(a.First) == "" {
			return "", fmt.Errorf("firstName is needed")
		}
		if id, err = idOf(a.ID, "wa"); err != nil {
			return "", err
		}
		a.ID, a.Source, a.Status = id, src, "active"
		wr.Actors[id] = &a
	default:
		return "", fmt.Errorf("records of type %s are made by their own endpoints", typ)
	}
	saveWorldLocked()
	return id, nil
}

// deleteRecord: only a record the caller made (the player can delete what the player or ViceNet made by
// guesswork; the core definitions and the game's own records are restored, never deleted).
func deleteRecord(typ, id, mod string) error {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	src := ""
	switch typ {
	case "property":
		if p := wr.Props[id]; p != nil {
			src = p.Source
		}
	case "territory":
		if t := wr.Terrs[id]; t != nil {
			src = t.Source
		}
	case "organization":
		if o := wr.Orgs[id]; o != nil {
			src = o.Source
		}
	}
	if src == "" {
		return fmt.Errorf("no %s %q", typ, id)
	}
	mine := src == "mod:"+mod || (mod == "dashboard" && (src == "player" || src == "procedural" || src == "observed"))
	if !mine {
		return fmt.Errorf("%s %q is %s's: it can be changed (PATCH) but not deleted", typ, id, src)
	}
	switch typ {
	case "property":
		delete(wr.Props, id)
	case "territory":
		delete(wr.Terrs, id)
	case "organization":
		delete(wr.Orgs, id)
	}
	for k, o := range wr.Overrides {
		if o.RecordType == typ && o.RecordID == id {
			delete(wr.Overrides, k)
		}
	}
	saveWorldLocked()
	return nil
}

func pathRecordHandlers(h func(string, func(http.ResponseWriter, *http.Request)), base, typ, idParam string, keys ...string) {
	h("GET "+base, func(w http.ResponseWriter, r *http.Request) { ok(w, filterRecords(effectiveAll(typ), r, keys...)) })
	h("GET "+base+"/{"+idParam+"}", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		m := effectiveMapLocked(typ, r.PathValue(idParam))
		wrMu.Unlock()
		if m == nil {
			fail(w, 404, "no such "+typ)
			return
		}
		ok(w, m)
	})
	h("POST "+base, func(w http.ResponseWriter, r *http.Request) {
		body, err := readMap(r)
		if err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := callerMod(r, body)
		id, err := createRecord(typ, body, mod)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		noteMod(mod)
		ok(w, map[string]any{"ok": true, "id": id})
	})
	h("PATCH "+base+"/{"+idParam+"}", func(w http.ResponseWriter, r *http.Request) {
		body, err := readMap(r)
		if err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := callerMod(r, body)
		delete(body, "modId")
		pr := 100
		if p, isN := body["priority"].(float64); isN {
			pr = int(p)
			delete(body, "priority")
		}
		persist := true
		if p, isB := body["persistent"].(bool); isB {
			persist = p
			delete(body, "persistent")
		}
		if f, isM := body["fields"].(map[string]any); isM { // {"fields": {...}} or the fields themselves
			body = f
		}
		id := r.PathValue(idParam)
		if typ == "government_office" {
			if h, isS := body["holderId"].(string); isS {
				if err := assignOffice(id, h, mod); err != nil {
					fail(w, 400, err.Error())
					return
				}
				delete(body, "holderId")
				if len(body) == 0 {
					ok(w, nil)
					return
				}
			}
		}
		o, err := wrSetOverride(mod, typ, id, body, pr, persist)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		noteMod(mod)
		ok(w, o)
	})
}

func qf(r *http.Request, k string) float64 {
	v, _ := strconv.ParseFloat(r.URL.Query().Get(k), 64)
	return v
}

// apiWorld: every World Registry endpoint.
func apiWorld(h func(string, func(http.ResponseWriter, *http.Request))) {
	// ---- properties
	h("GET /api/v1/properties/nearby", func(w http.ResponseWriter, r *http.Request) {
		x, y, rad := qf(r, "x"), qf(r, "y"), qf(r, "r")
		if x == 0 && y == 0 {
			if s := currentWorld(); s != nil {
				x, y = s.Player.X, s.Player.Y
			}
		}
		if rad <= 0 {
			rad = 200
		}
		// the place where you are gets its property made now (its owner decided), the rest as registered
		if pl, d := nearestPlace(x, y); pl.Name != "" && d < 80 {
			propertyAt(pl.X, pl.Y, pl.Name, 40)
		}
		var out []map[string]any
		for _, m := range effectiveAll("property") {
			px, _ := m["x"].(float64)
			py, _ := m["y"].(float64)
			if d := math.Hypot(px-x, py-y); (px != 0 || py != 0) && d <= rad {
				m["distance"] = math.Round(d)
				out = append(out, m)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["distance"].(float64) < out[j]["distance"].(float64) })
		ok(w, orEmptyMaps(out))
	})
	pathRecordHandlers(h, "/api/v1/properties", "property", "propertyId", "ownerType", "ownerId", "propertyType", "district", "source", "managedBy")
	h("DELETE /api/v1/properties/{propertyId}", func(w http.ResponseWriter, r *http.Request) {
		if err := deleteRecord("property", r.PathValue("propertyId"), callerMod(r, nil)); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/properties/{propertyId}/owner", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var p WRProperty
		if !effectiveLocked("property", r.PathValue("propertyId"), &p) {
			fail(w, 404, "no such property")
			return
		}
		out := map[string]any{"ownerType": p.OwnerType, "ownerId": p.OwnerID, "owner": ownerWordsLocked(p), "managedBy": p.ManagedBy, "responsibleActorId": p.ResponsibleID, "confirmed": p.OwnerConfirmed, "source": p.Source}
		if o := wr.Orgs[p.ManagedBy]; o != nil {
			out["managedByName"] = o.Name
		}
		if a, ok := actorViewLocked(p.ResponsibleID); ok {
			out["responsible"] = a
		}
		ok(w, out)
	})
	h("GET /api/v1/properties/{propertyId}/occupants", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var p WRProperty
		if !effectiveLocked("property", r.PathValue("propertyId"), &p) {
			fail(w, 404, "no such property")
			return
		}
		var l []ActorView
		for _, id := range p.OccupantIDs {
			if v, ok := actorViewLocked(id); ok {
				l = append(l, v)
			}
		}
		if l == nil {
			l = []ActorView{}
		}
		ok(w, map[string]any{"occupants": l, "occupyingOrganizationId": p.OccupyingOrgID})
	})
	h("POST /api/v1/properties/{propertyId}/ownership", func(w http.ResponseWriter, r *http.Request) {
		body, err := readMap(r)
		if err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := callerMod(r, body)
		id := r.PathValue("propertyId")
		f := map[string]any{}
		for _, k := range []string{"ownerType", "ownerId", "managedBy", "responsibleActorId", "propertyManagerId", "occupyingOrganizationId", "influencingOrganizationIds", "associatedBusinessId", "access"} {
			if v, has := body[k]; has {
				f[k] = v
			}
		}
		if _, has := f["ownerId"]; has {
			f["ownerConfirmed"] = true
		}
		worldEnsure()
		wrMu.Lock()
		var before WRProperty
		effectiveLocked("property", id, &before)
		wrMu.Unlock()
		if _, err := wrSetOverride(mod, "property", id, f, 100, true); err != nil {
			fail(w, 400, err.Error())
			return
		}
		if o, has := f["ownerId"].(string); has && o != before.OwnerID {
			worldEvent("property.owner_changed", map[string]any{"propertyId": id, "from": before.OwnerID, "to": o, "by": mod}, "")
			worldEvent("organization.property_released", map[string]any{"propertyId": id, "organizationId": before.OwnerID}, "")
			worldEvent("organization.property_acquired", map[string]any{"propertyId": id, "organizationId": o}, "")
		}
		if m, has := f["managedBy"].(string); has && m != before.ManagedBy {
			worldEvent("property.management_changed", map[string]any{"propertyId": id, "managedBy": m}, "")
		}
		if a, has := f["access"].(string); has && a != before.Access {
			worldEvent("property.classification_changed", map[string]any{"propertyId": id, "access": a}, "")
		}
		ok(w, nil)
	})
	h("POST /api/v1/properties/{propertyId}/occupants", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Add    []string `json:"add"`
			Remove []string `json:"remove"`
			ModID  string   `json:"modId"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := callerMod(r, map[string]any{"modId": in.ModID})
		id := r.PathValue("propertyId")
		worldEnsure()
		wrMu.Lock()
		var p WRProperty
		found := effectiveLocked("property", id, &p)
		wrMu.Unlock()
		if !found {
			fail(w, 404, "no such property")
			return
		}
		set := map[string]bool{}
		for _, o := range p.OccupantIDs {
			set[o] = true
		}
		for _, a := range in.Add {
			set[a] = true
		}
		for _, a := range in.Remove {
			delete(set, a)
		}
		var l []any
		for k := range set {
			l = append(l, k)
		}
		if l == nil {
			l = []any{}
		}
		if _, err := wrSetOverride(mod, "property", id, map[string]any{"occupantIds": l}, 100, true); err != nil {
			fail(w, 400, err.Error())
			return
		}
		for _, a := range in.Add {
			worldEvent("property.occupant_added", map[string]any{"propertyId": id, "actorId": a}, "")
		}
		for _, a := range in.Remove {
			worldEvent("property.occupant_removed", map[string]any{"propertyId": id, "actorId": a}, "")
		}
		ok(w, nil)
	})

	// ---- organizations (gangs and crews too: ?type=gang)
	pathRecordHandlers(h, "/api/v1/organizations", "organization", "organizationId", "type", "source", "parentOrganizationId", "jurisdiction")
	h("DELETE /api/v1/organizations/{organizationId}", func(w http.ResponseWriter, r *http.Request) {
		if err := deleteRecord("organization", r.PathValue("organizationId"), callerMod(r, nil)); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/organizations/{organizationId}/members", func(w http.ResponseWriter, r *http.Request) {
		ok(w, orEmptyMembers(orgMembers(r.PathValue("organizationId"), 0)))
	})
	h("POST /api/v1/organizations/{organizationId}/members", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ActorID string `json:"actorId"`
			Role    string `json:"role"`
			Kind    string `json:"kind"`
			ModID   string `json:"modId"`
		}
		if readJSON(r, &in) != nil || in.ActorID == "" {
			fail(w, 400, "actorId is needed")
			return
		}
		mod := callerMod(r, map[string]any{"modId": in.ModID})
		src := map[bool]string{true: "player", false: "mod:" + mod}[mod == "dashboard"]
		a, err := addAffiliation(in.ActorID, r.PathValue("organizationId"), in.Kind, in.Role, src)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, a)
	})
	h("PATCH /api/v1/organizations/{organizationId}/members/{actorId}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Role string `json:"role"`
		}
		_ = readJSON(r, &in)
		org, actor := r.PathValue("organizationId"), r.PathValue("actorId")
		worldEnsure()
		wrMu.Lock()
		var hit *WRAffiliation
		for _, a := range wr.Affils {
			if a.OrgID == org && a.ActorID == actor && a.Ended == "" {
				hit = a
			}
		}
		if hit == nil {
			wrMu.Unlock()
			fail(w, 404, "they're not a member (add them with POST .../members)")
			return
		}
		hit.Role = in.Role
		if o := wr.Orgs[org]; o != nil {
			o.Roles[actor] = in.Role
		}
		saveWorldLocked()
		wrMu.Unlock()
		worldEvent("organization.member_role_changed", map[string]any{"organizationId": org, "actorId": actor, "role": in.Role}, "")
		ok(w, nil)
	})
	h("DELETE /api/v1/organizations/{organizationId}/members/{actorId}", func(w http.ResponseWriter, r *http.Request) {
		org, actor := r.PathValue("organizationId"), r.PathValue("actorId")
		worldEnsure()
		wrMu.Lock()
		var id string
		for _, a := range wr.Affils {
			if a.OrgID == org && a.ActorID == actor && a.Ended == "" {
				id = a.ID
			}
		}
		wrMu.Unlock()
		if id == "" || !endAffiliation(id) {
			fail(w, 404, "not a member")
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/organizations/{organizationId}/properties", func(w http.ResponseWriter, r *http.Request) {
		org := r.PathValue("organizationId")
		var out []map[string]any
		for _, m := range effectiveAll("property") {
			if m["ownerId"] == org || m["managedBy"] == org || m["occupyingOrganizationId"] == org {
				out = append(out, m)
			} else if l, isL := m["influencingOrganizationIds"].([]any); isL {
				for _, x := range l {
					if x == org {
						out = append(out, m)
					}
				}
			}
		}
		ok(w, orEmptyMaps(out))
	})
	h("GET /api/v1/organizations/{organizationId}/hierarchy", func(w http.ResponseWriter, r *http.Request) {
		ok(w, orgHierarchy(r.PathValue("organizationId"), 0))
	})
	h("GET /api/v1/organizations/{organizationId}/relationships", func(w http.ResponseWriter, r *http.Request) {
		org := r.PathValue("organizationId")
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var out []WRRel
		for _, x := range wr.Rels {
			if x.Src == org || x.Tgt == org {
				out = append(out, *x)
			}
		}
		if out == nil {
			out = []WRRel{}
		}
		ok(w, out)
	})
	h("POST /api/v1/organizations/{organizationId}/relationships", func(w http.ResponseWriter, r *http.Request) {
		var in WRRel
		var mod struct {
			ModID string `json:"modId"`
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		_ = json.Unmarshal(b, &in)
		_ = json.Unmarshal(b, &mod)
		in.Src = r.PathValue("organizationId")
		if err := setOrgRelationship(in, callerMod(r, map[string]any{"modId": mod.ModID})); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/organizations/{organizationId}/territories", func(w http.ResponseWriter, r *http.Request) {
		org := r.PathValue("organizationId")
		var out []map[string]any
		for _, m := range effectiveAll("territory") {
			if m["organizationId"] == org {
				out = append(out, m)
			}
		}
		ok(w, orEmptyMaps(out))
	})
	h("GET /api/v1/organizations/{organizationId}/vehicle-profile", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var o WROrg
		if !effectiveLocked("organization", r.PathValue("organizationId"), &o) {
			fail(w, 404, "no such organization")
			return
		}
		if o.VehicleProfile == "" {
			ok(w, map[string]any{"profileId": nil})
			return
		}
		ok(w, effectiveMapLocked("vehicle_profile", o.VehicleProfile))
	})
	h("POST /api/v1/organizations/{organizationId}/leader", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			LeaderID string `json:"leaderId"`
			ModID    string `json:"modId"`
		}
		_ = readJSON(r, &in)
		if err := setOrgLeader(r.PathValue("organizationId"), in.LeaderID, callerMod(r, map[string]any{"modId": in.ModID})); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})

	// ---- government offices
	pathRecordHandlers(h, "/api/v1/government/offices", "government_office", "officeId", "organizationId", "jurisdiction", "kind")
	h("POST /api/v1/government/offices/{officeId}/assign", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			HolderID string `json:"holderId"`
			ModID    string `json:"modId"`
		}
		_ = readJSON(r, &in)
		if err := assignOffice(r.PathValue("officeId"), in.HolderID, callerMod(r, map[string]any{"modId": in.ModID})); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/government/departments", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, m := range effectiveAll("organization") {
			if t := fmt.Sprint(m["type"]); t == "government" || t == "government_department" {
				out = append(out, m)
			}
		}
		ok(w, orEmptyMaps(out))
	})

	// ---- politics
	h("GET /api/v1/politics/parties", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, m := range effectiveAll("organization") {
			if m["type"] == "political_party" {
				out = append(out, m)
			}
		}
		ok(w, orEmptyMaps(out))
	})
	h("GET /api/v1/politics/parties/{partyId}", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		m := effectiveMapLocked("organization", r.PathValue("partyId"))
		wrMu.Unlock()
		if m == nil || m["type"] != "political_party" {
			fail(w, 404, "no such party")
			return
		}
		ok(w, m)
	})
	h("POST /api/v1/politics/parties", func(w http.ResponseWriter, r *http.Request) {
		body, err := readMap(r)
		if err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		body["type"] = "political_party"
		mod := callerMod(r, body)
		id, err := createRecord("organization", body, mod)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]any{"ok": true, "id": id})
	})
	h("PATCH /api/v1/politics/parties/{partyId}", func(w http.ResponseWriter, r *http.Request) {
		body, err := readMap(r)
		if err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := callerMod(r, body)
		delete(body, "modId")
		if l, has := body["stateChairId"].(string); has {
			delete(body, "stateChairId")
			if err := setOrgLeader(r.PathValue("partyId"), l, mod); err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
		if len(body) > 0 {
			if _, err := wrSetOverride(mod, "organization", r.PathValue("partyId"), body, 100, true); err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
		ok(w, nil)
	})
	h("GET /api/v1/politics/parties/{partyId}/members", func(w http.ResponseWriter, r *http.Request) {
		ok(w, orEmptyMembers(orgMembers(r.PathValue("partyId"), 0)))
	})

	// ---- an actor's memberships, offices, properties
	h("GET /api/v1/actors/{actorId}/affiliations", func(w http.ResponseWriter, r *http.Request) {
		ok(w, actorAffiliations(r.PathValue("actorId")))
	})
	h("GET /api/v1/actors/{actorId}/organizations", func(w http.ResponseWriter, r *http.Request) {
		ok(w, actorAffiliations(r.PathValue("actorId")))
	})
	h("GET /api/v1/actors/{actorId}/organization-role", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, a := range actorAffiliations(r.PathValue("actorId")) {
			out = append(out, map[string]any{"organizationId": a.OrgID, "role": a.Role, "kind": a.Kind})
		}
		ok(w, orEmptyMaps(out))
	})
	h("POST /api/v1/actors/{actorId}/affiliations", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			OrgID string `json:"organizationId"`
			Kind  string `json:"kind"`
			Role  string `json:"role"`
			ModID string `json:"modId"`
		}
		if readJSON(r, &in) != nil || in.OrgID == "" {
			fail(w, 400, "organizationId is needed")
			return
		}
		mod := callerMod(r, map[string]any{"modId": in.ModID})
		src := map[bool]string{true: "player", false: "mod:" + mod}[mod == "dashboard"]
		a, err := addAffiliation(wrActorRef(r.PathValue("actorId")), in.OrgID, in.Kind, in.Role, src)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, a)
	})
	h("DELETE /api/v1/actors/{actorId}/affiliations/{affiliationId}", func(w http.ResponseWriter, r *http.Request) {
		if !endAffiliation(r.PathValue("affiliationId")) {
			fail(w, 404, "no such membership")
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/actors/{actorId}/properties", func(w http.ResponseWriter, r *http.Request) {
		ok(w, actorProperties(r.PathValue("actorId")))
	})
	h("GET /api/v1/actors/{actorId}/world", func(w http.ResponseWriter, r *http.Request) {
		ok(w, actorWorld(r.PathValue("actorId")))
	})

	// ---- territories
	h("GET /api/v1/territories/nearby", func(w http.ResponseWriter, r *http.Request) {
		x, y := qf(r, "x"), qf(r, "y")
		if x == 0 && y == 0 {
			if s := currentWorld(); s != nil {
				x, y = s.Player.X, s.Player.Y
			}
		}
		var out []map[string]any
		for _, m := range effectiveAll("territory") {
			tx, _ := m["x"].(float64)
			ty, _ := m["y"].(float64)
			tr, _ := m["radius"].(float64)
			if d := math.Hypot(tx-x, ty-y); d <= tr+200 {
				m["distance"] = math.Round(d)
				out = append(out, m)
			}
		}
		ok(w, orEmptyMaps(out))
	})
	pathRecordHandlers(h, "/api/v1/territories", "territory", "territoryId", "organizationId", "district", "kind", "source")
	h("DELETE /api/v1/territories/{territoryId}", func(w http.ResponseWriter, r *http.Request) {
		if err := deleteRecord("territory", r.PathValue("territoryId"), callerMod(r, nil)); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})

	// ---- vehicle profiles
	pathRecordHandlers(h, "/api/v1/vehicle-profiles", "vehicle_profile", "profileId")

	// ---- lightweight people
	pathRecordHandlers(h, "/api/v1/world/actors", "actor", "actorId", "occupation", "organizationId", "status")
	h("POST /api/v1/world/actors/{actorId}/resolve", func(w http.ResponseWriter, r *http.Request) {
		vn, err := wrResolveActor(r.PathValue("actorId"), "asked for through the API")
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]any{"ok": true, "vnId": vn})
	})

	// ---- world context
	h("GET /api/v1/world/context", func(w http.ResponseWriter, r *http.Request) {
		x, y := qf(r, "x"), qf(r, "y")
		actor := r.URL.Query().Get("actor")
		if (x == 0 && y == 0) && actor != "" {
			if px, py, _, okp := posOf(actor); okp {
				x, y = px, py
			}
		}
		if x == 0 && y == 0 {
			if s := currentWorld(); s != nil {
				x, y = s.Player.X, s.Player.Y
			}
		}
		ok(w, wrContext(x, y, actor, qf(r, "r")))
	})
	h("GET /api/v1/world/context/nearby", func(w http.ResponseWriter, r *http.Request) {
		s := currentWorld()
		if s == nil {
			fail(w, 409, "the game isn't connected")
			return
		}
		ok(w, wrContext(s.Player.X, s.Player.Y, "", qf(r, "r")))
	})

	// ---- providers, overrides, authority
	h("GET /api/v1/world/providers", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var out []map[string]any
		for _, p := range wr.Providers {
			n := 0
			for _, o := range wr.Overrides {
				if strings.EqualFold(o.ModID, p.ModID) {
					n++
				}
			}
			m := toMap(p)
			m["overrides"] = n
			out = append(out, m)
		}
		sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["modId"]) < fmt.Sprint(out[j]["modId"]) })
		ok(w, map[string]any{"providers": orEmptyMaps(out), "authoritative": wr.Authority})
	})
	h("POST /api/v1/world/providers", func(w http.ResponseWriter, r *http.Request) {
		var in WRProvider
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		if in.ModID == "" {
			in.ModID = r.Header.Get("X-ViceNet-Mod")
		}
		p, err := registerProvider(in)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		noteMod(p.ModID)
		ok(w, p)
	})
	h("DELETE /api/v1/world/providers/{modId}", func(w http.ResponseWriter, r *http.Request) {
		if !removeProvider(r.PathValue("modId"), r.URL.Query().Get("purge") == "1") {
			fail(w, 404, "no such provider (and no overrides from it)")
			return
		}
		ok(w, nil)
	})
	h("POST /api/v1/world/providers/{modId}/approve", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Approved bool `json:"approved"`
		}
		_ = readJSON(r, &in)
		worldEnsure()
		wrMu.Lock()
		p := wr.Providers[strings.ToLower(r.PathValue("modId"))]
		if p != nil {
			p.Approved = in.Approved
			if in.Approved {
				p.Removed = false
			}
			saveWorldLocked()
		}
		wrMu.Unlock()
		if p == nil {
			fail(w, 404, "no such provider")
			return
		}
		ok(w, nil)
	})
	h("GET /api/v1/world/overrides", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var out []map[string]any
		for _, o := range wr.Overrides {
			m := toMap(o)
			m["rank"] = overrideRankLocked(o)
			if p := wr.Providers[strings.ToLower(o.ModID)]; p != nil && p.Removed {
				m["inactive"] = true
			}
			out = append(out, m)
		}
		sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["overrideId"]) < fmt.Sprint(out[j]["overrideId"]) })
		ok(w, orEmptyMaps(out))
	})
	h("POST /api/v1/world/overrides", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ModID      string         `json:"modId"`
			RecordType string         `json:"recordType"`
			RecordID   string         `json:"recordId"`
			Fields     map[string]any `json:"fields"`
			Priority   int            `json:"priority"`
			Persistent *bool          `json:"persistent"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := callerMod(r, map[string]any{"modId": in.ModID})
		persist := in.Persistent == nil || *in.Persistent
		if in.RecordType == "government_office" {
			if hId, isS := in.Fields["holderId"].(string); isS {
				if err := assignOffice(in.RecordID, hId, mod); err != nil {
					fail(w, 400, err.Error())
					return
				}
				delete(in.Fields, "holderId")
				if len(in.Fields) == 0 {
					ok(w, nil)
					return
				}
			}
		}
		o, err := wrSetOverride(mod, in.RecordType, in.RecordID, in.Fields, in.Priority, persist)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, o)
	})
	h("DELETE /api/v1/world/overrides", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if !wrRemoveOverride(firstNonEmpty(q.Get("modId"), "dashboard"), q.Get("recordType"), q.Get("recordId")) {
			fail(w, 404, "no such override")
			return
		}
		ok(w, nil)
	})
	h("POST /api/v1/world/authority", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key   string `json:"key"` // "government_office:office_leonida_governor" or a domain ("government.offices")
			ModID string `json:"modId"`
		}
		if readJSON(r, &in) != nil || in.Key == "" {
			fail(w, 400, "key is needed")
			return
		}
		setAuthority(in.Key, in.ModID)
		ok(w, nil)
	})
	h("GET /api/v1/world/conflicts", func(w http.ResponseWriter, r *http.Request) { ok(w, worldConflicts()) })
	h("GET /api/v1/world/history", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		l := append([]WRHistory(nil), wr.History...)
		if l == nil {
			l = []WRHistory{}
		}
		ok(w, l)
	})
	h("GET /api/v1/world/events", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, t := range worldEventTpls {
			needs := worldEventKind[t.ID]
			if needs == "" && len(t.Offices) > 0 {
				needs = "office"
			} else if needs == "" && t.Gang {
				needs = "gang"
			}
			out = append(out, map[string]any{"id": t.ID, "name": t.Name, "category": t.Category, "blocks": t.Blocks, "visit": t.Encounter, "available": checkTemplateBlocks(t.Blocks) == nil,
				"needs": needs, "offices": t.Offices, "followUpOnly": needs == "purchase", "recent": worldEventRecent(t.ID)})
		}
		ok(w, out)
	})
	// (2.2.58) template, giver, the person, property and organization it's about; mode offer (texted) or start
	// (taken on at once; a visit always comes in person). The checks are the same as ever (no cooldown for a test).
	type wevIn struct {
		Template       string `json:"template"`
		GiverID        string `json:"giverId"`
		TargetActorID  string `json:"targetActorId"`
		PropertyID     string `json:"propertyId"`
		OrganizationID string `json:"organizationId"`
		Mode           string `json:"mode"`
		Category       string `json:"category"`
	}
	opts := func(in wevIn) worldEventOpts {
		g := in.GiverID
		if g != "" {
			if n, found := apiPerson(g); found {
				g = n.Key
			}
		}
		return worldEventOpts{Template: in.Template, GiverKey: g, TargetID: in.TargetActorID, PropertyID: in.PropertyID, OrgID: in.OrganizationID, Start: in.Mode == "start", Category: in.Category}
	}
	h("POST /api/v1/world/events", func(w http.ResponseWriter, r *http.Request) {
		var in wevIn
		_ = readJSON(r, &in)
		id, err := runWorldEventOpts(opts(in))
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"ok": true, "questId": id})
	})
	h("POST /api/v1/world/events/preview", func(w http.ResponseWriter, r *http.Request) {
		var in wevIn
		_ = readJSON(r, &in)
		o := opts(in)
		o.Preview = true
		p, err := planWorldEvent(o)
		if err != nil {
			ok(w, map[string]any{"ok": false, "reason": err.Error()})
			return
		}
		var props []map[string]any
		for _, id := range p.Properties {
			if pr, found := propertyByID(id); found {
				worldEnsure()
				wrMu.Lock()
				owner := ownerWordsLocked(pr)
				wrMu.Unlock()
				props = append(props, map[string]any{"propertyId": id, "name": pr.Name, "place": pr.Place, "owner": owner, "access": pr.Access})
			}
		}
		delivery := "phone offer"
		switch {
		case p.Encounter:
			delivery = "they come to you in person"
		case in.Mode == "start":
			delivery = "offered and taken on at once"
		}
		ok(w, map[string]any{"ok": true, "plan": p, "properties": orEmptyMaps(props), "objectives": len(p.Blocks), "delivery": delivery})
	})
	h("GET /api/v1/world/followups", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		out := []WRFollowUp{}
		for _, id := range sortedFollowUpIDsLocked() {
			out = append(out, *wr.FollowUps[id])
		}
		wrMu.Unlock()
		ok(w, out)
	})
	h("POST /api/v1/world/properties/{id}/confirm-player-owner", func(w http.ResponseWriter, r *http.Request) {
		if err := confirmPlayerOwnership(r.PathValue("id"), "player_confirmed"); err != nil {
			fail(w, 404, err.Error())
			return
		}
		ok(w, map[string]any{"ok": true})
	})
	h("GET /api/v1/world/summary", func(w http.ResponseWriter, r *http.Request) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		ok(w, map[string]any{"properties": len(wr.Props), "organizations": len(wr.Orgs), "offices": len(wr.Offices), "actors": len(wr.Actors),
			"affiliations": len(wr.Affils), "territories": len(wr.Terrs), "relationships": len(wr.Rels), "vehicleProfiles": len(wr.VehProfiles),
			"overrides": len(wr.Overrides), "providers": len(wr.Providers), "file": wrPath})
	})
}

func orEmptyMembers(l []MemberView) []MemberView {
	if l == nil {
		return []MemberView{}
	}
	return l
}

// actorRef: a vn id, a UUID or a key → the registry's actor reference (vn-... for ViceNet people).
func wrActorRef(id string) string {
	if strings.HasPrefix(id, "wa_") || id == "player" {
		return id
	}
	if n, ok := apiPerson(id); ok && n.VNID != "" {
		return n.VNID
	}
	return id
}

func actorAffiliations(id string) []WRAffiliation {
	worldEnsure()
	ref := wrActorRef(id)
	var np *NPC
	if n, ok := apiPerson(id); ok {
		np = &n
	}
	wrMu.Lock()
	defer wrMu.Unlock()
	ids := map[string]bool{ref: true}
	if strings.HasPrefix(ref, "vn-") {
		for _, x := range actorIDsForVNLocked(ref) {
			ids[x] = true
		}
	}
	l := affiliationsOfLocked(ids, np)
	if l == nil {
		l = []WRAffiliation{}
	}
	return l
}

func actorProperties(id string) map[string]any {
	worldEnsure()
	ref := wrActorRef(id)
	wrMu.Lock()
	ids := map[string]bool{ref: true}
	if strings.HasPrefix(ref, "vn-") {
		for _, x := range actorIDsForVNLocked(ref) {
			ids[x] = true
		}
	}
	wrMu.Unlock()
	var owned, managed, lives []map[string]any
	for _, m := range effectiveAll("property") {
		if s, _ := m["ownerId"].(string); ids[s] {
			owned = append(owned, m)
			continue
		}
		mg, _ := m["propertyManagerId"].(string)
		rs, _ := m["responsibleActorId"].(string)
		if ids[mg] || ids[rs] {
			managed = append(managed, m)
		}
		if l, isL := m["occupantIds"].([]any); isL {
			for _, x := range l {
				if s, _ := x.(string); ids[s] {
					lives = append(lives, m)
				}
			}
		}
	}
	commercial := 0
	for _, m := range owned {
		if t := fmt.Sprint(m["propertyType"]); t != "residence" {
			commercial++
		}
	}
	return map[string]any{"owned": orEmptyMaps(owned), "managed": orEmptyMaps(managed), "occupies": orEmptyMaps(lives), "total": len(owned), "commercial": commercial}
}

// actorWorld: everything the registry has on someone (their NPC page's World tab).
func actorWorld(id string) map[string]any {
	worldEnsure()
	ref := wrActorRef(id)
	wrMu.Lock()
	ids := map[string]bool{ref: true}
	if strings.HasPrefix(ref, "vn-") {
		for _, x := range actorIDsForVNLocked(ref) {
			ids[x] = true
		}
	}
	offs := officesOfLocked(ids)
	party := ""
	for x := range ids {
		if p := partyOfLocked(x); p != "" {
			party = p
		}
	}
	wrMu.Unlock()
	if offs == nil {
		offs = []WROffice{}
	}
	return map[string]any{"actorRef": ref, "affiliations": actorAffiliations(id), "offices": offs, "party": party, "properties": actorProperties(id)}
}

// orgHierarchy: an organization, its members by role, and the organizations under it.
func orgHierarchy(id string, depth int) map[string]any {
	worldEnsure()
	wrMu.Lock()
	m := effectiveMapLocked("organization", id)
	var kids []string
	for _, o := range wr.Orgs {
		var e WROrg
		effectiveLocked("organization", o.ID, &e)
		if e.ParentID == id {
			kids = append(kids, o.ID)
		}
	}
	wrMu.Unlock()
	if m == nil {
		return nil
	}
	sort.Strings(kids)
	m["members"] = orEmptyMembers(orgMembers(id, 50))
	var sub []map[string]any
	if depth < 4 {
		for _, k := range kids {
			if x := orgHierarchy(k, depth+1); x != nil {
				sub = append(sub, x)
			}
		}
	}
	m["subsidiaries"] = orEmptyMaps(sub)
	return m
}

var relKinds = map[string]bool{"allied": true, "friendly": true, "neutral": true, "rival": true, "hostile": true, "commercial_partner": true, "affiliated": true, "subordinate": true, "former_affiliate": true, "unknown": true}

// setOrgRelationship: how one organization stands with another (ViceNet's record only: the game's relationship
// groups are never changed by it).
func setOrgRelationship(in WRRel, mod string) error {
	if !relKinds[in.Rel] {
		return fmt.Errorf("relationship is one of: allied, friendly, neutral, rival, hostile, commercial_partner, affiliated, subordinate, former_affiliate, unknown")
	}
	worldEnsure()
	wrMu.Lock()
	if wr.Orgs[in.Src] == nil || wr.Orgs[in.Tgt] == nil {
		wrMu.Unlock()
		return fmt.Errorf("both organizations have to exist")
	}
	if in.Src == in.Tgt {
		wrMu.Unlock()
		return fmt.Errorf("an organization's relationship is with another one")
	}
	k := in.Src + "|" + in.Tgt
	old := wr.Rels[k]
	in.Source = map[bool]string{true: "player", false: "mod:" + mod}[mod == "dashboard"]
	if in.Value == 0 {
		in.Value = map[string]int{"allied": 70, "friendly": 40, "commercial_partner": 30, "affiliated": 50, "subordinate": 50, "rival": -45, "hostile": -80}[in.Rel]
	}
	c := in
	wr.Rels[k] = &c
	saveWorldLocked()
	wrMu.Unlock()
	worldEvent("organization.relationship_changed", map[string]any{"source": in.Src, "target": in.Tgt, "relationship": in.Rel, "value": in.Value}, "")
	wasAllied := old != nil && old.Rel == "allied"
	if in.Rel == "allied" && !wasAllied {
		worldEvent("organization.alliance_formed", map[string]any{"source": in.Src, "target": in.Tgt}, "")
	} else if wasAllied && in.Rel != "allied" {
		worldEvent("organization.alliance_ended", map[string]any{"source": in.Src, "target": in.Tgt}, "")
	}
	return nil
}

// worldConflicts: fields two or more mods set differently on the same record (which one wins, and the others).
func worldConflicts() []map[string]any {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	by := map[string][]*WROverride{}
	for _, o := range wr.Overrides {
		by[o.RecordType+":"+o.RecordID] = append(by[o.RecordType+":"+o.RecordID], o)
	}
	var out []map[string]any
	for k, l := range by {
		if len(l) < 2 {
			continue
		}
		typ, id, _ := strings.Cut(k, ":")
		ordered := overridesForLocked(typ, id)
		fields := map[string][]string{}
		for _, o := range ordered {
			for f := range o.Fields {
				fields[f] = append(fields[f], o.ModID)
			}
		}
		for f, mods := range fields {
			if len(mods) > 1 {
				out = append(out, map[string]any{"recordType": typ, "recordId": id, "field": f, "mods": mods, "winner": mods[len(mods)-1]})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["recordId"]) < fmt.Sprint(out[j]["recordId"]) })
	return orEmptyMaps(out)
}
