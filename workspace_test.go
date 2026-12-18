package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One PSF string descriptor, with padding between the key and data tables.
func makeSFO(key, value string) []byte {
	at := (36 + len(key) + 4) &^ 3
	b := make([]byte, at+len(value)+1)
	copy(b, "\x00PSF")
	le.PutUint32(b[4:], 0x101)
	le.PutUint32(b[8:], 36)
	le.PutUint32(b[12:], uint32(at))
	le.PutUint32(b[16:], 1)
	le.PutUint16(b[22:], 0x0204)
	le.PutUint32(b[24:], uint32(len(value)+1))
	le.PutUint32(b[28:], uint32(len(value)+1))
	copy(b[36:], key)
	copy(b[at:], value)
	return b
}

func TestPSF(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"TITLE_ID", " PpSa32786 "}, {"SAVEDATA_DIRECTORY", "sdimg_PPSA32786_slot"}, {"SAVEDATA_DIRECTORY", "SAVEDATAPPSA32786"},
	} {
		id, err := sfoTitle(makeSFO(tc.key, tc.value))
		if err != nil || id != "PPSA32786" {
			t.Fatal(id, err)
		}
	}
	raw := makeSFO("TITLE_ID", "PPSA32786")
	for _, bad := range [][]byte{nil, raw[:18], raw[:len(raw)-1], makeSFO("TITLE", "PPSA32786"), makeSFO("ACCOUNT_ID", "PPSA32786")} {
		if _, err := sfoTitle(bad); err == nil {
			t.Fatal("accepted bad SFO")
		}
	}
	for _, pos := range []int{0, 8, 12, 16, 20, 24, 28, 32} {
		invalid := bytes.Clone(raw)
		le.PutUint32(invalid[pos:], 0xffffffff)
		if _, err := sfoTitle(invalid); err == nil {
			t.Fatal("bad offset", pos)
		}
	}
}

func setupWorkspace(t *testing.T, scope string, images ...workspaceImage) *session {
	t.Helper()
	s := &session{id: "ws-for-tests", workspace: filepath.Join(t.TempDir(), "private-owner", "workspace"), dataDir: t.TempDir()}
	b, err := json.Marshal(workspaceInfo{ID: s.id, DecryptScope: scope, Images: images})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(s.workspace, "workspace.json"), b)
	return s
}

func TestSingleAndLegacyScopes(t *testing.T) {
	im := workspaceImage{"image-000", "sdimg_SAVEDATA15", "PPSA32786"}
	for _, scope := range []string{"slot", "", "game", "all"} {
		t.Run("scope-"+scope, func(t *testing.T) {
			s := setupWorkspace(t, scope, im)
			dir := filepath.Join(s.workspace, im.folder())
			meta := filepath.Join(dir, "sce_sys", "param.sfo")
			sfo := makeSFO("TITLE_ID", im.TitleID)
			put(t, meta, sfo)
			before := sample(true, false, 9)
			// One re-numbered image can have two progress files at different depths.
			p1 := filepath.Join(dir, "APP.BIN")
			p2 := filepath.Join(dir, "one", "two", "three", "four", "app.bin")
			put(t, p1, before)
			put(t, p2, before)
			untouched := []string{filepath.Join(dir, "sce_sys", "app.bin"), filepath.Join(dir, "service.dat"), filepath.Join(dir, "other", "extra.txt"), filepath.Join(s.workspace, "image-015", im.Leaf, "APP.BIN"), filepath.Join(s.workspace, "..", "imported.zip")}
			for _, p := range untouched {
				put(t, p, []byte("unchanged"))
			}
			if err := s.load(""); err != nil {
				t.Fatal(err)
			}
			if len(s.slots) != 2 || len(s.issues) != 0 || s.slots[0].key == s.slots[1].key {
				t.Fatal("image -> progress", s.issues)
			}
			if scope == "" && s.scope != "按工作区清单识别" {
				t.Fatal("scope was inferred")
			}
			h := &editor{token: "session-secret", state: s}
			v := perform(t, h, 200, nil)
			var id string
			for _, f := range s.slots {
				if filepath.Join(f.dir, f.name) == p2 {
					id = f.key + ".gold"
				}
			}
			if id == "" {
				t.Fatal("deep file missing")
			}
			v[id] = 21789
			v = perform(t, h, 200, values{"workspaceId": s.id, "values": v})
			out, _ := json.Marshal(v)
			if bytes.Contains(out, []byte("private-owner")) || bytes.Contains(out, []byte(h.token)) {
				t.Fatal("exposed private workspace path")
			}
			if err := s.load(""); err != nil || perform(t, h, 200, nil)[id] != float64(21789) {
				t.Fatal("failed reload", err)
			}
			if !bytes.Equal(getBytes(t, p1), before) || !bytes.Equal(getBytes(t, meta), sfo) {
				t.Fatal("wrong target")
			}
			for _, p := range untouched {
				if string(getBytes(t, p)) != "unchanged" {
					t.Fatal("modified unrelated file")
				}
			}
		})
	}
}

