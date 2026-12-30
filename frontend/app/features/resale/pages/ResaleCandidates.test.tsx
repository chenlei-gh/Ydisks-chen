// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { LibraryImageIDPickerComponent } from '../../../../shared/ui/imageSource';
import {
  addResaleCandidate,
  createPurchaseFromCandidate,
  deleteResaleCandidate,
  listResaleCandidates,
  screenResaleCandidate,
  screenResaleCandidatesBatch,
  updateResaleCandidateDecision,
  updateResaleCandidateResaleFloor,
} from '../api';
import { addResaleCandidateWithImages } from '../assistApi';
import type { ResaleCandidate, ResalePurchase, ResaleScreeningEntry, ResaleScreeningResult } from '../types';
import ResaleCandidates from './ResaleCandidates';

vi.mock('../api', /* resaleCandidatesApiMockFactory 提供选品池页面所需的全部接口替身。 */ () => ({
  addResaleCandidate: vi.fn(),
  createPurchaseFromCandidate: vi.fn(),
  deleteResaleCandidate: vi.fn(),
  listResaleCandidates: vi.fn(),
  screenResaleCandidate: vi.fn(),
  screenResaleCandidatesBatch: vi.fn(),
  updateResaleCandidateDecision: vi.fn(),
  updateResaleCandidateResaleFloor: vi.fn(),
}));

vi.mock('../assistApi', /* assistApiMockFactory 提供第十二批候选带图录入接口替身。 */ () => ({
  addResaleCandidateWithImages: vi.fn(),
  adviseResalePricing: vi.fn(),
  denoiseResaleMarketSamples: vi.fn(),
  prefillResaleInspectionVision: vi.fn(),
}));

// listMock 是候选列表请求的可控替身。
const listMock = vi.mocked(listResaleCandidates);
// addMock 是旧版纯文本录入接口替身；录入面板切到带图接口后必须保持零调用。
const addMock = vi.mocked(addResaleCandidate);
// addWithImagesMock 是新版带图候选录入请求的可控替身。
const addWithImagesMock = vi.mocked(addResaleCandidateWithImages);
// decisionMock 是结论保存请求的可控替身。
const decisionMock = vi.mocked(updateResaleCandidateDecision);
// removeMock 是候选删除请求的可控替身。
const removeMock = vi.mocked(deleteResaleCandidate);
// screenMock 是四层筛选请求的可控替身。
const screenMock = vi.mocked(screenResaleCandidate);
// screenBatchMock 是批量四层筛选请求的可控替身；一次点击只对应一次本地批量计算，不产生任何平台请求。
const screenBatchMock = vi.mocked(screenResaleCandidatesBatch);
// createPurchaseMock 是候选转采购请求的可控替身。
const createPurchaseMock = vi.mocked(createPurchaseFromCandidate);
// floorMock 是回收底价保存请求的可控替身。
const floorMock = vi.mocked(updateResaleCandidateResaleFloor);

// parsedCandidate 是解析完整且置信标记齐全的候选；已人工录入回收底价 880 元，来源为转转询价。
const parsedCandidate: ResaleCandidate = {
  id: 8, rawText: 'iPad Pro 11 256G 几乎全新 原装充电器 1200 包邮',
  parsed: {
    category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '原装充电器',
    freeShipping: true, askPrice: '1200.00', askShipping: '0.00', sourceItemId: 'src-9', sourceUrl: 'https://example.invalid/item/9',
    confidence: { brand: 'high', askPriceYuan: 'medium' }, notes: ['需人工核对成色'],
  },
  decision: '', resaleFloorCents: 88000, resaleFloorSource: '转转询价', riskFlags: [], duplicateOf: [], createdAt: 1, updatedAt: 2,
};

// degradedCandidate 是解析降级的候选：要价无法识别、置信为空、notes 标注降级原因；回收底价未录入。
const degradedCandidate: ResaleCandidate = {
  id: 9, rawText: '一段无法解析的原文',
  parsed: {
    category: '', brand: '', model: '', condition: '', accessories: '',
    freeShipping: false, askPrice: '0.00', askShipping: '0.00', sourceItemId: '', sourceUrl: '',
    confidence: {}, notes: ['AI 解析失败：模型不可用', '未配置 AI，需人工填写字段'],
  },
  decision: '', resaleFloorCents: 0, resaleFloorSource: '', riskFlags: [], duplicateOf: [], createdAt: 1, updatedAt: 2,
};

// screening 是校准成功且结论为建议买的四层留痕。
const screening: ResaleScreeningResult = {
  decision: 'buy',
  layers: [
    { layer: 'hard_filter', passed: true, reason: '类目在白名单内', value: '0.00' },
    { layer: 'max_bid', passed: false, reason: '最高可出价无法覆盖成本', value: '-12.50' },
  ],
  expectedPrice: '1999.00', calibrated: true, maxBid: '1500.00', estimatedProfit: '320.00',
  profitPerDay: '40.00', pressureDays: 8, warnings: ['预期售价已按关键词「iPad Pro 11」的行情校准'],
};

