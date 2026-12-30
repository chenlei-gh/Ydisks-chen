// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { LibraryImageIDPickerComponent } from '../../../../shared/ui/imageSource';
import { addResaleInspection, listResaleInspections, listResalePurchases } from '../api';
import { prefillResaleInspectionVision } from '../assistApi';
import { RESALE_ASSIST_PREFILL_NOTICE, type ResaleVisionPrefill } from '../assistTypes';
import type { ResaleInspection, ResalePurchase } from '../types';
import ResaleInspections from './ResaleInspections';

vi.mock('../api', /* resaleInspectionsApiMockFactory 提供验货记录页面所需的全部接口替身。 */ () => ({
  addResaleInspection: vi.fn(),
  listResaleInspections: vi.fn(),
  listResalePurchases: vi.fn(),
}));

vi.mock('../assistApi', /* assistApiMockFactory 提供第十二批视觉预填接口替身。 */ () => ({
  addResaleCandidateWithImages: vi.fn(),
  adviseResalePricing: vi.fn(),
  denoiseResaleMarketSamples: vi.fn(),
  prefillResaleInspectionVision: vi.fn(),
}));

// purchasesMock 是采购台账读取请求的可控替身；首屏只读它，不读验货记录。
const purchasesMock = vi.mocked(listResalePurchases);
// inspectionsMock 是验货记录列表请求的可控替身；只有切换采购单或追加成功后才会被调用。
const inspectionsMock = vi.mocked(listResaleInspections);
// addMock 是追加验货记录请求的可控替身。
const addMock = vi.mocked(addResaleInspection);
// prefillVisionMock 是验货视觉预填请求的可控替身。
const prefillVisionMock = vi.mocked(prefillResaleInspectionVision);

// visionPrefillFixture 是四项字段齐全的视觉预填建议；它不包含任何验货结论字段。
const visionPrefillFixture: ResaleVisionPrefill = {
  appearance: '边框轻微磨损',
  suspectedDefects: '屏幕左下角疑似划痕',
  accessories: '原装充电器、数据线',
  serialNo: 'SN-VIS-9',
  confidence: { appearance: 'high', serialNo: 'medium' },
  notes: ['请人工核对'],
  isPrefillSuggestion: true,
};

// pendingPurchase 是尚未验货的采购单，标题用于断言下拉可选项文本；candidateId 为 0 表示手工建立。
const pendingPurchase: ResalePurchase = {
  id: 7, candidateId: 0, sourceItemId: 'src-7', sourceUrl: 'https://example.invalid/item/7', title: 'iPad Pro 11 256G',
  category: '平板电脑', conditionNote: '几乎全新', accessories: '原装充电器',
  buyPrice: '1200.00', buyShipping: '0.00', sellShipping: '0.00', targetProfit: '0.00', expectedPrice: '1999.00', floorPrice: '1450.00',
  status: 'pending_inspect', listedCookieId: '', listedItemId: '', boughtAt: 0, listedAt: 0, createdAt: 1, updatedAt: 2,
};

// inspectedPurchase 是第二条采购单，用于验证切换采购单时按新主键读取记录。
const inspectedPurchase: ResalePurchase = {
  ...pendingPurchase, id: 8, sourceItemId: 'src-8', title: 'AirPods Pro 2', category: '耳机', status: 'inspected',
};

// passInspection 是结论通过、配件齐全且附两张实拍图的验货记录。
const passInspection: ResaleInspection = {
  id: 11, purchaseId: 7, result: 'pass', unboxed: false, accessories: '原装充电器', serialNo: 'SN-11',
  flawNote: '', imageIds: [1, 2], inspectedAt: 1, createdAt: 2,
};

// failInspection 是结论不通过、配件与序列号均为空的验货记录，用于验证空值回落到兜底文案。
const failInspection: ResaleInspection = {
  id: 12, purchaseId: 7, result: 'fail', unboxed: true, accessories: '', serialNo: '',
  flawNote: '屏幕有划痕', imageIds: [], inspectedAt: 1, createdAt: 3,
};

