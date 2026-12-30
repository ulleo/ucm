package remote

import "errors"

// TrayState reads only local preferences. Rendering the menu must not probe
// network shares, enumerate adapters or refresh the service's listeners.
func TrayState(s *Service) (background, enabled, colorIcon bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.cfg.Background, !s.closed && s.cfg.Enabled, s.cfg.ColorTrayIcon
}

func Background(s *Service) bool {
	background, _, _ := TrayState(s)
	return background
}

func (s *Service) SetColorTrayIcon(color bool) (State, error) {
	defer s.controlsChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	next.ColorTrayIcon = color
	if err := s.save(next); err != nil {
		return State{}, err
	}
	return s.state(), nil
}

func (s *Service) controlsChanged() {
	if notify := s.options.ControlsChanged; notify != nil {
		notify()
	}
}

func (s *Service) SetBackground(background, loginStart bool) (State, error) {
	if loginStart && !background {
		return State{}, errors.New("请先开启后台运行")
	}
	defer s.controlsChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return State{}, s.failure
	}
	if s.closed {
		return State{}, errors.New("正在退出")
	}
	next := s.cfg
	next.Background, next.LoginStart = background, loginStart
	change := next.LoginStart != s.cfg.LoginStart
	install := s.options.SetLoginItem
	if change {
		if install == nil {
			return State{}, errors.New("当前系统不支持登录启动")
		}
		if err := install(loginStart, s.settings.CheckOutputDirectory); err != nil {
			return State{}, err
		}
	}
	if err := s.save(next); err != nil {
		if change {
			if undo := install(s.cfg.LoginStart, s.settings.CheckOutputDirectory); undo != nil {
				return State{}, errors.Join(err, errors.New("无法还原系统登录启动项"), undo)
			}
		}
		return State{}, err
	}
	return s.state(), nil
}
