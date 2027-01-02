package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// startRecorderFrameServer 启动本地 WS 服务：升级后先读取一条客户端就绪帧，再顺序发送指定数量
// 携带 lwp 与 headers 的推送帧，随后持续读取直到客户端关闭。每帧在 recordParsedIncoming 恰好产生
// 一次 "json" 记录；就绪门控保证客户端完成回调注册后才开始推帧，避免注册前丢帧造成测试竞态。
// t 是测试上下文；frames 是推送帧数量（必须小于 pushes 队列容量，避免 readPump 阻塞）。
func startRecorderFrameServer(t *testing.T, frames int) *httptest.Server {
	t.Helper()
	// srv 是本地测试服务，测试结束自动关闭。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// c、acceptErr 是升级后的服务端连接与升级错误。
		c, acceptErr := websocket.Accept(w, r, nil)
		if acceptErr != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		// readyCtx 限制等待客户端就绪帧的时间，防止测试异常时服务端 goroutine 泄漏。
		readyCtx, readyCancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer readyCancel()
		// readyErr 是等待客户端就绪帧的读取错误；超时或断开时直接结束本连接。
		if _, _, readyErr := c.Read(readyCtx); readyErr != nil {
			return
		}
		// i 是当前待发送推送帧的序号。
		for i := 0; i < frames; i++ {
			// raw 是当前推送帧 JSON；携带 lwp 与 headers 使 readPump 记录一次后入队。
			raw, _ := json.Marshal(map[string]any{
				"lwp":     "/push/recorder-test",
				"headers": map[string]any{"mid": fmt.Sprintf("m%d", i)},
			})
			// writeErr 是推送当前帧的写入错误；客户端断开时停止推帧。
			if writeErr := c.Write(r.Context(), websocket.MessageText, raw); writeErr != nil {
				return
			}
		}
		// readCtx 限制推帧后的读取等待，客户端关闭时及时退出。
		readCtx, readCancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer readCancel()
		for {
			// readErr 是推帧后持续读取的错误；客户端关闭或超时即退出 handler。
			if _, _, readErr := c.Read(readCtx); readErr != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestRecorderCallbackReconnectReplacement 验证 SetRecorder 替换回调（模拟重连重新注册）后：
// 旧回调不再收帧、新回调立即生效、置 nil 后安全停止记录，且每次发送只触发当前回调一次。
func TestRecorderCallbackReconnectReplacement(t *testing.T) {
	// srv 不提供推送帧，本用例用出站帧驱动同步记录路径。
	srv := startRecorderFrameServer(t, 0)
	// conn 是被测本地连接，只演练记录路径，不做注册。
	conn := dialLocal(t, srv, Config{})
	defer func() { _ = conn.Close() }()
	// oldCalls、newCalls 分别统计旧、新回调被调用次数；发送在调用方 goroutine 同步触发，仍用原子计数保持一致。
	var oldCalls, newCalls atomic.Int64
	// oldRec 模拟重连前注入的回调；回调参数依次为方向、原始文本、解析 JSON、解析状态与解析错误，本用例只计数。
	oldRec := func(direction, rawText, parsedJSON, parseStatus, errMsg string) { oldCalls.Add(1) }
	// newRec 模拟重连后注入的回调，参数语义与 oldRec 相同，只计数。
	newRec := func(direction, rawText, parsedJSON, parseStatus, errMsg string) { newCalls.Add(1) }
	conn.SetRecorder(oldRec)
	// ctx 限制出站发送等待。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// err 是首次出站发送的错误；sendJSON 同步触发当前回调一次。
	if err := conn.sendJSON(ctx, map[string]any{"lwp": "/!"}); err != nil {
		t.Fatalf("首次发送失败: %v", err)
	}
	if oldCalls.Load() != 1 || newCalls.Load() != 0 {
		t.Fatalf("首帧应只触发旧回调: old=%d new=%d", oldCalls.Load(), newCalls.Load())
	}
	conn.SetRecorder(newRec)
	// err 是替换回调后出站发送的错误；发送成功即同步触发新回调一次。
	if err := conn.sendJSON(ctx, map[string]any{"lwp": "/!"}); err != nil {
		t.Fatalf("替换后发送失败: %v", err)
	}
	if oldCalls.Load() != 1 || newCalls.Load() != 1 {
		t.Fatalf("替换后旧回调不得继续收帧: old=%d new=%d", oldCalls.Load(), newCalls.Load())
	}
	conn.SetRecorder(nil)
	// err 是置空回调后出站发送的错误；发送本身仍应成功且不再触发回调。
	if err := conn.sendJSON(ctx, map[string]any{"lwp": "/!"}); err != nil {
		t.Fatalf("置空后发送失败: %v", err)
	}
	if oldCalls.Load() != 1 || newCalls.Load() != 1 {
		t.Fatalf("置空后不得再触发回调: old=%d new=%d", oldCalls.Load(), newCalls.Load())
	}
}

// TestRecorderCallbackSharedAcrossConnections 验证两条连接（模拟重连交叠）共享同一账号级回调时，
// 每帧恰好记录一次；同时覆盖 Config.Recorder（生产 Dial 路径）与 SetRecorder（运行时替换路径）两种注册方式。
func TestRecorderCallbackSharedAcrossConnections(t *testing.T) {
	// srv 对每条连接在就绪后发送一帧推送。
	srv := startRecorderFrameServer(t, 1)
	// inCalls 统计共享回调收到的入站帧数；readPump 并发调用，使用原子计数。
	var inCalls atomic.Int64
	// shared 模拟每次重连注入的同一 wsRecorder 回调；回调参数依次为方向、原始文本、解析 JSON、解析状态与解析错误，只统计入站帧。
	shared := func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
		if direction == "in" {
			inCalls.Add(1)
		}
	}
	// first 经 Config.Recorder 注册，覆盖生产 Dial 注入路径。
	first := dialLocal(t, srv, Config{Recorder: shared})
	// second 经 SetRecorder 注册，覆盖运行时替换路径。
	second := dialLocal(t, srv, Config{})
	second.SetRecorder(shared)
	defer func() { _ = first.Close() }()
	defer func() { _ = second.Close() }()
	// ctx 限制就绪帧发送等待。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// 两条连接回调均就绪后再触发服务端推帧，避免注册前到达的帧被丢弃。
	if err := first.sendJSON(ctx, map[string]any{"ready": true}); err != nil {
		t.Fatalf("first 就绪帧发送失败: %v", err)
	}
	// err 是第二条连接就绪帧的发送错误；两条就绪后服务端才开始推帧。
	if err := second.sendJSON(ctx, map[string]any{"ready": true}); err != nil {
		t.Fatalf("second 就绪帧发送失败: %v", err)
	}
	// deadline 是等待两连接入站帧记录完成的预算。
	deadline := time.Now().Add(3 * time.Second)
	for inCalls.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("两连接应各记录一帧: got=%d", inCalls.Load())
		}
		time.Sleep(2 * time.Millisecond)
	}
	// 短暂等待后确认没有迟到重复记录。
	time.Sleep(50 * time.Millisecond)
	if inCalls.Load() != 2 {
		t.Fatalf("每帧应恰好记录一次: got=%d", inCalls.Load())
	}
}

