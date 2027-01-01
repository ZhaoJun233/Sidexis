package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

// 仅保存账号偏好。导出内容和计算后的池只在当前进程内使用。
type SubscriptionRecord struct {
	domain.SubscriptionAccount
	Fingerprint string                 `json:"fingerprint,omitempty"`
	CurrentPlan string                 `json:"-"`
	Pools       []domain.QuotaItemView `json:"-"`
	// 每次官方刷新整体替换，原始来源键不进入桥接或磁盘。
	officialIDs map[string]string
}

type SubscriptionChange struct {
	ID       string `json:"id,omitempty"`
	Remove   bool   `json:"remove,omitempty"`
	Document string `json:"document,omitempty"`
	login    *LoginResult
}

// 登录结果只能由本地授权流程创建，前端不能通过配置补丁伪造。
type LoginResult struct {
	Provider, Subject, Plan string
	Pools                   []LoginPool
}

type LoginPool = poolExport

func (r LoginResult) Change(id string) *SubscriptionChange {
	return &SubscriptionChange{ID: id, login: &r}
}

func (r LoginResult) fingerprint(id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id+"\x00"+r.Provider+"\x00"+r.Subject)))
}

func (c *Config) loginRecord(r LoginResult, target string) (SubscriptionRecord, error) {
	if !validProvider(r.Provider) || r.Subject == "" || len(r.Pools) > 64 || (r.Plan != "" && !validLabel(r.Plan)) {
		return SubscriptionRecord{}, errors.New("无法确认订阅账号或套餐")
	}
	for _, old := range c.Subscriptions {
		if old.Provider == r.Provider && old.Fingerprint == r.fingerprint(old.ID) {
			if target != "" && target != old.ID {
				break
			}
			return old, nil
		}
	}
	if target != "" {
		return SubscriptionRecord{}, errors.New("登录账号与待刷新账号不一致")
	}
	for {
		var id [16]byte
		rand.Read(id[:])
		key := hex.EncodeToString(id[:])
		alias := "账号 · " + key[:6]
		if !slices.ContainsFunc(c.Subscriptions, func(a SubscriptionRecord) bool { return a.ID == key || strings.EqualFold(a.Account, alias) }) {
			return SubscriptionRecord{SubscriptionAccount: domain.SubscriptionAccount{ID: key, Provider: r.Provider, Account: alias}, Fingerprint: r.fingerprint(key)}, nil
		}
	}
}

type poolExport struct {
	StableKey string     `json:"-"`
	Pool      string     `json:"pool"`
	Models    []string   `json:"models"`
	Shared    bool       `json:"shared"`
	Unit      string     `json:"unit"`
	Remaining *float64   `json:"remaining"`
	Limit     *float64   `json:"limit"`
	ResetAt   *time.Time `json:"resetAt"`
}

type subscriptionExport struct {
	Provider   string       `json:"provider"`
	Account    string       `json:"account"`
	ObservedAt time.Time    `json:"observedAt"`
	Pools      []poolExport `json:"pools"`
}

func validLabel(s string) bool {
	return s != "" && len([]rune(s)) <= 64 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsAny(s, `\/@`) && domain.RedactText(s) == s
}

func validProvider(s string) bool {
	switch s {
	case "Antigravity", "OpenAI / Codex", "Claude", "Gemini CLI", "GitHub Copilot", "Cursor", "Kimi", "Qwen", "Windsurf", "Z.ai", "MiniMax", "Kilo Code", "OpenCode", "其他":
		return true
	}
	return false
}

