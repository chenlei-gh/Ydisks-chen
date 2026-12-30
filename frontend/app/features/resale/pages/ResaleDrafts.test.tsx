// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { LibraryImageIDPickerComponent } from '../../../../shared/ui/imageSource';
import type { ResaleLocationPickerComponent } from '../../../../shared/ui/resaleLocation';
import {
  createResaleDraft,
  deleteResaleDraft,
  delistResaleDraft,
  getLatestResaleInspection,
  listResaleAccountOptions,
  listResaleDrafts,
  listResalePurchases,
  listResaleRepriceEvents,
  publishResaleDraft,
  recommendDraftCategory,
  repriceResaleDraft,
  updateResaleDraft,
} from '../api';
import type {
  ResaleAccountOption,
  ResaleDraft,
  ResaleDraftCategory,
  ResaleDraftLocation,
  ResaleInspection,
  ResalePurchase,
  ResaleRepriceEvent,
  ResaleRepriceResult,
} from '../types';
import { formatUnixSeconds } from '../format';
import { fetchResaleDraftPricingSummaries } from '../reconcileApi';
import ResaleDrafts from './ResaleDrafts';

vi.mock('../reconcileApi', /* reconcileApiMockFactory 提供生效价汇总接口替身，使页面级测试只驱动本地请求而无需真实网络。 */ () => ({
  fetchResaleDraftPricingSummaries: vi.fn(),
}));

vi.mock('../api', /* resaleDraftsApiMockFactory 提供上架草稿页面所需的全部接口替身。 */ () => ({
  createResaleDraft: vi.fn(),
  deleteResaleDraft: vi.fn(),
  delistResaleDraft: vi.fn(),
  getLatestResaleInspection: vi.fn(),
  listResaleAccountOptions: vi.fn(),
  listResaleDrafts: vi.fn(),
  listResalePurchases: vi.fn(),
  listResaleRepriceEvents: vi.fn(),
  publishResaleDraft: vi.fn(),
  recommendDraftCategory: vi.fn(),
  repriceResaleDraft: vi.fn(),
  updateResaleDraft: vi.fn(),
}));

// draftsMock 是上架草稿列表读取请求的可控替身；首屏与每次变更成功后各读取一次。
const draftsMock = vi.mocked(listResaleDrafts);
// purchasesMock 是采购台账读取请求的可控替身；它与账号摘要并行发起，只读本地数据。
const purchasesMock = vi.mocked(listResalePurchases);
// accountsMock 是账号摘要读取请求的可控替身；页面永远拿不到凭证本身。
const accountsMock = vi.mocked(listResaleAccountOptions);
// gateMock 是最新验货结论读取请求的可控替身；只有切换采购单才会调用一次。
const gateMock = vi.mocked(getLatestResaleInspection);
// createMock 是生成上架草稿请求的可控替身。
const createMock = vi.mocked(createResaleDraft);
// updateMock 是保存上架草稿请求的可控替身；编辑端口没有写稿兜底。
const updateMock = vi.mocked(updateResaleDraft);
// removeMock 是删除上架草稿请求的可控替身。
const removeMock = vi.mocked(deleteResaleDraft);
// publishMock 是发布上架草稿请求的可控替身；一次点击最多对应一次平台发布请求。
const publishMock = vi.mocked(publishResaleDraft);
// delistMock 是下架已上架商品请求的可控替身；一次点击恰好对应一次平台下架请求。
const delistMock = vi.mocked(delistResaleDraft);
// recommendMock 是类目推荐平台请求的可控替身；只有用户明确点击才会调用一次。
const recommendMock = vi.mocked(recommendDraftCategory);
// repriceMock 是受控改价平台请求的可控替身；一次点击恰好对应一次平台改价请求，失败绝不自动重放。
const repriceMock = vi.mocked(repriceResaleDraft);
// repriceEventsMock 是改价审计列表读取的可控替身；该端点只读本地数据，不产生任何平台请求。
const repriceEventsMock = vi.mocked(listResaleRepriceEvents);
// pricingSummariesMock 是生效价汇总读取的可控替身；默认返回空列表以兼容无改价记录的既有用例。
const pricingSummariesMock = vi.mocked(fetchResaleDraftPricingSummaries);

// draftLocation 是草稿与发货地选择器共用的完整发货地；八个字段全部非空以通过发布门禁。
const draftLocation: ResaleDraftLocation = {
  area: '西湖区', city: '杭州市', divisionId: '330106', longitude: 120.13, latitude: 30.27,
  poiId: 'B0FFH0X1', poiName: '西溪大厦', province: '浙江省',
};

