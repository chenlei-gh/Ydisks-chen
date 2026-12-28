// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import type { Item,ItemAISettings } from '../api';

// modalAPIMocks 保存弹窗加载、保存和重同步请求的可控替身。
const modalAPIMocks = vi.hoisted(/* modalAPIMockFactory 创建商品级 AI API 替身。 */ () => ({ get: vi.fn(), update: vi.fn(), resync: vi.fn() }));

vi.mock('../api', /* itemAIApiMockFactory 提供弹窗测试使用的商品级 AI API。 */ async importOriginal => {
  // original 保留真实错误消息归一化、重同步失败分类逻辑和类型导出。
  const original = await importOriginal<typeof import('../api')>();
  return { ...original, getItemAISettings: modalAPIMocks.get, updateItemAISettings: modalAPIMocks.update, resyncItemKnowledge: modalAPIMocks.resync };
});

import { ITEM_CONTEXT_LIMIT,ItemAISettingsModal } from './ItemAISettingsModal';

// firstItem 是弹窗测试使用的首个商品。
const firstItem: Item = { id: 'item-1', cookie_id: 'account-1', item_id: 'item-1', item_title: '商品一', ai_override: 'inherit' };
// secondItem 是切换商品场景使用的第二个商品。
const secondItem: Item = { id: 'item-2', cookie_id: 'account-1', item_id: 'item-2', item_title: '商品二', ai_override: 'disabled' };

// loadedSettings 是读取成功时服务端返回的完整配置；系统区已同步且人工区未接管。
const loadedSettings: ItemAISettings = { ai_override: 'inherit', item_context: '材质：全新', synced_context: '验货结论：已通过', context_manual_locked: false, synced_at_unix: 1700000000 };
// savedSettings 是保存成功后服务端返回的规范化配置；人工保存非空资料后接管标记置位。
const savedSettings: ItemAISettings = { ai_override: 'enabled', item_context: '材质：全新', synced_context: '验货结论：已通过', context_manual_locked: true, synced_at_unix: 1700000000 };
// resyncedSettings 是重同步成功后服务端返回的完整配置；系统区被重写为最新验货事实，人工区保持不变。
const resyncedSettings: ItemAISettings = { ai_override: 'inherit', item_context: '材质：全新', synced_context: '验货结论：复检通过', context_manual_locked: false, synced_at_unix: 1700003600 };

