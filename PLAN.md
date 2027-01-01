# Sidexis 开发与验证清单

简体中文 · [English](PLAN.en.md)

[首次构建](README.md) · [架构与数据源](DESIGN.md)

## 准备工作

在 Windows 11 上打开 PowerShell 7，进入仓库根目录。按 README 安装 Go、Wails CLI、Node.js 和 pnpm。用 `wails doctor` 检查 WebView2 等运行依赖。竞态检测还需要与当前 Go 工具链兼容的 C 编译器，常规构建保持 `CGO_ENABLED=0`。

## 自动化检查

全新工作目录中先生成前端资源。每条命令均应成功退出。若依赖安装失败，先核对工具版本和锁文件，避免直接更新依赖。

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true # PowerShell 7.4+
Push-Location frontend
try {
  pnpm install --frozen-lockfile
  pnpm exec tsc --noEmit
  pnpm test --run
  pnpm build
} finally {
  Pop-Location
}
```

回到根目录后检查后端。`go test` 使用 `-count=1` 跳过已有测试结果缓存。

```powershell
$env:CGO_ENABLED = '0'
go vet ./...
go test -count=1 ./...
try {
  $env:CGO_ENABLED = '1'
  go test -race -count=1 ./...
} finally {
  $env:CGO_ENABLED = '0'
}
./build/windows/build-app.ps1 -SkipFrontend -DisableKiloOAuth
./build/windows/build-app.ps1 -SkipFrontend
```

如果遇到 `frontend/dist` 没有可嵌入文件的错误，请先确认 `pnpm build` 已生成 `frontend/dist/index.html`。前端脚本见 [package.json](frontend/package.json)，Wails 的安装、构建和开发服务命令见 [wails.json](wails.json)。

## Windows 桌面验收

选择没有真实日志、既有实例或外部额度规则的测试账户。`--mock` 使用独立单实例标识并跳过协议注册，仍需隔离配置、用户目录与 Agent 日志目录。普通启动会注册用户级协议。已有同模式实例可能接收第二次启动的参数。

```powershell
.\build\bin\sidexis.exe --mock
```

1. 确认侧边栏和托盘图标出现。观察模拟会话的上下文占用至少变化两次。
2. 拖动主窗口的把手和空白区。按 `Alt+Shift+S` 折叠，拖动胶囊并确认松手后仍折叠。单击展开，切换宽查询，退出后重启。检查相对位置和屏幕边界，重新选择贴边方向后应恢复贴边。
3. 切换会话，检查日志、子任务和宽查询视图。使用合成路径检查隐私模式，避免把真实日志带入截图或测试夹具。
4. 触发会话提醒，核对 Win32 通知的主题、背景、点击定位和勿扰行为。检查通知期间没有启动 PowerShell 子进程。
5. 关闭窗口，确认托盘仍可恢复应用。从托盘退出后，确认窗口消失且进程结束。
6. 独立导入同一平台的两个模拟账号。用箭头快切账号，再从分组选池。检查剩余比例、重置时间和独立的余额与预算区。确认上下文细条显示占用，胶囊优先显示订阅余量，在额度过期后回退到上下文占用。

7. 录制前移除真实来源并禁用外联，模拟用量不得计入真实预算。核对数值、新鲜度和尝试结果互不覆盖；重置倒计时过点提示、历史余量置灰且重启清空。检查升级后外部自动轮询关闭、历史合法间隔保留为自定义档，本地预算仍独立重置。逐个刷新须先确认开始，手动多池逐池确认。
8. 对照[统计口径](DESIGN.md#统计口径)验证七类异常、最近 500 条和本地自然日、终态分母、均值向下取整、最近秩 P95、部分估算。检查宽查询筛选和设置页全范围离线 JSON/CSV 摘要，无回环 `/metrics` 服务。隐私模式须禁用摘要导出、日志复制和旧明细 CSV 导出。统计仍反映活跃度，已有文件与剪贴板历史不可撤回。
9. 固定 10,000 条合成样本，记录纯计算、缓存命中、冷扫描耗时和峰值内存；同参数比较功能开关前后的程序大小，保留环境和样本说明。

## 修改和提交前复核

| 改动范围 | 重点检查 |
| --- | --- |
| 新数据源 | 在[注册表](internal/ingestion/registry/registry.go)关联发现、实时与历史解析。用合成数据覆盖超长行、半行、截断、轮换和未知事件。 |
| 会话与界面 | 保持 Hub 单写者约束。核对 [Go 快照](internal/domain/state.go)与[前端类型](frontend/src/types/sidexis.ts)，验证选择、隐藏、恢复和隐私切换。 |
| 配置与额度 | 验证损坏配置回退、凭据保护以及隐私占位符不会覆盖原值。测试使用模拟服务。 |
| Windows 集成 | 验证热键、托盘退出、通知定位和监听资源释放。 |

用 `git status --short`、`git diff --cached --stat` 和 `git diff --cached --check` 核对候选文件。逐项检查差异、作者信息和待推送历史，排除个人目录、访问凭据、真实日志、配置备份和内部记录。保留构建所需图标和清单，生成的绑定、前端资源、可执行文件及分发包留在本地。

## 发布 Windows x64 便携版与安装版

[Windows CI](.github/workflows/windows.yml)在推送到 `main` 和提交 PR 时运行上述自动化检查，验证两种 Kilo 构建、版本、便携包和安装器载荷。工作流只有仓库内容读取权限，不创建发布。

1. 核对 `wails.json` 与 `frontend/package.json` 的版本，检查远端标签和发布记录。确认 `main` 的目标提交通过 CI。
2. 从该提交全新检出并构建。构建前后用 `git rev-parse HEAD` 和 `git status --short` 核对提交及工作树。用 `go version -m` 核对架构和 `CGO_ENABLED=0`。检查签名和本机路径，ZIP 只收录 `sidexis.exe`。
3. 以 `wails.json` 的 `info.productVersion` 为准。两次构建分别重定向 `--version` 标准输出，核对退出码 0、`Sidexis 0.2.0`、无窗口或托盘及 PE 版本。检查 Kilo 元数据仅存在于启用版。在隔离环境中无参数启动，核对窗口和托盘退出。
4. 从可信构建生成 `SHA256SUMS.txt`，每行 SHA256、两个空格、精确文件名，分别为 `Sidexis-0.2.0-windows-amd64.zip` 与 `sidexis.exe`，不得重复。使用 PowerShell 7.4+ 和 7-Zip：`./build/windows/build-setup.ps1 -ReleaseZip ./dist/Sidexis-0.2.0-windows-amd64.zip -Sha256Sums ./dist/SHA256SUMS.txt`。可用 `-NsisZip` 指定缓存的 NSIS 3.13 ZIP，`-SevenZip` 指定 `7z.exe`。脚本校验双哈希、图标和 NSIS，再解出 Setup 载荷比对。
5. 断网隔离账户下测试其他盘符、中文和空格路径、首次三项未勾选和各选项独立变化。核对 0.1.0 → 0.2.0 直接覆盖被拒绝，先卸载保留配置再安装。验证同版修复、文件替换拦截、占用中止、跨目录和降级拒绝。同版修复注入中途失败，逐项比对旧双文件、注册表及快捷方式。检查安装后主程序哈希与 ZIP 一致，卸载清除所属快捷方式、自启及协议，保留配置和无关文件。
6. 确认标签与通过 CI 的提交一致。发布 ZIP、`SHA256SUMS.txt`、Setup 和对应的 `.sha256` 文件及[双语说明](docs/releases/v0.2.0.md)。通过 `gh release download` 和公开下载链接分别回下载，检查附件清单、大小、哈希和校验文件内容。
