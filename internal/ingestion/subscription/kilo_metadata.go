package subscription

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
)

const (
	// DefaultKiloClientName 是公开桌面客户端元数据中的默认应用名
	DefaultKiloClientName = "Sidexis"
	// DefaultKiloClientURI 是默认项目主页地址
	DefaultKiloClientURI = "https://github.com/ZhaoJun233/Sidexis"
	// KiloCallbackURI 是本地回环 OAuth 2.1 回调地址
	KiloCallbackURI = callback
	// KiloScope 是 Kilo Code 只读额度查询所需的最小权限范围
	KiloScope = scope
)

// KiloClientMetadata 描述符合 OAuth Client ID Metadata Document 规范的静态客户端元数据
type KiloClientMetadata struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri,omitempty"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
}

// ValidateKiloClientID 校验用于构建期注入或静态托管的 Kilo OAuth 客户端元数据 HTTPS URL
func ValidateKiloClientID(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("kiloClientID 不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("kiloClientID 不是合法 URL: %w", err)
	}
	if u.Scheme != "https" {
		return errors.New("kiloClientID 必须使用 https 协议")
	}
	if u.Host == "" || u.Hostname() == "" {
		return errors.New("kiloClientID 缺少主机名")
	}
	if u.User != nil {
		return errors.New("kiloClientID 禁止嵌入用户信息或凭据")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("kiloClientID 不得包含查询参数或片段")
	}
	if u.Path == "" || u.Path == "/" {
		return errors.New("kiloClientID 必须指向具体静态文档路径")
	}
	return nil
}

// BuildKiloClientMetadata 构造面向任意 HTTPS 静态站点或 GitHub Pages 的客户端元数据文档
func BuildKiloClientMetadata(clientID, clientURI string) (KiloClientMetadata, error) {
	if strings.TrimSpace(clientURI) == "" {
		clientURI = DefaultKiloClientURI
	}
	doc := KiloClientMetadata{
		ClientID:                strings.TrimSpace(clientID),
		ClientName:              DefaultKiloClientName,
		ClientURI:               strings.TrimSpace(clientURI),
		RedirectURIs:            []string{KiloCallbackURI},
		GrantTypes:              []string{"authorization_code"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
		Scope:                   KiloScope,
	}
	if err := ValidateKiloClientMetadata(doc); err != nil {
		return KiloClientMetadata{}, err
	}
	return doc, nil
}

// ValidateKiloClientMetadata 严格核验元数据文档与 Sidexis 本地 PKCE OAuth 2.1 客户端契约一致
func ValidateKiloClientMetadata(doc KiloClientMetadata) error {
	if err := ValidateKiloClientID(doc.ClientID); err != nil {
		return err
	}
	u, _ := url.Parse(doc.ClientID)
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return errors.New("client_id 必须是可被远端授权服务器访问的公网 HTTPS 地址")
	}
	if strings.TrimSpace(doc.ClientName) == "" {
		return errors.New("client_name 不能为空")
	}
	if doc.ClientURI != "" {
		cu, err := url.Parse(doc.ClientURI)
		if err != nil || cu.Scheme != "https" || cu.Host == "" || cu.User != nil {
			return errors.New("client_uri 必须是不含凭据的合法 https URL")
		}
	}
	if !slices.Equal(doc.RedirectURIs, []string{KiloCallbackURI}) {
		return fmt.Errorf("redirect_uris 必须严格等于 [%s]", KiloCallbackURI)
	}
	if !slices.Equal(doc.GrantTypes, []string{"authorization_code"}) {
		return errors.New(`grant_types 必须严格等于 ["authorization_code"]`)
	}
	if !slices.Equal(doc.ResponseTypes, []string{"code"}) {
		return errors.New(`response_types 必须严格等于 ["code"]`)
	}
	if doc.TokenEndpointAuthMethod != "none" {
		return errors.New(`桌面公开客户端的 token_endpoint_auth_method 必须为 "none"`)
	}
	if doc.Scope != KiloScope {
		return fmt.Errorf("scope 必须严格等于 %q", KiloScope)
	}
	return nil
}

// MarshalKiloClientMetadata 校验并输出格式化静态 JSON 字节流
func MarshalKiloClientMetadata(doc KiloClientMetadata) ([]byte, error) {
	if err := ValidateKiloClientMetadata(doc); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// ParseAndValidateKiloClientMetadata 严格解析并核验静态 JSON 元数据文件（拒绝未知字段与尾随脏数据）
func ParseAndValidateKiloClientMetadata(raw []byte) (KiloClientMetadata, error) {
	if len(raw) == 0 || len(raw) > 16*1024 {
		return KiloClientMetadata{}, errors.New("元数据文档为空或超过 16 KiB 安全上限")
	}
	var doc KiloClientMetadata
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return KiloClientMetadata{}, fmt.Errorf("解析元数据 JSON 失败: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return KiloClientMetadata{}, errors.New("元数据文档包含多余 JSON 内容")
	}
	if err := ValidateKiloClientMetadata(doc); err != nil {
		return KiloClientMetadata{}, err
	}
	return doc, nil
}
