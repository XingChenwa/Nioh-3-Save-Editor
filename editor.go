package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxMessage = 1 << 20

type values map[string]any
type option struct {
	Label string `json:"label"`
	Value string `json:"value"`
}
type field struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Type      string   `json:"type"`
	Section   string   `json:"section,omitempty"`
	Control   string   `json:"control,omitempty"`
	Sync      string   `json:"syncKey,omitempty"`
	Help      string   `json:"help,omitempty"`
	Options   []option `json:"options,omitempty"`
	ReadOnly  bool     `json:"readOnly,omitempty"`
	Required  bool     `json:"required,omitempty"`
	Min       *int64   `json:"min,omitempty"`
	Max       *int64   `json:"max,omitempty"`
	MaxLength int      `json:"maxLength,omitempty"`
	set       func(*draft, any) error
}
type action struct {
	Label   string `json:"label"`
	Confirm string `json:"confirm"`
	Set     values `json:"set"`
}
type category struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Slot        string   `json:"slot"`
	Group       string   `json:"group"`
	Icon        string   `json:"icon"`
	Layout      string   `json:"layout"`
	Description string   `json:"description,omitempty"`
	Fields      []*field `json:"fields"`
	Summary     []string `json:"summary,omitempty"`
	Actions     []action `json:"actions,omitempty"`
	doc         *document
	prefix      string
	idx         int
}
type document struct {
	SchemaVersion int         `json:"schemaVersion"`
	Title         string      `json:"title"`
	Description   string      `json:"description"`
	Message       string      `json:"message,omitempty"`
	Categories    []*category `json:"categories"`
	Values        values      `json:"values"`
	keys          [maxSlots]string
}

func (doc *document) category(idx int, slot, id, group, name, icon, desc string) *category {
	prefix := fmt.Sprintf("s%d.", idx+1)
	if doc.keys[idx] != "" {
		prefix = doc.keys[idx] + "."
	}
	c := &category{ID: prefix + id, Name: name, Slot: slot, Group: group, Icon: icon, Layout: "rows", Description: desc, doc: doc, idx: idx, prefix: prefix}
	doc.Categories = append(doc.Categories, c)
	return c
}

func (c *category) add(key, label, kind, section string, value any) *field {
	f := &field{ID: c.prefix + key, Label: label, Type: kind, Section: section, Required: kind != "text"}
	c.doc.Values[f.ID] = value
	c.Fields = append(c.Fields, f)
	return f
}
func (c *category) info(key, label, section, v string) *field {
	f := c.add(key, label, "text", section, v)
	f.ReadOnly = true
	return f
}
func (c *category) choice(key, label, section, current string, opts []option) *field {
	f := c.add(key, label, "select", section, current)
	f.Options = opts
	if len(opts) > 8 {
		f.Control = "search"
	}
	return f
}

func (c *category) number(key, label, section string, v, lo, hi int64, offset, width int) *field {
	f := c.add(key, label, "integer", section, v)
	hi = max(hi, v)
	lo = min(lo, v)
	f.Min, f.Max = &lo, &hi
	f.set = func(d *draft, next any) error {
		b := d.edit(c.idx)[offset:]
		n := next.(int64)
		switch width {
		case 1:
			b[0] = byte(n)
		case 2:
			le.PutUint16(b, uint16(n))
		case 4:
			le.PutUint32(b, uint32(n))
		case 8:
			le.PutUint64(b, uint64(n))
		}
		return nil
	}
	return f
}

