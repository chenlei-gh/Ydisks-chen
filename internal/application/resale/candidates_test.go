package resale

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// fakeCandidateRepository 是内存版选品池仓储，用于在不落库的情况下验证录入编排与降级行为。
type fakeCandidateRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// candidates 按主键保存候选。
	candidates map[int64]Candidate
	// nextID 是下一个自增主键。
	nextID int64
	// listErr、getErr、createErr、updateErr、deleteErr 分别模拟各方法故障。
	listErr, getErr, createErr, updateErr, deleteErr error
	// floorErr 模拟 UpdateResaleFloor 故障。
	floorErr error
	// createCalls 记录 Create 被调用的次数，用于确认校验失败时不会落库。
	createCalls int
	// updateCalls 记录 Update 被调用的次数，用于确认结论非法时不会写库。
	updateCalls int
	// floorCalls 记录 UpdateResaleFloor 被调用的次数，用于确认校验失败时不会写底价。
	floorCalls int
}

// newFakeCandidateRepository 创建空选品池仓储。
func newFakeCandidateRepository() *fakeCandidateRepository {
	return &fakeCandidateRepository{candidates: map[int64]Candidate{}, nextID: 1}
}

// List 返回用户名下的候选，排序与数据库实现保持一致。
func (f *fakeCandidateRepository) List(_ context.Context, userID int64) ([]Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的候选。
	out := make([]Candidate, 0, len(f.candidates))
	// candidate 是遍历 f.candidates 时的当前元素。
	for _, candidate := range f.candidates {
		if candidate.UserID == userID {
			out = append(out, candidate)
		}
	}
	// 按创建时间倒序、主键倒序，与数据库 ORDER BY 保持一致。
	sort.Slice(out, func(left, right int) bool {
		if out[left].CreatedAtUnix != out[right].CreatedAtUnix {
			return out[left].CreatedAtUnix > out[right].CreatedAtUnix
		}
		return out[left].ID > out[right].ID
	})
	return out, nil
}

// Get 读取用户名下的单条候选；不存在或不属于该用户时返回 ErrCandidateNotFound。
func (f *fakeCandidateRepository) Get(_ context.Context, userID, id int64) (Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return Candidate{}, f.getErr
	}
	// candidate、ok 保存查询结果及其是否存在。
	candidate, ok := f.candidates[id]
	if !ok || candidate.UserID != userID {
		return Candidate{}, ErrCandidateNotFound
	}
	return candidate, nil
}

// Create 写入新候选并返回主键。
func (f *fakeCandidateRepository) Create(_ context.Context, candidate Candidate) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	if f.createErr != nil {
		return 0, f.createErr
	}
	candidate.ID = f.nextID
	f.nextID++
	f.candidates[candidate.ID] = candidate
	return candidate.ID, nil
}

// Update 覆盖候选；不存在或不属于该用户时返回 ErrCandidateNotFound。
func (f *fakeCandidateRepository) Update(_ context.Context, candidate Candidate) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.candidates[candidate.ID]
	if !ok || existing.UserID != candidate.UserID {
		return ErrCandidateNotFound
	}
	// 回收底价两列与红旗刻意不从入参覆盖，与 db 层 Update 的 SQL 保持一致：
	// 整结构覆盖写回必须无法清空底价与红旗，否则替身会给出比真实实现更宽松的假象。
	existing.RawText = candidate.RawText
	existing.Parsed = candidate.Parsed
	existing.Decision = candidate.Decision
	existing.UpdatedAtUnix = candidate.UpdatedAtUnix
	f.candidates[candidate.ID] = existing
	return nil
}

