package loginitem

import (
	"bytes"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/ulleo/ucm/internal/safepath"
)

const agentName = label + ".plist"

var errDirectory = errors.New("无法确认登录启动项目录，请检查 ~/Library/LaunchAgents。")

func setLoginItem(exe string, checkDirectory func(string) error) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return updateAgent(filepath.Join(home, "Library"), exe, checkDirectory)
}

// Run once at the next login. Do not load the agent into the current session.
func agentData(exe string) []byte {
	var doc bytes.Buffer
	doc.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + label + `</string>
<key>ProgramArguments</key><array><string>`)
	xml.EscapeText(&doc, []byte(exe))
	doc.WriteString(`</string><string>` + BackgroundArg + `</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`)
	return doc.Bytes()
}

// Accept our exact format, including a previous installation's absolute path.
func readAgent(root *os.Root) (os.FileInfo, []byte, error) {
	info, err := root.Lstat(agentName)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || stat.Nlink != 1 || info.Size() > 64<<10 {
		return nil, nil, errConflict
	}
	data, err := root.ReadFile(agentName)
	if err != nil {
		return nil, nil, err
	}
	var item struct {
		Args []string `xml:"dict>array>string"`
	}
	if xml.Unmarshal(data, &item) != nil || len(item.Args) != 2 || !filepath.IsAbs(item.Args[0]) || !bytes.Equal(data, agentData(item.Args[0])) {
		return nil, nil, errConflict
	}
	return info, data, nil
}

func unchangedAgent(root *os.Root, old os.FileInfo, contents []byte) bool {
	current, latest, err := readAgent(root)
	return err == nil && current != nil && os.SameFile(old, current) && bytes.Equal(latest, contents)
}

func sameDirectory(root *os.Root, path string) bool {
	resolved, err := safepath.ResolveExisting(path)
	if err != nil || resolved != path {
		return false
	}
	dir, err := root.Stat(".")
	entry, statErr := os.Lstat(path)
	return err == nil && statErr == nil && os.SameFile(dir, entry)
}

func updateAgent(library, exe string, checkDirectory func(string) error) error {
	base, err := safepath.ResolveExisting(library)
	if os.IsNotExist(err) && exe == "" {
		return nil
	}
	if err != nil || checkDirectory == nil {
		return errDirectory
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer parent.Close()
	const folder = "LaunchAgents"
	dir := filepath.Join(base, folder)
	folderInfo, err := parent.Lstat(folder)
	if os.IsNotExist(err) && exe == "" {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if folderInfo != nil && !folderInfo.IsDir() {
		return errDirectory
	}
	if err := checkDirectory(dir); err != nil {
		return err
	}
	if !sameDirectory(parent, base) {
		return errDirectory
	}
	if folderInfo == nil {
		if err := parent.Mkdir(folder, 0700); err != nil {
			return err
		}
	}
	root, err := parent.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	safe := func() bool { return checkDirectory(dir) == nil && sameDirectory(root, dir) }
	if !safe() {
		return errDirectory
	}
	old, contents, err := readAgent(root)
	if err != nil {
		return err
	}
	if exe == "" {
		if old == nil {
			return nil
		}
		if !safe() {
			return errDirectory
		}
		if !unchangedAgent(root, old, contents) {
			return errConflict
		}
		return root.Remove(agentName)
	}
	data := agentData(exe)
	if bytes.Equal(data, contents) {
		return nil
	}
	return publishAgent(root, safe, old, contents, data)
}

// Publish only a complete plist. Never overwrite an unrelated item.
func publishAgent(root *os.Root, safe func() bool, old os.FileInfo, contents, data []byte) error {
	tmp := ".ucm-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	created, err := f.Stat()
	ownsTemp := func() bool {
		entry, err := root.Lstat(tmp)
		return err == nil && created != nil && os.SameFile(entry, created) && safe()
	}
	defer func() {
		if ownsTemp() {
			_ = root.Remove(tmp)
		}
	}()
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !ownsTemp() {
		return errDirectory
	}
	if old == nil {
		return root.Link(tmp, agentName)
	}
	if !unchangedAgent(root, old, contents) {
		return errConflict
	}
	return root.Rename(tmp, agentName)
}
