# Sidexis 架构与数据处理

简体中文 · [English](DESIGN.en.md)

[使用与构建](README.md) · [开发与验证](PLAN.md)

## 数据源

[注册表](internal/ingestion/registry/registry.go)定义各工具的候选目录、实时适配器和历史查询入口。手动接入时填写配置根目录。比如 Codex CLI 使用 `%USERPROFILE%\.codex` 时，选择 `.codex`，由适配器定位其下的 `sessions`。

| 来源 | 目录和支持范围 |
| --- | --- |
| Claude Code | 默认启用 `%USERPROFILE%\.claude`，读取 `projects` 下的会话。发现时也检查 `CLAUDE_CONFIG_DIR`。 |
| Codex CLI | 检查 `CODEX_HOME` 和 `%USERPROFILE%\.codex`，读取 `sessions`。 |
| Pi Coding Agent、GitHub Copilot CLI、Gemini CLI、Qwen Code | 通过[通用适配器](internal/ingestion/transcript/adapter.go)读取匹配的本地记录。 |
| Cursor、Antigravity、OpenCode、Cline、Roo Code、Kilo Code | 支持特定文件布局。只有数据库或云端记录时，可能无法获取会话。 |
| Qoder、Orca | 可发现，尚未提供实时和历史解析。 |

[本机发现](internal/discovery/scanner.go)会核对实际日志路径，识别指向同一日志目录的多个入口。发现新来源后，用户可以在设置里导入。暂停或移除来源会停止对应监听，不删除原始文件。不同工具记录的字段有差异，缺失的用量或子任务信息可能无法显示。

## 从日志到界面

1. [应用层](app.go)读取配置并为已启用的来源创建适配器。`--mock` 会额外启动模拟回放，真实适配器仍按配置运行。模拟用量不计入真实预算；公开录制使用隔离测试账户，移除真实来源并关闭外联。
2. [文件监听](internal/ingestion/watcher.go)处理日志变化。[增量读取器](internal/ingestion/tailer.go)按换行符读取 JSONL，保留尚未写完的半行。适配器将各工具的记录转换为 [SessionEvent](internal/domain/events.go)。
3. [Hub](internal/hub/hub.go)用单个 goroutine 维护会话状态。事件、会话切换、配置变化与快照读取通过 channel 传入。前端通过 `GetSnapshot` 获取快照，并[订阅 `sidexis:state`](frontend/src/hooks/useSidexisState.ts) 更新界面。
4. [Windows 托盘和热键](internal/win32/tray_hotkey_windows.go)共用隐藏消息窗口。关闭主窗口后仍可通过托盘或热键恢复。托盘退出会触发应用关闭，取消后台任务并释放资源。

## 窗口与胶囊

[拖动手势](frontend/src/hooks/useWindowDrag.ts)在鼠标移动达到 4 像素时启动。主窗口将拖动交给 Wails，排除交互控件、文本选择区和滚动条。胶囊由 [Win32](internal/win32/monitor_windows.go) 移动，拖动后抑制本次点击，单击仍可展开。

松开鼠标后，[应用层](app.go)在 `placement` 中记录显示器工作区中心和窗口在可移动范围内的横纵比例。主窗口、宽查询和胶囊共用这组位置。切换形态或重启时，应用按工作区和 DPI 重算窗口矩形，限制在可见范围内。设置贴边方向或垂直偏移会清除 `placement`，恢复贴边布局。

## 统计口径

