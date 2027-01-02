package engine

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
)

// wsRecordStatsInterval 是聚合摘要的最小输出间隔。
// worker 只在窗口内出现新增接收、丢弃或写入失败时输出一行摘要，空闲窗口保持静默，避免周期性噪音。
const wsRecordStatsInterval = 30 * time.Second

// wsRecorderCounters 是记录器跨连接累计的脱敏聚合计数器。
// 所有字段均由原子操作独立读写：WS 读/发 goroutine 经 callback 更新 received/dropped，
// 唯一后台 worker 更新 written/failed/lastSuccessUnixNano；不使用锁，也不保存任何报文内容或凭证。
type wsRecorderCounters struct {
	// received 统计回调收到的诊断帧总数，包含随后被丢弃或写入失败的帧。
	received atomic.Int64
	// written 统计已成功持久化到 ws_messages 的帧数。
	written atomic.Int64
	// dropped 统计因有界内存队列已满而被丢弃的诊断帧数。
	dropped atomic.Int64
	// failed 统计批量写入失败而丢失的帧数；不包含历史报文清理失败。
	failed atomic.Int64
	// lastSuccessUnixNano 是最近一次批量写入成功的墙钟时间（Unix 纳秒）；0 表示从未成功。
	lastSuccessUnixNano atomic.Int64
}

// wsRecorderStats 是供日志输出与测试断言读取的脱敏聚合快照。
// 只包含数量与最近成功时间，不包含报文正文、解析错误或凭证。
type wsRecorderStats struct {
	// Received 是回调收到的诊断帧累计数。
	Received int64
	// Written 是成功持久化的帧累计数。
	Written int64
	// Dropped 是队列满丢弃的帧累计数。
	Dropped int64
	// Failed 是写入失败丢失的帧累计数。
	Failed int64
	// LastSuccess 是最近一次批量写入成功时间；零值表示从未成功。
	LastSuccess time.Time
}

// wsRecorder 负责 WebSocket 报文诊断记录的有界队列和后台写入生命周期。
// once 保证单次启动；done 是写入 worker 的 Context-aware Join 信号；数据库 I/O 不在任何组件锁内执行。
// counters 由多个连接回调与唯一 worker 并发原子更新，无共享锁；statsInterval 仅离线测试注入更小值。
// 记录器只做尽力而为的诊断持久化：队列满或写入失败只计数并聚合告警，绝不阻塞或影响业务连接。
type wsRecorder struct {
	// store 提供 WebSocket 报文持久化 repository。
	store *db.Store
	// cookieID 是报文所属账号标识；日志按 logging 规范以 account 键输出。
	cookieID string
	// logger 记录聚合摘要、清理与写入错误；不得输出报文正文、解析错误或凭证。
	logger *slog.Logger
	// once 保证同一个账号运行时只启动一个 recorder worker。
	once sync.Once
	// done 在 recorder worker 退出时关闭，供 Context-aware 等待直接选择而不创建旁路 goroutine。
	done chan struct{}
	// started 表示 recorder worker 是否实际启动；未启动的 recorder 无需等待。
	started atomic.Bool
	// queue 是有界的报文内存队列，满时丢弃诊断记录而不阻塞 WS。
	queue chan db.WSMessage
	// counters 保存跨连接累计的脱敏聚合计数；并发所有权见 wsRecorderCounters 注释。
	counters wsRecorderCounters
	// statsInterval 是聚合摘要间隔；零值回退 wsRecordStatsInterval，仅离线测试在 start 前注入更小值。
	statsInterval time.Duration
}

// newWSRecorder 构造 WebSocket 报文记录组件；数据库能力缺失时返回 nil。
func newWSRecorder(store *db.Store, cookieID string, logger *slog.Logger) *wsRecorder {
	if store == nil || store.WSMessages == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &wsRecorder{
		store:    store,
		cookieID: cookieID,
		logger:   logger,
		queue:    make(chan db.WSMessage, 256),
		done:     make(chan struct{}),
	}
}

