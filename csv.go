package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
)

// Export all recognised inventory rows, independently of the UI's current
// page and search term. No account, path, or system fields are exported.
func (s *gameSave) inventoryCSV() []byte {
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	_ = w.Write([]string{"区域", "槽号", "类型", "名称", "物品 ID", "数量", "等级", "强化值", "稀有度", "使用中", "词条与原始数值"})
	for _, source := range []struct {
		r           region
		code, title string
	}{
		{s.bag, "B", "随身道具"}, {s.store, "W", "仓库"}, {s.equipment, "E", "装备"}, {s.scrolls, "R", "绘卷"},
	} {
		for _, e := range s.entries(source.r, source.code) {
			b := s.data[e.pos:]
			num := func(p int) string { return strconv.Itoa(int(le.Uint16(b[p:]))) }
			row := []string{source.title, e.key, e.group, e.name, fmt.Sprintf("0x%04X", e.id), "", "", "", strconv.Itoa(int(b[0x30])), "", ""}
			if source.code == "B" || source.code == "W" {
				row[5] = num(4)
			} else {
				row[5], row[6] = "1", num(6)
				if source.code == "E" {
					row[7] = num(10)
					row[9] = "否"
					if e.equipped {
						row[9] = "是"
					}
				}
				var fx []string
				for j := 0; j < 7; j++ {
					term := b[0x38+j*0x18:]
					id := le.Uint16(term)
					if id == 0 || id == 0xffff {
						continue
					}
					fx = append(fx, fmt.Sprintf("%04X %s (%d)", id, effects[id], le.Uint32(term[4:])))
				}
				row[10] = strings.Join(fx, " / ")
			}
			_ = w.Write(row)
		}
	}
	w.Flush()
	return buf.Bytes()
}