// LibraryImageIDPickerStub 是注入验货页的多选图片库选择器替身；未打开时不渲染，打开后提供回传固定主键的入口。
const LibraryImageIDPickerStub: LibraryImageIDPickerComponent = ({ open, onClose, onSelect }) => (
  open ? (
    <div>
      <button type="button" onClick={/* callback 向页面回传两张实拍图主键，覆盖正常张数。 */ () => onSelect([11, 12])}>回传两张实拍图</button>
      <button type="button" onClick={/* callback 向页面回传二十一张主键，用于触发张数上限拦截。 */ () => onSelect(Array.from({ length: 21 }, /* index 是超限主键序号，从 1 开始递增。 */ (_, index) => index + 1))}>回传二十一张实拍图</button>
      <button type="button" onClick={onClose}>关闭选图器</button>
    </div>
  ) : null
);

// alertSpy 在页面仍调用原生弹窗时直接抛错，让回归立刻失败；页面提示已全部改为页内 role="status"。
let alertSpy: ReturnType<typeof vi.spyOn>;

describe('ResaleInspections 页面组合行为', /* 当前测试组验证验货记录页面的首屏读取、采购单切换、追加校验、记录渲染与选图注入。 */ () => {
  beforeEach(/* 当前回调重置接口替身与浏览器提示拦截。 */ () => {
    purchasesMock.mockResolvedValue([pendingPurchase, inspectedPurchase]);
    inspectionsMock.mockResolvedValue([passInspection, failInspection]);
    addMock.mockResolvedValue(passInspection);
    prefillVisionMock.mockResolvedValue(visionPrefillFixture);
    alertSpy = vi.spyOn(window, 'alert').mockImplementation(/* alertStub 禁止页面使用原生弹窗，任何回归都直接抛错。 */ () => { throw new Error('禁止使用原生弹窗'); });
  });

  afterEach(/* 当前回调清理页面 DOM、替身与提示拦截。 */ () => {
    cleanup();
    vi.restoreAllMocks();
    vi.resetAllMocks();
  });

  test('首屏只读取本地采购台账且不读取验货记录', /* 当前回调验证页面挂载不会产生额外的验货记录请求。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    expect(screen.getByText('验货记录')).toBeTruthy();
    expect(inspectionsMock).not.toHaveBeenCalled();
    await waitFor(/* emptyAssertion 等待未选采购单的空态出现。 */ () => expect(screen.getByText('请先在上方选择要验货的采购单。')).toBeTruthy());
    // options 是采购单下拉中的可选项文本，按采购单标题展示。
    const options = screen.getAllByRole('option').map(/* option 是下拉中的单个可选项。 */ option => option.textContent);
    expect(options).toContain('iPad Pro 11 256G');
    expect(options).toContain('AirPods Pro 2');
  });

  test('未选择采购单时拦截新增并提示用户', /* 当前回调验证凭空写一条验货记录在发起请求前被拦住。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    expect(screen.getByRole('status').textContent).toContain('请先选择要验货的采购单');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.queryByText('验货记录只能追加，提交后无法修改或删除。')).toBeNull();
    expect(addMock).not.toHaveBeenCalled();
  });

  test('切换采购单按新主键读取一次验货记录', /* 当前回调验证读取只在选择变化时发生且使用最新主键。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* firstListAssertion 等待第一次列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));
    expect(inspectionsMock).toHaveBeenCalledWith(7, expect.anything());

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '8' } });
    await waitFor(/* secondListAssertion 等待第二次列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(2));
    expect(inspectionsMock).toHaveBeenLastCalledWith(8, expect.anything());
  });

  test('清空采购单选择后清空记录且不再发起读取', /* 当前回调验证空选择不会触发请求也不会残留旧记录。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* cardAssertion 等待记录卡片渲染。 */ () => expect(screen.getByText('验货记录 #11')).toBeTruthy());

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '' } });
    await waitFor(/* clearedAssertion 等待列表清空。 */ () => expect(screen.queryByText('验货记录 #11')).toBeNull());
    expect(screen.getByText('请先在上方选择要验货的采购单。')).toBeTruthy();
    expect(inspectionsMock).toHaveBeenCalledTimes(1);
  });

  test('切换采购单时晚到的旧响应不会覆盖当前列表', /* 当前回调验证代次保护丢弃过期列表响应。 */ async () => {
    // resolveFirst 控制第一次列表请求的完成时机。
    let resolveFirst: (value: ResaleInspection[]) => void = () => undefined;
    // pendingFirst 是挂起中的第一次列表请求，用于制造晚到响应。
    const pendingFirst = new Promise<ResaleInspection[]>(/* promiseExecutor 把完成回调交给测试控制，用于制造在飞窗口。 */ resolve => { resolveFirst = resolve; });
    inspectionsMock.mockReturnValueOnce(pendingFirst);
    inspectionsMock.mockResolvedValueOnce([failInspection]);
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '8' } });
    await waitFor(/* latestAssertion 等待最新选择的记录渲染。 */ () => expect(screen.getByText('验货记录 #12')).toBeTruthy());

    await waitFor(/* staleAssertion 等待晚到的旧响应落地。 */ async () => {
      resolveFirst([passInspection]);
      await pendingFirst;
    });
    expect(screen.queryByText('验货记录 #11')).toBeNull();
    expect(screen.getByText('验货记录 #12')).toBeTruthy();
  });

  test('未选择验货结论时拦截提交并提示用户', /* 当前回调验证结论必须显式选定，绝不静默写成通过。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    expect(screen.getByText('验货记录只能追加，提交后无法修改或删除。')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));
    expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('请先选择验货结论');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(addMock).not.toHaveBeenCalled();
  });

  test('配件、序列号与瑕疵说明超长时依次拦截并提示用户', /* 当前回调验证字符上限校验在发起请求前完成。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    fireEvent.change(screen.getByLabelText('验货结论'), { target: { value: 'pass' } });

    fireEvent.change(screen.getByLabelText('配件清单'), { target: { value: 'a'.repeat(2001) } });
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));
    expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('配件清单超过 2000 字符上限，请删减后再提交');
    expect(addMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('配件清单'), { target: { value: '原装充电器' } });
    fireEvent.change(screen.getByLabelText('序列号'), { target: { value: 'b'.repeat(129) } });
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));
    expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('序列号超过 128 字符上限，请删减后再提交');
    expect(addMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('序列号'), { target: { value: 'SN-2' } });
    fireEvent.change(screen.getByLabelText('瑕疵说明'), { target: { value: 'c'.repeat(2001) } });
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));
    expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('瑕疵说明超过 2000 字符上限，请删减后再提交');
    expect(addMock).not.toHaveBeenCalled();
    expect(alertSpy).not.toHaveBeenCalled();
  });

  test('追加成功后只提交一次、刷新一次列表并关闭编辑器', /* 当前回调验证提交载荷、唯一刷新与弹窗收起。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    fireEvent.change(screen.getByLabelText('验货结论'), { target: { value: 'pass' } });
    fireEvent.change(screen.getByLabelText('序列号'), { target: { value: 'SN-2' } });
    fireEvent.change(screen.getByLabelText('配件清单'), { target: { value: '原装包装盒' } });
    fireEvent.click(screen.getByLabelText('到货时已拆封'));
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));

    await waitFor(/* addAssertion 等待追加请求完成。 */ () => expect(addMock).toHaveBeenCalledTimes(1));
    expect(addMock).toHaveBeenCalledWith(7, expect.objectContaining({
      result: 'pass', unboxed: true, serialNo: 'SN-2', accessories: '原装包装盒', flawNote: '', imageIds: [],
    }), expect.anything());
    await waitFor(/* refreshAssertion 等待追加后的唯一一次列表刷新。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(2));
    await waitFor(/* closedAssertion 等待编辑器关闭。 */ () => expect(screen.queryByText('验货记录只能追加，提交后无法修改或删除。')).toBeNull());
    // successNotice 是追加成功后的页内提示；编辑器已关闭，提示必须回到页面顶部。
    expect(screen.getByRole('status').textContent).toContain('已追加验货记录');
  });

  test('追加失败时保留编辑器内容并提示原因', /* 当前回调验证服务端拒绝不会静默丢弃用户输入。 */ async () => {
    addMock.mockRejectedValueOnce(new Error('验货结论非法'));
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    fireEvent.change(screen.getByLabelText('验货结论'), { target: { value: 'pass' } });
    fireEvent.change(screen.getByLabelText('序列号'), { target: { value: 'SN-2' } });
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));

    await waitFor(/* noticeAssertion 等待追加失败提示出现在浮窗内。 */ () => expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('追加验货记录失败：验货结论非法'));
    expect(alertSpy).not.toHaveBeenCalled();
    expect(screen.getByText('验货记录只能追加，提交后无法修改或删除。')).toBeTruthy();
    expect((screen.getByLabelText('序列号') as HTMLInputElement).value).toBe('SN-2');
    expect(inspectionsMock).toHaveBeenCalledTimes(1);
  });

  test('记录卡片按结论渲染拆封、序列号、配件、瑕疵与实拍图张数', /* 当前回调验证空值回落到兜底文案而不是渲染成空白。 */ async () => {
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* cardAssertion 等待记录卡片渲染。 */ () => expect(screen.getByText('验货记录 #11')).toBeTruthy());

    expect(screen.getByText('验货记录 #12')).toBeTruthy();
    expect(screen.getByText('通过')).toBeTruthy();
    expect(screen.getByText('不通过')).toBeTruthy();
    expect(screen.getByText('配件：原装充电器')).toBeTruthy();
    expect(screen.getByText('配件：未记录配件')).toBeTruthy();
    expect(screen.getByText('瑕疵：未发现瑕疵')).toBeTruthy();
    expect(screen.getByText('瑕疵：屏幕有划痕')).toBeTruthy();
    expect(screen.getByText('原封未拆')).toBeTruthy();
    expect(screen.getByText('已拆封')).toBeTruthy();
    expect(screen.getByText('SN-11')).toBeTruthy();
    expect(screen.getByText('未记录')).toBeTruthy();
    expect(screen.getByText('2 张实拍图')).toBeTruthy();
    expect(screen.getByText('尚无实拍图')).toBeTruthy();
    expect(screen.getAllByText(/^验货时间：\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/)).toHaveLength(2);
  });

  test('选定采购单但没有记录时展示该采购单的空态', /* 当前回调验证空列表不会被当成加载失败。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* emptyAssertion 等待空态占位出现。 */ () => expect(screen.getByText('该采购单还没有验货记录。')).toBeTruthy());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('采购台账读取失败时展示错误横幅而不是静默空白', /* 当前回调验证首屏失败可被用户看到。 */ async () => {
    purchasesMock.mockRejectedValueOnce(new Error('台账读取失败'));
    render(<ResaleInspections />);

    await waitFor(/* errorAssertion 等待错误横幅出现。 */ () => expect(screen.getByRole('alert').textContent).toContain('台账读取失败'));
    expect(screen.getByText('请先在上方选择要验货的采购单。')).toBeTruthy();
  });

  test('注入选图器后写回实拍图主键并随草稿一起提交', /* 当前回调验证图片主键按选择顺序进入提交载荷。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    expect(screen.getByText('尚无实拍图')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传两张实拍图' }));
    expect(screen.getByText('2 张实拍图')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('验货结论'), { target: { value: 'pass' } });
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));

    await waitFor(/* addAssertion 等待追加请求完成。 */ () => expect(addMock).toHaveBeenCalledTimes(1));
    expect(addMock).toHaveBeenCalledWith(7, expect.objectContaining({ imageIds: [11, 12] }), expect.anything());
  });

  test('实拍图超过张数上限时拦截提交并提示用户', /* 当前回调验证张数上限校验在发起请求前完成。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传二十一张实拍图' }));
    expect(screen.getByText('21 张实拍图')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('验货结论'), { target: { value: 'pass' } });
    fireEvent.click(screen.getByRole('button', { name: '提交验货记录' }));

    expect(within(screen.getByRole('dialog')).getByRole('status').textContent).toContain('实拍图超过 20 张上限，请删减后再提交');
    expect(alertSpy).not.toHaveBeenCalled();
    expect(addMock).not.toHaveBeenCalled();
  });

  test('未注入选图器时不显示选图入口但仍可提交无图记录', /* 当前回调验证页面在缺少注入项时不会渲染无法工作的按钮。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    expect(screen.queryByRole('button', { name: '选择实拍图' })).toBeNull();
    expect(screen.getByText('尚无实拍图')).toBeTruthy();
    expect(screen.getByText('第一张为主图，单次最多 20 张。')).toBeTruthy();
  });

  test('取消编辑器后丢弃输入且不发起任何追加请求', /* 当前回调验证取消不会产生副作用且下次打开是空白草稿。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    fireEvent.change(screen.getByLabelText('序列号'), { target: { value: 'SN-9' } });
    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByText('验货记录只能追加，提交后无法修改或删除。')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    expect((screen.getByLabelText('序列号') as HTMLInputElement).value).toBe('');
    expect(addMock).not.toHaveBeenCalled();
  });

  test('视觉预填只回填文本草稿不改验货结论也不自动提交', /* 当前回调验证预填边界、非结论声明与手动提交前的草稿状态。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    // dialog 是新打开的验货编辑器浮窗，用于区分浮窗内字段与背景页字段。
    const dialog = screen.getByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传两张实拍图' }));

    // panel 是验货编辑器内的视觉预填面板区块，避免与其他面板按钮重名混淆。
    const panel = within(dialog).getByLabelText('视觉预填建议');
    fireEvent.click(within(panel).getByRole('button', { name: '生成视觉预填建议' }));
    await waitFor(/* prefillAssertion 等待视觉预填建议完整渲染。 */ () => {
      expect(panel.textContent).toContain(RESALE_ASSIST_PREFILL_NOTICE);
    });
    expect(prefillVisionMock).toHaveBeenCalledWith(7, [11, 12], expect.anything());
    expect(panel.textContent).toContain('边框轻微磨损');

    fireEvent.click(within(panel).getByRole('button', { name: '应用到当前草稿' }));
    expect((within(dialog).getByLabelText('序列号') as HTMLInputElement).value).toBe('SN-VIS-9');
    expect((within(dialog).getByLabelText('配件清单') as HTMLTextAreaElement).value).toBe('原装充电器、数据线');
    expect((within(dialog).getByLabelText('瑕疵说明') as HTMLTextAreaElement).value).toBe('屏幕左下角疑似划痕');
    expect((within(dialog).getByLabelText('验货结论') as HTMLSelectElement).value).toBe('');
    expect(addMock).not.toHaveBeenCalled();
  });

  test('视觉预填无图本地拦截、失败显示原因并在关闭编辑器后清空旧建议', /* 当前回调验证无图不请求、上游失败可见与 reset 生命周期。 */ async () => {
    inspectionsMock.mockResolvedValue([]);
    render(<ResaleInspections libraryImageIDPicker={LibraryImageIDPickerStub} />);
    await waitFor(/* loadAssertion 等待采购台账首屏请求完成。 */ () => expect(purchasesMock).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('采购单'), { target: { value: '7' } });
    await waitFor(/* listAssertion 等待验货记录列表请求完成。 */ () => expect(inspectionsMock).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    // panel 是首次打开验货编辑器时渲染的视觉预填面板区块。
    const panel = within(screen.getByRole('dialog')).getByLabelText('视觉预填建议');
    fireEvent.click(within(panel).getByRole('button', { name: '生成视觉预填建议' }));
    expect(panel.textContent).toContain('请先选择实拍图再生成视觉预填建议');
    expect(prefillVisionMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
    fireEvent.click(screen.getByRole('button', { name: '回传两张实拍图' }));
    prefillVisionMock.mockRejectedValueOnce(new Error('模型未配置'));
    fireEvent.click(within(panel).getByRole('button', { name: '生成视觉预填建议' }));
    await waitFor(/* errorAssertion 等待视觉预填失败原因出现在面板中。 */ () => {
      expect(panel.textContent).toContain('模型未配置');
    });

    fireEvent.click(within(panel).getByRole('button', { name: '生成视觉预填建议' }));
    await waitFor(/* successAssertion 等待重试成功后出现预填建议。 */ () => {
      expect(panel.textContent).toContain('SN-VIS-9');
    });

    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '取消' }));
    fireEvent.click(screen.getByRole('button', { name: '新增验货记录' }));
    // reopenedPanel 是关闭后重新打开编辑器里的视觉预填面板，旧建议与旧错误应已被清空。
    const reopenedPanel = within(screen.getByRole('dialog')).getByLabelText('视觉预填建议');
    expect(reopenedPanel.textContent).not.toContain('SN-VIS-9');
    expect(reopenedPanel.textContent).not.toContain('模型未配置');
    expect((within(screen.getByRole('dialog')).getByLabelText('序列号') as HTMLInputElement).value).toBe('');
    expect(addMock).not.toHaveBeenCalled();
  });
});
