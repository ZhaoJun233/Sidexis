package claude

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

// LineContext 保存单行 JSONL 所属的会话与文件上下文信息
type LineContext struct {
	SessionID    string
	SubagentID   string
	LogPath      string
	FallbackTime time.Time
}

// HistoricalContext uses the same path rules as live discovery.
func HistoricalContext(rel, path string, modified time.Time) (LineContext, bool) {
	c := LineContext{LogPath: path, FallbackTime: modified}
	switch {
	case isMainTranscriptRel(rel):
		c.SessionID = sessionIDFromTranscriptPath(path)
	case isSubagentTranscriptRel(rel):
		c.SessionID, c.SubagentID = parseSubagentRelIDs(rel)
	}
	return c, c.SessionID != ""
}

type rawSessionIndex struct {
	PID       int             `json:"pid"`
	SessionID string          `json:"sessionId"`
	CWD       string          `json:"cwd"`
	StartedAt json.RawMessage `json:"startedAt"`
	UpdatedAt json.RawMessage `json:"updatedAt"`
	Name      string          `json:"name"`
	Status    string          `json:"status"`
}

type rawSubagentMeta struct {
	AgentType         string `json:"agentType"`
	Description       string `json:"description"`
	ToolUseID         string `json:"toolUseId"`
	SpawnDepth        int    `json:"spawnDepth"`
	Model             string `json:"model"`
	PickedEffortModel string `json:"pickedEffortModel"`
	Finished          bool   `json:"finished"`
}

type rawTranscriptRow struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	UUID            string          `json:"uuid"`
	SessionID       string          `json:"sessionId"`
	AgentID         string          `json:"agentId"`
	IsSidechain     bool            `json:"isSidechain"`
	IsAPIError      bool            `json:"isApiErrorMessage"`
	IsCompactSum    bool            `json:"isCompactSummary"`
	CWD             string          `json:"cwd"`
	Timestamp       json.RawMessage `json:"timestamp"`
	RequestRef      string          `json:"requestRef"`
	RequestID       string          `json:"requestId"`
	RequestedModel  string          `json:"requestedModel"`
	Model           string          `json:"model"`
	LastPrompt      string          `json:"lastPrompt"`
	CustomTitle     string          `json:"customTitle"`
	Title           string          `json:"title"`
	AgentName       string          `json:"agentName"`
	Message         json.RawMessage `json:"message"`
	ToolUseResult   json.RawMessage `json:"toolUseResult"`
	Summary         string          `json:"summary"`
	Error           json.RawMessage `json:"error"`
	Status          json.RawMessage `json:"status"`
	StatusCode      json.RawMessage `json:"statusCode"`
	StatusSnake     json.RawMessage `json:"status_code"`
	RateLimits      json.RawMessage `json:"rateLimits"`
	RateLimitsSnake json.RawMessage `json:"rate_limits"`
	RetryAttempt    int             `json:"retryAttempt"`
	MaxRetries      int             `json:"maxRetries"`
	RetryInMs       int64           `json:"retryInMs"`
	DurationMs      int64           `json:"durationMs"`
	TTFTMs          int64           `json:"ttftMs"`
	TotalCostUSD    *float64        `json:"totalCostUSD"`
	HasUnknownModel bool            `json:"hasUnknownModelCost"`
	ModelUsage      map[string]struct {
		InputTokens              *int64   `json:"inputTokens"`
		OutputTokens             *int64   `json:"outputTokens"`
		CacheReadInputTokens     *int64   `json:"cacheReadInputTokens"`
		CacheCreationInputTokens *int64   `json:"cacheCreationInputTokens"`
		ContextWindow            int      `json:"contextWindow"`
		CostUSD                  *float64 `json:"costUSD"`
	} `json:"modelUsage"`
	CompactMetadata *struct {
		PreTokens  int64 `json:"preTokens"`
		PostTokens int64 `json:"postTokens"`
	} `json:"compactMetadata"`
	StartTime json.RawMessage `json:"startTime"`
}

type rawMessage struct {
	ID      string          `json:"id"`
	Model   string          `json:"model"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Usage   *rawUsage       `json:"usage"`
}

type rawUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

type rawContentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

type rawToolUseResult struct {
	AgentID     string `json:"agentId"`
	IsAsync     bool   `json:"isAsync"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Interrupted bool   `json:"interrupted"`
}

// ParseSessionIndex 解析 sessions/<pid>.json 活跃会话索引文件
func ParseSessionIndex(data []byte, path string) (*domain.SessionEvent, error) {
	var raw rawSessionIndex
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &raw); err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw.SessionID) == "" {
		return nil, fmt.Errorf("会话索引缺少 sessionId: %s", path)
	}

	now := time.Now()
	startedAt := parseFlexibleTime(raw.StartedAt, now)
	updatedAt := parseFlexibleTime(raw.UpdatedAt, startedAt)

	explicitName := strings.TrimSpace(raw.Name) != ""
	projectName := ""
	if raw.CWD != "" {
		projectName = filepath.Base(raw.CWD)
	}
	name := strings.TrimSpace(raw.Name)
	if name == "" && projectName != "" {
		name = projectName
	}
	if name == "" {
		name = shortID(raw.SessionID)
	}

	return &domain.SessionEvent{
		AdapterKind: "claude",
		ID:          fmt.Sprintf("meta-%s-%d", raw.SessionID, updatedAt.UnixNano()),
		Source:      "claude",
		SessionID:   raw.SessionID,
		Type:        domain.EventSessionMeta,
		Timestamp:   updatedAt,
		Meta: &domain.SessionMetaPayload{
			Name:         name,
			ExplicitName: explicitName,
			ProjectName:  projectName,
			ProjectPath:  raw.CWD,
			PID:          raw.PID,
			Status:       strings.TrimSpace(raw.Status),
			StartedAt:    startedAt,
		},
	}, nil
}

