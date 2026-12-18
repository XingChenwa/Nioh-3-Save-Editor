package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type view struct {
	bag, store, gear      int
	search, group, target string
}

const pagingHelp = "调整筛选、批次或选中物品后点「保存全部」刷新。只切换视图不会改动存档。"

func (c *category) page(id string, list []entry, current, size int, update func(*view, int)) []entry {
	if len(list) <= size {
		return list
	}
	choices := []option{}
	for j := 0; j < len(list); j += size {
		choices = append(choices, option{fmt.Sprintf("第 %d–%d 项 / 共 %d 项", j+1, min(j+size, len(list)), len(list)), strconv.Itoa(j / size)})
	}
	current = min(current, len(choices)-1)
	f := c.choice(id, "显示批次", "浏览", strconv.Itoa(current), choices)
	f.Help = pagingHelp
	f.set = func(d *draft, v any) error {
		p, _ := strconv.Atoi(v.(string))
		update(&d.next.slots[c.idx].view, p)
		return nil
	}
	return list[current*size : min(len(list), (current+1)*size)]
}

func (s *slot) quantities(doc *document, idx int, store bool, size int) {
	table, key, name, icon, page := s.bag, "B", "随身道具", "inventory", s.view.bag
	if store {
		table, key, name, icon, page = s.store, "W", "仓库", "storage", s.view.store
	}
	list := s.entries(table, key)
	c := doc.category(idx, s.label, key+"items", "物品", name, icon, fmt.Sprintf("已持有 %d 种物品。用 Ctrl+F 按名称或编号查找。批量补充仅作用于当前批次已识别的常用物品。", len(list)))
	c.Layout = "table"
	if len(list) == 0 {
		msg := "暂时没有数量大于 0 的物品。"
		if table.count == 0 {
			msg = "未识别此版本的物品表，已停用本分类编辑。"
		}
		c.info(key+"empty", "物品状态", "", msg)
		return
	}
	pageList := c.page(key+"page", list, page, size, func(v *view, p int) {
		if store {
			v.store = p
		} else {
			v.bag = p
		}
	})
	presets := []values{{}, {}}
	// Show recognised supplies together; unknown inventory entries remain identifiable by ID.
	classify := func(e entry) string {
		if e.group == "未收录" {
			return "其他/未收录"
		}
		if strings.Contains(e.name, " · ") {
			return "常用物品"
		}
		return "其他/道具与材料"
	}
	slices.SortStableFunc(pageList, func(a, b entry) int { return cmp.Compare(classify(a), classify(b)) })
	for _, e := range pageList {
		n := int64(le.Uint16(s.data[e.pos+4:]))
		f := c.number(e.key, e.title(), classify(e), n, 1, 9999, e.pos+4, 2)
		if classify(e) != "常用物品" {
			continue
		}
		for j, amount := range []int64{99, 9999} {
			if n < amount {
				presets[j][f.ID] = amount
			}
		}
	}
	for j, preset := range presets {
		if len(preset) > 0 {
			amount := []int{99, 9999}[j]
			c.Actions = append(c.Actions, action{fmt.Sprintf("常用物品补至 %d", amount), fmt.Sprintf("将当前批次的 %d 项常用物品补至 %d？请留意游戏内携带上限。", len(preset), amount), preset})
		}
	}
}

