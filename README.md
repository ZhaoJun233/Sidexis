<p align="center">简体中文 · <a href="README.en.md">English</a></p>

<h1 align="center"><img src="frontend/public/sidexis.png" width="32" alt=""> Sidexis</h1>

<p align="center">
  <strong>Windows 11 上的 AI 编程会话侧边栏</strong><br>
  在编辑器旁切换订阅账号、查看剩余额度，跟踪 Claude Code 和 Codex CLI 的上下文占用、子任务与请求耗时。
</p>

<p align="center">
  <a href="docs/releases/v0.2.0.md"><strong>v0.2.0 更新与升级指南</strong></a> ·
  <a href="https://github.com/ZhaoJun233/Sidexis/releases/latest">最新发布</a>
</p>

<p align="center">
  <a href="#第一次使用">第一次使用</a> ·
  <a href="#订阅账号与额度">订阅账号与额度</a> ·
  <a href="#隐私与费用">隐私与费用</a> ·
  <a href="#从源码构建">从源码构建</a>
</p>

<p align="center">
  <a href="docs/images/session.gif"><img src="docs/images/session.gif" width="540" alt="查看模拟账号与额度池、当前会话的耗时和异常分类，以及额度过期后的胶囊回退"></a><br>
  <sub>使用模拟数据录制。静态截图见<a href="docs/images/sidebar.png">侧边栏</a>、<a href="docs/images/accounts.png">账号分组</a>和<a href="docs/images/requests.png">请求明细</a>。</sub>
</p>

侧边栏默认跟随活跃会话。要持续关注一个任务，在顶部选中会话并点击「锁定会话」。点击「子 Agent」下的任务名可筛选执行日志，选择「异常」可查看报错。

要找出今天最慢的请求，打开「宽查询视图」，选择「今日」，按总耗时降序排列。展开首行即可查看输入、输出和缓存用量。也可以只看「当前会话」或比较「近 7 天」的请求。

## 第一次使用

从 0.1.0 升级时，请先从托盘退出并在 Windows 设置中卸载旧版，再安装新版。卸载保留个人配置和日志，安装器拒绝跨版本覆盖。

