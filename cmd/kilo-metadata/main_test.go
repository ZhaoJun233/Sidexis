package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestKiloMetadataCLIGenerateAndValidate(t *testing.T) {
	outFile := filepath.Join(t.TempDir(), "sidexis-kilo-client.json")
	var stdout, stderr bytes.Buffer

	code := run([]string{
		"-client-id", "https://example.com/.well-known/sidexis-kilo-client.json",
		"-out", outFile,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("生成元数据退出码=%d stderr=%s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-validate", outFile}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "校验通过") {
		t.Fatalf("校验生成的元数据失败 code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-client-id", "http://example.com/bad.json"}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("非 HTTPS client-id 应返回非零退出码")
	}
}