// ParseSubagentMeta 解析 subagents/agent-<id>.meta.json 子 Agent 元数据文件
func ParseSubagentMeta(data []byte, sessionID, subagentID string, modTime time.Time) (*domain.SessionEvent, error) {
	var raw rawSubagentMeta
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &raw); err != nil {
		return nil, err
	}
	if modTime.IsZero() {
		modTime = time.Now()
	}

	model := strings.TrimSpace(raw.Model)
	if model == "" {
		model = strings.TrimSpace(raw.PickedEffortModel)
	}
	agentType := strings.TrimSpace(raw.AgentType)
	if agentType == "" {
		agentType = "Subagent"
	}
	name := strings.TrimSpace(raw.Description)
	if name == "" {
		name = agentType
	}
	depth := raw.SpawnDepth
	if depth <= 0 {
		depth = 1
	}

	evType := domain.EventSubagentSpawn
	status := domain.SubagentRunning
	var finishedAt time.Time
	if raw.Finished {
		evType = domain.EventSubagentUpdate
		status = domain.SubagentCompleted
		finishedAt = modTime
	}

	return &domain.SessionEvent{
		AdapterKind: "claude",
		ID:          fmt.Sprintf("submeta-%s-%s-%d", sessionID, subagentID, modTime.UnixNano()),
		Source:      "claude",
		SessionID:   sessionID,
		SubagentID:  subagentID,
		Type:        evType,
		Timestamp:   modTime,
		Subagent: &domain.SubagentPayload{
			ID:            subagentID,
			ToolUseID:     raw.ToolUseID,
			Name:          name,
			AgentType:     agentType,
			Model:         model,
			Description:   raw.Description,
			ActionSummary: raw.Description,
			SpawnDepth:    depth,
			IsAsync:       true,
			Status:        status,
			StartedAt:     modTime,
			FinishedAt:    finishedAt,
		},
	}, nil
}

// RequestCorrelator 负责在单个转录文件解析期间按 api-request <-> assistant.requestRef 做 1:1 关联与耗时拆解
type RequestCorrelator struct {
	starts map[string]claudeReqStart
	reqs   map[string]*claudeReqState
}

type claudeReqStart struct {
	startedAt time.Time
	model     string
}

type claudeReqState struct {
	requestID           string
	model               string
	startedAt           time.Time
	firstBlockAt        time.Time
	firstBlockType      string
	thinkingStartAt     time.Time
	thinkingMs          int64
	toolStartAt         time.Time
	toolStreamMs        int64
	completedAt         time.Time
	explicitTTFTMs      int64
	explicitDurationMs  int64
	inputTokens         int64
	cacheCreationTokens int64
	cacheReadTokens     int64
	outputTokens        int64
	nativeWindow        int
	isSubagent          bool
	subagentID          string
}

// NewRequestCorrelator 创建单文件请求耗时关联器
func NewRequestCorrelator() *RequestCorrelator {
	return &RequestCorrelator{
		starts: make(map[string]claudeReqStart),
		reqs:   make(map[string]*claudeReqState),
	}
}

// ParseTranscriptLine 无状态解析单行 Claude Code JSONL，坏行或未知类型静默跳过并返回 nil
func ParseTranscriptLine(line []byte, ctx LineContext) []domain.SessionEvent {
	return ParseTranscriptLineWithCorrelator(line, ctx, nil)
}

