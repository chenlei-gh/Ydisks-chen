// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react';
import React from 'react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import {
  createResalePurchase,
  deleteResalePurchase,
  getResaleCostSettings,
  listResalePurchases,
  saveResaleCostSettings,
  updateResalePurchase,
} from './api';
import { useResaleCostSettings, useResaleLedger } from './hooks';
import type { ResaleCostSettings, ResaleCostSettingsDraft, ResalePurchase, ResalePurchaseDraft } from './types';

vi.mock('./api', () => ({
  createResalePurchase: vi.fn(),
  deleteResalePurchase: vi.fn(),
  getResaleCostSettings: vi.fn(),
  listResalePurchases: vi.fn(),
  saveResaleCostSettings: vi.fn(),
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
