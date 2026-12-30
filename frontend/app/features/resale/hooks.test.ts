// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import React from 'react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../shared/http/client';
import {
  addResaleCandidate,
  addResaleInspection,
  addResaleReturn,
  adoptResaleListedItem,
  createPurchaseFromCandidate,
  createResaleDraft,
  createResalePurchase,
  deleteResaleCandidate,
  deleteResaleDraft,
  deleteResalePurchase,
  delistResaleDraft,
  getLatestResaleInspection,
  getResaleCostSettings,
  listResaleAccountOptions,
  listResaleCandidates,
  listResaleDrafts,
  listResaleInspections,
  listResaleListedItems,
  listResalePressures,
  listResalePurchases,
  listResaleRepriceEvents,
  listResaleReturns,
  listResaleSaleCandidates,
  listResaleSales,
  promoteSampleToCandidate,
  publishResaleDraft,
  recommendDraftCategory,
  registerResaleSale,
  repriceResaleDraft,
  repriceResaleListedItem,
  saveResaleCostSettings,
  screenResaleCandidate,
  screenResaleCandidatesBatch,
  searchResaleMarket,
  summarizeResaleProfits,
  updateResaleCandidateDecision,
  updateResaleCandidateResaleFloor,
  updateResaleDraft,
  updateResalePurchase,
} from './api';
import { useResaleCandidates, useResaleCostSettings, useResaleDrafts, useResaleInspections, useResaleLedger, useResaleListedItemAdoption, useResaleListedItemReprice, useResaleMarket, useResaleProfits, useResaleSales } from './hooks';
import type {
  ResaleAccountOption,
  ResaleCandidate,
  ResaleCostSettings,
  ResaleCostSettingsDraft,
  ResaleDraft,
  ResaleDraftCategory,
  ResaleDraftDraft,
  ResaleInspection,
  ResaleInspectionDraft,
  ResaleListedItem,
  ResaleListedItemAdoptionDraft,
  ResaleListedItemAdoptionResult,
  ResaleListedItemRepriceResult,
  ResaleMarketSearchResult,
  ResalePressure,
  ResaleProfitSummary,
  ResalePurchase,
  ResalePurchaseDraft,
  ResaleRepriceEvent,
  ResaleRepriceResult,
  ResaleReturn,
  ResaleReturnDraft,
  ResaleSale,
  ResaleSaleCandidate,
  ResaleSaleDraft,
  ResaleScreeningEntry,
  ResaleScreeningResult,
} from './types';
import {
  RESALE_LISTED_ITEM_ADOPTION_CONFLICT,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT,
  RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN,
  RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED,
} from './types';

vi.mock('./api', () => ({
  addResaleCandidate: vi.fn(),
  addResaleInspection: vi.fn(),
  addResaleReturn: vi.fn(),
  adoptResaleListedItem: vi.fn(),
  createPurchaseFromCandidate: vi.fn(),
  createResaleDraft: vi.fn(),
  createResalePurchase: vi.fn(),
  deleteResaleCandidate: vi.fn(),
  deleteResaleDraft: vi.fn(),
  deleteResalePurchase: vi.fn(),
  delistResaleDraft: vi.fn(),
  getLatestResaleInspection: vi.fn(),
  getResaleCostSettings: vi.fn(),
  listResaleAccountOptions: vi.fn(),
  listResaleCandidates: vi.fn(),
  listResaleDrafts: vi.fn(),
  listResaleInspections: vi.fn(),
  listResaleListedItems: vi.fn(),
  listResalePressures: vi.fn(),
  listResalePurchases: vi.fn(),
  listResaleRepriceEvents: vi.fn(),
  listResaleReturns: vi.fn(),
  listResaleSaleCandidates: vi.fn(),
  listResaleSales: vi.fn(),
  promoteSampleToCandidate: vi.fn(),
  publishResaleDraft: vi.fn(),
  recommendDraftCategory: vi.fn(),
  registerResaleSale: vi.fn(),
  repriceResaleDraft: vi.fn(),
  repriceResaleListedItem: vi.fn(),
  saveResaleCostSettings: vi.fn(),
  screenResaleCandidate: vi.fn(),
  screenResaleCandidatesBatch: vi.fn(),
  searchResaleMarket: vi.fn(),
  summarizeResaleProfits: vi.fn(),
  updateResaleCandidateDecision: vi.fn(),
  updateResaleCandidateResaleFloor: vi.fn(),
  updateResaleDraft: vi.fn(),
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
// floorMock 是候选回收底价保存请求的可控测试替身。
const floorMock = vi.mocked(updateResaleCandidateResaleFloor);
// removeCandidateMock 是候选删除请求的可控测试替身。
const removeCandidateMock = vi.mocked(deleteResaleCandidate);
// screenMock 是四层筛选请求的可控测试替身。
const screenMock = vi.mocked(screenResaleCandidate);
// screenBatchMock 是批量四层筛选请求的可控测试替身；一次调用只对应一次本地批量计算，不产生任何平台请求。
const screenBatchMock = vi.mocked(screenResaleCandidatesBatch);
// promoteMock 是样本转候选请求的可控测试替身。
const promoteMock = vi.mocked(promoteSampleToCandidate);
// createFromCandidateMock 是候选转采购请求的可控测试替身。
const createFromCandidateMock = vi.mocked(createPurchaseFromCandidate);
// inspectionListMock 是验货记录列表请求的可控测试替身。
const inspectionListMock = vi.mocked(listResaleInspections);
// latestInspectionMock 是最新验货记录读取请求的可控测试替身。
const latestInspectionMock = vi.mocked(getLatestResaleInspection);
// addInspectionMock 是验货记录追加请求的可控测试替身。
const addInspectionMock = vi.mocked(addResaleInspection);
// draftListMock 是上架草稿列表请求的可控测试替身。
const draftListMock = vi.mocked(listResaleDrafts);
// createDraftMock 是上架草稿生成请求的可控测试替身。
const createDraftMock = vi.mocked(createResaleDraft);
// updateDraftMock 是上架草稿覆盖请求的可控测试替身。
const updateDraftMock = vi.mocked(updateResaleDraft);
// removeDraftMock 是上架草稿删除请求的可控测试替身。
const removeDraftMock = vi.mocked(deleteResaleDraft);
// publishDraftMock 是上架草稿发布请求的可控测试替身。
const publishDraftMock = vi.mocked(publishResaleDraft);
// delistDraftMock 是上架草稿下架请求的可控测试替身；一次调用恰好对应一次平台下架请求。
const delistDraftMock = vi.mocked(delistResaleDraft);
// recommendCategoryMock 是类目推荐平台请求的可控测试替身。
const recommendCategoryMock = vi.mocked(recommendDraftCategory);
// repriceMock 是受控改价平台请求的可控测试替身；一次调用恰好对应一次平台改价请求。
const repriceMock = vi.mocked(repriceResaleDraft);
// repriceEventsMock 是改价审计列表读取的可控测试替身；该端点只读本地数据。
const repriceEventsMock = vi.mocked(listResaleRepriceEvents);
// saleCandidateListMock 是可登记成交候选读取的可控测试替身。
const saleCandidateListMock = vi.mocked(listResaleSaleCandidates);
// saleListMock 是销售单列表读取的可控测试替身。
const saleListMock = vi.mocked(listResaleSales);
// returnListMock 是退货记录读取的可控测试替身。
const returnListMock = vi.mocked(listResaleReturns);
// registerSaleMock 是销售单登记请求的可控测试替身。
const registerSaleMock = vi.mocked(registerResaleSale);
// addReturnMock 是退货登记请求的可控测试替身。
const addReturnMock = vi.mocked(addResaleReturn);
// profitsSummaryMock 是毛利看板读取的可控测试替身。
const profitsSummaryMock = vi.mocked(summarizeResaleProfits);
// pressureListMock 是压货提醒读取的可控测试替身。
const pressureListMock = vi.mocked(listResalePressures);
// listedItemsMock 是在售商品读取的可控测试替身；该端点只读本地 item_info 事实，零平台请求。
const listedItemsMock = vi.mocked(listResaleListedItems);
// adoptListedItemMock 是老商品接入请求的可控测试替身；接入会写入一张采购单，因此不得重复提交。
const adoptListedItemMock = vi.mocked(adoptResaleListedItem);
// repriceListedItemMock 是老商品改价请求的可控测试替身；一次调用恰好对应一次平台改价请求。
const repriceListedItemMock = vi.mocked(repriceResaleListedItem);

// purchase 是列表测试使用的最小采购单 UI 模型；candidateId 为 0 表示手工建立。
const purchase: ResalePurchase = {
  id: 1, candidateId: 0, sourceItemId: '', sourceUrl: '', title: 'iPad Pro', category: '', conditionNote: '', accessories: '',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '0.00',
  floorPrice: '144.33', status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

// draft 是保存测试使用的最小合法采购单草稿。
const draft: ResalePurchaseDraft = {
  sourceItemId: '', sourceUrl: '', title: 'iPad Pro', category: '', conditionNote: '', accessories: '',
  buyPrice: '100.00', buyShipping: '10.00', sellShipping: '', targetProfit: '', expectedPrice: '',
  status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0,
};

// settings 是成本参数测试使用的服务端返回值；四张筛选表与金额护栏均已设置。
const settings: ResaleCostSettings = {
  platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7,
  allowedCategories: ['平板电脑'], bannedBrandKeywords: ['苹果'], requireQualified: ['医疗器械'], virtualKeywords: ['充值卡'],
  maxBuyPrice: '500.00', minProfit: '20.00', updatedAt: 9,
};

// costDraft 是成本参数保存测试使用的最小合法草稿；四张表为空表示不限制。
const costDraft: ResaleCostSettingsDraft = {
  platformFeeBps: 100, returnLossBps: 200, defaultSellShipping: '12.00', defaultTargetProfit: '30.00', pressureDays: 7,
  allowedCategories: [], bannedBrandKeywords: [], requireQualified: [], virtualKeywords: [], maxBuyPrice: '', minProfit: '',
};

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
  // totalCountProvided 为 true 表示平台确实给出了总量 0，而不是协议字段缺失；两者在展示层必须可区分。
  totalCountProvided: true,
  hasMore: false,
};

// staleMarketResult 是应当被丢弃的过期搜索结果，关键词与统计均不同。
const staleMarketResult: ResaleMarketSearchResult = { ...marketResult, keyword: '旧关键词', totalCount: 99 };

// candidate 是候选列表测试使用的最小候选模型；回收底价未录入时为 0 分与空来源，未命中红旗与重复。
const candidate: ResaleCandidate = {
  id: 8, rawText: 'iPad Pro 11 几乎全新 120 包邮',
  parsed: {
    category: '平板电脑', brand: 'Apple', model: 'iPad Pro 11', condition: '几乎全新', accessories: '',
    freeShipping: true, askPrice: '120.00', askShipping: '0.00', sourceItemId: '', sourceUrl: '',
    confidence: {}, notes: [],
  },
  decision: '', resaleFloorCents: 0, resaleFloorSource: '', riskFlags: [], duplicateOf: [], createdAt: 1, updatedAt: 2,
};

// screening 是四层筛选测试使用的服务端留痕。
const screening: ResaleScreeningResult = {
  decision: 'buy',
  layers: [{ layer: 'hard_filter', passed: true, reason: '类目在白名单内', value: '0.00' }],
  expectedPrice: '199.00', calibrated: true, maxBid: '150.00', estimatedProfit: '30.00',
  profitPerDay: '0.00', pressureDays: 0, warnings: [],
};

// unestimableScreening 是流动性未知、日均毛利无法估算的筛选结论；它与 screening 结论不同，用于验证批量留痕按主键写回。
const unestimableScreening: ResaleScreeningResult = {
  decision: 'watch',
  layers: [{ layer: 'liquidity', passed: true, reason: '流动性未知', value: '0.00' }],
  expectedPrice: '0.00', calibrated: false, maxBid: '0.00', estimatedProfit: '-12.50',
  profitPerDay: '0.00', pressureDays: 0, warnings: [],
};

// batchEntries 是批量筛选按日均毛利降序重排后的带主键结论；响应顺序与入参一致。
const batchEntries: ResaleScreeningEntry[] = [
  { candidateId: 8, result: screening },
  { candidateId: 9, result: unestimableScreening },
];

// reversedBatchEntries 是顺序与入参完全相反的批量响应；写回留痕必须按 candidateId 对应而不是按位置对应。
const reversedBatchEntries: ResaleScreeningEntry[] = [
  { candidateId: 9, result: unestimableScreening },
  { candidateId: 8, result: screening },
];

describe('useResaleMarket', /* 当前测试组验证手动行情搜索的账号读取、单次搜索、样本转候选与竞态保护。 */ () => {
  beforeEach(/* 当前回调彻底重置行情搜索 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    accountOptionsMock.mockResolvedValue([accountOption]);
    searchMarketMock.mockResolvedValue(marketResult);
    promoteMock.mockResolvedValue(candidate);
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

  test('样本转候选按样本主键提交并返回服务端候选', /* 当前回调验证该动作全程零平台请求且不触碰搜索状态。 */ async () => {
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // promoted 是转候选成功后返回的候选。
    let promoted: ResaleCandidate | null = null;
    await act(/* promoteAction 执行一次样本转候选。 */ async () => {
      promoted = await hook.result.current.promoteSample(4);
    });
    expect(promoteMock).toHaveBeenCalledWith(4, expect.anything());
    expect(promoted).toEqual(candidate);
    expect(searchMarketMock).not.toHaveBeenCalled();
    expect(hook.result.current.promoting).toBe(false);
    expect(hook.result.current.result).toBeNull();
    hook.unmount();
  });

  test('样本转候选进行中时重复触发被拒绝且不产生第二个请求', /* 当前回调验证连点不会建出重复候选。 */ async () => {
    // resolvePromote 控制转候选请求的完成时机。
    let resolvePromote: (value: ResaleCandidate) => void = () => undefined;
    // promotePromise 是挂起中的转候选请求。
    const promotePromise = new Promise<ResaleCandidate>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolvePromote = resolve; });
    promoteMock.mockReturnValueOnce(promotePromise);
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // firstPromote 是第一次转候选，尚未完成。
    const firstPromote = hook.result.current.promoteSample(4);
    await act(/* secondPromoteAction 在第一次未完成时发起第二次转候选。 */ async () => {
      await expect(hook.result.current.promoteSample(5)).rejects.toThrow('正在录入候选池');
    });
    expect(promoteMock).toHaveBeenCalledTimes(1);
    await act(/* settlePromoteAction 让第一次转候选落地。 */ async () => {
      resolvePromote(candidate);
      await firstPromote;
    });
    expect(hook.result.current.promoting).toBe(false);
    // 第一次落地后守卫必须释放，否则后续录入会被永久拒绝。
    await act(/* thirdPromoteAction 再次发起转候选以验证守卫已释放。 */ async () => {
      await hook.result.current.promoteSample(6);
    });
    expect(promoteMock).toHaveBeenCalledTimes(2);
    hook.unmount();
  });

  test('样本转候选失败时保留错误并继续抛出', /* 当前回调验证 404 不会被静默吞成空候选。 */ async () => {
    promoteMock.mockRejectedValueOnce(new ApiError(404, { code: 'not_found', message: '行情样本不存在' }));
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* promoteAction 执行一次失败的转候选并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.promoteSample(404)).rejects.toThrow('行情样本不存在');
    });
    expect(hook.result.current.error).toBe('行情样本不存在');
    expect(hook.result.current.promoting).toBe(false);
    hook.unmount();
  });

  test('卸载后取消在飞转候选且迟到响应不再写入状态', /* 当前回调验证卸载清理会释放转候选控制器且不再写错误。 */ async () => {
    // resolvePromote 控制转候选请求的完成时机。
    let resolvePromote: (value: ResaleCandidate) => void = () => undefined;
    // promotePromise 是挂起中的转候选请求。
    const promotePromise = new Promise<ResaleCandidate>(/* promiseExecutor 把完成回调交给测试控制，用于制造卸载窗口。 */ resolve => { resolvePromote = resolve; });
    promoteMock.mockReturnValueOnce(promotePromise);
    // hook 保存行情搜索 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建行情搜索 Hook 测试实例。 */ () => useResaleMarket());
    // pendingPromote 是尚未完成的转候选请求。
    const pendingPromote = hook.result.current.promoteSample(4);
    hook.unmount();
    expect(promoteMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    await act(/* settlePromoteAction 在卸载后让迟到响应落地。 */ async () => {
      resolvePromote(candidate);
      await pendingPromote.catch(/* pendingPromoteError 是卸载后被丢弃的转候选错误。 */ () => undefined);
    });
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.result).toBeNull();
  });
});

