// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react';
import React from 'react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import {
  addResaleCandidate,
  createResalePurchase,
  deleteResaleCandidate,
  deleteResalePurchase,
  getResaleCostSettings,
  listResaleAccountOptions,
  listResaleCandidates,
  listResalePurchases,
  saveResaleCostSettings,
  screenResaleCandidate,
  searchResaleMarket,
  updateResaleCandidateDecision,
  updateResalePurchase,
} from './api';
import { useResaleCandidates, useResaleCostSettings, useResaleLedger, useResaleMarket } from './hooks';
import type {
  ResaleAccountOption,
  ResaleCandidate,
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleMarketSearchResult,
  ResalePurchase,
  ResalePurchaseDraft,
  ResaleScreeningResult,
} from './types';

vi.mock('./api', () => ({
  addResaleCandidate: vi.fn(),
  createResalePurchase: vi.fn(),
  deleteResaleCandidate: vi.fn(),
  deleteResalePurchase: vi.fn(),
  getResaleCostSettings: vi.fn(),
  listResaleAccountOptions: vi.fn(),
  listResaleCandidates: vi.fn(),
  listResalePurchases: vi.fn(),
  saveResaleCostSettings: vi.fn(),
  screenResaleCandidate: vi.fn(),
  searchResaleMarket: vi.fn(),
  updateResaleCandidateDecision: vi.fn(),
  updateResalePurchase: vi.fn(),
}));

// listMock 是台账列表请求的可控测试替身。
const listMock = vi.mocked(listResalePurchases);
// createMock 是采购单创建请求的可控测试替身。
const createMock = vi.mocked(createResalePurchase);
// updateMock 是采购单覆盖请求的可控测试替身。
const updateMock = vi.mocked(updateResalePurchase);
// deleteMock 是采购单删除请求的可控测试替身。
const deleteMock = vi.mocked(deleteResalePurchase);
// getSettingsMock 是成本参数读取请求的可控测试替身。
const getSettingsMock = vi.mocked(getResaleCostSettings);
// saveSettingsMock 是成本参数保存请求的可控测试替身。
const saveSettingsMock = vi.mocked(saveResaleCostSettings);
// accountOptionsMock 是行情搜索账号选项读取的可控测试替身。
const accountOptionsMock = vi.mocked(listResaleAccountOptions);
// searchMarketMock 是手动行情搜索请求的可控测试替身。
const searchMarketMock = vi.mocked(searchResaleMarket);
// candidateListMock 是候选列表请求的可控测试替身。
const candidateListMock = vi.mocked(listResaleCandidates);
// addCandidateMock 是候选录入请求的可控测试替身。
const addCandidateMock = vi.mocked(addResaleCandidate);
// decisionMock 是候选结论保存请求的可控测试替身。
const decisionMock = vi.mocked(updateResaleCandidateDecision);
// removeCandidateMock 是候选删除请求的可控测试替身。
const removeCandidateMock = vi.mocked(deleteResaleCandidate);
// screenMock 是四层筛选请求的可控测试替身。
const screenMock = vi.mocked(screenResaleCandidate);

// purchase 是列表测试使用的最小采购单 UI 模型。
const purchase: ResalePurchase = {
  id: 1, sourceItemId: '', sourceUrl: '', title: 'iPad Pro', category: '', conditionNote: '', accessories: '',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00',
  floorPrice: '144.33', status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, createdAt: 1, updatedAt: 2,
};

// draft 是保存测试使用的最小合法采购单草稿。
const draft: ResalePurchaseDraft = {
  sourceItemId: '', sourceUrl: '', title: 'iPad Pro', category: '', conditionNote: '', accessories: '',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '', targetProfit: '', expectedPrice: '',
  status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0,
};

