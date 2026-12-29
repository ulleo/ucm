//go:build !darwin && !windows

package loginitem

import "errors"

func setLoginItem(string, func(string) error) error {
	return errors.New("当前系统不支持登录后自动启动远程阅读。")
}