func (s *session) document() *document {
	doc := &document{SchemaVersion: 1, Title: "仁王 3", Values: values{}}
	local := s.id == "" && s.workspace == ""
	if len(s.slots) == 0 {
		c := doc.category(0, "打开存档", "source", "开始", "选择存档", "storage", s.warning)
		doc.Description = "打开 PC 角色存档，或通过 xcsave 选择已导入的 PS5 备份。"
		if local {
			addPath(c)
			probe := c.add("scan", "读取本机 PC 游戏目录", "boolean", "自动查找", false)
			probe.Help = "打开后点「保存全部」查找本机角色，不会自动关联其他 PS5 备份。"
			probe.set = func(d *draft, v any) error { d.scan = v.(bool); return nil }
			c.info("pcHint", "PC 常用位置", "存档位置", `%LOCALAPPDATA%\KoeiTecmo\NIOH3\Savedata\<账号>\SAVEDATA00\SAVEDATA.BIN`)
			c.info("psHint", "PS5 工作区", "存档位置", "停止本模块，选择《仁王 3》的角色备份后重新启动。")
		} else {
			doc.Description = "PS5 工作区没有可编辑的角色。原文件保持不变。"
			c.Description = "请核对所选备份。修正后停止并重新打开模块。"
			c.info("workspace", "工作区状态", "检查结果", s.warning).Control = "textarea"
		}
		return doc
	}
	mode := "PS5 · " + s.scope + "，保存后由宿主确认传回"
	if local {
		mode = "本地另存副本，不覆盖原档"
		if s.mode == "replace" {
			mode = "本地备份后写回原档"
		}
	}
	doc.Description = fmt.Sprintf("%d 个角色 · %s。%s", len(s.slots), mode, s.warning)
	if len(s.progress) > maxSlots {
		doc.Description = fmt.Sprintf("共 %d 个角色，当前批次显示 %d 个。可在首个角色的「工作区检查」切换批次。%s。%s", len(s.progress), len(s.slots), mode, s.warning)
	}
	for i := range s.slots {
		f := &s.slots[i]
		doc.keys[i] = f.key
		f.character(doc, i)
		n := len(s.slots)
		f.quantities(doc, i, false, min(160, 680/n))
		f.quantities(doc, i, true, min(160, 680/n))
		f.gear(doc, i, min(48, 192/n), n <= 4 || s.catalogSlot == i)
		c := doc.category(i, f.label, "file", "存档", "文件与保存", "storage", "仅在点击「保存全部」后写入。外部修改会中止本次保存。")
		if local && i == 0 {
			x := c.choice("mode", "所有本地槽位", "保存方式", s.mode, []option{{"另存副本", "copy"}, {"备份后写回原档", "replace"}})
			x.Control = "segments"
			x.Help = "仅改动的角色会写入。写回原档前请关闭游戏。"
			x.set = func(d *draft, v any) error { d.next.mode = v.(string); return nil }
			c.info("dataDir", "副本与备份目录", "保存方式", s.dataDir)
		}
		if local && i > 0 {
			c.info("saveMode", "保存方式", "保存方式", mode+"（在第一个角色的「文件与保存」更改）")
		}
		c.info("type", "格式", "文件信息", f.format)
		file := f.name
		if local {
			file = filepath.Join(f.dir, f.name)
		} else if f.image != nil {
			file = f.label + " · APP.BIN"
			c.info("titleID", "游戏标识", "文件信息", f.image.TitleID)
			c.info("sfo", "镜像元数据", "文件信息", "同镜像 sce_sys/param.sfo 已核对")
		}
		c.info("file", "来源", "文件信息", file)
		if f.output != "" {
			c.info("output", "上次保存位置", "文件信息", f.output)
		}
		c.info("checksum", "校验和", "文件信息", fmt.Sprintf("通过 · %08X", le.Uint32(f.data[bodyEnd+4:])))
		export := c.add("csv", "导出物品清单", "boolean", "导出", false)
		export.Help = "打开后点「保存全部」，将此角色的所有批次导出为 Excel 可打开的 CSV。"
		export.set = func(d *draft, v any) error { d.exports = append(d.exports, i); return nil }
		if f.csvPath != "" {
			c.info("csvPath", "上次导出清单", "导出", f.csvPath)
		}
		if local && i == 0 {
			addPath(c)
		}
		if !local && i == 0 && f.image != nil {
			s.workspaceCategory(doc, f.label)
		}
	}
	return doc
}

func (s *session) workspaceCategory(doc *document, label string) {
	c := doc.category(0, label, "workspace", "存档", "工作区检查", "storage", "仅显示所选工作区中通过检查的仁王 3 角色。未识别的镜像和系统文件会保留原状。")
	c.info("scope", "解密范围", "识别结果", s.scope)
	c.info("total", "可编辑进度", "识别结果", fmt.Sprintf("%d 个角色", len(s.progress)))
	if len(s.progress) > maxSlots {
		opts := []option{}
		for k := 0; k < len(s.progress); k += maxSlots {
			opts = append(opts, option{fmt.Sprintf("第 %d–%d 个角色", k+1, min(k+maxSlots, len(s.progress))), strconv.Itoa(k / maxSlots)})
		}
		page := c.choice("batch", "角色批次", "识别结果", strconv.Itoa(s.page), opts)
		page.Help = "先保存当前修改。选择批次后单独点「保存全部」切换，切换不会写入存档。"
		page.set = func(d *draft, v any) error { d.batch = v.(string); return nil }
	}
	if len(s.issues) > 0 {
		c.info("issues", "跳过原因", "镜像检查", s.report()).Control = "textarea"
	}
}

func addPath(c *category) {
	f := c.add("path", "文件或文件夹路径", "text", "打开本地存档", "")
	f.Help = "粘贴完整路径后单独点「保存全部」加载，不会写入文件。支持 PC 的 SAVEDATA.BIN 与已解密的 APP.BIN。"
	f.MaxLength = 1024
	f.set = func(d *draft, v any) error { d.path = strings.TrimSpace(v.(string)); return nil }
}