// ParseTranscriptLineWithCorrelator 解析单行 Claude Code JSONL，并结合关联器输出 1:1 去重的单次请求速度与费用事件
func ParseTranscriptLineWithCorrelator(line []byte, ctx LineContext, corr *RequestCorrelator) []domain.SessionEvent {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil
	}

	var row rawTranscriptRow
	if err := json.Unmarshal(trimmed, &row); err != nil {
		// 遇到截断或损坏 JSON 行时静默跳过，不中断消费流
		return nil
	}

	fallback := ctx.FallbackTime
	if fallback.IsZero() {
		fallback = time.Now()
	}
	ts := parseFlexibleTime(row.Timestamp, fallback)

	sessionID := strings.TrimSpace(row.SessionID)
	if sessionID == "" {
		sessionID = ctx.SessionID
	}
	if sessionID == "" {
		return nil
	}

	subagentID := ctx.SubagentID
	if row.IsSidechain && strings.TrimSpace(row.AgentID) != "" {
		subagentID = strings.TrimSpace(row.AgentID)
	}

	rowID := row.UUID
	if rowID == "" {
		rowID = fmt.Sprintf("%s-%d", row.Type, ts.UnixNano())
	}

	var events []domain.SessionEvent

	// 若日志行携带工作目录且属于主会话，顺带同步项目路径（仅作为非显式元信息，不覆盖显式会话名）
	if row.CWD != "" && subagentID == "" && ctx.LogPath != "" {
		projName := filepath.Base(row.CWD)
		events = append(events, domain.SessionEvent{
			ID:        rowID + "-cwd",
			Source:    "claude",
			SessionID: sessionID,
			Type:      domain.EventSessionMeta,
			Timestamp: ts,
			Meta: &domain.SessionMetaPayload{
				Name:        projName,
				ProjectName: projName,
				ProjectPath: row.CWD,
				LogPath:     ctx.LogPath,
			},
		})
	}

	switch row.Type {
	case "api-request":
		if corr != nil {
			ref := firstNonEmpty(row.RequestRef, row.RequestID, row.UUID)
			if ref != "" {
				startAt := parseFlexibleTime(row.StartTime, ts)
				model := firstNonEmpty(row.RequestedModel, row.Model)
				corr.starts[ref] = claudeReqStart{startedAt: startAt, model: model}
			}
		}
	case "assistant":
		events = append(events, parseAssistantRow(row, rowID, sessionID, subagentID, ts, corr)...)
	case "user":
		events = append(events, parseUserRow(row, rowID, sessionID, subagentID, ts)...)
	case "cost-state":
		events = append(events, parseCostStateRow(row, rowID, sessionID, subagentID, ts)...)
	case "system":
		events = append(events, parseSystemRow(row, rowID, sessionID, subagentID, ts, corr)...)
	case "custom-title", "agent-name":
		title := strings.TrimSpace(row.CustomTitle)
		if title == "" {
			title = strings.TrimSpace(row.Title)
		}
		if title == "" {
			title = strings.TrimSpace(row.AgentName)
		}
		if title != "" && subagentID == "" {
			events = append(events, domain.SessionEvent{
				ID:        rowID + "-title",
				Source:    "claude",
				SessionID: sessionID,
				Type:      domain.EventSessionMeta,
				Timestamp: ts,
				Meta: &domain.SessionMetaPayload{
					Name:         title,
					ExplicitName: true,
					LogPath:      ctx.LogPath,
				},
			})
		}
	case "last-prompt":
		if prompt := cleanUserPrompt(row.LastPrompt); prompt != "" && subagentID == "" {
			events = append(events, domain.SessionEvent{
				ID:        rowID + "-lastprompt",
				Source:    "claude",
				SessionID: sessionID,
				Type:      domain.EventSessionMeta,
				Timestamp: ts,
				Meta: &domain.SessionMetaPayload{
					LastPrompt: prompt,
					LogPath:    ctx.LogPath,
				},
			})
		}
	case "summary":
		summary := strings.TrimSpace(row.Summary)
		if summary == "" {
			summary = "上下文已完成摘要压缩"
		}
		events = append(events, domain.SessionEvent{
			ID:         rowID + "-compact",
			Source:     "claude",
			SessionID:  sessionID,
			SubagentID: subagentID,
			Type:       domain.EventCompact,
			Timestamp:  ts,
			Compact:    &domain.CompactPayload{Summary: summary},
		})
	default:
		// 未知事件 type（如 queue-operation、attachment 等）静默忽略
	}

	for i := range events {
		events[i].SetAdapterIdentity("claude", "")
	}
	return events
}

func parseAssistantRow(row rawTranscriptRow, rowID, sessionID, subagentID string, ts time.Time, corr *RequestCorrelator) []domain.SessionEvent {
	if len(row.Message) == 0 {
		return nil
	}
	var msg rawMessage
	if err := json.Unmarshal(row.Message, &msg); err != nil {
		return nil
	}

	model := strings.TrimSpace(msg.Model)
	reqModel := strings.TrimSpace(row.RequestedModel)
	if model == "" {
		model = reqModel
	}
	// 请求的窗口标签只补充窗口大小，不替代实际回复的计费模型。
	nativeWindow := domain.ParseModelWindowTag(model)
	if nativeWindow == 0 {
		nativeWindow = domain.ParseModelWindowTag(reqModel)
	}
	model = domain.BillingModel(model)

	var events []domain.SessionEvent
	blocks := parseContentBlocks(msg.Content)
	if row.IsAPIError {
		row.Subtype = "api_error"
		row.RequestRef = firstNonEmpty(row.RequestRef, row.RequestID, msg.ID)
		row.RequestedModel = model
		if len(row.Error) == 0 || bytes.Equal(row.Error, []byte("null")) {
			for _, block := range blocks {
				if block.Type == "text" {
					row.Error, _ = json.Marshal(domain.ErrorSummary(block.Text))
					break
				}
			}
		}
		return parseSystemRow(row, rowID, sessionID, subagentID, ts, corr)
	}

	// 仅在包含有效 Token 用量时产出 EventTokenUsage
	hasUsage := msg.Usage != nil && (msg.Usage.InputTokens > 0 || msg.Usage.CacheCreationInputTokens > 0 || msg.Usage.CacheReadInputTokens > 0 || msg.Usage.OutputTokens > 0)
	if hasUsage {
		msgID := msg.ID
		if msgID == "" {
			msgID = rowID
		}
		events = append(events, domain.SessionEvent{
			ID:         rowID + "-usage",
			Source:     "claude",
			SessionID:  sessionID,
			SubagentID: subagentID,
			Type:       domain.EventTokenUsage,
			Timestamp:  ts,
			TokenUsage: &domain.TokenUsagePayload{
				MessageID:           msgID,
				Model:               model,
				InputTokens:         msg.Usage.InputTokens,
				CacheCreationTokens: msg.Usage.CacheCreationInputTokens,
				CacheReadTokens:     msg.Usage.CacheReadInputTokens,
				OutputTokens:        msg.Usage.OutputTokens,
				NativeContextWindow: nativeWindow,
			},
		})
	}

	// 通过 api-request <-> assistant.requestRef 做 1:1 关联与去重，推导精确总耗时、首字延迟与思考/工具拆解
	reqKey := firstNonEmpty(row.RequestRef, row.RequestID, msg.ID)
	if reqKey != "" && (hasUsage || len(blocks) > 0) {
		if metricEv := buildClaudeRequestMetric(reqKey, row, msg, blocks, model, nativeWindow, sessionID, subagentID, ts, corr); metricEv != nil {
			events = append(events, *metricEv)
		}
	}

	// 解析工具调用块，过滤普通流式正文碎片
	for idx, b := range blocks {
		if b.Type != "tool_use" {
			continue
		}
		rawInput := compactJSONText(b.Input)
		summary := summarizeToolInput(b.Name, b.Input)
		isLauncher := b.Name == "Agent" || b.Name == "Task"

		events = append(events, domain.SessionEvent{
			ID:         fmt.Sprintf("%s-tc-%d", rowID, idx),
			Source:     "claude",
			SessionID:  sessionID,
			SubagentID: subagentID,
			Type:       domain.EventToolCall,
			Timestamp:  ts,
			ToolCall: &domain.ToolCallPayload{
				ToolUseID:          b.ID,
				ToolName:           b.Name,
				Summary:            summary,
				RawInput:           rawInput,
				IsSubagentLauncher: isLauncher,
			},
		})

		// 子 Agent 侧链发起工具调用时，实时更新其当前动作摘要与模型
		if subagentID != "" {
			action := b.Name
			if summary != "" {
				action = fmt.Sprintf("%s: %s", b.Name, summary)
			}
			events = append(events, domain.SessionEvent{
				ID:         fmt.Sprintf("%s-subact-%d", rowID, idx),
				Source:     "claude",
				SessionID:  sessionID,
				SubagentID: subagentID,
				Type:       domain.EventSubagentUpdate,
				Timestamp:  ts,
				Subagent: &domain.SubagentPayload{
					ID:            subagentID,
					Model:         model,
					ActionSummary: action,
					Status:        domain.SubagentRunning,
				},
			})
		}
	}

	return events
}