// UpdateResaleFloor 只更新回收底价两列与更新时间；不存在或不属于该用户时返回 ErrCandidateNotFound。
func (f *fakeCandidateRepository) UpdateResaleFloor(_ context.Context, userID, id, floorCents int64, floorSource string, updatedAtUnix int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.floorCalls++
	if f.floorErr != nil {
		return f.floorErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.candidates[id]
	if !ok || existing.UserID != userID {
		return ErrCandidateNotFound
	}
	existing.ResaleFloorCents = floorCents
	existing.ResaleFloorSource = floorSource
	existing.UpdatedAtUnix = updatedAtUnix
	f.candidates[id] = existing
	return nil
}

// Delete 删除用户名下的候选；不存在或不属于该用户时返回 ErrCandidateNotFound。
func (f *fakeCandidateRepository) Delete(_ context.Context, userID, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.candidates[id]
	if !ok || existing.UserID != userID {
		return ErrCandidateNotFound
	}
	delete(f.candidates, id)
	return nil
}

// fakeCandidateParser 是内存版解析端口，用于验证解析编排、降级与不触达模型的约束。
type fakeCandidateParser struct {
	// parsed 是解析成功时返回的结构化结果。
	parsed ParsedCandidate
	// err 非空时 Parse 返回该错误，模拟模型服务不可用或返回无法解析的内容。
	err error
	// calls 记录 Parse 被调用的次数，用于确认校验失败时不会触达模型。
	calls int
	// gotRawText 记录最近一次收到的原文，用于验证传给解析端口的是去除首尾空白后的文本。
	gotRawText string
	// gotUserID 记录最近一次收到的发起用户主键，用于验证解析端口拿到的是录入者身份而不是其他用户。
	gotUserID int64
}

// Parse 返回预设结果或预设错误，并记录调用次数、收到的原文与发起用户主键。
func (f *fakeCandidateParser) Parse(_ context.Context, userID int64, rawText string) (ParsedCandidate, error) {
	f.calls++
	f.gotRawText = rawText
	f.gotUserID = userID
	if f.err != nil {
		return ParsedCandidate{}, f.err
	}
	return f.parsed, nil
}

// candidateFixture 聚合选品池服务测试所需的内存依赖。
type candidateFixture struct {
	// service 是待测服务，now 已替换为确定性时钟。
	service *CandidateService
	// repo 是内存选品池仓储。
	repo *fakeCandidateRepository
}

// newCandidateFixture 构造选品池夹具；parser 为 nil 表示未配置 AI。
func newCandidateFixture(t *testing.T, parser CandidateParser) candidateFixture {
	t.Helper()
	// repo 是本次测试独占的内存仓储。
	repo := newFakeCandidateRepository()
	// service、err 保存 NewCandidateService 的返回结果与失败原因。
	service, err := NewCandidateService(repo, parser)
	if err != nil {
		t.Fatalf("NewCandidateService: %v", err)
	}
	// now 固定为 fixedNowUnix，让创建与更新时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	return candidateFixture{service: service, repo: repo}
}

// parsedCandidateSample 返回一份字段齐全的解析结果，用于验证解析结果回写。
func parsedCandidateSample() ParsedCandidate {
	return ParsedCandidate{
		Category: "数码", Brand: "某品牌", Model: "X1", Condition: "卖家称九九新",
		Accessories: "原装盒、充电线", FreeShipping: true,
		AskPriceCents: 19900, AskShippingCents: 0,
		SourceItemID: "item-9", SourceURL: "https://example.test/item/9",
		Confidence: map[string]string{"category": "high", "condition": "low"},
		Notes:      []string{"成色措辞待人工核对"},
	}
}

// TestNewCandidateServiceRejectsNilRepository 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewCandidateServiceRejectsNilRepository(t *testing.T) {
	// service、err 保存 NewCandidateService 的返回结果与失败原因。
	service, err := NewCandidateService(nil, &fakeCandidateParser{})
	if err == nil || service != nil {
		t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
	}
}

// TestAddCandidateStoresParsedResult 验证正常录入时原文与解析结果一起落库，且传给解析端口的是去空白文本。
func TestAddCandidateStoresParsedResult(t *testing.T) {
	// parser 是返回样例解析结果的替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具，仓储与时钟都是内存实现。
	f := newCandidateFixture(t, parser)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "  卖家标题：某品牌 X1 199 包邮  ")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	if created.ID == 0 || created.UserID != 1 {
		t.Fatalf("录入后必须返回主键与归属用户: %+v", created)
	}
	if created.RawText != "卖家标题：某品牌 X1 199 包邮" || parser.gotRawText != created.RawText {
		t.Fatalf("原文未去除首尾空白: raw=%q parser=%q", created.RawText, parser.gotRawText)
	}
	if parser.gotUserID != 1 {
		t.Fatalf("解析端口必须收到录入者主键 1，got %d", parser.gotUserID)
	}
	if created.Parsed.Category != "数码" || created.Parsed.AskPriceCents != 19900 || !created.Parsed.FreeShipping ||
		created.Parsed.Confidence["condition"] != "low" || len(created.Parsed.Notes) != 1 {
		t.Fatalf("解析结果未回写: %+v", created.Parsed)
	}
	if created.Decision != "" || created.CreatedAtUnix != fixedNowUnix || created.UpdatedAtUnix != fixedNowUnix {
		t.Fatalf("结论与时间戳不符合预期: %+v", created)
	}
	// stored、getErr 保存从仓储读回的候选，用于确认解析结果确实已持久化。
	stored, getErr := f.repo.Get(context.Background(), 1, created.ID)
	if getErr != nil || stored.Parsed.AskPriceCents != 19900 || len(stored.Parsed.Notes) != 1 {
		t.Fatalf("仓储内候选与返回不一致: %+v err=%v", stored, getErr)
	}
}

