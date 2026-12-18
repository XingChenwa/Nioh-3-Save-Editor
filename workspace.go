package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	imageName   = regexp.MustCompile(`^image-[0-9]{3,6}$`)
	displayLeaf = regexp.MustCompile(`(?i)^(?:sdimg_)?(SAVEDATA[0-9]{2,4})$`)
)

type boundImage struct {
	workspaceImage
	sfoHash [32]byte
}

func (im workspaceImage) folder() string { return filepath.Join(im.Prefix, im.Leaf) }

func (im workspaceImage) valid() bool {
	return imageName.MatchString(im.Prefix) && filepath.IsLocal(im.Leaf) &&
		!strings.ContainsAny(im.Leaf, "/\\:\x00") && strings.TrimRight(im.Leaf, " .") == im.Leaf
}

// os.Root keeps I/O within the workspace. Reject even internal redirections
// so an image can never use another image's metadata or game directory.
func checkDir(root *os.Root, path string) error {
	for path != "." {
		st, err := root.Lstat(path)
		if err != nil || !st.IsDir() || st.Mode()&fs.ModeSymlink != 0 {
			return errors.New("目录缺失或发生重定向")
		}
		path = filepath.Dir(path)
	}
	return nil
}

func (im workspaceImage) metadata(root *os.Root) ([32]byte, error) {
	var zero [32]byte
	sys := filepath.Join(im.folder(), "sce_sys")
	if err := checkDir(root, sys); err != nil {
		return zero, err
	}
	name := filepath.Join(sys, "param.sfo")
	b, err := readFromRoot(root, name, 1<<20)
	if err != nil || len(b) == 0 {
		return zero, errors.New("缺失、为空或无法安全读取")
	}
	title, err := sfoTitle(b)
	if err != nil {
		return zero, err
	}
	if title != im.TitleID {
		return zero, errors.New("游戏 Title ID 与本镜像不一致")
	}
	return sha256.Sum256(b), nil
}

// Derive both display and field identities from the selected workspace and
// relative path. The original console index and order of images are immaterial.
func (s *session) characterSource(im *boundImage, path string) source {
	digest := sha256.Sum256([]byte(s.id + "\x00" + im.TitleID + "\x00" + path))
	key := fmt.Sprintf("p%x", digest[:8])
	label := im.Prefix
	// Show only the innermost recognised save name. Other directory names
	// can contain account identifiers and must stay out of the editor UI.
	for _, segment := range strings.Split(path, "/") {
		if m := displayLeaf.FindStringSubmatch(segment); m != nil {
			label = im.Prefix + " · " + strings.ToUpper(m[1])
		}
	}
	if label == im.Prefix || filepath.Dir(filepath.FromSlash(path)) != im.folder() {
		label += " · " + key[1:9]
	}
	return source{dir: s.workspace, name: filepath.FromSlash(path), image: im, label: label, key: key}
}

func (s *session) scanImage(root *os.Root, im workspaceImage) {
	skip := func(reason string) { s.issues = append(s.issues, im.Prefix+" · "+reason) }
	if err := checkDir(root, im.folder()); err != nil {
		skip(err.Error())
		return
	}
	hash, err := im.metadata(root)
	if err != nil {
		skip("sce_sys/param.sfo " + err.Error())
		return
	}
	ref := &boundImage{im, hash}
	base := filepath.ToSlash(im.folder())
	found := false
	// APP.BIN is the Nioh 3 character payload. The full image is available
	// to the parser; system files and unrelated sidecars stay untouched.
	err = fs.WalkDir(root.FS(), base, func(path string, de fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			skip("有目录无法读取，已跳过")
			return nil
		}
		if de.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if de.IsDir() {
			if path != base && strings.EqualFold(de.Name(), "sce_sys") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(de.Name(), "APP.BIN") || !de.Type().IsRegular() {
			return nil
		}
		found = true
		f := s.characterSource(ref, path)
		entry, err := loadSlot(f)
		if err != nil {
			s.issues = append(s.issues, f.label+" · "+err.Error())
			return nil
		}
		// Only retain a page of decoded files. A workspace can contain more
		// characters than fit within the standard editor's single response.
		s.progress = append(s.progress, f)
		if len(s.slots) < maxSlots {
			s.slots = append(s.slots, entry)
		}
		return nil
	})
	if err != nil {
		skip("无法遍历镜像目录")
	} else if !found {
		skip("未找到仁王 3 角色 APP.BIN，可能只有系统数据")
	}
}