func (c *Config) normalizeSubscriptions() {
	seen := map[string]bool{}
	c.Subscriptions = slices.DeleteFunc(c.Subscriptions, func(r SubscriptionRecord) bool {
		_, err := hex.DecodeString(r.ID)
		if err != nil || len(r.ID) != 32 || seen[r.ID] || !validProvider(r.Provider) || !validLabel(r.Account) {
			return true
		}
		seen[r.ID] = true
		return false
	})
	for i := range c.Subscriptions {
		c.Subscriptions[i].Plan = ""
		c.Subscriptions[i].Linked = false
		sub := &c.Subscriptions[i]
		if len(sub.Pools) == 0 {
			source := "用户导入"
			if sub.Fingerprint != "" {
				source = "官方登录"
			}
			sub.setMissingPool(source, "待刷新", 0)
		}
	}
}

func (c *Config) ChangeSubscription(change SubscriptionChange, now time.Time) error {
	index := slices.IndexFunc(c.Subscriptions, func(r SubscriptionRecord) bool { return r.ID == change.ID })
	if change.ID != "" && index < 0 {
		return errors.New("该订阅账号已移除")
	}
	if change.Remove && index >= 0 {
		c.Subscriptions = slices.Delete(c.Subscriptions, index, index+1)
		return nil
	}
	if c.PrivacyMode {
		return errors.New("请退出隐私模式再导入")
	}
	if r := change.login; r != nil {
		sub, err := c.loginRecord(*r, change.ID)
		if err != nil {
			return err
		}
		sub.CurrentPlan = r.Plan
		if err = sub.fillPools(subscriptionExport{Pools: r.Pools, ObservedAt: now}, "官方登录", now); err != nil {
			return err
		}
		if len(sub.Pools) == 0 {
			sub.setMissingPool("官方登录", "额度未提供", now.UnixMilli())
		}
		c.putSubscription(sub)
		return nil
	}
	var doc subscriptionExport
	decoder := json.NewDecoder(strings.NewReader(change.Document))
	decoder.DisallowUnknownFields()
	if len(change.Document) > 65536 || decoder.Decode(&doc) != nil || decoder.Decode(new(any)) != io.EOF || !validProvider(doc.Provider) || !validLabel(doc.Account) || len(doc.Pools) < 1 || len(doc.Pools) > 64 {
		return errors.New("请选择单账号额度 JSON，核对平台、别名和额度池，勿含凭据或个人信息")
	}
	if doc.ObservedAt.UnixMilli() <= 0 || doc.ObservedAt.After(now) {
		return errors.New("采集时间缺失或晚于当前时间")
	}
	sub := SubscriptionRecord{SubscriptionAccount: domain.SubscriptionAccount{ID: change.ID, Provider: doc.Provider, Account: doc.Account}}
	if index >= 0 {
		old := c.Subscriptions[index]
		if old.Fingerprint != "" || old.SubscriptionAccount != sub.SubscriptionAccount {
			return errors.New("平台或账号不匹配，请单独导入")
		}
		sub.Pools = old.Pools
		if len(old.Pools) > 0 && old.Pools[0].UpdatedAtMs >= doc.ObservedAt.UnixMilli() {
			return errors.New("请使用更新的额度快照")
		}
	} else {
		for _, r := range c.Subscriptions {
			if r.Provider == doc.Provider && strings.EqualFold(r.Account, doc.Account) {
				return errors.New("该账号已存在，请刷新或更换别名")
			}
		}
		var id [16]byte
		rand.Read(id[:])
		sub.ID = hex.EncodeToString(id[:])
	}
	if err := sub.fillPools(doc, "用户导入", now); err != nil {
		return err
	}
	c.putSubscription(sub)
	return nil
}

func (c *Config) putSubscription(sub SubscriptionRecord) {
	index := slices.IndexFunc(c.Subscriptions, func(r SubscriptionRecord) bool { return r.ID == sub.ID })
	if index >= 0 {
		c.Subscriptions[index] = sub
	} else {
		c.Subscriptions = append(c.Subscriptions, sub)
	}
}

