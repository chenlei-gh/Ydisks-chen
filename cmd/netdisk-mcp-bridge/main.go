package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// main 解析配置、启动网盘 MCP 本地 HTTP 桥接服务并处理优雅退出信号。
func main() {
	// configPath 是桥接服务 JSON 配置文件路径。
	configPath := flag.String("config", "netdisk-mcp-bridge.json", "桥接服务 JSON 配置文件路径")
	flag.Parse()

	// cfg 保存加载并校验通过的运行配置。
	cfg, cfgErr := loadConfig(*configPath)
	if cfgErr != nil {
		log.Fatalf("配置校验失败: %v", cfgErr)
	}
	// apiKey 是本机调用桥接服务的可选 Bearer 令牌，从环境变量读取。
	apiKey, keyErr := resolveEnvSecret(cfg.BridgeAPIKeyEnv)
	if keyErr != nil {
		log.Fatalf("读取桥接鉴权令牌失败: %v", keyErr)
	}
	// mcpToken 是调用上游 MCP 服务的可选认证令牌，从环境变量读取。
	mcpToken, tokenErr := resolveEnvSecret(cfg.MCPAuthEnv)
	if tokenErr != nil {
		log.Fatalf("读取上游 MCP 令牌失败: %v", tokenErr)
	}
	// client 是调用上游 MCP 工具的客户端，可能持有 SSE 长连接与 fsid 缓存。
	client := newMCPClient(cfg, mcpToken, nil)
	// 服务退出时取消 SSE 流并等待读取 goroutine 清理，避免优雅关闭遗留后台任务。
	defer client.Close()
	// bridge 是处理鉴权、白名单路由、幂等缓存与熔断的 HTTP 服务核心。
	bridge, bridgeErr := newBridgeServer(cfg, apiKey, client)
	if bridgeErr != nil {
		log.Fatalf("初始化桥接服务失败: %v", bridgeErr)
	}
	// httpServer 是带显式读写超时的本机 HTTP 服务器。
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           bridge.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// 一次发货最多依次执行 file_list、file_keyword_search 与分享调用，写超时覆盖三个独立上游预算。
		WriteTimeout: 3*cfg.requestTimeout() + 10*time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// sigCtx 监听中断与终止信号以触发优雅退出。
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// serverErrCh 用于在监听失败时把错误传回主协程。
	serverErrCh := make(chan error, 1)
	go func() {
		log.Printf("网盘 MCP 桥接服务已启动: http://%s（白名单商品 %d 项）", cfg.ListenAddr, len(cfg.ItemPathMap))
		// err 保存 ListenAndServe 返回的终态错误。
		err := httpServer.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
		close(serverErrCh)
	}()

	select {
	// serveErr 保存监听协程回传的服务运行期异常。
	case serveErr := <-serverErrCh:
		if serveErr != nil {
			log.Fatalf("桥接服务运行失败: %v", serveErr)
		}
	case <-sigCtx.Done():
		log.Println("收到退出信号，正在优雅关闭网盘 MCP 桥接服务...")
		// shutdownCtx 限制优雅关闭的最长等待时间。
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// shutdownErr 保存优雅停止 HTTP 服务器时的错误。
		if shutdownErr := httpServer.Shutdown(shutdownCtx); shutdownErr != nil {
			fmt.Fprintf(os.Stderr, "优雅关闭失败: %v\n", shutdownErr)
			os.Exit(1)
		}
	}
}
