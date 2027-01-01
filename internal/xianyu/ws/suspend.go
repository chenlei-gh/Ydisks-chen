package ws

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SuspendThresholdEnv 是控制心跳墙钟时间跳跃判定阈值的环境变量名，单位为秒。
const SuspendThresholdEnv = "WS_SUSPEND_THRESHOLD_SECONDS"

// DefaultSuspendThreshold 是主机或容器休眠唤醒检测的默认墙钟跳跃阈值。
const DefaultSuspendThreshold = 60 * time.Second

// ErrSystemSuspended 表示心跳循环检测到墙钟向前跳跃超过阈值，判定为休眠/挂起恢复并需立刻重连。
var ErrSystemSuspended = errors.New("检测到系统休眠或长时间挂起，主动断开旧连接触发重连")

// ErrClockRollback 表示心跳循环检测到墙钟大幅向后回拨；不因此误判业务静默或推进健康进度。
var ErrClockRollback = errors.New("检测到系统时间大幅回拨")

// SuspendThresholdFromEnv 读取墙钟跳跃阈值；未配置、非法或非正值时回退到默认 60 秒。
func SuspendThresholdFromEnv() time.Duration {
	// raw 是环境变量中的原始秒数文本。
	raw := strings.TrimSpace(os.Getenv(SuspendThresholdEnv))
	if raw == "" {
		return DefaultSuspendThreshold
	}
	// seconds、parseErr 保存解析后的秒数及解析错误。
	seconds, parseErr := strconv.Atoi(raw)
	if parseErr != nil || seconds <= 0 {
		return DefaultSuspendThreshold
	}
	return time.Duration(seconds) * time.Second
}

// wallClockJumpKind 描述相邻两次心跳采样之间的墙钟变化分类。
type wallClockJumpKind int

const (
	// wallClockNormal 表示墙钟正常前进，未超出阈值。
	wallClockNormal wallClockJumpKind = iota
	// wallClockSuspended 表示墙钟向前跳跃超过阈值，判定为休眠或进程长时间暂停。
	wallClockSuspended
	// wallClockRollback 表示墙钟向后回拨超过阈值，应重置基准且不推进恢复时间戳。
	wallClockRollback
)

// classifyWallClockJump 剥离单调时钟后比较两次采样的墙钟差值，防止操作系统挂起期间单调时钟停表漏检休眠。
// last 与 now 均为采样时间；threshold 必须大于零。
func classifyWallClockJump(last, now time.Time, threshold time.Duration) (wallClockJumpKind, time.Duration) {
	if threshold <= 0 {
		threshold = DefaultSuspendThreshold
	}
	// prevWall 剥离单调时钟读数，仅保留上次真实墙钟时刻。
	prevWall := last.Round(0)
	// currWall 剥离单调时钟读数，仅保留当前真实墙钟时刻。
	currWall := now.Round(0)
	// delta 是两次墙钟采样之间的有符号耗时差。
	delta := currWall.Sub(prevWall)
	if delta > threshold {
		return wallClockSuspended, delta
	}
	if delta < -threshold {
		return wallClockRollback, delta
	}
	return wallClockNormal, delta
}

// suspendThresholdOrDefault 返回 Conn 生效的墙钟跳跃阈值；未显式设置时读取环境变量并保证不低于两个心跳周期。
func (c *Conn) suspendThresholdOrDefault(interval time.Duration) time.Duration {
	// threshold 优先采用测试或构造期显式注入的值。
	threshold := c.suspendThreshold
	if threshold <= 0 {
		threshold = SuspendThresholdFromEnv()
	}
	// minThreshold 防止极小配置在正常心跳抖动时频繁误断连接。
	minThreshold := 2 * interval
	if interval > 0 && threshold < minThreshold {
		return minThreshold
	}
	return threshold
}

// wallNow 返回剥离单调时钟的当前墙钟时刻，便于离线测试注入可控时钟。
func (c *Conn) wallNow() time.Time {
	if c.nowFunc != nil {
		return c.nowFunc().Round(0)
	}
	return time.Now().Round(0)
}

