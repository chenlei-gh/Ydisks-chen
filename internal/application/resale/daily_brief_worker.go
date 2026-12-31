package resale

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	lifecycleapp "xianyu-go/internal/application/lifecycle"
)

// 编译期断言 DailyBriefService 满足生命周期协调器组件接口。
var _ lifecycleapp.Component = (*DailyBriefService)(nil)

// RunScheduledScan 执行一轮定时简报扫描：遍历开启简报的用户，串行处理已到点目标时间的用户。
// ctx 控制整轮扫描取消与单个用户执行超时；返回计数满足 ClaimedRuns == SucceededRuns + FailedRuns；
// ctx 中途取消时提前返回已累计的 summary 与 ctx.Err()。
func (s *DailyBriefService) RunScheduledScan(ctx context.Context) (DailyBriefScanSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// summary 累计本轮扫描计数，提前取消时也返回已处理部分供调用方审计。
	summary := DailyBriefScanSummary{}
	// userIDs 是仓储按启用条件筛选并限制最多 50 个的用户列表；err 保存列表读取错误。
	userIDs, err := s.store.ListDailyBriefEnabledUserIDs(ctx, DailyBriefScheduledScanUserLimit)
	if err != nil {
		return summary, err
	}
	// userID 是本轮正在串行处理的本地用户，绝不为不同用户并发扇出生成任务。
	for _, userID := range userIDs {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		// settings 是已启用列表中该用户的最新设置；读取失败只跳过该用户，不影响后续用户。
		settings, err := s.GetDailyBriefSettings(ctx, userID)
		if err != nil {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			summary.ScannedUsers++
			summary.SkippedRuns++
			slog.Warn("每日简报用户设置读取失败", "user_id", userID, "error_kind", "store_error")
			continue
		}
		if !settings.Enabled {
			continue
		}
		summary.ScannedUsers++
		// nowUnix 在每个用户处理前重新取样，支持固定时钟之外的跨分钟调度。
		nowUnix := s.clockFn()
		// now 是东八区当前时刻，用于比较目标时分而不是比较 Unix 时间戳。
		now := time.Unix(nowUnix, 0).In(dailyBriefLocation)
		// targetMinutes 是设置中的 HH:MM 换算成的当日分钟数，当前分钟达到该值即可补跑。
		targetMinutes := briefTargetMinutes(settings.Time)
		if now.Hour()*60+now.Minute() < targetMinutes {
			continue
		}
		// claimed 表示是否实际取得 running 行；succeeded 表示生成与通知回写流程成功结束。
		claimed, succeeded, err := s.executeScheduledUser(ctx, userID, nowUnix)
		if claimed {
			summary.ClaimedRuns++
			if succeeded {
				summary.SucceededRuns++
			} else {
				summary.FailedRuns++
			}
		} else {
			summary.SkippedRuns++
		}
		if err != nil {
			return summary, err
		}
	}
	return summary, nil
}

// executeScheduledUser 在一个用户的 CAS 占用期内完成定时认领与执行，保证与手动及预览互斥。
// ctx 控制整轮取消；userID 是当前用户；nowUnix 决定 runKey 与认领略；返回是否认领、是否成功及需终止扫描的上下文错误。
func (s *DailyBriefService) executeScheduledUser(ctx context.Context, userID, nowUnix int64) (bool, bool, error) {
	if !s.running.CompareAndSwap(0, 1) {
		return false, false, nil
	}
	defer s.running.Store(0)
	// runDate 是东八区触发日，用于每日运行键 daily:YYYY-MM-DD。
	_, _, _, _, runDate := DailyBriefWindows(nowUnix)
	// run 是原子认领返回的运行行；claimed 为 false 表示当日无需执行或仍在重试间隔内。
	run, claimed, err := s.store.ClaimScheduledBriefRun(ctx, userID, DailyBriefScheduledRunKeyPrefix+runDate, runDate, nowUnix)
	if err != nil {
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		slog.Warn("每日简报定时认领失败", "user_id", userID, "error_kind", "store_error")
		return false, false, nil
	}
	if !claimed {
		return false, false, nil
	}
	// userCtx 将单用户生成与通知限制在 45 秒内；cancel 在结果计数前释放计时器。
	userCtx, cancel := context.WithTimeout(ctx, DailyBriefSingleRunTimeout)
	_, err = s.executeClaimedRun(userCtx, run, true, true)
	cancel()
	if ctx.Err() != nil {
		return true, false, ctx.Err()
	}
	if err != nil {
		slog.Warn("每日简报定时生成失败", "user_id", userID, "run_id", run.ID, "error_kind", briefErrorKind(err, true))
		return true, false, nil
	}
	return true, true, nil
}