- **上下文**。占用比例取决于当前上下文用量与模型窗口。默认提醒和红线分别为 65% 和 80%。[模型表](internal/domain/models.go)无法匹配且没有其他窗口信息时，默认窗口为 200,000 Token。可在设置中修正窗口和价格。
- **请求明细**。[查询服务](internal/query/service.go)从内存读取当前会话最近 500 条请求。Hub 按原生会话标识和进程内监听实例分别保存状态，同标识请求按完整完成时间合并，完全等时优先保留字典序靠前的来源类型和来源标识，同来源按请求号升序入窗，保留最近 500 条，最后才转换为毫秒显示。宽查与紧凑明细用进程内稳定的不透明行键，行键不进入同步或摘要。当前上下文、日志和子任务来自最近收到事件的活跃实例。告警按会话节流，红线周期与待汇总错误按实例维护。停用只移除对应实例；同路径复启不继承旧记录。实例编号不写入配置、深链或导出。今天从本地零点起算，近 7 天包含今天和前 6 个自然日。跨会话查询扫描已启用来源的日志，默认缓存 30 秒，可手动刷新。
- **费用和额度**。侧栏逐实例协调原生累计和去重逐笔估算，不叠加同一笔，命中自定义单价时按覆盖价估算。再跨实例相加，不受明细窗口限制。累计 Token 采用饱和加法，超过安全整数上限时显示下界。费用依赖日志用量、价格规则和换算汇率。缺少价格时无法给出可靠金额。[额度管理器](internal/quota/manager.go)支持本地预算、New API、OpenRouter 与自定义 GET 请求。外部自动轮询新装和升级默认关闭，历史合法间隔保留为自定义档。本地预算独立按日或月重置。仅未接入的内置默认来源允许缺失。本机配置只记录该来源是否接入，WebDAV 不同步此标记。写失败保留待写状态，后续扫描、偏好保存和退出时补写。切源时隔离查询代次，等待旧适配器退出并清理会话后才合并新来源数据。宽查按开始日标识统计窗口，跨日完成要求刷新，导出复核原统计日。明确配置或已接入的来源失联（含重启后）、扫描失败或截断不产生有效观测，也不解除预警。合并实时请求后复核缺失来源，缓存命中沿用原观测时间，已知失败使旧缓存失效。隐私额度标题仅拼接脱敏后非空的字段。缺价时费用未知或仅展示已知下界，不解除预警；Token 独立按 int64 累加，溢出视为不完整。隐私下单卡刷新仅重算本地预算。跨期时中止旧批次，优先核算新周期，不自动重试被中止的手动外联。本机自动轮询开关、WebDAV 服务器地址（含端口）和凭据不同步。同步包没有单独的本机监听端口字段，但额度模板保留目标 URL 中显式指定的端口，回环地址也不例外。拉取新增或改目标的外部规则后，需本机确认才启用。
- **异常与 KPI**。[分类器](internal/errcluster/classifier.go)确定性区分限流、超时、网络、工具失败、权限拒绝、上下文超限和其他。日志与请求分开计数。错误率 =（失败＋限流）÷（成功＋失败＋限流），分母为空取零，未知单列。有效耗时均值向下取整，P95 取排序后第 `ceil(0.95 × n)` 项（从 1 起）。价格不全标注部分估算。
- **摘要**。[离线导出](internal/telemetry/exporter.go)仅 JSON/CSV，不提供回环 `/metrics` 服务。宽查询沿用筛选并核对快照代次，设置页为全范围摘要。JSON 和 CSV 的汇总及分组均以 `tokensSaturated` 标记超过 2⁵³−1 的下界，JSON 缺省为假。

## 存储、通知和隐私

Sidexis 没有自建会话数据库。原始日志由各工具维护，偏好和规则由[配置模块](internal/config/config.go)写入 `%APPDATA%\Sidexis\config.json`，先写临时文件，再原子重命名。配置损坏时会尝试保留损坏副本并回退到默认设置。备份也可能包含敏感内容。

额度凭据可引用环境变量，也可通过 Windows DPAPI 加密后保存。凭据保护不覆盖端点、路径和会话别名等普通配置字段。访问非回环地址一律需要 HTTPS。启用外部查询前请确认服务归属和凭据权限。只填写该渠道专用的只读凭据，不要填写官方账号密钥。环境变量和常见密钥前缀的拦截无法识别任意自定义密钥。

## 订阅账号与额度池

额度的数值状态（缺失、仅数值、有比例）、新鲜度（未知、新鲜、将过期、已过期）、最近尝试（无、成功、失败）互相独立。重置倒计时过点仅提示，不自动补满。过期后置灰上次余量，重启不保留。手选池保持固定，过期时胶囊回退到上下文，悬停查看历史。一键逐个刷新先展示清单，点击开始才依次授权；手动多池逐池确认过期值。

[额度选择逻辑](frontend/src/utils/quota.ts)按本地账号 ID 分组。切换账号时，优先选择可计算比例的池，其次是仅有剩余数值的有效池。点击分组内的额度池可以直接选中它。手动池按账号内规范名、官方池按来源键和窗口角色或积分类别复用随机标识。展示序号不参与匹配，失选后须重新选择。选择只影响展示，侧边栏、宽查询和胶囊共用同一选择。第三方余额和本地预算在展开列表中单列。

