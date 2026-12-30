// @vitest-environment jsdom
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { recognizeShippingLabelOCR, toShippingLabelOCR, type ShippingLabelOCRSuggestion } from './api';
import { buildOCRDraftPatch, useShippingLabelOCR, type ShippingLabelOCRHookResult } from './shippingLabelOcr';

// post 截获最终契约请求，保留真实订单适配器和转换器。
const post = vi.hoisted(/* 在模块导入前创建请求替身。 */ () => vi.fn());
vi.mock('../../../shared/api-contract/client', /* 仅替换网络边界，原样传递取消信号。 */ () => ({
  contractClient: { POST: post },
  runContractRequest: /* execute 接收调用方的 signal，直接返回响应体。 */ (execute: (signal: AbortSignal) => Promise<unknown>, options: AbortController) => execute(options.signal),
}));

// dto 是面单服务的正常响应样本。
const dto = { tracking_no: 'SF1', carrier: '顺丰', confidence: { trackingNo: 'high', carrier: 'medium' }, notes: ['核对'], is_suggestion: true };
// expected 是页面和草稿共同消费的建议。
const expected: ShippingLabelOCRSuggestion = { trackingNo: 'SF1', carrier: '顺丰', confidence: { trackingNo: 'high', carrier: 'medium' }, notes: ['核对'], isSuggestion: true };

afterEach(/* 释放挂载的识别会话并隔离请求记录。 */ () => {
  cleanup();
  post.mockReset();
});

test('适配器复制选图和提示并透传取消信号', /* 核对契约路径、请求体与建议映射。 */ async () => {
  // ids 是可变的选图源，signal 由调用方控制。
  const ids = [1, 2];
  // signal 必须与最终请求使用同一实例。
  const { signal } = new AbortController();
  post.mockResolvedValue(dto);
  // suggestion 不与传输层共享提示数组。
  const suggestion = await recognizeShippingLabelOCR(ids, { signal });
  ids.push(3);
  expect(post).toHaveBeenCalledWith('/api/v1/resale/shipping-labels/ocr', { body: { image_ids: [1, 2] }, signal });
  expect(post.mock.calls[0][1].signal).toBe(signal);
  expect(suggestion).toEqual(expected);
  expect(suggestion.notes).not.toBe(dto.notes);
});

test('置信映射兼容空白与非法容器', /* 模拟平台偏离契约时的保守降级。 */ () => {
  // dirty 故意越过静态约束，验证运行时异常等级与提示。
  const dirty = { ...dto, confidence: { ' trackingNo ': ' HIGH ', carrier: 'Medium ', ' ': 'high', a: null, b: 'unknown', c: 'low' }, notes: null, is_suggestion: false };
  expect(toShippingLabelOCR(dirty as unknown as typeof dto)).toEqual({
    ...expected, confidence: { trackingNo: 'high', carrier: 'medium', a: 'low', b: 'low', c: 'low' }, notes: [], isSuggestion: false,
  });
  for (const /* confidence 模拟不合法的字段映射容器。 */ confidence of [null, [], 'high']) {
    expect(toShippingLabelOCR({ ...dto, confidence } as unknown as typeof dto).confidence).toEqual({});
  }
});

test('仅回填非空的物流字段', /* 验证两个字段各自独立保留人工输入。 */ () => {
  expect(buildOCRDraftPatch(expected)).toEqual({ tracking_no: 'SF1', carrier: '顺丰' });
  expect(buildOCRDraftPatch({ ...expected, carrier: ' ' })).toEqual({ tracking_no: 'SF1' });
  expect(buildOCRDraftPatch({ ...expected, trackingNo: '' })).toEqual({ carrier: '顺丰' });
  expect(buildOCRDraftPatch({ ...expected, trackingNo: ' ', carrier: '' })).toEqual({});
});

// selected 在独立会话中确认一张图片，便于复用异步场景。
const selected = () => {
  // hook 提供重渲染后的状态与主动卸载入口。
  const hook = renderHook(useShippingLabelOCR);
  act(/* 将请求绑定到首个订单。 */ () => {
    hook.result.current.resetForOrder('A');
    hook.result.current.selectImages([1]);
  });
  return hook;
};