// TestAddCandidatePassesUserIDToParser 验证发起用户主键原样传给解析端口：AI API Key 属于敏感设置，
// 实现方只能按该用户身份走带访问审计的受控读取，因此编排层不得丢失或替换该身份。
func TestAddCandidatePassesUserIDToParser(t *testing.T) {
	// parser 是记录入参的解析替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具，仓储与时钟都是内存实现。
	f := newCandidateFixture(t, parser)
	// ownerID 是本次录入使用的发起用户主键，刻意取非 1 的值以排除默认值巧合。
	ownerID := int64(7)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), ownerID, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	if parser.calls != 1 || parser.gotUserID != ownerID {
		t.Fatalf("解析端口必须恰好收到发起用户主键 %d 一次: calls=%d gotUserID=%d", ownerID, parser.calls, parser.gotUserID)
	}
	if created.UserID != ownerID {
		t.Fatalf("候选归属必须与发起用户一致: %+v", created)
	}
}

// TestAddCandidateWithoutParserKeepsRawText 验证未配置 AI 时保留原文并标注需人工填写，且不算错误。
func TestAddCandidateWithoutParserKeepsRawText(t *testing.T) {
	// f 是未注入解析端口的夹具。
	f := newCandidateFixture(t, nil)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "一坨粘贴文本")
	if err != nil {
		t.Fatalf("未配置 AI 属于降级，不得返回错误: %v", err)
	}
	if created.RawText != "一坨粘贴文本" {
		t.Fatalf("原文必须保留: %q", created.RawText)
	}
	if len(created.Parsed.Notes) != 1 || !strings.Contains(created.Parsed.Notes[0], "未配置 AI") {
		t.Fatalf("必须标注未配置 AI: %+v", created.Parsed.Notes)
	}
	if created.Parsed.AskPriceCents != 0 || created.Parsed.Category != "" || created.Parsed.Confidence != nil {
		t.Fatalf("降级时结构化字段必须保持零值: %+v", created.Parsed)
	}
}

// TestAddCandidateDegradesWhenParserFails 验证解析失败时保留原文、追加失败提示且 err 为 nil。
func TestAddCandidateDegradesWhenParserFails(t *testing.T) {
	// parser 是固定返回失败的解析替身。
	parser := &fakeCandidateParser{err: errors.New("AI 返回内容无法解析为结构化字段")}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "卖家说九五新，配件齐全")
	if err != nil {
		t.Fatalf("解析失败是降级不是错误，err 必须为 nil，got %v", err)
	}
	if created.RawText != "卖家说九五新，配件齐全" || created.ID == 0 {
		t.Fatalf("解析失败时必须保留原文与主键: %+v", created)
	}
	if len(created.Parsed.Notes) != 1 || !strings.Contains(created.Parsed.Notes[0], "AI 解析失败") ||
		!strings.Contains(created.Parsed.Notes[0], "无法解析") {
		t.Fatalf("必须追加解析失败提示: %+v", created.Parsed.Notes)
	}
	// stored、getErr 保存仓储内的候选，用于确认降级提示已持久化而不是只存在于返回值。
	stored, getErr := f.repo.Get(context.Background(), 1, created.ID)
	if getErr != nil || len(stored.Parsed.Notes) != 1 {
		t.Fatalf("降级提示必须落库: %+v err=%v", stored, getErr)
	}
}