func parseUserRow(row rawTranscriptRow, rowID, sessionID, subagentID string, ts time.Time) []domain.SessionEvent {
	var events []domain.SessionEvent

	if row.IsCompactSum {
		events = append(events, domain.SessionEvent{
			ID:         rowID + "-compact",
			Source:     "claude",
			SessionID:  sessionID,
			SubagentID: subagentID,
			Type:       domain.EventCompact,
			Timestamp:  ts,
			Compact:    &domain.CompactPayload{Summary: "会话上下文已压缩汇总"},
		})
		return events
	}

	if len(row.Message) == 0 {
		return nil
	}
	var msg rawMessage
	if err := json.Unmarshal(row.Message, &msg); err != nil {
		return nil
	}

	var toolMeta rawToolUseResult
	if len(row.ToolUseResult) > 0 && bytes.HasPrefix(bytes.TrimSpace(row.ToolUseResult), []byte("{")) {
		_ = json.Unmarshal(row.ToolUseResult, &toolMeta)
	}

	// 兼容 user.message.content 为纯字符串的情况
	if text, ok := tryJSONString(msg.Content); ok {
		cleaned := cleanUserPrompt(text)
		if cleaned != "" {
			events = append(events, domain.SessionEvent{
				ID:         rowID + "-prompt",
				Source:     "claude",
				SessionID:  sessionID,
				SubagentID: subagentID,
				Type:       domain.EventUserPrompt,
				Timestamp:  ts,
				UserPrompt: &domain.UserPromptPayload{Text: cleaned},
			})
		}
		return events
	}

	// 处理 content 数组：优先提取 tool_result，无工具结果时再提取用户输入文本
	blocks := parseContentBlocks(msg.Content)
	hasToolResult := false
	var promptParts []string

	for idx, b := range blocks {
		switch b.Type {
		case "tool_result":
			hasToolResult = true
			rawOut := extractBlockContentText(b.Content)
			summary := truncateSummary(firstNonEmptyLine(rawOut), 140)
			if summary == "" {
				if b.IsError {
					summary = "工具执行返回错误"
				} else {
					summary = "工具执行完成"
				}
			}

			events = append(events, domain.SessionEvent{
				ID:         fmt.Sprintf("%s-tr-%d", rowID, idx),
				Source:     "claude",
				SessionID:  sessionID,
				SubagentID: subagentID,
				Type:       domain.EventToolResult,
				Timestamp:  ts,
				ToolResult: &domain.ToolResultPayload{
					ToolUseID:        b.ToolUseID,
					IsError:          b.IsError,
					Summary:          summary,
					RawOutput:        rawOut,
					LinkedSubagentID: toolMeta.AgentID,
					IsAsyncSubagent:  toolMeta.IsAsync,
				},
			})

			// 若 toolUseResult 关联了子 Agent，同步子 Agent 生命周期
			if toolMeta.AgentID != "" {
				subStatus := domain.SubagentCompleted
				evType := domain.EventSubagentUpdate
				var finishedAt time.Time
				switch {
				case toolMeta.Interrupted:
					subStatus = domain.SubagentInterrupted
					finishedAt = ts
				case b.IsError:
					subStatus = domain.SubagentError
					finishedAt = ts
				case toolMeta.IsAsync && strings.ToLower(toolMeta.Status) != "completed":
					subStatus = domain.SubagentRunning
					evType = domain.EventSubagentSpawn
				default:
					subStatus = domain.SubagentCompleted
					finishedAt = ts
				}
				name := strings.TrimSpace(toolMeta.Description)
				if name == "" {
					name = "Subagent " + shortID(toolMeta.AgentID)
				}
				events = append(events, domain.SessionEvent{
					ID:         fmt.Sprintf("%s-sublink-%d", rowID, idx),
					Source:     "claude",
					SessionID:  sessionID,
					SubagentID: toolMeta.AgentID,
					Type:       evType,
					Timestamp:  ts,
					Subagent: &domain.SubagentPayload{
						ID:            toolMeta.AgentID,
						ToolUseID:     b.ToolUseID,
						Name:          name,
						AgentType:     "Subagent",
						Description:   toolMeta.Description,
						ActionSummary: summary,
						SpawnDepth:    1,
						IsAsync:       toolMeta.IsAsync,
						Status:        subStatus,
						StartedAt:     ts,
						FinishedAt:    finishedAt,
					},
				})
			}

		case "text":
			if cleaned := cleanUserPrompt(b.Text); cleaned != "" {
				promptParts = append(promptParts, cleaned)
			}
		}
	}

	if !hasToolResult && len(promptParts) > 0 {
		events = append(events, domain.SessionEvent{
			ID:         rowID + "-prompt",
			Source:     "claude",
			SessionID:  sessionID,
			SubagentID: subagentID,
			Type:       domain.EventUserPrompt,
			Timestamp:  ts,
			UserPrompt: &domain.UserPromptPayload{Text: strings.Join(promptParts, "\n")},
		})
	}

	return events
}