func (s *slot) character(doc *document, idx int) {
	c := doc.category(idx, s.label, "character", "角色", "精华与能力", "person", doc.Description+"保存选项和导出位置见「文件与保存」。")
	c.Layout = "cards"
	coins, stats := values{}, values{}
	for _, x := range []struct {
		key, label string
		pos        int
		preset     int64
	}{{"amrita", "精华", s.amrita, 9999999}, {"gold", "金钱", s.gold, 99999999}} {
		v := int64(le.Uint64(s.data[x.pos:]))
		f := c.number(x.key, x.label, "持有资源", v, 0, 999999999999, x.pos, 8)
		if v <= 999999999999 {
			f.Sync = x.key
		}
		c.Summary = append(c.Summary, f.ID)
		if v < x.preset {
			coins[f.ID] = x.preset
		}
	}
	for i, key := range []string{"constitution", "heart", "stamina", "strength", "skill", "intellect", "magic"} {
		p := s.stats + i*4
		v := int64(le.Uint32(s.data[p:]))
		f := c.number(key, []string{"体", "心", "刚", "武", "技", "智", "咒"}[i], "七项能力", v, 1, 200, p, 4)
		f.Control = "slider"
		if v <= 200 {
			f.Sync = key
		}
		if v < 99 {
			stats[f.ID] = int64(99)
		}
	}
	if len(coins) > 0 {
		c.Actions = append(c.Actions, action{"补充精华与金钱", "将精华补至 9,999,999、金钱补至 99,999,999？已超过的数值保持不变。", coins})
	}
	if len(stats) > 0 {
		c.Actions = append(c.Actions, action{"能力补至 99", "仅把当前角色低于 99 的能力设为 99。继续？", stats})
	}
}

func (f *field) validate(v any) (any, error) {
	switch f.Type {
	case "integer":
		n, ok := v.(json.Number)
		if ok {
			parsed, err := strconv.ParseInt(n.String(), 10, 64)
			if err == nil && parsed >= *f.Min && parsed <= *f.Max {
				return parsed, nil
			}
		}
		return nil, fmt.Errorf("%s 需要 %d 至 %d 的整数", f.Label, *f.Min, *f.Max)
	case "text":
		if str, ok := v.(string); ok && len(str) <= 65536 && (f.MaxLength == 0 || utf8.RuneCountInString(str) <= f.MaxLength) && (!f.Required || strings.TrimSpace(str) != "") {
			return str, nil
		}
	case "select":
		for _, o := range f.Options {
			if v == o.Value {
				return v, nil
			}
		}
	case "boolean":
		if _, ok := v.(bool); ok {
			return v, nil
		}
	}
	return nil, fmt.Errorf("%s 取值无效", f.Label)
}

type draft struct {
	scan       bool
	batch      string
	exports    []int
	input      values
	effectUsed [maxSlots]bool
	next       session
	edits      map[int][]byte
	path       string
	count      int
}

func (d *draft) edit(i int) []byte {
	if d.edits[i] == nil {
		d.edits[i] = bytes.Clone(d.next.slots[i].data)
	}
	return d.edits[i]
}

func (s *session) submit(doc *document, v values) (*document, error) {
	if len(v) != len(doc.Values) {
		return nil, errors.New("请提交当前页面的完整字段，不能添加或删除字段")
	}
	d := draft{next: *s, edits: make(map[int][]byte), input: v}
	d.next.slots = append([]slot(nil), s.slots...)
	for _, cat := range doc.Categories {
		for _, f := range cat.Fields {
			value, ok := v[f.ID]
			if !ok {
				return nil, fmt.Errorf("缺少字段 %s", f.Label)
			}
			parsed, err := f.validate(value)
			if err != nil {
				return nil, err
			}
			if parsed == doc.Values[f.ID] {
				continue
			}
			if f.ReadOnly || f.set == nil {
				return nil, fmt.Errorf("%s 为只读字段", f.Label)
			}
			if err = f.set(&d, parsed); err != nil {
				return nil, err
			}
			d.count++
		}
	}
	if d.path != "" || d.scan || d.batch != "" {
		if d.count != 1 {
			return nil, errors.New("打开其他存档前，请先单独保存或撤销当前修改")
		}
		var loadErr error
		if d.batch != "" {
			page, _ := strconv.Atoi(d.batch)
			loadErr = d.next.openPage(page)
		} else {
			loadErr = d.next.load(d.path)
		}
		if loadErr != nil {
			return nil, loadErr
		}
		refreshed := d.next.document()
		refreshed.Message = "已加载本地存档，未写入文件。"
		if d.batch != "" {
			refreshed.Message = "已切换角色批次，未写入文件。"
		}
		if err := checkSize(refreshed); err != nil {
			return nil, err
		}
		*s = d.next
		return refreshed, nil
	}
	var changed []int
	for i := range s.slots {
		original := &s.slots[i]
		next := &d.next.slots[i]
		if edit := d.edits[i]; edit != nil && !bytes.Equal(edit, original.data) {
			raw, game, err := original.encode(original.raw, edit)
			if err != nil {
				return nil, err
			}
			next.raw, next.gameSave = raw, game
			changed = append(changed, i)
		}
	}
	if err := checkSize(d.next.document()); err != nil {
		return nil, err
	}
	msg, err := s.persist(&d.next, changed, d.exports)
	if err != nil {
		return nil, err
	}
	*s = d.next
	refreshed := s.document()
	refreshed.Message = msg
	return refreshed, nil
}

func checkSize(doc *document) error {
	b, err := json.Marshal(doc)
	if err != nil || len(b) > maxMessage-16384 || len(doc.Values) > 4096 || len(doc.Categories) > 512 {
		return errors.New("存档字段超过宿主限制，请单独打开一个存档")
	}
	return nil
}