// TestAddCandidateClipsParseFailureReason 验证外部失败原因超长时被收敛，不会撑爆提示字段。
func TestAddCandidateClipsParseFailureReason(t *testing.T) {
	// parser 返回一条超过提示上限的失败原因。
	parser := &fakeCandidateParser{err: errors.New(strings.Repeat("长", maxCandidateNoteRunes*2))}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "文本")
	if err != nil {
		t.Fatalf("降级不得返回错误: %v", err)
	}
	if len(created.Parsed.Notes) != 1 {
		t.Fatalf("降级提示必须恰好一条: %+v", created.Parsed.Notes)
	}
	// noteRunes 是收敛后提示的字符数，必须落在「前缀 + 上限」以内。
	if noteRunes := utf8.RuneCountInString(created.Parsed.Notes[0]); noteRunes > maxCandidateNoteRunes+utf8.RuneCountInString(noteParseFailedPrefix) {
		t.Fatalf("失败原因未收敛: %d 字符", noteRunes)
	}
}

// TestAddCandidatePropagatesCreateFailure 验证原文落库失败时返回错误，且不会调用解析端口。
func TestAddCandidatePropagatesCreateFailure(t *testing.T) {
	// parser 是返回样例解析结果的替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// createErr 是模拟的写入故障。
	createErr := errors.New("模拟选品池写入失败")
	f.repo.createErr = createErr
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "文本")
	if !errors.Is(err, createErr) || created.ID != 0 {
		t.Fatalf("持久化失败必须返回错误: %+v err=%v", created, err)
	}
	if parser.calls != 0 {
		t.Fatalf("原文未落库时不应浪费模型调用，calls=%d", parser.calls)
	}
}

// TestAddCandidateKeepsRawTextWhenParsedUpdateFails 验证解析结果回写失败时返回错误，但原文仍保留在仓储中。
func TestAddCandidateKeepsRawTextWhenParsedUpdateFails(t *testing.T) {
	// parser 是返回样例解析结果的替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// updateErr 是模拟的解析结果回写故障。
	updateErr := errors.New("模拟解析结果回写失败")
	f.repo.updateErr = updateErr
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "原文必须留下")
	if !errors.Is(err, updateErr) || created.ID != 0 {
		t.Fatalf("回写失败必须返回错误: %+v err=%v", created, err)
	}
	// stored、getErr 保存仓储内的候选，用于确认原文没有因为回写失败而丢失。
	stored, getErr := f.repo.Get(context.Background(), 1, 1)
	if getErr != nil || stored.RawText != "原文必须留下" {
		t.Fatalf("原文不得丢失: %+v err=%v", stored, getErr)
	}
}

// TestAddCandidateRejectsInvalidRawText 验证空文本与超长文本在校验阶段被拒，且不触达模型、不落库。
func TestAddCandidateRejectsInvalidRawText(t *testing.T) {
	// parser 是用于统计调用次数的解析替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// overlong 是恰好超过字符上限的文本。
	overlong := strings.Repeat("字", maxCandidateRawTextRunes+1)
	// cases 是「名称、待录入文本、期望提示」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// rawText 是待录入的原文。
		rawText string
		// wantMessage 是期望的校验提示。
		wantMessage string
	}{
		{name: "空文本", rawText: "   \n\t ", wantMessage: "候选文本不能为空"},
		{name: "超长文本", rawText: overlong, wantMessage: "候选文本不超过 20000 个字符"},
	}
	// testCase 是当前遍历的校验用例。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// created、err 保存录入结果与失败原因。
			created, err := f.service.AddCandidate(context.Background(), 1, testCase.rawText)
			// validationErr、matched 保存断言出的校验错误与是否成功断言。
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) || validationErr.Message != testCase.wantMessage || created.ID != 0 {
				t.Fatalf("校验错误不符合预期: created=%+v err=%v", created, err)
			}
			if parser.calls != 0 || f.repo.createCalls != 0 {
				t.Fatalf("校验失败不得触达模型或落库: parser=%d create=%d", parser.calls, f.repo.createCalls)
			}
		})
	}
}

