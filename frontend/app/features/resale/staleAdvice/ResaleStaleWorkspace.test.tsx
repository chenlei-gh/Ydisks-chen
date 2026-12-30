// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import type { ResalePressure } from '../types';
import {
  getManagedRepricePolicies,
  getManagedRepriceSettings,
  putManagedRepriceSettings,
  requestResaleCopyAdvice,
  requestResaleStaleAdvice,
  resetManagedRepriceCircuit,
  runManagedRepriceOnce,
  upsertManagedRepricePolicy,
} from './staleAdviceApi';
import { ResaleStaleWorkspace } from './ResaleStaleWorkspace';
import type { StaleCopyAdvice, StaleLadderAdvice, StaleManagedPolicy } from './staleAdviceTypes';

vi.mock('./staleAdviceApi', () => ({
  getManagedRepricePolicies: vi.fn(),
  getManagedRepriceSettings: vi.fn(),
  putManagedRepriceSettings: vi.fn(),
  requestResaleCopyAdvice: vi.fn(),
  requestResaleStaleAdvice: vi.fn(),
  resetManagedRepriceCircuit: vi.fn(),
  runManagedRepriceOnce: vi.fn(),
  upsertManagedRepricePolicy: vi.fn(),
}));

// getSettingsMock 是托管设置读取替身。
const getSettingsMock = vi.mocked(getManagedRepriceSettings);
// putSettingsMock 是托管开关写入替身。
const putSettingsMock = vi.mocked(putManagedRepriceSettings);
// getPoliciesMock 是白名单读取替身。
const getPoliciesMock = vi.mocked(getManagedRepricePolicies);
// upsertPolicyMock 是白名单写入替身。
const upsertPolicyMock = vi.mocked(upsertManagedRepricePolicy);
// resetCircuitMock 是熔断复位替身。
const resetCircuitMock = vi.mocked(resetManagedRepriceCircuit);
// runOnceMock 是单轮托管执行替身。
const runOnceMock = vi.mocked(runManagedRepriceOnce);
// staleApiMock 是调价参谋生成替身。
const staleApiMock = vi.mocked(requestResaleStaleAdvice);
// copyApiMock 是换题文案生成替身。
const copyApiMock = vi.mocked(requestResaleCopyAdvice);

// pressuresFixture 是两条压货商品样本，冻结底价位于 advice.floorPrice。
const pressuresFixture: ResalePressure[] = [
  {
    purchaseId: 12, title: '不锈钢保温杯', category: '家居', listedCookieId: 'acc-1', listedItemId: 'item-9',
    listedAt: 1700000000,
    advice: {
      pressureDays: 10, thresholdDays: 7, overDays: 3, expectedPrice: '160.00',
      floorPrice: '110.00', suggestedPrice: '140.00', actualDrop: '20.00', reason: '压货超期',
    },
  },
  {
    purchaseId: 13, title: '机械键盘套件', category: '数码', listedCookieId: 'acc-2', listedItemId: 'item-10',
    listedAt: 1700001000,
    advice: {
      pressureDays: 15, thresholdDays: 7, overDays: 8, expectedPrice: '320.00',
      floorPrice: '260.00', suggestedPrice: '290.00', actualDrop: '30.00', reason: '压货超期',
    },
  },
];

// policyEnabledFixture 是启用中的白名单策略。
const policyEnabledFixture: StaleManagedPolicy = {
  id: 5, purchaseId: 12, cookieId: 'acc-1', itemId: 'item-9', title: '不锈钢保温杯',
  minPrice: '120.00', currentPrice: '150.00', floorPrice: '110.00', effectiveFloor: '120.00',
  maxSingleDropBps: 300, minIntervalDays: 3, enabled: true, circuitOpen: true,
  polishEnabled: false, lastPolishAt: 0, lastPolishDate: '', createdAt: 1699999000, updatedAt: 1700000000,
};

