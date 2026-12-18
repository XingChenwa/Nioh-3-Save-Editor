package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func getBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func perform(t *testing.T, h *editor, status int, body any) values {
	t.Helper()
	var r *http.Request
	if body == nil {
		r = httptest.NewRequest("GET", "/xcsave/editor", nil)
	} else {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = httptest.NewRequest("POST", "/xcsave/editor", bytes.NewReader(raw))
	}
	r.Header.Set("Authorization", "Bearer "+h.token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("status %d: %.220s", w.Code, w.Body.String())
	}
	if status != 200 {
		return nil
	}
	if w.Body.Len() > maxMessage {
		t.Fatal("response too large")
	}
	var doc document
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range doc.Categories {
		if len(c.Fields) == 0 {
			t.Fatal("empty category", c.ID)
		}
		for _, f := range c.Fields {
			if seen[f.ID] || doc.Values[f.ID] == nil || len(f.ID) > 64 || len(f.Options) > 500 {
				t.Fatal("bad field", f.ID)
			}
			seen[f.ID] = true
		}
	}
	if len(seen) != len(doc.Values) || len(seen) > 4096 || len(seen) == 0 {
		t.Fatal("field count")
	}
	return doc.Values
}

func fixture(t *testing.T, ps bool, n int) (*editor, []string) {
	t.Helper()
	dir := t.TempDir()
	s := &session{dataDir: filepath.Join(dir, "data")}
	var paths []string
	input := filepath.Join(dir, "saves")
	m := workspaceInfo{ID: "test"}
	for i := 0; i < n; i++ {
		folder := fmt.Sprintf("SAVEDATA%02d", i)
		p := filepath.Join(input, folder, "SAVEDATA.BIN")
		if ps {
			prefix := fmt.Sprintf("image-%03d", i)
			m.Images = append(m.Images, workspaceImage{prefix, folder, "ppsa32786"})
			p = filepath.Join(input, prefix, folder, "APP.BIN")
			put(t, filepath.Join(input, prefix, folder, "sce_sys", "param.sfo"), makeSFO("TITLE_ID", "PPSA32786"))
		}
		put(t, p, sample(ps, false, i*9))
		paths = append(paths, p)
	}
	if ps {
		s.workspace = input
		s.id = m.ID
		m.Images = append(m.Images, workspaceImage{"image-020", "SYSTEMSAVEDATA00", "PPSA32785"}, workspaceImage{"image-021", "unrelated", "PPSA11111"})
		put(t, filepath.Join(input, "image-020", "SYSTEMSAVEDATA00", "APP.BIN"), make([]byte, 0x39820))
		put(t, filepath.Join(input, "image-020", "SYSTEMSAVEDATA00", "sce_sys", "param.sfo"), makeSFO("TITLE_ID", "PPSA32785"))
		data, _ := json.Marshal(m)
		put(t, filepath.Join(input, "workspace.json"), data)
	}
	if err := s.load(input); err != nil {
		t.Fatal(err)
	}
	if len(s.slots) != n || (ps && !strings.Contains(s.report(), "系统数据")) || (!ps && s.warning != "") {
		t.Fatal(s.warning)
	}
	return &editor{token: "test-token", state: s}, paths
}

