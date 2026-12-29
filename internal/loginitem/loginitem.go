// Package loginitem changes the current user's login item only on request.
package loginitem

import (
	"errors"
	"os"
	"path/filepath"
)

const BackgroundArg = "--viewer-background"
const label = "com.ulleo.ucm.viewer"

var errConflict = errors.New("同名登录启动项不是 ucm 创建的，已保留原项。")

// SetEnabled registers the running executable or removes its login item.
// On macOS checkDirectory guards the destination against protected sources.
func SetEnabled(enable bool, checkDirectory func(string) error) error {
	if !enable {
		return setLoginItem("", checkDirectory)
	}
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return errors.New("无法确认 ucm 的安装路径。")
	}
	return setLoginItem(exe, checkDirectory)
}