func parseCostStateRow(row rawTranscriptRow, rowID, sessionID, subagentID string, ts time.Time) []domain.SessionEvent {
	var amount float64
	if row.TotalCostUSD != nil {
		amount = *row.TotalCostUSD
	}
	var inTok, outTok, ccTok, crTok int64
	var detectedModel string
	var detectedWindow int
	tokens := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return max(0, *n)
	}
	models := make([]domain.ModelUsage, 0, len(row.ModelUsage))
	for _, mName := range slices.Sorted(maps.Keys(row.ModelUsage)) {
		mu := row.ModelUsage[mName]
		// 仅声明窗口的模型没有用量证据，显式零仍是有效观测。
		if mu.InputTokens != nil || mu.OutputTokens != nil || mu.CacheCreationInputTokens != nil || mu.CacheReadInputTokens != nil {
			item := domain.ModelUsage{Model: domain.BillingModel(mName), InputTokens: tokens(mu.InputTokens),
				OutputTokens: tokens(mu.OutputTokens), CacheCreationTokens: tokens(mu.CacheCreationInputTokens), CacheReadTokens: tokens(mu.CacheReadInputTokens)}
			if mu.CostUSD != nil && *mu.CostUSD >= 0 {
				item.CostUSD, item.HasCost = *mu.CostUSD, true
			}
			models = append(models, item)
			inTok, _ = domain.AddTokens(inTok, item.InputTokens)
			outTok, _ = domain.AddTokens(outTok, item.OutputTokens)
			ccTok, _ = domain.AddTokens(ccTok, item.CacheCreationTokens)
			crTok, _ = domain.AddTokens(crTok, item.CacheReadTokens)
		}
		if detectedModel == "" && strings.TrimSpace(mName) != "" {
			detectedModel = strings.TrimSpace(mName)
		}
		if mu.ContextWindow > detectedWindow {
			detectedWindow = mu.ContextWindow
		}
		if tagWin := domain.ParseModelWindowTag(mName); tagWin > detectedWindow {
			detectedWindow = tagWin
			detectedModel = strings.TrimSpace(mName)
		}
	}
	return []domain.SessionEvent{
		{
			ID:         rowID + "-cost",
			Source:     "claude",
			SessionID:  sessionID,
			SubagentID: subagentID,
			Type:       domain.EventCostState,
			Timestamp:  ts,
			CostState: &domain.CostStatePayload{
				Models:              models,
				Model:               detectedModel,
				ContextWindow:       detectedWindow,
				HasAmount:           row.TotalCostUSD != nil,
				TotalCostUSD:        amount,
				HasUnknownModelCost: row.HasUnknownModel,
				InputTokens:         inTok,
				OutputTokens:        outTok,
				CacheCreationTokens: ccTok,
				CacheReadTokens:     crTok,
			},
		},
	}
}