// pendingPurchase 是已通过验货、等待生成上架草稿的采购单；candidateId 为 0 表示手工建立。
const pendingPurchase: ResalePurchase = {
  id: 7, candidateId: 0, sourceItemId: 'src-7', sourceUrl: 'https://example.invalid/item/7', title: 'iPad Pro 11 256G',
  category: '平板电脑', conditionNote: '几乎全新', accessories: '原装充电器',
  buyPrice: '1200.00', buyShipping: '0.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '1999.00', floorPrice: '1450.00',
  status: 'inspected', listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

// otherPurchase 是第二条采购单，用于验证切换采购单时按新主键读取门禁。
const otherPurchase: ResalePurchase = { ...pendingPurchase, id: 8, sourceItemId: 'src-8', title: 'AirPods Pro 2', category: '耳机' };

// enabledAccount 是已启用且持有凭证的可选上架账号。
const enabledAccount: ResaleAccountOption = { id: 'cookie-a', nickname: '闲鱼小号', username: 'user-a', enabled: true, hasCookie: true };
// unusableAccount 是停用且没有凭证的账号；它不应进入可选上架列表。
const unusableAccount: ResaleAccountOption = { id: 'cookie-b', nickname: '', username: 'user-b', enabled: false, hasCookie: false };

// passInspection 是结论通过的验货记录，允许生成与发布上架草稿。
const passInspection: ResaleInspection = {
  id: 11, purchaseId: 7, result: 'pass', unboxed: false, accessories: '原装充电器', serialNo: 'SN-11',
  flawNote: '', imageIds: [1, 2], inspectedAt: 1, createdAt: 2,
};
// failInspection 是结论不通过的验货记录，禁止生成上架草稿。
const failInspection: ResaleInspection = {
  id: 12, purchaseId: 8, result: 'fail', unboxed: true, accessories: '', serialNo: '',
  flawNote: '屏幕有划痕', imageIds: [], inspectedAt: 1, createdAt: 3,
};

// incompleteDraft 是缺少类目三项、发货地与实拍图的可编辑草稿；发布门禁必须把它拦在平台请求之前；writeDegradedReason 为空串表示文案由 AI 生成。
const incompleteDraft: ResaleDraft = {
  id: 21, purchaseId: 7, listedCookieId: 'cookie-a', title: 'iPad Pro 11 256G 几乎全新', description: '原装充电器齐全',
  price: '1999.00', originalPrice: '0.00', quantity: 1, postageMode: 'free', postage: '0.00',
  location: null, catId: '', catName: '', channelCatId: '', tbCatId: '', imageIds: [],
  status: 'draft', publishedItemId: '', publishedItemUrl: '', writeDegradedReason: '', createdAt: 1, updatedAt: 2, delistedAtUnix: 0,
};

// readyDraft 是门禁项齐全、可以直接发布的上架草稿。
const readyDraft: ResaleDraft = {
  ...incompleteDraft, id: 22, title: 'AirPods Pro 2 全新未拆', description: '配件齐全',
  price: '899.00', originalPrice: '1299.00', postageMode: 'fixed', postage: '12.00',
  location: draftLocation, catId: 'cat-1', catName: '耳机', channelCatId: 'chan-1', tbCatId: 'tb-1', imageIds: [1, 2],
};

// publishedDraft 是已上架草稿；平台返回的商品标识与详情地址必须展示，不再提供编辑、发布与删除入口，只提供下架入口。
const publishedDraft: ResaleDraft = {
  ...readyDraft, id: 23, title: '已上架的 AirPods Pro 2', status: 'published',
  publishedItemId: 'item-9001', publishedItemUrl: 'https://example.invalid/item/9001',
};

// publishedDraftWithoutItemID 是平台未返回商品标识的已上架草稿；下架必须被拦在确认框之前，因为本地就能判定必然被拒。
const publishedDraftWithoutItemID: ResaleDraft = { ...publishedDraft, id: 26, title: '缺商品标识的已上架草稿', publishedItemId: '', publishedItemUrl: '' };

// delistedDraft 是平台已确认下架完成的草稿；它必须锁定、不提供任何操作入口，并展示下架时间。
const delistedDraft: ResaleDraft = { ...publishedDraft, id: 27, title: '已下架的 AirPods Pro 2', status: 'delisted', delistedAtUnix: 1700000400 };

// uncertainDraft 是远端结果不确定的草稿；它永久禁止自动重放，必须提示人工核对。
const uncertainDraft: ResaleDraft = { ...readyDraft, id: 24, title: '结果不确定的草稿', status: 'uncertain' };

// degradedDraft 是写稿降级的可编辑草稿；标题与描述来自确定性模板而不是 AI 写稿，发布前必须人工逐字审核。
const degradedDraft: ResaleDraft = { ...readyDraft, id: 25, title: '降级文案的 AirPods Pro 2', writeDegradedReason: 'AI 写稿不可用，已按验货事实生成模板文案' };

// secondPublishedDraft 是第二条已上架草稿，用于验证改价面板在两条草稿之间切换时不会同时展开两个面板。
const secondPublishedDraft: ResaleDraft = { ...publishedDraft, id: 28, purchaseId: 8, title: '另一件已上架的 AirPods Pro 2', publishedItemId: 'item-9002' };

// repriceFailure 构造一次带 HTTP 状态码的改价失败错误；页面按鸭子类型读 status 而不导入具体错误类，因此这里也不绑定实现。
const repriceFailure = (status: number, message: string): Error => Object.assign(new Error(message), { status });

// repriceResult 是一次成功受控降价的直接结论；改前价与生效价都是平台事实，页面不重算。
const repriceResult: ResaleRepriceResult = {
  draftId: 23, beforePrice: '899.00', appliedPrice: '799.00', floorPrice: '700.00', skipped: false,
  reason: '已向平台发出恰好一次改价请求并取得成功回执',
};

// skippedRepriceResult 是平台零请求的改价结论；两个价格都不是新平台事实，页面绝不能据此展示价格变动。
const skippedRepriceResult: ResaleRepriceResult = {
  draftId: 23, beforePrice: '0.00', appliedPrice: '0.00', floorPrice: '700.00', skipped: true,
  reason: '距上次平台改价不足最小间隔，未发起平台改价',
};

// appliedRepriceEvent 是已生效的改价审计行；平台零请求的行与它必须被使用者一眼区分。
const appliedRepriceEvent: ResaleRepriceEvent = {
  id: 301, purchaseId: 7, draftId: 23, cookieId: 'cookie-a', itemId: 'item-9001',
  beforePrice: '899.00', afterPrice: '799.00', floorPrice: '700.00', status: 'applied', platformContacted: true, source: 'manual',
  reason: '已向平台发出恰好一次改价请求并取得成功回执', createdAt: 1700000500,
};

// skippedRepriceEvent 是被本地闸门拦下的改价审计行；platformContacted 为 false 表示平台零请求，价格没有变动。
const skippedRepriceEvent: ResaleRepriceEvent = {
  id: 302, purchaseId: 7, draftId: 23, cookieId: 'cookie-a', itemId: 'item-9001',
  beforePrice: '0.00', afterPrice: '799.00', floorPrice: '700.00', status: 'skipped', platformContacted: false, source: 'manual',
  reason: '距上次改价不足 120 秒，本次尝试被本地频率闸门拦下', createdAt: 1700000600,
};

// gateRejectedRepriceEvent 是平台侧本地快照闸门拦下的改价审计行：已联系平台（读过快照）但平台零写请求，
// 标题文案不得出现「平台拒绝 · 已向平台发出改价请求」这种与原因行自相矛盾的组合。
const gateRejectedRepriceEvent: ResaleRepriceEvent = {
  id: 303, purchaseId: 8, draftId: 24, cookieId: 'cookie-a', itemId: 'item-9002',
  beforePrice: '999.99', afterPrice: '0.00', floorPrice: '700.00', status: 'rejected', platformContacted: true, source: 'manual',
  reason: '平台侧本地闸门拦下改价（平台零写请求，价格未变）：类目名命中虚拟或服务类关键词', createdAt: 1700000700,
};

// LibraryImageIDPickerStub 是注入草稿页的多选图片库选择器替身；未打开时不渲染，打开后提供回传固定主键的入口。
const LibraryImageIDPickerStub: LibraryImageIDPickerComponent = ({ open, onClose, onSelect }) => (
  open ? (
    <div>
      <button type="button" onClick={/* callback 向页面回传两张实拍图主键，覆盖正常张数。 */ () => onSelect([11, 12])}>回传两张实拍图</button>
      <button type="button" onClick={/* callback 向页面回传二十一张主键，用于触发张数上限拦截。 */ () => onSelect(Array.from({ length: 21 }, /* index 是超限主键序号，从 1 开始递增。 */ (_, index) => index + 1))}>回传二十一张实拍图</button>
      <button type="button" onClick={onClose}>关闭选图器</button>
    </div>
  ) : null
);

// ResaleLocationPickerStub 是注入草稿页的发货地选择器替身；确认时回传完整八字段发货地，关闭时不改动页面已持有的发货地。
const ResaleLocationPickerStub: ResaleLocationPickerComponent = ({ open, onClose, onConfirm }) => (
  open ? (
    <div>
      <button type="button" onClick={/* callback 向页面回传完整发货地，覆盖八字段写入。 */ () => onConfirm({ ...draftLocation })}>确认发货地</button>
      <button type="button" onClick={onClose}>关闭发货地选择器</button>
    </div>
  ) : null
);

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status"。
let alertSpy: ReturnType<typeof vi.spyOn>;
// confirmSpy 在页面仍调用原生确认框时直接抛错，让回归立刻失败；发布与删除确认已改为 role="alertdialog"。
let confirmSpy: ReturnType<typeof vi.spyOn>;

// openEditorForPurchase 选中指定采购单、等待门禁读取发起并打开生成草稿编辑器。
const openEditorForPurchase = async (purchaseId: number): Promise<void> => {
  fireEvent.change(screen.getByLabelText('采购单'), { target: { value: String(purchaseId) } });
  await waitFor(/* gateAssertion 等待该采购单的门禁读取发起。 */ () => expect(gateMock).toHaveBeenCalledWith(purchaseId, expect.anything()));
  fireEvent.click(screen.getByRole('button', { name: '生成上架草稿' }));
};

// dialogNoticeText 返回当前编辑器浮窗内的页内提示文本；提示必须渲染在浮窗内部，否则会被 fixed 遮罩盖住。
const dialogNoticeText = (): string => within(screen.getByRole('dialog')).getByRole('status').textContent ?? '';

// fillDraftBasics 填写上架账号、售价与类目三项，使草稿通过本地字段校验。
const fillDraftBasics = (): void => {
  fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
  fireEvent.change(screen.getByLabelText('售价（元）'), { target: { value: '1999.00' } });
  fireEvent.change(screen.getByLabelText('类目主键'), { target: { value: 'cat-1' } });
  fireEvent.change(screen.getByLabelText('类目名称'), { target: { value: '平板电脑' } });
  fireEvent.change(screen.getByLabelText('频道类目主键'), { target: { value: 'chan-1' } });
};

// clickDialogButton 在编辑器弹窗内点击指定文本的按钮，避免与页面其他区域的同名按钮混淆。
const clickDialogButton = (name: string): void => {
  fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name }));
};

