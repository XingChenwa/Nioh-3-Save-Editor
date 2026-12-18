package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// A replacement is staged beside its target so rename never crosses a volume.
type replacement struct {
	dir, name      string
	expected       [32]byte
	data, original []byte
	create         bool
}

func (r replacement) write() error {
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := filepath.Join(filepath.Dir(r.name), ".nioh3-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(r.data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	staged, err := root.ReadFile(tmp)
	if err != nil || !bytes.Equal(staged, r.data) {
		return errors.New("临时文件回读不一致")
	}
	if r.create {
		if _, e := root.Lstat(r.name); !os.IsNotExist(e) {
			return errors.New("副本目标已存在")
		}
	} else {
		current, e := readFromRoot(root, r.name, pcSize)
		if e != nil || sha256.Sum256(current) != r.expected {
			return errConflict
		}
	}
	return root.Rename(tmp, r.name)
}

func commit(writes []replacement) error {
	for i, w := range writes {
		err := w.write()
		completed := i
		if err == nil {
			completed++
			// Compare the installed file to the exact bytes re-parsed by
			// gameSave.encode, after the atomic replacement has completed.
			actual, readErr := readFile(w.dir, w.name, int64(len(w.data)))
			if readErr != nil || !bytes.Equal(actual, w.data) {
				err = errors.New("保存后回读不一致，请检查磁盘和备份")
			}
		}
		if err != nil {
			for j := completed - 1; j >= 0; j-- {
				prev := writes[j]
				if prev.create {
					root, e := os.OpenRoot(prev.dir)
					if e == nil {
						data, readErr := readFromRoot(root, prev.name, int64(len(prev.data)))
						if readErr == nil && bytes.Equal(data, prev.data) {
							e = root.Remove(prev.name)
						} else {
							e = errConflict
						}
						root.Close()
					}
					if e != nil {
						err = errors.Join(err, e)
					}
				} else {
					restore := replacement{dir: prev.dir, name: prev.name, data: prev.original, expected: sha256.Sum256(prev.data)}
					if e := restore.write(); e != nil {
						err = errors.Join(err, fmt.Errorf("回滚失败，请从备份恢复 %s：%w", filepath.Base(prev.name), e))
					}
				}
			}
			return fmt.Errorf("保存未完成：%w", err)
		}
	}
	return nil
}

func (s *session) persist(next *session, changed, exports []int) (string, error) {
	if len(changed) == 0 && len(exports) == 0 {
		return "已更新当前视图，未写入存档。", nil
	}
	if err := s.unchanged(); err != nil {
		return "", err
	}
	var writes, backups []replacement
	local := s.id == ""
	copyOnly := local && next.mode == "copy"
	dir := ""
	if (local || len(exports) > 0) && !localPath(s.dataDir) {
		return "", errors.New("宿主没有提供模块数据目录，无法安全保存")
	}
	stamp := time.Now().Format("20060102-150405") + "-" + rand.Text()[:6]
	if local {
		action := "backups"
		if copyOnly {
			action = "exports"
		}
		dir = filepath.Join(s.dataDir, action, stamp)
	}
	for _, i := range changed {
		f := &next.slots[i]
		if local {
			slotDir := filepath.Join(dir, fmt.Sprintf("slot-%02d", i+1))
			if err := os.MkdirAll(slotDir, 0700); err != nil {
				return "", err
			}
			name := "SAVEDATA.BIN"
			if f.format == psGame {
				name = "APP.BIN"
			} else if f.format == pcPlain {
				name = "decr_SAVEDATA.BIN"
			}
			if copyOnly {
				writes = append(writes, replacement{dir: slotDir, name: name, data: f.raw, create: true})
				f.output = filepath.Join(slotDir, name)
				continue
			}
			backups = append(backups, replacement{dir: slotDir, name: filepath.Base(f.name), data: s.slots[i].raw, create: true})
		}
		w := replacement{dir: f.dir, name: f.name, data: f.raw, expected: f.diskHash, original: s.slots[i].raw}
		// After an earlier export the source on disk still holds the original.
		if sha256.Sum256(w.original) != f.diskHash {
			var err error
			w.original, err = readFile(f.dir, f.name, pcSize)
			if err != nil || sha256.Sum256(w.original) != f.diskHash {
				return "", errConflict
			}
		}
		if local {
			backups[len(backups)-1].data = w.original
		}
		writes = append(writes, w)
		f.diskHash = sha256.Sum256(f.raw)
		if local {
			f.output = filepath.Join(f.dir, f.name)
		} else {
			f.output = f.label + " · APP.BIN"
		}
	}
	extra := ""
	if len(exports) > 0 {
		output := filepath.Join(s.dataDir, "inventory", stamp)
		if err := os.MkdirAll(output, 0700); err != nil {
			return "", err
		}
		for _, i := range exports {
			f := &next.slots[i]
			name := fmt.Sprintf("slot-%02d.csv", i+1)
			writes = append(writes, replacement{dir: output, name: name, data: f.inventoryCSV(), create: true})
			f.csvPath = filepath.Join(output, name)
		}
		extra = "已导出清单至 " + output
	}
	if err := commit(backups); err != nil {
		return "", fmt.Errorf("无法备份，原档未改动：%w", err)
	}
	if err := commit(writes); err != nil {
		return "", err
	}
	if len(changed) == 0 {
		return extra, nil
	}
	if !local {
		return fmt.Sprintf("已更新 %d 个工作区角色。请在 xcsave 中预览变更后再传回 PS5。", len(changed)) + extra, nil
	}
	if copyOnly {
		return fmt.Sprintf("已另存 %d 个副本，原文件未改动。位置：%s", len(changed), dir) + " " + extra, nil
	}
	return fmt.Sprintf("已写回 %d 个角色。修改前的备份位于 %s", len(changed), dir) + " " + extra, nil
}
