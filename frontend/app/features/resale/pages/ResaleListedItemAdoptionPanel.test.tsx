// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import { adoptResaleListedItem, listResaleListedItems } from '../api';
import type { ResaleListedItem, ResaleListedItemAdoptionResult, ResalePurchase } from '../types';
import {
  RESALE_LISTED_ITEM_ADOPTION_CONFLICT,
  RESALE_LISTED_ITEM_ADOPTION_DONE,
  RESALE_LISTED_ITEM_ADOPTION_EMPTY,
  RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID,
  RESALE_LISTED_ITEM_ADOPTION_FLOOR_LABEL,
  RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_UNAVAILABLE,
  RESALE_LISTED_ITEM_ADOPTION_LOADING,
  RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_OPTION_SUFFIX,
  RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION,
  RESALE_LISTED_ITEM_ADOPTION_SELECT_LABEL,
  RESALE_LISTED_ITEM_ADOPTION_SELECT_REQUIRED,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_CONFIRM,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_CHANGED,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT,
  RESALE_LISTED_ITEM_ADOPTION_SUBMIT,
  RESALE_LISTED_ITEM_ADOPTION_SUBMITTING,
  RESALE_LISTED_ITEM_PANEL_CLOSE,
} from '../types';
import ResaleListedItemAdoptionPanel from './ResaleListedItemAdoptionPanel';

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

// listedItemsMock 是本地在售商品读取的可控替身；该端点零平台请求，只读本地 item_info 事实。
const listedItemsMock = vi.mocked(listResaleListedItems);
// adoptMock 是老商品接入请求的可控替身；接入会写入一张采购单，因此不得重复提交。
const adoptMock = vi.mocked(adoptResaleListedItem);
// closeSpy 记录使用者关闭面板的次数；接入失败时面板必须保持打开。
const closeSpy = vi.fn();
// adoptedSpy 记录接入成功回调次数；它只应在服务端确实建立采购单后触发一次。
const adoptedSpy = vi.fn();

// LISTED_OPTION_COUNT 是下拉渲染完成后的条目总数：一条占位选项加两件在售商品。
const LISTED_OPTION_COUNT = 3;

// singleSpecItem 是可接入的单规格在售商品；多规格标记为 false 表示服务端不会因多规格拒绝它。
const singleSpecItem: ResaleListedItem = {
  id: 41, cookieId: 'cookie-1', itemId: 'item-9001', title: '保温杯', category: '家居日用',
  price: '59.00', image: 'https://example.invalid/a.png', isMultiSpec: false, multiQuantityDelivery: false,
};

// multiSpecItem 是多规格在售商品；它必须留在可选列表里但被提示性禁用，不能被隐藏。
const multiSpecItem: ResaleListedItem = {
  id: 42, cookieId: 'cookie-1', itemId: 'item-9002', title: '多规格数据线', category: '数码配件',
  price: '19.00', image: '', isMultiSpec: true, multiQuantityDelivery: false,
};