test('选图不自动识别，校验数量并清理提示和结果', /* 覆盖选择器开关、复制与清空。 */ async () => {
  // result 指向最新一次渲染的识别状态。
  const { result } = renderHook(useShippingLabelOCR);
  await act(/* 空选图不进入网络层。 */ async () => { expect(await result.current.recognize()).toBeNull(); });
  expect(result.current.error).toBe('请先选择至少一张面单图片');
  act(result.current.openPicker);
  expect(result.current.pickerOpen).toBe(true);
  act(result.current.closePicker);
  expect(result.current.pickerOpen).toBe(false);
  act(/* 超过服务端单次上限。 */ () => result.current.selectImages(Array(21).fill(1)));
  await act(/* 多选超限同样返回空值。 */ async () => { expect(await result.current.recognize()).toBeNull(); });
  expect(result.current.error).toBe('单次面单识别最多选择 20 张图片');
  // ids 用于确认后修改来源数组，验证快照独立。
  const ids = Array(20).fill(1);
  act(result.current.openPicker);
  act(/* 正好达到允许的上限。 */ () => result.current.selectImages(ids));
  ids.pop();
  expect(result.current.selectedImageIDs).toHaveLength(20);
  expect(result.current).toMatchObject({ pickerOpen: false, error: '' });
  expect(post).not.toHaveBeenCalled();
  post.mockResolvedValue(dto);
  await act(/* 成功建议同时作为返回值和展示状态。 */ async () => { expect(await result.current.recognize()).toEqual(expected); });
  expect(result.current).toMatchObject({ loading: false, error: '', suggestion: expected });
  act(/* 更换图片后不保留上次建议。 */ () => result.current.selectImages([2]));
  expect(result.current.suggestion).toBeNull();
  act(result.current.clearImages);
  expect(result.current).toMatchObject({ selectedImageIDs: [], error: '', suggestion: null });
  expect(post).toHaveBeenCalledTimes(1);
});

test.each([
  [new Error('识别失败'), '识别失败'],
  [new Error('请求超时，请稍后重试'), '请求超时，请稍后重试'],
  [new Error('请求已取消'), ''],
  [new Error(''), '面单识别失败，请稍后重试'],
  ['异常', '面单识别失败，请稍后重试'],
] as const)('识别失败或取消：%s', /* failure 是拒绝原因，message 是预期提示。 */ async (failure, message) => {
  // result 保留失败后的会话以检查是否结束等待。
  const { result } = selected();
  post.mockRejectedValue(failure);
  await act(/* 所有失败都应正常返回空值。 */ async () => { expect(await result.current.recognize()).toBeNull(); });
  expect(result.current).toMatchObject({ loading: false, error: message, suggestion: null });
});

// start 暂停当前 session 的请求，允许测试指定完成时机及结果。
const start = (session: ShippingLabelOCRHookResult) => {
  // finish 与 fail 模拟忽略取消信号的服务成功或失败。
  let finish!: (value: typeof dto) => void;
  // fail 用于验证过期异常不会污染当前会话。
  let fail!: (reason: Error) => void;
  post.mockReturnValueOnce(new Promise<typeof dto>(/* 捕获本次请求的两个完成入口。 */ (resolve, reject) => {
    finish = resolve;
    fail = reject;
  }));
  // pending 跟踪调用方最终拿到的建议，而非网络响应。
  let pending!: Promise<ShippingLabelOCRSuggestion | null>;
  act(/* 只启动请求，暂不等待。 */ () => { pending = session.recognize(); });
  return { pending, finish, fail, signal: post.mock.calls.at(-1)![1].signal as AbortSignal };
};

test('切单取消在飞请求并丢弃迟到建议', /* 新订单不继承选图、错误或浮窗。 */ async () => {
  // result 持有切换前后的同一个 Hook。
  const { result } = selected();
  // old 模拟前一个订单的未完成请求。
  const old = start(result.current);
  expect(result.current.loading).toBe(true);
  act(result.current.openPicker);
  act(/* 绑定下一订单。 */ () => result.current.resetForOrder('B'));
  expect(old.signal.aborted).toBe(true);
  old.finish(dto);
  expect(await old.pending).toBeNull();
  expect(result.current).toMatchObject({ loading: false, selectedImageIDs: [], pickerOpen: false, suggestion: null, error: '' });
});

test('重复识别取消前一轮，迟到失败不能结束新请求', /* 只有最新一轮能更新加载状态。 */ async () => {
  // result 用于观察两轮请求交错时的状态。
  const { result } = selected();
  // first 即将被下一次手动识别替代。
  const first = start(result.current);
  // latest 仍在等待当前轮次的成功建议。
  const latest = start(result.current);
  expect(first.signal.aborted).toBe(true);
  first.fail(new Error('旧请求失败'));
  expect(await first.pending).toBeNull();
  expect(result.current).toMatchObject({ loading: true, error: '', suggestion: null });
  await act(/* 放行最新一轮建议。 */ async () => {
    latest.finish(dto);
    expect(await latest.pending).toEqual(expected);
  });
  expect(result.current).toMatchObject({ loading: false, suggestion: expected });
});

test('卸载终止请求且不返回迟到建议', /* 模拟页面提前离开。 */ async () => {
  // result 与 unmount 分别用于发起识别及销毁会话。
  const { result, unmount } = selected();
  // old 在卸载后仍能模拟网络成功。
  const old = start(result.current);
  unmount();
  expect(old.signal.aborted).toBe(true);
  old.finish(dto);
  expect(await old.pending).toBeNull();
  expect(result.current.suggestion).toBeNull();
});
