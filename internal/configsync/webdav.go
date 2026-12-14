package configsync

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultRemotePath 是同步包在 WebDAV 挂载根目录下的默认相对路径
	DefaultRemotePath = "sidexis/config-profile.v1.json"
	// defaultWebDAVTimeout 是单次 WebDAV 网络请求超时时间
	defaultWebDAVTimeout = 15 * time.Second
	// maxWebDAVResponseBytes 限制单次 WebDAV 响应读取上限（1 MiB）
	maxWebDAVResponseBytes = 1 << 20
)

// WebDAVOptions 配置通用标准 RFC 4918 WebDAV 客户端（品牌无关，支持任意标准 WebDAV 服务端）
type WebDAVOptions struct {
	BaseURL    string
	Username   string
	Password   string
	RemotePath string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// WebDAVClient 实现严格安全边界的标准 WebDAV 非敏感配置同步客户端
type WebDAVClient struct {
	baseURL    *url.URL
	authHeader string
	remotePath string
	client     *http.Client
}

// NewWebDAVClient 校验端点安全边界（强制 HTTPS + 回环例外）并构造标准 WebDAV 客户端
func NewWebDAVClient(opts WebDAVOptions) (*WebDAVClient, error) {
	parsed, err := ValidateWebDAVEndpoint(opts.BaseURL)
	if err != nil {
		return nil, err
	}
	remotePath := strings.TrimSpace(opts.RemotePath)
	if remotePath == "" {
		remotePath = DefaultRemotePath
	}
	segments, err := splitSafeRelPath(remotePath)
	if err != nil {
		return nil, err
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultWebDAVTimeout
	}
	baseClient := opts.HTTPClient
	if baseClient == nil {
		baseClient = &http.Client{Timeout: timeout}
	} else {
		copied := *baseClient
		if copied.Timeout <= 0 {
			copied.Timeout = timeout
		}
		baseClient = &copied
	}
	origRedirect := baseClient.CheckRedirect
	baseClient.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if err := checkSafeRedirect(next, via); err != nil {
			return err
		}
		if origRedirect != nil {
			return origRedirect(next, via)
		}
		return nil
	}

	var authHeader string
	if opts.Username != "" || opts.Password != "" {
		token := base64.StdEncoding.EncodeToString([]byte(opts.Username + ":" + opts.Password))
		authHeader = "Basic " + token
	}

	return &WebDAVClient{
		baseURL:    parsed,
		authHeader: authHeader,
		remotePath: strings.Join(segments, "/"),
		client:     baseClient,
	}, nil
}

// ValidateRemotePath 校验并归一化 WebDAV 远端相对路径，留空时回退默认路径
func ValidateRemotePath(rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return DefaultRemotePath, nil
	}
	segments, err := splitSafeRelPath(trimmed)
	if err != nil {
		return "", err
	}
	return strings.Join(segments, "/"), nil
}

// ValidateWebDAVEndpoint 强制远端 WebDAV 使用 HTTPS，仅本机回环地址允许 HTTP，禁止 URL 内嵌凭据
func ValidateWebDAVEndpoint(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("WebDAV 端点地址不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("WebDAV 端点地址格式无效")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return nil, errors.New("WebDAV 仅支持 https（或本机回环 http）协议")
	}
	if u.User != nil {
		return nil, errors.New("禁止在 WebDAV 地址中嵌入用户名或密码")
	}
	if u.Hostname() == "" {
		return nil, errors.New("WebDAV 地址缺少主机名")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("WebDAV 基础地址不得包含查询参数或片段")
	}
	if scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return nil, errors.New("非本机回环 WebDAV 端点必须使用 HTTPS")
	}
	u.Scheme = scheme
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, nil
}