// adoptionPurchase 是接入成功后服务端新建的已上架采购单；上架账号与商品标识指向被接入的那件老商品。
const adoptionPurchase: ResalePurchase = {
  id: 3, candidateId: 0, sourceItemId: '', sourceUrl: '', title: '保温杯', category: '家居日用',
  conditionNote: '', accessories: '', buyPrice: '0.00', buyShipping: '0.00', sellShipping: '0.00', targetProfit: '0.00',
  expectedPrice: '0.00', floorPrice: '110.00', status: 'listed', listedCookieId: 'cookie-1', listedItemId: 'item-9001',
  boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

// ADOPTION_NOTICE_AFTER_DELIST 是服务端要求必须展示的下架后状态声明；页面不得因为「看起来都是成功」而隐藏它。
const ADOPTION_NOTICE_AFTER_DELIST = '商品下架后采购单不会自动变更状态，请在台账手动置为已放弃。';
// ADOPTION_NOTICE_NO_PLATFORM_CALL 是服务端关于接入零平台请求的声明；它同样必须逐条展示。
const ADOPTION_NOTICE_NO_PLATFORM_CALL = '接入不发起任何平台请求。';

// adoptionResult 是一次成功接入的直接结论；知识同步恒为不可用，发货门禁已变更，两条声明必须全部展示。
const adoptionResult: ResaleListedItemAdoptionResult = {
  purchase: adoptionPurchase,
  knowledgeSyncAvailable: false,
  saleRegistrationAvailable: true,
  shipmentGateChanged: true,
  notices: [ADOPTION_NOTICE_AFTER_DELIST, ADOPTION_NOTICE_NO_PLATFORM_CALL],
};

// renderPanel 只挂载面板，不等待首屏读取结算；读取失败与取消用例必须用它在读取未落地时就观察界面。
const renderPanel = (): void => {
  render(<ResaleListedItemAdoptionPanel onClose={closeSpy} onAdopted={adoptedSpy} />);
};

// listedItemSelect 返回商品选择下拉元素；它同时是多项断言的唯一入口。
const listedItemSelect = (): HTMLSelectElement => screen.getByLabelText(RESALE_LISTED_ITEM_ADOPTION_SELECT_LABEL) as HTMLSelectElement;

// mountPanel 挂载面板并等待本地在售商品渲染进下拉；返回后选择与提交才可靠。
const mountPanel = async (): Promise<void> => {
  renderPanel();
  await waitFor(/* optionAssertion 等待占位选项与两件在售商品都渲染进下拉。 */ () => expect(listedItemSelect().options).toHaveLength(LISTED_OPTION_COUNT));
};

// selectListedItem 在下拉里选中指定账号与商品标识对应的那一行；选择本身不发起任何请求。
const selectListedItem = (cookieId: string, itemId: string): void => {
  fireEvent.change(listedItemSelect(), { target: { value: `${cookieId}::${itemId}` } });
};

// confirmShipmentGate 勾选发货门禁确认；页面绝不代为勾选，因此测试必须显式执行这一步。
const confirmShipmentGate = (): void => {
  fireEvent.click(screen.getByRole('checkbox'));
};

// submitAdoption 点击接入提交按钮；它是本面板唯一会发起接入请求的用户动作。
const submitAdoption = (): void => {
  fireEvent.click(screen.getByRole('button', { name: RESALE_LISTED_ITEM_ADOPTION_SUBMIT }));
};

// fillFloorPrice 填写冻结底价原文；输入本身不发起任何请求。
const fillFloorPrice = (price: string): void => {
  fireEvent.change(screen.getByLabelText(RESALE_LISTED_ITEM_ADOPTION_FLOOR_LABEL), { target: { value: price } });
};

describe('ResaleListedItemAdoptionPanel 老商品接入行为', /* 当前测试组验证发货门禁硬确认、本地校验、结论完整展示、409 固定文案与并发保护。 */ () => {
  beforeEach(/* 当前回调重置全部替身与回调计数，再装上默认的成功实现。 */ () => {
    vi.resetAllMocks();
    listedItemsMock.mockResolvedValue([singleSpecItem, multiSpecItem]);
    adoptMock.mockResolvedValue(adoptionResult);
  });

  afterEach(/* 当前回调卸载面板 DOM，避免上一条用例的节点影响下一条查询。 */ () => {
    cleanup();
  });

  test('发货门禁确认文案常驻展示且复选框初值未勾选', /* 当前回调验证确认文案不可折叠、页面绝不默认勾选。 */ async () => {
    await mountPanel();

    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_CONFIRM)).toBeTruthy();
    // 常驻说明只出现一次：提交前没有任何拒绝提示被追加。
    expect(screen.getAllByText(RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT)).toHaveLength(1);
    expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
    expect(adoptMock).not.toHaveBeenCalled();
    expect(adoptedSpy).not.toHaveBeenCalled();
  });

  test('未勾选发货确认时零请求并追加一条拒绝提示', /* 当前回调验证硬门禁在本地就拦下，不依赖服务端 409 充当唯一提醒。 */ async () => {
    await mountPanel();
    selectListedItem('cookie-1', 'item-9001');

    submitAdoption();

    // 常驻说明仍在，再叠加一条同文拒绝提示，证明本地已把拒绝原因交给使用者。
    await waitFor(/* hintAssertion 等待拒绝提示追加到常驻说明之外。 */ () => expect(screen.getAllByText(RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT)).toHaveLength(2));
    expect(adoptMock).not.toHaveBeenCalled();
    expect(adoptedSpy).not.toHaveBeenCalled();
  });

  test('未选择商品时本地拦下且零请求', /* 当前回调验证凭空接入不会发出必然被拒的请求。 */ async () => {
    await mountPanel();

    submitAdoption();

    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_SELECT_REQUIRED)).toBeTruthy();
    expect(adoptMock).not.toHaveBeenCalled();
  });

  test('人工底价为零或非法时本地拦下且零请求', /* 当前回调验证服务端 400 之前页面先拦下，避免发出必然被拒的请求。 */ async () => {
    await mountPanel();
    selectListedItem('cookie-1', 'item-9001');
    confirmShipmentGate();

    fillFloorPrice('0.00');
    submitAdoption();
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID)).toBeTruthy();

    fillFloorPrice('-1.00');
    submitAdoption();
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID)).toBeTruthy();

    expect(adoptMock).not.toHaveBeenCalled();
  });

  test('多规格条目保留在列表里但不可选', /* 当前回调验证页面只做提示性禁用，不得隐藏条目。 */ async () => {
    await mountPanel();

    // optionNodes 是下拉中的全部条目节点；按 DOM 顺序读取，避免可访问性查询过滤掉禁用条目。
    const optionNodes = Array.from(listedItemSelect().options);
    // multiSpecOption 是带多规格后缀的那一条；它必须存在且被禁用。
    const multiSpecOption = optionNodes.find(/* option 是下拉中的单个条目节点。 */ option => (option.textContent ?? '').includes(RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_OPTION_SUFFIX));
    expect(multiSpecOption).toBeDefined();
    expect(multiSpecOption?.disabled).toBe(true);
    expect(optionNodes).toHaveLength(LISTED_OPTION_COUNT);
  });

  test('底价留空时按成本公式推导并恰好提交一次', /* 当前回调验证留空不会在适配层被改写成 0.00。 */ async () => {
    await mountPanel();
    selectListedItem('cookie-1', 'item-9001');
    confirmShipmentGate();

    submitAdoption();

    await waitFor(/* submitAssertion 等待接入请求发出。 */ () => expect(adoptMock).toHaveBeenCalledTimes(1));
    // submittedDraft 是面板交给适配层的接入草稿；底价留空必须原样传空串，由服务端按成本公式推导。
    const submittedDraft = adoptMock.mock.calls[0][0];
    expect(submittedDraft.floorPrice).toBe('');
    expect(submittedDraft.confirmPhysicalShipment).toBe(true);
    expect(submittedDraft.cookieId).toBe('cookie-1');
    expect(submittedDraft.itemId).toBe('item-9001');
    // 标题与类目刻意留空：接入的唯一事实来源是本地 item_info，页面回填只会让使用者填的与服务端推导的无法区分。
    expect(submittedDraft.title).toBe('');
    expect(submittedDraft.category).toBe('');
  });

  test('接入成功后完整展示三个能力标记与全部声明', /* 当前回调验证知识同步不可用与下架后状态不自动变更这两条事实不被隐藏。 */ async () => {
    await mountPanel();
    selectListedItem('cookie-1', 'item-9001');
    confirmShipmentGate();

    submitAdoption();

    await waitFor(/* doneAssertion 等待结论区出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_DONE)).toBeTruthy());
    expect(adoptedSpy).toHaveBeenCalledTimes(1);
    // 面板必须保持打开：发货门禁变更与下架后状态不自动变更的提示只有被读到才算送达。
    expect(closeSpy).not.toHaveBeenCalled();
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_UNAVAILABLE)).toBeTruthy();
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION)).toBeTruthy();
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_CHANGED)).toBeTruthy();
    expect(screen.getByText(ADOPTION_NOTICE_AFTER_DELIST)).toBeTruthy();
    expect(screen.getByText(ADOPTION_NOTICE_NO_PLATFORM_CALL)).toBeTruthy();
  });

  test('接入被 409 拒绝时只展示固定文案且面板保持打开', /* 当前回调验证上游原始报错不会透给使用者。 */ async () => {
    // conflictFailure 是服务端对已接入、多规格、疑似虚拟类目或本地不存在统一返回的 409；message 刻意带上仓储细节以证明它不会外泄。
    const conflictFailure = new ApiError(409, { code: 'listed_item_adoption_conflict', message: 'SQLITE_CONSTRAINT: resale_purchase' });
    adoptMock.mockRejectedValueOnce(conflictFailure);
    await mountPanel();
    selectListedItem('cookie-1', 'item-9001');
    confirmShipmentGate();

    submitAdoption();

    await waitFor(/* conflictAssertion 等待固定文案出现。 */ () => expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_CONFLICT)).toBeTruthy());
    expect(screen.queryByText('SQLITE_CONSTRAINT: resale_purchase')).toBeNull();
    expect(screen.queryByText(RESALE_LISTED_ITEM_ADOPTION_DONE)).toBeNull();
    expect(adoptedSpy).not.toHaveBeenCalled();
    expect(closeSpy).not.toHaveBeenCalled();
  });

  test('接入在飞期间提交按钮被禁用且只发一次请求', /* 当前回调验证重复点击不会多建一张采购单。 */ async () => {
    // settleAdoption 是测试持有的接入响应完成回调；它让本次接入停在在飞窗口。
    let settleAdoption: (value: ResaleListedItemAdoptionResult) => void = () => undefined;
    // suspendedAdoption 是挂起中的接入响应；它的完成时机完全由测试控制。
    const suspendedAdoption = new Promise<ResaleListedItemAdoptionResult>(/* executor 把完成回调交给测试控制。 */ resolve => { settleAdoption = resolve; });
    adoptMock.mockReturnValueOnce(suspendedAdoption);
    await mountPanel();
    selectListedItem('cookie-1', 'item-9001');
    confirmShipmentGate();

    submitAdoption();

    await waitFor(/* inFlightAssertion 等待提交按钮切到进行中文案。 */ () => expect(screen.getByRole('button', { name: RESALE_LISTED_ITEM_ADOPTION_SUBMITTING })).toBeTruthy());
    // inFlightButton 是在飞期间的提交按钮；它必须已被禁用，因此重复点击不会多建一张采购单。
    const inFlightButton = screen.getByRole('button', { name: RESALE_LISTED_ITEM_ADOPTION_SUBMITTING }) as HTMLButtonElement;
    expect(inFlightButton.disabled).toBe(true);
    fireEvent.click(inFlightButton);
    expect(adoptMock).toHaveBeenCalledTimes(1);

    await act(/* settleAction 让在飞响应落地并把结论写入状态。 */ async () => {
      settleAdoption(adoptionResult);
      await suspendedAdoption;
    });
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_DONE)).toBeTruthy();
    expect(adoptMock).toHaveBeenCalledTimes(1);
  });

  test('在售商品读取失败时展示失败原因', /* 当前回调验证读取失败不会被伪装成空列表。 */ async () => {
    // settleListedItemsFailure 是测试持有的读取失败回调；它让本次读取停在未落地窗口。
    let settleListedItemsFailure: (reason: Error) => void = () => undefined;
    // failedRead 是挂起中的在售商品读取；失败时机由测试控制，否则空态会先于失败提示出现，断言可能假通过。
    const failedRead = new Promise<ResaleListedItem[]>(/* executor 把失败回调交给测试控制。 */ (_resolve, reject) => { settleListedItemsFailure = reject; });
    listedItemsMock.mockReturnValueOnce(failedRead);

    renderPanel();

    // 读取落地前界面必须停在读取中：失败提示不得在读取结算之前出现。
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_LOADING)).toBeTruthy();
    await act(/* failureScope 在 act 内让读取以失败落地。 */ async () => {
      settleListedItemsFailure(new Error('在售商品读取失败'));
      await failedRead.catch(/* swallow 吞掉本次读取的拒绝，避免测试进程出现未处理拒绝。 */ () => undefined);
    });

    // 失败提示必须出现；空态段落由面板按「已结束读取且列表为空」渲染，失败原因由错误段落承担，两者并存不互相掩盖。
    expect(screen.getByText('在售商品读取失败')).toBeTruthy();
    expect(adoptMock).not.toHaveBeenCalled();
  });

  test('在售商品读取被取消时不展示失败提示', /* 当前回调验证取消造成的失败不会弹给使用者。 */ async () => {
    // settleListedItemsRead 是测试持有的读取失败回调；它让本次读取停在未落地窗口。
    let settleListedItemsRead: (reason: Error) => void = () => undefined;
    // cancelledRead 是挂起中的在售商品读取；它的失败时机完全由测试控制，避免断言早于取消结算而假通过。
    const cancelledRead = new Promise<ResaleListedItem[]>(/* executor 把失败回调交给测试控制。 */ (_resolve, reject) => { settleListedItemsRead = reject; });
    listedItemsMock.mockReturnValueOnce(cancelledRead);

    renderPanel();

    // 读取落地前界面必须停在读取中：既不能提前出现空态，也不能提前出现失败提示。
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_LOADING)).toBeTruthy();
    await act(/* cancelScope 在 act 内让读取以取消失败落地。 */ async () => {
      settleListedItemsRead(new Error('请求已取消'));
      await cancelledRead.catch(/* swallow 吞掉本次读取的拒绝，避免测试进程出现未处理拒绝。 */ () => undefined);
    });

    // 取消属于用户主动或切换造成的失败，不得作为错误提示展示给使用者。
    expect(screen.queryByText('请求已取消')).toBeNull();
    expect(screen.getByText(RESALE_LISTED_ITEM_ADOPTION_EMPTY)).toBeTruthy();
    expect(listedItemsMock).toHaveBeenCalledTimes(1);
    expect(adoptMock).not.toHaveBeenCalled();
  });

  test('点击关闭按钮回调关闭面板且不发起任何请求', /* 当前回调验证关闭本身是纯界面动作。 */ async () => {
    await mountPanel();

    fireEvent.click(screen.getByRole('button', { name: RESALE_LISTED_ITEM_PANEL_CLOSE }));

    expect(closeSpy).toHaveBeenCalledTimes(1);
    expect(adoptMock).not.toHaveBeenCalled();
    expect(adoptedSpy).not.toHaveBeenCalled();
  });
});
