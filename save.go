// Binary layout adapted from alfizari/Nioh-3-Save-Editor (Apache-2.0).
// All positions below are relative to the APP.BIN payload, also inside a PC save.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	bodyStart = 0x38
	bodyEnd   = bodyStart + 0x900000
	pcSize    = n3Header + n3UserSize
	pcPlain   = "PC · 明文"
	pcGame    = "PC · 游戏存档"
	psGame    = "PS5 · APP.BIN"
)

var le = binary.LittleEndian

func checksum(data []byte) uint32 {
	seed := uint64(le.Uint32(data[bodyEnd:]))
	var total uint64
	for i := bodyStart; i < bodyEnd; i += 0x400 {
		for j := i; j < i+0x400; j += 8 {
			total += le.Uint64(data[j:])
		}
		total ^= seed
	}
	return uint32(total/math.MaxUint32) + uint32(total)
}

type region struct{ offset, count, stride int }

type layout struct {
	amrita, gold, stats            int
	equipment, bag, store, scrolls region
}

type gameSave struct {
	format string
	data   []byte
	layout
}

// Fields are tagged with a little-endian key and a payload length. Patches
// added bytes before the player and inventory independently, even within a
// platform. Only accept uniquely identified fields with matching lengths.
const (
	amritaKey    = 0x13b43052
	goldKey      = 0x75ad54df
	statsKey     = 0x607e11ff
	baseStatsKey = 0x614d187e
	equipmentKey = 0x938a61dd
	bagKey       = 0xe255e585
	storeKey     = 0x7e3d5d38
)

func tag(key uint32, size int) []byte {
	var b [8]byte
	le.PutUint32(b[:], key)
	le.PutUint32(b[4:], uint32(size))
	return b[:]
}

func locate(d []byte) (layout, error) {
	body := d[bodyStart:bodyEnd]
	find := func(key uint32, n int) int {
		mark := tag(key, n)
		i := bytes.Index(body, mark)
		if i < 0 || i+8+n > len(body) || bytes.Contains(body[i+1:], mark) {
			return 0
		}
		return bodyStart + i + 8
	}
	l := layout{amrita: find(amritaKey, 8), gold: find(goldKey, 8), stats: find(statsKey, 32)}
	if l.amrita == 0 || l.gold != l.amrita+16 || l.stats <= l.gold+8 || l.stats-l.gold > 4096 || l.stats+72 > bodyEnd ||
		le.Uint32(d[l.stats:]) != 7 || !bytes.Equal(d[l.stats+32:l.stats+40], tag(baseStatsKey, 32)) ||
		le.Uint32(d[l.stats+40:]) != 7 {
		return l, errors.New("无法唯一确认角色数据的位置。此存档版本暂不支持编辑")
	}
	l.stats += 4
	for i := 0; i < 7; i++ {
		n := le.Uint32(d[l.stats+4*i:])
		if n < 1 || n > 999 {
			return l, errors.New("角色能力数值异常，请检查存档版本")
		}
	}
	for _, p := range []int{l.amrita, l.gold} {
		if le.Uint64(d[p:]) > 9007199254740991 {
			return l, errors.New("精华或金钱超出宿主可精确表示的范围")
		}
	}
	table := func(key uint32, count, stride int) region {
		size := count * stride
		p := find(key, size+4)
		if p == 0 || le.Uint32(d[p:]) != uint32(size) || p+size+4 > l.amrita-8 {
			return region{}
		}
		return region{p + 4, count, stride}
	}
	l.equipment = table(equipmentKey, 2500, 0xf0)
	l.bag = table(bagKey, 1500, 0xe8)
	l.store = table(storeKey, 400, 0xe8)
	end := bodyStart
	for _, r := range []region{l.equipment, l.bag, l.store} {
		if r.count == 0 {
			continue
		}
		if r.offset-12 < end {
			return l, errors.New("物品表区域重叠或顺序异常，已停止解析")
		}
		end = r.offset + r.count*r.stride
	}
	// Scrolls and the store can both be 400 x E8. Only admit a separate
	// pre-equipment section with recognised scroll IDs and mirrored levels.
	if l.equipment.count > 0 {
		limit := l.equipment.offset - 12
		shape := tag(400*0xe8+4, 400*0xe8)
		for p := bodyStart + 4; p+8+400*0xe8 <= limit; {
			i := bytes.Index(d[p:limit], shape)
			if i < 0 {
				break
			}
			start := p + i + 8
			p = start
			if start+400*0xe8 > limit {
				break
			}
			if le.Uint32(d[start-12:]) == storeKey {
				continue
			}
			for j := start; j < start+400*0xe8; j += 0xe8 {
				if isScroll(d[j : j+0xe8]) {
					if l.scrolls.count != 0 {
						l.scrolls = region{}
						return l, nil
					}
					l.scrolls = region{start, 400, 0xe8}
					break
				}
			}
		}
	}
	return l, nil
}

func isScroll(b []byte) bool {
	switch binary.BigEndian.Uint16(b) {
	case 0x821e, 0x6d51, 0x04e6:
		return le.Uint16(b[6:]) > 0 && le.Uint16(b[6:]) == le.Uint16(b[8:]) && b[48] == b[49] && b[48] <= 5
	}
	return false
}

func parseSave(raw []byte) (*gameSave, error) {
	s := &gameSave{}
	switch len(raw) {
	case n3UserSize:
		s.format = psGame
		s.data = bytes.Clone(raw)
	case pcSize:
		h := bytes.Clone(raw[:n3Header])
		s.format = pcPlain
		if !bytes.HasPrefix(h, []byte("RNNUSR")) {
			s.format = pcGame
			n3CryptHeader(h)
		}
		if !bytes.HasPrefix(h, []byte("RNNUSR")) || le.Uint32(h[24:]) != n3Header || le.Uint32(h[28:]) != n3UserSize {
			return nil, errors.New("PC 文件头不匹配，请选择角色 SAVEDATA.BIN")
		}
		s.data = bytes.Clone(raw[n3Header:])
		if s.format == pcGame {
			pcTransform(h, s.data)
		}
	default:
		return nil, fmt.Errorf("文件大小不匹配（%d 字节）。需要 PC 角色存档或解密的 PS5 APP.BIN", len(raw))
	}
	if le.Uint32(s.data) != 0x25111400 {
		return nil, errors.New("未识别到仁王 3 角色存档标记，系统存档和未导入的 PS5 镜像无法编辑")
	}
	if checksum(s.data) != le.Uint32(s.data[bodyEnd+4:]) {
		return nil, errors.New("校验和不一致，存档可能已受损。请使用完整备份")
	}
	var err error
	s.layout, err = locate(s.data)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// In CTR mode a difference in the clear payload produces exactly the same
// difference on disk. This preserves all unrelated bytes and the PC account
// header. For unencrypted files the same expression just copies the new value.
func (s *gameSave) encode(raw, edited []byte) ([]byte, *gameSave, error) {
	le.PutUint32(edited[bodyEnd+4:], checksum(edited))
	out := bytes.Clone(raw)
	tail := out[len(out)-n3UserSize:]
	for i, v := range edited {
		tail[i] ^= v ^ s.data[i]
	}
	check, err := parseSave(out)
	if err != nil {
		return nil, nil, fmt.Errorf("写入前复核失败：%w", err)
	}
	if s.format != check.format || !bytes.Equal(check.data, edited) || check.layout != s.layout {
		return nil, nil, errors.New("重新读取后的存档内容或结构不一致，已取消保存")
	}
	return out, check, nil
}