// TestAddCandidateAcceptsMaxLengthText 验证恰好等于上限的文本可以录入，不被误判为超长。
func TestAddCandidateAcceptsMaxLengthText(t *testing.T) {
	// f 是未配置 AI 的夹具，本用例只关心长度边界。
	f := newCandidateFixture(t, nil)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, strings.Repeat("字", maxCandidateRawTextRunes))
	if err != nil || created.ID == 0 {
		t.Fatalf("上限长度必须可录入: %+v err=%v", created, err)
	}
}

// TestUpdateCandidateDecision 验证合法结论可写入并刷新更新时间，非法结论返回校验错误且不写库。
func TestUpdateCandidateDecision(t *testing.T) {
	// f 是未配置 AI 的夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "候选原文")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// decisions 是允许写入的结论取值，空串表示清空结论。
	for _, decision := range []string{"buy", "watch", "pass", ""} {
		// updateErr 保存本次结论写入的失败原因。
		if updateErr := f.service.UpdateCandidateDecision(ctx, 1, created.ID, decision); updateErr != nil {
			t.Fatalf("合法结论 %q 必须可写入: %v", decision, updateErr)
		}
		// stored、getErr 保存读回的候选，用于确认结论已落库且原文与解析结果未被覆盖。
		stored, getErr := f.service.GetCandidate(ctx, 1, created.ID)
		if getErr != nil || stored.Decision != decision || stored.RawText != "候选原文" {
			t.Fatalf("结论写入异常: decision=%q stored=%+v err=%v", decision, stored, getErr)
		}
		if stored.UpdatedAtUnix != fixedNowUnix || stored.CreatedAtUnix != fixedNowUnix {
			t.Fatalf("时间戳被破坏: %+v", stored)
		}
	}
	// beforeCalls 是非法结论校验前的写库次数，用于确认非法输入完全没有写库。
	beforeCalls := f.repo.updateCalls
	// updateErr 保存非法结论写入的失败原因。
	updateErr := f.service.UpdateCandidateDecision(ctx, 1, created.ID, "maybe")
	// validationErr、matched 保存断言出的校验错误与是否成功断言。
	var validationErr *ValidationError
	if !errors.As(updateErr, &validationErr) || validationErr.Message != "筛选结论无效" {
		t.Fatalf("非法结论必须返回校验错误: %v", updateErr)
	}
	if f.repo.updateCalls != beforeCalls {
		t.Fatalf("非法结论不得写库: before=%d after=%d", beforeCalls, f.repo.updateCalls)
	}
	// stored、getErr 保存非法结论之后的候选，用于确认原结论未被改写。
	stored, getErr := f.service.GetCandidate(ctx, 1, created.ID)
	if getErr != nil || stored.Decision != "" {
		t.Fatalf("非法结论不得改变已存结论: %+v err=%v", stored, getErr)
	}
}

// TestCandidateNotFoundPaths 验证候选不存在或属于其他用户时，读取、删除与结论更新都返回 ErrCandidateNotFound。
func TestCandidateNotFoundPaths(t *testing.T) {
	// f 是未配置 AI 的夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "属于用户 1 的候选")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// getErr 保存读取不存在候选的失败原因。
	_, getErr := f.service.GetCandidate(ctx, 1, 404)
	// deleteErr 保存删除不存在候选的失败原因。
	deleteErr := f.service.DeleteCandidate(ctx, 1, 404)
	// updateErr 保存更新不存在候选结论的失败原因。
	updateErr := f.service.UpdateCandidateDecision(ctx, 1, 404, "buy")
	if !errors.Is(getErr, ErrCandidateNotFound) || !errors.Is(deleteErr, ErrCandidateNotFound) || !errors.Is(updateErr, ErrCandidateNotFound) {
		t.Fatalf("不存在必须返回 ErrCandidateNotFound: get=%v delete=%v update=%v", getErr, deleteErr, updateErr)
	}
	// foreignGetErr 保存跨用户读取的失败原因。
	_, foreignGetErr := f.service.GetCandidate(ctx, 2, created.ID)
	// foreignDeleteErr 保存跨用户删除的失败原因。
	foreignDeleteErr := f.service.DeleteCandidate(ctx, 2, created.ID)
	// foreignUpdateErr 保存跨用户更新结论的失败原因。
	foreignUpdateErr := f.service.UpdateCandidateDecision(ctx, 2, created.ID, "buy")
	if !errors.Is(foreignGetErr, ErrCandidateNotFound) || !errors.Is(foreignDeleteErr, ErrCandidateNotFound) || !errors.Is(foreignUpdateErr, ErrCandidateNotFound) {
		t.Fatalf("跨用户访问必须返回 ErrCandidateNotFound: get=%v delete=%v update=%v", foreignGetErr, foreignDeleteErr, foreignUpdateErr)
	}
}