func (s *slot) gear(doc *document, idx, size int, full bool) {
	list := s.entries(s.equipment, "E")
	scrolls := s.entries(s.scrolls, "R")
	total := len(list)
	list = append(list, scrolls...)
	// Equipped items come first. Preserve physical slot numbers in IDs.
	slices.SortStableFunc(list, func(a, b entry) int {
		if a.equipped == b.equipped {
			return 0
		}
		if a.equipped {
			return -1
		}
		return 1
	})
	c := doc.category(idx, s.label, "browse", "装备", "装备与绘卷", "style", fmt.Sprintf("共 %d 件装备、%d 张绘卷。★ 表示已装备。%s", total, len(scrolls), pagingHelp))
	if len(list) == 0 {
		text := "没有识别到可编辑的装备或绘卷。"
		if s.equipment.count == 0 {
			text = "未识别此版本的装备表，已停用本分类编辑。"
		}
		c.info("noGear", "装备状态", "", text)
		return
	}
	if !full {
		load := c.add("loadCatalog", "加载此角色的名称目录", "boolean", "浏览", false)
		load.Help = "多角色模式下可为一个槽位展开物品和词条名称查找。打开后点「保存全部」。"
		load.set = func(d *draft, v any) error { d.next.catalogSlot = idx; return nil }
	}
	v := s.view
	if v.group == "" {
		v.group = "全部"
	}
	groups := []option{}
	for _, g := range []string{"全部", "已装备", "武器", "防具", "饰品", "魂核", "绘卷", "未收录"} {
		groups = append(groups, option{g, g})
	}
	filter := c.choice("group", "类别", "浏览", v.group, groups)
	filter.set = func(d *draft, val any) error {
		view := &d.next.slots[idx].view
		view.group, view.gear, view.target = val.(string), 0, ""
		return nil
	}
	search := c.add("query", "筛选名称或编号", "text", "浏览", v.search)
	search.MaxLength = 60
	search.Help = "可输入部分名称、编号或槽号，清空后显示全部。"
	search.set = func(d *draft, val any) error {
		view := &d.next.slots[idx].view
		view.search, view.gear, view.target = strings.TrimSpace(val.(string)), 0, ""
		return nil
	}
	list = slices.DeleteFunc(list, func(e entry) bool {
		return !(v.group == "全部" || e.group == v.group || (v.group == "已装备" && e.equipped)) ||
			!strings.Contains(strings.ToLower(e.key+" "+e.title()), strings.ToLower(v.search))
	})
	if len(list) == 0 {
		c.info("noMatch", "筛选结果", "浏览", "没有匹配的装备。修改类别或清空筛选后再保存。")
		return
	}
	page := c.page("gearPage", list, v.gear, size, func(v *view, p int) { v.gear = p; v.target = "" })
	options := []option{}
	selected := page[0]
	for _, e := range page {
		if v.target == e.key {
			selected = e
		}
		label := fmt.Sprintf("%s  %s  Lv.%d +%d", e.key, e.title(), le.Uint16(s.data[e.pos+6:]), le.Uint16(s.data[e.pos+10:]))
		options = append(options, option{label, e.key})
	}
	target := c.choice("target", "选择详情对象", "浏览", selected.key, options)
	target.Control = "search"
	target.Help = "选择后点「保存全部」，在「装备详情」与「特殊效果」中编辑新对象。"
	target.set = func(d *draft, val any) error {
		d.next.slots[idx].view.target = val.(string)
		return nil
	}
	s.detail(doc, idx, selected, full)
	s.traits(doc, idx, selected, full)
	table := doc.category(idx, s.label, "levels", "装备", "批量强化", "dashboard", "本批次内可逐项修改。绘卷的等级副本会同步更新。")
	table.Layout = "table"
	for _, e := range page {
		isScroll := e.group == "绘卷"
		sec := e.group + "/" + e.key + " · " + e.title()
		p := e.pos + 6
		f := table.number(e.key+".level", "等级", sec, int64(le.Uint16(s.data[p:])), 1, 200, p, 2)
		if isScroll {
			f.set = func(d *draft, val any) error {
				data := d.edit(idx)
				for _, o := range []int{p, p + 2} {
					le.PutUint16(data[o:], uint16(val.(int64)))
				}
				return nil
			}
		} else {
			hi := int64(50)
			if e.group == "魂核" {
				hi = 15
			}
			table.number(e.key+".plus", "强化值（+）", sec, int64(le.Uint16(s.data[p+4:])), 0, hi, p+4, 2)
		}
	}
}
