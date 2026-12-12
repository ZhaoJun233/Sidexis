package subscription

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
)

// 仅由项目方在构建时指定自有 HTTPS 元数据文档，不接受前端或环境变量提供的客户端身份。
var kiloClientID string

const issuer = "https://uts.kiloapps.io"
const gateway = "https://ai-gateway.kilo.ai"
const scope = "kilo-gateway:profile.read"
const callback = "http://127.0.0.1:48737/kilo/callback"

func kiloEnabled() bool {
	u, err := url.Parse(kiloClientID)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Fragment == "" && u.RawQuery == "" && u.Path != ""
}

func loginKilo(ctx context.Context, id string, open func(string) error, transport http.RoundTripper) (config.LoginResult, error) {
	var empty config.LoginResult
	redirect, _ := url.Parse(callback)
	ln, err := net.Listen("tcp4", redirect.Host)
	if err != nil {
		return empty, errors.New("Kilo 登录回调端口被占用")
	}
	state := rand.Text()
	var secret [32]byte
	rand.Read(secret[:])
	verifier := base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(verifier))
	code := make(chan string, 1)
	server := http.Server{ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return ctx }}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Method != "GET" || r.Host != redirect.Host || r.URL.Path != redirect.Path || q.Get("state") != state || q.Get("iss") != issuer {
			w.WriteHeader(400)
			return
		}
		value := q.Get("code")
		if q.Has("error") {
			value = ""
		}
		select {
		case code <- value:
			io.WriteString(w, "Sidexis: You can close this tab.")
		default:
			w.WriteHeader(409)
		}
	})
	go server.Serve(ln)
	defer server.Close()
	params := url.Values{"response_type": {"code"}, "client_id": {id}, "scope": {scope}, "resource": {gateway}, "redirect_uri": {callback}, "state": {state}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}}
	if ctx.Err() != nil || open(issuer+"/authorize?"+params.Encode()) != nil {
		return empty, errBrowser
	}
	var grant string
	select {
	case <-ctx.Done():
		return empty, errLogin
	case grant = <-code:
	}
	if grant == "" {
		return empty, errLogin
	}
	client := http.Client{Timeout: 15 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {id}, "code": {grant}, "redirect_uri": {callback}, "code_verifier": {verifier}}
	req, _ := http.NewRequestWithContext(ctx, "POST", issuer+"/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tokens struct {
		Issued []struct {
			Scope string
			Token string `json:"access_token"`
		} `json:"issued_tokens"`
	}
	if !readResponse(&client, req, &tokens) || len(tokens.Issued) != 1 || tokens.Issued[0].Scope != scope || tokens.Issued[0].Token == "" {
		return empty, errLogin
	}
	req, _ = http.NewRequestWithContext(ctx, "GET", gateway+"/api/v1/profile", nil)
	req.Header.Set("Authorization", "Bearer "+tokens.Issued[0].Token)
	var profile struct {
		Account      struct{ ID string }
		Organization *struct{ ID string }
		Balance      struct{ Credits *float64 }
	}
	if !readResponse(&client, req, &profile) || profile.Account.ID == "" {
		return empty, errLogin
	}
	subject := profile.Account.ID
	if profile.Organization != nil {
		if profile.Organization.ID == "" {
			return empty, errLogin
		}
		subject += "\x00" + profile.Organization.ID
	}
	result := config.LoginResult{Provider: kilo, Subject: subject}
	if n := profile.Balance.Credits; n != nil {
		available := max(0, *n)
		result.Pools = []config.LoginPool{{Pool: "可用积分", Unit: "credits", Remaining: &available}}
	}
	return result, nil
}

func readResponse(client *http.Client, req *http.Request, dest any) bool {
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	return err == nil && resp.StatusCode == 200 && len(data) <= 65536 && json.Unmarshal(data, dest) == nil
}
