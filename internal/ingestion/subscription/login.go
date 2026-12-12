// Package subscription 只在用户发起登录时读取账户，不参与会话日志采集。
package subscription

import (
	"context"
	"errors"
	"github.com/ZhaoJun233/sidexis/internal/config"
	"golang.org/x/sys/windows"
)

const codex = "OpenAI / Codex"
const kilo = "Kilo Code"

var errLogin = errors.New("官方登录未完成或账号信息不可用，请重新授权")
var errBrowser = errors.New("无法安全打开官方授权页")

func Providers() []string {
	list := []string{codex}
	if kiloEnabled() {
		list = append(list, kilo)
	}
	return list
}

func Login(ctx context.Context, provider string) (config.LoginResult, error) {
	switch provider {
	case codex:
		return loginCodex(ctx)
	case kilo:
		if kiloEnabled() {
			return loginKilo(ctx, kiloClientID, openBrowser, nil)
		}
	}
	return config.LoginResult{}, errors.New("该平台暂不支持登录导入")
}

func openBrowser(address string) error {
	url, err := windows.UTF16PtrFromString(address)
	if err != nil || windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL) != nil {
		return errBrowser
	}
	return nil
}