// settings 是成本参数测试使用的服务端返回值。
const settings: ResaleCostSettings = { platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', updatedAt: 9 };

// costDraft 是成本参数保存测试使用的最小合法草稿。
const costDraft: ResaleCostSettingsDraft = { platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00' };

// StrictModeWrapperProps 描述 StrictMode 测试包装器接收的 React 子节点。
interface StrictModeWrapperProps {
  /** children 保存测试 Hook 在 StrictMode 包装器中的 React 子节点。 */
  children: React.ReactNode;
}

// strictModeWrapper 用于复现应用入口的 StrictMode 开发期 effect 重挂载行为。
const strictModeWrapper = (props: StrictModeWrapperProps): React.ReactElement => React.createElement(React.StrictMode, null, props.children);

describe('useResaleLedger', /* 当前测试组验证台账加载、筛选切换与变更后唯一刷新。 */ () => {
  beforeEach(/* 当前回调重置台账 API 替身状态。 */ () => {
    vi.clearAllMocks();
    listMock.mockResolvedValue([]);
    createMock.mockResolvedValue(purchase);
    updateMock.mockResolvedValue(purchase);
    deleteMock.mockResolvedValue();
  });

  test('StrictMode 重挂载后仍能写入列表状态', /* 当前回调验证模拟卸载不会永久阻断最新列表响应。 */ async () => {
    listMock.mockResolvedValueOnce([purchase]);
    // hook 保存 StrictMode 下台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 台账 Hook 测试实例。 */ () => useResaleLedger(), { wrapper: strictModeWrapper });
    await act(/* loadAction 执行一次列表读取并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.loadPurchases();
    });
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.purchases).toHaveLength(1);
    expect(listMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('切换筛选会把新状态下推到服务端并记录当前筛选', /* 当前回调验证筛选不是本地过滤。 */ async () => {
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    await act(/* filterAction 切换到已上架筛选并等待列表刷新。 */ async () => {
      await hook.result.current.changeStatusFilter('listed');
    });
    expect(hook.result.current.statusFilter).toBe('listed');
    expect(listMock).toHaveBeenLastCalledWith('listed', expect.anything());
    hook.unmount();
  });

  test('过期列表响应不会覆盖最新筛选结果', /* 当前回调验证代次保护。 */ async () => {
    // firstDeferred、resolveFirst 控制第一次列表请求的完成时机。
    let resolveFirst: (value: ResalePurchase[]) => void = () => undefined;
    // firstPromise 是第一次列表请求挂起的 Promise。
    const firstPromise = new Promise<ResalePurchase[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期响应。 */ resolve => { resolveFirst = resolve; });
    listMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([purchase]);
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    // pendingLoad 是尚未完成的首次列表请求。
    const pendingLoad = hook.result.current.loadPurchases();
    await act(/* filterAction 在首次请求未完成时切换筛选。 */ async () => {
      await hook.result.current.changeStatusFilter('sold');
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst([]);
      await pendingLoad.catch(/* pendingError 是被取消的首次请求错误。 */ () => undefined);
    });
    expect(hook.result.current.purchases).toEqual([purchase]);
    expect(hook.result.current.statusFilter).toBe('sold');
    hook.unmount();
  });

  test('创建成功但刷新失败时保持保存成功语义', /* 当前回调验证创建成功不会被刷新错误覆盖。 */ async () => {
    listMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    await act(/* saveAction 执行一次采购单创建并等待列表刷新。 */ async () => {
      await hook.result.current.savePurchase(null, draft);
    });
    expect(createMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('采购单已保存');
    hook.unmount();
  });

  test('覆盖保存成功路径只执行一次更新和刷新', /* 当前回调验证更新成功只触发一次变更和刷新。 */ async () => {
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    await act(/* updateAction 执行一次采购单覆盖并等待列表刷新。 */ async () => {
      await hook.result.current.savePurchase(9, draft);
    });
    expect(updateMock).toHaveBeenCalledTimes(1);
    expect(listMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('变更请求失败时不刷新列表并继续抛出错误', /* 当前回调验证原始变更失败仍向页面抛出。 */ async () => {
    createMock.mockRejectedValueOnce(new Error('保存失败'));
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* saveAction 执行一次失败的采购单创建并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.savePurchase(null, draft)).rejects.toThrow('保存失败');
    });
    expect(listMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('保存失败');
    hook.unmount();
  });

  test('删除成功但刷新失败时不会重复删除', /* 当前回调验证删除成功不会因刷新错误重复提交。 */ async () => {
    listMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    await act(/* deleteAction 执行一次采购单删除并等待列表刷新。 */ async () => {
      await hook.result.current.removePurchase(7);
    });
    expect(deleteMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('采购单已删除');
    hook.unmount();
  });

  test('重复提交在保存进行中时被忽略', /* 当前回调验证保存期间不会发出第二个变更请求。 */ async () => {
    // resolveSave 控制创建请求的完成时机。
    let resolveSave: (value: ResalePurchase) => void = () => undefined;
    // savePromise 是挂起中的创建请求。
    const savePromise = new Promise<ResalePurchase>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发提交窗口。 */ resolve => { resolveSave = resolve; });
    createMock.mockReturnValueOnce(savePromise);
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    // firstSave 是第一次提交，尚未完成。
    const firstSave = hook.result.current.savePurchase(null, draft);
    await act(/* secondSaveAction 在第一次提交未完成时发起第二次提交。 */ async () => {
      await hook.result.current.savePurchase(null, draft);
    });
    expect(createMock).toHaveBeenCalledTimes(1);
    await act(/* settleSaveAction 让第一次提交落地并等待刷新。 */ async () => {
      resolveSave(purchase);
      await firstSave;
    });
    hook.unmount();
  });

  test('列表加载失败时展示原因并抛出给页面', /* 当前回调验证首屏失败不会被静默吞掉。 */ async () => {
    listMock.mockRejectedValueOnce(new Error('网络错误'));
    // hook 保存台账 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建台账 Hook 测试实例。 */ () => useResaleLedger());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* loadAction 执行一次失败的列表读取并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.loadPurchases()).rejects.toThrow('网络错误');
    });
    expect(hook.result.current.error).toBe('网络错误');
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });
});

describe('useResaleCostSettings', /* 当前测试组验证成本参数的读取、保存与竞态保护。 */ () => {
  beforeEach(/* 当前回调重置成本参数 API 替身状态。 */ () => {
    vi.clearAllMocks();
    getSettingsMock.mockResolvedValue(settings);
    saveSettingsMock.mockResolvedValue(settings);
  });

  test('读取成功后写入成本参数', /* 当前回调验证首屏读取路径。 */ async () => {
    // hook 保存成本参数 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成本参数 Hook 测试实例。 */ () => useResaleCostSettings());
    await act(/* loadAction 执行一次成本参数读取。 */ async () => {
      await hook.result.current.loadSettings();
    });
    expect(hook.result.current.settings).toEqual(settings);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('保存成功后以服务端返回值覆盖本地状态', /* 当前回调验证表单不会继续展示未生效的旧值。 */ async () => {
    // saved 是服务端写入后的新成本参数。
    const saved: ResaleCostSettings = { ...settings, platformFeeBps: 150, updatedAt: 10 };
    saveSettingsMock.mockResolvedValueOnce(saved);
    // hook 保存成本参数 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成本参数 Hook 测试实例。 */ () => useResaleCostSettings());
    await act(/* saveAction 执行一次成本参数保存。 */ async () => {
      await hook.result.current.persistSettings(costDraft);
    });
    expect(hook.result.current.settings).toEqual(saved);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('保存失败时保留错误并继续抛出', /* 当前回调验证服务端校验错误可展示给用户。 */ async () => {
    saveSettingsMock.mockRejectedValueOnce(new Error('平台服务费率与退货损耗率之和必须小于 100%'));
    // hook 保存成本参数 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成本参数 Hook 测试实例。 */ () => useResaleCostSettings());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* saveAction 执行一次失败的成本参数保存并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.persistSettings(costDraft)).rejects.toThrow('必须小于 100%');
    });
    expect(hook.result.current.error).toContain('必须小于 100%');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('过期读取响应不会覆盖最新成本参数', /* 当前回调验证代次保护。 */ async () => {
    // resolveFirst 控制第一次读取的完成时机。
    let resolveFirst: (value: ResaleCostSettings) => void = () => undefined;
    // firstPromise 是第一次读取挂起的 Promise。
    const firstPromise = new Promise<ResaleCostSettings>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期读取响应。 */ resolve => { resolveFirst = resolve; });
    // stale 是应当被丢弃的过期成本参数。
    const stale: ResaleCostSettings = { ...settings, platformFeeBps: 999 };
    getSettingsMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce(settings);
    // hook 保存成本参数 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成本参数 Hook 测试实例。 */ () => useResaleCostSettings());
    // pendingLoad 是尚未完成的首次读取。
    const pendingLoad = hook.result.current.loadSettings();
    await act(/* reloadAction 在首次读取未完成时发起第二次读取。 */ async () => {
      await hook.result.current.loadSettings();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst(stale);
      await pendingLoad.catch(/* pendingError 是被取消的首次读取错误。 */ () => undefined);
    });
    expect(hook.result.current.settings).toEqual(settings);
    hook.unmount();
  });

  test('StrictMode 重挂载后仍能写入成本参数', /* 当前回调验证模拟卸载不会永久阻断最新读取响应。 */ async () => {
    // hook 保存 StrictMode 下成本参数 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 成本参数 Hook 测试实例。 */ () => useResaleCostSettings(), { wrapper: strictModeWrapper });
    await act(/* loadAction 执行一次成本参数读取并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.loadSettings();
    });
    expect(hook.result.current.settings).toEqual(settings);
    expect(getSettingsMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });
});

// accountOption 是行情搜索账号选项测试使用的可用账号摘要。
const accountOption: ResaleAccountOption = { id: 'cookie-1', nickname: '小明', username: 'xiaoming', enabled: true, hasCookie: true };

// marketResult 是行情搜索测试使用的服务端聚合结果。
const marketResult: ResaleMarketSearchResult = {
  keyword: 'iPad Pro',
  samples: [],
  stats: { sampleCount: 0, medianPrice: '0.00', p25Price: '0.00', p75Price: '0.00', minPrice: '0.00', maxPrice: '0.00', freeShippingRateBps: 0 },
  totalCount: 0,
  hasMore: false,
};

// staleMarketResult 是应当被丢弃的过期搜索结果，关键词与统计均不同。
const staleMarketResult: ResaleMarketSearchResult = { ...marketResult, keyword: '旧关键词', totalCount: 99 };

// candidate 是候选列表测试使用的最小候选模型。
const candidate: ResaleCandidate = {
  id: 8, rawText: 'iPad Pro 11 几乎全新 120 包邮',
  parsed: {
    category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '',
    freeShipping: true, askPrice: '120.00', askShipping: '0.00', sourceItemId: '', sourceUrl: '',
    confidence: {}, notes: [],
  },
  decision: '', createdAt: 1, updatedAt: 2,
};

// screening 是四层筛选测试使用的服务端留痕。
const screening: ResaleScreeningResult = {
  decision: 'buy',
  layers: [{ layer: 'hard_filter', passed: true, reason: '类目在白名单内', value: '0.00' }],
  expectedPrice: '199.00', calibrated: true, maxBid: '150.00', estimatedProfit: '30.00',
  profitPerDay: '0.00', pressureDays: 0, warnings: [],
};

describe('useResaleMarket', /* 当前测试组验证手动行情搜索的账号读取、单次搜索与竞态保护。 */ () => {
  beforeEach(/* 当前回调彻底重置行情搜索 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    accountOptionsMock.mockResolvedValue([accountOption]);
    searchMarketMock.mockResolvedValue(marketResult);
  });

  test('输入账号与关键词本身不发起任何平台请求', /* 当前回调验证搜索只在用户明确触发时发起。 */ async () => {
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    await act(/* inputAction 依次记录账号与关键词输入。 */ async () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeKeyword('iPad Pro');
    });
    expect(hook.result.current.accountId).toBe('cookie-1');
    expect(hook.result.current.keyword).toBe('iPad Pro');
    expect(searchMarketMock).not.toHaveBeenCalled();
    expect(hook.result.current.result).toBeNull();
    hook.unmount();
  });

  test('账号选项读取成功后写入列表', /* 当前回调验证首屏只读本地数据。 */ async () => {
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    await act(/* loadAction 执行一次账号选项读取。 */ async () => {
      await hook.result.current.loadAccounts();
    });
    expect(hook.result.current.accounts).toEqual([accountOption]);
    expect(hook.result.current.loadingAccounts).toBe(false);
    hook.unmount();
  });

  test('搜索使用当前账号与关键词并写入服务端聚合结果', /* 当前回调验证搜索参数取自最新输入。 */ async () => {
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    await act(/* searchAction 记录输入后执行一次搜索。 */ async () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeKeyword('iPad Pro');
      await hook.result.current.search();
    });
    expect(searchMarketMock).toHaveBeenCalledWith('cookie-1', 'iPad Pro', expect.anything());
    expect(hook.result.current.result).toEqual(marketResult);
    expect(hook.result.current.searching).toBe(false);
    hook.unmount();
  });

  test('前一次搜索完成后新关键词才发起下一次请求并写入新结果', /* 当前回调验证串行搜索不会让晚到响应覆盖当前结果。 */ async () => {
    // resolveFirst 控制第一次搜索的完成时机。
    let resolveFirst: (value: ResaleMarketSearchResult) => void = () => undefined;
    // firstPromise 是挂起中的第一次搜索。
    const firstPromise = new Promise<ResaleMarketSearchResult>(/* promiseExecutor 把完成回调交给测试控制，用于制造串行窗口。 */ resolve => { resolveFirst = resolve; });
    searchMarketMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce(marketResult);
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    await act(/* firstInputAction 记录首次搜索输入。 */ async () => {
      hook.result.current.changeAccountId('cookie-1');
      hook.result.current.changeKeyword('旧关键词');
    });
    // pendingSearch 是尚未完成的首次搜索。
    const pendingSearch = hook.result.current.search();
    await act(/* settleFirstAction 让首次搜索以过期数据落地。 */ async () => {
      resolveFirst(staleMarketResult);
      await pendingSearch;
    });
    expect(hook.result.current.result).toEqual(staleMarketResult);

    await act(/* secondSearchAction 改用新关键词发起第二次搜索。 */ async () => {
      hook.result.current.changeKeyword('iPad Pro');
      await hook.result.current.search();
    });
    expect(searchMarketMock).toHaveBeenCalledTimes(2);
    expect(searchMarketMock).toHaveBeenLastCalledWith('cookie-1', 'iPad Pro', expect.anything());
    expect(hook.result.current.result).toEqual(marketResult);
    hook.unmount();
  });

  test('搜索进行中时重复触发被忽略', /* 当前回调验证连点不会造成额外平台请求。 */ async () => {
    // resolveSearch 控制搜索请求的完成时机。
    let resolveSearch: (value: ResaleMarketSearchResult) => void = () => undefined;
    // searchPromise 是挂起中的搜索请求。
    const searchPromise = new Promise<ResaleMarketSearchResult>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolveSearch = resolve; });
    searchMarketMock.mockReturnValueOnce(searchPromise);
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // firstSearch 是第一次搜索，尚未完成。
    const firstSearch = hook.result.current.search();
    await act(/* secondSearchAction 在第一次搜索未完成时发起第二次搜索。 */ async () => {
      await hook.result.current.search();
    });
    expect(searchMarketMock).toHaveBeenCalledTimes(1);
    await act(/* settleSearchAction 让第一次搜索落地。 */ async () => {
      resolveSearch(marketResult);
      await firstSearch;
    });
    expect(hook.result.current.result).toEqual(marketResult);
    hook.unmount();
  });

  test('搜索失败时保留错误并继续抛出', /* 当前回调验证平台失败不会被静默吞掉。 */ async () => {
    searchMarketMock.mockRejectedValueOnce(new Error('行情搜索失败，请稍后重试'));
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* searchAction 执行一次失败的搜索并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.search()).rejects.toThrow('行情搜索失败');
    });
    expect(hook.result.current.error).toBe('行情搜索失败，请稍后重试');
    expect(hook.result.current.result).toBeNull();
    expect(hook.result.current.searching).toBe(false);
    hook.unmount();
  });

  test('账号读取失败时保留错误并继续抛出', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    accountOptionsMock.mockRejectedValueOnce(new Error('账号读取失败'));
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* loadAction 执行一次失败的账号读取并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.loadAccounts()).rejects.toThrow('账号读取失败');
    });
    expect(hook.result.current.error).toBe('账号读取失败');
    expect(hook.result.current.loadingAccounts).toBe(false);
    hook.unmount();
  });

  test('过期账号响应不会覆盖最新选项', /* 当前回调验证代次保护。 */ async () => {
    // resolveFirst 控制第一次读取的完成时机。
    let resolveFirst: (value: ResaleAccountOption[]) => void = () => undefined;
    // firstPromise 是挂起中的首次读取。
    const firstPromise = new Promise<ResaleAccountOption[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期响应。 */ resolve => { resolveFirst = resolve; });
    accountOptionsMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([accountOption]);
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // pendingLoad 是尚未完成的首次读取。
    const pendingLoad = hook.result.current.loadAccounts();
    await act(/* reloadAction 在首次读取未完成时发起第二次读取。 */ async () => {
      await hook.result.current.loadAccounts();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst([]);
      await pendingLoad.catch(/* pendingError 是被取消的首次读取错误。 */ () => undefined);
    });
    expect(hook.result.current.accounts).toEqual([accountOption]);
    hook.unmount();
  });
});

