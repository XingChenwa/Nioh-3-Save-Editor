package main

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
)

// PSF is a little-endian index of named entries. Check all descriptors, but
// only keep the two fields needed for game identification. Account and owner
// data must never reach the editor document or logs.
var directoryID = regexp.MustCompile(`(?:^|[^A-Z0-9])(?:SDIMG|SAVEDATA)?([A-Z]{4}[0-9]{5})(?:$|[^A-Z0-9])`)

func sfoTitle(b []byte) (string, error) {
	bad := errors.New("不是完整有效的 PSF 文件")
	if len(b) < 20 || len(b) > 1<<20 || string(b[:4]) != "\x00PSF" {
		return "", bad
	}
	keys, data, n := int(le.Uint32(b[8:])), int(le.Uint32(b[12:])), int(le.Uint32(b[16:]))
	if n == 0 || n > (len(b)-20)/16 || keys < 20+n*16 || data < keys || data > len(b) {
		return "", bad
	}
	var title, directory string
	seen := make(map[string]bool)
	budget := len(b)
	for i := 0; i < n; i++ {
		record := b[20+16*i:]
		k := keys + int(le.Uint16(record))
		size, capacity, offset := int(le.Uint32(record[4:])), int(le.Uint32(record[8:])), int(le.Uint32(record[12:]))
		if k >= data || size > capacity || offset > len(b)-data || capacity > len(b)-data-offset {
			return "", bad
		}
		end := bytes.IndexByte(b[k:data], 0)
		if end < 1 || end+size > budget {
			return "", bad
		}
		budget -= end + size
		name := string(b[k : k+end])
		if seen[name] {
			return "", bad
		}
		seen[name] = true
		if name != "TITLE_ID" && name != "SAVEDATA_DIRECTORY" {
			continue
		}
		v := b[data+offset : data+offset+size]
		val := strings.ToUpper(strings.Trim(string(v), " \t\r\n\x00"))
		if name == "TITLE_ID" {
			title = val
		} else {
			directory = val
		}
	}
	// Keep the same fallback as xcsave for saves which omit TITLE_ID.
	if title == "" {
		if m := directoryID.FindStringSubmatch(directory); m != nil {
			title = m[1]
		}
	}
	if title == "" {
		return "", errors.New("无法确认游戏 Title ID")
	}
	return title, nil
}