func TestWorkspaceEdit(t *testing.T) {
	h, paths := fixture(t, true, 2)
	first, second := h.state.slots[0].key+".", h.state.slots[1].key+"."
	m := filepath.Join(h.state.workspace, "workspace.json")
	before := getBytes(t, m)
	v := perform(t, h, 200, nil)
	if v[first+"mode"] != nil || v[first+"path"] != nil || v[first+"gold"] != float64(2600) {
		t.Fatal("unexpected workspace document")
	}
	v[first+"gold"] = 56789
	v[first+"E0001.plus"] = 3
	v[first+"E0001.fx1.value"] = 271
	v[first+"E0001.lock"] = true
	v[first+"B0001"] = 222
	v[second+"amrita"] = 88888
	v[second+"magic"] = 99
	v[second+"W0001"] = 119
	v[second+"R0001.level"] = 120
	v = perform(t, h, 200, values{"workspaceId": "test", "values": v})
	if v[second+"magic"] != float64(99) || v[first+"E0001.lock"] != true {
		t.Fatal("bad reload")
	}
	a, err := parseSave(getBytes(t, paths[0]))
	if err != nil {
		t.Fatal(err)
	}
	b, err := parseSave(getBytes(t, paths[1]))
	if err != nil {
		t.Fatal(err)
	}
	if le.Uint64(a.data[a.gold:]) != 56789 || le.Uint16(a.data[a.bag.offset+4:]) != 222 || a.data[a.equipment.offset+24] != 4 || le.Uint32(a.data[a.equipment.offset+60:]) != 271 {
		t.Fatal("first slot")
	}
	if le.Uint64(b.data[b.amrita:]) != 88888 || le.Uint16(b.data[b.store.offset+4:]) != 119 || le.Uint32(b.data[b.scrolls.offset+6:]) != 120*65537 {
		t.Fatal("second slot")
	}
	if !bytes.Equal(before, getBytes(t, m)) {
		t.Fatal("touched workspace.json")
	}
	if files, _ := os.ReadDir(filepath.Dir(paths[0])); len(files) != 2 {
		t.Fatal("leftover temporary files")
	}
	if _, err := os.Stat(h.state.dataDir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	put(t, m, []byte("{}"))
	perform(t, h, 409, nil)
}

func TestValidationAndConflicts(t *testing.T) {
	h, paths := fixture(t, true, 1)
	first := h.state.slots[0].key + "."
	before := getBytes(t, paths[0])
	v := perform(t, h, 200, nil)
	for key, bad := range map[string]any{first + "gold": -1, first + "heart": nil, first + "intellect": 10000, first + "skill": 3.14, first + "stamina": "10", first + "file": "no", first + "E0001.fx1.id": "zzzz", first + "target": "invalid", first + "E0001.rarity": 2, first + "E0001.lock": 1} {
		old := v[key]
		v[key] = bad
		perform(t, h, 400, values{"workspaceId": "test", "values": v})
		v[key] = old
	}
	perform(t, h, 409, values{"workspaceId": "mismatch", "values": v})
	perform(t, h, 400, values{"values": v})
	v["extra"] = 1
	perform(t, h, 400, values{"workspaceId": "test", "values": v})
	delete(v, first+"gold")
	perform(t, h, 400, values{"workspaceId": "test", "values": v})
	if !bytes.Equal(before, getBytes(t, paths[0])) {
		t.Fatal("bad request wrote file")
	}
	before[800]++
	put(t, paths[0], before)
	perform(t, h, 409, values{"workspaceId": "test", "values": v})
	if !bytes.Equal(before, getBytes(t, paths[0])) {
		t.Fatal("external change overwritten")
	}
}

func TestLocalCopyBackup(t *testing.T) {
	h, paths := fixture(t, false, 1)
	raw := getBytes(t, paths[0])
	v := perform(t, h, 200, nil)
	if _, err := os.Stat(h.state.dataDir); !os.IsNotExist(err) {
		t.Fatal("GET must not write")
	}
	v["s1.target"] = "R0001"
	v = perform(t, h, 200, values{"workspaceId": "", "values": v})
	if v["s1.R0001.rarity"] != "4" {
		t.Fatal("target did not switch")
	}
	if _, err := os.Stat(h.state.dataDir); !os.IsNotExist(err) {
		t.Fatal("navigation wrote files")
	}
	v["s1.R0001.rarity"] = "3"
	v["s1.gold"] = 9000
	v = perform(t, h, 200, values{"workspaceId": "", "values": v})
	if !bytes.Equal(raw, getBytes(t, paths[0])) {
		t.Fatal("changed original")
	}
	copyPath := v["s1.output"].(string)
	g, err := parseSave(getBytes(t, copyPath))
	if err != nil {
		t.Fatal(err)
	}
	if le.Uint64(g.data[g.gold:]) != 9000 || le.Uint16(g.data[g.scrolls.offset+48:]) != 0x0303 {
		t.Fatal("export")
	}
	v["s1.mode"] = "replace"
	v["s1.amrita"] = 9090
	perform(t, h, 200, values{"workspaceId": "", "values": v})
	backups, err := filepath.Glob(filepath.Join(h.state.dataDir, "backups", "*", "*", "SAVEDATA.BIN"))
	if err != nil || len(backups) != 1 || !bytes.Equal(raw, getBytes(t, backups[0])) {
		t.Fatal("backup", err)
	}
	actual, err := parseSave(getBytes(t, paths[0]))
	if err != nil {
		t.Fatal(err)
	}
	if le.Uint64(actual.data[actual.gold:]) != 9000 || le.Uint64(actual.data[actual.amrita:]) != 9090 {
		t.Fatal("write-back")
	}
}

func TestEndpoints(t *testing.T) {
	h := &editor{token: "abc", state: &session{}}
	for _, test := range []struct {
		method, path, token, body string
		status                    int
	}{
		{"GET", "/xcsave/editor", "", "", 401}, {"GET", "/xcsave/editor", "bad", "", 401},
		{"GET", "/other", "abc", "", 404}, {"PUT", "/xcsave/editor", "abc", "", 405},
		{"POST", "/xcsave/editor", "abc", "{}{}", 400}, {"POST", "/xcsave/editor", "abc", strings.Repeat(" ", maxMessage+1) + "{}", 400},
	} {
		r := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		r.Header.Set("Authorization", "Bearer "+test.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatal(w.Code)
		}
	}
	v := perform(t, h, 200, nil)
	path := filepath.Join(t.TempDir(), "临时测试", "SAVEDATA.BIN")
	put(t, path, sample(false, false, 0))
	v["s1.path"] = path
	v = perform(t, h, 200, values{"workspaceId": "", "values": v})
	if v["s1.gold"] != float64(2600) {
		t.Fatal("manual open")
	}
}

func TestRollback(t *testing.T) {
	dir := t.TempDir()
	prev := []byte("original")
	put(t, filepath.Join(dir, "one"), prev)
	put(t, filepath.Join(dir, "two"), []byte("other"))
	r := replacement{dir: dir, name: "one", expected: sha256.Sum256(prev), original: prev, data: []byte("new")}
	second := r
	second.name = "two"
	if err := commit([]replacement{r, second}); !errors.Is(err, errConflict) {
		t.Fatal(err)
	}
	if string(getBytes(t, filepath.Join(dir, "one"))) != "original" || string(getBytes(t, filepath.Join(dir, "two"))) != "other" {
		t.Fatal("rollback")
	}
}

func TestWrongWorkspace(t *testing.T) {
	root := t.TempDir()
	for _, image := range []workspaceImage{{"image-000", "..", "PPSA32786"}, {"image-000", "dir/abc", "PPSA32786"}, {"..", "save", "PPSA32786"}, {"image-000", "dir", "PPSA99999"}} {
		s := session{workspace: root, id: "id"}
		data, _ := json.Marshal(workspaceInfo{ID: s.id, Images: []workspaceImage{image}})
		put(t, filepath.Join(root, "workspace.json"), data)
		if err := s.load(""); err == nil {
			t.Fatal(image)
		}
	}
}