func parseSystemRow(row rawTranscriptRow, rowID, sessionID, subagentID string, ts time.Time, corr *RequestCorrelator) []domain.SessionEvent {
	switch row.Subtype {
	case "api_error":
		msg, detail := extractErrorMessage(row.Error)
		if msg == "" {
			msg = "API 请求异常"
		}
		code := errorHTTPCode(row)
		msg = domain.ErrorSummary(msg)
		isFatal := row.MaxRetries > 0 && row.RetryAttempt >= row.MaxRetries
		events := []domain.SessionEvent{
			{
				ID:         rowID + "-apierr",
				Source:     "claude",
				SessionID:  sessionID,
				SubagentID: subagentID,
				Type:       domain.EventError,
				Timestamp:  ts,
				Error: &domain.ErrorPayload{
					HTTPCode:     code,
					Message:      msg,
					Detail:       detail,
					RetryAttempt: row.RetryAttempt,
					MaxRetries:   row.MaxRetries,
					RetryInMs:    row.RetryInMs,
					IsFatal:      isFatal,
				},
			},
		}

		// 解析 Claude 原生限流字段（api_error.rateLimits 或 error.rateLimits）
		rateLimitRaw := row.RateLimits
		if !hasRateLimits(rateLimitRaw) {
			rateLimitRaw = row.RateLimitsSnake
		}
		if !hasRateLimits(rateLimitRaw) {
			rateLimitRaw = extractNestedRateLimits(row.Error)
		}
		isRateLimited := domain.IsRateLimit(code, msg) || hasRateLimits(rateLimitRaw)
		if qEvents := parseClaudeRateLimits(rateLimitRaw, rowID, sessionID, ts); len(qEvents) > 0 {
			events = append(events, qEvents...)
		}

		// 仅在启用请求关联器时同步记录一条异常/限流请求指标，方便宽查询视图按状态筛选排查
		if corr != nil {
			reqStatus := "error"
			if isRateLimited {
				reqStatus = "rate_limited"
			}
			reqID := firstNonEmpty(row.RequestRef, row.RequestID, rowID+"-errreq")
			events = append(events, domain.SessionEvent{
				ID:         rowID + "-err-metric",
				Source:     "claude",
				SessionID:  sessionID,
				SubagentID: subagentID,
				Type:       domain.EventRequestMetric,
				Timestamp:  ts,
				RequestMetric: &domain.RequestMetricPayload{
					RequestID:       reqID,
					Model:           firstNonEmpty(row.RequestedModel, row.Model),
					CompletedAt:     ts,
					TotalDurationMs: row.DurationMs,
					HTTPCode:        code,
					Status:          reqStatus,
					ErrorSummary:    msg,
					IsSubagent:      subagentID != "",
				},
			})
		}
		return events

	case "compact_boundary":
		summary := strings.TrimSpace(row.Summary)
		if summary == "" {
			summary = "已触发上下文压缩（Compact Boundary）"
		}
		var postTokens int64
		if row.CompactMetadata != nil && row.CompactMetadata.PostTokens > 0 {
			postTokens = row.CompactMetadata.PostTokens
		}
		return []domain.SessionEvent{
			{
				ID:         rowID + "-compact",
				Source:     "claude",
				SessionID:  sessionID,
				SubagentID: subagentID,
				Type:       domain.EventCompact,
				Timestamp:  ts,
				Compact: &domain.CompactPayload{
					Summary:    summary,
					PostTokens: postTokens,
				},
			},
		}
	}
	return nil
}

func parseFlexibleTime(raw json.RawMessage, fallback time.Time) time.Time {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return fallback
	}
	if s, ok := tryJSONString(trimmed); ok {
		s = strings.TrimSpace(s)
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
		return fallback
	}
	var num int64
	if err := json.Unmarshal(trimmed, &num); err == nil {
		if num <= 0 {
			return time.UnixMilli(0)
		}
		// 兼容毫秒与秒级时间戳
		if num > 1_000_000_000_000 {
			return time.UnixMilli(num)
		}
		return time.Unix(num, 0)
	}
	return fallback
}

func tryJSONString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseContentBlocks(raw json.RawMessage) []rawContentBlock {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var blocks []rawContentBlock
	if err := json.Unmarshal(trimmed, &blocks); err != nil {
		return nil
	}
	return blocks
}

func extractBlockContentText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if s, ok := tryJSONString(trimmed); ok {
		return s
	}
	if trimmed[0] == '[' {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(trimmed, &parts); err == nil {
			var lines []string
			for _, p := range parts {
				if strings.TrimSpace(p.Text) != "" {
					lines = append(lines, p.Text)
				}
			}
			if len(lines) > 0 {
				return strings.Join(lines, "\n")
			}
		}
	}
	return compactJSONText(trimmed)
}

func hasRateLimits(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		return len(obj) > 0
	}
	var list []json.RawMessage
	return json.Unmarshal(raw, &list) == nil && len(list) > 0
}

func errorHTTPCode(row rawTranscriptRow) int {
	var nested struct {
		Status, StatusCode json.RawMessage
		Snake              json.RawMessage `json:"status_code"`
	}
	if len(row.Error) > 0 && row.Error[0] == '{' {
		if json.Unmarshal(row.Error, &nested) != nil {
			return 0
		}
	}
	for _, v := range []json.RawMessage{row.StatusCode, row.StatusSnake, row.Status, nested.StatusCode, nested.Snake, nested.Status} {
		var code int
		if json.Unmarshal(bytes.Trim(v, `"`), &code) == nil && code >= 400 && code < 600 {
			return code
		}
	}
	return 0
}

