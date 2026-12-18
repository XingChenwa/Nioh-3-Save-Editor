package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func sample(ps, encrypted bool, shift int) []byte {
	b := make([]byte, n3UserSize)
	le.PutUint32(b, 0x25111400)
	a := 0x3ddbbc - n3Header + shift
	copy(b[a-8:], tag(amritaKey, 8))
	le.PutUint64(b[a:], 1200)
	copy(b[a+8:], tag(goldKey, 8))
	le.PutUint64(b[a+16:], 2600)
	for i, k := range []uint32{statsKey, baseStatsKey} {
		p := a + 0x11a + i*40
		copy(b[p-12:], tag(k, 32))
		le.PutUint32(b[p-4:], 7)
		for j := 0; j < 7; j++ {
			le.PutUint32(b[p+4*j:], uint32(10+j))
		}
	}
	for _, r := range []struct {
		start     int
		key       uint32
		n, stride int
		id        uint16
	}{
		{0x270066, equipmentKey, 2500, 240, 0xcfb1},
		{0x302832, bagKey, 1500, 232, 0xe705},
		{0x35779e, storeKey, 400, 232, 0x2a38},
		{0x176cce, 123, 400, 232, 0x04e6},
	} {
		p := r.start - n3Header
		copy(b[p-12:], tag(r.key, r.n*r.stride+4))
		le.PutUint32(b[p-4:], uint32(r.n*r.stride))
		binary.BigEndian.PutUint16(b[p:], r.id)
		binary.BigEndian.PutUint16(b[p+2:], r.id)
		b[p+4] = 1
		if r.key == equipmentKey || r.key == 123 {
			b[p+6], b[p+8] = 50, 50
			b[p+48] = 4
			le.PutUint16(b[p+0x38:], 0x4a20)
		} else {
			b[p+4] = 25
		}
		if r.key == 123 {
			b[p+49] = 4
		}
	}
	le.PutUint32(b[bodyEnd:], 12345)
	le.PutUint32(b[bodyEnd+4:], checksum(b))
	if ps {
		return b
	}
	header := make([]byte, n3Header)
	copy(header, "RNNUSR")
	le.PutUint32(header[24:], n3Header)
	le.PutUint32(header[28:], n3UserSize)
	if encrypted {
		// pcTransform derives keys in place, so use a separate scratch header.
		pcTransform(bytes.Clone(header), b)
		n3CryptHeader(header)
	}
	return append(header, b...)
}

func TestUpstream(t *testing.T) {
	dir := os.Getenv("NIOH3_FIXTURES")
	if dir == "" {
		t.Skip("optional public upstream samples")
	}
	for _, name := range []string{"PC/decr_SAVEDATA.BIN", "PC/decr_decr_SAVEDATA.BIN", "PC_import/decr_SAVEDATA.BIN"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		s, err := parseSave(raw)
		if err != nil {
			t.Fatalf("%s %v", name, err)
		}
		t.Logf("%s %s amrita=%d gold=%d stat=%d bag=%x equip=%x", name, s.format, le.Uint64(s.data[s.amrita:]), le.Uint64(s.data[s.gold:]), le.Uint32(s.data[s.stats:]), s.bag.offset, s.equipment.offset)
		if s.equipment.count != 2500 || s.bag.count != 1500 || s.store.count != 400 {
			t.Fatal(s.layout)
		}
		if name == "PC/decr_SAVEDATA.BIN" && (le.Uint64(s.data[s.gold:]) != 99999999 || le.Uint32(s.data[s.stats:]) != 99) {
			t.Fatal("bad values")
		}
		if name == "PC_import/decr_SAVEDATA.BIN" && le.Uint32(s.data[s.stats:]) != 34 {
			t.Fatal("read base stats")
		}
		testRoundTrip(t, raw)
	}
}

func testRoundTrip(t *testing.T, raw []byte) {
	t.Helper()
	before := sha256.Sum256(raw)
	s, err := parseSave(raw)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Clone(s.data)
	le.PutUint64(edited[s.gold:], 7654321)
	out, check, err := s.encode(raw, edited)
	if err != nil || le.Uint64(check.data[check.gold:]) != 7654321 {
		t.Fatalf("round trip: %v", err)
	}
	if sha256.Sum256(raw) != before || len(out) != len(raw) {
		t.Fatal("source changed")
	}
	for i, v := range out {
		p := i - (len(raw) - n3UserSize)
		if v != raw[i] && !(p >= s.gold && p < s.gold+8 || p >= bodyEnd+4 && p < bodyEnd+8) {
			t.Fatalf("changed byte %x", i)
		}
	}
}

func TestFormats(t *testing.T) {
	testRoundTrip(t, sample(true, false, 9))
	testRoundTrip(t, sample(false, false, -9))
	testRoundTrip(t, sample(false, true, 0))
}

func TestReject(t *testing.T) {
	for _, bad := range [][]byte{nil, make([]byte, n3UserSize), make([]byte, pcSize), sample(true, false, 9)[:100]} {
		if _, err := parseSave(bad); err == nil {
			t.Fatal("invalid file accepted")
		}
	}
	b := sample(true, false, 0)
	b[100]++
	if _, err := parseSave(b); err == nil {
		t.Fatal("invalid checksum accepted")
	}
	copy(b[120:], tag(statsKey, 32))
	le.PutUint32(b[bodyEnd+4:], checksum(b))
	if _, err := parseSave(b); err == nil {
		t.Fatal("ambiguous tag accepted")
	}
}
