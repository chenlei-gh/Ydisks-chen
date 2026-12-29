// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import {
  appendKeywordReply,
  createReadinessDeliveryTemplate,
  createReadinessDraft,
  getReadinessSnapshot,
  isReadinessAbortError,
  listReadinessAccountOptions,
  runReadinessChecks,
  saveAccountDefaultReply,
  saveAccountShopRules,
  toReadinessErrorMessage,
} from '../api';
import type {
  ReadinessAccountOption,
  ReadinessCheckItem,
  ReadinessCheckRunResult,
  ReadinessDraftResult,
  ReadinessSnapshot,
} from '../types';
import ReadinessPanel from './ReadinessPanel';

vi.mock('../api', /* readinessApiMockFactory 提供开卖就绪页面所需的全部接口替身。 */ () => ({
  appendKeywordReply: vi.fn(),
  createReadinessDeliveryTemplate: vi.fn(),
  createReadinessDraft: vi.fn(),
  getReadinessSnapshot: vi.fn(),
  isReadinessAbortError: vi.fn(),
  listReadinessAccountOptions: vi.fn(),
  runReadinessChecks: vi.fn(),
  saveAccountDefaultReply: vi.fn(),
  saveAccountShopRules: vi.fn(),
  toReadinessErrorMessage: vi.fn(),
}));

// getSnapshotMock 是只读快照读取的可控替身；它零平台请求、零 token、零外部副作用。
const getSnapshotMock = vi.mocked(getReadinessSnapshot);
// runChecksMock 是显式深度检测的可控替身；每次调用都真实消耗 token 并可能真发通知。
const runChecksMock = vi.mocked(runReadinessChecks);
// listAccountsMock 是账号摘要读取的可控替身。
const listAccountsMock = vi.mocked(listReadinessAccountOptions);
// createDraftMock 是 AI 草拟的可控替身；每次调用都真实消耗 token。
const createDraftMock = vi.mocked(createReadinessDraft);
// appendKeywordMock 是关键词追加的可控替身。
const appendKeywordMock = vi.mocked(appendKeywordReply);
// saveDefaultReplyMock 是默认回复整行覆盖的可控替身。
const saveDefaultReplyMock = vi.mocked(saveAccountDefaultReply);
// createTemplateMock 是发货模板创建的可控替身。
const createTemplateMock = vi.mocked(createReadinessDeliveryTemplate);
// saveShopRulesMock 是店铺规则整行覆盖的可控替身。
const saveShopRulesMock = vi.mocked(saveAccountShopRules);
// isAbortErrorMock 是取消与超时判定替身；这里保留真实语义，避免把普通失败误判成可静默收口。
const isAbortErrorMock = vi.mocked(isReadinessAbortError);
// toErrorMessageMock 是失败提示映射替身；这里保留真实语义，确保断言看到的是固定中文文案。
const toErrorMessageMock = vi.mocked(toReadinessErrorMessage);

/**
 * statusMessages 是本测试复刻的固定中文失败提示表；它与适配层的登记表保持一致，用于断言界面文案永不回显上游原文。
 */
const statusMessages: Readonly<Record<number, string>> = {
  400: '请求参数无效，请检查勾选的检测项与输入内容后重试。',
  401: '登录状态已失效，请重新登录后再试。',
  403: '当前登录用户无权执行该操作。',
  404: '目标账号不存在或不属于当前登录用户，本次没有调用任何模型。',
  409: '当前账号的 AI 议价与固定规则改价配置冲突，请先在账号 AI 设置中调整。',
  500: '服务内部处理失败，请稍后重试。',
  502: 'AI 上游服务不可用，本次草拟未完成，请稍后重试。',
};

// upstreamPayload 是模拟服务端统一错误信封；其中的 message 绝不能出现在用户可见文案里。
const upstreamPayload = { code: 'readiness_failed', message: 'upstream-secret-detail-do-not-show', request_id: 'req-1' };

/**
 * pendingResponse 返回一份由测试控制落地时机的挂起响应，用于制造迟到响应或卸载后的响应。
 * 第一个返回值是尚未落地的 Promise；第二个返回值是让它落地的完成回调。
 */
const pendingResponse = <T,>(): [Promise<T>, (value: T) => void] => {
  // resolve 是测试用来让挂起响应落地的完成回调。
  let resolve: (value: T) => void = () => undefined;
  // promise 是尚未落地的响应，何时完成完全由测试决定。
  const promise = new Promise<T>(/* promiseExecutor 把完成回调交给测试控制，用于制造迟到响应。 */ currentResolve => { resolve = currentResolve; });
  return [promise, resolve];
};

// passItem 是已通过且无动作键的检查项。
const passItem: ReadinessCheckItem = { key: 'cookie', title: '账号凭证', group: '账号', status: 'pass', blocking: false, detail: '凭证有效。', actionKey: '' };