func extractErrorMessage(raw json.RawMessage) (string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", ""
	}
	if s, ok := tryJSONString(trimmed); ok {
		return domain.ErrorSummary(s), s
	}
	var obj struct {
		Message   string          `json:"message"`
		Formatted string          `json:"formatted"`
		Error     json.RawMessage `json:"error"`
		Type      string          `json:"type"`
		Code      json.RawMessage `json:"code"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		msg := strings.TrimSpace(obj.Message)
		if msg == "" {
			msg = strings.TrimSpace(obj.Formatted)
		}
		if msg == "" {
			msg, _ = tryJSONString(obj.Error)
		}
		code, _ := tryJSONString(obj.Code)
		if msg == "" {
			msg = firstNonEmpty(code, obj.Type)
		}
		for _, tag := range []string{code, obj.Type} {
			if domain.IsRateLimit(0, tag) && !domain.IsRateLimit(0, msg) || tag == "context_length_exceeded" && tag != msg {
				msg = tag + " " + msg
			}
		}
		return domain.ErrorSummary(msg), compactJSONText(trimmed)
	}
	return "", compactJSONText(trimmed)
}

func summarizeToolInput(toolName string, rawInput json.RawMessage) string {
	trimmed := bytes.TrimSpace(rawInput)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return ""
	}
	priorityKeys := []string{"description", "command", "file_path", "path", "pattern", "query", "url", "prompt"}
	for _, k := range priorityKeys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return truncateSummary(firstNonEmptyLine(s), 120)
			}
		}
	}
	return truncateSummary(toolName, 120)
}

func compactJSONText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, trimmed, "", "  "); err == nil {
		return buf.String()
	}
	return string(trimmed)
}

func cleanUserPrompt(text string) string {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return ""
	}
	// 过滤内部纯系统提示包裹片段
	if strings.HasPrefix(cleaned, "<system-reminder>") && strings.HasSuffix(cleaned, "</system-reminder>") {
		return ""
	}
	return cleaned
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateSummary(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// buildClaudeRequestMetric 结合 api-request 与多个 assistant 块状态，产出单次 LLM 请求的去重速度与费用指标
func buildClaudeRequestMetric(
	reqKey string,
	row rawTranscriptRow,
	msg rawMessage,
	blocks []rawContentBlock,
	model string,
	nativeWindow int,
	sessionID string,
	subagentID string,
	ts time.Time,
	corr *RequestCorrelator,
) *domain.SessionEvent {
	var st *claudeReqState
	if corr != nil {
		st = corr.reqs[reqKey]
		if st == nil {
			st = &claudeReqState{
				requestID:  reqKey,
				isSubagent: subagentID != "",
				subagentID: subagentID,
			}
			if start, ok := corr.starts[reqKey]; ok {
				st.startedAt = start.startedAt
				if start.model != "" {
					st.model = start.model
				}
			}
			corr.reqs[reqKey] = st
		}
	} else {
		st = &claudeReqState{
			requestID:  reqKey,
			isSubagent: subagentID != "",
			subagentID: subagentID,
		}
	}

	if rowStart := parseFlexibleTime(row.StartTime, time.Time{}); !rowStart.IsZero() && st.startedAt.IsZero() {
		st.startedAt = rowStart
	}
	if model != "" {
		st.model = model
	}
	if nativeWindow > st.nativeWindow {
		st.nativeWindow = nativeWindow
	}
	if row.TTFTMs > 0 {
		st.explicitTTFTMs = row.TTFTMs
	}
	if row.DurationMs > 0 {
		st.explicitDurationMs = row.DurationMs
	}

	// 记录首块类型与时间戳，用于反推 thinking / tool_use 首块精确 TTFT 以及阶段耗时拆解
	for _, b := range blocks {
		bt := strings.ToLower(strings.TrimSpace(b.Type))
		if bt == "" {
			continue
		}
		if st.firstBlockType == "" {
			st.firstBlockType = bt
			st.firstBlockAt = ts
		}
		if bt == "thinking" {
			if st.thinkingStartAt.IsZero() {
				if !st.startedAt.IsZero() && ts.After(st.startedAt) {
					st.thinkingStartAt = st.startedAt
				} else {
					st.thinkingStartAt = ts
				}
			}
			if ts.After(st.thinkingStartAt) {
				st.thinkingMs = ts.Sub(st.thinkingStartAt).Milliseconds()
			}
		} else if bt == "tool_use" {
			if st.toolStartAt.IsZero() {
				st.toolStartAt = ts
			}
			if ts.After(st.toolStartAt) {
				st.toolStreamMs = ts.Sub(st.toolStartAt).Milliseconds()
			}
		}
	}

	if st.completedAt.IsZero() || ts.After(st.completedAt) {
		st.completedAt = ts
	}
	if !st.toolStartAt.IsZero() && st.completedAt.After(st.toolStartAt) {
		st.toolStreamMs = st.completedAt.Sub(st.toolStartAt).Milliseconds()
	}

	if msg.Usage != nil {
		if msg.Usage.InputTokens > st.inputTokens {
			st.inputTokens = msg.Usage.InputTokens
		}
		if msg.Usage.CacheCreationInputTokens > st.cacheCreationTokens {
			st.cacheCreationTokens = msg.Usage.CacheCreationInputTokens
		}
		if msg.Usage.CacheReadInputTokens > st.cacheReadTokens {
			st.cacheReadTokens = msg.Usage.CacheReadInputTokens
		}
		if msg.Usage.OutputTokens > st.outputTokens {
			st.outputTokens = msg.Usage.OutputTokens
		}
	}

	totalDurMs := st.explicitDurationMs
	if totalDurMs <= 0 && !st.startedAt.IsZero() && st.completedAt.After(st.startedAt) {
		totalDurMs = st.completedAt.Sub(st.startedAt).Milliseconds()
	}

	// Q2 诚实口径：显式 TTFT 或首块为 thinking/tool_use 且有后续完成时间戳时得精确 TTFT；
	// 纯 text 首块无法得知流式首字时间，诚实标注 ttftApproximate=true（前端显示 -- 或 ~）
	var ttftMs int64
	ttftApprox := true
	switch {
	case st.explicitTTFTMs > 0:
		ttftMs = st.explicitTTFTMs
		ttftApprox = false
	case !st.startedAt.IsZero() && !st.firstBlockAt.IsZero() && (st.firstBlockType == "thinking" || st.firstBlockType == "tool_use"):
		delta := st.firstBlockAt.Sub(st.startedAt).Milliseconds()
		if delta > 0 {
			ttftMs = delta
			// 若存在后续块（completedAt > firstBlockAt），可精确剥离首字延迟；单块结束时标记近似
			ttftApprox = !st.completedAt.After(st.firstBlockAt)
		}
	default:
		ttftMs = 0
		ttftApprox = true
	}

	return &domain.SessionEvent{
		ID:         reqKey + "-metric",
		Source:     "claude",
		SessionID:  sessionID,
		SubagentID: subagentID,
		Type:       domain.EventRequestMetric,
		Timestamp:  st.completedAt,
		RequestMetric: &domain.RequestMetricPayload{
			RequestID:           reqKey,
			Model:               st.model,
			StartedAt:           st.startedAt,
			CompletedAt:         st.completedAt,
			TotalDurationMs:     totalDurMs,
			TTFTMs:              ttftMs,
			TTFTApproximate:     ttftApprox,
			ThinkingMs:          st.thinkingMs,
			ToolStreamMs:        st.toolStreamMs,
			InputTokens:         st.inputTokens,
			CacheCreationTokens: st.cacheCreationTokens,
			CacheReadTokens:     st.cacheReadTokens,
			OutputTokens:        st.outputTokens,
			Status:              "ok",
			IsSubagent:          subagentID != "",
			NativeContextWindow: st.nativeWindow,
		},
	}
}

func extractNestedRateLimits(rawErr json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(rawErr)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var obj struct {
		RateLimits      json.RawMessage `json:"rateLimits"`
		RateLimitsSnake json.RawMessage `json:"rate_limits"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil
	}
	if hasRateLimits(obj.RateLimits) {
		return obj.RateLimits
	}
	return obj.RateLimitsSnake
}