需要 Windows 11 x64 和 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。从[发布列表](https://github.com/ZhaoJun233/Sidexis/releases)选择同一版本的程序和校验文件。未签名程序可能提示未知发布者。下例以 0.2.0 为准。

- **便携版**：用可信 `SHA256SUMS.txt` 逐文件核对 ZIP 和解压出的 `sidexis.exe` 后再运行。
- **安装版**：与同名 `.sha256` 核对。向导仅为当前用户安装，支持自选目录。首次安装时桌面快捷方式、开始菜单快捷方式和开机自启默认均不勾选。重装会识别原目录，卸载保留用户配置。

```powershell
Get-FileHash .\Sidexis-0.2.0-windows-amd64.zip -Algorithm SHA256
Get-FileHash .\sidexis.exe -Algorithm SHA256
Get-FileHash .\Sidexis-0.2.0-windows-amd64-Setup.exe -Algorithm SHA256
```

1. **接入工具。** 默认启用 Claude Code。使用 Codex CLI 等其他工具时，打开设置，在「本机 Agent 自动发现」中点击「重新扫描」，勾选来源并点击「导入已选」。
2. **查看会话。** 在已接入的工具中发送一条消息。工具写入本地日志后，在侧边栏顶部选择会话。上下文达到红线或工具等待审批时，点击带会话的桌面通知可回到对应会话。
3. **调整窗口。** 拖动顶部六点把手或窗口空白处即可移动。按 `Alt+Shift+S` 折叠成胶囊，拖动可移动，单击可展开。切换视图或重启后保留相对位置，重新设置贴边方向会清除该位置。
4. **退出程序。** 关闭窗口后程序仍驻留托盘。要完全退出，请在托盘菜单选择「退出 Sidexis」。

若仍显示「等待 Agent 会话」，检查来源是否启用、目录是否可读、日志是否有新记录。关闭隐私模式后也可手动添加配置根目录。Codex CLI 默认选择 `.codex`，无需进入 `sessions`。部分工具仅支持发现，各工具记录的用量和子任务信息也不同。详见[数据源与支持范围](DESIGN.md#数据源)。

## 订阅账号与额度

查看本地会话无需导入订阅。要显示套餐和剩余额度，请在隐私模式关闭时打开设置中的「订阅账号」。

同一平台的多个账号可逐个导入、独立刷新。用「订阅额度」右侧的箭头切换账号，点击账号序号展开分组，再选择要关注的额度池。侧边栏和宽查询视图优先显示所选池的剩余比例与重置时间。第三方余额和本地预算在「独立余额与预算」中单列。切换展示的账号不会更改 CLI 登录。

侧边栏下方的细条显示当前会话的上下文占用。折叠后，胶囊优先显示[订阅余量](docs/images/quota.png)。若所选额度池已移除，请重新选择。官方多池按来源键和窗口类型匹配，不依赖展示序号。若所选额度已过期或无法计算比例，胶囊改为显示[上下文占用](docs/images/context.png)。此时若也没有会话，则显示「暂无」。

- **登录导入。** 默认生产构建支持 OpenAI / Codex 与 Kilo Code 登录导入。OpenAI / Codex 需先安装官方 Codex CLI 并确认 `PATH` 中的 `codex.exe` 可信；Kilo Code 使用基于 GitHub Pages 自托管静态元数据（`https://zhaojun233.github.io/Sidexis/kilo-oauth-client.json`）的 OAuth 2.1 PKCE 只读授权。点击对应平台的「登录导入」，在浏览器官方页面授权后，账号使用随机别名显示返回的套餐、额度窗口或可用积分。刷新需重新授权，选错账号不会覆盖原记录。可随时取消，等待 5 分钟后超时。移除本地记录不会撤销服务端授权。
- **手动导入。** 所有支持的订阅平台都可通过「导入订阅账号」填写用量或选择[单账号 JSON 文件](DESIGN.md#订阅账号与额度池)。用不同别名区分账号，手动记录与登录记录分开。共用额度的模型填在同一池中，侧边栏会标注「共享」。

额度分别标示可用数值、新鲜度和最近刷新结果。采集满 15 分钟或到达重置时间，以较早者为准，订阅上次余量置灰；重置倒计时过点会提示，不推断已补满。历史余量只在内存中，重启后需刷新。「一键逐个刷新」先列清单，点击开始才逐个授权；手动多池要逐池确认过期旧值。

## 请求与异常

宽查询概览按筛选统计。若多个来源使用同一会话标识，当前会话按完整完成时间合并启用来源的请求，取最近 500 条。即使来源同名，也可以单独展开每条请求。侧栏累计费用按来源分别核算后相加；累计 Token 超出安全整数范围时，`≥` 表示下界（1 P = 10¹⁵）。今天从本地零点起，近 7 天含今天和前 6 个自然日。错误率为（失败＋限流）÷（成功＋失败＋限流），未知单列，分母为空时为零。有效耗时均值向下取整，P95 用最近秩。部分请求缺价时只显示已知部分估算。日志和请求分别按限流、超时、网络、工具失败、权限拒绝、上下文超限、其他七类确定性归类。

仅支持离线 JSON/CSV 指标摘要，无回环 `/metrics` 服务。宽查询沿用筛选，设置页导出全范围摘要。JSON 和 CSV 的 `tokensSaturated` 为真时，Token 合计是下界。

## 隐私与费用

Sidexis 只读本地会话日志，不控制 Agent 进程，不修改 Hook，也不另建会话数据库。隐藏会话会将它从实时列表移除，原始日志仍保留。

- **共享屏幕前**，建议开启「隐私脱敏」和「勿扰静音」。隐私模式按白名单展示，禁用离线摘要导出、日志原文复制及旧明细 CSV 导出。数字仍反映活跃度，已导出的文件和剪贴板历史无法撤回。请先检查截图和通知预览。
- **本机配置**保存在 `%APPDATA%\Sidexis\config.json`，包含偏好、数据源路径、会话别名、订阅平台与账号别名、本地标识和额度规则。请勿分享配置、备份或真实日志。普通启动会注册当前用户的 `sidexis://` 协议，开机自启默认关闭。启动时按 Windows 序数规则核对当前程序的启动项，不认领相似字符组成的其他路径；若指向其他程序、格式不是带双引号的完整反斜杠路径或读取失败，设置与托盘开关只读。
- **费用**按日志用量和价格规则估算。缺少价格时可能显示 `--`，实际扣费以服务商账单为准。
- **第三方余额与本地预算**规则默认留空。新装和升级后外部自动轮询默认关闭，历史合法间隔保留为自定义档。本地预算独立按日志核算并按日或月重置。明确配置或已接入的目录失联（包括重启后）、扫描截断或失败时用量未知，不解除已有预警。未使用过的内置默认来源可为空；缓存不会刷新观测时间。若托盘提示接入标记未保存，请恢复配置写权限并保存一次偏好，否则重启后可能无法识别内置来源失联。隐私模式下额度标题省略隐藏字段。全部缺价时费用未知，部分缺价时仅显示已知下界，不影响 Token 核算。隐私模式可单独刷新本地预算，不发外部请求。启用外部额度规则后，Sidexis 会向指定服务发送 GET 请求，可能携带配置的凭据。请仅使用可信端点和渠道专用的只读凭据，优先引用环境变量，避免把密钥写入 URL。
- **配置同步（通用 WebDAV）**在设置页按需启用，采用标准 RFC 4918 WebDAV（`PROPFIND` / `MKCOL` / `PUT` / `GET`）仅按白名单同步非敏感偏好（主题、阈值、币种汇率、自定义单价、模型窗口覆盖与无凭据额度模板）。远端强制 HTTPS（仅本机回环允许 HTTP）并禁止跨源重定向；可选认证凭据通过环境变量或 Windows DPAPI 加密保存，绝不回显明文或写入同步包；导入合并绝不覆盖本机路径、API 凭据、订阅登录摘要与会话别名。本机自动轮询开关、WebDAV 服务器地址（含端口）和凭据不同步。同步包没有单独的本机监听端口字段，但额度模板保留目标 URL 中显式指定的端口，回环地址也不例外。拉取新增或改目标的外部规则后，需本机确认才启用。隐私模式隐藏连接信息并禁用同步。
- **本地规则文件感知（只读）**仅检查全局目录与当前会话工作区下常见 `AGENTS.md` / `CLAUDE.md` 文件是否存在，不读取正文、不写盘；开启隐私模式后仅保留命中数量，隐藏具体文件名与目录线索。

> **公开演示请使用独立的 Windows 测试账户。** `./sidexis.exe --mock` 会额外启动模拟回放，已启用的真实数据源仍会同时运行。模拟用量不计入真实预算。录制前清空真实数据源并禁用外联。

## 从源码构建

在 Windows 11 x64 上用 PowerShell 7 打开仓库根目录。Go 最低版本为 1.27.5。使用 Node.js 24 时，jsdom 31.3.0 要求至少 24.15.0。已验证的工具组合为 Go 1.27.5、Wails CLI 2.17.2、Node.js 24.22.1 和 pnpm 12.6.0。首次安装 Wails CLI 后，请确保 Go 的可执行文件目录已加入 `PATH`。

```powershell
$env:CGO_ENABLED = '0'
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
wails doctor
Push-Location frontend
pnpm install --frozen-lockfile
pnpm build
Pop-Location
pwsh -NoProfile -File build/windows/build-app.ps1 -SkipFrontend
.\build\bin\sidexis.exe
```

产品版本取自 `wails.json` 的 `info.productVersion`，前端版本必须一致。`--version` 只打印版本并退出。打包脚本默认注入仓库的 Kilo 元数据地址，可用 `-KiloClientID` 覆盖或 `-DisableKiloOAuth` 关闭。若未单独构建前端，运行：

```powershell
pwsh -NoProfile -File build/windows/build-app.ps1
```

[main.go](main.go) 会嵌入 `frontend/dist`。全新检出后先构建前端，再执行 Go 检查。开发联调在根目录运行 `wails dev`，单独运行 `pnpm dev` 只会启动前端服务。

[架构与统计口径](DESIGN.md) · [开发与验证清单](PLAN.md) · [Go 依赖](go.mod) · [前端依赖](frontend/package.json)