// blockingFailItem 是阻塞开卖且已失败的检查项。
const blockingFailItem: ReadinessCheckItem = { key: 'budget', title: '预算护栏', group: '预算', status: 'fail', blocking: true, detail: '预算未配置。', actionKey: '' };

// textPingItem 是文本连通性动作项；快照里它恒为尚未检测。
const textPingItem: ReadinessCheckItem = { key: 'ai_text', title: 'AI 文本连通性', group: 'AI', status: 'not_run', blocking: false, detail: '需显式检测。', actionKey: 'ai_text_ping' };

// visionPingItem 是视觉连通性动作项；快照里它恒为尚未检测。
const visionPingItem: ReadinessCheckItem = { key: 'ai_vision', title: 'AI 视觉连通性', group: 'AI', status: 'not_run', blocking: false, detail: '需显式检测。', actionKey: 'ai_vision_ping' };

// notificationItem 是通知渠道动作项；执行它会真实发送一条测试通知。
const notificationItem: ReadinessCheckItem = { key: 'notify', title: '通知渠道', group: '通知', status: 'not_run', blocking: false, detail: '会真实发送一条通知。', actionKey: 'notification_channel_send_test' };

// snapshot 是首屏读取返回的权威快照；三条动作项尚未检测，一条阻塞项已失败。
const snapshot: ReadinessSnapshot = {
  generatedAt: 1_700_000_000,
  ready: false,
  blockingCount: 1,
  warningCount: 0,
  notRunCount: 3,
  checks: [passItem, blockingFailItem, textPingItem, visionPingItem, notificationItem],
  categorySuggestions: ['数码配件', '手机壳'],
};

// executedTextPing 是文本连通性检测通过后的结论。
const executedTextPing: ReadinessCheckItem = { ...textPingItem, status: 'pass', detail: '连通正常。' };

// runResult 是文本连通性检测的返回结果。
const runResult: ReadinessCheckRunResult = { ranAt: 1_700_000_100, checks: [executedTextPing] };

// usableAccount 是已启用且持有凭证的账号，可用于草拟。
const usableAccount: ReadinessAccountOption = { id: 'cookie-1', nickname: '小明', username: 'xiaoming', enabled: true, hasCookie: true };

// secondAccount 是切换测试使用的另一个可用账号。
const secondAccount: ReadinessAccountOption = { id: 'cookie-2', nickname: '小红', username: 'xiaohong', enabled: true, hasCookie: true };

// unusableAccount 是没有凭证的账号，不进入可选列表。
const unusableAccount: ReadinessAccountOption = { id: 'cookie-3', nickname: '无凭证', username: 'nocookie', enabled: true, hasCookie: false };

// draftResult 是四类建议齐备且两项既有配置均非空的草拟结果。
const draftResult: ReadinessDraftResult = {
  category: '数码配件',
  keywords: [
    { keyword: '包邮吗', reply: '本店满 99 元包邮。' },
    { keyword: '有货吗', reply: '现货当天发出。' },
  ],
  defaultReply: '您好，客服稍后回复。',
  existingDefaultReply: '旧的默认回复',
  deliveryTemplates: [
    { name: '默认发货', messages: ['第一句', '第二句'] },
    { name: '备用发货', messages: ['备用一'] },
  ],
  shopRules: '新的店铺规则',
  existingShopRules: '旧的店铺规则',
  notices: ['本次结果只是草拟建议。', '关键词只能追加。', '默认回复与店铺规则是整行覆盖。', '发货模板是用户级归属。'],
};

// draftResultWithoutExisting 是两项既有配置均为空的草拟结果；此时覆盖写入无需显式确认。
const draftResultWithoutExisting: ReadinessDraftResult = { ...draftResult, existingDefaultReply: '', existingShopRules: '' };

// staleDraft 是应当被账号切换丢弃的过期草拟结果；它属于另一个账号且品类不同。
const staleDraft: ReadinessDraftResult = { ...draftResult, category: '旧账号品类', existingDefaultReply: '', existingShopRules: '' };

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status" 与 role="alert"。
let alertSpy: ReturnType<typeof vi.spyOn>;

/**
 * installApiSemantics 为两个带真实语义的替身补齐实现。
 * 这两个替身必须保留真实判定规则，否则测试会把普通失败误判成可静默收口、或把上游原文当成界面文案。
 */
const installApiSemantics = (): void => {
  isAbortErrorMock.mockImplementation(/* abortPredicate 复刻真实的取消与超时判定语义。 */ error => error instanceof Error && (error.message.includes('取消') || error.message.includes('超时')));
  toErrorMessageMock.mockImplementation(/* messageMapper 复刻真实的固定中文提示映射语义。 */ (error, fallback) => {
    if (error instanceof ApiError) return statusMessages[error.status] ?? fallback;
    if (error instanceof Error && error.message.includes('取消')) return '请求已取消。';
    if (error instanceof Error && error.message.includes('超时')) return '请求超时，请稍后重试。';
    return fallback;
  });
};

/**
 * renderLoaded 挂载页面并等待首屏只读快照与账号摘要读取完成。
 * 返回值是 testing library 的渲染结果，调用方负责卸载。
 */
