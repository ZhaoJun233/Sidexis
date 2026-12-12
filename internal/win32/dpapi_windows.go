//go:build windows

package win32

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// dpapiPrefix 标记密文已由 Windows 原生 DPAPI 加密保护
	dpapiPrefix = "dpapi:"
	// cryptprotectUIForbidden 禁止 DPAPI 弹出交互对话框，确保后台静默运行
	cryptprotectUIForbidden = 0x01
)

var (
	crypt32DLL             = windows.NewLazySystemDLL("crypt32.dll")
	kernel32DPAPI          = windows.NewLazySystemDLL("kernel32.dll")
	procCryptProtectData   = crypt32DLL.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32DLL.NewProc("CryptUnprotectData")
	procLocalFree          = kernel32DPAPI.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

// IsProtectedString 判断字符串是否为 DPAPI 加密后的密文格式
func IsProtectedString(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), dpapiPrefix)
}

// ProtectString 使用当前 Windows 登录用户上下文的 DPAPI（CryptProtectData）加密敏感凭据
func ProtectString(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	raw := []byte(plaintext)
	inBlob := dataBlob{
		cbData: uint32(len(raw)),
		pbData: &raw[0],
	}
	var outBlob dataBlob
	desc, _ := windows.UTF16PtrFromString("SidexisQuotaSecret")

	r1, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		uintptr(unsafe.Pointer(desc)),
		0,
		0,
		0,
		cryptprotectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", fmt.Errorf("DPAPI 加密凭据失败: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	cipherBytes := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	copied := make([]byte, len(cipherBytes))
	copy(copied, cipherBytes)
	return dpapiPrefix + base64.StdEncoding.EncodeToString(copied), nil
}

// UnprotectString 使用 Windows 原生 DPAPI（CryptUnprotectData）解密已落盘的凭据密文
func UnprotectString(encoded string) (string, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return "", nil
	}
	if !strings.HasPrefix(trimmed, dpapiPrefix) {
		return "", errors.New("凭据格式无效：缺少 dpapi: 前缀")
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(trimmed, dpapiPrefix))
	if err != nil {
		return "", fmt.Errorf("解码 DPAPI 密文失败: %w", err)
	}
	if len(cipherBytes) == 0 {
		return "", nil
	}

	inBlob := dataBlob{
		cbData: uint32(len(cipherBytes)),
		pbData: &cipherBytes[0],
	}
	var outBlob dataBlob

	r1, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		cryptprotectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", fmt.Errorf("DPAPI 解密凭据失败: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	plainBytes := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	out := make([]byte, len(plainBytes))
	copy(out, plainBytes)
	return string(out), nil
}
