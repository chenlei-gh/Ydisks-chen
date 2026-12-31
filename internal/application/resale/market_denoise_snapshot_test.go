package resale

import (
	"context"
	"errors"
	"testing"
)

// fakeDenoiseSnapshotSink 记录收到的去噪批次摘要并可注入写入错误。
type fakeDenoiseSnapshotSink struct {
	// snapshots 是按调用顺序累计的快照列表。
	snapshots []MarketDenoiseSnapshot
	// err 非空时 AppendDenoiseSnapshot 返回该错误。
	err error
}

// AppendDenoiseSnapshot 记录快照并返回预设错误。
func (f *fakeDenoiseSnapshotSink) AppendDenoiseSnapshot(_ context.Context, snapshot MarketDenoiseSnapshot) error {
	f.snapshots = append(f.snapshots, snapshot)
	return f.err
}

// TestMarketDenoiseSnapshotOptionalAndFields 验证无 sink 时行为不变、装配后字段与中位数及最大采样时间正确。
func TestMarketDenoiseSnapshotOptionalAndFields(t *testing.T) {
	// store 预置 4 条有效标题样本（其中 1 条配件被剔除）与 1 条不带噪声词的正常样本，价格用于偶数中位数核对。
	samples := []MarketSample{
		{ID: 1, Keyword: "iPhone 15", Title: "iPhone 15 128G 国行", PriceCents: 400000, SampledAtUnix: 1700000100},
		{ID: 2, Keyword: "iPhone 15", Title: "iPhone 15 256G 原装", PriceCents: 500000, SampledAtUnix: 1700000200},
		{ID: 3, Keyword: "iPhone 15", Title: "iPhone 15 原装充电器", PriceCents: 10000, SampledAtUnix: 1700000500},
		{ID: 4, Keyword: "iPhone 15", Title: "iPhone 15 512G 黑色", PriceCents: 600000, SampledAtUnix: 1700000300},
	}
	// sampleStore 是内存版行情样本仓储。
	sampleStore := &fakeMarketSampleStore{samples: map[string][]MarketSample{marketStoreKey(1, "iPhone 15"): samples}}
	// withoutSink 是未装配 sink 的服务，行为与既有完全一致。
	withoutSink, err := NewMarketDenoiseService(sampleStore, nil)
	if err != nil {
		t.Fatalf("NewMarketDenoiseService: %v", err)
	}
	// plainResult 是无 sink 时的去噪结果。
	plainResult, err := withoutSink.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", 0)
	if err != nil || plainResult.KeptCount != 3 || !plainResult.Degraded {
		t.Fatalf("无 sink 去噪结果不符: kept=%d degraded=%v err=%v", plainResult.KeptCount, plainResult.Degraded, err)
	}

	// sink 收集装配后的快照。
	sink := &fakeDenoiseSnapshotSink{}
	// nilReceiver 验证 nil 服务调用 WithSnapshotSink 不 panic。
	var nilService *MarketDenoiseService
	if nilService.WithSnapshotSink(sink) != nil {
		t.Fatal("nil receiver WithSnapshotSink 应返回 nil")
	}
	// withSink 装配快照 sink。
	withSink := withoutSink.WithSnapshotSink(sink)
	// result 是装配 sink 后的去噪结果。
	result, err := withSink.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", 0)
	if err != nil || result.KeptCount != 3 || result.KeptCount != plainResult.KeptCount {
		t.Fatalf("装配 sink 后去噪结果应保持不变: %+v err=%v", result, err)
	}
	if len(sink.snapshots) != 1 {
		t.Fatalf("非空样本去噪应写 1 次快照，实际 %d", len(sink.snapshots))
	}
	// snap 是写入的快照，中位数应取保留价格 [400000, 500000, 600000] 的中值 500000，最大采样时间为 1700000500。
	snap := sink.snapshots[0]
	if snap.UserID != 1 || snap.Keyword != "iPhone 15" || snap.SampleCount != 4 || snap.KeptCount != 3 ||
		snap.MedianCents != 500000 || snap.SampledAtUnix != 1700000500 || snap.Degraded != result.Degraded {
		t.Fatalf("快照字段不符: %+v", snap)
	}
	// 保留价格中位数（含非正价被排除分支）：两个保留价 300000 与 700000 的中位数为 500000。
	sampleStore.samples[marketStoreKey(1, "iPhone 15")] = []MarketSample{
		{ID: 5, Keyword: "iPhone 15", Title: "iPhone 15 128G", PriceCents: 300000, SampledAtUnix: 1700000600},
		{ID: 6, Keyword: "iPhone 15", Title: "iPhone 15 256G", PriceCents: 700000, SampledAtUnix: 1700000700},
	}
	// 第二次去噪验证偶数中位数平均计算。
	if _, err := withSink.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", 0); err != nil {
		t.Fatalf("第二次去噪: %v", err)
	}
	if len(sink.snapshots) != 2 || sink.snapshots[1].MedianCents != 500000 || sink.snapshots[1].SampledAtUnix != 1700000700 {
		t.Fatalf("偶数有效价格中位数不符: %+v", sink.snapshots[len(sink.snapshots)-1])
	}
	// sampleStore.replaceCalls 必须为 0：去噪绝不改写 resale_market_samples。
	if sampleStore.replaceCalls != 0 {
		t.Fatalf("去噪不得调用 ReplaceKeywordSamples，实际 %d 次", sampleStore.replaceCalls)
	}
}

// TestMarketDenoiseSnapshotSinkErrorAndEmptySamples 验证 sink 报错不影响去噪返回、空样本早退不写快照。
func TestMarketDenoiseSnapshotSinkErrorAndEmptySamples(t *testing.T) {
	// sampleStore 预置非空样本用于 sink 报错测试，空关键词组用于空样本早退测试。
	sampleStore := &fakeMarketSampleStore{samples: map[string][]MarketSample{
		marketStoreKey(1, "iPhone 15"): {{ID: 1, Keyword: "iPhone 15", Title: "iPhone 15 128G", PriceCents: 450000, SampledAtUnix: 1700000100}},
	}}
	// sink 配置始终返回错误。
	sink := &fakeDenoiseSnapshotSink{err: errors.New("denoise snapshot write failed")}
	// service 装配失败 sink。
	service, err := NewMarketDenoiseService(sampleStore, nil)
	if err != nil {
		t.Fatalf("NewMarketDenoiseService: %v", err)
	}
	service.WithSnapshotSink(sink)
	// result 验证 sink 错误不向调用方传播。
	result, err := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", 0)
	if err != nil || result.KeptCount != 1 || len(sink.snapshots) != 1 {
		t.Fatalf("sink 报错不应影响去噪结果: kept=%d snaps=%d err=%v", result.KeptCount, len(sink.snapshots), err)
	}

	// 空样本关键词不调用 sink。
	before := len(sink.snapshots)
	// emptyResult 是空关键词样本的去噪结果。
	emptyResult, err := service.DenoiseMarketSamples(context.Background(), 1, "iPad Pro", 0)
	if err != nil || emptyResult.KeptCount != 0 || len(sink.snapshots) != before {
		t.Fatalf("空样本早退不得写快照: kept=%d snapsBefore=%d snapsAfter=%d err=%v", emptyResult.KeptCount, before, len(sink.snapshots), err)
	}
}
