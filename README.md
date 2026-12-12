<p align="center">
  <img src="frontend/public/sidexis.png" width="80" alt="Sidexis 图标">
</p>

<h1 align="center">Sidexis</h1>

<p align="center">
  <strong>Windows 11 上的 AI 编程会话侧边栏</strong><br>
  在编辑器旁看 Claude Code 和 Codex CLI 的上下文余量、子任务进度和估算费用。
</p>

<p align="center">
  <a href="https://github.com/ZhaoJun233/Sidexis/releases/download/v0.1.0/Sidexis-0.1.0-windows-amd64.zip"><strong>下载 v0.1.0 · Windows x64 便携版</strong></a> ·
  <a href="https://github.com/ZhaoJun233/Sidexis/releases/download/v0.1.0/SHA256SUMS.txt">SHA256</a> ·
  <a href="https://github.com/ZhaoJun233/Sidexis/releases/latest">最新发布</a>
</p>

<p align="center">
  <a href="#第一次使用">第一次使用</a> ·
  <a href="#隐私与费用">隐私与费用</a> ·
  <a href="#从源码构建">从源码构建</a>
</p>

<p align="center">
  <a href="docs/images/sidebar.png"><img src="docs/images/sidebar.png" width="288" alt="侧边栏中，搜索优化会话已用 43% 的上下文，回归测试正在运行"></a>
  <a href="docs/images/requests.png"><img src="docs/images/requests.png" width="504" alt="宽查询视图中，今日 12 条请求按总耗时降序排列，展开首条查看 Token 构成"></a>
  <br>
  <sub>侧边栏与宽查询视图 · 实际界面使用模拟数据，点击图片查看大图</sub>
</p>

## 在写代码时看进度

- **同时开了几个终端？** Sidexis 默认跟随活跃会话。想一直看「搜索优化」，就在顶部选中它并锁定会话。图中已用 43% 的上下文，还剩约 11.4 万 Token。
- **回归测试跑到哪了？** 点「子 Agent」里的任务名，执行日志会只显示相关记录。再选「异常」，就能集中查看报错。
- **今天哪次请求最慢？** 展开「宽查询视图」，选「今日」，按总耗时降序排列。图中最慢的一次用了 18.3 秒，点开这一行可查看输入、输出和缓存用量。也可以切到「当前会话」或「近 7 天」。

## 第一次使用

需要 Windows 11 x64 和 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。在[发布页](https://github.com/ZhaoJun233/Sidexis/releases/tag/v0.1.0)下载便携 ZIP 和 `SHA256SUMS.txt`。本版程序未签名，Windows 可能提示未知发布者。用 PowerShell 在下载目录运行以下命令，确认输出与校验文件中的哈希一致后，解压并运行 `sidexis.exe`。

```powershell
Get-FileHash .\Sidexis-0.1.0-windows-amd64.zip -Algorithm SHA256
```

1. **选择数据源。** 默认启用 Claude Code。使用 Codex CLI 或其他工具时，打开设置，在「本机 Agent 自动发现」中点「重新扫描」，勾选可导入的来源，再点「导入已选」。
2. **发一次新请求。** 在接入的工具中继续对话。等工具写入本地日志后，在侧边栏顶部选择会话，查看上下文和执行日志。
3. **移动窗口。** 按住顶部六点把手或主窗口空白处自由拖动。按 `Alt+Shift+S` 折叠成胶囊，拖动胶囊可移动它，单击可展开。切换形态或重启时，窗口按上次拖动后的相对位置恢复。重新设置贴边方向会清除自由位置。
4. **查看提醒。** 上下文触及红线或工具等待审批时，Sidexis 会显示随主题和背景变化的 Win32 通知。点击带会话的通知可回到对应会话。通知不调用 PowerShell。关闭窗口后程序仍驻留托盘，完全退出请在托盘菜单选择「退出 Sidexis」。

**还在显示「等待 Agent 会话」？** 检查来源是否启用、目录是否可读、日志是否有新记录。隐私模式关闭时，也可手动添加配置根目录。例如，Codex CLI 默认选择 `.codex`，无需选到 `sessions`。部分工具只能被发现，不同工具记录的用量和子任务信息也有差异。详见[数据源与支持范围](DESIGN.md#数据源)。

## 订阅账号与额度

在设置的「订阅账号」中点击「OpenAI / Codex 登录导入」，在官方浏览器页面选择账号并授权。请先安装官方 Codex CLI，确保 PATH 中的 `codex.exe` 可信。登录后会按账号分配随机别名，显示官方返回的套餐、窗口及积分。刷新时重新授权，选错账号不会覆盖原记录。可随时取消等待，5 分钟后超时。移除只删除本地记录。详见[平台支持和授权限制](DESIGN.md#订阅账号与额度池)。

所有平台仍可选择「导入订阅账号」，按用量面板手动填写或选择[单账号 JSON 文件](DESIGN.md#订阅账号与额度池)。手动记录用不同别名区分，与登录记录分开。多个模型共用额度时，在同一个池中填写模型列表，侧边栏会标注「共享」。

订阅快照不会自动同步。采集满 15 分钟或到达重置时间后，侧边栏隐藏过期数值。手动刷新时请提供该账号所有额度池的新快照。重启后保留账号偏好和登录匹配摘要，需重新导入套餐和额度。第三方渠道余额和本地预算单独显示，Sidexis 不根据会话日志推断订阅账号或触发订阅额度提醒。

## 隐私与费用

Sidexis 只读本地会话日志，不控制 Agent 进程，不修改 Hook，也不另建会话数据库。隐藏会话会将它从实时列表移除，原始日志仍保留。

- **共享屏幕前**，建议开启「隐私脱敏」和「勿扰静音」。隐私模式默认关闭，开启后会遮盖可识别的用户路径和常见密钥格式。会话名和自由文本仍可能包含敏感信息，请先检查截图与通知预览。
- **本机配置**保存在 `%APPDATA%\Sidexis\config.json`，包含偏好、数据源路径、会话别名、订阅平台与账号别名、本地标识和额度规则。请勿分享配置、备份或真实日志。普通启动会注册当前用户的 `sidexis://` 协议，开机自启默认关闭。
- **费用**按日志用量和价格规则估算。缺少价格时可能显示 `--`，实际扣费以服务商账单为准。
- **第三方余额与本地预算**规则默认留空。本地预算按日志计算。启用外部额度规则后，Sidexis 会向指定服务发送 GET 请求，可能携带配置的凭据。请仅使用可信端点和渠道专用的只读凭据，优先引用环境变量，避免把密钥写入 URL。

> **公开演示请使用独立的 Windows 测试账户。** `./sidexis.exe --mock` 会额外启动模拟回放，已启用的真实数据源仍会同时运行。

## 从源码构建

在 Windows 11 x64 上用 PowerShell 7 打开仓库根目录。已验证的工具组合为 Go 1.27.4、Wails CLI 2.17.2、Node.js 24 和 pnpm 12。首次安装 Wails CLI 后，请确保 Go 的可执行文件目录已加入 `PATH`。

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

[架构与统计口径](DESIGN.md) · [开发与验证清单](PLAN.md) · [Go 依赖](go.mod) · [前端依赖](frontend/package.json)
