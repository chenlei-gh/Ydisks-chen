package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// main 启动仅监听本机回环地址的浏览器破冰 HTTP 服务并处理优雅退出信号。
func main() {
	// logger 输出不含密钥与浏览器路径的结构化运行日志。
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	// cfg、cfgErr 从环境变量加载并校验监听地址等运行配置。
	cfg, cfgErr := loadConfigFromEnv()
	if cfgErr != nil {
		logger.Error("加载破冰服务配置失败", "err", cfgErr)
		os.Exit(1)
	}
	if cfg.APIKey == "" {
		logger.Warn("未设置 PROACTIVE_SESSION_CREATOR_API_KEY，建议启用 Bearer 鉴权")
	}
	if cfg.BrowserProfileDir == "" {
		logger.Warn("未设置 BROWSER_PROFILE_DIR，/create-session 将返回 unavailable")
	}
	// srv 封装健康检查、鉴权、串行锁与 Playwright 破冰调用。
	srv := newServer(cfg, NewPlaywrightCreator(cfg))
	// httpServer 是仅绑定本机回环地址的 HTTP 服务实例。
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      cfg.ActionTimeout + 15*time.Second,
		IdleTimeout:       60 * time.Second,
	}
	// ctx、stop 监听退出信号以优雅关闭服务。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// serveErrCh 接收 HTTP 监听 goroutine 的异常退出错误。
	serveErrCh := make(chan error, 1)
	go func() {
		logger.Info("本机浏览器破冰服务已启动", "addr", cfg.ListenAddr, "headless", cfg.Headless)
		serveErrCh <- httpServer.ListenAndServe()
	}()
	select {
	// serveErr 保存 HTTP 监听 goroutine 返回的退出错误。
	case serveErr := <-serveErrCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("破冰服务异常退出", "err", serveErr)
			os.Exit(1)
		}
	case <-ctx.Done():
		// shutdownCtx、cancel 为优雅关闭限定最长等待时间。
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// shutdownErr 保存优雅关闭 HTTP 服务时的超时或关闭错误。
		if shutdownErr := httpServer.Shutdown(shutdownCtx); shutdownErr != nil {
			logger.Warn("破冰服务优雅关闭超时", "err", shutdownErr)
		}
	}
}
