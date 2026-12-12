# Sidexis

Sidexis 是 Windows 11 上的 AI 编程助手会话侧边栏。它读取本地日志，在当前窗口旁显示上下文占用、子任务进度、请求明细和估算费用。你可以在多个会话之间切换，或把侧边栏折叠到屏幕边缘。

## 第一次使用

运行环境需要 Windows 11 和 Microsoft Edge WebView2 Runtime。已有 Windows 压缩包时，先完整解压，再运行 `sidexis.exe`。从源码启动请看下方构建步骤。

1. 初次启动默认启用 Claude Code。打开一个会写入本地日志的会话，产生一次新请求，观察侧边栏的上下文和日志变化。
2. 要接入 Codex CLI 或其他来源，打开设置里的「本机 Agent 自动发现」，点「重新扫描」，勾选可导入的项目后点「导入已选」。也可以手动添加配置根目录。具体目录见[数据源说明](DESIGN.md)。
3. 在顶部选择会话。展开「宽查询视图」可查看当前会话、今天或近 7 天的请求。隐藏会话只改变侧边栏显示，原始文件会保留。
4. 按 `Alt+Shift+S` 唤起窗口并切换折叠状态。关闭窗口后应用仍驻留系统托盘，完全退出请用托盘菜单。

没有看到会话时，先检查数据源是否已启用、目录是否可读、日志是否有新记录。部分工具仅能被发现，日志格式和可用字段也随工具版本变化。需要演示时可运行 `./sidexis.exe --mock`。**模拟回放会与已启用的真实数据源同时运行**，公开演示宜使用独立的 Windows 测试账户。

## 隐私与费用

- Sidexis 不控制 Agent 进程，不修改其 Hook 或会话日志。偏好、数据源路径、会话别名和额度规则保存在 `%APPDATA%\Sidexis\config.json`。启动时会注册当前用户的 `sidexis://` 协议，开机自启默认关闭。
- 隐私模式默认关闭。开启后，界面会遮盖可识别的用户路径和常见密钥格式。自由文本中仍可能含有个人信息。分享截图前请复核，也不要分享配置、备份和真实日志。
- 费用按日志用量与价格规则估算，缺失价格时可能显示 `--`。实际扣费以服务商账单为准。
- 额度规则默认留空。本地预算根据日志计算。启用外部额度规则后会向指定服务发出 GET 请求，可能带有配置的凭据。只使用可信端点，优先引用环境变量，避免把密钥写入 URL。

## 从源码构建

在 Windows 11 x64 上使用 PowerShell 7。已验证的工具组合为 Go 1.27.4、Wails CLI 2.17.2、Node.js 24 和 pnpm 12。项目使用 React 19、TypeScript 和 Vite 6。Go 依赖见 [go.mod](go.mod)，前端依赖见 [package.json](frontend/package.json)。

在仓库根目录执行以下命令。首次安装 Wails CLI 后，请确保 Go 的可执行文件目录已加入 `PATH`。

```powershell
$env:CGO_ENABLED = '0'
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
wails doctor
Push-Location frontend
pnpm install --frozen-lockfile
pnpm build
Pop-Location
wails build
.\build\bin\sidexis.exe
```

[main.go](main.go) 会嵌入 `frontend/dist`。全新检出后先构建前端，再执行 Go 检查。开发联调在根目录运行 `wails dev`，单独运行 `pnpm dev` 只会启动前端服务。

[架构与数据处理](DESIGN.md) 介绍各模块的职责和统计口径。[开发与验证清单](PLAN.md) 列出测试命令、桌面验收步骤和提交检查项。
