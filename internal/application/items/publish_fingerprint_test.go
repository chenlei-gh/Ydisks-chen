package items

import (
	"math"
	"strings"
	"testing"
)

// goldenPublishFingerprint 是迁移前 internal/server.fingerprintSinglePublishRequest 对 goldenPublishInput 产出的指纹，
// 由未改动的旧实现实际运行得到；应用层实现必须逐字节复现该值，否则在飞 prepared 操作的重试会被账本判定为指纹不匹配。
const goldenPublishFingerprint = "908380caf9b1491090c87595ca183c854883d383292dda2c9d901dd522784c89"

// goldenMinimalPublishFingerprint 是迁移前旧实现对 minimalPublishInput（无图片、无发货地、无类目、无规格）产出的指纹，
// 用于冻结空切片序列化为 []、空指针序列化为 null 的规范化形状。
const goldenMinimalPublishFingerprint = "53a9b75eb017bd14b216957c1a519964bb0e90afd36e755a22fa4c74b08adb7e"

// goldenEmptyPublishFingerprint 是迁移前旧实现对零值 PublishInput 产出的指纹，用于确认零值输入不触发序列化错误且结果稳定。
const goldenEmptyPublishFingerprint = "5276fffaa8bcb4f2a62911c20c0a7467edbb05510a82e50a1b5f09afc310e17e"

// goldenPublishInput 构造覆盖全部规范化字段的发布输入，包含多张主图、规格图片、规格维度、SKU、发货地和人工类目。
// UserID、OperationID、RequestFingerprint 刻意填入非空值：它们不属于规范化结构体，
// 黄金值与这些字段无关即证明它们被排除在指纹之外。
func goldenPublishInput() PublishInput {
	return PublishInput{
		UserID: 42, CookieID: "cookie-golden", Title: "黄金值标题 <测试&符号>", Description: "黄金值描述\n第二行",
		PriceCents: 1990, OriginalPriceCents: 3990, Quantity: 3,
		PostageMode: "fixed", PostageCents: 800,
		Location:    &Location{Area: "西湖区", City: "杭州市", DivisionID: "330106", Longitude: 120.1551, Latitude: 30.2741, POIID: "poi-1", POIName: "测试点", Province: "浙江省"},
		Category:    &PublishCategory{CatID: "50023914", CatName: "电子资料", ChannelCatID: "202036301", TBCatID: ""},
		Images:      []Image{{Filename: "main.png", ContentType: "image/png", Data: []byte("main-image-bytes")}, {Filename: "second.jpg", ContentType: "image/jpeg", Data: []byte{0x00, 0x01, 0x02, 0xff}}},
		Specs:       []PublishSpec{{PropertyName: "颜色", SupportImage: true, Values: []PublishSpecValue{{Value: "红色", ImageIndex: 0}, {Value: "蓝色", ImageIndex: -1}}}},
		SKUs:        []PublishSKU{{PriceCents: 990, Quantity: 2, PropertyList: []PublishSKUProperty{{PropertyText: "颜色", ValueText: "红色"}}}},
		SpecImages:  []Image{{Filename: "red.png", ContentType: "image/png", Data: []byte("spec-image-bytes")}},
		OperationID: "op-golden", RequestFingerprint: "fp-placeholder",
	}
}

// minimalPublishInput 构造只含账号、标题、价格、库存和邮费模式的最小发布输入，
// 用于冻结无图片、无发货地、无类目、无规格时的规范化 JSON 形状。
func minimalPublishInput() PublishInput {
	return PublishInput{CookieID: "cookie-min", Title: "最小输入", PriceCents: 1, Quantity: 1, PostageMode: "free"}
}