// TestListAndDeleteCandidates 验证列表只返回本人候选且按创建时间倒序，删除后不可再读。
func TestListAndDeleteCandidates(t *testing.T) {
	// f 是未配置 AI 的夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// first、firstErr 保存第一条候选与失败原因。
	first, firstErr := f.service.AddCandidate(ctx, 1, "第一条")
	// second、secondErr 保存第二条候选与失败原因。
	second, secondErr := f.service.AddCandidate(ctx, 1, "第二条")
	// other、otherErr 保存属于其他用户的候选与失败原因。
	other, otherErr := f.service.AddCandidate(ctx, 2, "别人的候选")
	if firstErr != nil || secondErr != nil || otherErr != nil {
		t.Fatalf("录入失败: %v %v %v", firstErr, secondErr, otherErr)
	}
	// listed、listErr 保存用户 1 的候选列表与失败原因。
	listed, listErr := f.service.ListCandidates(ctx, 1)
	if listErr != nil || len(listed) != 2 {
		t.Fatalf("列表必须只含本人两条候选: %+v err=%v", listed, listErr)
	}
	// index 是当前遍历的列表下标；candidate 保存当前元素。
	for index, candidate := range listed {
		// wantID 是按创建时间倒序、主键倒序排列后该位置应出现的主键。
		wantID := second.ID
		if index == 1 {
			wantID = first.ID
		}
		if candidate.ID != wantID || candidate.UserID != 1 {
			t.Fatalf("列表顺序或归属异常: %+v", listed)
		}
	}
	// ownCount 是用户 1 列表中出现的自有候选数量；other.ID 出现在他人列表之外即证明归属隔离生效。
	if other.ID == 0 || other.UserID != 2 {
		t.Fatalf("他人候选必须独立存在: %+v", other)
	}
	// otherListed、otherListErr 保存用户 2 的候选列表与失败原因。
	otherListed, otherListErr := f.service.ListCandidates(ctx, 2)
	if otherListErr != nil || len(otherListed) != 1 || otherListed[0].ID != other.ID {
		t.Fatalf("他人候选必须只出现在其本人列表: %+v err=%v", otherListed, otherListErr)
	}
	// deleteErr 保存删除失败原因。
	if deleteErr := f.service.DeleteCandidate(ctx, 1, first.ID); deleteErr != nil {
		t.Fatalf("DeleteCandidate: %v", deleteErr)
	}
	// _, getErr 保存删除后的读取失败原因。
	_, getErr := f.service.GetCandidate(ctx, 1, first.ID)
	if !errors.Is(getErr, ErrCandidateNotFound) {
		t.Fatalf("删除后必须不可读: %v", getErr)
	}
}

// TestCandidateRepositoryErrorsPropagate 验证仓储故障原样向上传递，不被降级逻辑吞掉。
func TestCandidateRepositoryErrorsPropagate(t *testing.T) {
	// f 是未配置 AI 的夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// readErr 是模拟的读取故障。
	readErr := errors.New("模拟选品池读取失败")
	f.repo.getErr, f.repo.listErr, f.repo.deleteErr = readErr, readErr, readErr
	// _, getErr 保存读取失败原因。
	_, getErr := f.service.GetCandidate(ctx, 1, 1)
	// _, listErr 保存列表失败原因。
	_, listErr := f.service.ListCandidates(ctx, 1)
	// deleteErr 保存删除失败原因。
	deleteErr := f.service.DeleteCandidate(ctx, 1, 1)
	if !errors.Is(getErr, readErr) || !errors.Is(listErr, readErr) || !errors.Is(deleteErr, readErr) {
		t.Fatalf("仓储故障必须原样传递: get=%v list=%v delete=%v", getErr, listErr, deleteErr)
	}
}

// 编译期确认解析替身满足应用层端口。
var _ CandidateParser = (*fakeCandidateParser)(nil)
