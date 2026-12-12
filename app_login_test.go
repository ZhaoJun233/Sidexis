package main

import (
	"context"
	"github.com/ZhaoJun233/sidexis/internal/config"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSubscriptionLogin(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ClaudeDir = t.TempDir()
	a, path := newTestAppWithHome(t, t.TempDir(), cfg)
	const platform = "OpenAI / Codex"
	subject := "one@example.invalid"
	a.loginFn = func(context.Context, string) (config.LoginResult, error) {
		return config.LoginResult{Provider: platform, Subject: subject, Plan: "prolite"}, nil
	}
	for range 2 {
		if err := a.LoginSubscription(platform, ""); err != nil {
			t.Fatal(err)
		}
	}
	accounts := a.GetSnapshot().Config.Subscriptions
	if len(accounts) != 1 || !accounts[0].Linked || accounts[0].Plan != "prolite" {
		t.Fatal(accounts)
	}
	first := accounts[0].ID
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), subject) || strings.Contains(string(data), "prolite") {
		t.Fatal("保存了原始账号或套餐")
	}
	subject = "two@example.invalid"
	if a.LoginSubscription(platform, first) == nil || a.LoginSubscription(platform, "") != nil || len(a.GetSnapshot().Config.Subscriptions) != 2 {
		t.Fatal("多账号未隔离")
	}
	entered := make(chan struct{})
	a.loginFn = func(ctx context.Context, _ string) (config.LoginResult, error) {
		close(entered)
		<-ctx.Done()
		return config.LoginResult{Provider: platform, Subject: "late"}, nil
	}
	finished := make(chan error, 1)
	go func() { finished <- a.LoginSubscription(platform, "") }()
	<-entered
	if a.LoginSubscription(platform, "") == nil {
		t.Fatal("允许并发登录")
	}
	if !a.TogglePrivacy() {
		t.Fatal("未开启隐私")
	}
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("接受迟到响应")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未取消")
	}
	if a.LoginSubscription(platform, "") == nil || a.GetSnapshot().Config.Subscriptions[0].Plan != "" {
		t.Fatal("隐私保护失效")
	}
	if _, err := a.UpdateConfig(config.Patch{SubscriptionChange: &config.SubscriptionChange{ID: first, Remove: true}}); err != nil || len(a.GetSnapshot().Config.Subscriptions) != 1 {
		t.Fatal(err)
	}
}
