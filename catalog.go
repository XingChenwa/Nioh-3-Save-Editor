package main

import (
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

//go:embed data/items_little_endian.json
var itemTable []byte

//go:embed data/effects_big_endian.json
var effectTable []byte

type itemInfo struct{ Name, Type string }

var items = map[uint16]itemInfo{}
var effects = map[uint16]string{}

var groupNames = map[string]string{"Armor": "防具", "Weapon": "武器", "Accessory": "饰品", "Soul Core": "魂核", "scroll": "绘卷", "item": "道具"}
var common = map[string]string{
	"Elixir": "仙药", "Arrow": "箭矢", "Incendiary Arrow": "火箭", "Rifle Ammunition": "枪弹",
	"Antidote": "解毒药", "Antiparalytic Needle": "解麻针", "Throwing Stone": "石块",
	"Sacred Water": "御神水", "Sacred Brush": "御神笔", "Sacred Ash": "神篱之灰", "Salt": "盐",
	"Small Spirit Stone": "小灵石", "Spirit Stone": "灵石", "Large Spirit Stone": "大灵石",
	"Fragrant Wood": "香木", "Herbal Remedy": "药草", "Healing Pill": "药丸", "Power Pill": "刚力丹",
	"Smoke Ball": "烟雾弹", "Travel Amulet": "道祖神护符", "Uchiko Powder": "磨刀粉",
	"Righteous Jasper": "义之碧玉", "Summoner's Candle": "招灵蜡烛", "Ochoko Cup": "酒盅",
	"Wood": "木材", "Iron Platelet": "铁甲片", "Leather Cord": "皮绳", "Leather Platelet": "皮甲片", "Lacquer": "漆",
	"Tamahagane": "玉钢", "Umbracite": "灵石炭", "Ingot": "金块", "Demon's Horn": "鬼角",
	"Hundred demon realms": "百鬼绘卷", "(Shogun) Hundred demon realms": "百鬼绘卷（将军）",
	"(Enlightened) Hundred demon realms": "百鬼绘卷（悟道）",
}

func init() {
	var it map[string]itemInfo
	var ef []struct{ ID, Effect string }
	if json.Unmarshal(itemTable, &it) != nil || json.Unmarshal(effectTable, &ef) != nil {
		panic("物品表读取失败")
	}
	for key, v := range it {
		if id, err := hexID(key); err == nil && id != 0xffff {
			if zh := common[v.Name]; zh != "" {
				v.Name = zh + " · " + v.Name
			}
			items[id] = v
		}
	}
	for _, v := range ef {
		if id, err := hexID(v.ID); err == nil && id != 0xffff && id != 0 {
			effects[id] = v.Effect
		}
	}
}

func hexID(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	n, err := strconv.ParseUint(s, 16, 16)
	if err != nil || len(s) != 4 {
		return 0, fmt.Errorf("请输入 4 位十六进制 ID，例如 4A20")
	}
	return uint16(n), nil
}

type entry struct {
	key, group, name string
	pos              int
	id               uint16
	equipped         bool
}

func (e entry) title() string {
	name := fmt.Sprintf("%s · %04X", e.name, e.id)
	if e.equipped {
		return "★ " + name
	}
	return name
}

func (s *gameSave) entries(r region, prefix string) []entry {
	var list []entry
	for i := 0; i < r.count; i++ {
		p := r.offset + i*r.stride
		b := s.data[p : p+r.stride]
		id := binary.BigEndian.Uint16(b)
		if id == 0 || id == 0xffff {
			continue
		}
		v := items[id]
		name, group := v.Name, groupNames[v.Type]
		if group == "" {
			group = "未收录"
			name = "未收录"
		}
		e := entry{key: fmt.Sprintf("%s%04d", prefix, i+1), group: group, name: name, id: id, pos: p}
		switch prefix {
		case "E":
			if le.Uint16(b[4:]) != 1 || le.Uint16(b[6:]) == 0 || b[48] > 5 {
				continue
			}
			e.equipped = b[0xe8] != 0x11 || b[0xec] != 0x11
		case "R":
			if !isScroll(b) {
				continue
			}
			e.group = "绘卷"
		default:
			if le.Uint16(b[4:]) == 0 || !equalID(b) {
				continue
			}
		}
		list = append(list, e)
	}
	return list
}

func equalID(b []byte) bool { return b[0] == b[2] && b[1] == b[3] }
