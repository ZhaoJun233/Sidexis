package subscription

import (
	"strings"
	"testing"
)

func TestKiloClientIDValidationAndDefaultDisabled(t *testing.T) {
	if kiloClientID != "" {
		t.Fatalf("默认构建下 kiloClientID 必须为空，实际 %q", kiloClientID)
	}
	if kiloEnabled() {
		t.Fatal("未注入 kiloClientID 时默认应关闭 Kilo 登录入口")
	}

	valid := []string{
		"https://example.com/.well-known/sidexis-kilo-client.json",
		"https://demo-user.github.io/sidexis/kilo-client.json",
	}
	for _, u := range valid {
		if err := ValidateKiloClientID(u); err != nil {
			t.Fatalf("合法 client_id 被误拒 %q: %v", u, err)
		}
	}

	invalid := []string{
		"",
		"http://example.com/client.json",
		"https://user:pass@example.com/client.json",
		"https://example.com/client.json?foo=bar",
		"https://example.com/client.json#frag",
		"https://example.com",
		"https://example.com/",
	}
	for _, u := range invalid {
		if err := ValidateKiloClientID(u); err == nil {
			t.Fatalf("非法 client_id 未被拦截: %q", u)
		}
	}
}

func TestBuildMarshalAndValidateKiloClientMetadata(t *testing.T) {
	const targetID = "https://example.com/.well-known/sidexis-kilo-client.json"
	doc, err := BuildKiloClientMetadata(targetID, "")
	if err != nil {
		t.Fatalf("构造元数据失败: %v", err)
	}
	raw, err := MarshalKiloClientMetadata(doc)
	if err != nil {
		t.Fatalf("序列化元数据失败: %v", err)
	}
	parsed, err := ParseAndValidateKiloClientMetadata(raw)
	if err != nil {
		t.Fatalf("反序列化校验失败: %v", err)
	}
	if parsed.ClientID != targetID || parsed.Scope != KiloScope || parsed.TokenEndpointAuthMethod != "none" {
		t.Fatalf("解析结果与预期不符: %+v", parsed)
	}

	// 校验各类非法元数据必须被拒绝
	badCases := []struct {
		name   string
		mutate func(*KiloClientMetadata)
	}{
		{"回环域名", func(d *KiloClientMetadata) { d.ClientID = "https://127.0.0.1/client.json" }},
		{"额外回调地址", func(d *KiloClientMetadata) { d.RedirectURIs = append(d.RedirectURIs, "http://127.0.0.1:9999/cb") }},
		{"错误授权方式", func(d *KiloClientMetadata) { d.TokenEndpointAuthMethod = "client_secret_basic" }},
		{"越权scope", func(d *KiloClientMetadata) { d.Scope = "kilo-gateway:admin" }},
		{"非https主页", func(d *KiloClientMetadata) { d.ClientURI = "http://example.com" }},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			bad := doc
			bad.RedirectURIs = append([]string(nil), doc.RedirectURIs...)
			bad.GrantTypes = append([]string(nil), doc.GrantTypes...)
			bad.ResponseTypes = append([]string(nil), doc.ResponseTypes...)
			tc.mutate(&bad)
			if err := ValidateKiloClientMetadata(bad); err == nil {
				t.Fatalf("预期拒绝场景 %s，却校验通过", tc.name)
			}
		})
	}

	// 未知字段与尾随脏数据必须被拒绝
	if _, err := ParseAndValidateKiloClientMetadata([]byte(strings.Replace(string(raw), `"scope":`, `"unknown":1,"scope":`, 1))); err == nil {
		t.Fatal("包含未知字段的 JSON 应被拒绝")
	}
	if _, err := ParseAndValidateKiloClientMetadata(append(raw, []byte("{}")...)); err == nil {
		t.Fatal("包含尾随 JSON 数据的输入应被拒绝")
	}
}