[额度卡片](frontend/src/components/QuotaStrip.tsx)突出显示剩余比例（剩余量除以限额）。[上下文细条](frontend/src/components/ContextMeter.tsx)表示当前会话已用比例。[胶囊](frontend/src/components/CollapsedPill.tsx)优先显示订阅余量，零余量仍显示 0%。无有效比例时回退为上下文占用，若此时也无会话则显示「暂无」。

从设置顶部逐个添加订阅。所有平台都可手动或 JSON 导入。登录按钮由后端按构建能力提供。刷新只更新对应账号，重启后需重新采集。配置保存平台、别名、本地随机 ID 和登录记录的加盐 SHA-256 匹配摘要，摘要仍需保密。套餐和额度只在内存中保存。隐私模式隐藏别名、套餐、模型和池名，禁止导入并取消等待。移除清除本地记录，不撤销服务端授权。请避免在别名里填写个人信息。

以下核对范围是第三方应用可公开接入且能在隔离授权下确认订阅的接口。未找到合适接口只表示本次未确认，身份登录本身不能证明购买了套餐或还有额度。

| 平台 | 采集依据与边界 |
| --- | --- |
| Google Antigravity（反重力） | [条款](https://antigravity.google/terms/)限制直接使用官方凭据。[agy usage --json](https://antigravity.google/docs/cli/commands/usage/)可按已有登录查看额度，未确认独立登录和账号绑定接口。 |
| OpenAI / Codex | 登录导入。[App Server](https://developers.openai.com/codex/app-server/) 提供 ChatGPT 账号、套餐、多个额度池、窗口和可用积分。 |
| Claude | [官方条款](https://code.claude.com/docs/en/legal-and-compliance)明确限制第三方提供 Claude.ai 登录。可参照[状态栏](https://code.claude.com/docs/en/statusline)手动填写。 |
| Gemini CLI | [CLI 认证](https://geminicli.com/docs/get-started/authentication/)与 [Google 身份登录](https://developers.google.com/identity/openid-connect/openid-connect)不同，后者需要自有客户端，未确认可读 CLI 套餐与额度。 |
| GitHub Copilot | [设备流](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps)需要自有 OAuth 应用。[组织席位管理](https://docs.github.com/en/rest/copilot/copilot-user-management)需要组织权限，未确认个人剩余额度接口。 |
| Cursor | [Analytics API](https://cursor.com/docs/account/teams/analytics-api)使用企业管理密钥。 |
| Kimi | [kimi login](https://moonshotai.github.io/kimi-cli/en/reference/kimi-command.html)配置本机 CLI，未确认独立账号及额度查询契约。 |
| Qwen | [Qwen OAuth](https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/)供 CLI 交互使用，未确认第三方只读套餐接口。 |
| Windsurf | [企业 API](https://docs.windsurf.com/windsurf/accounts/api-reference/api-introduction.md)需要服务密钥。 |
| Z.ai | [Coding Plan](https://docs.z.ai/devpack/quick-start.md)通过专用密钥接入，未确认浏览器授权接口。 |
| MiniMax | [M Plan](https://platform.minimax.io/docs/api-reference/api-overview)使用专属 API Key。 |
| Kilo Code | [OAuth 2.1](https://kilo.ai/docs/gateway/oauth) 可读账号、组织和积分，未提供套餐。生产脚本默认注入 HTTPS 客户端声明，`-DisableKiloOAuth` 可关闭。 |
| OpenCode | [Console](https://opencode.ai/docs/zen/)提供工具登录和 API Key，未确认第三方只读账号余额授权。 |
| 其他 | 无统一服务商和授权协议。 |
| New API、OpenRouter、自定义 GET | 独立第三方余额规则。New API 模板按默认每美元 500000 单位换算，其他倍率需自行配置。OpenRouter 新规则使用[官方 Key 查询](https://openrouter.ai/docs/api/reference/limits)。请求统计与预算仍各自独立。 |

Codex 使用独立临时目录、环境变量白名单和 [ephemeral 存储](https://developers.openai.com/codex/config-reference/)，只启动新的 stdio 账户服务，不连接现有 Agent。核对版本为 0.177.3。`initialize` 和 `initialized` 后发起 `account/login/start`，用系统浏览器打开官方地址，匹配 `account/login/completed` 的登录 ID，取消时调用 `account/login/cancel`。`account/read` 返回的邮箱和工作区名称共同参与匹配，不保存原文。缺邮箱拒绝导入，工作区改名可能生成新记录，同邮箱同名工作区无法区分。`account/rateLimits/read` 优先使用多池，缺失时回退单池。窗口按 100 减已用比例显示，不推断请求权限。未返回的值显示未知。关闭输入管道后服务自行退出。不会读取用户已有凭据。

Kilo 需要项目方在自有 HTTPS 地址托管客户端元数据。`client_id` 与文件 URL 一致，`client_name` 为 Sidexis，`redirect_uris` 仅含 `http://127.0.0.1:48737/kilo/callback`，`grant_types` 仅含 `authorization_code`，`response_types` 仅含 `code`，`token_endpoint_auth_method` 为 `none`。构建时通过 Go 链接选项 `-X github.com/ZhaoJun233/sidexis/internal/ingestion/subscription.kiloClientID=自有文档URL` 指定。只请求 `kilo-gateway:profile.read`，使用 PKCE S256、随机 state 和签发方检查，令牌只发往官方 profile 接口。以账号和组织 ID 区分记录。无推理权限、无令牌持久化。取消或 5 分钟超时后不再接受回调。

实现参考了 [CodexBar 的 CLI RPC](https://github.com/steipete/CodexBar/blob/main/docs/codex.md) 和[反重力限制](https://github.com/steipete/CodexBar/blob/main/docs/antigravity.md)。[CC Switch](https://github.com/farion1231/cc-switch/blob/main/docs/guides/codex-official-auth-preservation-guide-zh.md) 管理本机登录缓存及路由，Sidexis 不接管这些配置。会话日志不参与订阅展示和提醒。外部规则变更时，Hub 丢弃旧配置的晚到结果。

单账号 UTF-8 JSON 文件上限 64 KiB，最多 64 个池。以下是合成示例，使用时按实际数据填写时间。`observedAt` 和可选的 `resetAt` 使用带时区的 RFC 3339。采集后 15 分钟或到达重置时间即过期，这个时限是本地展示策略。未提供剩余量时填写 `null`，确实用尽时填写 `0`。`unit` 支持 `percent`、`requests`、`tokens`、`credits`、`usd`，非百分比可选填总量 `limit`。多个模型同池会自动标注共享。

```json
{
  "provider": "Antigravity",
  "account": "工作",
  "observedAt": "2026-12-11T09:00:00+08:00",
  "pools": [
    {"pool":"Gemini 组", "models":["Flash", "Pro"], "shared":true, "unit":"percent", "remaining":72, "resetAt":"2026-12-11T12:00:00+08:00"},
    {"pool":"其他窗口", "unit":"requests", "remaining":null}
  ]
}
```

## 通知与协议

[通知模块](internal/notify/notifier.go)先检查勿扰状态，按隐私设置处理标题和正文，再将内容和会话链接转义成 XML。[Win32 通知窗](internal/win32/notice_windows.go)在托盘消息线程内解析并绘制提示，跟随主题和背景，不启动 PowerShell。点击正文时，程序用会话 ID 定位会话。投递失败时尝试托盘气泡。普通启动会注册当前用户的 `sidexis://session/<id>` 协议入口，`--mock` 跳过注册。

[隐私模式](internal/domain/redact.go)按白名单展示，原始日志保持不变。禁用离线摘要导出、日志原文复制和旧明细 CSV 导出。数字仍反映活跃度，已导出的文件及剪贴板历史无法撤回。屏幕共享前建议开启隐私脱敏和勿扰静音，先检查日志摘要及通知预览。

## 安装与卸载

[Setup 向导](build/windows/setup.nsi)将便携 ZIP 中的程序安装到当前用户选择的目录。首次安装默认不创建桌面和开始菜单快捷方式，也不开启登录自启。首次安装需空目录。启动时只读核对当前路径的 Windows 启动项，仅认带双引号的完整反斜杠路径（按 Windows 序数规则忽略大小写，不认领外观相似的异路径），空值或缺键视为无登记，其他格式、指向他处或读取失败时禁用自启开关。仅允许已登记的原目录同版修复，拒绝跨版本覆盖。先检查占用和双指纹，再备份、替换主程序与卸载器，更新指纹和附加任务，最后提交版本；提交前失败尝试还原。卸载核对本版及双指纹，保留配置、日志和无关文件。迁移目录或从 0.1.0 升级时先卸载再安装。

`wails.json` 的 `info.productVersion` 控制 PE 版本、安装包命名、`--version` 和 Codex 客户端版本。生产脚本在同一组链接参数中注入版本及可选 Kilo 元数据。安装包构建核验便携 ZIP、主程序、图标和 NSIS 3.13 的 SHA256，再解出安装包载荷与便携主程序比对。