// briefTargetMinutes 把已通过 HH:MM 正则校验的目标时间换算为当日分钟数。
// value 是两位小时和两位分钟；返回 00:00 为 0、23:59 为 1439 的分钟数。
func briefTargetMinutes(value string) int {
	// hour、minute 分别接收目标小时与分钟；格式已经校验，扫描失败时保留零值防御。
	var hour, minute int
	_, _ = fmt.Sscanf(value, "%d:%d", &hour, &minute)
	return hour*60 + minute
}

// Start 启动每日简报后台定时调度循环：立即扫描一次后每 60 秒扫描一次，直至 ctx 取消或 Close 被调用。
// 实现 lifecycleapp.Component。ctx 由生命周期协调器提供（nil 拒绝）；s 为 nil 或未装配 store 时返回错误；
// 重复调用 Start 幂等返回 nil，绝不启动第二个 goroutine；持有 startMu 期间不做任何 I/O。
func (s *DailyBriefService) Start(ctx context.Context) error {
	if s == nil || s.store == nil {
		return errors.New("每日简报存储端口未装配")
	}
	if ctx == nil {
		return errors.New("每日简报启动上下文不能为空")
	}
	s.startMu.Lock()
	if s.started {
		s.startMu.Unlock()
		return nil
	}
	s.started = true
	// runCtx 派生自生命周期上下文；cancel 由 Close 调用一次，也可随父 ctx 自动取消。
	runCtx, cancel := context.WithCancel(ctx)
	// done 只在后台 goroutine 完成 wg.Done 后关闭，发送者与关闭者均为该 goroutine。
	done := make(chan struct{})
	s.runCancel, s.doneCh = cancel, done
	s.wg.Add(1)
	s.startMu.Unlock()
	// 后台 goroutine 由本服务独占所有；上下文来自 Start 派生的 runCtx，退出路径为 runCtx.Done。
	go func() {
		defer close(done)
		defer s.wg.Done()
		s.runScanSafely(runCtx)
		// ticker 每分钟触发一次补扫，goroutine 退出时负责停止计时器。
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.runScanSafely(runCtx)
			}
		}
	}()
	return nil
}

// runScanSafely 执行一次后台扫描，将单用户或扫描异常隔离为安全日志并防止 panic 退出进程。
// ctx 是 Start 派生的运行上下文；取消属于正常退出路径，不记录错误。
func (s *DailyBriefService) runScanSafely(ctx context.Context) {
	// 防御性恢复只用于保护后台生命周期，不携带任何底层错误或敏感正文。
	defer func() {
		_ = recover()
	}()
	// err 保存整轮扫描的非正常结束原因，已处理用户计数无需在此重复记录。
	_, err := s.RunScheduledScan(ctx)
	if err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
		slog.Warn("每日简报定时扫描未完整完成", "error_kind", "scan_failed")
	}
}

// Close 取消后台调度循环并等待其退出（最多等到 ctx.Done()）；幂等、可重复调用，未 Start 时直接返回 nil。
// 实现 lifecycleapp.Component。ctx 为等待退出的上限 Context（nil 视为 context.Background()）；
// s 为 nil 返回 nil；后台已退出时即便传入已取消 ctx 也优先返回 nil（select 命中 doneCh）。
func (s *DailyBriefService) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.startMu.Lock()
	// cancel 是当前后台上下文取消函数；done 是当前后台 goroutine 的完成信号，两者只在锁内读取。
	cancel, done := s.runCancel, s.doneCh
	s.startMu.Unlock()
	// 首次 Close 执行取消，后续或并发调用复用同一个 done 等待，不重复取消其它新上下文。
	s.closeOnce.Do(func() {
		if cancel != nil {
			cancel()
		}
	})
	if done == nil {
		return nil
	}
	// 非阻塞检查确保后台已退出时，已取消的调用上下文不会把成功关闭误报为失败。
	select {
	case <-done:
		return nil
	default:
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
