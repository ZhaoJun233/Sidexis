package main

import (
	"context"
	"errors"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/subscription"
)

type subscriptionLogin func(context.Context, string) (config.LoginResult, error)

func (a *App) SubscriptionLogins() []string { return subscription.Providers() }

func (a *App) CancelSubscriptionLogin() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.loginCancel != nil {
		a.loginCancel()
	}
}

// 等待浏览器期间不持配置锁，返回后再基于最新配置核对账号。
func (a *App) LoginSubscription(provider, target string) error {
	a.mu.Lock()
	if a.closing || a.runCtx == nil || a.cfg.PrivacyMode || a.loginCancel != nil {
		a.mu.Unlock()
		return errors.New("当前无法登录，请检查隐私模式或已有登录任务")
	}
	ctx, cancel := context.WithTimeout(a.runCtx, 5*time.Minute)
	a.loginCancel = cancel
	a.wg.Add(1)
	a.mu.Unlock()
	defer a.wg.Done()
	defer func() { cancel(); a.mu.Lock(); a.loginCancel = nil; a.mu.Unlock() }()
	login := a.loginFn
	if login == nil {
		login = subscription.Login
	}
	result, err := login(ctx, provider)
	a.configMu.Lock()
	defer a.configMu.Unlock()
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return errors.New("登录超时，请重试")
	case context.Canceled:
		return errors.New("登录已取消")
	}
	if err != nil {
		return err
	}
	if result.Provider != provider {
		return errors.New("登录平台不匹配")
	}
	_, err = a.updateConfigLocked(config.Patch{SubscriptionChange: result.Change(target)})
	if err != nil {
		return errors.New("导入失败，请核对登录账号和配置写入权限")
	}
	return nil
}
