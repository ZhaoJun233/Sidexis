package transcript

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

type record struct {
	id, project, model, prompt           string
	at                                   time.Time
	input, output, read, write, duration int64
	calls                                []call
	result                               *domain.ToolResultPayload
}

type call struct{ Name, ID string }

func (item record) emit(base domain.SessionEvent, key string, send func(domain.SessionEvent)) {
	if item.prompt != "" {
		event := base
		event.ID, event.Type = key+":prompt", domain.EventUserPrompt
		event.UserPrompt = &domain.UserPromptPayload{Text: item.prompt}
		send(event)
	}
	for index, tool := range item.calls {
		if tool.Name == "" {
			continue
		}
		event := base
		event.ID, event.Type = fmt.Sprintf("%s:tool:%d", key, index), domain.EventToolCall
		if tool.ID == "" {
			tool.ID = event.ID
		}
		event.ToolCall = &domain.ToolCallPayload{ToolUseID: tool.ID, ToolName: tool.Name, Summary: tool.Name}
		send(event)
	}
	if item.result != nil {
		event := base
		event.ID, event.Type, event.ToolResult = key+":result", domain.EventToolResult, item.result
		send(event)
	}
	if item.input < 0 || item.read < 0 || item.write < 0 || item.output < 0 || item.input+item.output+item.read+item.write <= 0 {
		return
	}
	usage := base
	usage.ID, usage.Type = key+":usage", domain.EventTokenUsage
	usage.TokenUsage = &domain.TokenUsagePayload{RequestID: key, MessageID: key, Model: item.model, InputTokens: item.input, OutputTokens: item.output, CacheReadTokens: item.read, CacheCreationTokens: item.write, DurationMs: item.duration}
	send(usage)
	metric := base
	metric.ID, metric.Type = key+":request", domain.EventRequestMetric
	metric.RequestMetric = &domain.RequestMetricPayload{RequestID: key, Model: item.model, CompletedAt: item.at, InputTokens: item.input, OutputTokens: item.output, CacheReadTokens: item.read, CacheCreationTokens: item.write, TotalDurationMs: item.duration, TTFTApproximate: true, Status: "ok"}
	send(metric)
}

