# Sidexis 开发与验证清单

[首次构建](README.md) · [架构与数据源](DESIGN.md)

## 准备工作

在 Windows 11 上打开 PowerShell 7，进入仓库根目录。按 README 安装 Go、Wails CLI、Node.js 和 pnpm。用 `wails doctor` 检查 WebView2 等运行依赖。竞态检测还需要与当前 Go 工具链兼容的 C 编译器，常规构建保持 `CGO_ENABLED=0`。

## 自动化检查

全新工作目录中先生成前端资源。每条命令均应成功退出。若依赖安装失败，先核对工具版本和锁文件，避免直接更新依赖。

```powershell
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
wails build
```

如果遇到 `frontend/dist` 没有可嵌入文件的错误，请先确认 `pnpm build` 已生成 `frontend/dist/index.html`。前端脚本见 [package.json](frontend/package.json)，Wails 的安装、构建和开发服务命令见 [wails.json](wails.json)。

## Windows 桌面验收

选择没有真实日志、既有实例或外部额度规则的测试账户。程序采用单实例模式，启动时会注册用户级协议。已有实例可能接收第二次启动的参数。

```powershell
.\build\bin\sidexis.exe --mock
```

1. 确认侧边栏和托盘图标出现。观察模拟会话的上下文占用至少变化两次。
2. 用托盘菜单折叠、恢复窗口，确认展开后的尺寸和贴边位置符合预期。试用默认热键 `Alt+Shift+S`。
3. 切换会话，检查日志、子任务和宽查询视图。使用合成路径检查隐私模式，避免把真实日志带入截图或测试夹具。
4. 关闭窗口，确认托盘仍可恢复应用。从托盘退出后，确认窗口消失且进程结束。

## 修改和提交前复核

| 改动范围 | 重点检查 |
| --- | --- |
| 新数据源 | 在[注册表](internal/ingestion/registry/registry.go)关联发现、实时与历史解析。用合成数据覆盖超长行、半行、截断、轮换和未知事件。 |
| 会话与界面 | 保持 Hub 单写者约束。核对 [Go 快照](internal/domain/state.go)与[前端类型](frontend/src/types/sidexis.ts)，验证选择、隐藏、恢复和隐私切换。 |
| 配置与额度 | 验证损坏配置回退、凭据保护以及隐私占位符不会覆盖原值。测试使用模拟服务。 |
| Windows 集成 | 验证热键、托盘退出、通知定位和监听资源释放。 |

用 `git status --short`、`git diff --cached --stat` 和 `git diff --cached --check` 核对候选文件。逐项检查差异、作者信息和待推送历史，排除个人目录、访问凭据、真实日志、配置备份和内部记录。保留构建所需图标和清单，生成的绑定、前端资源、可执行文件及分发包留在本地。
