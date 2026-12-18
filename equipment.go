package main

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func orderOptions(opts []option) {
	slices.SortFunc(opts, func(a, b option) int { return cmp.Compare(a.Label, b.Label) })
}

func (s *slot) detail(doc *document, idx int, e entry, full bool) {
	p, k := e.pos, e.key+"."
	b := s.data[p:]
	scroll := e.group == "绘卷"
	c := doc.category(idx, s.label, "detail", "装备", "装备详情", "style", e.key+" · "+e.title()+"。在「装备与绘卷」切换对象，在「批量强化」修改等级与强化值。")
	c.info(k+"name", "当前物品", "基本资料", e.group+" · "+e.title())
	if !scroll {
		typ := items[e.id].Type
		if typ != "" && full {
			opts := []option{}
			for id, other := range items {
				if other.Type == typ {
					opts = append(opts, option{fmt.Sprintf("%s · %04X", other.Name, id), fmt.Sprintf("%04X", id)})
				}
			}
			orderOptions(opts)
			change := c.choice(k+"id", "物品种类", "基本资料", fmt.Sprintf("%04X", e.id), opts)
			change.Help = "仅列同大类。请保持相同装备部位与用途，避免不兼容的属性组合。"
			change.set = func(d *draft, v any) error {
				id, err := hexID(v.(string))
				if err != nil {
					return err
				}
				out := d.edit(idx)[p:]
				binary.BigEndian.PutUint16(out, id)
				if equalID(b) {
					binary.BigEndian.PutUint16(out[2:], id)
				}
				return nil
			}
		}
		c.number(k+"forge", "锻造前等级", "基本资料", int64(le.Uint16(b[8:])), 0, 200, p+8, 2)
		c.number(k+"familiarity", "爱用度（原始值）", "基本资料", int64(le.Uint32(b[0x14:])), 0, 999999, p+0x14, 4)
	}
	var rarities []option
	for i, r := range []string{"普通", "上品", "名物", "大名物", "神器", "神宝"} {
		rarities = append(rarities, option{fmt.Sprintf("%d · %s", i, r), strconv.Itoa(i)})
	}
	rarity := c.choice(k+"rarity", "稀有度", "基本资料", strconv.Itoa(int(b[0x30])), rarities)
	rarity.set = func(d *draft, v any) error {
		n, _ := strconv.Atoi(v.(string))
		out := d.edit(idx)[p:]
		out[0x30] = byte(n)
		if scroll {
			out[0x31] = byte(n)
		}
		return nil
	}
	if !scroll {
		for _, x := range []struct {
			key, label string
			offset     int
			mask       byte
		}{
			{"lock", "锁定", 0x18, 4}, {"favorite", "收藏", 0x1a, 2}, {"new", "新获得", 0x18, 2},
		} {
			f := c.add(k+x.key, x.label, "boolean", "状态", b[x.offset]&x.mask != 0)
			f.set = func(d *draft, v any) error {
				out := d.edit(idx)[p:]
				out[x.offset] &^= x.mask
				if v.(bool) {
					out[x.offset] |= x.mask
				}
				return nil
			}
		}
	}
}

func (s *slot) traits(doc *document, idx int, e entry, full bool) {
	c := doc.category(idx, s.label, "effects", "装备", "特殊效果", "favorite", e.key+" · "+e.title()+"。仅修改已有词条。数值、图标和附加标记均为存档原值，修改前请核对词条是否适用。")
	// +0x34 begins the record. The effect ID is after the four-byte prefix.
	// Empty slots have a 0xffffffff sentinel. Do not activate them implicitly.
	var targets []option
	for j := 0; j < 7; j++ {
		p := e.pos + 0x38 + j*0x18
		id := le.Uint16(s.data[p:])
		if id == 0xffff || id == 0 {
			continue
		}
		key := fmt.Sprintf("%s.fx%d.", e.key, j+1)
		name := effects[id]
		if name == "" {
			name = "未收录"
		}
		label := fmt.Sprintf("词条 %d · %s", j+1, name)
		targets = append(targets, option{label, strconv.Itoa(j)})
		f := c.add(key+"id", "词条 ID", "text", label, fmt.Sprintf("%04X", id))
		f.Required = true
		f.MaxLength = 4
		f.set = func(d *draft, v any) error {
			next, err := hexID(v.(string))
			if err != nil {
				return err
			}
			if next != id && effects[next] == "" {
				return fmt.Errorf("词条 %04X 未收录，请检查编号", next)
			}
			le.PutUint16(d.edit(idx)[p:], next)
			return nil
		}
		c.number(key+"value", "词条数值", label, int64(le.Uint32(s.data[p+4:])), 0, 4294967295, p+4, 4)
		c.number(key+"icon", "图标标记", label, int64(s.data[p+9]), 0, 255, p+9, 1).Help = "0 普通，1 固定，2 灵石炭"
		c.number(key+"extra", "附加标记", label, int64(s.data[p+10]), 0, 255, p+10, 1).Help = "0 无，4 星标，8 锻造素材"
	}
	if len(targets) == 0 {
		c.info(e.key+".empty", "词条", "", "没有可修改的词条。")
		return
	}
	if !full {
		return
	}
	// xcsave limits search controls to 500 options. Split the lookup and
	// expose the full catalog only once per slot instead of seven times.
	var options []option
	for id, name := range effects {
		options = append(options, option{fmt.Sprintf("%s · %04X", name, id), fmt.Sprintf("%04X", id)})
	}
	orderOptions(options)
	q := doc.category(idx, s.label, "replaceEffect", "装备", "按名称换词条", "favorite", e.key+" · "+e.title()+"。选中要替换的词条，在两组名称中任选一个新效果，再点「保存全部」。词条数值保留。")
	key := e.key + ".lookup"
	pos := q.choice(key+"Slot", "替换位置", "选择原词条", targets[0].Value, targets)
	// The destination and replacement are submitted in the same draft.
	pos.set = func(d *draft, v any) error { return nil }
	for start := 0; start < len(options); start += 400 {
		group := options[start:min(start+400, len(options))]
		label := strings.Split(group[0].Label, " · ")[0] + " 至 " + strings.Split(group[len(group)-1].Label, " · ")[0]
		opts := append([]option{{"保持原词条", "keep"}}, group...)
		f := q.choice(key+strconv.Itoa(start), label, "搜索新效果", "keep", opts)
		f.set = func(d *draft, v any) error {
			n, _ := strconv.Atoi(d.input[pos.ID].(string))
			off := e.pos + 0x38 + n*0x18
			if d.effectUsed[idx] || le.Uint16(d.edit(idx)[off:]) != le.Uint16(s.data[off:]) {
				return fmt.Errorf("每次只选一个新效果，请勿同时手动修改目标 ID")
			}
			id, err := hexID(v.(string))
			if err != nil {
				return err
			}
			le.PutUint16(d.edit(idx)[off:], id)
			d.effectUsed[idx] = true
			return nil
		}
	}
}