func prompt(raw json.RawMessage) string {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var blocks []struct{ Text string }
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, block := range blocks {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func decode(kind string, raw []byte) *record {
	var item record
	switch kind {
	case "pi", "cursor":
		var row struct {
			ID, Type, Cwd, Role string
			Timestamp           time.Time
			Message             struct {
				Role, Model, ToolCallID, ToolName string
				Content                           json.RawMessage
				IsError                           bool
				Usage                             struct{ Input, Output, CacheRead, CacheWrite int64 }
			}
		}
		if json.Unmarshal(raw, &row) != nil {
			return nil
		}
		item.id, item.at = row.ID, row.Timestamp
		if kind == "pi" && row.Type == "session" {
			item.project = row.Cwd
			return &item
		}
		message := row.Message
		if kind == "cursor" {
			message.Role = row.Role
		} else if row.Type != "message" {
			return nil
		}
		switch message.Role {
		case "user":
			item.prompt = prompt(message.Content)
		case "assistant":
			item.model = message.Model
			item.input, item.output, item.read, item.write = message.Usage.Input, message.Usage.Output, message.Usage.CacheRead, message.Usage.CacheWrite
			var blocks []struct{ Type, Name, ID string }
			if json.Unmarshal(message.Content, &blocks) == nil {
				for _, block := range blocks {
					if block.Type == "toolCall" || block.Type == "tool_use" {
						item.calls = append(item.calls, call{block.Name, block.ID})
					}
				}
			}
		case "toolResult":
			item.result = &domain.ToolResultPayload{ToolUseID: message.ToolCallID, ToolName: message.ToolName, IsError: message.IsError, Summary: message.ToolName}
		default:
			return nil
		}
	case "antigravity":
		var row struct {
			Type, Model string
			Content     json.RawMessage
			Created     time.Time `json:"created_at"`
			Step        int       `json:"step_index"`
			Input       int64     `json:"input_tokens"`
			Read        int64     `json:"cache_read_tokens"`
			Output      int64     `json:"output_tokens"`
			Calls       []call    `json:"tool_calls"`
		}
		if json.Unmarshal(raw, &row) != nil {
			return nil
		}
		item.at, item.id = row.Created, fmt.Sprint(row.Step)
		switch row.Type {
		case "USER_INPUT":
			item.prompt = prompt(row.Content)
		case "PLANNER_RESPONSE":
			item.model, item.input, item.output, item.read, item.calls = row.Model, row.Input, row.Output, row.Read, row.Calls
		default:
			return nil
		}
	case "qwen":
		var row struct {
			UUID, Type, Model string
			Timestamp         time.Time
			Message           struct{ Parts json.RawMessage }
			UsageMetadata     struct{ PromptTokenCount, CachedContentTokenCount, CandidatesTokenCount, ThoughtsTokenCount int64 }
		}
		if json.Unmarshal(raw, &row) != nil {
			return nil
		}
		item.id, item.at = row.UUID, row.Timestamp
		switch row.Type {
		case "user":
			item.prompt = prompt(row.Message.Parts)
		case "assistant":
			usage := row.UsageMetadata
			item.model, item.read = row.Model, usage.CachedContentTokenCount
			item.input, item.output = max(0, usage.PromptTokenCount-item.read), usage.CandidatesTokenCount+usage.ThoughtsTokenCount
		default:
			return nil
		}
	case "gemini":
		var row struct {
			ID, Type, Model string
			Timestamp       time.Time
			Content         json.RawMessage
			Tokens          struct{ Input, Output, Cached, Thoughts int64 }
		}
		if json.Unmarshal(raw, &row) != nil {
			return nil
		}
		item.id, item.at = row.ID, row.Timestamp
		switch row.Type {
		case "user":
			item.prompt = prompt(row.Content)
		case "gemini":
			item.model, item.read = row.Model, row.Tokens.Cached
			item.input, item.output = max(0, row.Tokens.Input-item.read), row.Tokens.Output+row.Tokens.Thoughts
		default:
			return nil
		}
	case "copilot":
		var row struct {
			ID, Type  string
			Timestamp time.Time
			Data      struct {
				Model, SelectedModel, Content, ToolName, ToolCallID          string
				Context                                                      struct{ Cwd string }
				Success                                                      bool
				InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
				Duration                                                     float64
			}
		}
		if json.Unmarshal(raw, &row) != nil {
			return nil
		}
		data := row.Data
		item.id, item.at = row.ID, row.Timestamp
		switch row.Type {
		case "session.start":
			item.model, item.project = data.SelectedModel, data.Context.Cwd
		case "user.message":
			item.prompt = data.Content
		case "assistant.usage":
			item.model, item.duration = data.Model, int64(data.Duration)
			item.input, item.output, item.read, item.write = data.InputTokens, data.OutputTokens, data.CacheReadTokens, data.CacheWriteTokens
		case "tool.execution_start":
			item.calls = []call{{data.ToolName, data.ToolCallID}}
		case "tool.execution_complete":
			item.result = &domain.ToolResultPayload{ToolUseID: data.ToolCallID, IsError: !data.Success}
		default:
			return nil
		}
	case "cline", "roo", "kilo":
		var row struct {
			Ts        int64
			Say, Text string
		}
		if json.Unmarshal(raw, &row) != nil || row.Ts <= 0 {
			return nil
		}
		item.id, item.at = fmt.Sprint(row.Ts), time.UnixMilli(row.Ts)
		if row.Say == "user_feedback" {
			item.prompt = row.Text
			return &item
		}
		var usage struct {
			TokensIn, TokensOut, CacheReads, CacheWrites int64
			Model, ModelID                               string
		}
		if row.Say != "api_req_started" || json.Unmarshal([]byte(row.Text), &usage) != nil {
			return nil
		}
		item.input, item.output, item.read, item.write = usage.TokensIn, usage.TokensOut, usage.CacheReads, usage.CacheWrites
		item.model = usage.ModelID
		if item.model == "" {
			item.model = usage.Model
		}
	case "opencode":
		var row struct {
			ID, Role, ModelID string
			Time              struct{ Created, Completed int64 }
			Path              struct{ Cwd string }
			Tokens            struct {
				Input, Output int64
				Cache         struct{ Read, Write int64 }
			}
		}
		if json.Unmarshal(raw, &row) != nil || row.Role != "assistant" || row.ID == "" {
			return nil
		}
		item.id, item.model, item.project = row.ID, row.ModelID, row.Path.Cwd
		if row.Time.Completed > 0 {
			item.at = time.UnixMilli(row.Time.Completed)
			if row.Time.Created > 0 {
				item.duration = max(0, row.Time.Completed-row.Time.Created)
			}
		}
		item.input, item.output, item.read, item.write = row.Tokens.Input, row.Tokens.Output, row.Tokens.Cache.Read, row.Tokens.Cache.Write
	default:
		return nil
	}
	return &item
}
