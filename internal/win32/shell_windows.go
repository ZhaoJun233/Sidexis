//go:build windows

package win32

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// ResolveExplorerCommand 根据目标路径生成安全的 explorer.exe 启动参数，不做命令行拼接注入
func ResolveExplorerCommand(rawPath string) (args []string, err error) {
	cleaned := strings.TrimSpace(rawPath)
	if cleaned == "" {
		return nil, errors.New("目标路径为空")
	}
	if !filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, `\\`) || strings.ContainsAny(cleaned, `"`) {
		return nil, errors.New("仅允许本地绝对路径")
	}
	absPath, err := filepath.Abs(cleaned)
	if err != nil {
		return nil, fmt.Errorf("解析路径失败: %w", err)
	}

	info, statErr := os.Stat(absPath)
	if statErr == nil {
		if info.IsDir() {
			return []string{absPath}, nil
		}
		return []string{"/select," + absPath}, nil
	}

	// 若具体日志文件已被清理，退回到存在的父目录
	parent := filepath.Dir(absPath)
	if pInfo, pErr := os.Stat(parent); pErr == nil && pInfo.IsDir() {
		return []string{parent}, nil
	}
	return nil, fmt.Errorf("路径不存在: %s", absPath)
}

// OpenPathInExplorer 在 Windows 资源管理器中定位文件或打开目录
func OpenPathInExplorer(rawPath string) error {
	args, err := ResolveExplorerCommand(rawPath)
	if err != nil {
		return err
	}
	cmd := exec.Command("explorer.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: false,
	}
	return cmd.Start()
}