func (sub *SubscriptionRecord) setMissingPool(source, name string, stamp int64) {
	q := domain.QuotaItemView{ID: "subscription:" + sub.ID, ProviderKind: "subscription", Provider: sub.Provider, Account: sub.Account, AccountID: sub.ID, Scope: QuotaScopeGlobal, Source: source, Name: name, Status: "unknown", UpdatedAtMs: stamp, ValueState: domain.QuotaValueMissing}
	sub.Pools = []domain.QuotaItemView{domain.ApplyQuotaFreshness(q, stamp)}
}

func (sub *SubscriptionRecord) fillPools(doc subscriptionExport, source string, now time.Time) error {
	seen := map[string]bool{}
	previous := make(map[string]string, len(sub.Pools))
	for _, q := range sub.Pools {
		if q.ID != "subscription:"+sub.ID {
			previous[strings.ToLower(q.Name)] = q.ID
		}
	}
	previousOfficial := sub.officialIDs
	sub.officialIDs = nil
	if sub.Fingerprint != "" {
		sub.officialIDs = make(map[string]string, len(doc.Pools))
	}
	sub.Pools = nil
	for _, p := range doc.Pools {
		key := strings.ToLower(p.Pool)
		if !validLabel(p.Pool) || seen[key] || len(p.Models) > 16 || slices.ContainsFunc(p.Models, func(s string) bool { return !validLabel(s) }) {
			return errors.New("额度池名称重复或模型名称无效")
		}
		seen[key] = true
		id := previous[key]
		if sub.officialIDs != nil {
			id = previousOfficial[p.StableKey]
			if p.StableKey != "" && sub.officialIDs[p.StableKey] != "" {
				return errors.New("官方额度池身份重复")
			}
		}
		if id == "" {
			id = "subscription:" + sub.ID + ":" + rand.Text()
		}
		if sub.officialIDs != nil && p.StableKey != "" {
			sub.officialIDs[p.StableKey] = id
		}
		q := domain.QuotaItemView{ID: id, ProviderKind: "subscription", Provider: sub.Provider, Account: sub.Account, AccountID: sub.ID, Scope: QuotaScopeGlobal, Source: source, Name: p.Pool, Models: strings.Join(p.Models, "、"), Shared: p.Shared || len(p.Models) > 1, Unit: p.Unit, Status: "unknown", UpdatedAtMs: doc.ObservedAt.UnixMilli(), ExpiresAtMs: doc.ObservedAt.Add(15 * time.Minute).UnixMilli()}
		if p.ResetAt != nil {
			if p.ResetAt.UnixMilli() <= 0 {
				return errors.New("重置时间无效")
			}
			q.ResetAtMs = p.ResetAt.UnixMilli()
		}
		switch p.Unit {
		case "percent":
			if p.Limit != nil && *p.Limit != 100 {
				return errors.New("百分比上限应为 100")
			}
			q.Limit = 100
		case "requests", "credits", "tokens", "usd":
			if p.Limit != nil {
				if *p.Limit <= 0 {
					return errors.New("额度上限需大于零")
				}
				q.Limit = *p.Limit
			}
		default:
			return errors.New("不支持的额度单位")
		}
		q.ValueState = domain.QuotaValueMissing
		if p.Remaining != nil {
			q.ValueState = domain.QuotaValueExactOnly
			q.Remaining = *p.Remaining
			if q.Remaining < 0 || q.Limit > 0 && q.Remaining > q.Limit || (q.Unit == "requests" || q.Unit == "tokens") && (math.Trunc(q.Remaining) != q.Remaining || math.Trunc(q.Limit) != q.Limit) {
				return errors.New("剩余额度或上限无效")
			}
			q.Status = "remaining"
			if q.Limit > 0 {
				q.ValueState = domain.QuotaValueRatio
				q.Used = q.Limit - q.Remaining
				q.Ratio = q.Used / q.Limit
				q.Status = "ok"
			}
		}
		sub.Pools = append(sub.Pools, domain.ApplyQuotaFreshness(q, now.UnixMilli()))
	}
	return nil
}