// uncalibratedScreening 是未校准且流动性未知的筛选结论，用于验证未知值不会被渲染成确定结论。
const uncalibratedScreening: ResaleScreeningResult = {
  decision: 'watch',
  layers: [{ layer: 'liquidity', passed: true, reason: '流动性未知', value: '0.00' }],
  expectedPrice: '0.00', calibrated: false, maxBid: '0.00', estimatedProfit: '-12.50',
  profitPerDay: '0.00', pressureDays: 0, warnings: [],
};

// batchEntries 是批量筛选按日均毛利降序重排后的带主键结论；候选 #9 流动性未知无法估算，因此被服务端置尾。
const batchEntries: ResaleScreeningEntry[] = [
  { candidateId: 8, result: screening },
  { candidateId: 9, result: uncalibratedScreening },
];

// createdPurchase 是候选转采购成功后服务端返回的采购单；底价由服务端冻结。
const createdPurchase: ResalePurchase = {
  id: 31, candidateId: 8, sourceItemId: 'src-9', sourceUrl: 'https://example.invalid/item/9', title: 'iPad Pro 11',
  category: '平板电脑', conditionNote: '几乎全新', accessories: '原装充电器', buyPrice: '1200.00', buyShipping: '0.00',
  sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00', floorPrice: '144.33', status: 'pending_inspect',
  listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 5, updatedAt: 6,
};

// flaggedCandidate 是命中高运费红旗的候选，用于验证卡片内嵌风险提醒渲染。
const flaggedCandidate: ResaleCandidate = {
  ...parsedCandidate,
  id: 21,
  rawText: 'iPad Pro 11 裸机出 运费800到付',
  riskFlags: [{ ruleId: 'high_shipping', name: '高运费陷阱', excerpt: '运费800' }],
};

