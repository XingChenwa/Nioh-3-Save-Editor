package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed module.json
var manifest []byte

const maxSlots = 12

type source struct {
	dir, name string // all file operations are relative to this root
	label     string
	image     *boundImage
	key       string
}

type slot struct {
	source
	raw []byte
	*gameSave
	diskHash [32]byte
	view     view
	output   string
	csvPath  string
}

type session struct {
	id, workspace, dataDir string
	manifestHash           [32]byte
	slots                  []slot
	warning                string
	mode                   string
	catalogSlot            int
	scope                  string
	issues                 []string
	progress               []source
	page                   int
}

type workspaceImage struct{ Prefix, Leaf, TitleID string }
type workspaceInfo struct {
	ID           string
	DecryptScope string `json:"decryptScope,omitempty"`
	Images       []workspaceImage
}

var (
	slotName = regexp.MustCompile(`(?i)^SAVEDATA[0-9]{2}$`)
	userDir  = regexp.MustCompile(`^[0-9]{1,20}$`)
)

func localPath(path string) bool {
	return filepath.IsAbs(path) && !strings.HasPrefix(filepath.ToSlash(path), "//") &&
		!strings.ContainsAny(strings.TrimPrefix(path, filepath.VolumeName(path)), ":\x00")
}

func readFile(dir, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readFromRoot(root, name, limit)
}

func readFromRoot(root *os.Root, name string, limit int64) ([]byte, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("需要大小正确的普通文件")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, errors.New("文件超过大小限制")
	}
	return data, err
}

// Only look at recognised account and slot directories, never an unrestricted
// recursive search. A directly specified file may also be a renamed copy.
func localSources(path string) ([]source, error) {
	path = strings.Trim(strings.TrimSpace(path), `"`)
	var files []source
	seen := map[string]bool{}
	add := func(p string) {
		k := strings.ToLower(p)
		if seen[k] {
			return
		}
		seen[k] = true
		dir, name := filepath.Split(p)
		dir = filepath.Clean(dir)
		files = append(files, source{dir: dir, name: name, label: filepath.Base(dir)})
	}
	var scan func(string, int)
	scan = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, de := range entries {
			name := de.Name()
			p := filepath.Join(dir, name)
			if de.IsDir() && depth < 2 && (slotName.MatchString(name) || userDir.MatchString(name)) {
				scan(p, depth+1)
			} else if de.Type().IsRegular() && (strings.EqualFold(name, "SAVEDATA.BIN") || strings.EqualFold(name, "APP.BIN")) {
				add(p)
			}
		}
	}
	if path != "" {
		if !localPath(path) {
			return nil, errors.New("请粘贴本机存档文件或目录的完整路径")
		}
		path = filepath.Clean(path)
		st, err := os.Lstat(path)
		if err != nil {
			return nil, errors.New("指定路径不存在或无法访问，请检查存档位置")
		}
		if st.IsDir() {
			scan(path, 0)
		} else if st.Mode().IsRegular() {
			add(path)
		}
	} else {
		home, _ := os.UserHomeDir()
		for _, base := range []string{os.Getenv("LOCALAPPDATA"), filepath.Join(home, "Documents")} {
			if localPath(base) {
				scan(filepath.Join(base, "KoeiTecmo", "NIOH3", "Savedata"), 0)
			}
		}
	}
	if len(files) == 0 {
		return nil, errors.New("没有找到角色存档。可粘贴 SAVEDATA.BIN 的完整路径后点击「保存全部」加载")
	}
	return files, nil
}

func loadSlot(f source) (slot, error) {
	raw, err := readFile(f.dir, f.name, pcSize)
	if err != nil {
		if f.image != nil {
			return slot{}, errors.New("角色文件无法读取或长度超限")
		}
		return slot{}, err
	}
	if f.image != nil && len(raw) != n3UserSize {
		if len(raw) == 0x39820 {
			return slot{}, errors.New("系统数据，没有可编辑角色")
		}
		return slot{}, errors.New("APP.BIN 长度不符合仁王 3 角色格式")
	}
	save, err := parseSave(raw)
	if err != nil {
		return slot{}, err
	}
	return slot{source: f, raw: raw, gameSave: save, diskHash: sha256.Sum256(raw)}, nil
}

func (s *session) load(path string) error {
	if s.workspace != "" || s.id != "" {
		return s.loadWorkspace()
	}
	sources, err := localSources(path)
	if err != nil {
		return err
	}
	if len(sources) > maxSlots {
		return fmt.Errorf("单次最多加载 %d 份本地存档，请选择较小的目录或单个文件", maxSlots)
	}
	var slots []slot
	var warnings []string
	for i, f := range sources {
		entry, err := loadSlot(f)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s：%v", f.label, err))
			continue
		}
		platform := "PC"
		if entry.format == psGame {
			platform = "PS5"
		}
		entry.label = fmt.Sprintf("%s · %02d · %s", platform, i+1, f.label)
		slots = append(slots, entry)
	}
	issue := strings.Join(warnings, "；")
	if len(slots) == 0 {
		return errors.New(issue)
	}
	if issue != "" {
		issue = "已跳过 " + issue
	}
	s.slots, s.warning, s.mode, s.catalogSlot = slots, issue, "copy", 0
	return nil
}

func startup() *session {
	s := &session{id: os.Getenv("XCSAVE_WORKSPACE_ID"), workspace: os.Getenv("XCSAVE_WORKSPACE_PATH"), dataDir: os.Getenv("XCSAVE_MODULE_DATA_DIR"), mode: "copy"}
	var cfg struct {
		SavePath string `json:"savePath"`
	}
	if raw := os.Getenv("XCSAVE_MODULE_CONFIG"); s.id == "" && s.workspace == "" && raw != "" && json.Unmarshal([]byte(raw), &cfg) != nil {
		s.warning = "模块设置无效，请检查 savePath 或直接在这里粘贴存档路径"
	} else if s.id == "" && s.workspace == "" && strings.TrimSpace(cfg.SavePath) == "" {
		s.warning = "请在 xcsave 中选择已导入的 PS5 备份，或在这里打开本机存档。"
	} else if err := s.load(cfg.SavePath); err != nil {
		s.warning = err.Error()
	}
	return s
}

var errConflict = errors.New("工作区或原存档在打开后已变化。已取消覆盖，请停止并重新打开模块")

func (s *session) unchanged() error {
	if s.id != "" {
		if err := s.verifyBindings(s.slots); err != nil {
			return err
		}
	}
	for _, f := range s.slots {
		data, err := readFile(f.dir, f.name, pcSize)
		if err != nil || sha256.Sum256(data) != f.diskHash {
			return errConflict
		}
	}
	return nil
}