describe('ItemAISettingsModal', /* itemAISettingsModalSuite 覆盖加载、保存失败保留和旧请求取消。 */ () => {
  beforeEach(/* modalMockReset 为每个用例恢复默认成功响应。 */ () => {
    vi.clearAllMocks();
    modalAPIMocks.get.mockResolvedValue(loadedSettings);
    modalAPIMocks.update.mockResolvedValue(savedSettings);
  });

  afterEach(/* modalCleanup 清理弹窗 portal 和测试替身。 */ () => cleanup());

  test('加载配置、限制资料长度并保存三态选择', /* modalSaveCase 验证完整编辑与成功保存流程。 */ async () => {
    // onClose 是成功保存后关闭弹窗的断言替身。
    const onClose = vi.fn();
    // onSaved 是保存成功后回写列表状态的断言替身。
    const onSaved = vi.fn();
    render(<ItemAISettingsModal item={firstItem} open onClose={onClose} onSaved={onSaved} />);
    expect(screen.getByText('正在加载配置')).toBeTruthy();
    await waitFor(/* loadedContextAssertion 等待服务端资料写入表单。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    // contextInput 是商品专属资料输入框。
    const contextInput = screen.getByLabelText('商品专属资料') as HTMLTextAreaElement;
    expect(contextInput.maxLength).toBe(-1);
    expect(contextInput.placeholder).not.toContain('价格底线');
    fireEvent.click(screen.getByRole('radio', { name: /强制启用/ }));
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(/* saveRequestAssertion 等待商品级 AI 配置提交完成。 */ () => expect(modalAPIMocks.update).toHaveBeenCalledWith('account-1', 'item-1', { ai_override: 'enabled', item_context: '材质：全新' }, expect.objectContaining({ signal: expect.any(AbortSignal) })));
    expect(onSaved).toHaveBeenCalledWith(savedSettings);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  test('按 Unicode 字符限制商品资料而不是按 UTF-16 code unit 截断', /* unicodeLimitCase 验证表单与 Go rune 计数保持一致。 */ async () => {
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* loadedContextAssertion 等待服务端资料写入 Unicode 测试表单。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    // contextInput 是用于验证表情符号不会被按 UTF-16 单元截断的资料输入框。
    const contextInput = screen.getByLabelText('商品专属资料') as HTMLTextAreaElement;
    fireEvent.change(contextInput, { target: { value: '😀'.repeat(ITEM_CONTEXT_LIMIT + 10) } });
    expect(contextInput.value).toBe('😀'.repeat(ITEM_CONTEXT_LIMIT));
    expect(screen.getByText(`${ITEM_CONTEXT_LIMIT} / ${ITEM_CONTEXT_LIMIT}`)).toBeTruthy();
  });

  test('只读展示系统同步事实且不提供任何编辑控件', /* syncedFactsReadOnlyCase 验证系统区不可编辑。 */ async () => {
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* syncedContextAssertion 等待系统区事实渲染。 */ () => expect(screen.getByTestId('item-ai-synced-context').textContent).toBe('验货结论：已通过'));
    // syncedAt 是系统区同步时间的只读展示节点。
    const syncedAt = screen.getByTestId('item-ai-synced-at');
    expect(syncedAt.textContent).not.toBe('从未同步');
    expect(syncedAt.textContent).not.toContain('1970');
    // manualLock 是人工区接管标记的只读展示节点。
    const manualLock = screen.getByTestId('item-ai-manual-lock');
    expect(manualLock.textContent).toContain('人工区尚未接管');
    // syncedRegion 是系统区所在容器；其中不得出现任何可编辑控件。
    const syncedRegion = screen.getByTestId('item-ai-synced-context').parentElement as HTMLElement;
    expect(syncedRegion.querySelectorAll('textarea, input, select, [contenteditable="true"]')).toHaveLength(0);
    expect(screen.getAllByRole('textbox')).toHaveLength(1);
  });

  test('从未同步时明确展示未同步而不是 1970 年', /* neverSyncedCase 验证零值不被渲染成真实同步时刻。 */ async () => {
    modalAPIMocks.get.mockResolvedValueOnce({ ai_override: 'inherit', item_context: '', synced_context: '', context_manual_locked: false, synced_at_unix: 0 });
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* neverSyncedAssertion 等待未同步兜底文案渲染。 */ () => expect(screen.getByTestId('item-ai-synced-context').textContent).toContain('尚未同步上架事实'));
    expect(screen.getByTestId('item-ai-synced-at').textContent).toBe('从未同步');
  });

  test('系统区三字段缺失时按零值兜底', /* missingSyncedFieldsCase 兼容只返回人工区的旧响应。 */ async () => {
    modalAPIMocks.get.mockResolvedValueOnce({ ai_override: 'enabled', item_context: '材质：全新' });
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* fallbackAssertion 等待人工区资料写入表单。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    expect(screen.getByTestId('item-ai-synced-context').textContent).toContain('尚未同步上架事实');
    expect(screen.getByTestId('item-ai-synced-at').textContent).toBe('从未同步');
    expect(screen.getByTestId('item-ai-manual-lock').textContent).toContain('人工区尚未接管');
  });

  test('配置读取失败时禁止保存并允许重新加载', /* loadFailureGuardCase 防止空草稿覆盖服务端已有资料。 */ async () => {
    modalAPIMocks.get.mockRejectedValueOnce(new Error('读取失败'));
    modalAPIMocks.get.mockResolvedValueOnce({ ai_override: 'enabled', item_context: '重试后的资料', synced_context: '', context_manual_locked: true, synced_at_unix: 0 });
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* loadErrorAssertion 等待读取失败状态替代可编辑表单。 */ () => expect(screen.getByRole('alert').textContent).toContain('读取失败'));
    // saveButton 是读取成功前必须保持禁用的保存按钮。
    const saveButton = screen.getByRole('button', { name: '保存配置' }) as HTMLButtonElement;
    expect(saveButton.disabled).toBe(true);
    fireEvent.click(saveButton);
    expect(modalAPIMocks.update).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '重新加载' }));
    await waitFor(/* retrySuccessAssertion 等待重试取得服务端原始资料。 */ () => expect(screen.getByDisplayValue('重试后的资料')).toBeTruthy());
    expect(saveButton.disabled).toBe(false);
    expect(screen.getByTestId('item-ai-manual-lock').textContent).toContain('人工区已接管');
  });

  test('保存失败后保留用户草稿并允许重试', /* modalSaveFailureCase 验证失败不会清空表单或关闭弹窗。 */ async () => {
    modalAPIMocks.update.mockRejectedValueOnce(new Error('保存失败'));
    // onClose 是保存失败时不得触发的关闭替身。
    const onClose = vi.fn();
    render(<ItemAISettingsModal item={firstItem} open onClose={onClose} onSaved={vi.fn()} />);
    await waitFor(/* initialLoadAssertion 等待配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.change(screen.getByLabelText('商品专属资料'), { target: { value: '发货：付款后 24 小时内寄出' } });
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(/* saveErrorAssertion 等待保存错误展示。 */ () => expect(screen.getByRole('alert').textContent).toContain('保存失败'));
    expect(screen.getByDisplayValue('发货：付款后 24 小时内寄出')).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();
  });

  test('关闭弹窗会取消进行中的保存并忽略晚到响应', /* cancelSaveCase 验证取消后不再写入界面或回调。 */ async () => {
    // resolveSave 保存进行中保存请求的完成入口。
    let resolveSave: ((value: ItemAISettings) => void) | undefined;
    // pendingSave 是尚未完成的保存 Promise。
    const pendingSave = new Promise<ItemAISettings>(/* pendingSaveExecutor 暴露保存请求的完成函数。 */ resolve => { resolveSave = resolve; });
    modalAPIMocks.update.mockImplementationOnce(/* delayedUpdateImplementation 返回可手动完成的保存请求。 */ () => pendingSave);
    // onSaved 是取消后不得被调用的回写替身。
    const onSaved = vi.fn();
    // onClose 是用户主动关闭弹窗的替身。
    const onClose = vi.fn();
    render(<ItemAISettingsModal item={firstItem} open onClose={onClose} onSaved={onSaved} />);
    await waitFor(/* cancelSaveLoadAssertion 等待配置读取完成后再发起保存。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(/* saveStartedAssertion 等待保存请求真正发出。 */ () => expect(modalAPIMocks.update).toHaveBeenCalledTimes(1));
    // saveSignal 是本次保存请求收到的取消信号。
    const saveSignal = modalAPIMocks.update.mock.calls[0][3].signal as AbortSignal;
    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(saveSignal.aborted).toBe(true);
    resolveSave?.(savedSettings);
    await Promise.resolve();
    expect(onSaved).not.toHaveBeenCalled();
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  test('切换商品会取消旧请求且忽略旧响应', /* staleLoadCase 验证旧商品响应无法覆盖新商品表单。 */ async () => {
    // resolveFirst 保存首个商品延迟请求的完成入口。
    let resolveFirst: ((value: ItemAISettings) => void) | undefined;
    // firstRequest 是首个商品尚未完成的读取 Promise。
    const firstRequest = new Promise<ItemAISettings>(/* firstRequestExecutor 暴露首个请求的完成函数。 */ resolve => { resolveFirst = resolve; });
    modalAPIMocks.get.mockImplementationOnce(/* delayedGetImplementation 返回可手动完成的首个商品请求。 */ () => firstRequest);
    modalAPIMocks.get.mockResolvedValueOnce({ ai_override: 'disabled', item_context: '第二件商品资料', synced_context: '', context_manual_locked: false, synced_at_unix: 0 });
    // onClose 是当前切换商品场景的关闭替身。
    const onClose = vi.fn();
    // view 保存可切换商品属性的 React 渲染实例。
    const view = render(<ItemAISettingsModal item={firstItem} open onClose={onClose} onSaved={vi.fn()} />);
    // firstSignal 是首个读取请求收到的取消信号。
    const firstSignal = modalAPIMocks.get.mock.calls[0][2].signal as AbortSignal;
    view.rerender(<ItemAISettingsModal item={secondItem} open onClose={onClose} onSaved={vi.fn()} />);
    await waitFor(/* secondContextAssertion 等待第二件商品资料写入表单。 */ () => expect(screen.getByDisplayValue('第二件商品资料')).toBeTruthy());
    expect(firstSignal.aborted).toBe(true);
    resolveFirst?.({ ai_override: 'inherit', item_context: '过期资料', synced_context: '过期系统事实', context_manual_locked: true, synced_at_unix: 1700000000 });
    await Promise.resolve();
    expect(screen.queryByDisplayValue('过期资料')).toBeNull();
    expect(screen.getByTestId('item-ai-synced-context').textContent).toContain('尚未同步上架事实');
    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe('ItemAISettingsModal 上架事实重同步', /* itemKnowledgeResyncSuite 覆盖重同步成功、分类失败文案、飞行中禁用与代次保护。 */ () => {
  beforeEach(/* resyncMockReset 为每个用例恢复默认读取、保存与重同步响应。 */ () => {
    vi.clearAllMocks();
    modalAPIMocks.get.mockResolvedValue(loadedSettings);
    modalAPIMocks.update.mockResolvedValue(savedSettings);
    modalAPIMocks.resync.mockResolvedValue(resyncedSettings);
  });

  afterEach(/* resyncCleanup 清理弹窗 portal 和重同步替身。 */ () => cleanup());

  test('重同步成功后用服务端完整配置刷新系统区', /* resyncSuccessCase 验证系统区被重写且按钮恢复可点。 */ async () => {
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* resyncLoadAssertion 等待配置读取完成后再发起重同步。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    expect(screen.getByTestId('item-ai-synced-context').textContent).toBe('验货结论：已通过');
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* resyncedFactsAssertion 等待系统区被服务端重写后的完整配置覆盖。 */ () => expect(screen.getByTestId('item-ai-synced-context').textContent).toBe('验货结论：复检通过'));
    expect(modalAPIMocks.resync).toHaveBeenCalledWith('account-1', 'item-1', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(screen.getByRole('button', { name: '重新同步' })).toBeTruthy();
    expect(screen.getByTestId('item-ai-synced-at').textContent).not.toBe('从未同步');
  });

  test('缺少关联采购单时按 404 分类提示且不外泄原始错误', /* resyncNotFoundCase 验证 404 文案与原始错误隔离。 */ async () => {
    modalAPIMocks.resync.mockRejectedValueOnce(new ApiError(404, { code: 'not_found', message: 'purchase order missing' }));
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* notFoundLoadAssertion 等待配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* notFoundMessageAssertion 等待 404 分类文案渲染。 */ () => expect(screen.getByTestId('item-ai-resync-error').textContent).toContain('该商品没有关联的已上架采购单，无法同步'));
    expect(screen.getByTestId('item-ai-resync-error').textContent).not.toContain('purchase order missing');
    expect(screen.getByTestId('item-ai-synced-context').textContent).toBe('验货结论：已通过');
  });

  test('验货未通过时按 409 分类提示', /* resyncConflictCase 验证 409 文案。 */ async () => {
    modalAPIMocks.resync.mockRejectedValueOnce(new ApiError(409, { code: 'conflict', message: 'inspection failed' }));
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* conflictLoadAssertion 等待配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* conflictMessageAssertion 等待 409 分类文案渲染。 */ () => expect(screen.getByTestId('item-ai-resync-error').textContent).toContain('验货未通过，无法同步上架事实'));
    expect(screen.getByTestId('item-ai-resync-error').textContent).not.toContain('inspection failed');
  });

  test('服务端失败时只展示通用重试文案', /* resyncServerErrorCase 验证 500 与未知错误不泄露内部消息。 */ async () => {
    modalAPIMocks.resync.mockRejectedValueOnce(new ApiError(500, { code: 'internal_error', message: 'database connection refused' }));
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* serverErrorLoadAssertion 等待配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* serverErrorMessageAssertion 等待通用失败文案渲染。 */ () => expect(screen.getByTestId('item-ai-resync-error').textContent).toContain('上架事实同步失败，请稍后重试。'));
    expect(screen.getByTestId('item-ai-resync-error').textContent).not.toContain('database connection refused');
  });

  test('同步进行中禁用重同步与保存按钮', /* resyncInFlightCase 验证飞行中不产生并发请求。 */ async () => {
    // resolveResync 是本次重同步请求的手动完成入口。
    let resolveResync: ((value: ItemAISettings) => void) | undefined;
    // pendingResync 是尚未完成的重同步 Promise。
    const pendingResync = new Promise<ItemAISettings>(/* pendingResyncExecutor 暴露重同步请求的完成函数。 */ resolve => { resolveResync = resolve; });
    modalAPIMocks.resync.mockImplementationOnce(/* delayedResyncImplementation 返回可手动完成的重同步请求。 */ () => pendingResync);
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* inFlightLoadAssertion 等待配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* inFlightRequestAssertion 等待重同步请求真正发出。 */ () => expect(modalAPIMocks.resync).toHaveBeenCalledTimes(1));
    // resyncButton 是飞行中必须保持禁用的重同步按钮。
    const resyncButton = screen.getByRole('button', { name: '同步中...' }) as HTMLButtonElement;
    expect(resyncButton.disabled).toBe(true);
    // saveButton 是飞行中必须一并禁用的保存按钮，避免与重同步结果互相覆盖。
    const saveButton = screen.getByRole('button', { name: '保存配置' }) as HTMLButtonElement;
    expect(saveButton.disabled).toBe(true);
    fireEvent.click(resyncButton);
    expect(modalAPIMocks.resync).toHaveBeenCalledTimes(1);
    resolveResync?.(resyncedSettings);
    await waitFor(/* inFlightDoneAssertion 等待系统区刷新且按钮恢复可点。 */ () => expect(screen.getByTestId('item-ai-synced-context').textContent).toBe('验货结论：复检通过'));
    expect((screen.getByRole('button', { name: '重新同步' }) as HTMLButtonElement).disabled).toBe(false);
  });

  test('切换商品会取消重同步且旧响应不覆盖新商品', /* resyncStaleCase 验证商品切换后的代次保护。 */ async () => {
    // resolveStaleResync 是首个商品重同步请求的手动完成入口。
    let resolveStaleResync: ((value: ItemAISettings) => void) | undefined;
    // staleResync 是首个商品尚未完成的重同步 Promise。
    const staleResync = new Promise<ItemAISettings>(/* staleResyncExecutor 暴露过期重同步的完成函数。 */ resolve => { resolveStaleResync = resolve; });
    modalAPIMocks.resync.mockImplementationOnce(/* delayedStaleResyncImplementation 返回可手动完成的过期重同步请求。 */ () => staleResync);
    modalAPIMocks.get.mockResolvedValueOnce(loadedSettings);
    modalAPIMocks.get.mockResolvedValueOnce({ ai_override: 'disabled', item_context: '第二件商品资料', synced_context: '第二件商品事实', context_manual_locked: false, synced_at_unix: 1700000000 });
    // view 保存可切换商品属性的 React 渲染实例。
    const view = render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* staleLoadAssertion 等待首个商品配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* staleRequestAssertion 等待重同步请求真正发出。 */ () => expect(modalAPIMocks.resync).toHaveBeenCalledTimes(1));
    // resyncSignal 是首个商品重同步收到的取消信号。
    const resyncSignal = modalAPIMocks.resync.mock.calls[0][2].signal as AbortSignal;
    view.rerender(<ItemAISettingsModal item={secondItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* staleSwitchAssertion 等待第二件商品配置写入表单。 */ () => expect(screen.getByDisplayValue('第二件商品资料')).toBeTruthy());
    expect(resyncSignal.aborted).toBe(true);
    resolveStaleResync?.({ ai_override: 'enabled', item_context: '过期资料', synced_context: '过期系统事实', context_manual_locked: true, synced_at_unix: 1 });
    await Promise.resolve();
    expect(screen.queryByDisplayValue('过期资料')).toBeNull();
    expect(screen.getByTestId('item-ai-synced-context').textContent).toBe('第二件商品事实');
    expect(screen.queryByTestId('item-ai-resync-error')).toBeNull();
  });

  test('关闭弹窗会清理重同步错误与未提交草稿', /* resyncCloseCleanupCase 验证关闭后不残留任何界面状态。 */ async () => {
    modalAPIMocks.resync.mockRejectedValueOnce(new ApiError(409, { code: 'conflict', message: 'inspection failed' }));
    render(<ItemAISettingsModal item={firstItem} open onClose={vi.fn()} onSaved={vi.fn()} />);
    await waitFor(/* cleanupLoadAssertion 等待配置读取完成。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.change(screen.getByLabelText('商品专属资料'), { target: { value: '未提交草稿' } });
    fireEvent.click(screen.getByRole('button', { name: '重新同步' }));
    await waitFor(/* cleanupErrorAssertion 等待重同步错误渲染。 */ () => expect(screen.getByTestId('item-ai-resync-error')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByTestId('item-ai-resync-error')).toBeNull();
    expect(screen.queryByDisplayValue('未提交草稿')).toBeNull();
    expect(screen.getByTestId('item-ai-synced-context').textContent).toContain('尚未同步上架事实');
    expect(screen.getByTestId('item-ai-synced-at').textContent).toBe('从未同步');
  });
});