// TestConnection 使用有限深度 PROPFIND（Depth: 0）验证端点连通性与 Basic Auth 权限
func (c *WebDAVClient) TestConnection(ctx context.Context) error {
	targetURL := c.buildURL(nil, true)
	resp, _, err := c.do(ctx, "PROPFIND", targetURL, map[string]string{
		"Depth": "0",
	}, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusMultiStatus || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return mapStatusError("连接校验", resp.StatusCode)
}

// EnsureCollection 逐级发送空请求体 MKCOL 确保远端目录存在，并对 405 校验同名文件冲突
func (c *WebDAVClient) EnsureCollection(ctx context.Context, relDir string) error {
	segments, err := splitSafeRelPath(relDir)
	if err != nil {
		return err
	}
	for i := range segments {
		prefix := segments[:i+1]
		dirURL := c.buildURL(prefix, true)
		resp, _, err := c.do(ctx, "MKCOL", dirURL, nil, nil)
		if err != nil {
			return err
		}
		switch resp.StatusCode {
		case http.StatusCreated, http.StatusOK, http.StatusNoContent:
			continue
		case http.StatusMethodNotAllowed:
			// 目标已存在（可能是目录或同名文件），用 PROPFIND Depth: 0 核实其是否为集合目录
			ok, checkErr := c.isCollection(ctx, dirURL)
			if checkErr != nil {
				return checkErr
			}
			if !ok {
				return errors.New("远端目录路径被同名普通文件占用，无法写入配置")
			}
		default:
			return mapStatusError("创建同步目录", resp.StatusCode)
		}
	}
	return nil
}

// Push 先确保同步包通过脱敏守卫与远端目录就绪，再以 PUT 上传非敏感配置（支持可选 If-Match 乐观锁）
func (c *WebDAVClient) Push(ctx context.Context, bundle SafeConfigBundle, ifMatchETag string) (string, error) {
	payload, err := MarshalSafeBundle(bundle)
	if err != nil {
		return "", err
	}
	segments, err := splitSafeRelPath(c.remotePath)
	if err != nil {
		return "", err
	}
	if len(segments) > 1 {
		if err := c.EnsureCollection(ctx, strings.Join(segments[:len(segments)-1], "/")); err != nil {
			return "", err
		}
	}

	headers := map[string]string{
		"Content-Type": "application/json; charset=utf-8",
	}
	if etag := strings.TrimSpace(ifMatchETag); etag != "" {
		headers["If-Match"] = etag
	}
	fileURL := c.buildURL(segments, false)
	resp, _, err := c.do(ctx, http.MethodPut, fileURL, headers, payload)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return strings.TrimSpace(resp.Header.Get("ETag")), nil
	}
	return "", mapStatusError("上传配置快照", resp.StatusCode)
}

// Pull 从 WebDAV 拉取非敏感配置快照并执行严格反序列化与敏感内容复核
func (c *WebDAVClient) Pull(ctx context.Context) (SafeConfigBundle, string, error) {
	segments, err := splitSafeRelPath(c.remotePath)
	if err != nil {
		return SafeConfigBundle{}, "", err
	}
	fileURL := c.buildURL(segments, false)
	resp, body, err := c.do(ctx, http.MethodGet, fileURL, map[string]string{
		"Accept": "application/json",
	}, nil)
	if err != nil {
		return SafeConfigBundle{}, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SafeConfigBundle{}, "", mapStatusError("拉取配置快照", resp.StatusCode)
	}
	bundle, err := ParseSafeBundle(body)
	if err != nil {
		return SafeConfigBundle{}, "", err
	}
	return bundle, strings.TrimSpace(resp.Header.Get("ETag")), nil
}

func (c *WebDAVClient) isCollection(ctx context.Context, targetURL string) (bool, error) {
	resp, body, err := c.do(ctx, "PROPFIND", targetURL, map[string]string{
		"Depth": "0",
	}, nil)
	if err != nil {
		return false, err
	}
	if resp.StatusCode != http.StatusMultiStatus && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return false, mapStatusError("检查目录属性", resp.StatusCode)
	}
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, ":collection") || strings.Contains(lower, "<collection"), nil
}

