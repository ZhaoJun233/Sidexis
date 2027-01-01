package main

import (
	"context"
	"log"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
)

// 调用方持配置锁；观测先于异步写入，任何偏好提交都应携带待保存标记。
func (a *App) saveConfig(path string, next *config.Config) error {
	next.BuiltinHistorySeen = next.BuiltinHistorySeen || a.builtinObserved.Load()
	if err := config.Save(path, *next); err != nil {
		return err
	}
	if next.BuiltinHistorySeen && a.builtinWriteFailed.Swap(false) {
		a.refreshHistoryTip()
	}
	return nil
}

func (a *App) refreshHistoryTip() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.trayHost != nil && !a.closing {
		a.trayHost.UpdateState(a.buildTrayState(a.cfg))
	}
}

// 系统移动循环可能消费主线程退出消息。只在普通态投递，确认超时后有限补投一次。
func finishQuit(ctx context.Context, confirmed <-chan struct{}, moving func() (bool, error), quit func(), timeout time.Duration) bool {
	start := time.Now()
	for attempt := 1; attempt <= 2; attempt++ {
		waiting := false
		for {
			select {
			case <-ctx.Done():
				return true
			case <-confirmed:
				return true
			default:
			}
			busy, err := moving()
			if err != nil {
				log.Printf("退出：无法查询主窗交互状态：%v", err)
				break
			}
			if !busy {
				if waiting {
					log.Printf("退出：系统交互结束 +%s", time.Since(start))
				}
				break
			}
			if !waiting {
				log.Printf("退出：等待系统移动或调整尺寸结束 +%s", time.Since(start))
				waiting = true
			}
			select {
			case <-ctx.Done():
				return true
			case <-confirmed:
				return true
			case <-time.After(25 * time.Millisecond):
			}
		}
		log.Printf("退出：向主线程投递第 %d 次 +%s", attempt, time.Since(start))
		quit()
		select {
		case <-confirmed:
			return true
		case <-ctx.Done():
			return true
		case <-time.After(timeout):
			log.Printf("退出：等待 shutdown 确认超时 +%s", time.Since(start))
		}
	}
	return false
}