// checkHeartbeatWallClock 比较当前墙钟与上次心跳基准：
// 向前跳跃超过阈值时主动关闭连接并返回 ErrSystemSuspended；向后大幅回拨时上报事件并重置基准。
func (c *Conn) checkHeartbeatWallClock(lastWall time.Time, threshold time.Duration) (time.Time, error) {
	// currentWall 是当前唤醒时的剥离单调时钟墙钟时刻。
	currentWall := c.wallNow()
	// jumpKind、delta 保存本次采样相对于上次的墙钟跳跃分类和有符号耗时差。
	jumpKind, delta := classifyWallClockJump(lastWall, currentWall, threshold)
	if jumpKind == wallClockSuspended {
		if c.logger != nil {
			c.logger.Warn("检测到心跳墙钟跳跃，判定为休眠或挂起恢复并断开旧连接", "delta_seconds", int64(delta/time.Second), "threshold_seconds", int64(threshold/time.Second))
		}
		_ = c.Close()
		return currentWall, fmt.Errorf("%w: delta=%s", ErrSystemSuspended, delta.Round(time.Second))
	}
	if jumpKind == wallClockRollback {
		if c.logger != nil {
			c.logger.Warn("检测到心跳墙钟大幅回拨，重置基准时间但不中断连接", "delta_seconds", int64(delta/time.Second), "threshold_seconds", int64(threshold/time.Second))
		}
		if c.onClockRollback != nil {
			c.onClockRollback(delta)
		}
	}
	return currentWall, nil
}

// HeartbeatLoop 对齐官网：注册后以固定节拍发送 /!，即使上一请求仍在等待也不推迟下一次；
// 同时检测墙钟休眠跳跃并在超阈值时主动关闭旧连接触发重连。
func (c *Conn) HeartbeatLoop(ctx context.Context, interval time.Duration) error {
	c.ensureReadPump()
	// heartbeatCtx、cancel 用于本次心跳循环及其并发请求的子上下文取消。
	heartbeatCtx, cancel := context.WithCancel(ctx)
	// heartbeatWG 登记本循环启动的心跳请求 goroutine；defer 后进先出，返回前先 cancel 再 Wait，保证不遗留。
	var heartbeatWG sync.WaitGroup
	defer heartbeatWG.Wait()
	defer cancel()
	// ticker 驱动固定间隔的心跳采样与保活请求。
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// threshold 是本次心跳循环生效的墙钟休眠跳跃判定阈值。
	threshold := c.suspendThresholdOrDefault(interval)
	// lastWall 记录上一次循环时的剥离单调时钟墙钟时间，绝不使用 ticker 通道投递的积压时刻。
	lastWall := c.wallNow()
	// heartbeatErr 缓冲首个失败的心跳请求错误。
	heartbeatErr := make(chan error, 1)
	for {
		select {
		case <-heartbeatCtx.Done():
			return heartbeatCtx.Err()
		case <-c.readDone:
			return c.connectionReadError()
		// err 接收首个失败的心跳请求错误并关闭旧连接。
		case err := <-heartbeatErr:
			_ = c.Close()
			return fmt.Errorf("心跳响应失败: %w", err)
		case <-ticker.C:
			// nextWall、jumpErr 完成墙钟跳跃与大幅回拨判定。
			nextWall, jumpErr := c.checkHeartbeatWallClock(lastWall, threshold)
			if jumpErr != nil {
				return jumpErr
			}
			lastWall = nextWall
			heartbeatWG.Add(1)
			go func() {
				defer heartbeatWG.Done()
				// err 保存本次心跳请求的发送或响应超时错误。
				_, err := c.request(heartbeatCtx, "/!", map[string]any{}, nil, heartbeatResponseTimeout)
				if err == nil || heartbeatCtx.Err() != nil {
					return
				}
				select {
				case heartbeatErr <- err:
				default:
				}
			}()
		}
	}
}
