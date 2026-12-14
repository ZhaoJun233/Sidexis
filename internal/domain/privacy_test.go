package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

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