const renderLoaded = async () => {
  // view 是页面渲染结果；它的 unmount 由调用方负责。
  const view = render(<ReadinessPanel />);
  await waitFor(/* loadAssertion 等待首屏快照读取完成。 */ () => expect(getSnapshotMock).toHaveBeenCalledTimes(1));
  await waitFor(/* accountAssertion 等待首屏账号摘要读取完成。 */ () => expect(listAccountsMock).toHaveBeenCalledTimes(1));
  return view;
};

/**
 * draftOnce 填写账号与主营品类并显式点击一次草拟按钮。
 * 草拟会真实消耗 token，因此必须走与使用者完全相同的显式点击路径。
 */
const draftOnce = async (): Promise<void> => {
  fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
  fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
  fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
  await waitFor(/* draftAssertion 等待草拟结果落地。 */ () => expect(createDraftMock).toHaveBeenCalledTimes(1));
  await waitFor(/* renderAssertion 等待草拟结果渲染完成。 */ () => expect(screen.getByText('关键词回复建议（只能追加）')).toBeTruthy());
};

describe('ReadinessPanel 快照与深度检测', /* 当前测试组验证打开页面只读快照、深度检测只能由显式点击触发。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    vi.resetAllMocks();
    installApiSemantics();
    getSnapshotMock.mockResolvedValue(snapshot);
    listAccountsMock.mockResolvedValue([usableAccount, secondAccount, unusableAccount]);
    runChecksMock.mockResolvedValue(runResult);
    createDraftMock.mockResolvedValue(draftResult);
    appendKeywordMock.mockResolvedValue();
    saveDefaultReplyMock.mockResolvedValue();
    createTemplateMock.mockResolvedValue();
    saveShopRulesMock.mockResolvedValue();
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('打开页面只读快照，绝不自动执行深度检测或草拟', /* 当前回调验证耗 token 且可能真发通知的动作只能由显式点击触发。 */ async () => {
    await renderLoaded();
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
    expect(runChecksMock).not.toHaveBeenCalled();
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(appendKeywordMock).not.toHaveBeenCalled();
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
    expect(screen.getByText('开卖就绪')).toBeTruthy();
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('尚未检测的项显示为「尚未检测」并给出深度检测入口', /* 当前回调验证 not_run 不会被渲染成通过或失败。 */ async () => {
    await renderLoaded();
    // badgeTexts 是页面上全部「尚未检测」文本，包含概览卡片标签与三个动作项徽标。
    const badgeTexts = screen.getAllByText('尚未检测');
    expect(badgeTexts).toHaveLength(4);
    expect(screen.getByLabelText('深度检测：AI 文本连通性')).toBeTruthy();
    expect(screen.getByLabelText('深度检测：AI 视觉连通性')).toBeTruthy();
    expect(screen.getByLabelText('深度检测：通知渠道')).toBeTruthy();
    // hintTexts 是页面上全部「读取快照不会代为执行」提示；快照里三个动作项都尚未检测，因此各渲染一条。
    const hintTexts = screen.getAllByText('该项耗 token 或有真实副作用，读取快照不会代为执行');
    expect(hintTexts).toHaveLength(3);
  });

  test('无动作键的检查项不提供深度检测入口', /* 当前回调验证无需显式动作的项不会被误导成可检测。 */ async () => {
    await renderLoaded();
    expect(screen.queryByLabelText('深度检测：账号凭证')).toBeNull();
    expect(screen.queryByLabelText('深度检测：预算护栏')).toBeNull();
  });

  test('概览读数按服务端事实展示就绪结论与阻塞说明', /* 当前回调验证前端不重算服务端读数。 */ async () => {
    await renderLoaded();
    expect(screen.getByText('尚未就绪')).toBeTruthy();
    expect(screen.getByText('当前存在阻塞开卖的检查项')).toBeTruthy();
    expect(screen.queryByText('已就绪')).toBeNull();
    expect(screen.getByText('失败即阻塞开卖')).toBeTruthy();
  });

  test('检查项按业务分组渲染且不生成空分组', /* 当前回调验证分组顺序来自接口。 */ async () => {
    await renderLoaded();
    // groupTitles 是页面上全部分组标题。
    const groupTitles = screen.getAllByRole('heading', { level: 3 }).map(/* heading 是单个分组标题。 */ heading => heading.textContent);
    expect(groupTitles).toContain('账号');
    expect(groupTitles).toContain('预算');
    expect(groupTitles).toContain('AI');
    expect(groupTitles).toContain('通知');
  });

  test('勾选动作键本身不发起任何请求', /* 当前回调验证勾选零请求、零 token、零外部副作用。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    expect(screen.getByText('已勾选 1 项')).toBeTruthy();
    expect(runChecksMock).not.toHaveBeenCalled();
    expect(createDraftMock).not.toHaveBeenCalled();
  });

  test('取消勾选后已勾选条数回到零', /* 当前回调验证勾选计数跟随使用者操作。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    expect(screen.getByText('已勾选 0 项')).toBeTruthy();
  });

  test('未勾选任何项时点击深度检测在本地拦下且不发请求', /* 当前回调验证服务端必然返回 400 的空集合不会真的打到服务端。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByRole('button', { name: '执行深度检测' }));
    await waitFor(/* errorAssertion 等待本地拦截提示写入界面。 */ () => expect(screen.getByRole('alert').textContent).toContain('请先勾选至少一项深度检测'));
    expect(runChecksMock).not.toHaveBeenCalled();
  });

  test('点击深度检测后只提交使用者勾选的动作键', /* 当前回调验证请求参数取自最新勾选且只发一次。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    fireEvent.click(screen.getByRole('button', { name: '执行深度检测' }));
    await waitFor(/* runAssertion 等待深度检测请求发出。 */ () => expect(runChecksMock).toHaveBeenCalledTimes(1));
    expect(runChecksMock.mock.calls[0][0]).toEqual(['ai_text_ping']);
    expect(createDraftMock).not.toHaveBeenCalled();
  });

  test('深度检测完成后给出页内成功反馈', /* 当前回调验证结论已并入概览与各分组。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    fireEvent.click(screen.getByRole('button', { name: '执行深度检测' }));
    await waitFor(/* noticeAssertion 等待成功反馈出现。 */ () => expect(screen.getByRole('status').textContent).toContain('深度检测已完成'));
    expect(screen.getByRole('status').textContent).toContain('结论已并入上方自检概览与各分组');
  });

  test('深度检测结论覆盖本地快照且不重新读取快照', /* 当前回调验证服务端不持久化结论，重读会把刚跑出的结论冲回尚未检测。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    fireEvent.click(screen.getByRole('button', { name: '执行深度检测' }));
    await waitFor(/* mergeAssertion 等待结论并入本地快照。 */ () => expect(screen.getByText('连通正常。')).toBeTruthy());
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
    // badgeTexts 是合并后页面上全部「尚未检测」文本；本次检测把一项翻成已通过，因此少一个徽标。
    expect(screen.getAllByText('尚未检测')).toHaveLength(3);
  });

  test('深度检测失败时给出固定中文提示且不透传上游原文', /* 当前回调验证用户永远看不到服务端内部信息。 */ async () => {
    runChecksMock.mockRejectedValueOnce(new ApiError(500, upstreamPayload));
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    fireEvent.click(screen.getByRole('button', { name: '执行深度检测' }));
    await waitFor(/* errorAssertion 等待失败横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('服务内部处理失败'));
    expect(screen.getByRole('alert').textContent).not.toContain('upstream-secret-detail-do-not-show');
  });

  test('深度检测在飞期间重复点击不会发出第二个请求', /* 当前回调验证每次检测都真实消耗 token 并可能真发通知。 */ async () => {
    // [pending, resolvePending] 是本次深度检测留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessCheckRunResult>();
    runChecksMock.mockReturnValueOnce(pending);
    await renderLoaded();
    fireEvent.click(screen.getByLabelText('深度检测：AI 文本连通性'));
    fireEvent.click(screen.getByRole('button', { name: '执行深度检测' }));
    await waitFor(/* pendingAssertion 等待在飞状态生效。 */ () => expect(screen.getByRole('button', { name: '正在检测…' })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '正在检测…' }));
    expect(runChecksMock).toHaveBeenCalledTimes(1);
    resolvePending(runResult);
    await waitFor(/* settleAssertion 等待在飞状态结束。 */ () => expect(screen.getByRole('button', { name: '执行深度检测' })).toBeTruthy());
  });

  test('快照读取失败时给出固定中文提示且展示空态', /* 当前回调验证失败文案不包含上游原文。 */ async () => {
    getSnapshotMock.mockRejectedValueOnce(new ApiError(500, upstreamPayload));
    render(<ReadinessPanel />);
    await waitFor(/* errorAssertion 等待失败横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('服务内部处理失败'));
    expect(screen.getByRole('alert').textContent).not.toContain('upstream-secret-detail-do-not-show');
    expect(screen.getByText('尚未读取到自检快照，请点击「重新读取快照」。')).toBeTruthy();
    expect(runChecksMock).not.toHaveBeenCalled();
  });

  test('读取在飞期间重新读取按钮被禁用且响应落地后恢复可用', /* 当前回调验证不会同时存在两个快照读取。 */ async () => {
    // [pending, resolvePending] 是首屏读取留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessSnapshot>();
    getSnapshotMock.mockReturnValueOnce(pending);
    render(<ReadinessPanel />);
    await waitFor(/* firstAssertion 等待首屏读取发出。 */ () => expect(getSnapshotMock).toHaveBeenCalledTimes(1));
    // 在飞期间按钮必须被禁用且文案改为在飞提示，因此使用者此时无法发起第二次读取。
    const inFlightButton = screen.getByRole('button', { name: '正在读取快照…' });
    expect((inFlightButton as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole('button', { name: '重新读取快照' })).toBeNull();
    resolvePending(snapshot);
    await waitFor(/* settleAssertion 等待快照落地后按钮恢复可用。 */ () => expect(screen.getByRole('button', { name: '重新读取快照' })).toBeTruthy());
    expect((screen.getByRole('button', { name: '重新读取快照' }) as HTMLButtonElement).disabled).toBe(false);
    // 只有首屏那一次读取被发出过；在飞期间的禁用确实拦住了第二个请求。
    expect(getSnapshotMock).toHaveBeenCalledTimes(1);
    expect(screen.getByText('尚未就绪')).toBeTruthy();
  });

  test('卸载时取消在途快照读取', /* 当前回调验证卸载保护。 */ async () => {
    // [pending, resolvePending] 是首屏读取留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessSnapshot>();
    getSnapshotMock.mockReturnValueOnce(pending);
    // view 是页面渲染结果。
    const view = render(<ReadinessPanel />);
    await waitFor(/* firstAssertion 等待首屏读取发出。 */ () => expect(getSnapshotMock).toHaveBeenCalledTimes(1));
    // options 是首屏读取收到的控制参数。
    const options = getSnapshotMock.mock.calls[0][0];
    view.unmount();
    expect(options?.signal?.aborted).toBe(true);
    resolvePending(snapshot);
    await waitFor(/* settleAssertion 等待过期响应落地。 */ () => expect(getSnapshotMock).toHaveBeenCalledTimes(1));
  });

  test('账号摘要读取失败时在草拟区给出固定中文提示', /* 当前回调验证账号读取失败不会让下拉静默为空。 */ async () => {
    listAccountsMock.mockRejectedValueOnce(new ApiError(403, upstreamPayload));
    render(<ReadinessPanel />);
    await waitFor(/* errorAssertion 等待账号读取失败提示出现。 */ () => expect(screen.getByText('当前登录用户无权执行该操作。')).toBeTruthy());
    await waitFor(/* emptyAssertion 等待失败提示与读取结束标记同时落地后展示空账号说明。 */ () => expect(screen.getByText('没有可用于草拟的账号：账号需要已启用并持有可用凭证。')).toBeTruthy());
  });

  test('没有凭证的账号不进入草拟下拉', /* 当前回调验证必然失败的账号不会被使用者选中。 */ async () => {
    await renderLoaded();
    // optionTexts 是草拟账号下拉中的可选项文本。
    const optionTexts = screen.getAllByRole('option').map(/* option 是下拉中的单个可选项。 */ option => option.textContent);
    expect(optionTexts).toContain('小明');
    expect(optionTexts).toContain('小红');
    expect(optionTexts).not.toContain('无凭证');
  });
});

describe('ReadinessPanel AI 草拟', /* 当前测试组验证草拟只能由显式点击触发、结果只展示不自动写入。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    vi.resetAllMocks();
    installApiSemantics();
    getSnapshotMock.mockResolvedValue(snapshot);
    listAccountsMock.mockResolvedValue([usableAccount, secondAccount, unusableAccount]);
    runChecksMock.mockResolvedValue(runResult);
    createDraftMock.mockResolvedValue(draftResult);
    appendKeywordMock.mockResolvedValue();
    saveDefaultReplyMock.mockResolvedValue();
    createTemplateMock.mockResolvedValue();
    saveShopRulesMock.mockResolvedValue();
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('输入账号与品类本身不发起草拟', /* 当前回调验证表单输入零请求。 */ async () => {
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
    expect(createDraftMock).not.toHaveBeenCalled();
    expect(screen.getByText('选择账号并填写主营品类后点击「生成草拟建议」。')).toBeTruthy();
  });

  test('未选择账号时点击草拟在本地拦下且不发请求', /* 当前回调验证前端不会用占位账号去触发真实模型调用。 */ async () => {
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
    fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
    await waitFor(/* errorAssertion 等待本地拦截提示出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('请先选择草拟使用的账号'));
    expect(createDraftMock).not.toHaveBeenCalled();
  });

  test('未填写主营品类时点击草拟在本地拦下且不发请求', /* 当前回调验证聚合预填不会被当作事实直接提交。 */ async () => {
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
    fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
    await waitFor(/* errorAssertion 等待本地拦截提示出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('请先填写主营品类'));
    expect(createDraftMock).not.toHaveBeenCalled();
  });

  test('品类建议只是预填，点击后填入输入框且不触发草拟', /* 当前回调验证预填不会被当作事实直接提交。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByRole('button', { name: '手机壳' }));
    expect((screen.getByLabelText('主营品类') as HTMLInputElement).value).toBe('手机壳');
    expect(createDraftMock).not.toHaveBeenCalled();
  });

  test('预填后的主营品类仍然可以由使用者改写', /* 当前回调验证输入框始终可编辑。 */ async () => {
    await renderLoaded();
    fireEvent.click(screen.getByRole('button', { name: '数码配件' }));
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '二手笔记本' } });
    expect((screen.getByLabelText('主营品类') as HTMLInputElement).value).toBe('二手笔记本');
    expect(createDraftMock).not.toHaveBeenCalled();
  });

  test('显式点击后按当前账号与品类发起一次草拟', /* 当前回调验证请求参数取自最新输入且只发一次。 */ async () => {
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
    fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
    await waitFor(/* draftAssertion 等待草拟请求发出。 */ () => expect(createDraftMock).toHaveBeenCalledTimes(1));
    expect(createDraftMock.mock.calls[0][0]).toBe('cookie-1');
    expect(createDraftMock.mock.calls[0][1]).toBe('数码配件');
  });

  test('草拟结果只展示不自动写入任何配置', /* 当前回调验证写入必须由使用者逐条勾选后触发。 */ async () => {
    await renderLoaded();
    await draftOnce();
    expect(appendKeywordMock).not.toHaveBeenCalled();
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
    expect(screen.getByText('草拟只返回建议，不会写入任何配置')).toBeTruthy();
  });

  test('草拟结果必须展示全部中文声明', /* 当前回调验证不得因为结果看似成功而隐藏任何一条声明。 */ async () => {
    await renderLoaded();
    await draftOnce();
    for (const notice /* notice 是必须完整展示的一条中文声明。 */ of draftResult.notices) {
      expect(screen.getByText(notice)).toBeTruthy();
    }
  });

  test('草拟结果展示四类建议与本次实际使用的主营品类', /* 当前回调验证建议内容与实际品类都被如实展示。 */ async () => {
    await renderLoaded();
    await draftOnce();
    expect(screen.getByText('本次草拟使用的主营品类：数码配件')).toBeTruthy();
    expect(screen.getByText('本店满 99 元包邮。')).toBeTruthy();
    expect(screen.getByText('现货当天发出。')).toBeTruthy();
    expect(screen.getByText('您好，客服稍后回复。')).toBeTruthy();
    expect(screen.getByText('新的店铺规则')).toBeTruthy();
    expect(screen.getByText('第一句')).toBeTruthy();
    expect(screen.getByText('第二句')).toBeTruthy();
    expect(screen.getByText('备用一')).toBeTruthy();
  });

  test('当前配置非空时展示当前内容且确认框默认未勾选', /* 当前回调验证覆盖语义必须由使用者显式确认。 */ async () => {
    await renderLoaded();
    await draftOnce();
    expect(screen.getByText('当前已配置的默认回复')).toBeTruthy();
    expect(screen.getByText('旧的默认回复')).toBeTruthy();
    expect(screen.getByText('当前已配置的店铺规则')).toBeTruthy();
    expect(screen.getByText('旧的店铺规则')).toBeTruthy();
    expect((screen.getByLabelText('我已确认整行覆盖当前默认回复') as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('我已确认整行覆盖当前店铺规则') as HTMLInputElement).checked).toBe(false);
  });

  test('当前配置为空时不渲染确认框并明确告知未配置', /* 当前回调验证确认只在既有内容非空时才是必需的。 */ async () => {
    createDraftMock.mockResolvedValueOnce(draftResultWithoutExisting);
    await renderLoaded();
    await draftOnce();
    expect(screen.getByText('当前未配置默认回复。')).toBeTruthy();
    expect(screen.getByText('当前未配置店铺规则。')).toBeTruthy();
    expect(screen.queryByLabelText('我已确认整行覆盖当前默认回复')).toBeNull();
    expect(screen.queryByLabelText('我已确认整行覆盖当前店铺规则')).toBeNull();
  });

  test('草拟结果到达后没有任何条目被默认勾选', /* 当前回调验证写入必须由使用者逐条勾选。 */ async () => {
    await renderLoaded();
    await draftOnce();
    expect((screen.getByLabelText('关键词：包邮吗') as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('关键词：有货吗') as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('默认回复（整行覆盖）') as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('发货模板：默认发货') as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('发货模板：备用发货') as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText('店铺规则（整行覆盖）') as HTMLInputElement).checked).toBe(false);
  });

  test('草拟失败时给出固定中文提示且不展示任何建议', /* 当前回调验证界面不会回显上游原文。 */ async () => {
    createDraftMock.mockRejectedValueOnce(new ApiError(502, upstreamPayload));
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
    fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
    await waitFor(/* errorAssertion 等待失败横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('AI 上游服务不可用'));
    expect(screen.getByRole('alert').textContent).not.toContain('upstream-secret-detail-do-not-show');
    expect(screen.queryByText('关键词回复建议（只能追加）')).toBeNull();
  });

  test('草拟在飞期间重复点击不会发出第二个请求', /* 当前回调验证每次草拟都真实消耗 token。 */ async () => {
    // [pending, resolvePending] 是本次草拟留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<ReadinessDraftResult>();
    createDraftMock.mockReturnValueOnce(pending);
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
    fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
    await waitFor(/* pendingAssertion 等待在飞状态生效。 */ () => expect(screen.getByRole('button', { name: '正在草拟…' })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '正在草拟…' }));
    expect(createDraftMock).toHaveBeenCalledTimes(1);
    resolvePending(draftResult);
    await waitFor(/* settleAssertion 等待在飞状态结束。 */ () => expect(screen.getByRole('button', { name: '生成草拟建议' })).toBeTruthy());
  });

  test('切换账号会清空该账号下已失效的草拟结果与勾选', /* 当前回调验证旧账号的建议不会写入新账号。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    expect((screen.getByLabelText('关键词：包邮吗') as HTMLInputElement).checked).toBe(true);
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-2' } });
    expect(screen.queryByText('关键词回复建议（只能追加）')).toBeNull();
    expect(screen.getByText('选择账号并填写主营品类后点击「生成草拟建议」。')).toBeTruthy();
    expect(appendKeywordMock).not.toHaveBeenCalled();
  });

  test('切换账号后迟到的旧账号草拟响应不会落地', /* 当前回调验证过期响应不能覆盖当前状态。 */ async () => {
    // [stale, resolveStale] 是旧账号草拟留下的挂起响应及其完成回调。
    const [stale, resolveStale] = pendingResponse<ReadinessDraftResult>();
    createDraftMock.mockReturnValueOnce(stale);
    await renderLoaded();
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-1' } });
    fireEvent.change(screen.getByLabelText('主营品类'), { target: { value: '数码配件' } });
    fireEvent.click(screen.getByRole('button', { name: '生成草拟建议' }));
    await waitFor(/* pendingAssertion 等待草拟请求发出。 */ () => expect(createDraftMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-2' } });
    resolveStale(staleDraft);
    await waitFor(/* settleAssertion 等待过期响应落地。 */ () => expect(screen.getByText('选择账号并填写主营品类后点击「生成草拟建议」。')).toBeTruthy());
    expect(screen.queryByText('旧账号品类')).toBeNull();
    expect(screen.queryByText('关键词回复建议（只能追加）')).toBeNull();
  });
});

describe('ReadinessPanel 逐条写入既有端点', /* 当前测试组验证写入必须逐条勾选、关键词只能追加、覆盖写入必须显式确认。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    vi.resetAllMocks();
    installApiSemantics();
    getSnapshotMock.mockResolvedValue(snapshot);
    listAccountsMock.mockResolvedValue([usableAccount, secondAccount, unusableAccount]);
    runChecksMock.mockResolvedValue(runResult);
    createDraftMock.mockResolvedValue(draftResult);
    appendKeywordMock.mockResolvedValue();
    saveDefaultReplyMock.mockResolvedValue();
    createTemplateMock.mockResolvedValue();
    saveShopRulesMock.mockResolvedValue();
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('未勾选任何条目时点击写入在本地拦下且不发任何请求', /* 当前回调验证写入必须由使用者显式勾选。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* errorAssertion 等待本地拦截提示出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('请先勾选至少一条要写入的建议'));
    expect(appendKeywordMock).not.toHaveBeenCalled();
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
  });

  test('勾选关键词后写入只调用追加端点', /* 当前回调验证关键词只能追加，绝不触发全量覆盖。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* writeAssertion 等待关键词追加发出。 */ () => expect(appendKeywordMock).toHaveBeenCalledTimes(1));
    expect(appendKeywordMock.mock.calls[0][0]).toBe('cookie-1');
    expect(appendKeywordMock.mock.calls[0][1]).toBe('包邮吗');
    expect(appendKeywordMock.mock.calls[0][2]).toBe('本店满 99 元包邮。');
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
    expect(createTemplateMock).not.toHaveBeenCalled();
    expect(saveShopRulesMock).not.toHaveBeenCalled();
  });

  test('当前默认回复非空且未显式确认时写入在本地拦下', /* 当前回调验证覆盖语义必须由使用者显式确认。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('默认回复（整行覆盖）'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* errorAssertion 等待本地拦截提示出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('默认回复是整行覆盖'));
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
  });

  test('当前店铺规则非空且未显式确认时写入在本地拦下', /* 当前回调验证覆盖语义必须由使用者显式确认。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('店铺规则（整行覆盖）'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* errorAssertion 等待本地拦截提示出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('店铺规则是整行覆盖'));
    expect(saveShopRulesMock).not.toHaveBeenCalled();
  });

  test('显式确认覆盖后写入才会发出', /* 当前回调验证确认状态只由使用者改变。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('默认回复（整行覆盖）'));
    fireEvent.click(screen.getByLabelText('我已确认整行覆盖当前默认回复'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* writeAssertion 等待默认回复写入发出。 */ () => expect(saveDefaultReplyMock).toHaveBeenCalledTimes(1));
    expect(saveDefaultReplyMock.mock.calls[0][0]).toBe('cookie-1');
    expect(saveDefaultReplyMock.mock.calls[0][1]).toBe('您好，客服稍后回复。');
  });

  test('取消覆盖确认后写入重新被拦下', /* 当前回调验证确认可以撤销。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('默认回复（整行覆盖）'));
    fireEvent.click(screen.getByLabelText('我已确认整行覆盖当前默认回复'));
    fireEvent.click(screen.getByLabelText('我已确认整行覆盖当前默认回复'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* errorAssertion 等待本地拦截提示出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('默认回复是整行覆盖'));
    expect(saveDefaultReplyMock).not.toHaveBeenCalled();
  });

  test('四类建议同时勾选并确认后按顺序写入并逐条展示结果', /* 当前回调验证写入顺序与逐条结果展示。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    fireEvent.click(screen.getByLabelText('默认回复（整行覆盖）'));
    fireEvent.click(screen.getByLabelText('发货模板：备用发货'));
    fireEvent.click(screen.getByLabelText('店铺规则（整行覆盖）'));
    fireEvent.click(screen.getByLabelText('我已确认整行覆盖当前默认回复'));
    fireEvent.click(screen.getByLabelText('我已确认整行覆盖当前店铺规则'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* writeAssertion 等待四类写入全部完成。 */ () => expect(saveShopRulesMock).toHaveBeenCalledTimes(1));
    expect(appendKeywordMock).toHaveBeenCalledTimes(1);
    expect(saveDefaultReplyMock).toHaveBeenCalledTimes(1);
    expect(createTemplateMock).toHaveBeenCalledTimes(1);
    expect(createTemplateMock.mock.calls[0][0]).toEqual({ name: '备用发货', messages: ['备用一'] });
    expect(screen.getByText('本次写入结果')).toBeTruthy();
    expect(screen.getByText('包邮吗：已追加到关键词回复规则。')).toBeTruthy();
    expect(screen.getByText('默认回复：已整行覆盖默认回复。')).toBeTruthy();
    expect(screen.getByText('备用发货：已写入当前登录用户名下的发货模板。')).toBeTruthy();
    expect(screen.getByText('店铺规则：已整行覆盖店铺规则。')).toBeTruthy();
  });

  test('单条写入失败时展示固定中文提示且其它条目继续写入', /* 当前回调验证一次失败不会让已得结果整体丢失。 */ async () => {
    appendKeywordMock.mockRejectedValueOnce(new ApiError(500, upstreamPayload));
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    fireEvent.click(screen.getByLabelText('关键词：有货吗'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* writeAssertion 等待两条关键词追加都发出。 */ () => expect(appendKeywordMock).toHaveBeenCalledTimes(2));
    await waitFor(/* outcomeAssertion 等待失败结果展示。 */ () => expect(screen.getByText('包邮吗：服务内部处理失败，请稍后重试。')).toBeTruthy());
    expect(screen.getByText('有货吗：已追加到关键词回复规则。')).toBeTruthy();
  });

  test('写入期间重复点击不会发出第二轮写入', /* 当前回调验证写入会修改真实配置。 */ async () => {
    // [pending, resolvePending] 是第一条关键词追加留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<void>();
    appendKeywordMock.mockReturnValueOnce(pending);
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* pendingAssertion 等待在飞状态生效。 */ () => expect(screen.getByRole('button', { name: '正在写入…' })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '正在写入…' }));
    expect(appendKeywordMock).toHaveBeenCalledTimes(1);
    resolvePending();
    await waitFor(/* settleAssertion 等待在飞状态结束。 */ () => expect(screen.getByRole('button', { name: '写入已勾选建议' })).toBeTruthy());
  });

  test('写入期间切换账号会让本轮写入结果整体作废', /* 当前回调验证旧账号的写入结果不会显示在新账号界面。 */ async () => {
    // [pending, resolvePending] 是第一条关键词追加留下的挂起响应及其完成回调。
    const [pending, resolvePending] = pendingResponse<void>();
    appendKeywordMock.mockReturnValueOnce(pending);
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* pendingAssertion 等待写入请求发出。 */ () => expect(appendKeywordMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('草拟账号'), { target: { value: 'cookie-2' } });
    resolvePending();
    await waitFor(/* settleAssertion 等待过期写入结果落地。 */ () => expect(screen.getByText('选择账号并填写主营品类后点击「生成草拟建议」。')).toBeTruthy());
    expect(screen.queryByText('本次写入结果')).toBeNull();
    expect(screen.queryByText('包邮吗：已追加到关键词回复规则。')).toBeNull();
  });

  test('清除结果会收起上一次写入的逐条结果', /* 当前回调验证使用者可以手动收起结果区。 */ async () => {
    await renderLoaded();
    await draftOnce();
    fireEvent.click(screen.getByLabelText('关键词：包邮吗'));
    fireEvent.click(screen.getByRole('button', { name: '写入已勾选建议' }));
    await waitFor(/* outcomeAssertion 等待写入结果展示。 */ () => expect(screen.getByText('本次写入结果')).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: '清除结果' }));
    expect(screen.queryByText('本次写入结果')).toBeNull();
  });
});