// policyPausedFixture 是已暂停的白名单策略。
const policyPausedFixture: StaleManagedPolicy = {
  ...policyEnabledFixture, id: 6, purchaseId: 13, title: '机械键盘套件', enabled: false,
};

// staleAdviceFixture 是包含三档阶梯且第三档触底的 AI 调价建议样本。
const staleAdviceFixture: StaleLadderAdvice = {
  purchaseId: 12, referencePrice: '150.00', floorPrice: '110.00', effectiveFloor: '115.00',
  anchorPrice: '148.00', sampleCount: 12, buyerMaxOffer: '145.00', pressureDays: 10,
  mode: 'robust_ladder', canReprice: true,
  rungs: [
    { level: 1, afterDays: 3, targetPrice: '145.50', discountBps: 300, floorHit: false },
    { level: 2, afterDays: 7, targetPrice: '138.00', discountBps: 800, floorHit: false },
    { level: 3, afterDays: 14, targetPrice: '115.00', discountBps: 2333, floorHit: true },
  ],
  polishEnabled: false, lastPolishAt: 0, lastPolishDate: '',
  summary: '参考价 150.00 元，建议按三档阶梯小幅调价。',
  textSource: 'ai', aiNote: '',
};

// copyAdviceFixture 是规则降级且含瑕疵说明的换题建议样本。
const copyAdviceFixture: StaleCopyAdvice = {
  purchaseId: 12, title: '九成新保温杯 便携大容量', description: '通勤适用。\n【瑕疵说明】杯底划痕，不影响使用。',
  originalTitle: '保温杯 闲置出', originalFlaw: '杯底划痕，不影响使用。', flawPreserved: true,
  textSource: 'rule', aiNote: 'AI 文案含未授权价格已规则回退', writebackAvailable: false, buyerTopicCount: 4,
};

beforeEach(() => /* 每个用例前重置替身并给出默认安全返回值（无自动建议调用）。 */ {
  vi.resetAllMocks();
  getSettingsMock.mockResolvedValue({
    enabled: false,
    circuits: [{
      cookieId: 'acc-1', circuitOpen: true, reason: '平台回读价格不一致', triggerPurchaseId: 12,
      trippedAt: 1767000000, resetAt: 0, updatedAt: 1767000100,
    }],
  });
  getPoliciesMock.mockResolvedValue([policyEnabledFixture, policyPausedFixture]);
  putSettingsMock.mockImplementation(/* enabled 是开关目标布尔值，回显为已保存结果。 */ async enabled => ({
    enabled,
    circuits: [],
  }));
  upsertPolicyMock.mockImplementation(/* input 是提交的白名单参数，合并回样本策略返回。 */ async input => ({
    ...policyEnabledFixture, purchaseId: input.purchaseId, minPrice: input.minPrice,
    maxSingleDropBps: input.maxSingleDropBps, minIntervalDays: input.minIntervalDays, enabled: input.enabled,
  }));
  resetCircuitMock.mockResolvedValue({
    cookieId: 'acc-1', circuitOpen: false, reason: '平台回读价格不一致', triggerPurchaseId: 12,
    trippedAt: 1767000000, resetAt: 1767000500, updatedAt: 1767000500,
  });
  runOnceMock.mockResolvedValue({
    startedAt: 1767000000, finishedAt: 1767000005, attempted: false, scannedPolicies: 1, skippedLocal: 1,
    policyId: 0, purchaseId: 0, cookieId: '', itemId: '', status: 'skipped', targetPrice: '0.00',
    beforePrice: '0.00', afterPrice: '0.00', reason: '托管全局开关未开启', circuitTripped: false, notified: false,
  });
});

afterEach(() => /* 清理 DOM。 */ {
  cleanup();
});