// parseClaudeRateLimits 解析 Claude api_error 中携带的原生限流额度结构
func parseClaudeRateLimits(raw json.RawMessage, rowID, sessionID string, ts time.Time) []domain.SessionEvent {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		return nil
	}
	var rl struct {
		Utilization float64         `json:"utilization"`
		UsedPercent float64         `json:"usedPercent"`
		Used        float64         `json:"used"`
		Limit       float64         `json:"limit"`
		Remaining   float64         `json:"remaining"`
		ResetAt     json.RawMessage `json:"resetAt"`
		ResetsAt    json.RawMessage `json:"resetsAt"`
		Window      string          `json:"window"`
		Status      string          `json:"status"`
	}
	if err := json.Unmarshal(trimmed, &rl); err != nil {
		return nil
	}

	ratio := 0.0
	unit := "percent"
	used := rl.Used
	limit := rl.Limit
	remaining := rl.Remaining
	switch {
	case rl.Limit > 0:
		unit = "requests"
		if used == 0 && remaining > 0 && remaining <= rl.Limit {
			used = rl.Limit - remaining
		}
		if remaining == 0 && used <= rl.Limit {
			remaining = rl.Limit - used
		}
		ratio = used / rl.Limit
	case rl.Utilization > 0:
		if rl.Utilization > 1.0 {
			ratio = rl.Utilization / 100.0
			used = rl.Utilization
		} else {
			ratio = rl.Utilization
			used = rl.Utilization * 100.0
		}
		limit = 100
		remaining = maxFloat64(0, 100-used)
	case rl.UsedPercent > 0:
		ratio = rl.UsedPercent / 100.0
		used = rl.UsedPercent
		limit = 100
		remaining = maxFloat64(0, 100-used)
	default:
		return nil
	}

	resetTime := parseFlexibleTime(rl.ResetAt, time.Time{})
	if resetTime.IsZero() {
		resetTime = parseFlexibleTime(rl.ResetsAt, time.Time{})
	}
	var resetAtMs int64
	if !resetTime.IsZero() {
		resetAtMs = resetTime.UnixMilli()
	}

	label := "Claude 订阅限流"
	if strings.TrimSpace(rl.Window) != "" {
		label = fmt.Sprintf("Claude 限流 (%s)", strings.TrimSpace(rl.Window))
	}

	status := "ok"
	if ratio >= 0.95 {
		status = "critical"
	} else if ratio >= 0.80 {
		status = "warn"
	}

	return []domain.SessionEvent{
		{
			ID:        rowID + "-quota",
			Source:    "claude",
			SessionID: sessionID,
			Type:      domain.EventQuotaUpdate,
			Timestamp: ts,
			QuotaUpdate: &domain.QuotaUpdatePayload{
				ID:            "native:claude:rate_limit",
				Name:          label,
				Scope:         "claude",
				ProviderKind:  "native",
				Unit:          unit,
				Used:          used,
				Limit:         limit,
				Remaining:     remaining,
				Ratio:         ratio,
				ResetAtMs:     resetAtMs,
				WarnThreshold: 0.80,
				RedThreshold:  0.95,
				Status:        status,
				UpdatedAtMs:   ts.UnixMilli(),
			},
		},
	}
}

func maxFloat64(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