// LibraryImageIDPickerStub 是注入选品池的多选图片库选择器替身，回传两张固定主键的实拍图。
const LibraryImageIDPickerStub: LibraryImageIDPickerComponent = ({ open, onClose, onSelect }) => (
  open ? (
    <div>
      <button type="button" onClick={/* callback 向页面回传两张候选实拍图主键。 */ () => onSelect([101, 102])}>回传候选实拍图</button>
      <button type="button" onClick={onClose}>关闭选图器</button>
    </div>
  ) : null
);

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status"。
let alertSpy: ReturnType<typeof vi.spyOn>;
// confirmSpy 在页面仍调用原生确认框时直接抛错，让回归立刻失败；删除确认已改为 role="alertdialog"。
let confirmSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleCandidates 页面组合行为', /* 当前测试组验证选品池首屏、录入校验、结论、筛选、转采购、删除与失败提示。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    listMock.mockResolvedValue([parsedCandidate, degradedCandidate]);
    addMock.mockResolvedValue(parsedCandidate);
    addWithImagesMock.mockResolvedValue({ candidate: parsedCandidate, duplicateOf: [] });
    decisionMock.mockResolvedValue();
    removeMock.mockResolvedValue();
    screenMock.mockResolvedValue(screening);
    screenBatchMock.mockResolvedValue([]);
    createPurchaseMock.mockResolvedValue(createdPurchase);
    floorMock.mockResolvedValue(parsedCandidate);
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
    confirmSpy = vi.spyOn(window, 'confirm').mockImplementation(/* confirmStub 禁止页面使用原生确认框，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生确认框'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('首屏加载成功后展示解析字段、置信标记与待核对提示', /* 当前回调验证原文是唯一事实来源且解析结果只作辅助。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('选品池')).toBeTruthy();
    expect(screen.getByText('Apple iPad Pro 11')).toBeTruthy();
    expect(screen.getByText('¥1200.00')).toBeTruthy();
    expect(screen.getByText('卖家标注包邮')).toBeTruthy();
    expect(screen.getByText('解析置信：品牌：高、要价：中')).toBeTruthy();
    expect(screen.getByText('⚠ 需人工核对成色')).toBeTruthy();
  });

  test('解析降级的候选展示无法识别与降级原因而不是零元要价', /* 当前回调验证降级录入不会被误读为免费或包邮。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('未识别品牌 未识别型号')).toBeTruthy();
    expect(screen.getByText('未能识别')).toBeTruthy();
    expect(screen.getByText('未标注包邮（需人工核对）')).toBeTruthy();
    expect(screen.getByText('⚠ AI 解析失败：模型不可用')).toBeTruthy();
    expect(screen.getByText('⚠ 未配置 AI，需人工填写字段')).toBeTruthy();
  });

  test('原文为空或超长时拦截录入并提示用户', /* 当前回调验证必填与上限校验在发起请求前完成。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
    expect(screen.getByRole('status').textContent).toContain('请粘贴卖家的标题、描述或聊天记录');
    expect(addMock).not.toHaveBeenCalled();
    expect(addWithImagesMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('卖家原文'), { target: { value: 'a'.repeat(20001) } });
    fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
    expect(screen.getByRole('status').textContent).toContain('候选原文超过 20000 字符上限');
    expect(addMock).not.toHaveBeenCalled();
    expect(addWithImagesMock).not.toHaveBeenCalled();
  });

  test('录入成功后提交去除首尾空白的原文并清空输入', /* 当前回调验证原文按服务端口径归一且不重复提交。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('卖家原文'), { target: { value: '  iPad Pro 11 几乎全新  ' } });
    fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));

    await waitFor(/* addAssertion 等待录入请求完成。 */ () => expect(addWithImagesMock).toHaveBeenCalledTimes(1));
    expect(addWithImagesMock).toHaveBeenCalledWith('iPad Pro 11 几乎全新', [], expect.anything());
    expect(addMock).not.toHaveBeenCalled();
    await waitFor(/* clearAssertion 等待输入框清空。 */ () => expect((screen.getByLabelText('卖家原文') as HTMLTextAreaElement).value).toBe(''));
    await waitFor(/* refreshAssertion 等待录入后候选列表刷新完成。 */ () => expect(listMock).toHaveBeenCalledTimes(2));
  });

  test('录入失败时保留原文并提示原因', /* 当前回调验证服务端校验错误不会静默清空用户输入。 */ async () => {
    addWithImagesMock.mockRejectedValueOnce(new Error('原文不能为空'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('卖家原文'), { target: { value: 'iPad Pro 11' } });
    fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));

    await waitFor(/* noticeAssertion 等待录入失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('录入候选失败：原文不能为空'));
    expect((screen.getByLabelText('卖家原文') as HTMLTextAreaElement).value).toBe('iPad Pro 11');
    expect(addMock).not.toHaveBeenCalled();
  });

  test('带图录入遇到疑似重复只强提醒不阻断，并在候选卡片展示红旗信号', /* 当前回调验证带图提交参数、重复提醒文案与风险面板透传。 */ async () => {
    listMock
      .mockResolvedValueOnce([parsedCandidate, degradedCandidate])
      .mockResolvedValue([parsedCandidate, flaggedCandidate]);
    addWithImagesMock.mockResolvedValueOnce({ candidate: flaggedCandidate, duplicateOf: [3, 5] });
    render(<ResaleCandidates libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // entryPanel 是页面内嵌的候选录入面板区块，用于把按钮点击限定在录入区域内。
    const entryPanel = screen.getByLabelText('录入候选');
    fireEvent.change(within(entryPanel).getByLabelText('卖家原文'), { target: { value: '  iPad Pro 11 裸机出 运费800到付  ' } });
    fireEvent.click(within(entryPanel).getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传候选实拍图' }));
    expect(within(entryPanel).getByText('已选主键：101、102')).toBeTruthy();
    fireEvent.click(within(entryPanel).getByRole('button', { name: '录入并解析' }));

    await waitFor(/* noticeAssertion 等待疑似重复提醒出现。 */ () => {
      expect(screen.getByRole('status').textContent).toContain('已录入候选 #21，疑似与候选 #3、#5 重复（仅提醒，未阻断录入）');
    });
    expect(addWithImagesMock).toHaveBeenCalledWith('iPad Pro 11 裸机出 运费800到付', [101, 102], expect.anything());
    expect(addMock).not.toHaveBeenCalled();
    await waitFor(/* refreshAssertion 等待录入后候选列表刷新完成。 */ () => expect(listMock).toHaveBeenCalledTimes(2));

    await waitFor(/* riskPanelAssertion 等待新候选卡片上的风险提醒渲染。 */ () => {
      expect(screen.getByLabelText('候选风险提醒').textContent).toContain('高运费陷阱');
    });
    // riskPanel 是刷新后候选卡片内嵌的风险提醒区块。
    const riskPanel = screen.getByLabelText('候选风险提醒');
    expect(riskPanel.textContent).toContain('「运费800」');
    expect(riskPanel.textContent).toContain('不构成真伪结论');
  });

  test('仅选实拍图也可录入并在失败时同时保留原文与图片选择', /* 当前回调验证纯图录入路径与失败草稿保留。 */ async () => {
    addWithImagesMock.mockRejectedValueOnce(new Error('图片不存在或不属于当前账号'));
    render(<ResaleCandidates libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // entryPanel 是页面内嵌的候选录入面板区块，用于核对失败后草稿是否完整保留。
    const entryPanel = screen.getByLabelText('录入候选');
    fireEvent.change(within(entryPanel).getByLabelText('卖家原文'), { target: { value: '背面序列号截图' } });
    fireEvent.click(within(entryPanel).getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传候选实拍图' }));
    fireEvent.click(within(entryPanel).getByRole('button', { name: '录入并解析' }));

    await waitFor(/* noticeAssertion 等待图片归属失败提示出现。 */ () => {
      expect(screen.getByRole('status').textContent).toContain('录入候选失败：图片不存在或不属于当前账号');
    });
    expect(addWithImagesMock).toHaveBeenCalledWith('背面序列号截图', [101, 102], expect.anything());
    expect((within(entryPanel).getByLabelText('卖家原文') as HTMLTextAreaElement).value).toBe('背面序列号截图');
    expect(within(entryPanel).getByText('已选主键：101、102')).toBeTruthy();
  });

  test('筛选成功后展示四层留痕、负值金额与校准来源警示', /* 当前回调验证留痕完整可核对且负值保留符号。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '四层筛选' })[0]);
    await waitFor(/* screenAssertion 等待筛选请求完成。 */ () => expect(screenMock).toHaveBeenCalledWith(8, expect.anything()));

    expect(screen.getByText('四层筛选结论：建议买')).toBeTruthy();
    expect(screen.getByText('¥1999.00')).toBeTruthy();
    expect(screen.getByText('¥1500.00')).toBeTruthy();
    expect(screen.getByText('¥320.00')).toBeTruthy();
    expect(screen.getByText('8 天')).toBeTruthy();
    expect(screen.getByText('日均毛利：¥40.00/天')).toBeTruthy();
    expect(screen.getByText('硬过滤')).toBeTruthy();
    // maxBidLabels 是同名文本「最高可出价」的两处渲染：面板字段名与 max_bid 层徽标，按 DOM 顺序区分。
    const maxBidLabels = screen.getAllByText('最高可出价');
    expect(maxBidLabels).toHaveLength(2);
    expect(maxBidLabels.map(/* node 是其中一处渲染节点。 */ node => node.tagName)).toEqual(['DT', 'SPAN']);
    expect(screen.getByText('类目在白名单内（¥0.00）')).toBeTruthy();
    expect(screen.getByText('最高可出价无法覆盖成本（-¥12.50）')).toBeTruthy();
    expect(screen.getByText('⚠ 预期售价已按关键词「iPad Pro 11」的行情校准')).toBeTruthy();
  });

  test('未校准且流动性未知时展示未校准与无法估算', /* 当前回调验证未知值不会被渲染成真实定价或零压货成本。 */ async () => {
    screenMock.mockResolvedValue(uncalibratedScreening);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '四层筛选' })[0]);
    await waitFor(/* screenAssertion 等待筛选请求完成。 */ () => expect(screenMock).toHaveBeenCalledWith(8, expect.anything()));

    expect(screen.getByText('四层筛选结论：观察')).toBeTruthy();
    expect(screen.getByText('未校准')).toBeTruthy();
    expect(screen.getByText('流动性未知')).toBeTruthy();
    expect(screen.getByText('日均毛利：无法估算')).toBeTruthy();
    expect(screen.getByText('-¥12.50')).toBeTruthy();
  });

  test('筛选失败时提示原因且不展示留痕', /* 当前回调验证失败不会渲染出空白的筛选面板。 */ async () => {
    screenMock.mockRejectedValueOnce(new Error('候选商品不存在'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '四层筛选' })[0]);
    await waitFor(/* noticeAssertion 等待筛选失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('筛选候选失败：候选商品不存在'));
    expect(screen.queryByText('四层筛选结论：建议买')).toBeNull();
  });

  test('切换结论把选择值下推服务端而不是本地改写', /* 当前回调验证结论由服务端保存。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getAllByLabelText('筛选结论')[0], { target: { value: 'watch' } });
    await waitFor(/* decisionAssertion 等待结论保存请求完成。 */ () => expect(decisionMock).toHaveBeenCalledWith(8, 'watch', expect.anything()));
    expect(listMock).toHaveBeenCalledTimes(2);
  });

  test('结论保存失败时提示原因', /* 当前回调验证服务端校验错误可展示给用户。 */ async () => {
    decisionMock.mockRejectedValueOnce(new Error('结论取值非法'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getAllByLabelText('筛选结论')[0], { target: { value: 'pass' } });
    await waitFor(/* noticeAssertion 等待结论保存失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('保存结论失败：结论取值非法'));
  });

  test('转采购按候选主键提交且不携带覆盖值', /* 当前回调验证买入价与底价由服务端给出，页面不代为指定。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // purchaseButtons 是每条候选各一个的转采购入口。
    const purchaseButtons = screen.getAllByRole('button', { name: '转采购' });
    expect(purchaseButtons).toHaveLength(2);
    fireEvent.click(purchaseButtons[0]);

    await waitFor(/* purchaseAssertion 等待转采购请求完成。 */ () => expect(createPurchaseMock).toHaveBeenCalledTimes(1));
    expect(createPurchaseMock).toHaveBeenCalledWith(8, undefined, expect.anything());
    await waitFor(/* noticeAssertion 等待成功提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('已由候选 #8 创建采购单'));
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('转采购失败时在页内提示原因', /* 当前回调验证候选不存在不会被当成创建成功。 */ async () => {
    createPurchaseMock.mockRejectedValueOnce(new Error('候选不存在'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '转采购' })[0]);
    await waitFor(/* noticeAssertion 等待失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('转采购失败：候选不存在'));
  });

  test('转采购进行中时全部变更入口同时禁用', /* 当前回调验证连点不会建出两张采购单。 */ async () => {
    // resolvePurchase 控制转采购请求的完成时机。
    let resolvePurchase: (value: ResalePurchase) => void = () => undefined;
    // pendingPurchase 是挂起中的转采购请求。
    const pendingPurchase = new Promise<ResalePurchase>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolvePurchase = resolve; });
    createPurchaseMock.mockReturnValueOnce(pendingPurchase);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '转采购' })[0]);
    // busyButtons 是变更在飞期间全部候选卡上的转采购入口；进行中状态是页面级的，所有入口都应同时禁用。
    const busyButtons = screen.getAllByRole('button', { name: '转采购' }) as HTMLButtonElement[];
    expect(busyButtons).toHaveLength(2);
    expect(busyButtons.every(/* button 是其中一个转采购入口，用于核对是否已全部禁用。 */ button => button.disabled)).toBe(true);
    fireEvent.click(busyButtons[0]);
    expect(createPurchaseMock).toHaveBeenCalledTimes(1);

    await waitFor(/* settleAssertion 等待转采购请求落地。 */ async () => {
      resolvePurchase(createdPurchase);
      await pendingPurchase;
    });
    await waitFor(/* idleAssertion 等待入口恢复可点击。 */ () => expect((screen.getAllByRole('button', { name: '转采购' })[0] as HTMLButtonElement).disabled).toBe(false));
  });

  test('删除候选需要确认框确认后才发起删除请求', /* 当前回调验证取消确认不会删除任何记录。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    // confirmDialog 是删除二次确认框；确认前不得发起任何删除请求。
    const confirmDialog = screen.getByRole('alertdialog');
    expect(confirmDialog.textContent).toContain('确定删除这条候选吗？删除后无法恢复。');
    expect(removeMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(removeMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    fireEvent.click(screen.getByRole('button', { name: '确认删除候选' }));
    await waitFor(/* deleteAssertion 等待确认后的删除请求完成。 */ () => expect(removeMock).toHaveBeenCalledWith(8, expect.anything()));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  test('删除候选失败时关闭确认框并提示原因', /* 当前回调验证确认框不会在请求失败后卡住页面。 */ async () => {
    removeMock.mockRejectedValueOnce(new Error('候选商品不存在'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '删除' })[0]);
    fireEvent.click(screen.getByRole('button', { name: '确认删除候选' }));

    await waitFor(/* noticeAssertion 等待删除失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('删除候选失败：候选商品不存在'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  test('候选列表为空时展示空态占位而不是空白页面', /* 当前回调验证空列表不会被当成加载失败。 */ async () => {
    listMock.mockResolvedValue([]);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    await waitFor(/* emptyAssertion 等待空态占位出现。 */ () => expect(screen.getByText('选品池还是空的，先粘贴一条卖家原文试试。')).toBeTruthy());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('候选列表加载失败时展示错误横幅而不是静默空白', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    listMock.mockRejectedValueOnce(new Error('网络错误'));
    render(<ResaleCandidates />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('网络错误'));
    expect(screen.getByText('选品池还是空的，先粘贴一条卖家原文试试。')).toBeTruthy();
  });

  test('未录入回收底价的候选展示未录入而不是零元', /* 当前回调验证库里 0 分不会被渲染成零元底价。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // floorCells 是两张卡片各一个的回收底价展示单元格（字段名节点的下一个兄弟），按 DOM 顺序对应候选 #8 与 #9。
    // 只断言该单元格而不做全页断言：降级候选的卖家运费本身就是 ¥0.00，全页查 ¥0.00 会误命中无关字段。
    const floorCells = screen.getAllByText('回收底价').map(/* label 是其中一个回收底价字段名节点。 */ label => label.nextElementSibling?.textContent);
    expect(floorCells).toEqual(['¥880.00', '未录入回收底价']);
    expect(screen.getByText('回收底价来源：转转询价')).toBeTruthy();
  });

  test('录入回收底价按元换算成分提交并在成功后收起表单', /* 当前回调验证金额换算与请求参数。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    // openButtons 是两张卡片各一个的底价录入入口；第二个对应未录入的降级候选。
    const openButtons = screen.getAllByRole('button', { name: '录入回收底价' });
    expect(openButtons).toHaveLength(1);
    fireEvent.click(openButtons[0]);

    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: ' ¥660.5 ' } });
    fireEvent.change(screen.getByLabelText('底价来源说明'), { target: { value: '  线下询价  ' } });
    fireEvent.click(screen.getByRole('button', { name: '保存回收底价' }));

    // floorAssertion 等待底价保存请求完成；660.5 元必须换算成 66050 分，来源说明原样提交由服务端裁剪。
    await waitFor(/* floorAssertion 等待底价保存请求完成。 */ () => expect(floorMock).toHaveBeenCalledWith(9, 66050, '  线下询价  ', expect.anything()));
    await waitFor(/* collapseAssertion 等待表单收起。 */ () => expect(screen.queryByLabelText('回收底价（元）')).toBeNull());
    expect(screen.getByRole('status').textContent).toContain('已保存候选 #9 的回收底价');
    expect(listMock).toHaveBeenCalledTimes(2);
  });

  test('留空金额保存即清空底价与来源说明', /* 当前回调验证清空语义与文案。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '修改回收底价' }));
    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '保存回收底价' }));

    await waitFor(/* clearAssertion 等待清空请求完成。 */ () => expect(floorMock).toHaveBeenCalledWith(8, 0, '转转询价', expect.anything()));
    expect(screen.getByRole('status').textContent).toContain('已清空候选 #8 的回收底价');
  });

  test('金额格式非法时拦截提交并提示而不发起请求', /* 当前回调验证非法输入不会发出必然被拒的请求。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '录入回收底价' }));
    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: '-12.34' } });
    fireEvent.click(screen.getByRole('button', { name: '保存回收底价' }));

    expect(screen.getByRole('status').textContent).toContain('回收底价格式不正确：请填写非负金额，最多两位小数');
    expect(floorMock).not.toHaveBeenCalled();
    expect(screen.getByLabelText('回收底价（元）')).toBeTruthy();
  });

  test('取消录入丢弃草稿且不发起任何请求', /* 当前回调验证取消不改变服务端事实。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '录入回收底价' }));
    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: '999' } });
    fireEvent.click(screen.getByRole('button', { name: '取消录入' }));

    expect(screen.queryByLabelText('回收底价（元）')).toBeNull();
    expect(floorMock).not.toHaveBeenCalled();
    expect(screen.getAllByText('未录入回收底价')).toHaveLength(1);
  });

  test('保存失败时提示原因并保留草稿以便改正后重试', /* 当前回调验证失败不会静默丢弃用户输入。 */ async () => {
    floorMock.mockRejectedValueOnce(new Error('回收底价不能为负'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '录入回收底价' }));
    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: '660' } });
    fireEvent.click(screen.getByRole('button', { name: '保存回收底价' }));

    await waitFor(/* failureAssertion 等待失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('保存回收底价失败：回收底价不能为负'));
    expect((screen.getByLabelText('回收底价（元）') as HTMLInputElement).value).toBe('660');
    expect(listMock).toHaveBeenCalledTimes(1);
  });

  test('展开另一条候选的录入表单不影响已展开候选的草稿', /* 当前回调验证切换候选不会串草稿。 */ async () => {
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '录入回收底价' }));
    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: '111' } });
    fireEvent.click(screen.getByRole('button', { name: '修改回收底价' }));

    // amountInputs 是两张卡片同时展开的金额输入框，按 DOM 顺序对应候选 #8 与 #9；
    // 新表单必须用服务端值 880.00 初始化，已展开的 #9 草稿必须仍是 111。
    const amountInputs = screen.getAllByLabelText('回收底价（元）') as HTMLInputElement[];
    expect(amountInputs.map(/* input 是其中一张卡片的金额输入框。 */ input => input.value)).toEqual(['880.00', '111']);
    expect(floorMock).not.toHaveBeenCalled();
  });

  test('底价保存进行中时晚到响应不会覆盖更新后的列表', /* 当前回调验证变更期间不刷新列表、落地后才刷新一次。 */ async () => {
    // resolveFloor 控制底价保存请求的完成时机。
    let resolveFloor: (value: ResaleCandidate) => void = () => undefined;
    // pendingFloor 是挂起中的底价保存请求。
    const pendingFloor = new Promise<ResaleCandidate>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveFloor = resolve; });
    floorMock.mockReturnValueOnce(pendingFloor);
    // updatedCandidate 是刷新后列表返回的新事实：底价已被服务端改写为 700 元。
    const updatedCandidate: ResaleCandidate = { ...parsedCandidate, resaleFloorCents: 70000, resaleFloorSource: '新询价' };
    // 首屏与变更后的唯一刷新各消费一个 once；不得依赖 beforeEach 的默认列表，否则首屏就会读到变更后的事实。
    listMock.mockResolvedValueOnce([parsedCandidate, degradedCandidate]).mockResolvedValueOnce([updatedCandidate, degradedCandidate]);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '修改回收底价' }));
    fireEvent.change(screen.getByLabelText('回收底价（元）'), { target: { value: '700' } });
    fireEvent.click(screen.getByRole('button', { name: '保存回收底价' }));

    // busyButtons 是在飞期间全部卡片的保存入口；进行中状态是页面级的，所有入口都应同时禁用。
    const busyButtons = screen.getAllByRole('button', { name: '保存回收底价' }) as HTMLButtonElement[];
    expect(busyButtons.every(/* button 是其中一个保存入口，用于核对是否已全部禁用。 */ button => button.disabled)).toBe(true);
    expect(listMock).toHaveBeenCalledTimes(1);

    await waitFor(/* settleAssertion 等待底价请求落地。 */ async () => {
      resolveFloor(updatedCandidate);
      await pendingFloor;
    });
    // lateAssertion 等待落地后的唯一一次刷新把新事实写入页面；旧值 ¥880.00 必须被替换。
    await waitFor(/* lateAssertion 等待落地后的唯一一次刷新写入新事实。 */ () => expect(screen.getByText('¥700.00')).toBeTruthy());
    expect(screen.queryByText('¥880.00')).toBeNull();
    expect(listMock).toHaveBeenCalledTimes(2);
  });

  test('批量筛选一次提交全部主键并在独立面板展示排序且候选列表顺序不变', /* 当前回调验证排序结果只在独立面板呈现，候选列表顺序是用户扫读依据、不得重排。 */ async () => {
    screenBatchMock.mockResolvedValue(batchEntries);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    await waitFor(/* batchAssertion 等待批量筛选请求完成。 */ () => expect(screenBatchMock).toHaveBeenCalledWith([8, 9], expect.anything()));

    // rankingPanel 是批量筛选排序面板；它与候选卡片是并列的两个区域，排序只在这里呈现。
    const rankingPanel = screen.getByLabelText('批量筛选排序');
    expect(within(rankingPanel).getByText('按日均毛利从高到低排列；日均毛利无法估算的条目排在末尾。候选列表顺序不变。')).toBeTruthy();
    // rankedItems 是面板内的排序条目，按服务端给出的日均毛利降序排列。
    const rankedItems = within(rankingPanel).getAllByRole('listitem');
    expect(rankedItems).toHaveLength(2);
    expect(rankedItems[0].textContent).toContain('候选 #8');
    expect(rankedItems[0].textContent).toContain('建议买');
    expect(rankedItems[0].textContent).toContain('¥40.00/天');
    expect(rankedItems[1].textContent).toContain('候选 #9');
    expect(rankedItems[1].textContent).toContain('观察');
    expect(rankedItems[1].textContent).toContain('无法估算');

    // cardHeadings 是候选卡片标题，按 DOM 顺序对应候选 #8 与 #9；批量筛选不得让它们交换位置。
    const cardHeadings = screen.getAllByRole('heading', { level: 3 }).map(/* heading 是其中一张候选卡片的标题。 */ heading => heading.textContent);
    expect(cardHeadings).toEqual(['Apple iPad Pro 11', '未识别品牌 未识别型号']);
    expect(screen.getByRole('status').textContent).toContain('已批量筛选 2 条候选');
    expect(listMock).toHaveBeenCalledTimes(2);
  });

  test('批量筛选按候选主键把留痕写回每张卡片', /* 当前回调验证响应顺序已重排，写回必须按主键对应而不是按位置对应。 */ async () => {
    screenBatchMock.mockResolvedValue([{ candidateId: 9, result: uncalibratedScreening }, { candidateId: 8, result: screening }]);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    await waitFor(/* firstTraceAssertion 等待候选 #8 的留痕写回。 */ () => expect(screen.getByText('四层筛选结论：建议买')).toBeTruthy());
    expect(screen.getByText('四层筛选结论：观察')).toBeTruthy();
    expect(screen.getByText('日均毛利：¥40.00/天')).toBeTruthy();
    expect(screen.getByText('日均毛利：无法估算')).toBeTruthy();
  });

  test('选品池为空时不发起批量筛选请求并提示先录入', /* 当前回调验证空列表的批量请求必然为空，必须在发起前就拦下。 */ async () => {
    listMock.mockResolvedValue([]);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    expect(screen.getByRole('status').textContent).toContain('选品池里还没有候选，先录入一条再批量筛选');
    expect(screenBatchMock).not.toHaveBeenCalled();
    expect(screen.queryByLabelText('批量筛选排序')).toBeNull();
  });

  test('批量筛选失败时提示原因且不渲染排序面板', /* 当前回调验证失败不会渲染出空白的排序面板。 */ async () => {
    screenBatchMock.mockRejectedValueOnce(new Error('候选 #9 不存在'));
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    await waitFor(/* noticeAssertion 等待批量失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('批量筛选失败：候选 #9 不存在'));
    expect(screen.queryByLabelText('批量筛选排序')).toBeNull();
    expect(screenBatchMock).toHaveBeenCalledTimes(1);
  });

  test('批量筛选在飞期间按钮禁用且不发出第二个批量请求', /* 当前回调验证连点不会重复提交同一批主键。 */ async () => {
    // resolveBatch 控制批量筛选请求的完成时机。
    let resolveBatch: (value: ResaleScreeningEntry[]) => void = () => undefined;
    // pendingBatch 是挂起中的批量筛选请求。
    const pendingBatch = new Promise<ResaleScreeningEntry[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveBatch = resolve; });
    screenBatchMock.mockReturnValueOnce(pendingBatch);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    // batchButton 是页面级的批量筛选入口；在飞期间必须禁用，源头阻断第二个请求。
    const batchButton = screen.getByRole('button', { name: '一键筛选全部候选' }) as HTMLButtonElement;
    expect(batchButton.disabled).toBe(true);
    fireEvent.click(batchButton);
    expect(screenBatchMock).toHaveBeenCalledTimes(1);

    await waitFor(/* settleAssertion 等待批量请求落地。 */ async () => {
      resolveBatch(batchEntries);
      await pendingBatch;
    });
    await waitFor(/* panelAssertion 等待排序面板出现。 */ () => expect(screen.getByLabelText('批量筛选排序')).toBeTruthy());
    expect((screen.getByRole('button', { name: '一键筛选全部候选' }) as HTMLButtonElement).disabled).toBe(false);
  });

  test('默认隐藏已放弃候选且本地开关切换不新增列表请求', /* 当前回调验证建议买、观察与未筛选候选始终保留，放弃候选只在勾选后渲染。 */ async () => {
    // buyCandidate 是建议买候选，用于验证非归档结论不被隐藏。
    const buyCandidate: ResaleCandidate = { ...parsedCandidate, id: 81, decision: 'buy', parsed: { ...parsedCandidate.parsed, model: '建议买型号' } };
    // watchCandidate 是观察候选，用于验证非归档结论不被隐藏。
    const watchCandidate: ResaleCandidate = { ...parsedCandidate, id: 82, decision: 'watch', parsed: { ...parsedCandidate.parsed, model: '观察型号' } };
    // undecidedCandidate 是尚未记录筛选结论的候选，空串决策必须继续展示。
    const undecidedCandidate: ResaleCandidate = { ...parsedCandidate, id: 83, decision: '', parsed: { ...parsedCandidate.parsed, model: '未筛选型号' } };
    // passedCandidate 是结论为放弃的候选，默认隐藏且勾选后显示。
    const passedCandidate: ResaleCandidate = { ...parsedCandidate, id: 84, decision: 'pass', parsed: { ...parsedCandidate.parsed, model: '已放弃型号' } };
    listMock.mockResolvedValue([buyCandidate, watchCandidate, undecidedCandidate, passedCandidate]);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待四类候选完成首屏读取。 */ () => expect(screen.getByText('Apple 建议买型号')).toBeTruthy());

    // passedVisibility 是放弃候选的本地可见性开关，初始必须未勾选。
    const passedVisibility = screen.getByLabelText('显示已放弃候选') as HTMLInputElement;
    expect(passedVisibility.checked).toBe(false);
    expect(screen.getByText('Apple 观察型号')).toBeTruthy();
    expect(screen.getByText('Apple 未筛选型号')).toBeTruthy();
    expect(screen.queryByText('Apple 已放弃型号')).toBeNull();
    expect(listMock).toHaveBeenCalledTimes(1);

    fireEvent.click(passedVisibility);
    expect(passedVisibility.checked).toBe(true);
    expect(screen.getByText('Apple 已放弃型号')).toBeTruthy();
    expect(listMock).toHaveBeenCalledTimes(1);

    fireEvent.click(passedVisibility);
    expect(passedVisibility.checked).toBe(false);
    expect(screen.queryByText('Apple 已放弃型号')).toBeNull();
    expect(screen.getByText('Apple 建议买型号')).toBeTruthy();
    expect(screen.getByText('Apple 观察型号')).toBeTruthy();
    expect(screen.getByText('Apple 未筛选型号')).toBeTruthy();
    expect(listMock).toHaveBeenCalledTimes(1);
  });

  test('再次批量筛选覆盖上一次排序结果而不是叠加', /* 当前回调验证面板只呈现最近一次批量结论，否则新旧排序会混在一起无法判读。 */ async () => {
    screenBatchMock.mockResolvedValueOnce(batchEntries).mockResolvedValueOnce([{ candidateId: 9, result: uncalibratedScreening }]);
    render(<ResaleCandidates />);
    await waitFor(/* loadAssertion 等待候选列表首屏请求完成。 */ () => expect(listMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    await waitFor(/* firstPanelAssertion 等待首次排序面板出现。 */ () => expect(screen.getByText('候选 #8')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: '一键筛选全部候选' }));
    await waitFor(/* secondNoticeAssertion 等待第二次批量筛选完成。 */ () => expect(screen.getByRole('status').textContent).toContain('已批量筛选 2 条候选'));
    // secondPanel 是覆盖后的排序面板；上一次结果必须被整体替换而不是追加。
    const secondPanel = screen.getByLabelText('批量筛选排序');
    expect(within(secondPanel).getAllByRole('listitem')).toHaveLength(1);
    expect(screen.queryByText('候选 #8')).toBeNull();
    expect(screen.getByText('候选 #9')).toBeTruthy();
    expect(screenBatchMock).toHaveBeenCalledTimes(2);
  });
});
