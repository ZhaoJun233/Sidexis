package subscription

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

// 用首次出现顺序代替随机 ID，和真实 React 组件共用同一份桥接样本。
func TestOfficialPoolIdentity(t *testing.T) {
	type sample struct {
		ID, Name  string
		Remaining float64
	}
	var fixtures map[string][][]sample
	data, err := os.ReadFile("../../../frontend/src/utils/official-pools.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for name, suffix := range map[string]string{"labelled": "", "unlabelled": " team"} {
		t.Run(name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			now := time.Now()
			account := ""
			aliases := map[string]string{}
			entry := func(key string, used int) string {
				return fmt.Sprintf(`%q:{"primary":{"usedPercent":%d,"windowDurationMins":300}}`, key+suffix, used)
			}
			a, b, c := entry("alpha", 14), entry("bravo", 83), `"charlie":{"primary":{"usedPercent":22}}`
			for i, body := range []string{b + "," + c, c + "," + b, a + "," + b + "," + c, a + "," + b, b, a} {
				response := script + `{"id":4,"result":{"rateLimitsByLimitId":{` + body + `}}}` + "\n"
				login, err := codexSession(t.Context(), strings.NewReader(response), io.Discard, func(string) error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				if err := cfg.ChangeSubscription(*login.Change(account), now.Add(time.Duration(i)*time.Second)); err != nil {
					t.Fatal(err)
				}
				sub := cfg.Subscriptions[0]
				account = sub.ID
				expected := fixtures[name][i]
				if len(sub.Pools) != len(expected) {
					t.Fatal(i, sub.Pools)
				}
				private := domain.RedactSnapshot(domain.AppSnapshot{Quotas: sub.Pools})
				raw, err := json.Marshal(private.Quotas)
				if err != nil {
					t.Fatal(err)
				}
				for _, text := range []string{"alpha", "bravo", "charlie", "主窗口", "example.invalid", `"source":`, `"provider":`, "官方登录"} {
					if strings.Contains(string(raw), text) {
						t.Fatal("隐私投影残留来源信息")
					}
				}
				for j, p := range sub.Pools {
					if p.ID == "" || p.ID != private.Quotas[j].ID {
						t.Fatal(p.ID)
					}
					if aliases[p.ID] == "" {
						aliases[p.ID] = fmt.Sprint("p", len(aliases))
					}
					if got := (sample{aliases[p.ID], p.Name, p.Remaining}); got != expected[j] {
						t.Fatal(i, got, expected[j])
					}
				}
			}
		})
	}
}