// TestRecorderCallbackConcurrentReplacementNoDuplicate 验证入站帧处理期间并发 SetRecorder 替换
// 既不重复也不丢失记录：每帧恰好被当时快照到的回调记录一次，两个回调计数之和等于帧总数。
func TestRecorderCallbackConcurrentReplacementNoDuplicate(t *testing.T) {
	// frameCount 是服务端推送帧数；小于 pushes 队列容量，readPump 不会因无人消费而阻塞。
	const frameCount = 24
	// srv 在就绪后连续推送 frameCount 帧。
	srv := startRecorderFrameServer(t, frameCount)
	// total、aCalls、bCalls 分别统计入站记录总数与两个回调各自记录数；readPump 并发调用，使用原子计数。
	var total, aCalls, bCalls atomic.Int64
	// recA 是交替安装的回调之一；回调参数依次为方向、原始文本、解析 JSON、解析状态与解析错误，只统计入站帧。
	recA := func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
		if direction == "in" {
			aCalls.Add(1)
			total.Add(1)
		}
	}
	// recB 与 recA 交替安装，参数语义相同，只统计入站帧。
	recB := func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
		if direction == "in" {
			bCalls.Add(1)
			total.Add(1)
		}
	}
	// conn 初始经 Config.Recorder 注册 recA，随后由替换 goroutine 高频交替。
	conn := dialLocal(t, srv, Config{Recorder: recA})
	defer func() { _ = conn.Close() }()
	// flipperCtx、flipperCancel 控制替换 goroutine 退出；cancel 幂等，测试清理兜底调用。
	flipperCtx, flipperCancel := context.WithCancel(context.Background())
	// flipperDone 在替换 goroutine 退出时关闭，保证断言前不再有 SetRecorder 调用。
	flipperDone := make(chan struct{})
	t.Cleanup(func() {
		flipperCancel()
		<-flipperDone
	})
	go func() {
		defer close(flipperDone)
		// useA 交替选择本次安装的回调，模拟频繁重连注册。
		useA := true
		for {
			select {
			case <-flipperCtx.Done():
				return
			default:
			}
			if useA {
				conn.SetRecorder(recA)
			} else {
				conn.SetRecorder(recB)
			}
			useA = !useA
			time.Sleep(200 * time.Microsecond)
		}
	}()
	// ctx 限制就绪帧发送等待。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// err 是就绪帧发送错误；发送成功后服务端开始连续推帧。
	if err := conn.sendJSON(ctx, map[string]any{"ready": true}); err != nil {
		t.Fatalf("就绪帧发送失败: %v", err)
	}
	// deadline 是等待全部入站帧记录完成的预算。
	deadline := time.Now().Add(3 * time.Second)
	for total.Load() < frameCount {
		if time.Now().After(deadline) {
			t.Fatalf("每帧应恰好记录一次: got=%d want=%d", total.Load(), frameCount)
		}
		time.Sleep(2 * time.Millisecond)
	}
	flipperCancel()
	<-flipperDone
	// 停止替换后短暂等待，确认没有迟到重复记录。
	time.Sleep(50 * time.Millisecond)
	if total.Load() != frameCount || aCalls.Load()+bCalls.Load() != frameCount {
		t.Fatalf("并发替换不得重复或丢失记录: total=%d a=%d b=%d", total.Load(), aCalls.Load(), bCalls.Load())
	}
}
