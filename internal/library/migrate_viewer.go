package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/ulleo/ucm/internal/safepath"
)

// Unlike a portable backup, a local profile move keeps the same OS account
// and its sealed identity. Only copy known files through ViewerSettings so
// that link checks, cache limits and exclusive creation still apply.
func migrateViewer(oldRoot, stageRoot, finalRoot, oldDB, stagedDB string) error {
	src, err := migrationViewerDir(oldRoot)
	if err != nil || src.base != src.dir {
		return err
	}
	dst, err := migrationViewerDir(stageRoot)
	if err != nil {
		return err
	}
	if dst.base == dst.dir {
		return errViewerDirectory
	}
	copyFile := func(name string) error {
		switch name {
		case viewerAPK, viewerPreviewAPK:
			preview := name == viewerPreviewAPK
			apk, manifest, err := src.LoadViewerAPK(preview)
			if err != nil || apk == nil {
				return err
			}
			return dst.SaveViewerAPK(preview, apk, manifest)
		case viewerCheck:
			checked, err := src.LoadViewerCheck()
			if err != nil || src.files[name].info == nil {
				return err
			}
			return dst.SaveViewerCheck(checked)
		case "libraries.json", "remote.json":
			data, err := src.load(name)
			if err != nil || data == nil {
				return err
			}
			if name == "libraries.json" {
				data, err = migratedViewerBindings(data, finalRoot, oldDB, stagedDB)
				if err != nil {
					return err
				}
			} else {
				var header struct{ Enabled *bool }
				if json.Unmarshal(data, &header) != nil || header.Enabled == nil {
					return errViewerFile
				}
			}
			return dst.saveFile(name, func(w io.Writer) error {
				_, err := w.Write(data)
				return err
			})
		}
		return errViewerFile
	}
	for _, name := range viewerFiles {
		if err := copyFile(name); err != nil {
			return fmt.Errorf("无法迁移远程阅读文件 %s。%w", name, err)
		}
	}
	return nil
}

func migrationViewerDir(root string) (*ViewerSettings, error) {
	parent, err := safepath.ResolveExisting(filepath.Dir(root))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(parent, filepath.Base(root), "viewer")
	d, err := NewViewerSettings(dir)
	if err != nil {
		return nil, err
	}
	if d.dir != dir || d.base != dir && d.base != filepath.Dir(dir) {
		return nil, errViewerDirectory
	}
	return d, nil
}

func migratedViewerBindings(data []byte, finalRoot, oldDB, stagedDB string) ([]byte, error) {
	var records []viewerRecord
	if json.Unmarshal(data, &records) != nil || len(records) == 0 {
		return nil, errViewerFile
	}
	for _, r := range records {
		if r.WorkspaceID == "" || r.Database == "" || r.DatabaseKey == "" {
			return nil, errViewerFile
		}
	}
	if oldDB == "" && stagedDB == "" {
		return data, nil
	}
	// The database file ID survives the same-volume directory rename.
	// Preserve every target (including offline ones) of this exact workspace.
	oldPath, oldKey := viewerLocation(oldDB, false, nil)
	_, newKey := viewerLocation(stagedDB, false, nil)
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return nil, errors.New("无法确认迁移前后的工作库身份。")
	}
	newPath, err := safepath.Physical(filepath.Join(finalRoot, "workspace.db"))
	if err != nil {
		return nil, err
	}
	changed := false
	for i, r := range records {
		if r.Database == oldPath && r.DatabaseKey == oldKey {
			records[i].Database, records[i].DatabaseKey = newPath, newKey
			changed = true
		}
	}
	if !changed {
		return data, nil
	}
	return json.Marshal(records)
}
