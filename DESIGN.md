# Sidexis 架构与数据处理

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

1. [应用层](app.go)读取配置并为已启用的来源创建适配器。`--mock` 会额外启动模拟回放，真实适配器仍按配置运行。
2. [文件监听](internal/ingestion/watcher.go)处理日志变化。[增量读取器](internal/ingestion/tailer.go)按换行符读取 JSONL，保留尚未写完的半行。适配器将各工具的记录转换为 [SessionEvent](internal/domain/events.go)。
3. [Hub](internal/hub/hub.go)用单个 goroutine 维护会话状态。事件、会话切换、配置变化与快照读取通过 channel 传入。前端通过 `GetSnapshot` 获取快照，并[订阅 `sidexis:state`](frontend/src/hooks/useSidexisState.ts) 更新界面。
4. [Windows 托盘和热键](internal/win32/tray_hotkey_windows.go)共用隐藏消息窗口。关闭主窗口后仍可通过托盘或热键恢复。托盘退出会触发应用关闭，取消后台任务并释放资源。

## 窗口与胶囊

[拖动手势](frontend/src/hooks/useWindowDrag.ts)在鼠标移动达到 4 像素时启动。主窗口将拖动交给 Wails，排除交互控件、文本选择区和滚动条。胶囊由 [Win32](internal/win32/monitor_windows.go) 移动，拖动后抑制本次点击，单击仍可展开。

松开鼠标后，[应用层](app.go)在 `placement` 中记录显示器工作区中心和窗口在可移动范围内的横纵比例。主窗口、宽查询和胶囊共用这组位置。切换形态或重启时，应用按工作区和 DPI 重算窗口矩形，限制在可见范围内。设置贴边方向或垂直偏移会清除 `placement`，恢复贴边布局。

## 统计口径

- **上下文**。占用比例取决于当前上下文用量与模型窗口。默认提醒和红线分别为 65% 和 80%。[模型表](internal/domain/models.go)无法匹配且没有其他窗口信息时，默认窗口为 200,000 Token。可在设置中修正窗口和价格。
- **请求明细**。[查询服务](internal/query/service.go)从内存读取当前会话。今天从本地零点起算，近 7 天包含今天和前 6 个自然日。跨会话查询扫描已启用来源的日志，默认缓存 30 秒，可手动刷新。
- **费用和额度**。费用依赖日志用量、价格规则和换算汇率。缺少价格时无法给出可靠金额。[额度管理器](internal/quota/manager.go)支持本地预算、New API、OpenRouter 与自定义 GET 请求。外部规则默认未配置，配置后默认轮询间隔为 300 秒。

## 存储、通知和隐私

Sidexis 没有自建会话数据库。原始日志由各工具维护，偏好和规则由[配置模块](internal/config/config.go)写入 `%APPDATA%\Sidexis\config.json`，先写临时文件，再原子重命名。配置损坏时会尝试保留损坏副本并回退到默认设置。备份也可能包含敏感内容。

额度凭据可引用环境变量，也可通过 Windows DPAPI 加密后保存。凭据保护不覆盖端点、路径和会话别名等普通配置字段。携带凭据访问非回环地址时需要 HTTPS。启用外部查询前请确认服务归属和凭据权限。只填写该渠道专用的只读凭据，不要填写官方账号密钥。环境变量和常见密钥前缀的拦截无法识别任意自定义密钥。

## 订阅账号与额度池

从设置顶部逐个添加订阅，使用不同的本地别名区分同平台账号。可按自己有权查看的用量面板录入，或选择一个符合下方格式的 JSON。刷新按钮只更新所选账号，用较新的快照整体替换该账号的池。移除立即清除账号及快照。配置只保存平台、别名与本地随机 ID，重启后需重新导入数值。隐私模式隐藏别名、模型和池名并禁止导入。请避免在别名里填写个人信息。

| 平台 | 采集依据与边界 |
| --- | --- |
| Google Antigravity（反重力，默认选项） | 以 [Models & Quota](https://antigravity.google/docs/cli/commands/usage/) 面板为准。同一模型组共用一行，按窗口区分。CLI 1.5.22 起用户可自行用 `agy usage --json` 查看数据，Gemini API Key 模式不支持。Sidexis 不执行该命令，也不直接解析 CLI 原始输出。 |
| OpenAI / Codex | [官方说明](https://developers.openai.com/codex/app-server/)区分多个额度池和窗口。按用户可见的各池逐个填写，若已用比例明确，可用 100 减已用百分比。 |
| Claude | [Claude Code 状态栏](https://code.claude.com/docs/en/statusline)的 5 小时与 7 日窗口分别记录。网关的消费上限单独处理。 |
| Gemini CLI | 依照[自身用量信息](https://geminicli.com/docs/reference/commands/)填写，与反重力保持独立。 |
| GitHub Copilot、Cursor、Kimi、Qwen、Windsurf、Z.ai、MiniMax、Kilo Code、OpenCode、其他 | 统一录入或选择转换后的 JSON。按各自账号实际显示的单位和池填写。未验证自动查询或原生文件兼容性。 |
| New API、OpenRouter、自定义 GET | 独立第三方余额规则。New API 模板按默认每美元 500000 单位换算，其他倍率需自行配置。OpenRouter 新规则使用[官方 Key 查询](https://openrouter.ai/docs/api/reference/limits)。请求统计与预算仍各自独立。 |

订阅全部采用用户确认的快照，不验证签名、不登录、不自动读凭据或调用 Agent。会话日志没有可靠的渠道和账号信息，只凭 Agent 或模型无法绑定订阅，因此不参与订阅展示和提醒。订阅快照不发送告警。外部规则变更时，Hub 丢弃旧配置的晚到结果。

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

[隐私模式](internal/domain/redact.go)按规则遮盖可识别的路径和密钥，原始日志保持不变。会话名和自由文本仍可能含有敏感信息。屏幕共享前建议开启隐私脱敏和勿扰静音，先检查日志摘要及通知预览。