describe('ResaleDrafts 页面组合行为', /* 当前测试组验证上架草稿页面的首屏读取、门禁读数、草稿校验、类目推荐、发布、删除与注入项。 */ () => {
  beforeEach(/* 当前回调重置接口替身、确认结果与浏览器提示拦截。 */ () => {
    draftsMock.mockResolvedValue([incompleteDraft]);
    purchasesMock.mockResolvedValue([pendingPurchase, otherPurchase]);
    accountsMock.mockResolvedValue([enabledAccount, unusableAccount]);
    gateMock.mockResolvedValue(passInspection);
    createMock.mockResolvedValue(incompleteDraft);
    updateMock.mockResolvedValue(incompleteDraft);
    removeMock.mockResolvedValue(undefined);
    publishMock.mockResolvedValue(publishedDraft);
    delistMock.mockResolvedValue(delistedDraft);
    recommendMock.mockResolvedValue({ catId: 'cat-9', catName: '平板电脑', channelCatId: 'chan-9', tbCatId: 'tb-9' });
    repriceMock.mockResolvedValue(repriceResult);
    repriceEventsMock.mockResolvedValue([]);
    pricingSummariesMock.mockResolvedValue([]);
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
    confirmSpy = vi.spyOn(window, 'confirm').mockImplementation(/* confirmStub 禁止页面使用原生确认框，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生确认框'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('首屏并行读取草稿列表、采购台账与账号摘要且不发起门禁与类目推荐请求', /* 当前回调验证页面挂载只读本地数据，平台请求必须由用户点击触发。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));
    await waitFor(/* optionsAssertion 等待采购台账与账号摘要并行读取完成。 */ () => {
      expect(purchasesMock).toHaveBeenCalledTimes(1);
      expect(accountsMock).toHaveBeenCalledTimes(1);
    });

    expect(screen.getByText('上架草稿')).toBeTruthy();
    expect(gateMock).not.toHaveBeenCalled();
    expect(recommendMock).not.toHaveBeenCalled();
    expect(screen.getByText('请先选择采购单，系统会读取该采购单的最新验货结论。')).toBeTruthy();
    // options 是采购单下拉中的可选项文本，按采购单标题展示。
    const options = screen.getAllByRole('option').map(/* option 是下拉中的单个可选项。 */ option => option.textContent);
    expect(options).toContain('iPad Pro 11 256G');
    expect(options).toContain('AirPods Pro 2');
  });

  test('未选择采购单时拦截生成草稿并提示用户', /* 当前回调验证凭空生成草稿在打开编辑器之前就被拦住。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '生成上架草稿' }));
    expect(screen.getByRole('status').textContent).toContain('请先选择要生成草稿的采购单');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(createMock).not.toHaveBeenCalled();
  });

  test('切换采购单按新主键读取一次门禁结论且清空选择后不再读取', /* 当前回调验证门禁读数只在选择变化时发生且使用最新主键。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* firstGateAssertion 等待第一次门禁读取发起。 */ () => expect(gateMock).toHaveBeenCalledTimes(1));
    expect(gateMock).toHaveBeenCalledWith(7, expect.anything());

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '8' } });
    await waitFor(/* secondGateAssertion 等待第二次门禁读取发起。 */ () => expect(gateMock).toHaveBeenCalledTimes(2));
    expect(gateMock).toHaveBeenLastCalledWith(8, expect.anything());

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '' } });
    await waitFor(/* clearedAssertion 等待门禁读数回到未选择文案。 */ () => expect(screen.getByText('请先选择采购单，系统会读取该采购单的最新验货结论。')).toBeTruthy());
    expect(gateMock).toHaveBeenCalledTimes(2);
  });

  test('门禁读数按未选择、读取中、无通过结论、通过与不通过给出不同文案', /* 当前回调验证 null 绝不被渲染成已通过，读取中也不提前下结论。 */ async () => {
    // resolveGate 控制本次门禁读取的完成时机，用于制造读取中状态。
    let resolveGate: (value: ResaleInspection | null) => void = () => undefined;
    // pendingGate 是挂起中的门禁读取，用于验证读取中文案。
    const pendingGate = new Promise<ResaleInspection | null>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveGate = resolve; });
    gateMock.mockReturnValueOnce(pendingGate);

    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    expect(screen.getByText('请先选择采购单，系统会读取该采购单的最新验货结论。')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* readingAssertion 等待读取中文案出现。 */ () => expect(screen.getByText('正在读取最新验货结论…')).toBeTruthy());
    expect(screen.queryByText('尚无可用通过结论：没有验货记录或采购单不存在，不能生成上架草稿。')).toBeNull();

    await waitFor(/* nullAssertion 等待无通过结论文案出现。 */ async () => {
      resolveGate(null);
      await pendingGate;
    });
    expect(screen.getByText('尚无可用通过结论：没有验货记录或采购单不存在，不能生成上架草稿。')).toBeTruthy();

    gateMock.mockResolvedValueOnce(passInspection);
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '8' } });
    await waitFor(/* passAssertion 等待通过文案出现。 */ () => expect(screen.getByText('最新验货结论：通过，可以生成上架草稿。')).toBeTruthy());

    gateMock.mockResolvedValueOnce(failInspection);
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* failAssertion 等待不通过文案出现。 */ () => expect(screen.getByText('最新验货结论：不通过，不能生成上架草稿。')).toBeTruthy());
  });

  test('切换采购单时晚到的旧门禁读数不会覆盖当前结论', /* 当前回调验证代次保护丢弃过期门禁响应。 */ async () => {
    // resolveFirst 控制第一次门禁读取的完成时机。
    let resolveFirst: (value: ResaleInspection | null) => void = () => undefined;
    // pendingFirst 是挂起中的第一次门禁读取，用于制造晚到响应。
    const pendingFirst = new Promise<ResaleInspection | null>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveFirst = resolve; });
    gateMock.mockReturnValueOnce(pendingFirst);
    gateMock.mockResolvedValueOnce(failInspection);

    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '8' } });
    await waitFor(/* latestAssertion 等待最新选择的结论渲染。 */ () => expect(screen.getByText('最新验货结论：不通过，不能生成上架草稿。')).toBeTruthy());

    await waitFor(/* staleAssertion 等待晚到的旧响应落地。 */ async () => {
      resolveFirst(passInspection);
      await pendingFirst;
    });
    expect(screen.queryByText('最新验货结论：通过，可以生成上架草稿。')).toBeNull();
    expect(screen.getByText('最新验货结论：不通过，不能生成上架草稿。')).toBeTruthy();
  });

  test('编辑器打开后清空采购单选择时仍拦截提交', /* 当前回调验证提交时会复核采购单，已打开的编辑器不会绕过选择。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('请先选择要生成草稿的采购单');
    expect(createMock).not.toHaveBeenCalled();
  });

  test('生成草稿时依次拦截上架账号、标题与描述超长以及售价与原价非法', /* 当前回调验证前半段校验顺序，且每一项都在发起请求前完成。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);

    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('请选择上架账号');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: 't'.repeat(256) } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('商品标题超过 255 字符上限，请删减后再提交');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: 'iPad Pro 11 256G' } });
    fireEvent.change(screen.getByLabelText('商品描述'), { target: { value: 'd'.repeat(5001) } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('商品描述超过 5000 字符上限，请删减后再提交');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('商品描述'), { target: { value: '' } });
    fireEvent.change(screen.getByLabelText('售价（元）'), { target: { value: '199.999' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('售价格式错误，请填写如 199.00 的金额');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('售价（元）'), { target: { value: '0' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('售价必须大于零');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('售价（元）'), { target: { value: '1999.00' } });
    fireEvent.change(screen.getByLabelText('原价（元，留空不展示）'), { target: { value: '.5' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('原价格式错误，请填写如 299.00 的金额或留空');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('原价（元，留空不展示）'), { target: { value: '-1' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('原价不能为负数');
    expect(createMock).not.toHaveBeenCalled();
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('生成草稿时依次拦截邮费、类目三项、标识超长与实拍图超限', /* 当前回调验证后半段校验顺序，邮费与标识问题优先于类目缺失与图片张数。 */ async () => {
    render(<ResaleDrafts libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('售价（元）'), { target: { value: '1999.00' } });
    fireEvent.change(screen.getByLabelText('邮费模式'), { target: { value: 'fixed' } });

    fireEvent.change(screen.getByLabelText('邮费金额（元）'), { target: { value: '12.345' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('邮费格式错误，请填写如 12.00 的金额');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('邮费金额（元）'), { target: { value: '0.00' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('固定邮费时邮费金额必须大于零');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('邮费金额（元）'), { target: { value: '12.00' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('类目三项（类目主键、类目名称、频道类目主键）必须齐全');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('类目主键'), { target: { value: 'c'.repeat(129) } });
    fireEvent.change(screen.getByLabelText('类目名称'), { target: { value: '平板电脑' } });
    fireEvent.change(screen.getByLabelText('频道类目主键'), { target: { value: 'chan-1' } });
    fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传二十一张实拍图' }));
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('账号与类目标识超过 128 字符上限，请删减后再提交');
    expect(createMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('类目主键'), { target: { value: 'cat-1' } });
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('实拍图超过 20 张上限，请删减后再提交');
    expect(createMock).not.toHaveBeenCalled();
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('生成成功后只提交一次、刷新一次列表并关闭编辑器', /* 当前回调验证提交载荷、唯一刷新与弹窗收起。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fillDraftBasics();
    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: 'iPad Pro 11 256G' } });
    fireEvent.change(screen.getByLabelText('商品描述'), { target: { value: '原装充电器齐全' } });
    fireEvent.change(screen.getByLabelText('原价（元，留空不展示）'), { target: { value: '2999.00' } });
    clickDialogButton('生成上架草稿');

    await waitFor(/* createAssertion 等待生成请求完成。 */ () => expect(createMock).toHaveBeenCalledTimes(1));
    expect(createMock).toHaveBeenCalledWith(7, expect.objectContaining({
      listedCookieId: 'cookie-a', title: 'iPad Pro 11 256G', description: '原装充电器齐全',
      price: '1999.00', originalPrice: '2999.00', quantity: 1, postageMode: 'free', postage: '0.00',
      location: null, catId: 'cat-1', catName: '平板电脑', channelCatId: 'chan-1', tbCatId: '', imageIds: [],
    }), expect.anything());
    await waitFor(/* refreshAssertion 等待生成后的唯一一次列表刷新。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));
    await waitFor(/* closedAssertion 等待编辑器关闭。 */ () => expect(screen.queryByRole('dialog')).toBeNull());
    expect(updateMock).not.toHaveBeenCalled();
  });

  test('编辑草稿必须显式提供非空标题且走覆盖保存端口', /* 当前回调验证编辑端口没有写稿兜底，标题为空必须在请求前被拦。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '编辑' }));
    expect(screen.getByText('编辑上架草稿')).toBeTruthy();
    expect((screen.getByLabelText('商品标题') as HTMLInputElement).value).toBe('AirPods Pro 2 全新未拆');

    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: '   ' } });
    clickDialogButton('保存上架草稿');
    expect(dialogNoticeText()).toContain('请填写商品标题');
    expect(updateMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: 'AirPods Pro 2 全新未拆 顺丰包邮' } });
    clickDialogButton('保存上架草稿');
    await waitFor(/* updateAssertion 等待覆盖保存请求完成。 */ () => expect(updateMock).toHaveBeenCalledTimes(1));
    expect(updateMock).toHaveBeenCalledWith(22, expect.objectContaining({
      listedCookieId: 'cookie-a', title: 'AirPods Pro 2 全新未拆 顺丰包邮', price: '899.00',
      postageMode: 'fixed', postage: '12.00', catId: 'cat-1', catName: '耳机', channelCatId: 'chan-1', tbCatId: 'tb-1',
      imageIds: [1, 2], location: draftLocation,
    }), expect.anything());
    expect(createMock).not.toHaveBeenCalled();
  });

  test('生成草稿失败时保留编辑器内容并提示原因', /* 当前回调验证服务端拒绝不会静默丢弃用户输入，也不会额外刷新列表。 */ async () => {
    createMock.mockRejectedValueOnce(new Error('最新验货结论不是通过'));
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fillDraftBasics();
    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: 'iPad Pro 11 256G' } });
    clickDialogButton('生成上架草稿');

    await waitFor(/* noticeAssertion 等待生成失败提示出现在浮窗内。 */ () => expect(dialogNoticeText()).toContain('生成上架草稿失败：最新验货结论不是通过'));
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toBeTruthy();
    expect((screen.getByLabelText('商品标题') as HTMLInputElement).value).toBe('iPad Pro 11 256G');
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('保存草稿失败时保留编辑器内容并提示原因', /* 当前回调验证已上架或不确定草稿被服务端拒绝时用户能看清原因。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    updateMock.mockRejectedValueOnce(new Error('草稿已锁定'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '编辑' }));
    clickDialogButton('保存上架草稿');

    await waitFor(/* noticeAssertion 等待保存失败提示出现在浮窗内。 */ () => expect(dialogNoticeText()).toContain('保存上架草稿失败：草稿已锁定'));
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toBeTruthy();
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('取消编辑器后丢弃输入且不发起任何草稿请求', /* 当前回调验证取消不会产生副作用且下次打开是空白草稿。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: '临时标题' } });
    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    clickDialogButton('取消');
    expect(screen.queryByRole('dialog')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '生成上架草稿' }));
    expect((screen.getByLabelText('商品标题') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('类目关键词') as HTMLInputElement).value).toBe('');
    expect(createMock).not.toHaveBeenCalled();
    expect(recommendMock).not.toHaveBeenCalled();
  });

  test('类目推荐必须由用户点击触发且账号与关键词缺失时在请求前被拦', /* 当前回调验证平台请求不会由输入或首屏自动触发。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);

    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    expect(recommendMock).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));
    expect(dialogNoticeText()).toContain('请先选择上架账号');
    expect(recommendMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));
    expect(dialogNoticeText()).toContain('请填写类目关键词');
    expect(recommendMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));
    await waitFor(/* recommendAssertion 等待类目推荐请求完成。 */ () => expect(recommendMock).toHaveBeenCalledTimes(1));
    expect(recommendMock).toHaveBeenCalledWith('cookie-a', 'iPad Pro 11', expect.anything());
  });

  test('类目推荐返回空结果时不写入任何类目值并提示手动填写', /* 当前回调验证不可信类目绝不会污染草稿。 */ async () => {
    recommendMock.mockResolvedValueOnce(null);
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));

    await waitFor(/* hintAssertion 等待空结果提示出现。 */ () => expect(screen.getByText('未获取到可用类目，类目三项保持不变，请手动填写后再提交。')).toBeTruthy());
    expect((screen.getByLabelText('类目主键') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('类目名称') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('频道类目主键') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('淘宝类目主键（可选）') as HTMLInputElement).value).toBe('');
  });

  test('类目推荐成功时写入四项类目并提示提交前核对', /* 当前回调验证平台给出的类目按原值写入草稿。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));

    await waitFor(/* hintAssertion 等待推荐结论提示出现。 */ () => expect(screen.getByText('已按平台推荐写入类目，提交前请核对。')).toBeTruthy());
    expect((screen.getByLabelText('类目主键') as HTMLInputElement).value).toBe('cat-9');
    expect((screen.getByLabelText('类目名称') as HTMLInputElement).value).toBe('平板电脑');
    expect((screen.getByLabelText('频道类目主键') as HTMLInputElement).value).toBe('chan-9');
    expect((screen.getByLabelText('淘宝类目主键（可选）') as HTMLInputElement).value).toBe('tb-9');
  });

  test('类目推荐缺少频道类目主键时提示手动补全并阻断提交', /* 当前回调验证缺失的必填类目不会被静默提交给平台。 */ async () => {
    recommendMock.mockResolvedValueOnce({ catId: 'cat-9', catName: '平板电脑', channelCatId: '', tbCatId: '' });
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('售价（元）'), { target: { value: '1999.00' } });
    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));

    await waitFor(/* hintAssertion 等待缺频道类目提示出现。 */ () => expect(screen.getByText('平台未给出频道类目主键，请手动补全后再提交。')).toBeTruthy());
    expect((screen.getByLabelText('频道类目主键') as HTMLInputElement).value).toBe('');
    clickDialogButton('生成上架草稿');
    expect(dialogNoticeText()).toContain('类目三项（类目主键、类目名称、频道类目主键）必须齐全');
    expect(createMock).not.toHaveBeenCalled();
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('类目推荐在飞期间按钮禁用且只发出一次平台请求', /* 当前回调验证平台频率约束由界面禁用与在飞守卫共同保证。 */ async () => {
    // resolveRecommend 控制本次类目推荐的完成时机。
    let resolveRecommend: (value: ResaleDraftCategory | null) => void = () => undefined;
    // pendingRecommend 是挂起中的类目推荐请求，用于制造在飞窗口。
    const pendingRecommend = new Promise<ResaleDraftCategory | null>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveRecommend = resolve; });
    recommendMock.mockReturnValueOnce(pendingRecommend);

    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    fireEvent.change(screen.getByLabelText('上架账号'), { target: { value: 'cookie-a' } });
    fireEvent.change(screen.getByLabelText('类目关键词'), { target: { value: 'iPad Pro 11' } });
    fireEvent.click(screen.getByRole('button', { name: '获取类目推荐' }));

    await waitFor(/* disabledAssertion 等待推荐按钮进入禁用状态。 */ () => expect((screen.getByRole('button', { name: '正在获取类目…' }) as HTMLButtonElement).disabled).toBe(true));
    fireEvent.click(screen.getByRole('button', { name: '正在获取类目…' }));
    expect(recommendMock).toHaveBeenCalledTimes(1);

    await waitFor(/* settledAssertion 等待本次推荐落地。 */ async () => {
      resolveRecommend({ catId: 'cat-9', catName: '平板电脑', channelCatId: 'chan-9', tbCatId: 'tb-9' });
      await pendingRecommend;
    });
    await waitFor(/* hintAssertion 等待推荐结论提示出现。 */ () => expect(screen.getByText('已按平台推荐写入类目，提交前请核对。')).toBeTruthy());
    expect(recommendMock).toHaveBeenCalledTimes(1);
  });

  test('发布缺少类目三项、发货地或实拍图时在确认框与平台请求之前被拦', /* 当前回调验证必然被拒的发布不会打开确认框也不会发出请求。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('发布前还缺：类目三项、发货地、实拍图')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '发布上架' }));
    expect(screen.getByRole('status').textContent).toContain('发布前还缺：类目三项、发货地、实拍图');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(confirmSpy).not.toHaveBeenCalled();
    expect(publishMock).not.toHaveBeenCalled();
  });

  test('发布确认被取消时不发起发布请求', /* 当前回调验证发布会永久锁定草稿，因此必须得到显式确认。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '发布上架' }));
    // confirmDialog 是发布二次确认框；确认前不得发起任何平台发布请求。
    const confirmDialog = screen.getByRole('alertdialog');
    expect(confirmDialog.textContent).toContain('确定发布这条上架草稿吗？发布后草稿锁定，不能再编辑或删除。');
    expect(publishMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(publishMock).not.toHaveBeenCalled();
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  test('发布成功后只发起一次发布请求并刷新一次列表', /* 当前回调验证一次点击最多对应一次平台发布请求。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '发布上架' }));
    fireEvent.click(screen.getByRole('button', { name: '确认发布上架草稿' }));
    await waitFor(/* publishAssertion 等待发布请求完成。 */ () => expect(publishMock).toHaveBeenCalledTimes(1));
    expect(publishMock).toHaveBeenCalledWith(22, expect.anything());
    await waitFor(/* refreshAssertion 等待发布后的唯一一次列表刷新。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));
    // successNotice 是发布成功后的页内提示；确认框已关闭，提示必须回到页面顶部。
    expect(screen.getByRole('status').textContent).toContain('已发布上架草稿');
  });

  test('发布失败时提示原因且不重复发起发布请求', /* 当前回调验证平台拒绝不会导致自动重放。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    publishMock.mockRejectedValueOnce(new Error('平台返回风控校验'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '发布上架' }));
    fireEvent.click(screen.getByRole('button', { name: '确认发布上架草稿' }));
    await waitFor(/* noticeAssertion 等待发布失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('发布上架草稿失败：平台返回风控校验'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(publishMock).toHaveBeenCalledTimes(1);
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('删除确认被取消时不发起删除请求', /* 当前回调验证删除不可恢复，因此必须得到显式确认。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    // confirmDialog 是删除二次确认框；确认前不得发起任何删除请求。
    const confirmDialog = screen.getByRole('alertdialog');
    expect(confirmDialog.textContent).toContain('确定删除这条上架草稿吗？删除后无法恢复。');
    expect(removeMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(removeMock).not.toHaveBeenCalled();
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  test('删除成功后只发起一次删除请求并刷新一次列表', /* 当前回调验证删除按草稿主键发起且只刷新一次。 */ async () => {
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    fireEvent.click(screen.getByRole('button', { name: '确认删除上架草稿' }));
    await waitFor(/* removeAssertion 等待删除请求完成。 */ () => expect(removeMock).toHaveBeenCalledTimes(1));
    expect(removeMock).toHaveBeenCalledWith(21, expect.anything());
    await waitFor(/* refreshAssertion 等待删除后的唯一一次列表刷新。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));
    // successNotice 是删除成功后的页内提示；确认框已关闭，提示必须回到页面顶部。
    expect(screen.getByRole('status').textContent).toContain('已删除上架草稿');
  });

  test('删除失败时提示原因且不额外刷新列表', /* 当前回调验证已上架草稿被服务端拒绝时用户能看清原因。 */ async () => {
    removeMock.mockRejectedValueOnce(new Error('草稿已锁定'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    fireEvent.click(screen.getByRole('button', { name: '确认删除上架草稿' }));
    await waitFor(/* noticeAssertion 等待删除失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('删除上架草稿失败：草稿已锁定'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(removeMock).toHaveBeenCalledTimes(1);
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('写稿降级原因为空时不展示人工审核提示', /* 当前回调验证正常 AI 写稿的草稿不会被误报为降级。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    expect(screen.queryByText(/文案非 AI 生成，需人工审核后才能发布：/u)).toBeNull();
  });

  test('写稿降级原因非空时在卡片上展示人工审核提示', /* 当前回调验证降级草稿发布前必须人工逐字审核，提示不能省略。 */ async () => {
    draftsMock.mockResolvedValue([degradedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('文案非 AI 生成，需人工审核后才能发布：AI 写稿不可用，已按验货事实生成模板文案')).toBeTruthy();
  });

  test('编辑降级草稿时浮窗内仍展示人工审核提示', /* 当前回调验证编辑端口不会因为保存而静默丢掉降级事实。 */ async () => {
    draftsMock.mockResolvedValue([degradedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '编辑' }));
    expect(within(screen.getByRole('dialog')).getByText('文案非 AI 生成，需人工审核后才能发布：AI 写稿不可用，已按验货事实生成模板文案')).toBeTruthy();

    fireEvent.change(screen.getByLabelText('商品标题'), { target: { value: '降级文案的 AirPods Pro 2 顺丰包邮' } });
    clickDialogButton('保存上架草稿');
    await waitFor(/* updateAssertion 等待覆盖保存请求完成。 */ () => expect(updateMock).toHaveBeenCalledTimes(1));
    await waitFor(/* closedAssertion 等待编辑器关闭。 */ () => expect(screen.queryByRole('dialog')).toBeNull());
    // degradedAfterSave 是保存后列表刷新带回的降级事实；服务端 UpdateDraft 继承降级原因，因此卡片提示不能消失。
    const degradedAfterSave = screen.getByText('文案非 AI 生成，需人工审核后才能发布：AI 写稿不可用，已按验货事实生成模板文案');
    expect(degradedAfterSave).toBeTruthy();
  });

  test('草稿卡片按四种状态渲染发布结果与不可重放提示且只有可编辑与已上架草稿提供操作按钮', /* 当前回调验证已下架与结果不确定的草稿不提供任何操作入口，已上架草稿只提供下架入口。 */ async () => {
    draftsMock.mockResolvedValue([incompleteDraft, readyDraft, publishedDraft, delistedDraft, uncertainDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('iPad Pro 11 256G 几乎全新')).toBeTruthy();
    expect(screen.getByText('AirPods Pro 2 全新未拆')).toBeTruthy();
    expect(screen.getByText('已上架的 AirPods Pro 2')).toBeTruthy();
    // 默认隐藏已下架草稿：归档开关未勾选时已下架卡片及其状态徽标不渲染。
    const delistedVisibility = screen.getByLabelText('显示已下架草稿') as HTMLInputElement;
    expect(delistedVisibility.checked).toBe(false);
    expect(screen.queryByText('已下架的 AirPods Pro 2')).toBeNull();
    expect(screen.getByText('结果不确定的草稿')).toBeTruthy();
    expect(screen.getAllByText('草稿')).toHaveLength(2);
    expect(screen.getAllByText('已上架')).toHaveLength(1);
    expect(screen.queryByText('已下架')).toBeNull();
    expect(screen.getAllByText('结果不确定')).toHaveLength(1);
    expect(screen.getByText('已上架商品：item-9001 · https://example.invalid/item/9001')).toBeTruthy();
    expect(screen.getByText('远端结果不确定，禁止自动重放，必须人工核对后再处理。')).toBeTruthy();
    expect(screen.getByText('发布前还缺：类目三项、发货地、实拍图')).toBeTruthy();

    expect(screen.getAllByRole('button', { name: '编辑' })).toHaveLength(2);
    expect(screen.getAllByRole('button', { name: '发布上架' })).toHaveLength(2);
    expect(screen.getAllByRole('button', { name: '删除' })).toHaveLength(2);
    expect(screen.getAllByRole('button', { name: '下架' })).toHaveLength(1);

    expect(screen.getAllByText('售价')).toHaveLength(4);
    expect(screen.getAllByText('原价')).toHaveLength(4);
    expect(screen.getAllByText('邮费')).toHaveLength(4);
    expect(screen.getAllByText('库存')).toHaveLength(4);
    expect(screen.getAllByText('发货地')).toHaveLength(4);
    expect(screen.getAllByText('类目')).toHaveLength(4);
    expect(screen.getAllByText('实拍图')).toHaveLength(4);
    expect(screen.getAllByText('频道类目')).toHaveLength(4);
    expect(screen.getByText('¥1999.00')).toBeTruthy();
    expect(screen.getByText('不展示原价')).toBeTruthy();
    expect(screen.getAllByText('¥1299.00')).toHaveLength(3);
    expect(screen.getByText('包邮')).toBeTruthy();
    expect(screen.getAllByText('固定邮费 ¥12.00')).toHaveLength(3);
    expect(screen.getByText('尚未选择发货地')).toBeTruthy();
    expect(screen.getAllByText('浙江省 杭州市 西湖区 西溪大厦')).toHaveLength(3);
    expect(screen.getByText('未填类目')).toBeTruthy();
    expect(screen.getByText('未填')).toBeTruthy();
    expect(screen.getByText('尚无实拍图')).toBeTruthy();
    expect(screen.getAllByText('2 张实拍图')).toHaveLength(3);
    expect(screen.getAllByText('采购单 #7 · 上架账号 cookie-a')).toHaveLength(4);

    // 勾选「显示已下架草稿」后已下架卡片恢复可见，仍保持锁定且无任何操作按钮。
    fireEvent.click(delistedVisibility);
    expect(delistedVisibility.checked).toBe(true);
    expect(screen.getByText('已下架的 AirPods Pro 2')).toBeTruthy();
    expect(screen.getByText('已下架')).toBeTruthy();
    expect(screen.getByText(`已下架：${formatUnixSeconds(1700000400)}；草稿已锁定，对应采购单已转为已放弃。`)).toBeTruthy();
    expect(screen.getAllByText('售价')).toHaveLength(5);
    expect(screen.getAllByText('采购单 #7 · 上架账号 cookie-a')).toHaveLength(5);
    expect(screen.getAllByRole('button', { name: '编辑' })).toHaveLength(2);
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('下架确认被取消时不发起下架请求', /* 当前回调验证下架会真实改变平台在售状态，因此必须得到显式确认。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '下架' }));
    // confirmDialog 是下架二次确认框；确认前不得发起任何平台下架请求。
    const confirmDialog = screen.getByRole('alertdialog');
    expect(confirmDialog.textContent).toContain('确定下架这件已上架商品吗？');
    expect(confirmDialog.textContent).toContain('对应采购单转为已放弃且不再计入压货提醒');
    expect(delistMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(delistMock).not.toHaveBeenCalled();
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  test('下架成功后只发起一次下架请求并刷新一次列表', /* 当前回调验证一次点击恰好对应一次平台下架请求。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '下架' }));
    fireEvent.click(screen.getByRole('button', { name: '确认下架该商品' }));
    await waitFor(/* delistAssertion 等待下架请求完成。 */ () => expect(delistMock).toHaveBeenCalledTimes(1));
    expect(delistMock).toHaveBeenCalledWith(23, expect.anything());
    await waitFor(/* refreshAssertion 等待下架后的唯一一次列表刷新。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));
    // successNotice 是下架成功后的页内提示；确认框已关闭，提示必须回到页面顶部。
    expect(screen.getByRole('status').textContent).toContain('已下架该平台商品');
  });

  test('下架成功后同一草稿的改价面板与待确认改价一起关闭', /* 当前回调验证商品已不在售时不再留改价入口，否则使用者会对已下架商品再发一次真实改价请求。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    expect(screen.getByLabelText('目标价（元）')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    // 改价确认框开着时下架：确认框若不清掉，确认后会对已下架商品发起真实改价。
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    expect(screen.getByRole('alertdialog')).toBeTruthy();

    // 下架与改价确认框共用同一个 alertdialog role；直接点确认下架（改价确认框已被本次下架接管之前的下架确认框取代）。
    fireEvent.click(screen.getByRole('button', { name: '下架' }));
    fireEvent.click(screen.getByRole('button', { name: '确认下架该商品' }));
    await waitFor(/* delistAssertion 等待下架请求完成。 */ () => expect(delistMock).toHaveBeenCalledTimes(1));
    await waitFor(/* refreshAssertion 等待下架后的列表刷新。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));

    // 列表刷新仍返回已上架草稿，因此面板消失只能来自下架成功后的主动关闭，而不是渲染守卫按状态隐藏。
    expect(screen.getByRole('button', { name: '下架' })).toBeTruthy();
    await waitFor(/* panelAssertion 等待改价面板关闭。 */ () => expect(screen.queryByLabelText('目标价（元）')).toBeNull());
    expect(screen.queryByLabelText('改价 已上架的 AirPods Pro 2')).toBeNull();
    // 待确认改价也必须清掉：残留的确认框确认后会对已下架商品发起真实改价。
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('下架失败时同一草稿的改价面板保持且输入不丢失', /* 当前回调验证结果不确定时不得替使用者丢弃已填的目标价。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    delistMock.mockRejectedValueOnce(new Error('下架结果不确定，需人工核对'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '下架' }));
    fireEvent.click(screen.getByRole('button', { name: '确认下架该商品' }));

    await waitFor(/* noticeAssertion 等待下架失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('下架失败：下架结果不确定，需人工核对'));
    expect((screen.getByLabelText('目标价（元）') as HTMLInputElement).value).toBe('799.00');
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('下架失败时提示原因且不重复发起下架请求', /* 当前回调验证结果不确定时不得自动重放。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    delistMock.mockRejectedValueOnce(new Error('下架结果不确定，需人工核对'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '下架' }));
    fireEvent.click(screen.getByRole('button', { name: '确认下架该商品' }));
    await waitFor(/* noticeAssertion 等待下架失败提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('下架失败：下架结果不确定，需人工核对'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(delistMock).toHaveBeenCalledTimes(1);
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('平台未返回商品标识时下架在确认框与平台请求之前被拦', /* 当前回调验证本地就能判定必然被拒的请求不得走到平台。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraftWithoutItemID]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '下架' }));
    expect(screen.getByRole('status').textContent).toContain('平台未返回商品标识，无法下架');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(confirmSpy).not.toHaveBeenCalled();
    expect(delistMock).not.toHaveBeenCalled();
  });

  test('草稿卡片并列展示当前平台生效价与改价次数，无改价记录的草稿不显示额外行', /* 当前回调验证生效价为元字符串直接展示，未确认改价次数如实呈现且不污染无改价草稿。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft, publishedDraft]);
    pricingSummariesMock.mockResolvedValue([
      { draftId: publishedDraft.id, originalPrice: '899.00', effectivePrice: '799.00', repriceCount: 3, uncertainCount: 1 },
    ]);
    render(<ResaleDrafts />);
    await waitFor(/* summaryAssertion 等待生效价汇总加载并渲染到已上架草稿卡片。 */ () => {
      expect(screen.getByText('当前平台生效价：¥799.00 · 已生效改价 3 次（含 1 次未确认改价）')).toBeTruthy();
    });
    expect(screen.getByText('AirPods Pro 2 全新未拆')).toBeTruthy();
    // visibleCards 是当前渲染的草稿卡片元素；只有有改价汇总的那张才应包含生效价行。
    const visibleCards = screen.getAllByText('售价').map(/* cardLabel 是单张卡片中的售价标签节点。 */ label => label.closest('article'));
    expect(visibleCards).toHaveLength(2);
    expect(visibleCards[0]?.textContent).not.toContain('当前平台生效价：');
    expect(visibleCards[1]?.textContent).toContain('当前平台生效价：¥799.00');
    expect(screen.queryByText('当前平台生效价：¥799.00.00')).toBeNull();
  });

  test('生效价汇总读取失败只显示轻量提示且草稿编辑按钮仍可用', /* 当前回调验证汇总降级不阻断草稿主流程。 */ async () => {
    pricingSummariesMock.mockRejectedValue(new Error('汇总查询超时'));
    render(<ResaleDrafts />);
    await waitFor(/* degradeNotice 等待汇总失败轻量提示出现。 */ () => {
      expect(screen.getByText('当前平台生效价汇总暂时加载失败：汇总查询超时')).toBeTruthy();
    });
    expect(screen.queryByRole('alert')).toBeNull();
    // editButton 是可编辑草稿卡片上的编辑按钮；点击后应正常打开编辑器。
    const editButton = screen.getAllByRole('button', { name: '编辑' })[0] as HTMLButtonElement;
    expect(editButton.disabled).toBe(false);
    fireEvent.click(editButton);
    await waitFor(/* dialogAssertion 等待编辑弹窗打开。 */ () => expect(screen.getByRole('dialog')).toBeTruthy());
  });

  test('列表只有已下架草稿时默认隐藏并提示可勾选查看，勾选后恢复显示', /* 当前回调验证全部被过滤时不会误显「还没有草稿」。 */ async () => {
    draftsMock.mockResolvedValue([delistedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* hiddenEmpty 等待已隐藏空态提示出现。 */ () => {
      expect(screen.getByText('当前可见列表为空，已下架草稿已被隐藏；可勾选上方「显示已下架草稿」查看。')).toBeTruthy();
    });
    expect(screen.queryByText('还没有上架草稿，先选一条已通过验货的采购单生成一条吧。')).toBeNull();
    fireEvent.click(screen.getByLabelText('显示已下架草稿'));
    expect(screen.getByText('已下架的 AirPods Pro 2')).toBeTruthy();
  });

  test('没有上架草稿时展示空态而不是加载失败', /* 当前回调验证空列表不会被当成错误。 */ async () => {
    draftsMock.mockResolvedValue([]);
    render(<ResaleDrafts />);

    await waitFor(/* emptyAssertion 等待空态占位出现。 */ () => expect(screen.getByText('还没有上架草稿，先选一条已通过验货的采购单生成一条吧。')).toBeTruthy());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('草稿列表读取失败时展示错误横幅而不是静默空白', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    draftsMock.mockRejectedValueOnce(new Error('草稿列表读取失败'));
    render(<ResaleDrafts />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('草稿列表读取失败'));
  });

  test('注入选图器与发货地选择器后写回实拍图主键与完整发货地并随草稿提交', /* 当前回调验证两个注入项只回传业务数据，页面不拼装发货地字段。 */ async () => {
    draftsMock.mockResolvedValue([]);
    render(<ResaleDrafts libraryImageIDPicker={LibraryImageIDPickerStub} resaleLocationPicker={ResaleLocationPickerStub} />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);
    expect(screen.getByText('尚未选择发货地')).toBeTruthy();
    expect(screen.getByText('尚无实拍图')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传两张实拍图' }));
    expect(screen.getByText('2 张实拍图')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '选择发货地' }));
    fireEvent.click(screen.getByRole('button', { name: '确认发货地' }));
    expect(screen.getByText('浙江省 杭州市 西湖区 西溪大厦')).toBeTruthy();

    fillDraftBasics();
    clickDialogButton('生成上架草稿');
    await waitFor(/* createAssertion 等待生成请求完成。 */ () => expect(createMock).toHaveBeenCalledTimes(1));
    expect(createMock).toHaveBeenCalledWith(7, expect.objectContaining({ imageIds: [11, 12], location: draftLocation }), expect.anything());
  });

  test('未注入选图器与发货地选择器时不显示两个入口但仍给出可操作提示', /* 当前回调验证页面在缺少注入项时不会渲染无法工作的按钮。 */ async () => {
    draftsMock.mockResolvedValue([]);
    render(<ResaleDrafts />);
    await waitFor(/* optionsAssertion 等待可选数据首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    await openEditorForPurchase(7);

    expect(screen.queryByRole('button', { name: '选择实拍图' })).toBeNull();
    expect(screen.queryByRole('button', { name: '选择发货地' })).toBeNull();
    expect(screen.getByText('尚未选择发货地')).toBeTruthy();
    expect(screen.getByText('尚无实拍图')).toBeTruthy();
    expect(screen.getByText('第一张为主图，单次最多 20 张；只接受自己图片库里的实拍图。')).toBeTruthy();
    expect(screen.getByText('转卖是单件生意，库存固定为 1，不支持修改。')).toBeTruthy();
  });

  test('没有可用上架账号时给出提示且不可用账号不进入可选列表', /* 当前回调验证没有凭证或已停用的账号不会被当成可上架账号。 */ async () => {
    accountsMock.mockResolvedValue([unusableAccount]);
    render(<ResaleDrafts />);
    await waitFor(/* accountsAssertion 等待账号摘要读取完成。 */ () => expect(accountsMock).toHaveBeenCalledTimes(1));
    await waitFor(/* hintAssertion 等待无可用账号提示出现。 */ () => expect(screen.getByText('没有可用于上架的账号：账号需要已启用并持有可用凭证。')).toBeTruthy());

    await openEditorForPurchase(7);
    // accountOptions 是上架账号下拉中的可选项文本；不可用账号必须被过滤掉。
    const accountOptions = within(screen.getByRole('dialog')).getAllByRole('option').map(/* option 是下拉中的单个可选项。 */ option => option.textContent);
    expect(accountOptions).toContain('请选择上架账号');
    expect(accountOptions).not.toContain('user-b');
  });

  test('首屏不读取改价审计且不渲染任何改价面板与审计区块', /* 当前回调验证审计只在用户查看或改价尝试后才有意义，首屏不得多发一次读取。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    expect(repriceEventsMock).not.toHaveBeenCalled();
    expect(repriceMock).not.toHaveBeenCalled();
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
    expect(screen.queryByText('改价审计')).toBeNull();
    expect(screen.getByRole('button', { name: '查看改价审计' })).toBeTruthy();
  });

  test('可编辑草稿不提供改价入口而已上架草稿同时提供下架与改价', /* 当前回调验证改价只对平台在售商品开放，草稿阶段的发布价由编辑器承载。 */ async () => {
    draftsMock.mockResolvedValue([incompleteDraft, publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    expect(screen.getAllByRole('button', { name: '改价' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: '下架' })).toHaveLength(1);
  });

  test('展开改价面板时展示参考发布价与方向说明且不修改草稿', /* 当前回调验证面板只提示方向约束，方向是否成立由服务端按平台当前价核对。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    expect(screen.getByLabelText('改价 已上架的 AirPods Pro 2')).toBeTruthy();
    expect(screen.getByText('受控改价：草稿发布价 ¥899.00 只作参考，改价不会修改草稿')).toBeTruthy();
    expect(screen.getByText('目标价必须低于平台当前售价，本批只做降价；页面读不到平台当前价，最终是否成立由服务端核对。')).toBeTruthy();
    expect((screen.getByLabelText('目标价（元）') as HTMLInputElement).value).toBe('');
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('平台未返回商品标识时改价在面板与平台请求之前被拦', /* 当前回调验证本地就能判定必然被拒的请求不得走到平台。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraftWithoutItemID]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    expect(screen.getByRole('status').textContent).toContain('平台未返回商品标识，无法改价');
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('目标价留空、格式非法或不大于零时在确认框之前被拦且不发起请求', /* 当前回调验证空串必须单独判非法：金额解析把空串当零分，不能当成合法目标价。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    expect(screen.getByRole('status').textContent).toContain('请填写目标价');
    expect(screen.queryByRole('alertdialog')).toBeNull();

    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: 'abc' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    expect(screen.getByRole('status').textContent).toContain('目标价格式错误，请填写如 199.00 的金额');
    expect(screen.queryByRole('alertdialog')).toBeNull();

    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '0' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    expect(screen.getByRole('status').textContent).toContain('目标价必须大于零');
    expect(screen.queryByRole('alertdialog')).toBeNull();

    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '-5' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    expect(screen.getByRole('status').textContent).toContain('目标价必须大于零');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('未二次确认时不发起改价请求且放弃确认后面板保持不变', /* 当前回调验证改价会真实改变线上售价，因此必须得到显式确认。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));

    // confirmDialog 是改价二次确认框；确认前不得发起任何平台改价请求。
    const confirmDialog = screen.getByRole('alertdialog');
    expect(confirmDialog.textContent).toContain('本次会向平台发起恰好一次真实改价请求');
    expect(confirmDialog.textContent).toContain('结果不确定时不会自动重放，必须人工核对');
    expect(repriceMock).not.toHaveBeenCalled();

    fireEvent.click(within(confirmDialog).getByRole('button', { name: '取消改价' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
    expect((screen.getByLabelText('目标价（元）') as HTMLInputElement).value).toBe('799.00');
    expect(confirmSpy).not.toHaveBeenCalled();
  });

  test('改价成功后关闭面板、展开审计且不刷新草稿列表', /* 当前回调验证改价不改草稿（发布时已锁定），因此刷新草稿列表只会多一次无意义请求。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));

    await waitFor(/* repriceAssertion 等待改价请求完成。 */ () => expect(repriceMock).toHaveBeenCalledTimes(1));
    expect(repriceMock).toHaveBeenCalledWith(23, '799.00', true, expect.anything());
    await waitFor(/* noticeAssertion 等待成功提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价已生效：平台售价由 ¥899.00 降至 ¥799.00'));
    expect(screen.getByRole('status').textContent).toContain('已向平台发出恰好一次改价请求并取得成功回执');
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    await waitFor(/* auditAssertion 等待改价后的审计刷新。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));
    expect(draftsMock).toHaveBeenCalledTimes(1);
    expect(screen.getByText('改价审计')).toBeTruthy();
  });

  test('改价被本地闸门拦下时不得把零请求展示成价格已生效', /* 当前回调验证 skipped 响应里两个价格都不是平台事实，页面不得据此声称已降价。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceMock.mockResolvedValueOnce(skippedRepriceResult);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));

    await waitFor(/* repriceAssertion 等待改价请求完成。 */ () => expect(repriceMock).toHaveBeenCalledTimes(1));
    await waitFor(/* noticeAssertion 等待拦下提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('本次改价被拦下，平台未收到请求，价格未变动'));
    // 零请求时最危险的是误报已生效：断言成功文案与任何价格变动都不出现。
    expect(screen.getByRole('status').textContent).not.toContain('改价已生效');
    expect(screen.getByRole('status').textContent).not.toContain('降至');
    expect(screen.getByRole('status').textContent).toContain('距上次平台改价不足最小间隔');
    // 面板保持展开：使用者需要看到目标价与审计，而不是被迫重新点开。
    expect(screen.getByLabelText('目标价（元）')).toBeTruthy();
    await waitFor(/* auditAssertion 等待被拦下的尝试同样刷新审计。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('改价在飞期间全部改价入口同时禁用且不发出第二个平台请求', /* 当前回调验证连点不会向平台发出两次改价。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    // resolveReprice 控制改价请求的完成时机。
    let resolveReprice: (value: ResaleRepriceResult) => void = () => undefined;
    // pendingReprice 是挂起中的改价请求。
    const pendingReprice = new Promise<ResaleRepriceResult>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveReprice = resolve; });
    repriceMock.mockReturnValueOnce(pendingReprice);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));

    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect((screen.getByRole('button', { name: '正在改价…' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: '取消改价' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: '改价' }) as HTMLButtonElement).disabled).toBe(true);

    await waitFor(/* settleAssertion 等待改价请求落地。 */ async () => {
      resolveReprice(repriceResult);
      await pendingReprice;
    });
    await waitFor(/* noticeAssertion 等待成功提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价已生效'));
    expect(repriceMock).toHaveBeenCalledTimes(1);
  });

  test('改价被请求校验拒绝时提示已写入审计且不重放', /* 当前回调验证 400 表示请求本身非法，使用者应去看审计而不是再点一次。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceMock.mockRejectedValueOnce(repriceFailure(400, '目标价格式非法'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));

    await waitFor(/* noticeAssertion 等待被拒提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价请求被拒绝：目标价格式非法。本次尝试已写入改价审计。'));
    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByLabelText('目标价（元）')).toBeTruthy();
    await waitFor(/* auditAssertion 等待改价后的审计刷新。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));
    expect(draftsMock).toHaveBeenCalledTimes(1);
  });

  test('改价频率受限时提示等待且不重放', /* 当前回调验证 429 表示可稍后再试，但页面绝不自动重放。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceMock.mockRejectedValueOnce(repriceFailure(429, '距上次改价不足 120 秒'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));

    await waitFor(/* noticeAssertion 等待频率受限提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价频率受限：距上次改价不足 120 秒。请等待后再试，本次尝试已写入改价审计。'));
    expect(repriceMock).toHaveBeenCalledTimes(1);
  });

  test('改价被闸门拦下或结果不确定时提示禁止自动重放并引导人工核对', /* 当前回调验证 409 是最危险的一档：平台可能已改价，页面必须阻止任何自动重放。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceMock.mockRejectedValueOnce(repriceFailure(409, '改价结果不确定'));
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));

    await waitFor(/* noticeAssertion 等待不确定提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价被拦下或结果不确定：改价结果不确定。禁止自动重放，请先查看改价审计并人工核对。'));
    expect(repriceMock).toHaveBeenCalledTimes(1);
    expect(screen.getByText('改价审计')).toBeTruthy();
  });

  test('平台拒绝与无状态码的网络错误都落到最保守的人工核对分支', /* 当前回调验证未映射状态码与非契约错误都不得被当成成功或可重试。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceMock.mockRejectedValueOnce(repriceFailure(502, '平台拒绝了本次改价'));
    // firstView 保存第一次渲染句柄；平台拒绝分支断言完必须卸载，否则两个实例会同时命中同一个角色查询。
    const firstView = render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));
    await waitFor(/* noticeAssertion 等待保守提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价失败：平台拒绝了本次改价。本次尝试已写入改价审计，禁止自动重放，请人工核对平台当前售价。'));
    firstView.unmount();

    draftsMock.mockResolvedValue([publishedDraft]);
    repriceMock.mockRejectedValueOnce(new Error('网络中断'));
    render(<ResaleDrafts />);
    await waitFor(/* secondDraftsAssertion 等待第二次首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(2));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交改价' }));
    fireEvent.click(screen.getByRole('button', { name: '确认改价该商品' }));
    await waitFor(/* secondNoticeAssertion 等待无状态码错误的保守提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('改价失败：网络中断。本次尝试已写入改价审计，禁止自动重放，请人工核对平台当前售价。'));
    expect(repriceMock).toHaveBeenCalledTimes(2);
  });

  test('在两条已上架草稿之间切换改价面板时只保留一个面板并重置目标价', /* 当前回调验证切换目标不会串草稿，也不会把上一条的目标价带到下一条。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft, secondPublishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getAllByRole('button', { name: '改价' })[0]);
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    expect(screen.getByLabelText('改价 已上架的 AirPods Pro 2')).toBeTruthy();

    fireEvent.click(screen.getAllByRole('button', { name: '改价' })[1]);
    expect(screen.queryByLabelText('改价 已上架的 AirPods Pro 2')).toBeNull();
    expect(screen.getByLabelText('改价 另一件已上架的 AirPods Pro 2')).toBeTruthy();
    expect((screen.getByLabelText('目标价（元）') as HTMLInputElement).value).toBe('');
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('取消改价面板丢弃目标价且不发起任何请求', /* 当前回调验证取消不改变服务端事实，也不留下可被误提交的残留输入。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '改价' }));
    fireEvent.change(screen.getByLabelText('目标价（元）'), { target: { value: '799.00' } });
    fireEvent.click(screen.getByRole('button', { name: '取消改价' }));

    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
    expect(repriceMock).not.toHaveBeenCalled();
    expect(repriceEventsMock).not.toHaveBeenCalled();
  });

  test('展开改价审计才读取一次并区分已生效与平台零请求的尝试', /* 当前回调验证审计是只读事实记录，且使用者必须能一眼区分价格是否真的变动。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceEventsMock.mockResolvedValue([appliedRepriceEvent, skippedRepriceEvent]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));
    expect(repriceEventsMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
    await waitFor(/* auditAssertion 等待审计读取完成。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));

    // auditItems 是审计列表中的两条尝试，按服务端返回的时间倒序排列。
    const auditItems = within(screen.getByRole('list')).getAllByRole('listitem');
    expect(auditItems).toHaveLength(2);
    expect(auditItems[0].textContent).toContain('已生效');
    expect(auditItems[0].textContent).toContain('已联系平台');
    expect(auditItems[0].textContent).not.toContain('已向平台发出改价请求');
    expect(auditItems[0].textContent).toContain(formatUnixSeconds(1700000500));
    expect(auditItems[0].textContent).toContain('采购单 #7 · 草稿 #23 · 账号 cookie-a · 商品 item-9001');
    expect(auditItems[0].textContent).toContain('改前 ¥899.00 → 生效价 ¥799.00 · 冻结底价 ¥700.00');
    expect(auditItems[1].textContent).toContain('本地闸门拦下');
    expect(auditItems[1].textContent).toContain('平台零请求');
    expect(auditItems[1].textContent).toContain('距上次改价不足 120 秒，本次尝试被本地频率闸门拦下');
    expect(auditItems[1].textContent).toContain('改前 ¥0.00 → 价格未变 · 冻结底价 ¥700.00');
    expect(screen.getByRole('button', { name: '收起改价审计' })).toBeTruthy();
  });

  test('平台侧快照闸门拦下的审计行不得把联系事实渲染成已发出改价请求', /* 当前回调验证 rejected + platformContacted 的标题与零写请求原因不矛盾。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceEventsMock.mockResolvedValue([gateRejectedRepriceEvent]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
    await waitFor(/* auditAssertion 等待审计读取完成。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));

    // auditItems 是审计列表中的唯一一条尝试。
    const auditItems = within(screen.getByRole('list')).getAllByRole('listitem');
    expect(auditItems).toHaveLength(1);
    expect(auditItems[0].textContent).toContain('未生效（已拒绝）');
    expect(auditItems[0].textContent).toContain('已联系平台');
    // 标题不得出现「平台拒绝」与「已向平台发出改价请求」：两者都会与原因行的「平台零写请求」直接矛盾。
    expect(auditItems[0].textContent).not.toContain('平台拒绝');
    expect(auditItems[0].textContent).not.toContain('已向平台发出改价请求');
    expect(auditItems[0].textContent).toContain('平台侧本地闸门拦下改价（平台零写请求，价格未变）');
    expect(auditItems[0].textContent).toContain('改前 ¥999.99 → 价格未变 · 冻结底价 ¥700.00');
  });

  test('结果不确定的审计按回读价是否为零区分未确认价格与价格未变', /* 当前回调验证不确定结果绝不能被误写成生效价，零回读也不能被渲染成零元生效。 */ async () => {
    // uncertainReadbackEvent 是平台结果不确定但回读到非零价格的审计行，只能标为未确认回读价。
    const uncertainReadbackEvent: ResaleRepriceEvent = { ...appliedRepriceEvent, id: 304, status: 'uncertain', reason: '平台改价结果不确定，人工核对前禁止重放' };
    // uncertainZeroEvent 是平台结果不确定且没有非零回读价的审计行，只能标为价格未变。
    const uncertainZeroEvent: ResaleRepriceEvent = { ...gateRejectedRepriceEvent, id: 305, status: 'uncertain', afterPrice: '0.00', reason: '未获得可确认的回读价' };
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceEventsMock.mockResolvedValue([uncertainReadbackEvent, uncertainZeroEvent]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
    await waitFor(/* auditAssertion 等待两条不确定审计读取完成。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));

    // auditItems 是两条不确定审计行，顺序与服务端返回保持一致。
    const auditItems = within(screen.getByRole('list')).getAllByRole('listitem');
    expect(auditItems).toHaveLength(2);
    expect(auditItems[0].textContent).toContain('改前 ¥899.00 → 未确认回读价 ¥799.00 · 冻结底价 ¥700.00');
    expect(auditItems[0].textContent).not.toContain('生效价');
    expect(auditItems[1].textContent).toContain('改前 ¥999.99 → 价格未变 · 冻结底价 ¥700.00');
    expect(auditItems[1].textContent).not.toContain('生效价');
  });

  test('改价审计仅在托管来源记录上显示托管徽标', /* 当前回调验证托管改价与手动改价可在只读审计列表中一眼区分。 */ async () => {
    // managedRepriceEvent 是托管单轮产生的已生效改价审计行。
    const managedRepriceEvent: ResaleRepriceEvent = { ...appliedRepriceEvent, id: 306, source: 'managed', reason: '托管改价已生效并经回读确认' };
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceEventsMock.mockResolvedValue([managedRepriceEvent, appliedRepriceEvent]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
    await waitFor(/* auditAssertion 等待审计读取完成。 */ () => expect(repriceEventsMock).toHaveBeenCalledWith(50, expect.anything()));

    // auditItems 是审计列表中的两条尝试，首行为托管、次行为手动。
    const auditItems = within(screen.getByRole('list')).getAllByRole('listitem');
    expect(auditItems).toHaveLength(2);
    expect(within(auditItems[0]).queryByText('托管')).not.toBeNull();
    expect(within(auditItems[1]).queryByText('托管')).toBeNull();
  });

  test('改价审计读取失败时渲染页内段落而不是第二个错误横幅', /* 当前回调验证审计失败不得污染草稿列表的错误状态，否则页面会出现两个无法区分的失败来源。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    repriceEventsMock.mockRejectedValueOnce(new Error('审计读取失败')).mockResolvedValue([]);
    render(<ResaleDrafts />);
    await waitFor(/* draftsAssertion 等待草稿列表首屏请求完成。 */ () => expect(draftsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
    await waitFor(/* errorAssertion 等待审计读取失败段落出现。 */ () => expect(screen.getByText('改价审计读取失败：审计读取失败')).toBeTruthy());
    expect(screen.queryAllByRole('alert')).toHaveLength(0);
    expect(screen.queryByRole('status')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '收起改价审计' }));
    fireEvent.click(screen.getByRole('button', { name: '查看改价审计' }));
    await waitFor(/* retryAssertion 等待重新读取清空旧错误。 */ () => expect(screen.getByText('还没有改价尝试。')).toBeTruthy());
    expect(screen.queryByText('改价审计读取失败：审计读取失败')).toBeNull();
  });

  test('跳转定位到已上架草稿时自动展开改价面板并释放跳转目标', /* 当前回调验证压货提醒的跳转只定位本地已加载的草稿，不发起任何门禁、类目推荐或审计请求。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    // handled 记录页面是否已释放跳转目标；未释放会让目标粘住并在后续列表刷新时反复触发。
    const handled = vi.fn();
    render(<ResaleDrafts focusPurchaseId={7} onRepriceTargetHandled={handled} />);
    await waitFor(/* panelAssertion 等待改价面板自动展开。 */ () => expect(screen.getByLabelText('改价 已上架的 AirPods Pro 2')).toBeTruthy());

    expect((screen.getByLabelText('目标价（元）') as HTMLInputElement).value).toBe('');
    expect(handled).toHaveBeenCalledTimes(1);
    expect(gateMock).not.toHaveBeenCalled();
    expect(recommendMock).not.toHaveBeenCalled();
    expect(repriceEventsMock).not.toHaveBeenCalled();
    expect(repriceMock).not.toHaveBeenCalled();
  });

  test('跳转目标没有草稿时提示先生成并发布且仍然释放跳转目标', /* 当前回调验证无论是否定位成功都必须释放目标，否则跳转状态会永久粘住。 */ async () => {
    draftsMock.mockResolvedValue([]);
    // handled 记录页面是否已释放跳转目标。
    const handled = vi.fn();
    render(<ResaleDrafts focusPurchaseId={7} onRepriceTargetHandled={handled} />);
    await waitFor(/* noticeAssertion 等待无草稿提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('采购单 #7 还没有上架草稿，无法直接改价；请先生成并发布草稿。'));

    expect(handled).toHaveBeenCalledTimes(1);
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
  });

  test('跳转目标的草稿尚未上架时提示先发布且仍然释放跳转目标', /* 当前回调验证未上架的草稿没有平台在售商品，改价必然无从发起。 */ async () => {
    draftsMock.mockResolvedValue([readyDraft]);
    // handled 记录页面是否已释放跳转目标。
    const handled = vi.fn();
    render(<ResaleDrafts focusPurchaseId={7} onRepriceTargetHandled={handled} />);
    await waitFor(/* noticeAssertion 等待未上架提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('采购单 #7 的草稿不是已上架状态，无法改价；请先发布上架。'));

    expect(handled).toHaveBeenCalledTimes(1);
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
  });

  test('跳转目标的草稿缺平台商品标识时提示人工核对且仍然释放跳转目标', /* 当前回调验证本地就能判定必然被拒的改价不得走到平台。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraftWithoutItemID]);
    // handled 记录页面是否已释放跳转目标。
    const handled = vi.fn();
    render(<ResaleDrafts focusPurchaseId={7} onRepriceTargetHandled={handled} />);
    await waitFor(/* noticeAssertion 等待缺商品标识提示出现。 */ () => expect(screen.getByRole('status').textContent).toContain('平台未返回商品标识，无法改价；请人工到平台核对该商品是否在售'));

    expect(handled).toHaveBeenCalledTimes(1);
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();
  });

  test('跳转目标被释放后对同一采购单的新跳转会重新定位', /* 当前回调验证已处理记录随目标释放而清空，否则第二次跳转会静默失效。 */ async () => {
    draftsMock.mockResolvedValue([publishedDraft]);
    // handled 记录页面是否已释放跳转目标。
    const handled = vi.fn();
    // view 保存渲染句柄；同一实例要连续三次重渲染，因此不能各自重新 render。
    const view = render(<ResaleDrafts focusPurchaseId={7} onRepriceTargetHandled={handled} />);
    await waitFor(/* firstPanelAssertion 等待首次定位展开面板。 */ () => expect(screen.getByLabelText('改价 已上架的 AirPods Pro 2')).toBeTruthy());
    expect(handled).toHaveBeenCalledTimes(1);

    view.rerender(<ResaleDrafts onRepriceTargetHandled={handled} />);
    fireEvent.click(screen.getByRole('button', { name: '取消改价' }));
    expect(screen.queryByLabelText('目标价（元）')).toBeNull();

    view.rerender(<ResaleDrafts focusPurchaseId={7} onRepriceTargetHandled={handled} />);
    await waitFor(/* secondPanelAssertion 等待第二次定位重新展开面板。 */ () => expect(screen.getByLabelText('改价 已上架的 AirPods Pro 2')).toBeTruthy());
    expect(handled).toHaveBeenCalledTimes(2);
    expect(gateMock).not.toHaveBeenCalled();
    expect(repriceEventsMock).not.toHaveBeenCalled();
  });
});
