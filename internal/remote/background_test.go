package remote_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ulleo/ucm/internal/remote"
)

func TestBackgroundControlsAndStaleLoginLaunch(t *testing.T) {
	opt := options(t)
	var installed []bool
	opt.SetLoginItem = func(enable bool, check func(string) error) error {
		installed = append(installed, enable)
		return nil
	}
	s, _ := start(t, opt)
	if got := s.State(); got.Background || got.LoginStart {
		t.Fatal("后台和登录启动应默认关闭")
	}
	if _, err := s.SetBackground(false, true); err == nil {
		t.Fatal("未启用后台时不能开启登录启动")
	}
	if got, err := s.SetBackground(true, false); err != nil || !got.Background || got.LoginStart || !got.Enabled {
		t.Fatalf("常驻失败 %+v, %v", got, err)
	}
	if got, err := s.SetBackground(true, true); err != nil || !got.LoginStart {
		t.Fatal(err)
	}
	if got, err := s.SetEnabled(false); err != nil || got.Enabled || !got.Background || !got.LoginStart {
		t.Fatal("停服应保留托盘与登录启动", err)
	}
	s.ServiceShutdown()
	opt.LoginLaunch = true
	s = remote.New(opt)
	defer s.ServiceShutdown()
	if !remote.Background(s) || s.State().Enabled {
		t.Fatal("静默启动没有尊重停服状态")
	}
	if _, err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SetBackground(false, false); err != nil || got.Background || got.LoginStart || !got.Enabled {
		t.Fatal("关闭常驻应注销登录启动，不影响当前服务", err)
	}
	if !slices.Equal(installed, []bool{true, false}) {
		t.Fatal(installed)
	}
	s.ServiceShutdown()
	opt.Interfaces = func() []remote.Interface { t.Error("已取消自启不能探测网络"); return nil }
	stale := remote.New(opt)
	defer stale.ServiceShutdown()
	if remote.Background(stale) {
		t.Fatal("旧启动项不能恢复运行")
	}
}

func TestBackgroundSettingRejectsFailedInstallOrSave(t *testing.T) {
	opt := options(t)
	var calls []bool
	fail := true
	opt.SetLoginItem = func(enable bool, check func(string) error) error {
		if fail {
			return errors.New("系统拒绝")
		}
		calls = append(calls, enable)
		return nil
	}
	s := remote.New(opt)
	defer s.ServiceShutdown()
	if _, err := s.SetBackground(true, true); err == nil || s.State().LoginStart || remote.Background(s) {
		t.Fatal("安装失败不能写入偏好")
	}
	if _, err := s.SetBackground(true, false); err != nil {
		t.Fatal(err)
	}
	fail = false
	if err := os.Rename(filepath.Join(opt.StateDir, "remote.json"), filepath.Join(opt.StateDir, "previous.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBackground(true, true); err == nil || s.State().LoginStart || !slices.Equal(calls, []bool{true, false}) {
		t.Fatal("偏好保存失败应回滚启动项", err, calls)
	}
	if _, err := s.SetColorTrayIcon(true); err == nil || s.State().ColorTrayIcon {
		t.Fatal("保存失败后切换了托盘图标")
	}
}

func TestTrayIconPreferenceSurvivesRestart(t *testing.T) {
	opt := options(t)
	opt.SetLoginItem = func(bool, func(string) error) error { t.Fatal("图标设置不应修改登录项"); return nil }
	s := remote.New(opt)
	if s.State().ColorTrayIcon {
		t.Fatal("默认应使用纯色图标")
	}
	if _, err := s.SetColorTrayIcon(true); err != nil {
		t.Fatal(err)
	}
	if background, enabled, color := remote.TrayState(s); background || enabled || !color {
		t.Fatal("修改图标不应开启常驻或远程阅读")
	}
	s.ServiceShutdown()
	next := remote.New(opt)
	defer next.ServiceShutdown()
	if got, err := next.SetBackground(true, false); err != nil || !got.ColorTrayIcon {
		t.Fatal("未沿用上次选择的彩色图标", err)
	}
	if got, err := next.SetColorTrayIcon(false); err != nil || got.ColorTrayIcon || !got.Background || got.Enabled {
		t.Fatal("未能独立切回纯色图标", err)
	}
}
