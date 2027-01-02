// alibaba1688-probe 是面向 1688 官方开放平台的只读 P0 验证工具。
// 所有凭据均通过环境变量注入，不落盘、不回显、不写入任何日志或报告。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"xianyu-go/internal/adapter/sourcing/alibaba1688"
)

const (
	// maxProbeItems 限制单次探测允许查询的商品 ID 硬上限，防止误操作高频调用。
	maxProbeItems = 5
	// defaultProbeTimeout 限制整个 CLI 探测批次的总超时。
	defaultProbeTimeout = 60 * time.Second
)

// probeItemResult 保存单个测试商品的脱敏探测结果。
type probeItemResult struct {
	// ItemID 是请求查询的 1688 商品数字 ID。
	ItemID string `json:"item_id"`
	// OK 表示该商品是否成功完成只读解析。
	OK bool `json:"ok"`
	// Detail 是成功时的结构化商品摘要（不含任何凭据或原始响应）。
	Detail *alibaba1688.OfferDetail `json:"detail,omitempty"`
	// ErrorKind 是失败时的脱敏错误分类。
	ErrorKind string `json:"error_kind,omitempty"`
	// ErrorCode 是失败时的安全错误码。
	ErrorCode string `json:"error_code,omitempty"`
	// ErrorMessage 是失败时的固定中文脱敏说明。
	ErrorMessage string `json:"error_message,omitempty"`
}

// probeReport 保存整批只读探测的结构化汇总输出。
type probeReport struct {
	// Platform 固定为 1688。
	Platform string `json:"platform"`
	// TotalRequested 是本次传入的商品 ID 总数。
	TotalRequested int `json:"total_requested"`
	// Executed 是实际发起上游请求的商品数量。
	Executed int `json:"executed"`
	// Succeeded 是成功解析的商品数量。
	Succeeded int `json:"succeeded"`
	// Aborted 表示是否因限流、令牌失效或未授权而提前终止后续探测。
	Aborted bool `json:"aborted"`
	// AbortReason 是提前终止的脱敏分类原因。
	AbortReason string `json:"abort_reason,omitempty"`
	// Results 保存逐项脱敏探测结果。
	Results []probeItemResult `json:"results"`
}

// probeConfig 保存命令行与环境变量解析后的运行配置。
type probeConfig struct {
	// items 保存待探测的去重商品 ID 列表。
	items []string
	// clientCfg 保存 1688 只读客户端构造配置。
	clientCfg alibaba1688.Config
}

// main 负责解析环境变量/命令行参数、执行受限只读探测并输出脱敏 JSON。
func main() {
	// exitCode 保存 CLI 最终退出码。
	exitCode := runCLI(os.Args[1:], os.Getenv, os.Stdout, os.Stderr, nil)
	os.Exit(exitCode)
}

// runCLI 封装可测试的 CLI 主流程，便于离线注入 httptest 客户端与虚拟环境变量。
func runCLI(args []string, getenv func(string) string, stdout, stderr io.Writer, customCfg *alibaba1688.Config) int {
	// cfg、err 保存参数与环境变量校验结果。
	cfg, err := parseProbeConfig(args, getenv, customCfg)
	if err != nil {
		fmt.Fprintf(stderr, "参数或配置错误: %v\n", err)
		return 2
	}
	// client、clientErr 保存 1688 只读客户端及初始化错误。
	client, clientErr := alibaba1688.NewClient(cfg.clientCfg)
	if clientErr != nil {
		fmt.Fprintf(stderr, "初始化 1688 只读客户端失败: %v\n", clientErr)
		return 2
	}
	// ctx、cancel 控制整批探测总超时。
	ctx, cancel := context.WithTimeout(context.Background(), defaultProbeTimeout)
	defer cancel()
	// report 保存整批脱敏探测报告。
	report := runProbe(ctx, client, cfg.items)
	// enc 用于向 stdout 输出格式化 JSON 报告。
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	// encErr 保存向 stdout 写入结构化 JSON 报告时发生的编码或写出错误。
	if encErr := enc.Encode(report); encErr != nil {
		fmt.Fprintf(stderr, "输出探测报告失败: %v\n", encErr)
		return 1
	}
	if report.Aborted || report.Succeeded != report.TotalRequested {
		return 1
	}
	return 0
}