func (s *session) loadWorkspace() error {
	if s.workspace == "" || s.id == "" || !localPath(s.workspace) {
		return errors.New("工作区路径或 ID 缺失，请重新选择 PS5 备份")
	}
	root, err := os.OpenRoot(s.workspace)
	if err != nil {
		return errors.New("无法打开所选 PS5 工作区")
	}
	defer root.Close()
	raw, err := readFromRoot(root, "workspace.json", 4<<20)
	if err != nil {
		return errors.New("无法安全读取 workspace.json")
	}
	var m workspaceInfo
	if json.Unmarshal(raw, &m) != nil || m.ID != s.id {
		return errors.New("workspace.json 格式错误或工作区 ID 不匹配")
	}
	s.manifestHash = sha256.Sum256(raw)
	s.scope = map[string]string{"slot": "单个存档槽", "game": "单个游戏", "all": "全部游戏"}[m.DecryptScope]
	if s.scope == "" {
		s.scope = "按工作区清单识别"
	}
	var module struct{ TitleIDs []string }
	if err := json.Unmarshal(manifest, &module); err != nil {
		return err
	}
	s.slots, s.progress, s.issues, s.page, s.catalogSlot, s.warning = nil, nil, nil, 0, 0, ""
	counts := map[string]int{}
	for _, im := range m.Images {
		if im.valid() {
			counts[strings.ToLower(im.folder())]++
		}
	}
	matched := false
	for _, im := range m.Images {
		im.TitleID = strings.ToUpper(strings.TrimSpace(im.TitleID))
		if !slices.Contains(module.TitleIDs, im.TitleID) {
			continue
		}
		matched = true
		if !im.valid() {
			prefix := "镜像"
			if imageName.MatchString(im.Prefix) {
				prefix = im.Prefix
			}
			s.issues = append(s.issues, prefix+" · 目录标识无效")
			continue
		}
		if counts[strings.ToLower(im.folder())] != 1 {
			s.issues = append(s.issues, im.Prefix+" · 清单重复引用同一目录")
			continue
		}
		s.scanImage(root, im)
	}
	if !matched {
		return errors.New("所选备份没有匹配的仁王 3 正式版 Title ID，请重新选择备份")
	}
	if len(s.progress) == 0 {
		return errors.New("工作区已连接，未找到可编辑角色。" + s.report())
	}
	if len(s.issues) > 0 {
		s.warning = fmt.Sprintf("有 %d 条跳过原因，见首个角色的「工作区检查」。", len(s.issues))
	}
	return nil
}

func (s *session) report() string {
	var text strings.Builder
	for i, issue := range s.issues {
		if text.Len()+len(issue) > 32000 {
			fmt.Fprintf(&text, "另有 %d 条记录。", len(s.issues)-i)
			break
		}
		if i > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(issue)
	}
	return text.String()
}

func (s *session) verifyBindings(slots []slot) error {
	root, err := os.OpenRoot(s.workspace)
	if err != nil {
		return errConflict
	}
	defer root.Close()
	// Exact manifest match revalidates the ID, titles, prefixes and leaves.
	d, err := readFromRoot(root, "workspace.json", 4<<20)
	if err != nil || sha256.Sum256(d) != s.manifestHash {
		return errConflict
	}
	checked := map[*boundImage]bool{}
	for _, f := range slots {
		im := f.image
		if im == nil || !strings.HasPrefix(f.name, im.folder()+string(os.PathSeparator)) || checkDir(root, filepath.Dir(f.name)) != nil {
			return errConflict
		}
		if checked[im] {
			continue
		}
		hash, err := im.metadata(root)
		if err != nil || hash != im.sfoHash {
			return fmt.Errorf("%s 的 sce_sys/param.sfo 已变化或无效。%w", im.Prefix, errConflict)
		}
		checked[im] = true
	}
	return nil
}

func (s *session) openPage(page int) error {
	start := page * maxSlots
	if page < 0 || start >= len(s.progress) {
		return errors.New("无效的角色批次")
	}
	files := s.progress[start:min(start+maxSlots, len(s.progress))]
	entries := make([]slot, len(files))
	for i, f := range files {
		entries[i].source = f
	}
	if err := s.verifyBindings(entries); err != nil {
		return err
	}
	for i, f := range files {
		entry, err := loadSlot(f)
		if err != nil {
			return fmt.Errorf("%s 无法重新读取。%w", f.label, errConflict)
		}
		entries[i] = entry
	}
	s.slots, s.page, s.catalogSlot = entries, page, 0
	return nil
}
