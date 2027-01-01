package automation

import (
	"strings"
	"time"
)

// TriggerRecoveryScan 非阻塞唤醒调度器执行一次既有的待发货兜底与续跑扫描。
// 该方法不绕过稳定等待窗口、砍价免拼顺序或单轮限额，也不新建第二套发货入口。
func (s *Scheduler) TriggerRecoveryScan() {
	if s == nil || s.wakeCh == nil {
		return
	}
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// TriggerRecoveryScanWithWindow 非阻塞唤醒调度器，并记录指定账号在本次恢复扫描中的自动处理候选窗口。
// 该窗口仅过滤恢复唤醒时是否补触发历史待发货订单，不影响订单增量入库或老订单退款/取消状态更新。
func (s *Scheduler) TriggerRecoveryScanWithWindow(cookieID string, maxAge time.Duration) {
	if s == nil || s.wakeCh == nil {
		return
	}
	// normalizedID 去除账号标识首尾空白。
	normalizedID := strings.TrimSpace(cookieID)
	if maxAge > 0 {
		s.recoveryWakeMu.Lock()
		if s.recoveryWindows == nil {
			s.recoveryWindows = make(map[string]time.Duration)
		}
		// 同一账号多次唤醒合并时取更宽松的窗口，避免后续小窗口覆盖先前的合法恢复需求。
		if existing, exists := s.recoveryWindows[normalizedID]; !exists || maxAge > existing {
			s.recoveryWindows[normalizedID] = maxAge
		}
		s.recoveryWakeMu.Unlock()
	}
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// takeRecoveryWindows 原子取出并清空待消费的断线恢复窗口配置。
func (s *Scheduler) takeRecoveryWindows() map[string]time.Duration {
	if s == nil {
		return nil
	}
	s.recoveryWakeMu.Lock()
	defer s.recoveryWakeMu.Unlock()
	if len(s.recoveryWindows) == 0 {
		return nil
	}
	// snapshot 将待消费窗口拷贝出去，避免锁外读取竞争。
	snapshot := s.recoveryWindows
	s.recoveryWindows = make(map[string]time.Duration)
	return snapshot
}