// parseProbeConfig 解析 -items 参数与三要素环境变量，并对商品数量设置硬上限。
func parseProbeConfig(args []string, getenv func(string) string, override *alibaba1688.Config) (probeConfig, error) {
	// fs 是独立的 FlagSet，避免多次测试间共享全局 flag 状态。
	fs := flag.NewFlagSet("alibaba1688-probe", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	// rawItems 保存逗号分隔的商品 ID 输入。
	rawItems := fs.String("items", "", "逗号分隔的 1688 商品 ID（最多 5 个）")
	// err 保存命令行参数解析失败时的错误。
	if err := fs.Parse(args); err != nil {
		return probeConfig{}, err
	}
	// items、err 保存去重并校验数量上限后的商品 ID 列表。
	items, err := splitProbeItems(*rawItems)
	if err != nil {
		return probeConfig{}, err
	}
	// clientCfg 优先使用测试注入覆盖配置，生产路径完全来自环境变量。
	var clientCfg alibaba1688.Config
	if override != nil {
		clientCfg = *override
	} else {
		clientCfg = alibaba1688.Config{
			AppKey:      strings.TrimSpace(getenv("ALIBABA1688_APP_KEY")),
			AppSecret:   strings.TrimSpace(getenv("ALIBABA1688_APP_SECRET")),
			AccessToken: strings.TrimSpace(getenv("ALIBABA1688_ACCESS_TOKEN")),
			GatewayURL:  strings.TrimSpace(getenv("ALIBABA1688_GATEWAY_URL")),
		}
	}
	return probeConfig{items: items, clientCfg: clientCfg}, nil
}

// splitProbeItems 解析并去重逗号分隔的商品 ID，超过硬上限时直接拒绝。
func splitProbeItems(raw string) ([]string, error) {
	// parts 保存拆分后的候选商品 ID 片段。
	parts := strings.Split(raw, ",")
	// seen 用于避免同一批次重复请求同一个商品 ID。
	seen := make(map[string]struct{}, len(parts))
	// items 保存整理后的目标商品 ID 切片。
	items := make([]string, 0, len(parts))
	// part 表示当前处理的输入片段。
	for _, part := range parts {
		// clean 保存去除空白后的商品 ID。
		clean := strings.TrimSpace(part)
		if clean == "" {
			continue
		}
		// exists 标记该商品 ID 是否已在本批探测列表中出现过。
		if _, exists := seen[clean]; exists {
			continue
		}
		seen[clean] = struct{}{}
		items = append(items, clean)
	}
	if len(items) == 0 {
		return nil, errors.New("请通过 -items 指定至少 1 个 1688 商品 ID")
	}
	if len(items) > maxProbeItems {
		return nil, fmt.Errorf("单次探测最多允许 %d 个商品 ID，当前传入 %d 个", maxProbeItems, len(items))
	}
	return items, nil
}

// runProbe 串行执行只读商品探测；遇到限流、令牌失效或无权限时立即中止本批次。
func runProbe(ctx context.Context, client *alibaba1688.Client, items []string) probeReport {
	// report 初始化批次汇总统计。
	report := probeReport{
		Platform:       client.Platform(),
		TotalRequested: len(items),
		Results:        make([]probeItemResult, 0, len(items)),
	}
	// itemID 是当前顺序探测的商品 ID。
	for _, itemID := range items {
		report.Executed++
		// detail、err 保存本次只读详情查询结果。
		detail, err := client.GetProductDetail(ctx, itemID)
		if err != nil {
			// result 保存脱敏后的失败条目。
			result := probeItemResult{
				ItemID: itemID,
				OK:     false,
			}
			// apiErr 保存可识别的 1688 脱敏错误类型。
			var apiErr *alibaba1688.APIError
			if errors.As(err, &apiErr) {
				result.ErrorKind = apiErr.Kind
				result.ErrorCode = apiErr.Code
				result.ErrorMessage = apiErr.Message
				report.Results = append(report.Results, result)
				if apiErr.ShouldAbortBatch() {
					report.Aborted = true
					report.AbortReason = apiErr.Kind
					return report
				}
				continue
			}
			result.ErrorKind = alibaba1688.ErrKindUpstream
			result.ErrorMessage = "1688 只读查询失败"
			report.Results = append(report.Results, result)
			continue
		}
		report.Succeeded++
		report.Results = append(report.Results, probeItemResult{
			ItemID: itemID,
			OK:     true,
			Detail: &detail,
		})
	}
	return report
}
