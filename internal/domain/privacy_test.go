package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPrivacyFreeTextWhitelist(t *testing.T) {
	const leak = `private@example.org D:\work\project short-secret 提示词`
	req := RequestMetricView{ID: leak, Source: leak, Model: leak, SessionName: leak, ErrorSummary: leak, SubagentName: leak, Status: leak}
	snap := AppSnapshot{ActiveSession: &SessionView{ID: "s1", Name: leak, ProjectPath: leak, LogPath: leak, Logs: []LogEntry{{ID: leak, Title: leak, Summary: leak, Detail: leak, RawPayload: leak, ToolName: leak, ToolUseID: leak, Kind: leak}}, Requests: []RequestMetricView{req}, ArchivedSubagents: []SubagentView{{Name: leak, Model: leak, ActionSummary: leak}}}, Quotas: []QuotaItemView{{Name: leak, Models: leak, Provider: leak, Account: leak, ErrorMessage: leak, Source: leak}}, Config: ConfigSummary{QuotaRules: []QuotaRuleSummary{{Name: leak, Endpoint: leak, AuthHeader: leak, SecretEnv: leak, UsedPath: leak, RemainingPath: leak, ResetAtPath: leak, LimitPath: leak}}}}
	out := RedactSnapshot(snap)
	wire, err := json.Marshal([]any{out, RedactQueryResult(QueryResult{Items: []RequestMetricView{req}})})
	if err != nil || strings.Contains(string(wire), "private@example.org") || out.ActiveSession.ID != "s1" || snap.ActiveSession.Logs[0].Detail != leak {
		t.Fatal(string(wire), err)
	}
}

func TestDynamicFieldsRedacted(t *testing.T) {
	text := "/Users/Demo/agent"
	metric := RequestMetricView{Model: text, Source: text}
	original := AppSnapshot{Sessions: []SessionSummary{{Model: text, Source: text}}, ActiveSession: &SessionView{Source: text, Model: text, Requests: []RequestMetricView{metric}, Subagents: []SubagentView{{AgentType: text, Model: text}}}, Quotas: []QuotaItemView{{Name: text, Scope: text}}, Config: ConfigSummary{Agents: []AgentSourceConfig{{Name: text, LogDir: text}}, QuotaRules: []QuotaRuleSummary{{Name: text, Endpoint: text}}, CustomPricing: []ModelPricingRule{{Pattern: text}}, ModelWindowOverrides: map[string]int{text: 1}, WebDAVSync: WebDAVSyncSummary{Endpoint: "https://dav.demo.invalid/Users/Demo", RemotePath: "Demo/profile.json", Username: "DemoUser", SecretEnv: "DEMO_WEBDAV_PASS", HasPassword: true}}}
	raw, _ := json.Marshal([]any{RedactSnapshot(original), RedactQueryResult(QueryResult{Items: []RequestMetricView{metric}}), RedactDiscoveredAgents([]DiscoveredAgentView{{MatchedAgentName: text, SuggestedName: text}})})
	if strings.Contains(string(raw), "Demo") || strings.Contains(string(raw), "DEMO_WEBDAV_PASS") || original.ActiveSession.Model != text || original.Config.QuotaRules[0].Name != text || original.Config.WebDAVSync.Username != "DemoUser" {
		t.Fatal(string(raw))
	}
}
func TestModelLongestStable(t *testing.T) {
	for index := 0; index < 100; index++ {
		if ResolveModelSpec("model-abcd-efgh", map[string]int{"ab": 111, "efgh": 222, "abcd": 333}, 0).ContextWindow != 333 {
			t.Fatal("覆盖优先级不稳定")
		}
	}
}