func (c *WebDAVClient) do(ctx context.Context, method, targetURL string, headers map[string]string, body []byte) (*http.Response, []byte, error) {
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, reader)
	if err != nil {
		return nil, nil, errors.New("构造 WebDAV 请求失败")
	}
	req.Header.Set("User-Agent", "Sidexis-ConfigSync/1.0")
	if c.authHeader != "" {
		req.Header.Set("Authorization", c.authHeader)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		// 隔离底层网络错误，绝不回显包含 Basic Auth 或敏感细节的内部报文
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, errors.New("WebDAV 请求超时")
		}
		if errors.Is(err, context.Canceled) {
			return nil, nil, errors.New("WebDAV 请求已取消")
		}
		if strings.Contains(err.Error(), "禁止") {
			return nil, nil, err
		}
		return nil, nil, errors.New("WebDAV 网络连接失败，请检查地址与网络状态")
	}
	defer resp.Body.Close()

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxWebDAVResponseBytes+1))
	if len(data) > maxWebDAVResponseBytes {
		return nil, nil, errors.New("WebDAV 响应体积超过 1 MiB 安全上限")
	}
	if readErr != nil {
		return nil, nil, errors.New("读取 WebDAV 响应失败")
	}
	return resp, data, nil
}

func (c *WebDAVClient) buildURL(segments []string, trailingSlash bool) string {
	u := *c.baseURL
	var rawParts []string
	var decParts []string
	if u.Path != "" {
		for _, seg := range strings.Split(strings.Trim(u.Path, "/"), "/") {
			if seg == "" {
				continue
			}
			decParts = append(decParts, seg)
			rawParts = append(rawParts, url.PathEscape(seg))
		}
	}
	for _, seg := range segments {
		decParts = append(decParts, seg)
		rawParts = append(rawParts, url.PathEscape(seg))
	}
	path := "/" + strings.Join(decParts, "/")
	rawPath := "/" + strings.Join(rawParts, "/")
	if trailingSlash && !strings.HasSuffix(path, "/") {
		path += "/"
		rawPath += "/"
	}
	u.Path = path
	if rawPath != path {
		u.RawPath = rawPath
	} else {
		u.RawPath = ""
	}
	return u.String()
}

func splitSafeRelPath(rel string) ([]string, error) {
	rel = strings.ReplaceAll(strings.TrimSpace(rel), `\`, "/")
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return nil, errors.New("同步路径不能为空")
	}
	rawSegments := strings.Split(rel, "/")
	out := make([]string, 0, len(rawSegments))
	for _, seg := range rawSegments {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			return nil, errors.New("同步路径包含非法段")
		}
		out = append(out, seg)
	}
	return out, nil
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func checkSafeRedirect(next *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 5 {
		return errors.New("禁止 WebDAV 过多重定向")
	}
	origin := via[0].URL
	if next.URL.User != nil || !strings.EqualFold(next.URL.Scheme, origin.Scheme) || !strings.EqualFold(next.URL.Host, origin.Host) {
		return errors.New("禁止 WebDAV 跨源或协议降级重定向")
	}
	return nil
}

func mapStatusError(action string, status int) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("%s失败：WebDAV 账号或密码无效（HTTP 401）", action)
	case http.StatusForbidden:
		return fmt.Errorf("%s失败：无访问权限或目标被服务端拒绝（HTTP 403）", action)
	case http.StatusNotFound:
		return fmt.Errorf("%s失败：远端尚未存在配置快照或路径不存在（HTTP 404）", action)
	case http.StatusMethodNotAllowed:
		return fmt.Errorf("%s失败：远端存在同名资源冲突或方法不受支持（HTTP 405）", action)
	case http.StatusPreconditionFailed:
		return fmt.Errorf("%s失败：远端配置已被其他设备更新（HTTP 412）", action)
	case http.StatusUnsupportedMediaType:
		return fmt.Errorf("%s失败：请求格式不被服务端接受（HTTP 415）", action)
	case http.StatusServiceUnavailable:
		return fmt.Errorf("%s失败：WebDAV 服务当前未启用或不可用（HTTP 503）", action)
	default:
		return fmt.Errorf("%s失败：远端返回 HTTP %d", action, status)
	}
}
