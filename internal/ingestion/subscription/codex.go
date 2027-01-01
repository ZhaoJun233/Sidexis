package subscription

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
)

var clientVersion = "0.2.0"

// 只给独立 stdio 服务传入必要的系统变量，禁止继承密钥、模型端点、用户配置和项目目录。
func codexCommand(path, dir string) *exec.Cmd {
	cmd := exec.Command(path, "app-server", "-c", `cli_auth_credentials_store="ephemeral"`, "--listen", "stdio://")
	cmd.Dir = dir
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + filepath.Join(os.Getenv("SystemRoot"), "System32")}
	for _, name := range []string{"CODEX_HOME", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP"} {
		cmd.Env = append(cmd.Env, name+"="+dir)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd
}

func loginCodex(ctx context.Context) (config.LoginResult, error) {
	var empty config.LoginResult
	path, err := exec.LookPath("codex.exe")
	if err != nil || !filepath.IsAbs(path) {
		return empty, errors.New("需要在 PATH 中安装官方 Codex CLI（codex.exe）")
	}
	dir, err := os.MkdirTemp("", "sidexis-login-*")
	if err != nil {
		return empty, errLogin
	}
	cmd := codexCommand(path, dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return empty, errLogin
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		in.Close()
		os.RemoveAll(dir)
		return empty, errLogin
	}
	// 只关闭自建服务的管道。服务收到 EOF 后自行退出，不终止任何进程。
	defer func() {
		in.Close()
		done := make(chan struct{})
		go func() { cmd.Wait(); os.RemoveAll(dir); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}()
	stop := context.AfterFunc(ctx, func() { out.Close() })
	defer stop()
	return codexSession(ctx, out, in, openBrowser)
}

type message struct {
	ID                    json.RawMessage
	Method                string
	Result, Params, Error json.RawMessage
}

type channelRPC struct {
	reader *bufio.Reader
	writer *json.Encoder
}

func (c channelRPC) receive() (message, error) {
	var m message
	line, err := c.reader.ReadSlice('\n')
	if err != nil || json.Unmarshal(line, &m) != nil {
		return m, errLogin
	}
	return m, nil
}

var errRPC = errors.New("官方接口未提供数据")

func (c channelRPC) request(id int, method string, params any, result any) error {
	if c.writer.Encode(map[string]any{"id": id, "method": method, "params": params}) != nil {
		return errLogin
	}
	for {
		m, err := c.receive()
		if err != nil {
			return err
		}
		if string(m.ID) != strconv.Itoa(id) || m.Method != "" {
			continue
		}
		if len(m.Error) > 0 && string(m.Error) != "null" {
			return errRPC
		}
		if string(m.Result) == "null" || json.Unmarshal(m.Result, result) != nil {
			return errLogin
		}
		return nil
	}
}

func codexSession(ctx context.Context, out io.Reader, in io.Writer, open func(string) error) (config.LoginResult, error) {
	var empty config.LoginResult
	rpc := channelRPC{bufio.NewReaderSize(out, 1<<20), json.NewEncoder(in)}
	info := map[string]string{"name": "sidexis", "title": "Sidexis", "version": clientVersion}
	if rpc.request(1, "initialize", map[string]any{"clientInfo": info}, &struct{}{}) != nil || rpc.writer.Encode(map[string]string{"method": "initialized"}) != nil {
		return empty, errors.New("无法初始化 Codex 账户服务，请检查 CLI 版本")
	}
	var start struct{ Type, LoginID, AuthURL string }
	if ctx.Err() != nil || rpc.request(2, "account/login/start", map[string]string{"type": "chatgpt"}, &start) != nil || start.Type != "chatgpt" || start.LoginID == "" {
		return empty, errLogin
	}
	pending := true
	defer func() {
		if pending {
			rpc.writer.Encode(map[string]any{"id": 5, "method": "account/login/cancel", "params": map[string]string{"loginId": start.LoginID}})
		}
	}()
	u, err := url.Parse(start.AuthURL)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Host != "auth.openai.com" && u.Host != "chatgpt.com") || ctx.Err() != nil || open(start.AuthURL) != nil {
		return empty, errBrowser
	}
	for {
		m, err := rpc.receive()
		if err != nil || ctx.Err() != nil {
			return empty, errLogin
		}
		if m.Method != "account/login/completed" {
			continue
		}
		var event struct {
			LoginID string
			Success bool
		}
		if json.Unmarshal(m.Params, &event) != nil || event.LoginID != start.LoginID {
			continue
		}
		pending = false
		if !event.Success {
			return empty, errLogin
		}
		break
	}
	var read struct {
		Account struct{ Type, Email, WorkspaceName, PlanType string }
	}
	if rpc.request(3, "account/read", map[string]bool{"refreshToken": false}, &read) != nil || read.Account.Type != "chatgpt" {
		return empty, errLogin
	}
	account := read.Account
	email := strings.ToLower(strings.TrimSpace(account.Email))
	if !strings.Contains(email, "@") || strings.ContainsAny(email+account.WorkspaceName, "\x00\r\n") {
		return empty, errors.New("官方未返回可区分的账号，无法安全导入")
	}
	result := config.LoginResult{Provider: codex, Subject: email + "\x00" + account.WorkspaceName}
	if account.PlanType != "unknown" && safeName.MatchString(account.PlanType) {
		result.Plan = account.PlanType
	}
	var rates struct {
		RateLimits          bucket
		RateLimitsByLimitID map[string]bucket
	}
	err = rpc.request(4, "account/rateLimits/read", map[string]any{}, &rates)
	if err == errRPC {
		return result, nil
	}
	if err != nil {
		return empty, err
	}
	buckets := rates.RateLimitsByLimitID
	if len(buckets) == 0 {
		buckets = map[string]bucket{"codex": rates.RateLimits}
	}
	for i, key := range slices.Sorted(maps.Keys(buckets)) {
		b := buckets[key]
		stableKey := func(role string) string {
			if len(rates.RateLimitsByLimitID) == 0 {
				return "single:" + role
			}
			if strings.TrimSpace(key) == "" {
				return ""
			}
			return role + ":" + key
		}
		name := fmt.Sprintf("池 %d", i+1)
		if safeName.MatchString(key) {
			name += " · " + key
		}
		for j, w := range []*window{b.Primary, b.Secondary} {
			if w == nil {
				continue
			}
			label := name + []string{" 主窗口", " 次窗口"}[j]
			if w.WindowDurationMins > 0 && w.WindowDurationMins <= 525600 {
				label += fmt.Sprintf(" %d 分钟", w.WindowDurationMins)
			}
			pool := config.LoginPool{StableKey: stableKey([]string{"primary", "secondary"}[j]), Pool: label, Unit: "percent"}
			if w.UsedPercent != nil && *w.UsedPercent >= 0 && *w.UsedPercent <= 100 {
				left := 100 - *w.UsedPercent
				pool.Remaining = &left
			}
			if w.ResetsAt > 0 && w.ResetsAt < 253402300800 {
				t := time.Unix(w.ResetsAt, 0)
				pool.ResetAt = &t
			}
			result.Pools = append(result.Pools, pool)
		}
		if !b.Credits.Unlimited && b.Credits.Balance != "" {
			if value, err := strconv.ParseFloat(b.Credits.Balance, 64); err == nil && value >= 0 && value < 1e20 {
				result.Pools = append(result.Pools, config.LoginPool{StableKey: stableKey("credits"), Pool: name + " 积分", Unit: "credits", Remaining: &value})
			}
		}
	}
	return result, nil
}

var safeName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,32}$`)

type bucket struct {
	Primary, Secondary *window
	Credits            struct {
		Balance   string
		Unlimited bool
	}
}
type window struct {
	UsedPercent                  *float64
	WindowDurationMins, ResetsAt int64
}