// callback 返回供 WebSocket 底层写入报文的非阻塞回调，可被多个连接 goroutine 并发调用。
// 每次重连都会经 ws.Config.Recorder 重新注入同一记录器的回调；帧只入队并计数，
// 报文正文、解析结果与解析错误仅随帧持久化，绝不进入日志。
func (r *wsRecorder) callback() func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
	if r == nil || r.queue == nil {
		return nil
	}
	return func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
		// 回调运行在 WS 读/发 goroutine：先原子计数再非阻塞入队，不做任何 I/O 或日志。
		r.counters.received.Add(1)
		// message 是当前待写入的 WebSocket 诊断报文；字段与原始采集范围保持一致。
		message := db.WSMessage{
			CookieID:    r.cookieID,
			Direction:   direction,
			RawText:     rawText,
			ParsedJSON:  parsedJSON,
			MessageKind: "",
			ParseStatus: parseStatus,
			Error:       errMsg,
		}
		select {
		case r.queue <- message:
		default:
			// 队列满时丢弃诊断帧并计数；由 worker 周期聚合摘要统一告警，避免逐帧 Warn 噪音。
			r.counters.dropped.Add(1)
		}
	}
}

// start 启动 recorder worker；重复调用只保留一个 worker。
// ctx 是账号 Run 级上下文：重连不会取消它，只有账号停止才结束 worker；worker 由 once 启动，
// 是唯一更新 written/failed 计数的 goroutine，退出经 done 收束，退出前输出一行脱敏累计摘要。
func (r *wsRecorder) start(ctx context.Context) {
	if r == nil || r.store == nil || r.queue == nil {
		return
	}
	r.once.Do(func() {
		r.started.Store(true)
		go func() {
			defer close(r.done)
			// cleanupCtx 是清理历史报文时的有限时长上下文。
			cleanupCtx, cleanupCancel := context.WithTimeout(ctx, WSRecordWriteTimeout)
			// deleted 是本次清理删除的历史报文数量。
			deleted, cleanupErr := r.store.WSMessages.DeleteBefore(cleanupCtx, r.cookieID, time.Now().Add(-WSRecordRetention))
			cleanupCancel()
			if cleanupErr != nil && ctx.Err() == nil {
				r.logger.WarnContext(ctx, "清理过期 WS 报文失败", "account", r.cookieID, "err", logsafe.Error(cleanupErr))
			} else if deleted > 0 {
				r.logger.DebugContext(ctx, "已清理过期 WS 报文", "account", r.cookieID, "deleted", deleted)
			}

			// ticker 定期触发队列刷盘与聚合摘要检查。
			ticker := time.NewTicker(WSRecordFlushInterval)
			defer ticker.Stop()
			// batch 是当前批次待写入的报文。
			batch := make([]db.WSMessage, 0, WSRecordBatchSize)
			// statsInterval 是本 worker 的聚合摘要间隔；测试注入值优先，零值使用生产默认。
			statsInterval := r.statsInterval
			if statsInterval <= 0 {
				statsInterval = wsRecordStatsInterval
			}
			// nextStatsAt 是下一次允许输出聚合摘要的最早时间点。
			nextStatsAt := time.Now().Add(statsInterval)
			// lastStats 是上一次摘要的累计快照；基线固定为零值（先注册后采样），
			// 保证 start 前或 worker 启动前已入队的帧计入首个窗口增量，不因启动时序漏报。
			lastStats := wsRecorderStats{}
			// flush 将当前批次写入 repository 并更新成功/失败计数；I/O 不在组件锁内执行。
			flush := func() {
				if len(batch) == 0 {
					return
				}
				// writeCtx 是本次批量写入的有限时长上下文。
				writeCtx, cancel := context.WithTimeout(ctx, WSRecordWriteTimeout)
				// err 是批量写入失败的原因。
				err := r.store.WSMessages.AddBatch(writeCtx, batch)
				cancel()
				if err != nil {
					// 写入失败整批丢失：计入 failed 供聚合告警；错误文本脱敏后记录，不携带报文内容。
					r.counters.failed.Add(int64(len(batch)))
					if ctx.Err() == nil {
						r.logger.WarnContext(ctx, "记录 WS 报文失败", "account", r.cookieID, "count", len(batch), "err", logsafe.Error(err))
					}
				} else {
					r.counters.written.Add(int64(len(batch)))
					r.counters.lastSuccessUnixNano.Store(time.Now().UnixNano())
				}
				batch = batch[:0]
			}
			for {
				select {
				case <-ctx.Done():
					// 退出前输出生命周期累计摘要，便于事后区分“无流量”“队列丢弃”与“持续写入失败”；
					// 不追加刷盘，保持取消即退出的既有停止语义。
					r.logStatsSummary(ctx, slog.LevelDebug, "WS 报文记录 worker 退出", r.statsSnapshot())
					return
				// message 是本轮出队的诊断帧；凑满整批立即刷盘。
				case message := <-r.queue:
					batch = append(batch, message)
					if len(batch) >= WSRecordBatchSize {
						flush()
					}
				case <-ticker.C:
					flush()
					if time.Now().Before(nextStatsAt) {
						continue
					}
					// current 是当前累计快照；窗口内出现新增丢弃/失败输出一行 Warn，仅有新增接收输出一行 Debug。
					current := r.statsSnapshot()
					switch {
					case current.Dropped > lastStats.Dropped || current.Failed > lastStats.Failed:
						r.logStatsSummary(ctx, slog.LevelWarn, "WS 报文记录异常聚合", current)
					case current.Received > lastStats.Received:
						r.logStatsSummary(ctx, slog.LevelDebug, "WS 报文记录聚合", current)
					}
					lastStats = current
					nextStatsAt = time.Now().Add(statsInterval)
				}
			}
		}()
	})
}

