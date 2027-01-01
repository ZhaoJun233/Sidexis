package hub

import (
	"fmt"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

const (
	// DefaultRedlineResetRatio 上下文回落低于 70% 时重置本轮红线通知状态
	DefaultRedlineResetRatio = 0.70
	// DefaultErrorCooldown 报错通知按会话 10 秒冷却聚合窗口
	DefaultErrorCooldown = 10 * time.Second
	// DefaultPermissionAlertAfter 同一工具阻塞超过 15 秒触发 1 次待审批提醒
	DefaultPermissionAlertAfter = 15 * time.Second
	// DefaultSubagentAlertMinDuration 异步子 Agent 仅总耗时超过 30 秒才推送完成提醒
	DefaultSubagentAlertMinDuration = 30 * time.Second
	// DefaultQuotaAlertCooldown 同一额度规则重复告警冷却间隔
	DefaultQuotaAlertCooldown = 5 * time.Minute
)

type quotaAlertState struct {
	warnNotified     bool
	criticalNotified bool
	lastResetAtMs    int64
	cooldownUntil    time.Time
}

type sourceAlertState struct {
	redlineNotified bool
	count           int
	latest          uint64
	message, name   string
}

type sessionAlertState struct {
	errorCooldownUntil time.Time
	sequence           uint64
	sources            map[*sessionRecord]*sourceAlertState
}

func (s *sessionAlertState) source(part *sessionRecord) *sourceAlertState {
	if s.sources[part] == nil {
		s.sources[part] = &sourceAlertState{}
	}
	return s.sources[part]
}

func (s *sessionAlertState) drain() (int, string, string) {
	var count int
	var latest uint64
	var name, msg string
	for _, p := range s.sources {
		count += p.count
		if p.latest > latest {
			latest, name, msg = p.latest, p.name, p.message
		}
		p.count, p.latest, p.name, p.message = 0, 0, "", ""
	}
	return count, name, msg
}

func (e *AlertEvaluator) retire(part *sessionRecord) {
	if st := e.states[part.id]; st != nil {
		delete(st.sources, part)
	}
}

// AlertEvaluator 负责在 Hub 单写者 goroutine 内执行分级告警去重与冷却判定
type AlertEvaluator struct {
	errorCooldown        time.Duration
	permissionAlertAfter time.Duration
	subagentAlertMinDur  time.Duration
	redlineResetRatio    float64
	quotaCooldown        time.Duration
	seq                  int64
	states               map[string]*sessionAlertState
	quotaStates          map[string]*quotaAlertState
}

// NewAlertEvaluator 创建分级告警判定器
func NewAlertEvaluator() *AlertEvaluator {
	return &AlertEvaluator{
		errorCooldown:        DefaultErrorCooldown,
		permissionAlertAfter: DefaultPermissionAlertAfter,
		subagentAlertMinDur:  DefaultSubagentAlertMinDuration,
		redlineResetRatio:    DefaultRedlineResetRatio,
		quotaCooldown:        DefaultQuotaAlertCooldown,
		states:               make(map[string]*sessionAlertState),
		quotaStates:          make(map[string]*quotaAlertState),
	}
}

func (e *AlertEvaluator) stateFor(sessionID string) *sessionAlertState {
	st, ok := e.states[sessionID]
	if !ok {
		st = &sessionAlertState{sources: make(map[*sessionRecord]*sourceAlertState)}
		e.states[sessionID] = st
	}
	return st
}

// ResetSession 清理指定会话的告警状态
func (e *AlertEvaluator) ResetSession(sessionID string) {
	delete(e.states, sessionID)
}

// OnCompact 在发生真实压缩边界后重置本轮红线告警周期
func (e *AlertEvaluator) OnCompact(part *sessionRecord) {
	st := e.stateFor(part.id).source(part)
	st.redlineNotified = false
}

// EvaluateRedline 判定上下文水位红线提醒：单压缩周期仅推 1 次，压缩或回落至 <70% 后重置
func (e *AlertEvaluator) EvaluateRedline(part *sessionRecord, sessionName string, ratio, redThreshold float64, now time.Time) *domain.AlertEvent {
	sessionID := part.id
	st := e.stateFor(sessionID).source(part)
	resetFloor := e.redlineResetRatio
	if redThreshold-0.10 < resetFloor {
		resetFloor = redThreshold - 0.10
		if resetFloor < 0 {
			resetFloor = 0
		}
	}

	if ratio < resetFloor {
		st.redlineNotified = false
		return nil
	}
	if ratio < redThreshold || st.redlineNotified {
		return nil
	}

	st.redlineNotified = true
	return &domain.AlertEvent{
		ID:          e.nextID("redline"),
		Kind:        domain.AlertRedline,
		SessionID:   sessionID,
		SessionName: sessionName,
		Title:       fmt.Sprintf("上下文接近上限（%.0f%%）", ratio*100),
		Body:        fmt.Sprintf("会话「%s」已跨越 %.0f%% 红线阈值，建议留意上下文压缩时机。", sessionName, redThreshold*100),
		Timestamp:   now,
	}
}

// EvaluateError 判定错误告警：10 秒冷却期内聚合计数，冷却外即时发送并在窗口结束汇总
func (e *AlertEvaluator) EvaluateError(part *sessionRecord, sessionName, message string, now time.Time) *domain.AlertEvent {
	sessionID := part.id
	st := e.stateFor(sessionID)

	if !st.errorCooldownUntil.IsZero() && now.Before(st.errorCooldownUntil) {
		p := st.source(part)
		st.sequence++
		p.count++
		p.latest, p.name, p.message = st.sequence, sessionName, message
		return nil
	}

	// 冷却窗口已结束，如之前有积压报错先合并，否则直接推送本条报错并开启新冷却窗口
	st.errorCooldownUntil = now.Add(e.errorCooldown)
	total, _, _ := st.drain()
	total++

	title := fmt.Sprintf("会话出现异常：%s", sessionName)
	body := message
	if total > 1 {
		title = fmt.Sprintf("会话累计 %d 条异常：%s", total, sessionName)
		body = fmt.Sprintf("最近 10 秒聚合 %d 条异常，最新：%s", total, message)
	}

	return &domain.AlertEvent{
		ID:          e.nextID("error"),
		Kind:        domain.AlertError,
		SessionID:   sessionID,
		SessionName: sessionName,
		Title:       title,
		Body:        body,
		Timestamp:   now,
	}
}

// FlushErrorCooldowns 在冷却期到期后将窗口内聚合的报错汇总为单条通知发出
func (e *AlertEvaluator) FlushErrorCooldowns(now time.Time) []domain.AlertEvent {
	var alerts []domain.AlertEvent
	for sid, st := range e.states {
		if st.errorCooldownUntil.IsZero() || now.Before(st.errorCooldownUntil) {
			continue
		}
		count, name, msg := st.drain()
		if count == 0 {
			continue
		}
		if name == "" {
			name = sid
		}
		st.errorCooldownUntil = now.Add(e.errorCooldown)

		alerts = append(alerts, domain.AlertEvent{
			ID:          e.nextID("error-batch"),
			Kind:        domain.AlertError,
			SessionID:   sid,
			SessionName: name,
			Title:       fmt.Sprintf("会话新增 %d 条异常：%s", count, name),
			Body:        fmt.Sprintf("10 秒冷却期内共发生 %d 条异常，最新：%s", count, msg),
			Timestamp:   now,
		})
	}
	return alerts
}

// BuildPermissionAlert 生成同一工具调用阻塞超过 15 秒的待审批提醒
func (e *AlertEvaluator) BuildPermissionAlert(sessionID, sessionName, toolName, summary string, elapsed time.Duration, now time.Time) domain.AlertEvent {
	detail := toolName
	if summary != "" {
		detail = fmt.Sprintf("%s（%s）", toolName, summary)
	}
	return domain.AlertEvent{
		ID:          e.nextID("perm"),
		Kind:        domain.AlertWaitingPermission,
		SessionID:   sessionID,
		SessionName: sessionName,
		Title:       fmt.Sprintf("疑似等待权限审批：%s", sessionName),
		Body:        fmt.Sprintf("工具 %s 已阻塞 %d 秒未返回，请检查终端审批提示。", detail, int(elapsed.Seconds())),
		Timestamp:   now,
	}
}

// EvaluateSubagentCompleted 判定异步子 Agent 完成提醒：仅当总耗时 >30 秒时推送
func (e *AlertEvaluator) EvaluateSubagentCompleted(sessionID, sessionName, subagentName string, isAsync bool, duration time.Duration, now time.Time) *domain.AlertEvent {
	if !isAsync || duration <= e.subagentAlertMinDur {
		return nil
	}
	return &domain.AlertEvent{
		ID:          e.nextID("subdone"),
		Kind:        domain.AlertSubagentDone,
		SessionID:   sessionID,
		SessionName: sessionName,
		Title:       fmt.Sprintf("异步子任务已完成：%s", subagentName),
		Body:        fmt.Sprintf("会话「%s」的子任务耗时 %s 后执行完毕。", sessionName, formatDurationShort(duration)),
		Timestamp:   now,
	}
}

// ResetQuota 清理指定额度规则的告警锁存状态
func (e *AlertEvaluator) ResetQuota(quotaID string) {
	delete(e.quotaStates, quotaID)
}

// EvaluateQuota 判定单条额度/预算规则是否跨越预警（默认 80%）或红线（默认 95%），带周期重置与防抖冷却
func (e *AlertEvaluator) EvaluateQuota(item domain.QuotaItemView, activeSessionID string, now time.Time) *domain.AlertEvent {
	if item.ID == "" || item.ProviderKind == "subscription" || item.UnknownCostRequests > 0 || item.ValueState != domain.QuotaValueRatio ||
		(item.Freshness != domain.QuotaFreshnessFresh && item.Freshness != domain.QuotaFreshnessExpiring) ||
		item.AttemptState == domain.QuotaAttemptFailed ||
		item.ResetAtMs > 0 && item.ResetAtMs <= now.UnixMilli() || item.ExpiresAtMs > 0 && item.ExpiresAtMs <= now.UnixMilli() {
		return nil
	}
	warnT := item.WarnThreshold
	if warnT <= 0 {
		warnT = 0.80
	}
	redT := item.RedThreshold
	if redT <= warnT {
		redT = 0.95
	}

	st, ok := e.quotaStates[item.ID]
	if !ok {
		st = &quotaAlertState{}
		e.quotaStates[item.ID] = st
	}

	// 若额度窗口已重置（resetAt 推进）或比例明显回落，则重置告警锁存
	if item.ResetAtMs > 0 && st.lastResetAtMs > 0 && item.ResetAtMs > st.lastResetAtMs {
		st.warnNotified = false
		st.criticalNotified = false
	}
	if item.ResetAtMs > 0 {
		st.lastResetAtMs = item.ResetAtMs
	}
	if item.Ratio < warnT-0.05 {
		st.warnNotified = false
		st.criticalNotified = false
		return nil
	}
	if item.Ratio < redT-0.05 {
		st.criticalNotified = false
	}

	if item.Ratio >= redT && !st.criticalNotified {
		if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) && st.warnNotified {
			// 允许从预警升级到红线不受冷却阻塞，但同一级别遵守冷却
		}
		st.criticalNotified = true
		st.warnNotified = true
		st.cooldownUntil = now.Add(e.quotaCooldown)
		return &domain.AlertEvent{
			ID:          e.nextID("quota-crit"),
			Kind:        domain.AlertQuotaCritical,
			SessionID:   activeSessionID,
			SessionName: item.Name,
			Title:       fmt.Sprintf("额度触发红线（%.0f%%）：%s", item.Ratio*100, item.Name),
			Body:        fmt.Sprintf("规则「%s」使用率已达 %.0f%%（超过 %.0f%% 红线），请关注订阅额度或预算。", item.Name, item.Ratio*100, redT*100),
			Timestamp:   now,
		}
	}

	if item.Ratio >= warnT && !st.warnNotified {
		if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) {
			return nil
		}
		st.warnNotified = true
		st.cooldownUntil = now.Add(e.quotaCooldown)
		return &domain.AlertEvent{
			ID:          e.nextID("quota-warn"),
			Kind:        domain.AlertQuotaWarn,
			SessionID:   activeSessionID,
			SessionName: item.Name,
			Title:       fmt.Sprintf("额度预警提醒（%.0f%%）：%s", item.Ratio*100, item.Name),
			Body:        fmt.Sprintf("规则「%s」使用率已达 %.0f%%（超过 %.0f%% 预警线）。", item.Name, item.Ratio*100, warnT*100),
			Timestamp:   now,
		}
	}
	return nil
}

func (e *AlertEvaluator) nextID(prefix string) string {
	e.seq++
	return fmt.Sprintf("alert-%s-%d", prefix, e.seq)
}

func formatDurationShort(d time.Duration) string {
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins := secs / 60
	rem := secs % 60
	if rem == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dm%ds", mins, rem)
}