describe('useResaleCandidates', /* 当前测试组验证选品池列表、录入、结论、筛选、删除、转采购、回收底价与竞态保护。 */ () => {
  beforeEach(/* 当前回调彻底重置选品池 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    candidateListMock.mockResolvedValue([candidate]);
    addCandidateMock.mockResolvedValue(candidate);
    decisionMock.mockResolvedValue();
    removeCandidateMock.mockResolvedValue();
    screenMock.mockResolvedValue(screening);
    screenBatchMock.mockResolvedValue(batchEntries);
    createFromCandidateMock.mockResolvedValue(purchase);
    floorMock.mockResolvedValue(candidate);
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

  test('转采购按候选主键提交且不携带覆盖值并刷新列表', /* 当前回调验证预填值全部由服务端给出，页面不代为指定买入价。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* purchaseAction 执行一次候选转采购。 */ async () => {
      await hook.result.current.createPurchaseFromCandidate(8);
    });
    expect(createFromCandidateMock).toHaveBeenCalledWith(8, undefined, expect.anything());
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('转采购失败时不刷新列表并继续抛出错误', /* 当前回调验证候选不存在不会被当成创建成功。 */ async () => {
    createFromCandidateMock.mockRejectedValueOnce(new ApiError(404, { code: 'not_found', message: '候选不存在' }));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* purchaseAction 执行一次失败的转采购并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.createPurchaseFromCandidate(404)).rejects.toThrow('候选不存在');
    });
    expect(candidateListMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('候选不存在');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('转采购成功但刷新失败时保持创建成功语义', /* 当前回调验证刷新失败不会被当成转采购失败。 */ async () => {
    candidateListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* purchaseAction 执行一次转采购并等待列表刷新失败。 */ async () => {
      await hook.result.current.createPurchaseFromCandidate(8);
    });
    expect(createFromCandidateMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('采购单已创建');
    hook.unmount();
  });

  test('转采购进行中时重复提交被忽略', /* 当前回调验证变更期间不会发出第二个请求而建出两张采购单。 */ async () => {
    // resolvePurchase 控制转采购请求的完成时机。
    let resolvePurchase: (value: ResalePurchase) => void = () => undefined;
    // purchasePromise 是挂起中的转采购请求。
    const purchasePromise = new Promise<ResalePurchase>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolvePurchase = resolve; });
    createFromCandidateMock.mockReturnValueOnce(purchasePromise);
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // firstPurchase 是第一次转采购，尚未完成。
    const firstPurchase = hook.result.current.createPurchaseFromCandidate(8);
    await act(/* secondPurchaseAction 在第一次未完成时发起第二次转采购。 */ async () => {
      await hook.result.current.createPurchaseFromCandidate(8);
    });
    expect(createFromCandidateMock).toHaveBeenCalledTimes(1);
    await act(/* settlePurchaseAction 让第一次转采购落地并等待刷新。 */ async () => {
      resolvePurchase(purchase);
      await firstPurchase;
    });
    hook.unmount();
  });

  test('回收底价按下推分值与来源提交并刷新列表', /* 当前回调验证底价不被本地改写且刷新一次。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* floorAction 保存一次回收底价。 */ async () => {
      await hook.result.current.saveResaleFloor(8, 88000, '转转询价');
    });
    expect(floorMock).toHaveBeenCalledWith(8, 88000, '转转询价', expect.anything());
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('清空回收底价时提交零分与空来源并刷新列表', /* 当前回调验证清空语义由服务端执行。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* clearAction 清空回收底价。 */ async () => {
      await hook.result.current.saveResaleFloor(8, 0, '');
    });
    expect(floorMock).toHaveBeenCalledWith(8, 0, '', expect.anything());
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('回收底价保存失败时不刷新列表并继续抛出错误', /* 当前回调验证负值等校验失败不会被当成保存成功。 */ async () => {
    floorMock.mockRejectedValueOnce(new ApiError(400, { code: 'validation_error', message: '回收底价不能为负' }));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* floorAction 执行一次失败的底价保存并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.saveResaleFloor(8, -1, '询价')).rejects.toThrow('回收底价不能为负');
    });
    expect(candidateListMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('回收底价不能为负');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('回收底价保存成功但刷新失败时保持保存成功语义', /* 当前回调验证刷新失败不会被当成底价保存失败。 */ async () => {
    candidateListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* floorAction 保存底价并等待列表刷新失败。 */ async () => {
      await hook.result.current.saveResaleFloor(8, 88000, '转转询价');
    });
    expect(floorMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('回收底价已保存');
    hook.unmount();
  });

  test('回收底价保存进行中时重复提交被忽略', /* 当前回调验证变更期间不会发出第二个底价请求。 */ async () => {
    // resolveFloor 控制底价请求的完成时机。
    let resolveFloor: (value: ResaleCandidate) => void = () => undefined;
    // floorPromise 是挂起中的底价请求。
    const floorPromise = new Promise<ResaleCandidate>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolveFloor = resolve; });
    floorMock.mockReturnValueOnce(floorPromise);
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // firstFloor 是第一次底价保存，尚未完成。
    const firstFloor = hook.result.current.saveResaleFloor(8, 88000, '转转询价');
    await act(/* secondFloorAction 在第一次未完成时发起第二次底价保存。 */ async () => {
      await hook.result.current.saveResaleFloor(8, 66000, '其他询价');
    });
    expect(floorMock).toHaveBeenCalledTimes(1);
    await act(/* settleFloorAction 让第一次底价保存落地并等待刷新。 */ async () => {
      resolveFloor(candidate);
      await firstFloor;
    });
    hook.unmount();
  });

  test('批量筛选一次提交全部主键、按主键写回留痕并只刷新一次列表', /* 当前回调验证一次批量筛选只对应一次本地计算请求且返回排序结果。 */ async () => {
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // ranked 保存本次批量筛选返回的排序结果；初始为 null 表示尚未取得任何结果。
    let ranked: ResaleScreeningEntry[] | null = null;
    await act(/* batchAction 执行一次批量筛选并记录返回值。 */ async () => {
      ranked = await hook.result.current.screenCandidatesBatch([8, 9]);
    });
    expect(screenBatchMock).toHaveBeenCalledWith([8, 9], expect.anything());
    expect(ranked).toEqual(batchEntries);
    expect(hook.result.current.screeningResults[8]).toEqual(screening);
    expect(hook.result.current.screeningResults[9]).toEqual(unestimableScreening);
    expect(candidateListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('批量筛选按响应里的候选主键写回留痕而不是按位置', /* 当前回调验证逆序响应仍能把结论对应回正确候选。 */ async () => {
    screenBatchMock.mockResolvedValueOnce(reversedBatchEntries);
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    await act(/* batchAction 用逆序响应执行一次批量筛选。 */ async () => {
      await hook.result.current.screenCandidatesBatch([8, 9]);
    });
    expect(hook.result.current.screeningResults[8]).toEqual(screening);
    expect(hook.result.current.screeningResults[9]).toEqual(unestimableScreening);
    hook.unmount();
  });

  test('批量筛选失败时不刷新列表、不写留痕并继续抛出错误', /* 当前回调验证批量筛选失败不会被静默吞成空结果。 */ async () => {
    screenBatchMock.mockRejectedValueOnce(new Error('选品池为空'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* batchAction 执行一次失败的批量筛选并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.screenCandidatesBatch([8])).rejects.toThrow('选品池为空');
    });
    expect(candidateListMock).not.toHaveBeenCalled();
    expect(hook.result.current.screeningResults).toEqual({});
    expect(hook.result.current.error).toBe('选品池为空');
    hook.unmount();
  });

  test('批量筛选进行中时重复触发直接返回 null 且不发出第二个请求', /* 当前回调验证在飞守卫从源头限流而不是取消已发出的请求。 */ async () => {
    // resolveBatch 控制批量筛选请求的完成时机。
    let resolveBatch: (value: ResaleScreeningEntry[]) => void = () => undefined;
    // batchPromise 是挂起中的批量筛选请求。
    const batchPromise = new Promise<ResaleScreeningEntry[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveBatch = resolve; });
    screenBatchMock.mockReturnValueOnce(batchPromise);
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // firstBatch 是尚未完成的首次批量筛选。
    let firstBatch: Promise<ResaleScreeningEntry[] | null> = Promise.resolve(null);
    await act(/* firstBatchAction 发起一次挂起的批量筛选。 */ async () => {
      firstBatch = hook.result.current.screenCandidatesBatch([8, 9]);
    });
    await act(/* secondBatchAction 在首次未完成时再次调用并断言直接返回 null。 */ async () => {
      await expect(hook.result.current.screenCandidatesBatch([8, 9])).resolves.toBeNull();
    });
    expect(screenBatchMock).toHaveBeenCalledTimes(1);
    await act(/* settleBatchAction 让首次批量筛选落地并等待列表刷新。 */ async () => {
      resolveBatch(batchEntries);
      await firstBatch;
    });
    expect(hook.result.current.screeningResults[8]).toEqual(screening);
    hook.unmount();
  });

  test('批量筛选被取消时返回 null 且不展示错误', /* 当前回调验证取消不当作失败提示，也不会凭空刷新列表。 */ async () => {
    screenBatchMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // ranked 保存本次批量筛选返回值；被取消时必须保持 null 而不是空数组。
    let ranked: ResaleScreeningEntry[] | null = batchEntries;
    await act(/* batchAction 执行一次被取消的批量筛选并记录返回值。 */ async () => {
      ranked = await hook.result.current.screenCandidatesBatch([8]);
    });
    expect(ranked).toBeNull();
    expect(hook.result.current.error).toBe('');
    expect(candidateListMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('批量筛选成功但刷新失败时仍返回排序结果', /* 当前回调验证刷新失败不会让已完成的排序结果丢失。 */ async () => {
    candidateListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存选品池 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建选品池 Hook 测试实例。 */ () => useResaleCandidates());
    // ranked 保存本次批量筛选返回值；列表刷新失败时仍必须给出排序结果。
    let ranked: ResaleScreeningEntry[] | null = null;
    await act(/* batchAction 执行批量筛选并等待列表刷新失败。 */ async () => {
      ranked = await hook.result.current.screenCandidatesBatch([8, 9]);
    });
    expect(ranked).toEqual(batchEntries);
    expect(hook.result.current.error).toContain('批量筛选已完成，但列表刷新失败');
    hook.unmount();
  });
});

// inspection 是验货记录测试使用的最小验货记录 UI 模型，结论为通过。
const inspection: ResaleInspection = {
  id: 21, purchaseId: 1, result: 'pass', unboxed: false, accessories: '原装充电器', serialNo: 'SN-001',
  flawNote: '', imageIds: [7], inspectedAt: 100, createdAt: 101,
};

// inspectionDraft 是追加验货记录测试使用的最小合法验货草稿，结论已显式选定。
const inspectionDraft: ResaleInspectionDraft = {
  result: 'pass', unboxed: false, accessories: '原装充电器', serialNo: 'SN-001', flawNote: '', imageIds: [7], inspectedAt: 0,
};

describe('useResaleInspections', /* 当前测试组验证验货记录的选择、列表、追加与竞态保护。 */ () => {
  beforeEach(/* 当前回调彻底重置验货 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    listMock.mockResolvedValue([purchase]);
    inspectionListMock.mockResolvedValue([inspection]);
    addInspectionMock.mockResolvedValue(inspection);
  });

  test('采购台账读取成功后写入可选采购单', /* 当前回调验证首屏只读本地数据。 */ async () => {
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* loadAction 执行一次采购台账读取。 */ async () => {
      await hook.result.current.loadPurchases();
    });
    expect(hook.result.current.purchases).toEqual([purchase]);
    expect(hook.result.current.loading).toBe(false);
    expect(inspectionListMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('未选择采购单时读取验货记录只清空列表且不发请求', /* 当前回调验证没有选择对象时不会凭空发起请求。 */ async () => {
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* loadAction 在未选择采购单时执行一次验货记录读取。 */ async () => {
      await hook.result.current.loadInspections();
    });
    expect(inspectionListMock).not.toHaveBeenCalled();
    expect(hook.result.current.inspections).toEqual([]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('切换采购单后按新主键读取验货记录', /* 当前回调验证选择变更会触发一次且仅一次读取。 */ async () => {
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* changeAction 选定一个采购单并等待记录读取。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    expect(hook.result.current.purchaseId).toBe(1);
    expect(inspectionListMock).toHaveBeenCalledWith(1, expect.anything());
    expect(hook.result.current.inspections).toEqual([inspection]);
    hook.unmount();
  });

  test('切换为 null 时清空记录列表且不发请求', /* 当前回调验证清空选择不会保留上一采购单的记录。 */ async () => {
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* selectAction 先选定一个采购单以产生记录。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* clearAction 把选择清空为 null。 */ async () => {
      await hook.result.current.changePurchaseId(null);
    });
    expect(hook.result.current.purchaseId).toBeNull();
    expect(hook.result.current.inspections).toEqual([]);
    expect(inspectionListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('追加验货记录成功后只触发一次追加与刷新', /* 当前回调验证追加不会重复提交。 */ async () => {
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* addAction 执行一次验货记录追加。 */ async () => {
      await hook.result.current.addInspection(inspectionDraft);
    });
    expect(addInspectionMock).toHaveBeenCalledWith(1, inspectionDraft, expect.anything());
    expect(inspectionListMock).toHaveBeenCalledTimes(2);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('未选择采购单时追加被拒绝且不发起请求', /* 当前回调验证不会写出归属不明的验货记录。 */ async () => {
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* addAction 在未选择采购单时尝试追加并断言错误向页面抛出。 */ async () => {
      await expect(hook.result.current.addInspection(inspectionDraft)).rejects.toThrow('请先选择要验货的采购单');
    });
    expect(addInspectionMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('请先选择要验货的采购单');
    hook.unmount();
  });

  test('追加失败时不刷新列表并继续抛出错误', /* 当前回调验证原始变更失败仍向页面抛出。 */ async () => {
    addInspectionMock.mockRejectedValueOnce(new Error('验货结论不合法'));
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* addAction 执行一次失败的追加并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.addInspection(inspectionDraft)).rejects.toThrow('验货结论不合法');
    });
    expect(inspectionListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toBe('验货结论不合法');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('追加成功但刷新失败时保持追加成功语义', /* 当前回调验证刷新失败不会被当成追加失败。 */ async () => {
    inspectionListMock.mockResolvedValueOnce([inspection]).mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* addAction 执行一次追加并等待列表刷新失败。 */ async () => {
      await hook.result.current.addInspection(inspectionDraft);
    });
    expect(addInspectionMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('验货记录已保存');
    hook.unmount();
  });

  test('变更进行中时重复追加被忽略', /* 当前回调验证追加期间不会发出第二个请求。 */ async () => {
    // resolveAdd 控制追加请求的完成时机。
    let resolveAdd: (value: ResaleInspection) => void = () => undefined;
    // addPromise 是挂起中的追加请求。
    const addPromise = new Promise<ResaleInspection>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolveAdd = resolve; });
    addInspectionMock.mockReturnValueOnce(addPromise);
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    // firstAdd 是第一次追加，尚未完成。
    const firstAdd = hook.result.current.addInspection(inspectionDraft);
    await act(/* secondAddAction 在第一次追加未完成时发起第二次追加。 */ async () => {
      await hook.result.current.addInspection(inspectionDraft);
    });
    expect(addInspectionMock).toHaveBeenCalledTimes(1);
    await act(/* settleAddAction 让第一次追加落地并等待刷新。 */ async () => {
      resolveAdd(inspection);
      await firstAdd;
    });
    hook.unmount();
  });

  test('过期列表响应不会覆盖最新验货记录', /* 当前回调验证代次保护。 */ async () => {
    // resolveFirst 控制第一次列表请求的完成时机。
    let resolveFirst: (value: ResaleInspection[]) => void = () => undefined;
    // firstPromise 是挂起中的首次列表请求。
    const firstPromise = new Promise<ResaleInspection[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期响应。 */ resolve => { resolveFirst = resolve; });
    inspectionListMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([inspection]);
    // hook 保存验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建验货 Hook 测试实例。 */ () => useResaleInspections());
    // pendingLoad 是尚未完成的首次列表请求。
    const pendingLoad = hook.result.current.changePurchaseId(1);
    await act(/* reloadAction 在首次请求未完成时发起第二次请求。 */ async () => {
      await hook.result.current.loadInspections();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst([]);
      await pendingLoad.catch(/* pendingError 是被取消的首次请求错误。 */ () => undefined);
    });
    expect(hook.result.current.inspections).toEqual([inspection]);
    hook.unmount();
  });

  test('StrictMode 重挂载后仍能写入验货记录', /* 当前回调验证模拟卸载不会永久阻断最新列表响应。 */ async () => {
    // hook 保存 StrictMode 下验货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 验货 Hook 测试实例。 */ () => useResaleInspections(), { wrapper: strictModeWrapper });
    await act(/* selectAction 选定一个采购单并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    expect(hook.result.current.inspections).toEqual([inspection]);
    expect(inspectionListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });
});

// listing 是上架草稿测试使用的最小草稿 UI 模型；发货地为 null 表示使用者尚未选择，writeDegradedReason 为空串表示文案由 AI 生成。
const listing: ResaleDraft = {
  id: 31, purchaseId: 1, listedCookieId: 'cookie-1', title: 'iPad Pro 11 几乎全新', description: '自用闲置',
  price: '199.00', originalPrice: '0.00', quantity: 1, postageMode: 'free', postage: '0.00', location: null,
  catId: 'cat-1', catName: '平板电脑', channelCatId: 'channel-1', tbCatId: '', imageIds: [7],
  status: 'draft', publishedItemId: '', publishedItemUrl: '', writeDegradedReason: '', createdAt: 1, updatedAt: 2, delistedAtUnix: 0,
};

// listingDraft 是上架草稿编辑测试使用的最小合法草稿；标题非空，因为编辑端口没有写稿兜底。
const listingDraft: ResaleDraftDraft = {
  listedCookieId: 'cookie-1', title: 'iPad Pro 11 几乎全新', description: '自用闲置',
  price: '199.00', originalPrice: '', quantity: 1, postageMode: 'free', postage: '0.00', location: null,
  catId: 'cat-1', catName: '平板电脑', channelCatId: 'channel-1', tbCatId: '', imageIds: [7],
};

// category 是类目推荐测试使用的平台返回类目。
const category: ResaleDraftCategory = { catId: 'cat-1', catName: '平板电脑', channelCatId: 'channel-1', tbCatId: '' };

// repriceResult 是一次成功受控降价的直接结论；金额都是服务端给出的元字符串，Hook 不重算。
const repriceResult: ResaleRepriceResult = {
  draftId: 31, beforePrice: '899.00', appliedPrice: '799.00', floorPrice: '700.00', skipped: false,
  reason: '已向平台发出恰好一次改价请求并取得成功回执',
};

// appliedRepriceEvent 是已生效的改价审计行；platformContacted 为 true 表示平台确实收到了改价请求。
const appliedRepriceEvent: ResaleRepriceEvent = {
  id: 301, purchaseId: 1, draftId: 31, cookieId: 'cookie-1', itemId: 'item-1',
  beforePrice: '899.00', afterPrice: '799.00', floorPrice: '700.00', status: 'applied', platformContacted: true, source: 'manual',
  reason: '已向平台发出恰好一次改价请求并取得成功回执', createdAt: 1700000500,
};

// staleRepriceEvent 是应当被代次保护丢弃的过期审计行；金额与状态均不同，一旦写入就能被发现。
const staleRepriceEvent: ResaleRepriceEvent = { ...appliedRepriceEvent, id: 302, beforePrice: '999.00', status: 'skipped', platformContacted: false };

describe('useResaleDrafts', /* 当前测试组验证上架草稿的列表、可选数据、门禁读数、变更、发布与类目推荐单次约束。 */ () => {
  beforeEach(/* 当前回调彻底重置上架草稿 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    draftListMock.mockResolvedValue([listing]);
    listMock.mockResolvedValue([purchase]);
    accountOptionsMock.mockResolvedValue([accountOption]);
    latestInspectionMock.mockResolvedValue(inspection);
    createDraftMock.mockResolvedValue(listing);
    updateDraftMock.mockResolvedValue(listing);
    removeDraftMock.mockResolvedValue();
    publishDraftMock.mockResolvedValue(listing);
    delistDraftMock.mockResolvedValue(listing);
    recommendCategoryMock.mockResolvedValue(category);
    repriceMock.mockResolvedValue(repriceResult);
    repriceEventsMock.mockResolvedValue([appliedRepriceEvent]);
  });

  test('首屏列表加载成功后写入草稿', /* 当前回调验证列表只读本地数据。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* loadAction 执行一次草稿列表读取。 */ async () => {
      await hook.result.current.loadDrafts();
    });
    expect(hook.result.current.drafts).toEqual([listing]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('可选数据并行读取各只发一次并写入台账与账号', /* 当前回调验证两个互不依赖的读取同时发起。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* loadAction 执行一次可选数据读取。 */ async () => {
      await hook.result.current.loadOptions();
    });
    expect(listMock).toHaveBeenCalledTimes(1);
    expect(accountOptionsMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.purchases).toEqual([purchase]);
    expect(hook.result.current.accounts).toEqual([accountOption]);
    expect(hook.result.current.loadingOptions).toBe(false);
    hook.unmount();
  });

  test('可选数据读取失败时保留错误并继续抛出', /* 当前回调验证整体失败语义。 */ async () => {
    accountOptionsMock.mockRejectedValueOnce(new Error('账号读取失败'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* loadAction 执行一次失败的可选数据读取并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.loadOptions()).rejects.toThrow('账号读取失败');
    });
    expect(hook.result.current.error).toBe('账号读取失败');
    expect(hook.result.current.loadingOptions).toBe(false);
    hook.unmount();
  });

  test('门禁读数写入最新验货记录并记录所属采购单', /* 当前回调验证门禁依据来自最新一条验货记录。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* gateAction 读取一次门禁。 */ async () => {
      await hook.result.current.checkGate(1);
    });
    expect(latestInspectionMock).toHaveBeenCalledWith(1, expect.anything());
    expect(hook.result.current.latestInspection).toEqual(inspection);
    expect(hook.result.current.latestInspectionPurchaseId).toBe(1);
    hook.unmount();
  });

  test('门禁读到空记录时保持 null 且不当作已通过', /* 当前回调验证尚无验货记录不会被当成通过。 */ async () => {
    latestInspectionMock.mockResolvedValueOnce(null);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* gateAction 读取一次没有记录的采购单门禁。 */ async () => {
      await hook.result.current.checkGate(1);
    });
    expect(hook.result.current.latestInspection).toBeNull();
    expect(hook.result.current.latestInspectionPurchaseId).toBe(1);
    hook.unmount();
  });

  test('切换采购单后过期门禁读数不会覆盖最新读数', /* 当前回调验证旧读数不会套到新选择上。 */ async () => {
    // resolveFirst 控制第一次门禁读数的完成时机。
    let resolveFirst: (value: ResaleInspection | null) => void = () => undefined;
    // firstPromise 是挂起中的首次门禁读数。
    const firstPromise = new Promise<ResaleInspection | null>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期读数。 */ resolve => { resolveFirst = resolve; });
    latestInspectionMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce(inspection);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // pendingGate 是尚未完成的首次门禁读数。
    const pendingGate = hook.result.current.checkGate(1);
    await act(/* secondGateAction 在首次读数未完成时切换到另一个采购单。 */ async () => {
      await hook.result.current.checkGate(2);
    });
    await act(/* settleAction 让过期的首次读数落地。 */ async () => {
      resolveFirst(null);
      await pendingGate.catch(/* pendingError 是被取消的首次门禁读数错误。 */ () => undefined);
    });
    expect(hook.result.current.latestInspection).toEqual(inspection);
    expect(hook.result.current.latestInspectionPurchaseId).toBe(2);
    hook.unmount();
  });

  test('生成草稿成功后只触发一次生成与刷新', /* 当前回调验证生成不会重复提交。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* createAction 执行一次草稿生成。 */ async () => {
      await hook.result.current.createDraft(1, listingDraft);
    });
    expect(createDraftMock).toHaveBeenCalledWith(1, listingDraft, expect.anything());
    expect(draftListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('生成失败时不刷新列表并继续抛出错误', /* 当前回调验证门禁拒绝时页面能拿到可读错误。 */ async () => {
    createDraftMock.mockRejectedValueOnce(new Error('该采购单最新验货结论不是通过'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* createAction 执行一次失败的生成并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.createDraft(1, listingDraft)).rejects.toThrow('不是通过');
    });
    expect(draftListMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toContain('不是通过');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('生成成功但刷新失败时保持生成成功语义', /* 当前回调验证刷新失败不会被当成生成失败。 */ async () => {
    draftListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* createAction 执行一次生成并等待列表刷新失败。 */ async () => {
      await hook.result.current.createDraft(1, listingDraft);
    });
    expect(createDraftMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toContain('上架草稿已生成');
    hook.unmount();
  });

  test('覆盖、删除、发布与下架各自只发一次请求并刷新列表', /* 当前回调验证四种变更的请求形状与唯一刷新。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* updateAction 执行一次草稿覆盖。 */ async () => {
      await hook.result.current.updateDraft(31, listingDraft);
    });
    await act(/* removeAction 执行一次草稿删除。 */ async () => {
      await hook.result.current.removeDraft(31);
    });
    await act(/* publishAction 执行一次草稿发布。 */ async () => {
      await hook.result.current.publishDraft(31);
    });
    await act(/* delistAction 执行一次草稿下架。 */ async () => {
      await hook.result.current.delistDraft(31);
    });
    expect(updateDraftMock).toHaveBeenCalledWith(31, listingDraft, expect.anything());
    expect(removeDraftMock).toHaveBeenCalledWith(31, expect.anything());
    expect(publishDraftMock).toHaveBeenCalledWith(31, expect.anything());
    expect(delistDraftMock).toHaveBeenCalledWith(31, expect.anything());
    expect(draftListMock).toHaveBeenCalledTimes(4);
    hook.unmount();
  });

  test('下架失败时不刷新列表且继续抛出错误', /* 当前回调验证平台拒绝或结果不确定都不会被静默成成功。 */ async () => {
    delistDraftMock.mockRejectedValueOnce(new Error('下架结果不确定，需人工核对'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* delistAction 发起一次必然失败的下架。 */ async () => {
      await expect(hook.result.current.delistDraft(31)).rejects.toThrow('下架结果不确定，需人工核对');
    });
    expect(delistDraftMock).toHaveBeenCalledTimes(1);
    expect(draftListMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toContain('下架结果不确定，需人工核对');
    hook.unmount();
  });

  test('变更进行中时重复提交被忽略', /* 当前回调验证变更期间不会发出第二个请求。 */ async () => {
    // resolveCreate 控制生成请求的完成时机。
    let resolveCreate: (value: ResaleDraft) => void = () => undefined;
    // createPromise 是挂起中的生成请求。
    const createPromise = new Promise<ResaleDraft>(/* promiseExecutor 把完成回调交给测试控制，用于制造并发窗口。 */ resolve => { resolveCreate = resolve; });
    createDraftMock.mockReturnValueOnce(createPromise);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // firstCreate 是第一次生成，尚未完成。
    const firstCreate = hook.result.current.createDraft(1, listingDraft);
    await act(/* secondCreateAction 在第一次生成未完成时发起第二次生成。 */ async () => {
      await hook.result.current.createDraft(1, listingDraft);
    });
    expect(createDraftMock).toHaveBeenCalledTimes(1);
    await act(/* settleCreateAction 让第一次生成落地并等待刷新。 */ async () => {
      resolveCreate(listing);
      await firstCreate;
    });
    hook.unmount();
  });

  test('过期列表响应不会覆盖最新草稿', /* 当前回调验证代次保护。 */ async () => {
    // resolveFirst 控制第一次列表请求的完成时机。
    let resolveFirst: (value: ResaleDraft[]) => void = () => undefined;
    // firstPromise 是挂起中的首次列表请求。
    const firstPromise = new Promise<ResaleDraft[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造过期响应。 */ resolve => { resolveFirst = resolve; });
    draftListMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([listing]);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // pendingLoad 是尚未完成的首次列表请求。
    const pendingLoad = hook.result.current.loadDrafts();
    await act(/* reloadAction 在首次请求未完成时发起第二次请求。 */ async () => {
      await hook.result.current.loadDrafts();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst([]);
      await pendingLoad.catch(/* pendingError 是被取消的首次请求错误。 */ () => undefined);
    });
    expect(hook.result.current.drafts).toEqual([listing]);
    hook.unmount();
  });

  test('类目推荐成功后返回平台类目', /* 当前回调验证推荐只在显式调用时发起一次。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // recommended 保存本次推荐返回值。
    let recommended: ResaleDraftCategory | null = null;
    await act(/* recommendAction 执行一次类目推荐并记录返回值。 */ async () => {
      recommended = await hook.result.current.recommendCategory('cookie-1', 'iPad Pro');
    });
    expect(recommendCategoryMock).toHaveBeenCalledWith('cookie-1', 'iPad Pro', expect.anything());
    expect(recommended).toEqual(category);
    expect(hook.result.current.recommending).toBe(false);
    hook.unmount();
  });

  test('类目推荐在飞期间重复调用直接返回 null 且不发出第二个平台请求', /* 当前回调验证源头限流而不是取消已发出的请求。 */ async () => {
    // resolveRecommend 控制首次推荐请求的完成时机。
    let resolveRecommend: (value: ResaleDraftCategory | null) => void = () => undefined;
    // recommendPromise 是挂起中的首次推荐请求。
    const recommendPromise = new Promise<ResaleDraftCategory | null>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveRecommend = resolve; });
    recommendCategoryMock.mockReturnValueOnce(recommendPromise);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // firstRecommend 是尚未完成的首次推荐请求。
    let firstRecommend: Promise<ResaleDraftCategory | null> = Promise.resolve(null);
    await act(/* firstRecommendAction 发起一次挂起的类目推荐。 */ async () => {
      firstRecommend = hook.result.current.recommendCategory('cookie-1', 'iPad Pro');
    });
    await act(/* secondRecommendAction 在首次推荐未完成时再次调用并断言直接返回 null。 */ async () => {
      await expect(hook.result.current.recommendCategory('cookie-1', 'iPad Pro')).resolves.toBeNull();
    });
    expect(recommendCategoryMock).toHaveBeenCalledTimes(1);
    await act(/* settleRecommendAction 让首次推荐落地。 */ async () => {
      resolveRecommend(category);
      await firstRecommend;
    });
    expect(hook.result.current.recommending).toBe(false);
    hook.unmount();
  });

  test('平台推荐 success 为 false 时返回 null', /* 当前回调验证不可信类目不会被写入草稿。 */ async () => {
    recommendCategoryMock.mockResolvedValueOnce(null);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // recommended 保存本次推荐返回值。
    let recommended: ResaleDraftCategory | null = category;
    await act(/* recommendAction 执行一次推荐并记录返回值。 */ async () => {
      recommended = await hook.result.current.recommendCategory('cookie-1', 'iPad Pro');
    });
    expect(recommended).toBeNull();
    expect(hook.result.current.error).toBe('');
    hook.unmount();
  });

  test('类目推荐被取消时返回 null 且不展示错误', /* 当前回调验证取消不当作失败提示。 */ async () => {
    recommendCategoryMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // recommended 保存本次推荐返回值。
    let recommended: ResaleDraftCategory | null = category;
    await act(/* recommendAction 执行一次被取消的推荐并记录返回值。 */ async () => {
      recommended = await hook.result.current.recommendCategory('cookie-1', 'iPad Pro');
    });
    expect(recommended).toBeNull();
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.recommending).toBe(false);
    hook.unmount();
  });

  test('类目推荐失败时保留错误并继续抛出', /* 当前回调验证风控或平台错误能被页面看到。 */ async () => {
    recommendCategoryMock.mockRejectedValueOnce(new Error('平台返回风控校验'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* recommendAction 执行一次失败的推荐并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.recommendCategory('cookie-1', 'iPad Pro')).rejects.toThrow('风控');
    });
    expect(hook.result.current.error).toContain('风控');
    expect(hook.result.current.recommending).toBe(false);
    hook.unmount();
  });

  test('StrictMode 重挂载后仍能写入草稿列表', /* 当前回调验证模拟卸载不会永久阻断最新列表响应。 */ async () => {
    // hook 保存 StrictMode 下上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 上架草稿 Hook 测试实例。 */ () => useResaleDrafts(), { wrapper: strictModeWrapper });
    await act(/* loadAction 执行一次列表读取并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.loadDrafts();
    });
    expect(hook.result.current.drafts).toEqual([listing]);
    expect(draftListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('改价成功后返回结论、不刷新草稿列表但刷新审计', /* 当前回调验证改价只改平台价而不重读草稿列表，同时成败两侧都读一次审计。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // repriced 保存本次改价返回值；null 表示被在飞守卫拦下。
    let repriced: ResaleRepriceResult | null = null;
    await act(/* repriceAction 执行一次受控改价并记录返回值。 */ async () => {
      repriced = await hook.result.current.repriceDraft(31, '799.00');
    });
    expect(repriceMock).toHaveBeenCalledWith(31, '799.00', true, expect.anything());
    expect(repriced).toEqual(repriceResult);
    expect(draftListMock).not.toHaveBeenCalled();
    expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything());
    expect(hook.result.current.repriceEvents).toEqual([appliedRepriceEvent]);
    expect(hook.result.current.repricing).toBe(false);
    expect(hook.result.current.repriceError).toBe('');
    hook.unmount();
  });

  test('改价进行中时重复触发直接返回 null 且不发出第二个平台请求', /* 当前回调验证在飞守卫从源头限流而不是取消已发出的改价请求。 */ async () => {
    // resolveReprice 控制首次改价请求的完成时机。
    let resolveReprice: (value: ResaleRepriceResult) => void = () => undefined;
    // repricePromise 是挂起中的首次改价请求。
    const repricePromise = new Promise<ResaleRepriceResult>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveReprice = resolve; });
    repriceMock.mockReturnValueOnce(repricePromise);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // firstReprice 是尚未完成的首次改价请求。
    let firstReprice: Promise<ResaleRepriceResult | null> = Promise.resolve(null);
    await act(/* firstRepriceAction 发起一次挂起的改价。 */ async () => {
      firstReprice = hook.result.current.repriceDraft(31, '799.00');
    });
    await act(/* secondRepriceAction 在首次未完成时再次调用并断言直接返回 null。 */ async () => {
      await expect(hook.result.current.repriceDraft(31, '699.00')).resolves.toBeNull();
    });
    expect(repriceMock).toHaveBeenCalledTimes(1);
    await act(/* settleRepriceAction 让首次改价落地并等待审计刷新。 */ async () => {
      resolveReprice(repriceResult);
      await firstReprice;
    });
    expect(hook.result.current.repricing).toBe(false);
    hook.unmount();
  });

  test('改价失败时继续抛出错误、刷新审计且不污染草稿列表错误', /* 当前回调验证被闸门拦下的失败同样写审计，并且失败原因不写进列表共享 error。 */ async () => {
    repriceMock.mockRejectedValueOnce(new ApiError(409, { code: 'conflict', message: '改价结果不确定，需人工核对' }));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把状态更新写入结果。
    await act(/* repriceAction 执行一次失败的改价并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.repriceDraft(31, '699.00')).rejects.toThrow('改价结果不确定，需人工核对');
    });
    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything());
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.repricing).toBe(false);
    hook.unmount();
  });

  test('改价在飞期间被取消时仍抛出错误、仍刷新审计且不写改价错误', /* 当前回调验证取消不会静默成成功，因为平台可能已收到请求，页面不得自动重放。 */ async () => {
    repriceMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把状态更新写入结果。
    await act(/* repriceAction 执行一次被取消的改价并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.repriceDraft(31, '799.00')).rejects.toThrow('请求已取消');
    });
    expect(hook.result.current.repriceError).toBe('');
    expect(hook.result.current.error).toBe('');
    expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything());
    hook.unmount();
  });

  test('改价成功但审计刷新失败时仍返回成功结论', /* 当前回调验证审计是旁路记录：它的失败不得把已生效的改价翻转成失败。 */ async () => {
    repriceEventsMock.mockRejectedValueOnce(new Error('审计读取失败'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // repriced 保存本次改价返回值；审计刷新失败时仍必须是成功结论而不是 null 或抛错。
    let repriced: ResaleRepriceResult | null = null;
    await act(/* repriceAction 执行一次改价并记录返回值。 */ async () => {
      repriced = await hook.result.current.repriceDraft(31, '799.00');
    });
    expect(repriced).toEqual(repriceResult);
    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect(draftListMock).not.toHaveBeenCalled();
    // 审计失败原因只写进改价错误，不污染草稿列表的共享 error，因此页面不会多出一个错误横幅。
    await waitFor(/* auditErrorAssertion 等待旁路审计刷新把失败原因写入改价错误。 */ () => expect(hook.result.current.repriceError).toBe('审计读取失败'));
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.repricing).toBe(false);
    hook.unmount();
  });

  test('改价失败且审计刷新也失败时抛出的是改价错误而不是审计错误', /* 当前回调验证旁路审计不得顶替改价本身的失败原因。 */ async () => {
    repriceMock.mockRejectedValueOnce(new ApiError(409, { code: 'conflict', message: '改价结果不确定，需人工核对' }));
    repriceEventsMock.mockRejectedValueOnce(new Error('审计读取失败'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把状态更新写入结果。
    await act(/* repriceAction 执行一次失败的改价并断言抛出的是改价错误。 */ async () => {
      await expect(hook.result.current.repriceDraft(31, '699.00')).rejects.toThrow('改价结果不确定，需人工核对');
    });
    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.repricing).toBe(false);
    hook.unmount();
  });

  test('改价审计读取缺省使用五十条上限', /* 当前回调验证审计读取的默认条数与页面展开审计时使用的常量一致。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* loadAction 不传上限执行一次审计读取。 */ async () => {
      await hook.result.current.loadRepriceEvents();
    });
    expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything());
    expect(hook.result.current.repriceEvents).toEqual([appliedRepriceEvent]);
    expect(hook.result.current.repriceLoading).toBe(false);
    hook.unmount();
  });

  test('改价审计读取把显式上限原样透传给服务端', /* 当前回调验证页面不会在本地改写使用者指定的条数。 */ async () => {
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* loadAction 以二百条上限执行一次审计读取。 */ async () => {
      await hook.result.current.loadRepriceEvents(200);
    });
    expect(repriceEventsMock).toHaveBeenCalledWith(200, expect.anything());
    hook.unmount();
  });

  test('过期审计响应不会覆盖最新审计列表', /* 当前回调验证审计读取的代次保护。 */ async () => {
    // [firstPromise, resolveFirst] 是挂起中的首次审计读取及其完成回调，用于制造过期响应。
    const [firstPromise, resolveFirst] = pendingResponse<ResaleRepriceEvent[]>();
    repriceEventsMock.mockReturnValueOnce(firstPromise).mockResolvedValueOnce([appliedRepriceEvent]);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // pendingLoad 是尚未完成的首次审计读取。
    const pendingLoad = hook.result.current.loadRepriceEvents();
    await act(/* reloadAction 在首次读取未完成时发起第二次读取。 */ async () => {
      await hook.result.current.loadRepriceEvents();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveFirst([staleRepriceEvent]);
      await pendingLoad.catch(/* pendingError 是被取消的首次读取错误。 */ () => undefined);
    });
    expect(hook.result.current.repriceEvents).toEqual([appliedRepriceEvent]);
    hook.unmount();
  });

  test('改价审计读取失败时写入改价错误、继续抛出且不污染草稿列表错误', /* 当前回调验证审计读取失败只在改价面板内展示，不会变成第二个错误横幅。 */ async () => {
    repriceEventsMock.mockRejectedValueOnce(new Error('审计读取失败'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setRepriceError 写入结果。
    await act(/* loadAction 执行一次失败的审计读取并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.loadRepriceEvents()).rejects.toThrow('审计读取失败');
    });
    expect(hook.result.current.repriceError).toBe('审计读取失败');
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.repriceLoading).toBe(false);
    hook.unmount();
  });

  test('改价审计读取被取消时不写改价错误也不抛出', /* 当前回调验证取消不当作失败提示。 */ async () => {
    repriceEventsMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    await act(/* loadAction 执行一次被取消的审计读取。 */ async () => {
      await expect(hook.result.current.loadRepriceEvents()).resolves.toBeUndefined();
    });
    expect(hook.result.current.repriceError).toBe('');
    expect(hook.result.current.repriceLoading).toBe(false);
    hook.unmount();
  });

  test('卸载后取消在飞审计读取且迟到响应不再写入状态', /* 当前回调验证卸载清理会释放审计控制器并推进代次。 */ async () => {
    // [auditPromise, resolveAudit] 是挂起中的审计读取及其完成回调，用于制造卸载窗口。
    const [auditPromise, resolveAudit] = pendingResponse<ResaleRepriceEvent[]>();
    repriceEventsMock.mockReturnValueOnce(auditPromise);
    // hook 保存上架草稿 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建上架草稿 Hook 测试实例。 */ () => useResaleDrafts());
    // pendingLoad 是尚未完成的审计读取。
    const pendingLoad = hook.result.current.loadRepriceEvents();
    hook.unmount();
    expect(repriceEventsMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    await act(/* settleAction 在卸载后让迟到响应落地。 */ async () => {
      resolveAudit([staleRepriceEvent]);
      await pendingLoad.catch(/* pendingError 是卸载后被丢弃的读取错误。 */ () => undefined);
    });
    expect(hook.result.current.repriceEvents).toEqual([]);
    expect(hook.result.current.repriceError).toBe('');
  });
});

// saleCandidate 是成交登记测试使用的最小候选订单，金额可解析且尚未登记过销售单。
const saleCandidate: ResaleSaleCandidate = {
  orderId: 'order-1', cookieId: 'cookie-1', itemId: 'item-1', amount: '¥199.00', amountPrice: '199.00',
  amountValid: true, quantity: '1', orderStatus: 'paid', buyerId: 'buyer-1', createdAt: '2026-01-01', paidAt: '2026-01-02',
  alreadyRegistered: false,
};

// registeredCandidate 是登记成交后重新读取到的候选，同一订单已标记为已登记。
const registeredCandidate: ResaleSaleCandidate = { ...saleCandidate, alreadyRegistered: true };

// staleSaleCandidate 是应当被代次保护丢弃的过期候选，订单标识来自上一个选择。
const staleSaleCandidate: ResaleSaleCandidate = { ...saleCandidate, orderId: 'order-stale' };

// sale 是成交登记测试使用的最小销售单，尚未发生卖出退货。
const sale: ResaleSale = {
  id: 51, purchaseId: 1, orderId: 'order-1', cookieId: 'cookie-1', itemId: 'item-1', amount: '199.00',
  quantity: '1', orderStatus: 'paid', returned: false, soldAt: 100, createdAt: 101, updatedAt: 102,
};

// saleDraft 是登记成交测试使用的最小合法草稿，成交时间 0 表示交给服务端按当前时间写入。
const saleDraft: ResaleSaleDraft = { orderId: 'order-1', soldAt: 0 };

// saleReturn 是退货对账测试使用的最小卖出退货记录，指向一条已登记的销售单。
const saleReturn: ResaleReturn = {
  id: 61, purchaseId: 1, saleId: 51, kind: 'sell_return', responsibility: 'buyer',
  refund: '199.00', actualLoss: '15.00', note: '买家拒收', occurredAt: 200, createdAt: 201,
};

// staleSaleReturn 是应当被代次保护丢弃的过期退货记录，归属上一个选择的采购单。
const staleSaleReturn: ResaleReturn = { ...saleReturn, id: 62, purchaseId: 2, note: '过期退货' };

// returnDraft 是登记退货测试使用的最小合法草稿，类型与责任方均已显式选定。
const returnDraft: ResaleReturnDraft = {
  saleId: 51, kind: 'sell_return', responsibility: 'buyer', refund: '199.00', actualLoss: '15.00', note: '买家拒收', occurredAt: 0,
};

// profitSummary 是毛利看板测试使用的最小汇总，truncated 为 false 表示明细未被硬上限截断。
const profitSummary: ResaleProfitSummary = {
  totals: { saleCount: 1, gross: '89.00', platformFee: '1.99', returnLoss: '3.98', estimatedNet: '83.03', actualLoss: '0.00', actualNet: '87.01' },
  byCategory: [], byPurchase: [], byMonth: [], truncated: false, warnings: [],
};

// staleProfitSummary 是应当被代次保护丢弃的过期看板，毛利金额与截断标记均不同。
const staleProfitSummary: ResaleProfitSummary = { ...profitSummary, totals: { ...profitSummary.totals, gross: '999.00' }, truncated: true };

// pressure 是压货提醒测试使用的最小提醒，预期售价已校准因此建议价可读。
const pressure: ResalePressure = {
  purchaseId: 1, title: 'iPad Pro', category: '平板电脑', listedCookieId: 'cookie-1', listedItemId: 'item-1', listedAt: 100,
  advice: {
    pressureDays: 30, thresholdDays: 7, overDays: 23, expectedPrice: '199.00', floorPrice: '144.33',
    suggestedPrice: '179.00', actualDrop: '20.00', reason: '已超出压货阈值 23 天',
  },
};

// stalePressure 是应当被代次保护丢弃的过期压货提醒，归属另一个采购单。
const stalePressure: ResalePressure = { ...pressure, purchaseId: 2, title: '旧批次' };

// pendingResponse 返回一份由测试控制落地时机的挂起响应，用于制造迟到响应或卸载后的响应。
const pendingResponse = <T>(): [Promise<T>, (value: T) => void] => {
  // resolve 是测试用来让挂起响应落地的完成回调。
  let resolve: (value: T) => void = () => undefined;
  // promise 是尚未落地的响应，何时完成完全由测试决定。
  const promise = new Promise<T>(/* promiseExecutor 把完成回调交给测试控制，用于制造迟到响应。 */ currentResolve => { resolve = currentResolve; });
  return [promise, resolve];
};

describe('useResaleSales', /* 当前测试组验证成交登记与退货对账的切换代次、变更后唯一刷新、取消与卸载保护。 */ () => {
  beforeEach(/* 当前回调彻底重置成交与退货 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    listMock.mockResolvedValue([purchase]);
    saleCandidateListMock.mockResolvedValue([saleCandidate]);
    saleListMock.mockResolvedValue([sale]);
    returnListMock.mockResolvedValue([saleReturn]);
    registerSaleMock.mockResolvedValue(sale);
    addReturnMock.mockResolvedValue(saleReturn);
  });

  test('切换采购单时迟到的旧响应不会覆盖最新候选与退货', /* 当前回调验证代次保护覆盖两个并行读取。 */ async () => {
    // [staleCandidates, resolveStaleCandidates] 是第一次选择留下的挂起候选响应及其完成回调。
    const [staleCandidates, resolveStaleCandidates] = pendingResponse<ResaleSaleCandidate[]>();
    // [staleReturns, resolveStaleReturns] 是第一次选择留下的挂起退货响应及其完成回调。
    const [staleReturns, resolveStaleReturns] = pendingResponse<ResaleReturn[]>();
    saleCandidateListMock.mockReturnValueOnce(staleCandidates).mockResolvedValueOnce([saleCandidate]);
    returnListMock.mockReturnValueOnce(staleReturns).mockResolvedValueOnce([saleReturn]);
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    // pendingFirstSelect 是尚未完成的首次选择，它的两份读取都还挂着。
    const pendingFirstSelect = hook.result.current.changePurchaseId(1);
    await act(/* secondSelectAction 在首次读取未完成时切换到另一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(2);
    });
    await act(/* settleStaleAction 让过期的首次响应落地。 */ async () => {
      resolveStaleCandidates([staleSaleCandidate]);
      resolveStaleReturns([staleSaleReturn]);
      await pendingFirstSelect.catch(/* pendingSelectError 是被代次保护丢弃的首次选择错误。 */ () => undefined);
    });
    expect(hook.result.current.purchaseId).toBe(2);
    expect(saleCandidateListMock).toHaveBeenLastCalledWith(2, expect.anything());
    expect(returnListMock).toHaveBeenLastCalledWith(2, expect.anything());
    expect(hook.result.current.candidates).toEqual([saleCandidate]);
    expect(hook.result.current.returns).toEqual([saleReturn]);
    hook.unmount();
  });

  test('登记成交成功后同时刷新候选、退货与销售单', /* 当前回调验证变更后的三份本地列表都会重新读取。 */ async () => {
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* registerAction 执行一次成交登记并等待三份列表刷新。 */ async () => {
      await hook.result.current.registerSale(saleDraft);
    });
    expect(registerSaleMock).toHaveBeenCalledWith(1, saleDraft, expect.anything());
    expect(saleCandidateListMock).toHaveBeenCalledTimes(2);
    expect(returnListMock).toHaveBeenCalledTimes(2);
    expect(saleListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.sales).toEqual([sale]);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('登记退货成功后同时刷新候选、退货与销售单', /* 当前回调验证退货同样触发唯一一次三表刷新。 */ async () => {
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* returnAction 执行一次退货登记并等待三份列表刷新。 */ async () => {
      await hook.result.current.addReturn(returnDraft);
    });
    expect(addReturnMock).toHaveBeenCalledWith(1, returnDraft, expect.anything());
    expect(saleCandidateListMock).toHaveBeenCalledTimes(2);
    expect(returnListMock).toHaveBeenCalledTimes(2);
    expect(saleListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('未选择采购单时拒绝提交并写入可读错误', /* 当前回调验证不会写出归属不明的销售单或退货记录。 */ async () => {
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* registerAction 在未选择采购单时尝试登记成交并断言错误向页面抛出。 */ async () => {
      await expect(hook.result.current.registerSale(saleDraft)).rejects.toThrow('请先选择要登记成交的采购单');
    });
    expect(hook.result.current.error).toBe('请先选择要登记成交的采购单');
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* returnAction 在未选择采购单时尝试登记退货并断言错误向页面抛出。 */ async () => {
      await expect(hook.result.current.addReturn(returnDraft)).rejects.toThrow('请先选择要登记退货的采购单');
    });
    expect(hook.result.current.error).toBe('请先选择要登记退货的采购单');
    expect(registerSaleMock).not.toHaveBeenCalled();
    expect(addReturnMock).not.toHaveBeenCalled();
    expect(saleCandidateListMock).not.toHaveBeenCalled();
    expect(returnListMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('登记成交成功但列表刷新失败时只提示且不撤销变更', /* 当前回调验证刷新失败不会把已完成的登记当成失败。 */ async () => {
    saleCandidateListMock.mockResolvedValueOnce([saleCandidate]).mockResolvedValueOnce([registeredCandidate]);
    saleListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* registerAction 执行一次成交登记并等待销售单列表刷新失败。 */ async () => {
      await hook.result.current.registerSale(saleDraft);
    });
    expect(registerSaleMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toBe('销售单已登记，但列表刷新失败：刷新失败');
    expect(hook.result.current.candidates).toEqual([registeredCandidate]);
    expect(hook.result.current.returns).toEqual([saleReturn]);
    expect(hook.result.current.sales).toEqual([]);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('登记退货成功但列表刷新失败时只提示且不撤销变更', /* 当前回调验证退货的刷新失败同样只降级为提示。 */ async () => {
    saleListMock.mockRejectedValueOnce(new Error('刷新失败'));
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* returnAction 执行一次退货登记并等待销售单列表刷新失败。 */ async () => {
      await hook.result.current.addReturn(returnDraft);
    });
    expect(addReturnMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.error).toBe('退货记录已登记，但列表刷新失败：刷新失败');
    expect(hook.result.current.candidates).toEqual([saleCandidate]);
    expect(hook.result.current.returns).toEqual([saleReturn]);
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('变更进行中时重复提交被忽略', /* 当前回调验证在飞守卫不依赖渲染时机，连点不会发出第二个变更请求。 */ async () => {
    // [pendingSale, resolveSale] 是挂起中的成交登记请求及其完成回调。
    const [pendingSale, resolveSale] = pendingResponse<ResaleSale>();
    registerSaleMock.mockReturnValueOnce(pendingSale);
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    // firstSale 是第一次登记成交，尚未完成。
    const firstSale = hook.result.current.registerSale(saleDraft);
    await act(/* secondSaleAction 在第一次登记未完成时发起第二次登记。 */ async () => {
      await hook.result.current.registerSale(saleDraft);
    });
    expect(registerSaleMock).toHaveBeenCalledTimes(1);
    await act(/* settleSaleAction 让第一次登记落地并等待唯一一次刷新。 */ async () => {
      resolveSale(sale);
      await firstSale;
    });
    expect(registerSaleMock).toHaveBeenCalledTimes(1);
    expect(saleCandidateListMock).toHaveBeenCalledTimes(2);
    hook.unmount();
  });

  test('登记成交失败时不刷新三份列表并继续抛出错误', /* 当前回调验证原始变更失败不会被刷新逻辑掩盖。 */ async () => {
    registerSaleMock.mockRejectedValueOnce(new Error('订单不属于该采购单的上架账号'));
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定一个采购单。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* registerAction 执行一次失败的成交登记并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.registerSale(saleDraft)).rejects.toThrow('不属于该采购单');
    });
    expect(saleCandidateListMock).toHaveBeenCalledTimes(1);
    expect(returnListMock).toHaveBeenCalledTimes(1);
    expect(saleListMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe('订单不属于该采购单的上架账号');
    expect(hook.result.current.saving).toBe(false);
    hook.unmount();
  });

  test('读取被取消时不写入错误提示', /* 当前回调验证取消造成的失败不会弹给用户。 */ async () => {
    saleCandidateListMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 选定采购单，其中候选读取以取消结束。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.candidates).toEqual([]);
    expect(hook.result.current.returns).toEqual([saleReturn]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('超时失败不含取消字样时按真实错误展示并继续抛出', /* 当前回调验证只有含取消字样的失败才被静默，超时仍需提示。 */ async () => {
    saleCandidateListMock.mockRejectedValueOnce(new Error('请求超时，请稍后重试'));
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* selectAction 选定采购单，其中候选读取以超时结束。 */ async () => {
      await expect(hook.result.current.changePurchaseId(1)).rejects.toThrow('请求超时');
    });
    expect(hook.result.current.error).toContain('请求超时');
    expect(hook.result.current.candidates).toEqual([]);
    hook.unmount();
  });

  test('卸载后取消全部在飞读取且迟到响应不再写入状态', /* 当前回调验证卸载清理会释放全部控制器并推进代次。 */ async () => {
    // [pendingPurchases, resolvePurchases] 是挂起中的采购台账读取及其完成回调。
    const [pendingPurchases, resolvePurchases] = pendingResponse<ResalePurchase[]>();
    // [pendingCandidates, resolveCandidates] 是挂起中的候选读取及其完成回调。
    const [pendingCandidates, resolveCandidates] = pendingResponse<ResaleSaleCandidate[]>();
    // [pendingSales, resolveSales] 是挂起中的销售单读取及其完成回调。
    const [pendingSales, resolveSales] = pendingResponse<ResaleSale[]>();
    // [pendingReturns, resolveReturns] 是挂起中的退货读取及其完成回调。
    const [pendingReturns, resolveReturns] = pendingResponse<ResaleReturn[]>();
    listMock.mockReturnValueOnce(pendingPurchases);
    saleCandidateListMock.mockReturnValueOnce(pendingCandidates);
    saleListMock.mockReturnValueOnce(pendingSales);
    returnListMock.mockReturnValueOnce(pendingReturns);
    // hook 保存成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交登记 Hook 测试实例。 */ () => useResaleSales());
    // pendingPurchasesLoad 是尚未完成的采购台账读取。
    const pendingPurchasesLoad = hook.result.current.loadPurchases();
    // pendingSelect 是尚未完成的选择切换，它同时挂着候选与退货两份读取。
    const pendingSelect = hook.result.current.changePurchaseId(1);
    // pendingSalesLoad 是尚未完成的销售单读取。
    const pendingSalesLoad = hook.result.current.loadSales();
    hook.unmount();
    expect(listMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    expect(saleCandidateListMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    expect(returnListMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    expect(saleListMock.mock.calls[0][0]?.signal?.aborted).toBe(true);
    await act(/* settleAction 让全部迟到响应在卸载后落地。 */ async () => {
      resolvePurchases([purchase]);
      resolveCandidates([saleCandidate]);
      resolveSales([sale]);
      resolveReturns([saleReturn]);
      await pendingPurchasesLoad.catch(/* pendingPurchasesError 是卸载后被丢弃的台账读取错误。 */ () => undefined);
      await pendingSelect.catch(/* pendingSelectError 是卸载后被丢弃的选择切换错误。 */ () => undefined);
      await pendingSalesLoad.catch(/* pendingSalesError 是卸载后被丢弃的销售单读取错误。 */ () => undefined);
    });
    expect(hook.result.current.purchases).toEqual([]);
    expect(hook.result.current.candidates).toEqual([]);
    expect(hook.result.current.sales).toEqual([]);
    expect(hook.result.current.returns).toEqual([]);
    expect(hook.result.current.error).toBe('');
  });

  test('StrictMode 重挂载后仍能写入候选与退货', /* 当前回调验证模拟卸载不会永久阻断最新响应。 */ async () => {
    // hook 保存 StrictMode 下成交登记 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建 StrictMode 成交登记 Hook 测试实例。 */ () => useResaleSales(), { wrapper: strictModeWrapper });
    await act(/* selectAction 选定采购单并等待 StrictMode 重挂载后的状态更新。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    expect(hook.result.current.candidates).toEqual([saleCandidate]);
    expect(hook.result.current.returns).toEqual([saleReturn]);
    expect(saleCandidateListMock).toHaveBeenCalledTimes(1);
    expect(returnListMock).toHaveBeenCalledTimes(1);
    hook.unmount();
  });
});

describe('useResaleProfits', /* 当前测试组验证毛利看板与压货提醒的只读边界、独立代次、失败与卸载保护。 */ () => {
  beforeEach(/* 当前回调彻底重置毛利与压货 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    profitsSummaryMock.mockResolvedValue(profitSummary);
    pressureListMock.mockResolvedValue([pressure]);
  });

  test('毛利看板只提供读取入口且不触发任何写请求', /* 当前回调验证压货提醒只提示，Hook 不暴露任何改价或写入口。 */ async () => {
    // hook 保存毛利看板 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建毛利看板 Hook 测试实例。 */ () => useResaleProfits());
    await act(/* loadAction 并行发起看板与压货提醒读取。 */ async () => {
      await hook.result.current.loadProfits();
      await hook.result.current.loadPressures();
    });
    expect(Object.keys(hook.result.current).sort()).toEqual(['error', 'loadPressures', 'loadProfits', 'loading', 'pressures', 'summary']);
    expect(registerSaleMock).not.toHaveBeenCalled();
    expect(addReturnMock).not.toHaveBeenCalled();
    expect(updateMock).not.toHaveBeenCalled();
    expect(createMock).not.toHaveBeenCalled();
    expect(deleteMock).not.toHaveBeenCalled();
    expect(decisionMock).not.toHaveBeenCalled();
    expect(updateDraftMock).not.toHaveBeenCalled();
    expect(removeDraftMock).not.toHaveBeenCalled();
    expect(publishDraftMock).not.toHaveBeenCalled();
    expect(delistDraftMock).not.toHaveBeenCalled();
    expect(saveSettingsMock).not.toHaveBeenCalled();
    expect(addCandidateMock).not.toHaveBeenCalled();
    expect(removeCandidateMock).not.toHaveBeenCalled();
    expect(addInspectionMock).not.toHaveBeenCalled();
    expect(searchMarketMock).not.toHaveBeenCalled();
    expect(recommendCategoryMock).not.toHaveBeenCalled();
    expect(hook.result.current.summary).toEqual(profitSummary);
    expect(hook.result.current.pressures).toEqual([pressure]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('看板与压货提醒各自独立维护代次且旧响应不覆盖新响应', /* 当前回调验证两个读取互不牵连。 */ async () => {
    // [staleSummary, resolveStaleSummary] 是挂起中的首次看板响应及其完成回调。
    const [staleSummary, resolveStaleSummary] = pendingResponse<ResaleProfitSummary>();
    // [stalePressureList, resolveStalePressureList] 是挂起中的首次压货响应及其完成回调。
    const [stalePressureList, resolveStalePressureList] = pendingResponse<ResalePressure[]>();
    profitsSummaryMock.mockReturnValueOnce(staleSummary).mockResolvedValueOnce(profitSummary);
    pressureListMock.mockReturnValueOnce(stalePressureList).mockResolvedValueOnce([pressure]);
    // hook 保存毛利看板 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建毛利看板 Hook 测试实例。 */ () => useResaleProfits());
    // pendingProfits 是尚未落地的首次看板读取。
    const pendingProfits = hook.result.current.loadProfits();
    // pendingPressureLoad 是尚未落地的首次压货读取。
    const pendingPressureLoad = hook.result.current.loadPressures();
    await act(/* reloadProfitsAction 只重新读取看板，压货读取不应被打断。 */ async () => {
      await hook.result.current.loadProfits();
    });
    expect(pressureListMock.mock.calls[0][0]?.signal?.aborted).toBe(false);
    await act(/* reloadPressuresAction 重新读取压货提醒。 */ async () => {
      await hook.result.current.loadPressures();
    });
    await act(/* settleStaleAction 让两份过期响应落地。 */ async () => {
      resolveStaleSummary(staleProfitSummary);
      resolveStalePressureList([stalePressure]);
      await pendingProfits.catch(/* pendingProfitsError 是被代次保护丢弃的首次看板读取错误。 */ () => undefined);
      await pendingPressureLoad.catch(/* pendingPressureError 是被代次保护丢弃的首次压货读取错误。 */ () => undefined);
    });
    expect(hook.result.current.summary).toEqual(profitSummary);
    expect(hook.result.current.pressures).toEqual([pressure]);
    hook.unmount();
  });

  test('看板读取失败时写入服务端原因并继续抛出', /* 当前回调验证统一错误 envelope 的消息能展示给用户。 */ async () => {
    profitsSummaryMock.mockRejectedValueOnce(new ApiError(500, { code: 'resale_profit_failed', message: '毛利汇总失败', request_id: 'req-1' }));
    // hook 保存毛利看板 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建毛利看板 Hook 测试实例。 */ () => useResaleProfits());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* loadAction 执行一次失败的看板读取并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.loadProfits()).rejects.toThrow('毛利汇总失败');
    });
    expect(hook.result.current.error).toBe('毛利汇总失败');
    expect(hook.result.current.summary).toBeNull();
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('压货提醒读取失败时写入原因且不影响看板', /* 当前回调验证两个读取的失败彼此隔离。 */ async () => {
    pressureListMock.mockRejectedValueOnce(new Error('压货提醒读取失败'));
    // hook 保存毛利看板 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建毛利看板 Hook 测试实例。 */ () => useResaleProfits());
    await act(/* loadAction 先成功读取看板。 */ async () => {
      await hook.result.current.loadProfits();
    });
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* pressureAction 执行一次失败的压货读取并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.loadPressures()).rejects.toThrow('压货提醒读取失败');
    });
    expect(hook.result.current.error).toBe('压货提醒读取失败');
    expect(hook.result.current.summary).toEqual(profitSummary);
    expect(hook.result.current.pressures).toEqual([]);
    hook.unmount();
  });

  test('读取被取消时不写入错误提示', /* 当前回调验证取消造成的失败不会弹给用户。 */ async () => {
    profitsSummaryMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存毛利看板 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建毛利看板 Hook 测试实例。 */ () => useResaleProfits());
    await act(/* loadAction 执行一次被取消的看板读取。 */ async () => {
      await hook.result.current.loadProfits();
    });
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.summary).toBeNull();
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('卸载后取消两个在飞读取且迟到响应不再写入状态', /* 当前回调验证卸载清理会释放两个控制器并推进代次。 */ async () => {
    // [pendingSummary, resolveSummary] 是挂起中的看板响应及其完成回调。
    const [pendingSummary, resolveSummary] = pendingResponse<ResaleProfitSummary>();
    // [pendingPressureList, resolvePressureList] 是挂起中的压货响应及其完成回调。
    const [pendingPressureList, resolvePressureList] = pendingResponse<ResalePressure[]>();
    profitsSummaryMock.mockReturnValueOnce(pendingSummary);
    pressureListMock.mockReturnValueOnce(pendingPressureList);
    // hook 保存毛利看板 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建毛利看板 Hook 测试实例。 */ () => useResaleProfits());
    // pendingProfits 是尚未落地的看板读取。
    const pendingProfits = hook.result.current.loadProfits();
    // pendingPressureLoad 是尚未落地的压货读取。
    const pendingPressureLoad = hook.result.current.loadPressures();
    hook.unmount();
    expect(profitsSummaryMock.mock.calls[0][0]?.signal?.aborted).toBe(true);
    expect(pressureListMock.mock.calls[0][0]?.signal?.aborted).toBe(true);
    await act(/* settleAction 让两份迟到响应在卸载后落地。 */ async () => {
      resolveSummary(profitSummary);
      resolvePressureList([pressure]);
      await pendingProfits.catch(/* pendingProfitsError 是卸载后被丢弃的看板读取错误。 */ () => undefined);
      await pendingPressureLoad.catch(/* pendingPressureError 是卸载后被丢弃的压货读取错误。 */ () => undefined);
    });
    expect(hook.result.current.summary).toBeNull();
    expect(hook.result.current.pressures).toEqual([]);
    expect(hook.result.current.error).toBe('');
  });
});

// listedItem 是老商品接入测试使用的最小在售商品 UI 模型；多规格标记为 false 表示服务端不会因多规格拒绝它。
const listedItem: ResaleListedItem = {
  id: 41, cookieId: 'cookie-1', itemId: 'item-9001', title: '保温杯', category: '家居日用',
  price: '59.00', image: 'https://example.invalid/a.png', isMultiSpec: false, multiQuantityDelivery: false,
};

// listedItemAdoptionDraft 是已勾选发货确认、底价留空的最小接入草稿；底价留空表示交给服务端按成本公式推导。
const listedItemAdoptionDraft: ResaleListedItemAdoptionDraft = {
  cookieId: 'cookie-1', itemId: 'item-9001', title: '', category: '', conditionNote: '', accessories: '',
  buyPrice: '', buyShipping: '', sellShipping: '', targetProfit: '', floorPrice: '', boughtAt: 0,
  confirmPhysicalShipment: true,
};

// listedItemAdoptionResult 是一次成功接入的直接结论；知识同步恒为 false，notices 含下架后状态不自动变更的声明。
const listedItemAdoptionResult: ResaleListedItemAdoptionResult = {
  purchase: { ...purchase, id: 3, status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-9001' },
  knowledgeSyncAvailable: false, saleRegistrationAvailable: true, shipmentGateChanged: true,
  notices: ['商品下架后采购单不会自动变更状态，请在台账手动置为已放弃。', '接入不发起任何平台请求。'],
};

// listedItemRepriceResult 是一次成功老商品改价的直接结论；主键是采购单而不是草稿，金额都是服务端元字符串。
const listedItemRepriceResult: ResaleListedItemRepriceResult = {
  purchaseId: 3, beforePrice: '169.00', appliedPrice: '152.10', floorPrice: '110.00', skipped: false,
  reason: '已向平台发出恰好一次改价请求并取得成功回执',
};

describe('useResaleListedItemAdoption', /* 当前测试组验证老商品接入的读取、发货确认硬门禁、409 固定文案、并发保护与取消。 */ () => {
  beforeEach(/* 当前回调彻底重置在售商品与接入 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    listedItemsMock.mockResolvedValue([listedItem]);
    adoptListedItemMock.mockResolvedValue(listedItemAdoptionResult);
  });

  test('读取在售商品按账号下推并写入列表', /* 当前回调验证读取只读本地事实，且账号参数不被适配层丢弃。 */ async () => {
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    await act(/* loadAction 执行一次带账号的在售商品读取。 */ async () => {
      await hook.result.current.loadListedItems('cookie-1');
    });
    expect(listedItemsMock).toHaveBeenCalledWith('cookie-1', expect.anything());
    expect(hook.result.current.listedItems).toEqual([listedItem]);
    expect(hook.result.current.loading).toBe(false);
    expect(adoptListedItemMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('勾选确认后提交恰好一次接入并原样保留结论', /* 当前回调验证三个能力标记与 notices 不被 Hook 过滤或合并。 */ async () => {
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    await act(/* adoptAction 提交一次已勾选确认的接入并断言返回值与写入结论一致。 */ async () => {
      // adoption 是本次接入的返回值；它必须与写入 result 的结论逐字段一致。
      const adoption = await hook.result.current.adoptListedItem(listedItemAdoptionDraft);
      expect(adoption).toEqual(listedItemAdoptionResult);
    });
    expect(adoptListedItemMock).toHaveBeenCalledTimes(1);
    expect(adoptListedItemMock).toHaveBeenCalledWith(listedItemAdoptionDraft, expect.anything());
    expect(hook.result.current.result).toEqual(listedItemAdoptionResult);
    expect(hook.result.current.result?.notices).toEqual(listedItemAdoptionResult.notices);
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.submitting).toBe(false);
    hook.unmount();
  });

  test('未勾选发货确认时拒绝发起任何请求', /* 当前回调验证硬门禁在 Hook 层就拦下，不依赖服务端 409 充当唯一提醒。 */ async () => {
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    await act(/* adoptAction 以未勾选确认的草稿尝试接入。 */ async () => {
      // rejected 是本次尝试的返回值；null 表示没有任何请求被发出。
      const rejected = await hook.result.current.adoptListedItem({ ...listedItemAdoptionDraft, confirmPhysicalShipment: false });
      expect(rejected).toBeNull();
    });
    expect(adoptListedItemMock).not.toHaveBeenCalled();
    expect(hook.result.current.error).toBe(RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT);
    expect(hook.result.current.result).toBeNull();
    expect(hook.result.current.submitting).toBe(false);
    hook.unmount();
  });

  test('接入被 409 拒绝时只展示固定文案且不写入结论', /* 当前回调验证上游原始报错不会透给使用者。 */ async () => {
    // conflictFailure 是服务端对已接入、多规格、疑似虚拟类目或本地不存在统一返回的 409；message 刻意带上仓储细节以证明它不会外泄。
    const conflictFailure = new ApiError(409, { code: 'listed_item_adoption_conflict', message: 'SQLITE_CONSTRAINT: resale_purchase' });
    adoptListedItemMock.mockRejectedValueOnce(conflictFailure);
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setError 写入结果。
    await act(/* adoptAction 执行一次必然被拒的接入并断言错误继续向页面抛出。 */ async () => {
      await expect(hook.result.current.adoptListedItem(listedItemAdoptionDraft)).rejects.toBe(conflictFailure);
    });
    expect(hook.result.current.error).toBe(RESALE_LISTED_ITEM_ADOPTION_CONFLICT);
    expect(hook.result.current.error).not.toContain('SQLITE');
    expect(hook.result.current.result).toBeNull();
    expect(hook.result.current.submitting).toBe(false);
    hook.unmount();
  });

  test('接入在飞期间重复提交被忽略', /* 当前回调验证接入会写入一张采购单，重复提交会多建一张单。 */ async () => {
    // [pendingAdoption, resolveAdoption] 是挂起中的接入响应及其完成回调。
    const [pendingAdoption, resolveAdoption] = pendingResponse<ResaleListedItemAdoptionResult>();
    adoptListedItemMock.mockReturnValueOnce(pendingAdoption);
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    // firstAdopt 是第一次接入，尚未完成。
    const firstAdopt = hook.result.current.adoptListedItem(listedItemAdoptionDraft);
    await act(/* secondAdoptAction 在第一次接入未完成时发起第二次接入。 */ async () => {
      // ignored 是第二次接入的返回值；null 表示它被在飞守卫直接忽略。
      const ignored = await hook.result.current.adoptListedItem(listedItemAdoptionDraft);
      expect(ignored).toBeNull();
    });
    expect(adoptListedItemMock).toHaveBeenCalledTimes(1);
    await act(/* settleAction 让第一次接入落地。 */ async () => {
      resolveAdoption(listedItemAdoptionResult);
      await firstAdopt;
    });
    expect(hook.result.current.result).toEqual(listedItemAdoptionResult);
    hook.unmount();
  });

  test('过期的在售商品读取不会覆盖最新列表', /* 当前回调验证代次保护覆盖重新读取。 */ async () => {
    // [staleItems, resolveStaleItems] 是第一次读取留下的挂起响应及其完成回调。
    const [staleItems, resolveStaleItems] = pendingResponse<ResaleListedItem[]>();
    listedItemsMock.mockReturnValueOnce(staleItems).mockResolvedValueOnce([listedItem]);
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    // pendingLoad 是尚未完成的首次读取。
    const pendingLoad = hook.result.current.loadListedItems();
    await act(/* reloadAction 在首次读取未完成时重新读取。 */ async () => {
      await hook.result.current.loadListedItems();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveStaleItems([]);
      await pendingLoad.catch(/* pendingError 是被取消的首次读取错误。 */ () => undefined);
    });
    expect(hook.result.current.listedItems).toEqual([listedItem]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('读取被取消时不写入错误提示', /* 当前回调验证取消造成的失败不会弹给使用者。 */ async () => {
    listedItemsMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    await act(/* loadAction 执行一次被取消的读取。 */ async () => {
      await hook.result.current.loadListedItems();
    });
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.listedItems).toEqual([]);
    expect(hook.result.current.loading).toBe(false);
    hook.unmount();
  });

  test('卸载后取消读取与在飞接入且迟到响应不再写入状态', /* 当前回调验证卸载清理会释放两个控制器并推进代次。 */ async () => {
    // [pendingItems, resolveItems] 是挂起中的在售商品响应及其完成回调。
    const [pendingItems, resolveItems] = pendingResponse<ResaleListedItem[]>();
    // [pendingAdoption, resolveAdoption] 是挂起中的接入响应及其完成回调。
    const [pendingAdoption, resolveAdoption] = pendingResponse<ResaleListedItemAdoptionResult>();
    listedItemsMock.mockReturnValueOnce(pendingItems);
    adoptListedItemMock.mockReturnValueOnce(pendingAdoption);
    // hook 保存老商品接入 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品接入 Hook 测试实例。 */ () => useResaleListedItemAdoption());
    // pendingLoad 是尚未落地的在售商品读取。
    const pendingLoad = hook.result.current.loadListedItems();
    // pendingAdopt 是尚未落地的接入请求。
    const pendingAdopt = hook.result.current.adoptListedItem(listedItemAdoptionDraft);
    hook.unmount();
    expect(listedItemsMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    expect(adoptListedItemMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    await act(/* settleAction 让两份迟到响应在卸载后落地。 */ async () => {
      resolveItems([listedItem]);
      resolveAdoption(listedItemAdoptionResult);
      await pendingLoad.catch(/* pendingLoadError 是卸载后被丢弃的读取错误。 */ () => undefined);
      await pendingAdopt.catch(/* pendingAdoptError 是卸载后被丢弃的接入错误。 */ () => undefined);
    });
    expect(hook.result.current.listedItems).toEqual([]);
    expect(hook.result.current.result).toBeNull();
    expect(hook.result.current.error).toBe('');
  });
});

describe('useResaleListedItemReprice', /* 当前测试组验证老商品改价的草稿占用核对、确认标记固定为真、429 与 409 可区分、并发保护与取消。 */ () => {
  beforeEach(/* 当前回调彻底重置草稿核对与老商品改价 API 替身，避免 once 队列跨用例残留。 */ () => {
    vi.resetAllMocks();
    draftListMock.mockResolvedValue([]);
    repriceListedItemMock.mockResolvedValue(listedItemRepriceResult);
  });

  test('核对草稿占用后发起恰好一次改价且确认标记固定为真', /* 当前回调验证 confirm 由 Hook 固定为 true，页面无法绕过二次确认。 */ async () => {
    // hook 保存老商品改价 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品改价 Hook 测试实例。 */ () => useResaleListedItemReprice());
    await act(/* verifyAction 执行一次草稿占用核对。 */ async () => {
      await hook.result.current.loadDraftsForReprice();
    });
    expect(draftListMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.drafts).toEqual([]);
    expect(hook.result.current.checkingDrafts).toBe(false);
    await act(/* repriceAction 发起一次老商品改价并断言返回值与写入结论一致。 */ async () => {
      // outcome 是本次改价的直接结论；金额由服务端给出，Hook 不重算。
      const outcome = await hook.result.current.repriceListedItem(3, '152.10');
      expect(outcome).toEqual(listedItemRepriceResult);
    });
    expect(repriceListedItemMock).toHaveBeenCalledTimes(1);
    expect(repriceListedItemMock).toHaveBeenCalledWith(3, '152.10', true, expect.anything());
    expect(hook.result.current.result).toEqual(listedItemRepriceResult);
    expect(hook.result.current.repriceError).toBe('');
    expect(hook.result.current.repricing).toBe(false);
    hook.unmount();
  });

  test('频率受限与熔断给出可区分的中文提示', /* 当前回调验证 429 与 409 不会被合并成同一句文案。 */ async () => {
    // rateLimitedFailure 是频率配额用尽时服务端返回的 429；等待后可能恢复。
    const rateLimitedFailure = new ApiError(429, { code: 'reprice_rate_limited', message: '改价频率受限' });
    repriceListedItemMock.mockRejectedValueOnce(rateLimitedFailure);
    // hook 保存老商品改价 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品改价 Hook 测试实例。 */ () => useResaleListedItemReprice());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setRepriceError 写入结果。
    await act(/* rateLimitedAction 执行一次被频率闸门拦下的改价。 */ async () => {
      await expect(hook.result.current.repriceListedItem(3, '152.10')).rejects.toBe(rateLimitedFailure);
    });
    expect(hook.result.current.repriceError).toBe(RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED);
    // circuitOpenFailure 是熔断或结果不确定时服务端返回的 409；禁止自动重放。
    const circuitOpenFailure = new ApiError(409, { code: 'reprice_circuit_open', message: '改价被熔断拦下' });
    repriceListedItemMock.mockRejectedValueOnce(circuitOpenFailure);
    await act(/* circuitAction 执行一次被熔断拦下的改价。 */ async () => {
      await expect(hook.result.current.repriceListedItem(3, '152.10')).rejects.toBe(circuitOpenFailure);
    });
    expect(hook.result.current.repriceError).toBe(RESALE_LISTED_ITEM_REPRICE_CIRCUIT_OPEN);
    expect(hook.result.current.repriceError).not.toBe(RESALE_LISTED_ITEM_REPRICE_RATE_LIMITED);
    expect(hook.result.current.result).toBeNull();
    expect(hook.result.current.repricing).toBe(false);
    hook.unmount();
  });

  test('改价在飞期间重复调用被忽略', /* 当前回调验证一次点击最多对应一次平台改价请求。 */ async () => {
    // [pendingOutcome, resolveOutcome] 是挂起中的改价响应及其完成回调。
    const [pendingOutcome, resolveOutcome] = pendingResponse<ResaleListedItemRepriceResult>();
    repriceListedItemMock.mockReturnValueOnce(pendingOutcome);
    // hook 保存老商品改价 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品改价 Hook 测试实例。 */ () => useResaleListedItemReprice());
    // firstReprice 是第一次改价，尚未完成。
    const firstReprice = hook.result.current.repriceListedItem(3, '152.10');
    await act(/* secondRepriceAction 在第一次改价未完成时发起第二次改价。 */ async () => {
      // ignored 是第二次改价的返回值；null 表示它被在飞守卫直接忽略。
      const ignored = await hook.result.current.repriceListedItem(3, '152.10');
      expect(ignored).toBeNull();
    });
    expect(repriceListedItemMock).toHaveBeenCalledTimes(1);
    await act(/* settleAction 让第一次改价落地。 */ async () => {
      resolveOutcome(listedItemRepriceResult);
      await firstReprice;
    });
    expect(hook.result.current.result).toEqual(listedItemRepriceResult);
    hook.unmount();
  });

  test('草稿核对失败时写入错误并继续抛出', /* 当前回调验证核对失败不会让面板误判为可以改价。 */ async () => {
    draftListMock.mockRejectedValueOnce(new Error('草稿列表读取失败'));
    // hook 保存老商品改价 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品改价 Hook 测试实例。 */ () => useResaleListedItemReprice());
    // 断言放在 act 回调内：act 的拒绝路径不会 flush 队列，只有成功路径才会把 setRepriceError 写入结果。
    await act(/* verifyAction 执行一次失败的草稿占用核对。 */ async () => {
      await expect(hook.result.current.loadDraftsForReprice()).rejects.toThrow('草稿列表读取失败');
    });
    expect(hook.result.current.repriceError).toBe('草稿列表读取失败');
    expect(hook.result.current.drafts).toEqual([]);
    expect(hook.result.current.checkingDrafts).toBe(false);
    expect(repriceListedItemMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('过期的草稿核对不会覆盖最新结论', /* 当前回调验证代次保护覆盖重新核对。 */ async () => {
    // [staleDrafts, resolveStaleDrafts] 是第一次核对留下的挂起响应及其完成回调。
    const [staleDrafts, resolveStaleDrafts] = pendingResponse<ResaleDraft[]>();
    draftListMock.mockReturnValueOnce(staleDrafts).mockResolvedValueOnce([listing]);
    // hook 保存老商品改价 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品改价 Hook 测试实例。 */ () => useResaleListedItemReprice());
    // pendingVerify 是尚未完成的首次核对。
    const pendingVerify = hook.result.current.loadDraftsForReprice();
    await act(/* reverifyAction 在首次核对未完成时重新核对。 */ async () => {
      await hook.result.current.loadDraftsForReprice();
    });
    await act(/* settleAction 让过期的首次响应落地。 */ async () => {
      resolveStaleDrafts([]);
      await pendingVerify.catch(/* pendingError 是被取消的首次核对错误。 */ () => undefined);
    });
    expect(hook.result.current.drafts).toEqual([listing]);
    expect(hook.result.current.checkingDrafts).toBe(false);
    hook.unmount();
  });

  test('卸载后取消核对与在飞改价且迟到响应不再写入状态', /* 当前回调验证卸载清理会释放两个控制器并推进代次。 */ async () => {
    // [pendingDrafts, resolveDrafts] 是挂起中的草稿响应及其完成回调。
    const [pendingDrafts, resolveDrafts] = pendingResponse<ResaleDraft[]>();
    // [pendingOutcome, resolveOutcome] 是挂起中的改价响应及其完成回调。
    const [pendingOutcome, resolveOutcome] = pendingResponse<ResaleListedItemRepriceResult>();
    draftListMock.mockReturnValueOnce(pendingDrafts);
    repriceListedItemMock.mockReturnValueOnce(pendingOutcome);
    // hook 保存老商品改价 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建老商品改价 Hook 测试实例。 */ () => useResaleListedItemReprice());
    // pendingVerify 是尚未落地的草稿核对。
    const pendingVerify = hook.result.current.loadDraftsForReprice();
    // pendingReprice 是尚未落地的改价请求。
    const pendingReprice = hook.result.current.repriceListedItem(3, '152.10');
    hook.unmount();
    expect(draftListMock.mock.calls[0][0]?.signal?.aborted).toBe(true);
    expect(repriceListedItemMock.mock.calls[0][3]?.signal?.aborted).toBe(true);
    await act(/* settleAction 让两份迟到响应在卸载后落地。 */ async () => {
      resolveDrafts([listing]);
      resolveOutcome(listedItemRepriceResult);
      await pendingVerify.catch(/* pendingVerifyError 是卸载后被丢弃的核对错误。 */ () => undefined);
      await pendingReprice.catch(/* pendingRepriceError 是卸载后被丢弃的改价错误。 */ () => undefined);
    });
    expect(hook.result.current.drafts).toEqual([]);
    expect(hook.result.current.result).toBeNull();
    expect(hook.result.current.repriceError).toBe('');
  });
});

describe('isAbortError 精确匹配回归', /* 当前测试组验证成交与退货业务拒绝不会被取消文案子串误判并吞掉。 */ () => {
  beforeEach(/* 当前回调彻底重置成交与退货替身，保证每个错误分支都从未受污染的列表读取开始。 */ () => {
    vi.resetAllMocks();
    listMock.mockResolvedValue([purchase]);
    saleCandidateListMock.mockResolvedValue([saleCandidate]);
    saleListMock.mockResolvedValue([sale]);
    returnListMock.mockResolvedValue([saleReturn]);
    registerSaleMock.mockResolvedValue(sale);
    addReturnMock.mockResolvedValue(saleReturn);
  });

  test('登记成交的含取消业务拒绝原样写入错误并继续抛出', /* 当前回调验证订单已取消这类业务拒绝不能触发假成功，也不能刷新列表掩盖失败。 */ async () => {
    // businessError 是包含「已取消」子串的服务端业务拒绝，与共享契约层取消文案不同。
    const businessError = new Error('订单未付款或已取消，不能登记成交');
    registerSaleMock.mockRejectedValueOnce(businessError);
    // hook 保存成交与退货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交与退货 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定采购单并完成候选与退货首读。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* registerAction 执行业务拒绝的成交登记并断言原始错误继续抛出。 */ async () => {
      await expect(hook.result.current.registerSale(saleDraft)).rejects.toBe(businessError);
    });
    expect(hook.result.current.error).toBe('订单未付款或已取消，不能登记成交');
    expect(hook.result.current.sales).toEqual([]);
    expect(hook.result.current.saving).toBe(false);
    expect(saleCandidateListMock).toHaveBeenCalledTimes(1);
    expect(returnListMock).toHaveBeenCalledTimes(1);
    expect(saleListMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('登记退货的含取消业务拒绝原样写入错误并继续抛出', /* 当前回调验证退货业务错误也不会因包含取消子串而被静默。 */ async () => {
    // businessError 是退货场景下包含「已取消」子串的服务端业务拒绝。
    const businessError = new Error('该订单已取消关联的退货');
    addReturnMock.mockRejectedValueOnce(businessError);
    // hook 保存成交与退货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交与退货 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定采购单并完成候选与退货首读。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* returnAction 执行业务拒绝的退货登记并断言原始错误继续抛出。 */ async () => {
      await expect(hook.result.current.addReturn(returnDraft)).rejects.toBe(businessError);
    });
    expect(hook.result.current.error).toBe('该订单已取消关联的退货');
    expect(hook.result.current.saving).toBe(false);
    expect(saleCandidateListMock).toHaveBeenCalledTimes(1);
    expect(returnListMock).toHaveBeenCalledTimes(1);
    expect(saleListMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('精确共享契约取消文案保持静默且不触发成功刷新', /* 当前回调验证真正的用户取消仍被吞掉，不会显示取消噪音或执行成功后的三表刷新。 */ async () => {
    registerSaleMock.mockRejectedValueOnce(new Error('请求已取消'));
    // hook 保存成交与退货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交与退货 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定采购单并完成候选与退货首读。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* registerAction 执行被取消的成交登记，该 Promise 应按取消语义正常结束。 */ async () => {
      await hook.result.current.registerSale(saleDraft);
    });
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.sales).toEqual([]);
    expect(hook.result.current.saving).toBe(false);
    expect(saleCandidateListMock).toHaveBeenCalledTimes(1);
    expect(returnListMock).toHaveBeenCalledTimes(1);
    expect(saleListMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('仅包含请求已取消子串的业务错误不得被吞掉', /* 当前回调验证精确等值而非子串匹配，前后带业务上下文的真实错误必须可见并继续抛出。 */ async () => {
    // businessError 包含完整取消文案但仍属于业务校验失败，不能被当作用户主动取消。
    const businessError = new Error('前置校验失败：请求已取消订单不可操作');
    registerSaleMock.mockRejectedValueOnce(businessError);
    // hook 保存成交与退货 Hook 的当前测试状态。
    const hook = renderHook(/* hookFactory 创建成交与退货 Hook 测试实例。 */ () => useResaleSales());
    await act(/* selectAction 先选定采购单并完成候选与退货首读。 */ async () => {
      await hook.result.current.changePurchaseId(1);
    });
    await act(/* registerAction 执行包含取消子串的业务失败并断言原始错误继续抛出。 */ async () => {
      await expect(hook.result.current.registerSale(saleDraft)).rejects.toBe(businessError);
    });
    expect(hook.result.current.error).toBe('前置校验失败：请求已取消订单不可操作');
    expect(hook.result.current.saving).toBe(false);
    expect(saleCandidateListMock).toHaveBeenCalledTimes(1);
    expect(returnListMock).toHaveBeenCalledTimes(1);
    expect(saleListMock).not.toHaveBeenCalled();
    hook.unmount();
  });
});