// statsSnapshot 读取脱敏聚合快照，可与回调和 worker 并发调用，全部为原子读。
// 空接收者返回零值快照，与其他入口的空值容忍语义一致。
func (r *wsRecorder) statsSnapshot() wsRecorderStats {
	if r == nil {
		return wsRecorderStats{}
	}
	// lastSuccessNano 是最近一次成功写入的 Unix 纳秒时间戳；0 表示从未成功。
	lastSuccessNano := r.counters.lastSuccessUnixNano.Load()
	// lastSuccess 是换算后的最近成功墙钟时间；从未成功时保留零值。
	var lastSuccess time.Time
	if lastSuccessNano != 0 {
		lastSuccess = time.Unix(0, lastSuccessNano)
	}
	return wsRecorderStats{
		Received:    r.counters.received.Load(),
		Written:     r.counters.written.Load(),
		Dropped:     r.counters.dropped.Load(),
		Failed:      r.counters.failed.Load(),
		LastSuccess: lastSuccess,
	}
}

// logStatsSummary 输出一行脱敏聚合摘要：只含账号标识、累计计数与最近成功时间。
// ctx 是账号运行上下文，供日志关联字段合并；level 由调用方按窗口内是否出现丢弃/失败选择；
// msg 是固定中文文本；s 是当前累计快照。绝不输出报文正文、解析错误或凭证。
func (r *wsRecorder) logStatsSummary(ctx context.Context, level slog.Level, msg string, s wsRecorderStats) {
	// lastSuccess 是最近成功时间的可读文本；从未成功输出 never，便于区分“无流量”和“一直失败”。
	lastSuccess := "never"
	if !s.LastSuccess.IsZero() {
		lastSuccess = s.LastSuccess.UTC().Format(time.RFC3339)
	}
	r.logger.Log(ctx, level, msg,
		"account", r.cookieID,
		"received", s.Received,
		"written", s.Written,
		"dropped", s.Dropped,
		"failed", s.Failed,
		"last_success", lastSuccess,
	)
}

// waitContext 在 ctx 约束内等待 recorder worker 退出；数据库写入异常阻塞时及时把停止超时交给调用方。
func (r *wsRecorder) waitContext(ctx context.Context) bool {
	if r == nil {
		return true
	}
	if !r.started.Load() {
		return true
	}
	if ctx == nil {
		return false
	}
	// done 表示 recorder worker 已经退出，供当前等待调用选择上下文超时或正常完成。
	done := r.done
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