func TestMixedImagesAndStableTarget(t *testing.T) {
	ims := []workspaceImage{
		{"image-017", "same", "PPSA99999"}, {"image-004", "same", "PPSA32786"},
		{"image-011", "same", "PPSA32786"}, {"image-001", "same", "PPSA32785"},
		{"image-003", "same", "PPSA32785"}, {"image-005", "same", "PPSA32785"},
		{"image-009", "same", "PPSA28217"}, {"image-008", "same", "PPSA32786"},
	}
	s := setupWorkspace(t, "all", ims...)
	raw := sample(true, false, 0)
	paths := []string{}
	for i, im := range ims {
		dir := filepath.Join(s.workspace, im.folder())
		metadata := makeSFO("TITLE_ID", im.TitleID)
		switch i {
		case 1:
			metadata = nil
		case 2:
			metadata = []byte{}
		case 3:
			metadata = []byte("PPSA32785")
		case 4:
			metadata = makeSFO("TITLE_ID", "PPSA32786")
		}
		if metadata != nil {
			put(t, filepath.Join(dir, "sce_sys", "param.sfo"), metadata)
		}
		p := filepath.Join(dir, "APP.BIN")
		paths = append(paths, p)
		if i == 5 {
			put(t, p, []byte{1})
		} else {
			put(t, p, raw)
		}
	}
	if err := s.load(""); err != nil {
		t.Fatal(err)
	}
	if len(s.slots) != 2 || len(s.issues) != 5 || strings.Contains(s.report(), "image-017") {
		t.Fatal("isolation", s.report())
	}
	for _, k := range []string{"image-004", "image-011", "image-001", "image-003", "image-005", "param.sfo", "不一致", "PSF"} {
		if !strings.Contains(s.report(), k) {
			t.Fatal("missing reason", k, s.report())
		}
	}
	id := s.slots[1].key + ".gold"
	h := &editor{token: "token", state: s}
	v := perform(t, h, 200, nil)
	v[id] = 4001
	perform(t, h, 200, values{"workspaceId": s.id, "values": v})
	for i, p := range paths[:7] {
		if i != 5 && !bytes.Equal(raw, getBytes(t, p)) {
			t.Fatal("wrote a different image", i)
		}
	}
	// Re-ordering changes the displayed order, never the field -> file binding.
	ims[6], ims[7] = ims[7], ims[6]
	b, _ := json.Marshal(workspaceInfo{ID: s.id, Images: ims})
	put(t, filepath.Join(s.workspace, "workspace.json"), b)
	if err := s.load(""); err != nil || perform(t, h, 200, nil)[id] != float64(4001) {
		t.Fatal("slot identity changed", err)
	}
}

func TestBadMetadataAndConflict(t *testing.T) {
	im := workspaceImage{"image-000", "sdimg_SLOT", "PPSA32786"}
	s := setupWorkspace(t, "slot", im)
	dir := filepath.Join(s.workspace, im.folder())
	p := filepath.Join(dir, "APP.BIN")
	meta := filepath.Join(dir, "sce_sys", "param.sfo")
	raw := sample(true, false, 0)
	put(t, p, raw)
	for _, m := range [][]byte{nil, {}, []byte("bad metadata"), makeSFO("TITLE_ID", "PPSA32785"), makeSFO("TITLE", "name")} {
		if m != nil {
			put(t, meta, m)
		}
		if err := s.load(""); err == nil || !strings.Contains(err.Error(), "param.sfo") || len(s.slots) > 0 {
			t.Fatal("unsafe metadata accepted", err)
		}
	}
	valid := makeSFO("TITLE_ID", im.TitleID)
	put(t, meta, valid)
	if err := s.load(""); err != nil {
		t.Fatal(err)
	}
	h := &editor{token: "token", state: s}
	v := perform(t, h, 200, nil)
	v[s.slots[0].key+".gold"] = 3000
	put(t, meta, append(valid, 1))
	perform(t, h, 409, values{"workspaceId": s.id, "values": v})
	if !bytes.Equal(raw, getBytes(t, p)) {
		t.Fatal("overwrote changed workspace")
	}
}

