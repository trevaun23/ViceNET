package main

import (
	"fmt"
	"strings"
)

// Police cars (2.0.66, 2.0.67). A police officer's own car is a police car. A police car in GTA VI isn't a
// separate model: it's a road car (the Lowline, the Stanier G2, the 2019 Buffalo) with the game's police build on
// it, its factory police preset and its police parts (livery, light bar, push bar...). The models, presets and
// parts are from the game's 1.0.2.1 vehicle catalogue (via the FurrVI handoff, from ItsMK1/florinida-fr). The
// car is spawned as that model, then ViceNet.asi applies the preset and adds each police part the car allows
// (VFIT, once the car has streamed).

type policeBuild struct {
	model, name, kind string
	preset            uint32
	parts             []uint32
}

var policeBuilds = []policeBuild{
	{"lowline", "Vapid Lowline police car", "police car", 0x25a217e7, []uint32{0x964a9dd9, 0xfd9bdb81, 0xb980334c, 0x84d34f89, 0xabafccff, 0x82a28e34, 0x56544852, 0xb4172a23, 0x4e51be6b, 0xa20f4fc3, 0xbae6a806, 0x454727a6, 0x105dbed7, 0xb7ec0dd7, 0x6a19498d}},
	{"stanierg2", "Vapid Stanier G2 police cruiser", "police cruiser", 0x8bde041c, []uint32{0x8b99f1d5, 0x9f2e474b, 0x56544852, 0xb7ec0dd7, 0xcc3b7d09, 0xabafccff, 0x53090e84, 0xae79a167, 0x84d34f89, 0x86008e67, 0x86cffc62, 0xe367c789, 0x00d34c67, 0x6714c937, 0xa20f4fc3}},
	{"buffalo6", "Bravado Buffalo police car", "police car", 0x845c4327, []uint32{0xb1044309, 0xd50a2e64, 0x00d34c67, 0x9f2e474b, 0x56544852, 0xcc3b7d09, 0x888559ca, 0xa20f4fc3, 0xbae6a806, 0x454727a6, 0xb7ec0dd7, 0x6a19498d}},
}

// policeCarFor: a police car record for an officer.
func policeCarFor(n NPC) *Car {
	b := policeBuilds[seeded(n.Key, "policecar")%uint32(len(policeBuilds))]
	mk := modelKeyOf(b.model)
	if len(rtVehicles) > 0 && !rtHas(mk) {
		return nil
	}
	var parts []string
	for _, p := range b.parts {
		parts = append(parts, fmt.Sprintf("%08x", p))
	}
	return &Car{Model: b.model, MK: mk, Name: b.name, Kind: b.kind, Color: "police livery", Plate: plateFor(n.Key),
		Condition: "a working patrol car, radio and lights", Police: true, Why: "a police officer: their patrol car",
		Preset: fmt.Sprintf("%08x", b.preset), PoliceParts: strings.Join(parts, ",")}
}

// ensurePoliceCar: an officer's car is a police car (an ordinary one from before is replaced).
func ensurePoliceCar(key string) {
	n := npcSnapshot(key)
	if !n.Police || (n.Car != nil && n.Car.Police) {
		return
	}
	pc := policeCarFor(n)
	if pc == nil {
		return
	}
	withNPC(key, func(x *NPC) {
		if x.Police && (x.Car == nil || !x.Car.Police) {
			x.Car = pc
			x.CarEnt = "" // the ordinary car spawned earlier isn't theirs any more
		}
	})
	travelMu.Lock()
	delete(ownCars, key)
	travelMu.Unlock()
	docWrite("police", n.Name+" is police: their car is a "+pc.Name)
}