describe('useResaleCandidates', /* 当前测试组验证选品池列表、录入、结论、筛选、删除与竞态保护。 */ () => {
  beforeEach(/* 当前回调彻底重置选品池 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    candidateListMock.mockResolvedValue([candidate]);
    addCandidateMock.mockResolvedValue(candidate);
    decisionMock.mockResolvedValue();
    removeCandidateMock.mockResolvedValue();
    screenMock.mockResolvedValue(screening);
  });

  test('首屏列表加载成功后写入候选', /* 当前回调验证列表只读本地数据。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* loadAction 执行一次候选列表读取。 */ async () => {
      await hook.result.current.loadCandidates();
    });
    expect(hook.result.current.candidates).toEqual([candidate]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('录入成功后只触发一次录入和刷新', /* 当前回调验证录入不会重复提交。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* addAction 执行一次候选录入。 */ async () => {
      await hook.result.current.addCandidate('iPad Pro 11 几乎全新 120 包邮');
    });
    expect(addCandidateMock).toHaveBeenCalledWith('iPad Pro 11 几乎全新 120 包邮', expect.anything());
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('录入失败时不刷新列表并继续抛出错误', /* 当前回调验证原始变更失败仍向页面抛出。 */ async () => {
    addCandidateMock.mockRejectedValueOnce(new Error('原文不能为空'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* addAction 执行一次失败的录入并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.addCandidate('')).rejects.toThrow('原文不能为空');
    });
    expect(candidateListMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('原文不能为空');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('录入成功但刷新失败时保持录入成功语义', /* 当前回调验证刷新失败不会被当成录入失败。 */ async () => {
    candidateListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* addAction 执行一次录入并等待列表刷新失败。 */ async () => {
      await hook.result.current.addCandidate('iPad Pro 11');
    });
    expect(addCandidateMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('候选已录入');
    hook.unmount();
  });

  test('筛选成功后写入留痕并刷新列表', /* 当前回调验证留痕按候选主键保存且列表重新读取结论。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* screenAction 执行一次四层筛选。 */ async () => {
      await hook.result.current.screenCandidate(8);
    });
    expect(screenMock).toHaveBeenCalledWith(8, expect.anything());
    expect(hook.result.current.screeningResults[8]).toEqual(screening);
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('删除候选后清除其筛选留痕', /* 当前回调验证已删除候选的留痕不会残留。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* screenAction 先筛选出一条留痕。 */ async () => {
      await hook.result.current.screenCandidate(8);
    });
    await act(/* removeAction 删除同一候选。 */ async () => {
      await hook.result.current.removeCandidate(8);
    });
    expect(removeCandidateMock).toHaveBeenCalledWith(8, expect.anything());
    expect(hook.result.current.screeningResults).toEqual({});
    hook.unmount();
  });

  test('结论保存按下推值提交并刷新列表', /* 当前回调验证结论不会被本地改写。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* decisionAction 保存一次观察结论。 */ async () => {
      await hook.result.current.changeDecision(8, 'watch');
    });
    expect(decisionMock).toHaveBeenCalledWith(8, 'watch', expect.anything());
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('过期列表响应不会覆盖最新候选', /* 当前回调验证代次保护。 */ async () => {
    // resolveFirst 控制第一次列表请求的完成时机。
    let resolveFirst: (value: ResaleCandidate[]) => void = () => undefined;
    // firstPromise 是挂起中的首次列表请求。
    const firstPromise = new Promise<ResaleCandidate[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期响应。 */ resolve => { resolveFirst = resolve; });
    candidateListMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([candidate]);
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // pendingLoad 是尚未完成的首次列表请求。
    const pendingLoad = hook.result.current.loadCandidates();
    await act(/* reloadAction 在首次请求未完成时发起第二次请求。 */ async () => {
      await hook.result.current.loadCandidates();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst([]);
      await pendingLoad.catch(/* pendingError 是被取消的首次请求错误。 */ () => undefined);
    });
    expect(hook.result.current.candidates).toEqual([candidate]);
    hook.unmount();
  });

  test('变更进行中时重复提交被忽略', /* 当前回调验证变更期间不会发出第二个请求。 */ async () => {
    // resolveDecision 控制结论请求的完成时机。
    let resolveDecision: () => void = () => undefined;
    // decisionPromise 是挂起中的结论请求。
    const decisionPromise = new Promise<void>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolveDecision = resolve; });
    decisionMock.mockReturnValueOnce(decisionPromise);
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // firstDecision 是第一次结论保存，尚未完成。
    const firstDecision = hook.result.current.changeDecision(8, 'buy');
    await act(/* secondDecisionAction 在第一次保存未完成时发起第二次保存。 */ async () => {
      await hook.result.current.changeDecision(8, 'pass');
    });
    expect(decisionMock).toHaveBeenCalledTimes(1);
    await act(/* settleDecisionAction 让第一次结论保存落地并等待刷新。 */ async () => {
      resolveDecision();
      await firstDecision;
    });
    hook.unmount();
  });

  test('StrictMode 重挂载后仍能写入候选列表', /* 当前回调验证模拟卸载不会永久阻断最新列表响应。 */ async () => {
    // hook 保存 StrictMode 下选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 选品池 Hook 测试实例。 */ () => useResaleCandidates(), { wrapper: strictModeWrapper });
    await act(/* loadAction 执行一次列表读取并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.loadCandidates();
    });
    expect(hook.result.current.candidates).toEqual([candidate]);
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });
});