describe('ResaleStaleWorkspace', /* 覆盖 I.5 全部组件交互、文案与安全边界断言。 */ () => {
  test('空压货列表显示空态提示且两个生成按钮均不可点击', /* 断言空列表提示与禁用状态。 */ async () => {
    render(<ResaleStaleWorkspace pressures={[]} />);
    expect(screen.getByText(/当前暂无压货商品/)).toBeTruthy();
    expect((screen.getByRole('button', { name: '生成调价参谋建议' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: '生成换题文案建议' }) as HTMLButtonElement).disabled).toBe(true);
    await waitFor(() => /* 等待托管面板初始加载结束 */ expect(getSettingsMock).toHaveBeenCalled());
    expect(staleApiMock).not.toHaveBeenCalled();
    expect(copyApiMock).not.toHaveBeenCalled();
  });

  test('未点击两个生成按钮前 0 次建议请求；点击后按所选采购单发起对应请求', /* 断言手动触发与下拉选择联动。 */ async () => {
    staleApiMock.mockResolvedValue(staleAdviceFixture);
    copyApiMock.mockResolvedValue(copyAdviceFixture);
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    expect(staleApiMock).not.toHaveBeenCalled();
    expect(copyApiMock).not.toHaveBeenCalled();

    // pressureSelect 是调价参谋卡里的压货下拉。
    const pressureSelect = screen.getByLabelText('选择压货商品');
    fireEvent.change(pressureSelect, { target: { value: '13' } });
    expect(staleApiMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待调价参谋请求发出 */ expect(staleApiMock).toHaveBeenCalledTimes(1));
    expect(staleApiMock).toHaveBeenCalledWith(13, expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(copyApiMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '生成换题文案建议' }));
    await waitFor(() => /* 等待换题文案请求发出 */ expect(copyApiMock).toHaveBeenCalledTimes(1));
    expect(copyApiMock).toHaveBeenCalledWith(13, expect.objectContaining({ signal: expect.any(AbortSignal) }));
  });

  test('调价参谋展示回退模式、三档目标价/天数/降幅百分比/触底/底价锚点/出价与触底边界', /* 覆盖阶梯字段、回退文案与 canReprice=false。 */ async () => {
    staleApiMock.mockResolvedValueOnce({
      ...staleAdviceFixture,
      mode: 'fallback_ladder', sampleCount: 5, canReprice: false, buyerMaxOffer: '0.00',
      summary: '当前参考价已接近底价，无可继续下探空间。', textSource: 'rule', aiNote: '样本不足 8 个已走规则回退',
    });
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));

    await waitFor(() => /* 等待回退模式标签出现 */ expect(screen.getByText(/回退阶梯（样本不足 8 个）/)).toBeTruthy());
    expect(screen.getByText(/fallback_ladder/)).toBeTruthy();
    expect(screen.getByText(/当前无可降价空间/)).toBeTruthy();
    expect(screen.getByText('当前参考价已接近底价，无可继续下探空间。')).toBeTruthy();
    expect(screen.getByText('规则降级')).toBeTruthy();
    expect(screen.getByText('说明：样本不足 8 个已走规则回退')).toBeTruthy();
    expect(screen.getByText('暂无明确出价')).toBeTruthy();

    expect(screen.getByText('参考价').nextElementSibling?.textContent).toContain('150.00');
    expect(screen.getByText('有效底价').nextElementSibling?.textContent).toContain('115.00');
    expect(screen.getByText('底价（冻结成本底价）').nextElementSibling?.textContent).toContain('110.00');
    expect(screen.getByText('锚点价').nextElementSibling?.textContent).toContain('148.00');
    expect(screen.getByText('目标价：¥145.50')).toBeTruthy();
    expect(screen.getByText('目标价：¥138.00')).toBeTruthy();
    expect(screen.getByText('目标价：¥115.00')).toBeTruthy();
    expect(screen.getByText('触底')).toBeTruthy();
    expect(screen.getByText(/累计降幅 3\.00%/)).toBeTruthy();
    expect(screen.getByText(/建议 14 天后执行/)).toBeTruthy();
    expect(screen.getByText(/样本 5 个 · 已压货 10 天/)).toBeTruthy();
  });

  test('鲁棒模式展示鲁棒标签、买家出价金额与 AI 生成徽标', /* 断言 robust_ladder 与非零 buyerMaxOffer 渲染。 */ async () => {
    staleApiMock.mockResolvedValueOnce(staleAdviceFixture);
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待鲁棒模式说明出现 */ expect(screen.getByText('鲁棒阶梯模式')).toBeTruthy());
    expect(screen.getByText('AI 生成')).toBeTruthy();
    expect(screen.getByText('买家最高出价').nextElementSibling?.textContent).toContain('145.00');
    expect(screen.queryByText(/当前无可降价空间/)).toBeNull();
  });

  test('擦亮关闭显示指定固定文案，开启时分别显示日期、格式化时间与无记录文案', /* 三种 polish 分支逐一验证。 */ async () => {
    // polishOffAdvice 是未开启擦亮样本。
    const polishOffAdvice: StaleLadderAdvice = { ...staleAdviceFixture, polishEnabled: false };
    staleApiMock.mockResolvedValueOnce(polishOffAdvice);
    // firstRender 是擦亮关闭分支的渲染句柄。
    const firstRender = render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待擦亮关闭固定提示 */ expect(screen.getByText('该账号未开启自动擦亮，请到账号任务设置中检查自动擦亮（本页不会自动触发擦亮）')).toBeTruthy());
    firstRender.unmount();

    staleApiMock.mockResolvedValueOnce({ ...polishOffAdvice, polishEnabled: true, lastPolishDate: '2026-12-30', lastPolishAt: 1767000000 });
    // secondRender 是有擦亮日期分支的渲染句柄。
    const secondRender = render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待擦亮日期文本 */ expect(screen.getByText('最近擦亮日期：2026-12-30')).toBeTruthy());
    secondRender.unmount();

    staleApiMock.mockResolvedValueOnce({ ...polishOffAdvice, polishEnabled: true, lastPolishDate: '', lastPolishAt: 1767000000 });
    // thirdRender 是仅有擦亮时间戳分支的渲染句柄。
    const thirdRender = render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待格式化时间文本 */ expect(screen.getByText(/最近擦亮时间：\d{4}-\d{2}-\d{2}/)).toBeTruthy());
    thirdRender.unmount();

    staleApiMock.mockResolvedValueOnce({ ...polishOffAdvice, polishEnabled: true, lastPolishDate: '', lastPolishAt: 0 });
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待无擦亮记录提示 */ expect(screen.getByText('已开启自动擦亮（暂无擦亮记录）')).toBeTruthy());
  });

  test('切换压货下拉清空旧建议结果', /* 断言切换上下文时不串旧采购单建议。 */ async () => {
    staleApiMock.mockResolvedValueOnce(staleAdviceFixture);
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待摘要出现 */ expect(screen.getByText(staleAdviceFixture.summary)).toBeTruthy());
    fireEvent.change(screen.getByLabelText('选择压货商品'), { target: { value: '13' } });
    expect(screen.queryByText(staleAdviceFixture.summary)).toBeNull();
  });

  test('换题卡展示原标题/标题/描述/瑕疵高亮/降级说明/不可写回提示，且没有任何写回按钮', /* 覆盖换题卡全部安全约束。 */ async () => {
    copyApiMock.mockResolvedValueOnce(copyAdviceFixture);
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成换题文案建议' }));
    await waitFor(() => /* 等待建议标题出现 */ expect(screen.getByText('九成新保温杯 便携大容量')).toBeTruthy());

    expect(screen.getByText('保温杯 闲置出')).toBeTruthy();
    expect(screen.getByText(/【瑕疵说明】杯底划痕/)).toBeTruthy();
    // flawNotice 是瑕疵保留高亮提示节点，需含醒目样式类。
    const flawNotice = screen.getByText('原文瑕疵已完整保留在描述末尾');
    expect(flawNotice.className).toContain('bg-amber');
    expect(flawNotice.className).toContain('font-bold');
    expect(screen.getByText('规则降级')).toBeTruthy();
    expect(screen.getByText('降级说明：AI 文案含未授权价格已规则回退')).toBeTruthy();
    expect(screen.getByText('改标题/描述接口尚未实测，请复制后人工到闲鱼修改')).toBeTruthy();

    // forbiddenLabels 是严禁出现在任何按钮上的写回类文案。
    const forbiddenLabels = ['写回', '一键写回', '应用到商品', '修改线上标题'];
    for (const /* button 是当前检查到的页面按钮元素。 */ button of screen.getAllByRole('button')) {
      for (const /* label 是严禁出现的写回类按钮文案。 */ label of forbiddenLabels) {
        expect(button.textContent ?? '').not.toContain(label);
      }
    }
  });

  test('换题卡 AI 生成标签与复制标题/描述成功调用 navigator.clipboard.writeText', /* 断言复制成功分支。 */ async () => {
    // writeTextMock 是剪贴板写入替身。
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: writeTextMock }, configurable: true });
    copyApiMock.mockResolvedValueOnce({ ...copyAdviceFixture, textSource: 'ai', aiNote: '', originalFlaw: '' });
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成换题文案建议' }));
    await waitFor(() => /* 等待 AI 徽标与标题 */ expect(screen.getByText('AI 生成')).toBeTruthy());
    expect(screen.queryByText('原文瑕疵已完整保留在描述末尾')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '复制标题' }));
    await waitFor(() => /* 等待剪贴板收到标题 */ expect(writeTextMock).toHaveBeenCalledWith('九成新保温杯 便携大容量'));
    await waitFor(() => /* 等待成功轻提示 */ expect(screen.getByText(/已复制到剪贴板/)).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: '复制描述' }));
    await waitFor(() => /* 等待剪贴板收到描述 */ expect(writeTextMock).toHaveBeenCalledWith(copyAdviceFixture.description));
  });

  test('剪贴板 reject 时显示固定手动复制提示文案', /* 断言复制失败分支文案。 */ async () => {
    // writeTextMock 模拟浏览器权限拒绝。
    const writeTextMock = vi.fn().mockRejectedValue(new Error('NotAllowedError'));
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: writeTextMock }, configurable: true });
    copyApiMock.mockResolvedValueOnce(copyAdviceFixture);
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成换题文案建议' }));
    await waitFor(() => /* 等待复制按钮渲染 */ expect(screen.getByRole('button', { name: '复制标题' })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '复制标题' }));
    await waitFor(() => /* 等待复制失败固定文案 */ expect(screen.getByText('复制失败，请手动选中文本复制')).toBeTruthy());
  });

  test('托管全局开关默认关闭，切换写 PUT，PUT 失败回滚并显示错误提示', /* 真实 Hook 驱动回滚断言。 */ async () => {
    putSettingsMock.mockRejectedValueOnce(new Error('托管开关保存被拒绝'));
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    // toggleCheckbox 是全局托管开关复选框。
    const toggleCheckbox = screen.getByLabelText('开启全局托管改价（默认关闭）') as HTMLInputElement;
    await waitFor(() => /* 等待设置读取完成解除禁用 */ expect(toggleCheckbox.disabled).toBe(false));
    expect(toggleCheckbox.checked).toBe(false);

    fireEvent.click(toggleCheckbox);
    await waitFor(() => /* 等待 PUT 请求发出 */ expect(putSettingsMock).toHaveBeenCalledWith(true));
    await waitFor(() => /* 等待失败回滚到 false */ expect(toggleCheckbox.checked).toBe(false));
    expect(screen.getByRole('alert').textContent).toContain('已恢复原设置');
    expect(screen.getByRole('alert').textContent).toContain('托管开关保存被拒绝');
  });

  test('白名单列表渲染字段与空态，表单默认值取 floor_price/300/3/false 并可保存', /* 覆盖白名单展示、默认值与 upsert 提交。 */ async () => {
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    await waitFor(() => /* 等待白名单行出现 */ expect(screen.getByText('不锈钢保温杯', { selector: 'p' })).toBeTruthy());
    expect(screen.getAllByText(/最低托管价 ¥120\.00 · 冻结底价 ¥110\.00/)).toHaveLength(2);
    expect(screen.getAllByText(/单次最大降幅 3\.00%（300 bps） · 间隔 3 天/)).toHaveLength(2);
    expect(screen.getByText(/状态：已启用/)).toBeTruthy();
    expect(screen.getByText(/状态：已暂停/)).toBeTruthy();

    // minPriceInput 是最低托管价输入框。
    const minPriceInput = screen.getByLabelText(/最低托管价 min_price/) as HTMLInputElement;
    // maxDropInput 是最大降幅输入框。
    const maxDropInput = screen.getByLabelText(/单次最大降幅 max_single_drop_bps/) as HTMLInputElement;
    // intervalInput 是间隔天数输入框。
    const intervalInput = screen.getByLabelText(/最小间隔天数 min_interval_days/) as HTMLInputElement;
    // formEnabledCheckbox 是表单启用复选框。
    const formEnabledCheckbox = screen.getByLabelText(/加入后立即启用该单品托管/) as HTMLInputElement;
    expect(minPriceInput.value).toBe('110.00');
    expect(maxDropInput.value).toBe('300');
    expect(intervalInput.value).toBe('3');
    expect(formEnabledCheckbox.checked).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: '保存白名单策略' }));
    await waitFor(() => /* 等待 upsert 提交 */ expect(upsertPolicyMock).toHaveBeenCalledWith({
      purchaseId: 12, minPrice: '110.00', maxSingleDropBps: 300, minIntervalDays: 3, enabled: false,
    }));
    await waitFor(() => /* 等待成功提示 */ expect(screen.getByText(/白名单策略已保存/)).toBeTruthy());

    upsertPolicyMock.mockRejectedValueOnce(new Error('最低托管价低于冻结底价'));
    fireEvent.click(screen.getByRole('button', { name: '保存白名单策略' }));
    await waitFor(() => /* 等待失败提示 */ expect(screen.getByRole('alert').textContent).toContain('最低托管价低于冻结底价'));
  });

  test('白名单为空显示空态，下拉切换压货时最低托管价默认联动该项底价，编辑按钮回填表单', /* 覆盖空态、切换联动与回填。 */ async () => {
    getPoliciesMock.mockResolvedValueOnce([]);
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    await waitFor(() => /* 等待白名单空态 */ expect(screen.getByText(/暂无托管白名单策略/)).toBeTruthy());
    fireEvent.change(screen.getByLabelText('选择白名单压货'), { target: { value: '13' } });
    expect((screen.getByLabelText(/最低托管价 min_price/) as HTMLInputElement).value).toBe('260.00');
  });

  test('白名单「编辑/填入表单」回填参数，「暂停单品」仅对启用项显示并提交 enabled:false', /* 验证暂停参数保留与按钮条件显示。 */ async () => {
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    await waitFor(() => /* 等待暂停单品按钮出现 */ expect(screen.getByRole('button', { name: '暂停单品' })).toBeTruthy());
    expect(screen.getAllByRole('button', { name: '暂停单品' })).toHaveLength(1);

    fireEvent.click(screen.getAllByRole('button', { name: '编辑/填入表单' })[1]);
    expect((screen.getByLabelText('选择白名单压货') as HTMLSelectElement).value).toBe('13');
    expect((screen.getByLabelText(/最低托管价 min_price/) as HTMLInputElement).value).toBe('120.00');

    fireEvent.click(screen.getByRole('button', { name: '暂停单品' }));
    await waitFor(() => /* 等待暂停提交 */ expect(upsertPolicyMock).toHaveBeenCalledWith({
      purchaseId: 12, minPrice: '120.00', maxSingleDropBps: 300, minIntervalDays: 3, enabled: false,
    }));
  });

  test('熔断列表展示 circuit_open 与 reason，内联二次确认未确认不发请求、取消不发、确认后才发 confirm:true 并刷新', /* 核心防误触断言。 */ async () => {
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    await waitFor(() => /* 等待熔断原因展示 */ expect(screen.getByText(/平台回读价格不一致/)).toBeTruthy());
    expect(screen.getByText(/熔断打开中/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '复位熔断' }));
    expect(screen.getByRole('button', { name: '确认复位' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '取消' })).toBeTruthy();
    expect(resetCircuitMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('button', { name: '确认复位' })).toBeNull();
    expect(resetCircuitMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '复位熔断' }));
    getSettingsMock.mockResolvedValueOnce({ enabled: false, circuits: [] });
    fireEvent.click(screen.getByRole('button', { name: '确认复位' }));
    await waitFor(() => /* 等待复位 API 调用 */ expect(resetCircuitMock).toHaveBeenCalledWith('acc-1'));
    await waitFor(() => /* 等待熔断列表刷新为空 */ expect(screen.getByText('暂无账号熔断记录。')).toBeTruthy());
  });

  test('执行一轮托管检查展示 status/reason/target_price/circuit_tripped 与熔断人工核对提示', /* 覆盖正常结果与熔断结果展示。 */ async () => {
    runOnceMock.mockResolvedValueOnce({
      startedAt: 1767000000, finishedAt: 1767000005, attempted: true, scannedPolicies: 2, skippedLocal: 1,
      policyId: 5, purchaseId: 12, cookieId: 'acc-1', itemId: 'item-9', status: 'uncertain', targetPrice: '140.00',
      beforePrice: '150.00', afterPrice: '0.00', reason: '改价后回读价格不一致', circuitTripped: true, notified: true,
    });
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    await waitFor(() => /* 等待执行按钮可用 */ expect((screen.getByRole('button', { name: '执行一轮托管检查' }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole('button', { name: '执行一轮托管检查' }));

    await waitFor(() => /* 等待 status 展示 */ expect(screen.getByText('uncertain')).toBeTruthy());
    expect(screen.getAllByText(/改价后回读价格不一致/).length).toBeGreaterThan(0);
    expect(screen.getByText(/¥140\.00/)).toBeTruthy();
    expect(screen.getByText(/true（已熔断）/)).toBeTruthy();
    expect(screen.getByText(/已触发熔断（已熔断）/).textContent).toContain('人工核对');
  });

  test('执行一轮托管检查遇到 HTTP 409 时显示「正在执行中」提示', /* 断言 409 冲突 UI 提示。 */ async () => {
    runOnceMock.mockRejectedValueOnce(new ApiError(409, { code: 'conflict', message: '托管改价正在执行，请稍后查看结果' }));
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    await waitFor(() => /* 等待初始加载结束 */ expect(getSettingsMock).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: '执行一轮托管检查' }));
    await waitFor(() => /* 等待正在执行中提示 */ expect(screen.getByText(/正在执行中/)).toBeTruthy());
  });

  test('建议生成失败时展示对应错误提示且不影响托管面板', /* 覆盖 staleError 与 copyError 渲染。 */ async () => {
    staleApiMock.mockRejectedValueOnce(new Error('该商品没有关联冻结成本底价'));
    copyApiMock.mockRejectedValueOnce(new Error('采购单不存在'));
    render(<ResaleStaleWorkspace pressures={pressuresFixture} />);
    fireEvent.click(screen.getByRole('button', { name: '生成调价参谋建议' }));
    await waitFor(() => /* 等待调价错误提示 */ expect(screen.getByText('该商品没有关联冻结成本底价')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '生成换题文案建议' }));
    await waitFor(() => /* 等待换题错误提示 */ expect(screen.getByText('采购单不存在')).toBeTruthy());
  });
});