// TestFingerprintPublishRequestMatchesLegacyServerFingerprint 验证应用层指纹与迁移前 internal/server 实现逐字节一致。
func TestFingerprintPublishRequestMatchesLegacyServerFingerprint(t *testing.T) {
	// fullInput 是覆盖全部规范化字段的发布输入。
	fullInput := goldenPublishInput()
	// fullFingerprint、fullErr 保存全字段输入的指纹及计算错误。
	fullFingerprint, fullErr := FingerprintPublishRequest(fullInput)
	if fullErr != nil {
		t.Fatalf("全字段输入指纹计算失败: %v", fullErr)
	}
	if fullFingerprint != goldenPublishFingerprint {
		t.Fatalf("全字段输入指纹与迁移前实现不一致: got=%s want=%s", fullFingerprint, goldenPublishFingerprint)
	}
	// minimalInput 是只含基础字段的最小发布输入。
	minimalInput := minimalPublishInput()
	// minimalFingerprint、minimalErr 保存最小输入的指纹及计算错误。
	minimalFingerprint, minimalErr := FingerprintPublishRequest(minimalInput)
	if minimalErr != nil {
		t.Fatalf("最小输入指纹计算失败: %v", minimalErr)
	}
	if minimalFingerprint != goldenMinimalPublishFingerprint {
		t.Fatalf("最小输入指纹与迁移前实现不一致: got=%s want=%s", minimalFingerprint, goldenMinimalPublishFingerprint)
	}
	// emptyFingerprint、emptyErr 保存零值输入的指纹及计算错误。
	emptyFingerprint, emptyErr := FingerprintPublishRequest(PublishInput{})
	if emptyErr != nil {
		t.Fatalf("零值输入指纹计算失败: %v", emptyErr)
	}
	if emptyFingerprint != goldenEmptyPublishFingerprint {
		t.Fatalf("零值输入指纹与迁移前实现不一致: got=%s want=%s", emptyFingerprint, goldenEmptyPublishFingerprint)
	}
}

// TestFingerprintPublishRequestIsStableAcrossRetries 验证同一逻辑操作的重试得到相同指纹，且重复计算结果稳定。
func TestFingerprintPublishRequestIsStableAcrossRetries(t *testing.T) {
	// input 是首次发布使用的输入。
	input := goldenPublishInput()
	// first、firstErr 保存首次计算的指纹及错误。
	first, firstErr := FingerprintPublishRequest(input)
	if firstErr != nil {
		t.Fatalf("首次指纹计算失败: %v", firstErr)
	}
	// second、secondErr 保存对等价副本重新计算的指纹及错误，用于确认实现不依赖调用方持有的切片身份。
	second, secondErr := FingerprintPublishRequest(goldenPublishInput())
	if secondErr != nil {
		t.Fatalf("重试指纹计算失败: %v", secondErr)
	}
	if first != second {
		t.Fatalf("同一输入的两次指纹不一致: first=%s second=%s", first, second)
	}
}

// TestFingerprintPublishRequestIgnoresNonCanonicalFields 验证 Virtual、UserID、OperationID、RequestFingerprint 不参与指纹。
// 这些字段一旦进入规范化结构体，已持久化为 prepared 的在飞操作重试时会触发 ErrPublishOperationFingerprintMismatch。
func TestFingerprintPublishRequestIgnoresNonCanonicalFields(t *testing.T) {
	// virtualInput 是转卖上架草稿复用本用例时的实物发布输入，仅 Virtual 与基准输入不同。
	virtualInput := goldenPublishInput()
	virtualInput.Virtual = false
	// identityInput 是仅改动归属用户、操作标识和请求指纹占位值的输入。
	identityInput := goldenPublishInput()
	identityInput.UserID = 999
	identityInput.OperationID = "op-other"
	identityInput.RequestFingerprint = "fp-other"
	// cases 保存每个应被指纹忽略的字段变体及其说明。
	cases := []struct {
		// name 是子测试名称，说明当前被改动的非规范化字段。
		name string
		// input 是仅改动该非规范化字段后的发布输入。
		input PublishInput
	}{
		{name: "Virtual", input: virtualInput},
		{name: "身份与操作标识", input: identityInput},
	}
	// scenario 是当前待验证的非规范化字段变体。
	for _, scenario := range cases {
		t.Run(scenario.name, func(t *testing.T) {
			// fingerprint、fingerprintErr 保存当前变体的指纹及计算错误。
			fingerprint, fingerprintErr := FingerprintPublishRequest(scenario.input)
			if fingerprintErr != nil {
				t.Fatalf("变体指纹计算失败: %v", fingerprintErr)
			}
			if fingerprint != goldenPublishFingerprint {
				t.Fatalf("非规范化字段改变了指纹: got=%s want=%s", fingerprint, goldenPublishFingerprint)
			}
		})
	}
}

