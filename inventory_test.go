package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestInventoryAndExport(t *testing.T) {
	h, paths := fixture(t, true, 1)
	prefix := h.state.slots[0].key + "."
	raw := getBytes(t, paths[0])
	v := perform(t, h, 200, nil)
	v[prefix+"csv"] = true
	v = perform(t, h, 200, values{"workspaceId": "test", "values": v})
	csv := getBytes(t, v[prefix+"csvPath"].(string))
	if !bytes.Contains(csv, []byte("仙药")) || !bytes.Contains(csv, []byte("0xCFB1")) || !bytes.Equal(raw, getBytes(t, paths[0])) {
		t.Fatal("CSV export")
	}
	v[prefix+"E0001.lookup0"] = "E99A"
	v[prefix+"E0001.id"] = "1BF1"
	v = perform(t, h, 200, values{"workspaceId": "test", "values": v})
	if v[prefix+"E0001.fx1.id"] != "E99A" || v[prefix+"E0001.id"] != "1BF1" {
		t.Fatal("effect or equipment lookup")
	}
	updated := getBytes(t, paths[0])
	p := h.state.slots[0].equipment.offset
	if !bytes.Equal(updated[p:p+4], []byte{0x1b, 0xf1, 0x1b, 0xf1}) || le.Uint16(updated[p+0x38:]) != 0xe99a {
		t.Fatal("ID byte order")
	}
	v[prefix+"query"] = "R0001"
	v = perform(t, h, 200, values{"workspaceId": "test", "values": v})
	if v[prefix+"target"] != "R0001" || v[prefix+"E0001.level"] != nil {
		t.Fatal("filter")
	}
	if !bytes.Equal(updated, getBytes(t, paths[0])) {
		t.Fatal("filter changed bytes")
	}
}

func TestLargeInventory(t *testing.T) {
	raw := sample(true, false, 0)
	g, err := parseSave(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []region{g.bag, g.store, g.equipment, g.scrolls} {
		first := g.data[r.offset : r.offset+r.stride]
		if r == g.equipment {
			for k, v := range items {
				if v.Type == "Armor" {
					first[0], first[1] = byte(k>>8), byte(k)
					break
				}
			}
			for i := 0; i < 7; i++ {
				le.PutUint16(first[0x38+i*24:], 0x4a20)
			}
		}
		for j := 1; j < r.count; j++ {
			copy(g.data[r.offset+j*r.stride:], first)
		}
	}
	s := session{id: "x"}
	prefix := "p0000000000000001."
	for i := 1; i <= maxSlots; i++ {
		s.slots = append(s.slots, slot{source: source{key: fmt.Sprintf("p%016d", i), label: fmt.Sprintf("PS5 · SAVEDATA%02d", i)}, gameSave: g})
		doc := s.document()
		b, _ := json.Marshal(doc)
		t.Logf("%d slots: %d fields, %d bytes", i, len(doc.Values), len(b))
		if err := checkSize(doc); err != nil {
			t.Fatal(err)
		}
		if doc.Values[prefix+"Bpage"] == nil || doc.Values[prefix+"gearPage"] == nil {
			t.Fatal("missing pages")
		}
	}
}