func TestWorkspaceSourceNames(t *testing.T) {
	s := session{id: "ws-a"}
	im := &boundImage{workspaceImage: workspaceImage{"image-000", "sdimg_SAVEDATA15", "PPSA32786"}}
	a := s.characterSource(im, "image-000/sdimg_SAVEDATA15/1234567890/SAVEDATA02/APP.BIN")
	b := s.characterSource(im, "image-000/sdimg_SAVEDATA15/9876543210/SAVEDATA02/APP.BIN")
	if a.key == b.key || a.label == b.label || !strings.HasPrefix(a.label, "image-000 · SAVEDATA02 · ") || strings.Contains(a.label, "1234567890") {
		t.Fatal("nested saves need distinct anonymous labels", a.label, b.label)
	}
	s.id = "ws-b"
	if s.characterSource(im, filepath.ToSlash(a.name)).key == a.key {
		t.Fatal("two different workspaces share a field key")
	}
}

func TestWorkspaceBatches(t *testing.T) {
	if testing.Short() {
		t.Skip("multiple 9 MiB files")
	}
	im := workspaceImage{"image-000", "many", "PPSA32786"}
	s := setupWorkspace(t, "game", im)
	dir := filepath.Join(s.workspace, im.folder())
	put(t, filepath.Join(dir, "sce_sys", "param.sfo"), makeSFO("TITLE_ID", im.TitleID))
	raw := sample(true, false, 9)
	for i := 0; i < maxSlots+1; i++ {
		put(t, filepath.Join(dir, fmt.Sprint(i), "APP.BIN"), raw)
	}
	if err := s.load(""); err != nil {
		t.Fatal(err)
	}
	if len(s.progress) != maxSlots+1 || len(s.slots) != maxSlots {
		t.Fatal("wrong batch size")
	}
	h := &editor{token: "token", state: s}
	first := s.slots[0].key + "."
	v := perform(t, h, 200, nil)
	v[first+"batch"] = "1"
	v[first+"gold"] = 4400
	perform(t, h, 400, values{"workspaceId": s.id, "values": v})
	v[first+"gold"] = 2600
	v = perform(t, h, 200, values{"workspaceId": s.id, "values": v})
	last := s.slots[0].key + "."
	if len(s.slots) != 1 || v[last+"gold"] != float64(2600) || v[first+"gold"] != nil {
		t.Fatal("wrong page")
	}
	v[last+"gold"] = 4400
	v = perform(t, h, 200, values{"workspaceId": s.id, "values": v})
	v[last+"batch"] = "0"
	v = perform(t, h, 200, values{"workspaceId": s.id, "values": v})
	if v[first+"gold"] != float64(2600) {
		t.Fatal("wrong batch changed")
	}
	for _, f := range s.slots {
		if sha256.Sum256(raw) != f.diskHash {
			t.Fatal("first batch changed")
		}
	}
	v[first+"batch"] = "1"
	v = perform(t, h, 200, values{"workspaceId": s.id, "values": v})
	if v[last+"gold"] != float64(4400) {
		t.Fatal("saved progress was not restored on switching back")
	}
}

func TestUnboundStartRequiresSelection(t *testing.T) {
	for _, key := range []string{"XCSAVE_WORKSPACE_ID", "XCSAVE_WORKSPACE_PATH", "XCSAVE_MODULE_CONFIG"} {
		t.Setenv(key, "")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	file := filepath.Join(os.Getenv("LOCALAPPDATA"), "KoeiTecmo", "NIOH3", "Savedata", "1234567", "SAVEDATA00", "SAVEDATA.BIN")
	put(t, file, sample(false, false, 0))
	h := &editor{token: "test", state: startup()}
	v := perform(t, h, 200, nil)
	if v["s1.scan"] != false || v["s1.gold"] != nil {
		t.Fatal("silently selected a save")
	}
	v["s1.scan"] = true
	if perform(t, h, 200, values{"workspaceId": "", "values": v})["s1.gold"] != float64(2600) {
		t.Fatal("explicit PC scan")
	}
}