// TestFingerprintPublishRequestTracksCanonicalContent 验证规范化内容变化必然改变指纹，避免指纹退化为常量。
func TestFingerprintPublishRequestTracksCanonicalContent(t *testing.T) {
	// cases 保存每个规范化字段变体及其说明。
	cases := []struct {
		// name 是子测试名称，说明当前被改动的规范化字段。
		name string
		// mutate 把基准输入改成只在该规范化字段上不同的输入。
		mutate func(*PublishInput)
	}{
		{name: "账号", mutate: func(input *PublishInput) { input.CookieID = "cookie-other" }},
		{name: "标题", mutate: func(input *PublishInput) { input.Title = "其他标题" }},
		{name: "售价", mutate: func(input *PublishInput) { input.PriceCents = 1991 }},
		{name: "库存", mutate: func(input *PublishInput) { input.Quantity = 4 }},
		{name: "主图内容", mutate: func(input *PublishInput) { input.Images[0].Data = []byte("other-main-image-bytes") }},
		{name: "主图文件名", mutate: func(input *PublishInput) { input.Images[0].Filename = "other.png" }},
		{name: "规格图片内容", mutate: func(input *PublishInput) { input.SpecImages[0].Data = []byte("other-spec-image-bytes") }},
		{name: "规格值", mutate: func(input *PublishInput) { input.Specs[0].Values[0].Value = "绿色" }},
		{name: "SKU库存", mutate: func(input *PublishInput) { input.SKUs[0].Quantity = 3 }},
		{name: "发货地", mutate: func(input *PublishInput) { input.Location.City = "上海市" }},
		{name: "类目", mutate: func(input *PublishInput) { input.Category.CatID = "50023915" }},
	}
	// scenario 是当前待验证的规范化字段变体。
	for _, scenario := range cases {
		t.Run(scenario.name, func(t *testing.T) {
			// input 是应用当前变体后的发布输入。
			input := goldenPublishInput()
			scenario.mutate(&input)
			// fingerprint、fingerprintErr 保存变体输入的指纹及计算错误。
			fingerprint, fingerprintErr := FingerprintPublishRequest(input)
			if fingerprintErr != nil {
				t.Fatalf("变体指纹计算失败: %v", fingerprintErr)
			}
			if fingerprint == goldenPublishFingerprint {
				t.Fatalf("规范化字段变化未改变指纹: %s", fingerprint)
			}
		})
	}
}

// TestFingerprintPublishRequestRejectsUnserializableLocation 验证发货地含不可序列化数值时返回错误而不是静默指纹。
func TestFingerprintPublishRequestRejectsUnserializableLocation(t *testing.T) {
	// input 是发货地经度为 NaN 的发布输入，JSON 规范化必然失败。
	input := goldenPublishInput()
	input.Location = &Location{Area: "西湖区", City: "杭州市", DivisionID: "330106", Longitude: math.NaN(), Latitude: 30.2741, Province: "浙江省"}
	// fingerprint、fingerprintErr 保存该输入的指纹及计算错误。
	fingerprint, fingerprintErr := FingerprintPublishRequest(input)
	if fingerprintErr == nil {
		t.Fatalf("不可序列化发货地应返回错误: fingerprint=%s", fingerprint)
	}
	if fingerprint != "" {
		t.Fatalf("错误路径不应返回指纹: %s", fingerprint)
	}
	if !strings.Contains(fingerprintErr.Error(), "规范化商品发布请求失败") {
		t.Fatalf("错误信息未保留规范化失败语义: %v", fingerprintErr)
	}
}
