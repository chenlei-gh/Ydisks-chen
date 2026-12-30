// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import {
  listResaleAccountOptions,
  listResaleDrafts,
  listResalePurchases,
  listResaleRepriceEvents,
} from '../api';
import {
  RESALE_REPRICE_EVENTS_DEFAULT_LIMIT,
  RESALE_REPRICE_SHARED_QUOTA_NOTE,
  RESALE_REPRICE_SOURCE_LISTED_ITEM,
  type ResaleRepriceEvent,
} from '../types';
import ResaleDrafts from './ResaleDrafts';

vi.mock('../reconcileHooks', /* reconcileHooksMockFactory 隔离草稿生效价汇总 Hook，避免审计来源测试触发真实汇总请求。 */ () => ({
  useResaleDraftPricingSummaries: /* useResaleDraftPricingSummariesMock 返回空汇总表与空错误，供审计来源用例稳定渲染。 */ () => ({ summaries: {}, error: '' }),
}));

vi.mock('../api', /* apiMockFactory 提供转卖 Hook 在模块顶层引用的全部接口替身，避免未覆盖的名字在使用点抛错。 */ () => ({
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

// draftsMock 是上架草稿列表读取的可控替身；本测试固定返回空列表，让页面上只剩审计列表这一个 list 角色。
const draftsMock = vi.mocked(listResaleDrafts);
// purchasesMock 是采购台账读取的可控替身；本测试不需要可选采购单，固定返回空列表。
const purchasesMock = vi.mocked(listResalePurchases);
// accountsMock 是账号摘要读取的可控替身；本测试不需要可选账号，固定返回空列表。
const accountsMock = vi.mocked(listResaleAccountOptions);
// repriceEventsMock 是改价审计读取的可控替身；该端点只读本地数据，不产生任何平台请求。
const repriceEventsMock = vi.mocked(listResaleRepriceEvents);

// LISTED_ITEM_SOURCE_LINE 是老商品（无草稿）来源的完整来源行文本；draft_id 为 0 时页面必须渲染这一整行。
const LISTED_ITEM_SOURCE_LINE = '采购单 #7 · 老商品改价（无草稿） · 账号 cookie-a · 商品 item-9001';
// DRAFT_SOURCE_LINE 是草稿来源的完整来源行文本；draft_id 非 0 时这一行必须逐字不变。
const DRAFT_SOURCE_LINE = '采购单 #8 · 草稿 #23 · 账号 cookie-a · 商品 item-9002';
// LISTED_ITEM_AMOUNT_LINE 是老商品审计行的金额行；与草稿审计一样，applied 状态按对齐 AfterPriceCents 口径展示「生效价」而非「目标」。
const LISTED_ITEM_AMOUNT_LINE = '改前 ¥169.00 → 生效价 ¥152.10 · 冻结底价 ¥110.00';
// DRAFT_AMOUNT_LINE 是草稿审计行的金额行；两种来源的金额口径必须一致，applied 均为生效价。
const DRAFT_AMOUNT_LINE = '改前 ¥899.00 → 生效价 ¥799.00 · 冻结底价 ¥700.00';
// LISTED_ITEM_SOURCE_PATTERN 用于按来源标签子串定位节点；来源标签嵌在整行拼接文本里，精确串匹配永远命中不到。
const LISTED_ITEM_SOURCE_PATTERN = new RegExp(RESALE_REPRICE_SOURCE_LISTED_ITEM, 'u');
// DRAFT_SOURCE_PATTERN 用于按草稿主键子串定位节点；页面上的「草稿 #」只可能来自审计来源行。
const DRAFT_SOURCE_PATTERN = /草稿 #/u;
// AUDIT_EMPTY_TEXT 是审计区在没有任何尝试时的空态文案；它的出现证明审计读取已经结算。
const AUDIT_EMPTY_TEXT = '还没有改价尝试。';
// AUDIT_READ_FAILURE_PREFIX 是审计读取失败段落的前缀；页面只在该段落里展示失败原因。
const AUDIT_READ_FAILURE_PREFIX = '改价审计读取失败：';

// listedItemRepriceEvent 是来自老商品（无草稿）路径的改价审计行；draftId 恒为 0，页面必须把它与草稿改价区分展示。
const listedItemRepriceEvent: ResaleRepriceEvent = {
  id: 401, purchaseId: 7, draftId: 0, cookieId: 'cookie-a', itemId: 'item-9001',
  beforePrice: '169.00', afterPrice: '152.10', floorPrice: '110.00', status: 'applied', platformContacted: true, source: 'manual',
  reason: '已向平台发出恰好一次改价请求并取得成功回执', createdAt: 1700000800,
};

// draftRepriceEvent 是来自草稿路径的改价审计行；draftId 非 0 时页面必须继续渲染草稿主键而不是来源标签。
const draftRepriceEvent: ResaleRepriceEvent = {
  id: 402, purchaseId: 8, draftId: 23, cookieId: 'cookie-a', itemId: 'item-9002',
  beforePrice: '899.00', afterPrice: '799.00', floorPrice: '700.00', status: 'applied', platformContacted: true, source: 'manual',
  reason: '已向平台发出恰好一次改价请求并取得成功回执', createdAt: 1700000900,
};

// openAudit 展开改价审计区；展开本身才触发一次只读本地数据的审计读取，收起时不发起任何请求。
const openAudit = (): void => {
  fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
};

// closeAudit 收起改价审计区；收起是纯界面动作，不发起任何请求。
const closeAudit = (): void => {
  fireEvent.click(screen.getByRole('button', { name: '收起改价审计' }));
};

// auditItems 返回审计列表中的全部尝试行；空草稿列表下页面只有一个 list 角色，因此按角色可精确定位。
const auditItems = (): HTMLElement[] => within(screen.getByRole('list')).getAllByRole('listitem');

describe('ResaleDrafts 改价审计来源区分', /* 当前测试组验证 draft_id 为 0 的审计行被标记为老商品改价，且与草稿改价共用配额的说明常驻。 */ () => {
  beforeEach(/* 当前回调重置全部替身并装上首屏读取与审计读取的默认实现。 */ () => {
    vi.resetAllMocks();
    draftsMock.mockResolvedValue([]);
    purchasesMock.mockResolvedValue([]);
    accountsMock.mockResolvedValue([]);
    repriceEventsMock.mockResolvedValue([listedItemRepriceEvent, draftRepriceEvent]);
  });

  afterEach(/* 当前回调卸载页面 DOM，避免上一条用例的节点影响下一条查询。 */ () => {
    cleanup();
  });

  test('两种来源并存时按 draft_id 区分展示且互不串味', /* 当前回调验证老商品来源不会被渲染成「草稿 #0」，草稿来源也不会被渲染成来源标签。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    openAudit();
    await waitFor(/* auditAssertion 等待审计读取完成并渲染两行。 */ () => expect(auditItems()).toHaveLength(2));

    // listedItemRow 是老商品来源的审计行；draftRow 是草稿来源的审计行，按服务端返回顺序排列。
    const [listedItemRow, draftRow] = auditItems();
    expect(listedItemRow.textContent).toContain(LISTED_ITEM_SOURCE_LINE);
    expect(listedItemRow.textContent).not.toContain('草稿 #0');
    expect(draftRow.textContent).toContain(DRAFT_SOURCE_LINE);
    expect(draftRow.textContent).not.toContain(RESALE_REPRICE_SOURCE_LISTED_ITEM);
    // 来源标记只替换草稿主键段：两行 applied 状态的金额口径都必须按 D.1 展示为生效价且与底价一致。
    expect(listedItemRow.textContent).toContain(LISTED_ITEM_AMOUNT_LINE);
    expect(draftRow.textContent).toContain(DRAFT_AMOUNT_LINE);
  });

  test('审计区常驻说明两种来源共用同一套频率配额与熔断状态', /* 当前回调验证使用者不会误以为两处各有独立配额而反复尝试。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));
    // 未展开审计时不得出现该说明：它属于审计区，只在使用者查看审计时才需要读到。
    expect(screen.queryByText(RESALE_REPRICE_SHARED_QUOTA_NOTE)).toBeNull();

    openAudit();
    await waitFor(/* noteAssertion 等待审计区渲染。 */ () => expect(screen.getByText(RESALE_REPRICE_SHARED_QUOTA_NOTE)).toBeTruthy());
    expect(screen.getByText(RESALE_REPRICE_SHARED_QUOTA_NOTE).textContent).toContain('共用同一套频率配额与熔断状态');
  });

  test('只有老商品来源时整个审计区都不出现草稿主键', /* 当前回调验证来源区分不依赖另一种来源同时存在，避免单侧数据时退化成「草稿 #0」。 */ async () => {
    repriceEventsMock.mockResolvedValue([listedItemRepriceEvent]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    openAudit();
    await waitFor(/* auditAssertion 等待审计读取完成并渲染唯一一行。 */ () => expect(auditItems()).toHaveLength(1));

    expect(auditItems()[0].textContent).toContain(LISTED_ITEM_SOURCE_LINE);
    expect(screen.queryByText(DRAFT_SOURCE_PATTERN)).toBeNull();
  });

  test('收起再展开后来源标记仍然正确且按默认条数重新读取', /* 当前回调验证切换审计区不会让来源标记丢失或被旧数据覆盖。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    openAudit();
    await waitFor(/* firstAuditAssertion 等待第一次审计读取渲染两行。 */ () => expect(auditItems()).toHaveLength(2));
    closeAudit();
    expect(screen.queryByRole('list')).toBeNull();

    openAudit();
    await waitFor(/* secondAuditAssertion 等待第二次审计读取渲染两行。 */ () => expect(auditItems()).toHaveLength(2));

    expect(repriceEventsMock).toHaveBeenCalledTimes(2);
    expect(repriceEventsMock).toHaveBeenLastCalledWith(RESALE_REPRICE_EVENTS_DEFAULT_LIMIT, expect.anything());
    expect(auditItems()[0].textContent).toContain(LISTED_ITEM_SOURCE_LINE);
    expect(auditItems()[1].textContent).toContain(DRAFT_SOURCE_LINE);
  });

  test('审计读取失败时不残留任何来源标记', /* 当前回调验证失败不会让上一轮的老商品或草稿来源标记留在界面上误导使用者。 */ async () => {
    repriceEventsMock.mockRejectedValueOnce(new Error('审计读取失败'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    openAudit();
    await waitFor(/* errorAssertion 等待审计读取失败段落出现。 */ () => expect(screen.getByText(`${AUDIT_READ_FAILURE_PREFIX}审计读取失败`)).toBeTruthy());

    expect(screen.queryByRole('list')).toBeNull();
    expect(screen.queryByText(LISTED_ITEM_SOURCE_PATTERN)).toBeNull();
    expect(screen.queryByText(DRAFT_SOURCE_PATTERN)).toBeNull();
  });

  test('审计读取被取消时不展示失败提示也不残留来源标记', /* 当前回调验证取消造成的失败不会被当成读取失败弹给使用者。 */ async () => {
    repriceEventsMock.mockRejectedValueOnce(new Error('请求已取消'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    openAudit();
    // emptyAssertion 等待读取结算后回到空态；空态文案出现即证明读取中状态已结束。
    await waitFor(/* emptyAssertion 等待取消结算后回到空态。 */ () => expect(screen.getByText(AUDIT_EMPTY_TEXT)).toBeTruthy());

    expect(screen.queryByText(`${AUDIT_READ_FAILURE_PREFIX}请求已取消`)).toBeNull();
    expect(screen.queryByRole('list')).toBeNull();
    expect(screen.queryByText(LISTED_ITEM_SOURCE_PATTERN)).toBeNull();
  });

  test('过期的审计响应不能覆盖最新一次读取的来源标记', /* 当前回调验证旧代次响应落地后不会把老商品来源改写成草稿来源。 */ async () => {
    // staleResolve 控制第一次审计读取的落地时机；它在最新一次读取落地之后才落地。
    let staleResolve: (value: ResaleRepriceEvent[]) => void = () => undefined;
    // staleRead 是挂起中的第一次审计读取；它模拟一次比最新读取更慢的旧响应。
    const staleRead = new Promise<ResaleRepriceEvent[]>(/* executor 把落地回调交给测试控制。 */ resolve => { staleResolve = resolve; });
    repriceEventsMock.mockReturnValueOnce(staleRead).mockResolvedValueOnce([listedItemRepriceEvent]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    openAudit();
    expect(repriceEventsMock).toHaveBeenCalledTimes(1);
    closeAudit();
    openAudit();
    await waitFor(/* latestAssertion 等待最新一次审计读取落地。 */ () => expect(auditItems()).toHaveLength(1));

    await act(/* staleScope 让过期的第一次读取落地并排空它之后的微任务。 */ async () => {
      staleResolve([draftRepriceEvent]);
      await staleRead;
      await Promise.resolve();
    });

    // 最新一次读取只有老商品一行；旧响应里的草稿行不得覆盖它。
    expect(auditItems()).toHaveLength(1);
    expect(auditItems()[0].textContent).toContain(LISTED_ITEM_SOURCE_LINE);
    expect(screen.queryByText(DRAFT_SOURCE_PATTERN)).toBeNull();
    expect(repriceEventsMock).toHaveBeenCalledTimes(2);
  });
});
