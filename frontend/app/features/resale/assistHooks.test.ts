// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import {
  addResaleCandidateWithImages,
  adviseResalePricing,
  denoiseResaleMarketSamples,
  prefillResaleInspectionVision,
} from './assistApi';
import {
  applyVisionPrefillToDraft,
  useResaleCandidateEntry,
  useResaleMarketDenoise,
  useResalePricingAdvice,
  useResaleVisionPrefill,
} from './assistHooks';
import type {
  ResaleCandidateWithImages,
  ResaleMarketDenoise,
  ResalePricingAdvice,
  ResaleVisionPrefill,
} from './assistTypes';
import type { ResaleCandidate, ResaleInspectionDraft } from './types';

vi.mock('./assistApi', () => ({
  addResaleCandidateWithImages: vi.fn(),
  prefillResaleInspectionVision: vi.fn(),
  denoiseResaleMarketSamples: vi.fn(),
  adviseResalePricing: vi.fn(),
}));

/** Deferred 描述一个可由测试手动完成或拒绝的延迟 Promise 句柄。 */
interface Deferred<T> {
  /** promise 是等待外部手动完成的延迟结果。 */
  promise: Promise<T>;
  /** resolve 用于以给定值完成延迟结果。 */
  resolve: (value: T) => void;
  /** reject 用于以给定原因拒绝延迟结果。 */
  reject: (reason: unknown) => void;
}

/** SettledOutcome 记录一次 Promise 等待的最终落点，避免在断言前产生未处理的拒绝。 */
interface SettledOutcome<T> {
  /** ok 标识 Promise 是否以成功状态结束。 */
  ok: boolean;
  /** value 是成功时得到的值；失败时为 undefined。 */
  value: T | undefined;
  /** error 是失败时的原始原因；成功时为 undefined。 */
  error: unknown;
}

/** createDeferred 创建一个可由测试精确控制完成时机的延迟 Promise，用于模拟迟到响应与并发交错。 */
const createDeferred = <T,>(): Deferred<T> => {
  // resolveFn 保存 Promise 的完成函数，等待执行器赋值后覆盖。
  let resolveFn: (value: T) => void = () => {};
  // rejectFn 保存 Promise 的拒绝函数，等待执行器赋值后覆盖。
  let rejectFn: (reason: unknown) => void = () => {};
  // promise 是等待测试手动控制时序的延迟结果。
  const promise = new Promise<T>((resolve, reject) => /* 捕获完成与拒绝函数以便测试后续手动触发 */ {
    resolveFn = resolve;
    rejectFn = reject;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
};

/** settle 把 Promise 的成功或失败统一收拢为结果对象，绝不留下未处理拒绝。 */
const settle = <T,>(promise: Promise<T>): Promise<SettledOutcome<T>> => promise.then(
  value => /* 成功分支收集结果值 */ ({ ok: true, value, error: undefined }),
  error => /* 失败分支收集原始原因 */ ({ ok: false, value: undefined, error }),
);

/** makePrefill 构造一份字段齐全的视觉预填建议样本，字段可被单个用例覆盖。 */
const makePrefill = (overrides: Partial<ResaleVisionPrefill> = {}): ResaleVisionPrefill => ({
  appearance: '外观有轻微划痕',
  suspectedDefects: '边框疑似磕碰',
  accessories: ' 原装充电器 数据线 ',
  serialNo: ' SN-ABC-123 ',
  confidence: { appearance: 'high' },
  notes: ['请人工核对'],
  isPrefillSuggestion: true,
  ...overrides,
});

/** makeDraft 构造一份验货草稿样本，结论默认未选择，字段可被单个用例覆盖。 */
const makeDraft = (overrides: Partial<ResaleInspectionDraft> = {}): ResaleInspectionDraft => ({
  result: '',
  unboxed: false,
  accessories: '原有配件',
  serialNo: '原序列号',
  flawNote: '原有瑕疵说明',
  imageIds: [1, 2],
  inspectedAt: 1700000000,
  ...overrides,
});

/** makeAdvice 构造指定采购单的三档定价建议样本。 */
const makeAdvice = (purchaseId: number): ResalePricingAdvice => ({
  purchaseId,
  floorCents: 10000,
  listPriceCents: 13000,
  targetPriceCents: 12000,
  marketLowerCents: 11000,
  marketUpperCents: 15000,
  bandStatus: 'ok',
  notes: ['示例说明'],
});

/** makeDenoise 构造指定关键词的行情去噪结论样本。 */
const makeDenoise = (keyword: string): ResaleMarketDenoise => ({
  keyword,
  results: [],
  keptCount: 0,
  droppedCount: 0,
  degraded: false,
  degradedReason: '',
  band: { status: 'insufficient', validSamples: 0, lowerCents: 0, upperCents: 0, medianCents: 0, relativeWidthBps: 0, reason: '样本不足' },
  notes: [],
});

/** makeCandidateResult 构造带重复主键的候选录入结果样本，候选主体只保留主键用于身份断言。 */
const makeCandidateResult = (id: number): ResaleCandidateWithImages => ({
  candidate: { id } as unknown as ResaleCandidate,
  duplicateOf: [9],
});

beforeEach(() => /* 每个用例前重置全部 mock 实现与调用记录 */ {
  vi.resetAllMocks();
});

describe('applyVisionPrefillToDraft', () => /* 套件汇总该组用例的预期行为 */ {
  test('非空建议覆盖配件、序列号与疑似瑕疵，并保留结论、拆封、图片与时间', () => /* 用例断言对应契约行为 */ {
    // draft 是待合并的验货草稿，结论为空串表示尚未选择。
    const draft = makeDraft({ result: '', imageIds: [5, 6] });
    // prefill 是携带建议文本的视觉预填结果。
    const prefill = makePrefill();
    // merged 是合并后的新草稿对象。
    const merged = applyVisionPrefillToDraft(draft, prefill);
    expect(merged).not.toBe(draft);
    expect(merged.accessories).toBe('原装充电器 数据线');
    expect(merged.serialNo).toBe('SN-ABC-123');
    expect(merged.flawNote).toBe('边框疑似磕碰');
    expect(merged.result).toBe('');
    expect(merged.unboxed).toBe(false);
    expect(merged.inspectedAt).toBe(1700000000);
    expect(merged.imageIds).toEqual([5, 6]);
    expect(merged.imageIds).not.toBe(draft.imageIds);
    expect(draft.accessories).toBe('原有配件');
    expect(draft.serialNo).toBe('原序列号');
    expect(draft.flawNote).toBe('原有瑕疵说明');
  });

  test('已有不通过结论与已拆封标记在合并后原样保留', () => /* 用例断言对应契约行为 */ {
    // draft 是已选择不通过结论并标记已拆封的草稿。
    const draft = makeDraft({ result: 'fail', unboxed: true });
    // merged 是合并后的新草稿。
    const merged = applyVisionPrefillToDraft(draft, makePrefill());
    expect(merged.result).toBe('fail');
    expect(merged.unboxed).toBe(true);
  });

  test('空白建议不覆盖原草稿字段，外观建议不回填瑕疵说明', () => /* 用例断言对应契约行为 */ {
    // draft 是带有原有文本的草稿。
    const draft = makeDraft();
    // prefill 只有外观文本非空，其余建议均为空白。
    const prefill = makePrefill({ appearance: '外观完好', suspectedDefects: '   ', accessories: '', serialNo: '  ' });
    // merged 是合并后的新草稿。
    const merged = applyVisionPrefillToDraft(draft, prefill);
    expect(merged.accessories).toBe('原有配件');
    expect(merged.serialNo).toBe('原序列号');
    expect(merged.flawNote).toBe('原有瑕疵说明');
  });

  test('超长建议按对应字段上限截断', () => /* 用例断言对应契约行为 */ {
    // draft 是空白建议场景下的草稿基线。
    const draft = makeDraft();
    // longNote 是超过配件与瑕疵说明上限的文本。
    const longNote = 'a'.repeat(2001);
    // longSerial 是超过序列号上限的文本。
    const longSerial = 'b'.repeat(129);
    // merged 是截断后的新草稿。
    const merged = applyVisionPrefillToDraft(draft, makePrefill({ accessories: longNote, suspectedDefects: longNote, serialNo: longSerial }));
    expect(merged.accessories).toHaveLength(2000);
    expect(merged.flawNote).toHaveLength(2000);
    expect(merged.serialNo).toHaveLength(128);
  });
});

describe('useResaleCandidateEntry', () => /* 套件汇总该组用例的预期行为 */ {
  test('带图提交成功：原文去空白、图片数组与信号传入适配器，并返回结果副本', async () => /* 用例断言对应契约行为 */ {
    // onSuccess 是录入成功后的刷新回调记录器。
    const onSuccess = vi.fn(async () => /* 模拟刷新列表成功 */ {});
    // expected 是适配器返回的录入结果样本。
    const expected = makeCandidateResult(7);
    vi.mocked(addResaleCandidateWithImages).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(onSuccess));
    // submitPromise 保存本次提交返回的等待结果。
    let submitPromise: Promise<ResaleCandidateWithImages | null> = Promise.resolve(null);
    await act(async () => /* 发起一次带图提交并等待全部完成 */ {
      submitPromise = result.current.submit('  卖家原文  ', [11, 12]);
    });
    // outcome 是提交的最终结果。
    const outcome = await settle(submitPromise);
    expect(outcome.ok).toBe(true);
    expect(outcome.value?.candidate).toBe(expected.candidate);
    expect(outcome.value?.duplicateOf).toEqual([9]);
    expect(outcome.value?.duplicateOf).not.toBe(expected.duplicateOf);
    expect(addResaleCandidateWithImages).toHaveBeenCalledTimes(1);
    // call 是适配器收到的唯一一次调用参数。
    const call = vi.mocked(addResaleCandidateWithImages).mock.calls[0];
    expect(call[0]).toBe('卖家原文');
    expect(call[1]).toEqual([11, 12]);
    expect(call[2]?.signal?.aborted).toBe(false);
    expect(onSuccess).toHaveBeenCalledTimes(1);
    expect(result.current.saving).toBe(false);
  });

  test('纯文本提交成功：图片数组为空且不调用刷新前失败', async () => /* 用例断言对应契约行为 */ {
    // expected 是适配器返回的录入结果样本。
    const expected = makeCandidateResult(8);
    vi.mocked(addResaleCandidateWithImages).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // outcome 是纯文本提交的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 发起一次纯文本提交 */ {
      outcome = await settle(result.current.submit('只有原文', []));
    });
    expect(outcome.ok).toBe(true);
    expect(outcome.value?.candidate).toBe(expected.candidate);
    // call 是适配器收到的唯一一次调用参数。
    const call = vi.mocked(addResaleCandidateWithImages).mock.calls[0];
    expect(call[0]).toBe('只有原文');
    expect(call[1]).toEqual([]);
  });

  test('刷新回调失败不推翻已经成功的录入', async () => /* 用例断言对应契约行为 */ {
    // onSuccess 是模拟刷新列表失败的刷新回调。
    const onSuccess = vi.fn(async () => /* 模拟刷新列表失败 */ {
      throw new Error('刷新失败');
    });
    // expected 是适配器返回的录入结果样本。
    const expected = makeCandidateResult(8);
    vi.mocked(addResaleCandidateWithImages).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(onSuccess));
    // outcome 是提交的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 发起提交并等待全部完成 */ {
      outcome = await settle(result.current.submit('原文', []));
    });
    expect(outcome.ok).toBe(true);
    expect(outcome.value?.candidate).toBe(expected.candidate);
    expect(onSuccess).toHaveBeenCalledTimes(1);
    expect(result.current.saving).toBe(false);
  });

  test('原文与图片同时为空时本地拒绝且不调用适配器', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // outcome 是本地拒绝后的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 以纯空白原文与空图片发起提交 */ {
      outcome = await settle(result.current.submit('   ', []));
    });
    expect(outcome.ok).toBe(false);
    expect(outcome.error).toBeInstanceOf(Error);
    expect((outcome.error as Error).message).toBe('请粘贴卖家原文或至少选择一张实拍图');
    expect(addResaleCandidateWithImages).not.toHaveBeenCalled();
    expect(result.current.saving).toBe(false);
  });

  test('原文超过字符上限时本地拒绝且不调用适配器', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // outcome 是超长原文被拒绝后的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 以超过上限的原文发起提交 */ {
      outcome = await settle(result.current.submit('a'.repeat(20001), []));
    });
    expect(outcome.ok).toBe(false);
    expect((outcome.error as Error).message).toBe('候选原文超过长度上限');
    expect(addResaleCandidateWithImages).not.toHaveBeenCalled();
  });

  test('图片超过张数上限时本地拒绝且不调用适配器', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // imageIDs 是 21 张图片主键，超过单次上限。
    const imageIDs = Array.from({ length: 21 }, (_value, index) => /* 生成递增主键 */ index + 1);
    // outcome 是超图被拒绝后的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 以超限图片发起提交 */ {
      outcome = await settle(result.current.submit('原文', imageIDs));
    });
    expect(outcome.ok).toBe(false);
    expect((outcome.error as Error).message).toBe('单次最多选择 20 张实拍图');
    expect(addResaleCandidateWithImages).not.toHaveBeenCalled();
  });

  test('边界值：原文恰好 20000 字与恰好 20 张图片允许提交', async () => /* 用例断言对应契约行为 */ {
    // expected 是适配器返回的录入结果样本。
    const expected = makeCandidateResult(12);
    vi.mocked(addResaleCandidateWithImages).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // imageIDs 是恰好达到上限的 20 张图片主键。
    const imageIDs = Array.from({ length: 20 }, (_value, index) => /* 生成递增主键 */ index + 1);
    // outcome 是边界提交的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 以边界长度原文与图片发起提交 */ {
      outcome = await settle(result.current.submit('a'.repeat(20000), imageIDs));
    });
    expect(outcome.ok).toBe(true);
    expect(addResaleCandidateWithImages).toHaveBeenCalledTimes(1);
  });

  test('同一时刻重复触发被在飞守卫拦截，只调用一次适配器', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制首次请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleCandidateWithImages>();
    vi.mocked(addResaleCandidateWithImages).mockImplementation(() => deferred.promise);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // firstPromise 是第一次提交返回的等待结果。
    let firstPromise: Promise<ResaleCandidateWithImages | null> = Promise.resolve(null);
    // secondOutcome 是第二次提交立即得到的结果。
    let secondOutcome: ResaleCandidateWithImages | null = null;
    await act(async () => /* 同一 tick 连续发起两次提交 */ {
      firstPromise = result.current.submit('原文', []);
      secondOutcome = await result.current.submit('原文', []);
    });
    expect(secondOutcome).toBeNull();
    expect(result.current.saving).toBe(true);
    expect(addResaleCandidateWithImages).toHaveBeenCalledTimes(1);
    await act(async () => /* 完成首次请求并等待状态复位 */ {
      deferred.resolve(makeCandidateResult(3));
      await firstPromise;
    });
    expect(result.current.saving).toBe(false);
  });

  test('第一次完成后在飞槽位复位，可以再次提交', async () => /* 用例断言对应契约行为 */ {
    vi.mocked(addResaleCandidateWithImages)
      .mockResolvedValueOnce(makeCandidateResult(1))
      .mockResolvedValueOnce(makeCandidateResult(2));
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    await act(async () => /* 完成第一次提交 */ {
      await settle(result.current.submit('第一次', []));
    });
    expect(result.current.saving).toBe(false);
    // secondOutcome 是第二次提交的最终结果。
    let secondOutcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 发起第二次提交 */ {
      secondOutcome = await settle(result.current.submit('第二次', [5]));
    });
    expect(secondOutcome.ok).toBe(true);
    expect(addResaleCandidateWithImages).toHaveBeenCalledTimes(2);
    expect(result.current.saving).toBe(false);
  });

  test('适配器失败时原样抛出错误并复位 saving', async () => /* 用例断言对应契约行为 */ {
    // failure 是适配器抛出的原始失败原因。
    const failure = new Error('平台解析失败');
    vi.mocked(addResaleCandidateWithImages).mockRejectedValue(failure);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // outcome 是失败后的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 发起必然失败的提交 */ {
      outcome = await settle(result.current.submit('原文', []));
    });
    expect(outcome.ok).toBe(false);
    expect(outcome.error).toBe(failure);
    expect(result.current.saving).toBe(false);
  });

  test('超时失败原样抛出而不是当作取消返回 null', async () => /* 用例断言对应契约行为 */ {
    // timeoutError 是共享请求层超时抛出的错误。
    const timeoutError = new Error('请求超时，请稍后重试');
    vi.mocked(addResaleCandidateWithImages).mockRejectedValue(timeoutError);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // outcome 是超时失败后的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 发起必然超时的提交 */ {
      outcome = await settle(result.current.submit('原文', []));
    });
    expect(outcome.ok).toBe(false);
    expect(outcome.error).toBe(timeoutError);
    expect(result.current.saving).toBe(false);
  });

  test('卸载时中止在飞请求，取消原因使提交返回 null', async () => /* 用例断言对应契约行为 */ {
    // capturedSignal 保存适配器收到的取消信号，用于断言卸载后已中止。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(addResaleCandidateWithImages).mockImplementation((_rawText, _imageIDs, options) => {
      capturedSignal = options?.signal;
      return new Promise<ResaleCandidateWithImages>((_resolve, reject) => /* 监听外部信号中止并以取消文案拒绝 */ {
        options?.signal?.addEventListener('abort', () => /* 信号中止时以取消原因拒绝请求 */ {
          reject(new Error('请求已取消'));
        });
      });
    });
    // hook 是待测 Hook 的渲染句柄，保留 unmount 用于触发卸载清理。
    const { result, unmount } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // submitPromise 是卸载前发起的提交等待结果。
    let submitPromise: Promise<ResaleCandidateWithImages | null> = Promise.resolve(null);
    await act(async () => /* 发起提交使请求进入在飞状态 */ {
      submitPromise = result.current.submit('原文', []);
    });
    act(() => /* 卸载 Hook 触发中止在飞请求的清理 */ {
      unmount();
    });
    expect(capturedSignal?.aborted).toBe(true);
    // outcome 是取消后提交的最终结果。
    const outcome = await settle(submitPromise);
    expect(outcome.ok).toBe(true);
    expect(outcome.value).toBeNull();
  });

  test('卸载后适配器迟到成功也不写入状态，提交返回 null', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制迟到成功时机的延迟句柄。
    const deferred = createDeferred<ResaleCandidateWithImages>();
    vi.mocked(addResaleCandidateWithImages).mockImplementation(() => deferred.promise);
    // hook 是待测 Hook 的渲染句柄，保留 unmount 用于触发卸载清理。
    const { result, unmount } = renderHook(() => /* 渲染带图候选录入 Hook */ useResaleCandidateEntry(() => /* 空刷新回调 */ {}));
    // submitPromise 是卸载前发起的提交等待结果。
    let submitPromise: Promise<ResaleCandidateWithImages | null> = Promise.resolve(null);
    await act(async () => /* 发起提交使请求进入在飞状态 */ {
      submitPromise = result.current.submit('原文', [1]);
    });
    act(() => /* 卸载 Hook 触发清理 */ {
      unmount();
    });
    // outcome 是迟到响应到达后提交的最终结果。
    let outcome: SettledOutcome<ResaleCandidateWithImages | null> = { ok: false, value: undefined, error: undefined };
    await act(async () => /* 卸载后迟到成功响应到达 */ {
      deferred.resolve(makeCandidateResult(4));
      outcome = await settle(submitPromise);
    });
    expect(outcome.ok).toBe(true);
    expect(outcome.value).toBeNull();
  });
});

describe('useResaleVisionPrefill', () => /* 套件汇总该组用例的预期行为 */ {
  test('未选择采购单时写本地提示且不调用适配器', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook，采购单为空 */ useResaleVisionPrefill(null));
    await act(async () => /* 发起请求触发本地拦截 */ {
      await result.current.request([1]);
    });
    expect(result.current.error).toBe('请先选择要验货的采购单');
    expect(prefillResaleInspectionVision).not.toHaveBeenCalled();
  });

  test('实拍图为空时写本地提示且不调用适配器', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    await act(async () => /* 以空图片列表发起请求 */ {
      await result.current.request([]);
    });
    expect(result.current.error).toBe('请先选择验货实拍图再生成视觉预填建议');
    expect(prefillResaleInspectionVision).not.toHaveBeenCalled();
  });

  test('实拍图超过张数上限时写本地提示且不调用适配器', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    // imageIDs 是 21 张图片主键，超过单次上限。
    const imageIDs = Array.from({ length: 21 }, (_value, index) => /* 生成递增主键 */ index + 1);
    await act(async () => /* 以超限图片发起请求 */ {
      await result.current.request(imageIDs);
    });
    expect(result.current.error).toBe('单次最多选择 20 张验货实拍图');
    expect(prefillResaleInspectionVision).not.toHaveBeenCalled();
  });

  test('成功生成建议：参数含采购单与信号，loading 先置真后复位', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleVisionPrefill>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(prefillResaleInspectionVision).mockImplementation((_purchaseId, _imageIDs, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    // requestPromise 是本次请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起视觉预填请求 */ {
      requestPromise = result.current.request([21, 22]);
    });
    expect(result.current.loading).toBe(true);
    expect(result.current.error).toBe('');
    // expected 是延迟返回的预填建议样本。
    const expected = makePrefill();
    await act(async () => /* 让延迟请求成功返回 */ {
      deferred.resolve(expected);
      await requestPromise;
    });
    expect(result.current.loading).toBe(false);
    expect(result.current.prefill).toBe(expected);
    // call 是适配器收到的唯一一次调用参数。
    const call = vi.mocked(prefillResaleInspectionVision).mock.calls[0];
    expect(call[0]).toBe(9);
    expect(call[1]).toEqual([21, 22]);
    expect(capturedSignal?.aborted).toBe(false);
  });

  test('普通失败写入错误提示且不抛出', async () => /* 用例断言对应契约行为 */ {
    vi.mocked(prefillResaleInspectionVision).mockRejectedValue(new Error('视觉服务不可用'));
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    await act(async () => /* 发起必然失败的请求 */ {
      await result.current.request([1]);
    });
    expect(result.current.error).toBe('视觉服务不可用');
    expect(result.current.loading).toBe(false);
    expect(result.current.prefill).toBeNull();
  });

  test('非错误对象拒绝时回落默认提示文案', async () => /* 用例断言对应契约行为 */ {
    vi.mocked(prefillResaleInspectionVision).mockRejectedValue('boom');
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    await act(async () => /* 发起以字符串原因失败的请求 */ {
      await result.current.request([1]);
    });
    expect(result.current.error).toBe('视觉预填失败，请稍后重试');
    expect(result.current.loading).toBe(false);
  });

  test('超时失败写入错误提示而不是被当作取消吞掉', async () => /* 用例断言对应契约行为 */ {
    vi.mocked(prefillResaleInspectionVision).mockRejectedValue(new Error('请求超时，请稍后重试'));
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    await act(async () => /* 发起必然超时的请求 */ {
      await result.current.request([1]);
    });
    expect(result.current.error).toBe('请求超时，请稍后重试');
    expect(result.current.loading).toBe(false);
  });

  test('reset 中止在飞请求、清空建议与错误，在飞结果不再写入', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleVisionPrefill>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(prefillResaleInspectionVision).mockImplementation((_purchaseId, _imageIDs, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    // requestPromise 是本次请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起请求进入在飞状态 */ {
      requestPromise = result.current.request([1]);
    });
    act(() => /* 主动 reset 取消在飞请求 */ {
      result.current.reset();
    });
    expect(capturedSignal?.aborted).toBe(true);
    expect(result.current.loading).toBe(false);
    expect(result.current.prefill).toBeNull();
    await act(async () => /* 被取消的旧请求迟到返回 */ {
      deferred.resolve(makePrefill());
      await requestPromise;
    });
    expect(result.current.prefill).toBeNull();
    expect(result.current.error).toBe('');
  });

  test('切换采购单清空旧建议并丢弃旧采购单的迟到响应', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制旧请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleVisionPrefill>();
    // capturedSignal 保存旧请求的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(prefillResaleInspectionVision).mockImplementation((_purchaseId, _imageIDs, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄，rerender 用于切换采购单。
    const { result, rerender } = renderHook(
      (props: { /* purchaseId 是当前采购单主键 */ purchaseId: number | null }) => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(props.purchaseId),
      { initialProps: { purchaseId: 1 } },
    );
    // requestPromise 是旧采购单请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 对采购单 1 发起请求 */ {
      requestPromise = result.current.request([1]);
    });
    await act(async () => /* 切换到采购单 2 触发清理 */ {
      rerender({ purchaseId: 2 });
    });
    expect(capturedSignal?.aborted).toBe(true);
    expect(result.current.prefill).toBeNull();
    expect(result.current.loading).toBe(false);
    await act(async () => /* 采购单 1 的迟到响应到达 */ {
      deferred.resolve(makePrefill());
      await requestPromise;
    });
    expect(result.current.prefill).toBeNull();
  });

  test('已生成的建议在切换采购单后被清空', async () => /* 用例断言对应契约行为 */ {
    // expected 是采购单 1 成功返回的预填建议。
    const expected = makePrefill();
    vi.mocked(prefillResaleInspectionVision).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄，rerender 用于切换采购单。
    const { result, rerender } = renderHook(
      (props: { /* purchaseId 是当前采购单主键 */ purchaseId: number | null }) => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(props.purchaseId),
      { initialProps: { purchaseId: 1 } },
    );
    await act(async () => /* 对采购单 1 发起请求并成功 */ {
      await result.current.request([1]);
    });
    expect(result.current.prefill).toBe(expected);
    await act(async () => /* 切换到采购单 2 */ {
      rerender({ purchaseId: 2 });
    });
    expect(result.current.prefill).toBeNull();
  });

  test('连续两次请求时旧响应迟到被丢弃，且旧请求收尾不提前关闭 loading', async () => /* 用例断言对应契约行为 */ {
    // first 是控制第一次请求完成时机的延迟句柄。
    const first = createDeferred<ResaleVisionPrefill>();
    // second 是控制第二次请求完成时机的延迟句柄。
    const second = createDeferred<ResaleVisionPrefill>();
    vi.mocked(prefillResaleInspectionVision)
      .mockImplementationOnce(() => /* 第一次请求返回首个延迟结果 */ first.promise)
      .mockImplementationOnce(() => /* 第二次请求返回第二个延迟结果 */ second.promise);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    // firstPromise 是第一次请求的等待结果。
    let firstPromise: Promise<void> = Promise.resolve();
    // secondPromise 是第二次请求的等待结果。
    let secondPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 依次发起两次请求 */ {
      firstPromise = result.current.request([1]);
      secondPromise = result.current.request([2]);
    });
    await act(async () => /* 旧请求先迟到返回 */ {
      first.resolve(makePrefill({ serialNo: '旧序列号' }));
      await firstPromise;
    });
    expect(result.current.loading).toBe(true);
    expect(result.current.prefill).toBeNull();
    // latest 是最新请求返回的预填建议。
    const latest = makePrefill({ serialNo: '最新序列号' });
    await act(async () => /* 最新请求随后返回 */ {
      second.resolve(latest);
      await secondPromise;
    });
    expect(result.current.prefill).toBe(latest);
    expect(result.current.loading).toBe(false);
  });

  test('卸载时中止在飞请求，迟到响应不写入状态', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleVisionPrefill>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(prefillResaleInspectionVision).mockImplementation((_purchaseId, _imageIDs, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄，保留 unmount 用于触发卸载清理。
    const { result, unmount } = renderHook(() => /* 渲染视觉预填 Hook */ useResaleVisionPrefill(9));
    // requestPromise 是本次请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起请求进入在飞状态 */ {
      requestPromise = result.current.request([1]);
    });
    act(() => /* 卸载 Hook 触发清理 */ {
      unmount();
    });
    expect(capturedSignal?.aborted).toBe(true);
    await act(async () => /* 卸载后迟到响应到达且不产生未处理拒绝 */ {
      deferred.resolve(makePrefill());
      await requestPromise;
    });
    expect(capturedSignal?.aborted).toBe(true);
  });
});

describe('useResaleMarketDenoise', () => /* 套件汇总该组用例的预期行为 */ {
  test('空关键词与纯空白关键词被本地拦截', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    await act(async () => /* 以空关键词发起请求 */ {
      await result.current.request('');
    });
    expect(result.current.error).toBe('请先填写要校准的搜索关键词');
    await act(async () => /* 以纯空白关键词发起请求 */ {
      await result.current.request('   ');
    });
    expect(result.current.error).toBe('请先填写要校准的搜索关键词');
    expect(denoiseResaleMarketSamples).not.toHaveBeenCalled();
  });

  test('关键词超过 60 个码点被本地拦截', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    await act(async () => /* 以 61 个字符的关键词发起请求 */ {
      await result.current.request('a'.repeat(61));
    });
    expect(result.current.error).toBe('搜索关键词超过 60 字符上限');
    expect(denoiseResaleMarketSamples).not.toHaveBeenCalled();
  });

  test('关键词按 Unicode 码点计数：60 个表情符号允许提交', async () => /* 用例断言对应契约行为 */ {
    // expected 是适配器返回的去噪结论样本。
    const expected = makeDenoise('游戏机');
    vi.mocked(denoiseResaleMarketSamples).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    // keyword 是恰好 60 个码点的表情符号关键词，UTF-16 长度超过 60。
    const keyword = '🎮'.repeat(60);
    await act(async () => /* 以 60 个码点的关键词发起请求 */ {
      await result.current.request(keyword);
    });
    expect(result.current.denoise).toBe(expected);
    expect(result.current.error).toBe('');
    expect(denoiseResaleMarketSamples).toHaveBeenCalledTimes(1);
  });

  test('成功去噪：关键词去空白，limit 为 30 并携带信号', async () => /* 用例断言对应契约行为 */ {
    // expected 是适配器返回的去噪结论样本。
    const expected = makeDenoise('游戏机');
    vi.mocked(denoiseResaleMarketSamples).mockResolvedValue(expected);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    await act(async () => /* 发起一次去噪请求 */ {
      await result.current.request('  游戏机  ');
    });
    expect(result.current.denoise).toBe(expected);
    expect(result.current.error).toBe('');
    expect(result.current.loading).toBe(false);
    // call 是适配器收到的唯一一次调用参数。
    const call = vi.mocked(denoiseResaleMarketSamples).mock.calls[0];
    expect(call[0]).toBe('游戏机');
    expect(call[1]).toBe(30);
    expect(call[2]?.signal?.aborted).toBe(false);
  });

  test('普通失败、非错误对象拒绝与超时都写入错误提示且不抛出', async () => /* 用例断言对应契约行为 */ {
    vi.mocked(denoiseResaleMarketSamples)
      .mockRejectedValueOnce(new Error('去噪服务不可用'))
      .mockRejectedValueOnce('boom')
      .mockRejectedValueOnce(new Error('请求超时，请稍后重试'));
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    await act(async () => /* 第一次请求以普通错误失败 */ {
      await result.current.request('游戏机');
    });
    expect(result.current.error).toBe('去噪服务不可用');
    expect(result.current.loading).toBe(false);
    await act(async () => /* 第二次请求以非错误对象失败 */ {
      await result.current.request('游戏机');
    });
    expect(result.current.error).toBe('行情去噪失败，请稍后重试');
    expect(result.current.loading).toBe(false);
    await act(async () => /* 第三次请求超时失败 */ {
      await result.current.request('游戏机');
    });
    expect(result.current.error).toBe('请求超时，请稍后重试');
    expect(result.current.loading).toBe(false);
  });

  test('reset 中止在飞请求、清空结论与错误，在飞结果不再写入', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleMarketDenoise>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(denoiseResaleMarketSamples).mockImplementation((_keyword, _limit, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    // requestPromise 是本次请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起请求进入在飞状态 */ {
      requestPromise = result.current.request('游戏机');
    });
    expect(result.current.loading).toBe(true);
    act(() => /* 主动 reset 取消在飞请求 */ {
      result.current.reset();
    });
    expect(capturedSignal?.aborted).toBe(true);
    expect(result.current.loading).toBe(false);
    expect(result.current.denoise).toBeNull();
    await act(async () => /* 被取消的旧请求迟到返回 */ {
      deferred.resolve(makeDenoise('游戏机'));
      await requestPromise;
    });
    expect(result.current.denoise).toBeNull();
    expect(result.current.error).toBe('');
  });

  test('连续两次请求时旧响应迟到被丢弃，且旧请求收尾不提前关闭 loading', async () => /* 用例断言对应契约行为 */ {
    // first 是控制第一次请求完成时机的延迟句柄。
    const first = createDeferred<ResaleMarketDenoise>();
    // second 是控制第二次请求完成时机的延迟句柄。
    const second = createDeferred<ResaleMarketDenoise>();
    vi.mocked(denoiseResaleMarketSamples)
      .mockImplementationOnce(() => /* 第一次请求返回首个延迟结果 */ first.promise)
      .mockImplementationOnce(() => /* 第二次请求返回第二个延迟结果 */ second.promise);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    // firstPromise 是第一次请求的等待结果。
    let firstPromise: Promise<void> = Promise.resolve();
    // secondPromise 是第二次请求的等待结果。
    let secondPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 依次发起两次请求 */ {
      firstPromise = result.current.request('旧关键词');
      secondPromise = result.current.request('新关键词');
    });
    await act(async () => /* 旧请求先迟到返回 */ {
      first.resolve(makeDenoise('旧关键词'));
      await firstPromise;
    });
    expect(result.current.loading).toBe(true);
    expect(result.current.denoise).toBeNull();
    // latest 是最新请求返回的去噪结论。
    const latest = makeDenoise('新关键词');
    await act(async () => /* 最新请求随后返回 */ {
      second.resolve(latest);
      await secondPromise;
    });
    expect(result.current.denoise).toBe(latest);
    expect(result.current.loading).toBe(false);
  });

  test('卸载时中止在飞请求，迟到响应不写入状态', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResaleMarketDenoise>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(denoiseResaleMarketSamples).mockImplementation((_keyword, _limit, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄，保留 unmount 用于触发卸载清理。
    const { result, unmount } = renderHook(() => /* 渲染行情去噪 Hook */ useResaleMarketDenoise());
    // requestPromise 是本次请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起请求进入在飞状态 */ {
      requestPromise = result.current.request('游戏机');
    });
    act(() => /* 卸载 Hook 触发清理 */ {
      unmount();
    });
    expect(capturedSignal?.aborted).toBe(true);
    await act(async () => /* 卸载后迟到响应到达且不产生未处理拒绝 */ {
      deferred.resolve(makeDenoise('游戏机'));
      await requestPromise;
    });
    expect(capturedSignal?.aborted).toBe(true);
  });
});

describe('useResalePricingAdvice', () => /* 套件汇总该组用例的预期行为 */ {
  test('无效采购单主键写入对应错误且不发请求', async () => /* 用例断言对应契约行为 */ {
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    await act(async () => /* 分别以零、负数与小数主键发起请求 */ {
      await result.current.request(0);
      await result.current.request(-3);
      await result.current.request(1.5);
    });
    expect(result.current.errorByPurchase[0]).toBe('采购单主键无效');
    expect(result.current.errorByPurchase[-3]).toBe('采购单主键无效');
    expect(result.current.errorByPurchase[1.5]).toBe('采购单主键无效');
    expect(adviseResalePricing).not.toHaveBeenCalled();
  });

  test('单采购单成功：loading 先置真后复位并写入建议', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResalePricingAdvice>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(adviseResalePricing).mockImplementation((_purchaseId, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    // requestPromise 是本次请求的等待结果。
    let requestPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起定价建议请求 */ {
      requestPromise = result.current.request(5);
    });
    expect(result.current.loadingByPurchase[5]).toBe(true);
    // expected 是延迟返回的定价建议样本。
    const expected = makeAdvice(5);
    await act(async () => /* 让延迟请求成功返回 */ {
      deferred.resolve(expected);
      await requestPromise;
    });
    expect(result.current.loadingByPurchase[5]).toBe(false);
    expect(result.current.adviceByPurchase[5]).toBe(expected);
    expect(result.current.errorByPurchase[5]).toBeUndefined();
    // call 是适配器收到的唯一一次调用参数。
    const call = vi.mocked(adviseResalePricing).mock.calls[0];
    expect(call[0]).toBe(5);
    expect(capturedSignal?.aborted).toBe(false);
  });

  test('同一采购单在飞时重复触发被忽略，不中止已有请求', async () => /* 用例断言对应契约行为 */ {
    // deferred 是控制请求完成时机的延迟句柄。
    const deferred = createDeferred<ResalePricingAdvice>();
    // capturedSignal 保存适配器收到的取消信号。
    let capturedSignal: AbortSignal | undefined;
    vi.mocked(adviseResalePricing).mockImplementation((_purchaseId, options) => {
      capturedSignal = options?.signal;
      return deferred.promise;
    });
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    // firstPromise 是第一次请求的等待结果。
    let firstPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 对同一采购单连续触发两次 */ {
      firstPromise = result.current.request(5);
      await result.current.request(5);
    });
    expect(adviseResalePricing).toHaveBeenCalledTimes(1);
    expect(capturedSignal?.aborted).toBe(false);
    await act(async () => /* 完成唯一一次在飞请求 */ {
      deferred.resolve(makeAdvice(5));
      await firstPromise;
    });
    expect(result.current.adviceByPurchase[5]?.purchaseId).toBe(5);
    expect(result.current.loadingByPurchase[5]).toBe(false);
  });

  test('不同采购单并发请求互不影响，各自独立成功或失败', async () => /* 用例断言对应契约行为 */ {
    // okDeferred 是控制采购单 1 成功时机的延迟句柄。
    const okDeferred = createDeferred<ResalePricingAdvice>();
    // failDeferred 是控制采购单 2 失败时机的延迟句柄。
    const failDeferred = createDeferred<ResalePricingAdvice>();
    vi.mocked(adviseResalePricing)
      .mockImplementationOnce(() => /* 采购单 1 返回成功延迟结果 */ okDeferred.promise)
      .mockImplementationOnce(() => /* 采购单 2 返回失败延迟结果 */ failDeferred.promise);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    // okPromise 是采购单 1 请求的等待结果。
    let okPromise: Promise<void> = Promise.resolve();
    // failPromise 是采购单 2 请求的等待结果。
    let failPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 同时为两张采购单发起请求 */ {
      okPromise = result.current.request(1);
      failPromise = result.current.request(2);
    });
    expect(result.current.loadingByPurchase[1]).toBe(true);
    expect(result.current.loadingByPurchase[2]).toBe(true);
    // advice 是采购单 1 成功返回的定价建议。
    const advice = makeAdvice(1);
    await act(async () => /* 采购单 1 成功而采购单 2 失败 */ {
      okDeferred.resolve(advice);
      failDeferred.reject(new Error('行情缺失'));
      await okPromise;
      await failPromise;
    });
    expect(result.current.adviceByPurchase[1]).toBe(advice);
    expect(result.current.adviceByPurchase[2]).toBeUndefined();
    expect(result.current.errorByPurchase[1]).toBeUndefined();
    expect(result.current.errorByPurchase[2]).toBe('行情缺失');
    expect(result.current.loadingByPurchase[1]).toBe(false);
    expect(result.current.loadingByPurchase[2]).toBe(false);
  });

  test('失败只写对应采购单的错误，非错误对象拒绝回落默认文案', async () => /* 用例断言对应契约行为 */ {
    vi.mocked(adviseResalePricing).mockRejectedValueOnce('boom');
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    await act(async () => /* 对采购单 3 发起必然失败的请求 */ {
      await result.current.request(3);
    });
    expect(result.current.errorByPurchase[3]).toBe('定价建议失败，请稍后重试');
    expect(result.current.loadingByPurchase[3]).toBe(false);
    expect(result.current.adviceByPurchase[3]).toBeUndefined();
  });

  test('重试进行中即清除该采购单旧错误，成功后写入新建议', async () => /* 用例断言对应契约行为 */ {
    // retryDeferred 是控制重试请求完成时机的延迟句柄。
    const retryDeferred = createDeferred<ResalePricingAdvice>();
    vi.mocked(adviseResalePricing)
      .mockRejectedValueOnce(new Error('行情缺失'))
      .mockImplementationOnce(() => retryDeferred.promise);
    // hook 是待测 Hook 的渲染句柄。
    const { result } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    await act(async () => /* 第一次请求失败 */ {
      await result.current.request(7);
    });
    expect(result.current.errorByPurchase[7]).toBe('行情缺失');
    // retryPromise 是重试请求的等待结果。
    let retryPromise: Promise<void> = Promise.resolve();
    await act(async () => /* 发起重试请求 */ {
      retryPromise = result.current.request(7);
    });
    expect(result.current.errorByPurchase[7]).toBeUndefined();
    expect(result.current.loadingByPurchase[7]).toBe(true);
    // expected 是重试成功返回的定价建议。
    const expected = makeAdvice(7);
    await act(async () => /* 重试成功返回 */ {
      retryDeferred.resolve(expected);
      await retryPromise;
    });
    expect(result.current.adviceByPurchase[7]).toBe(expected);
    expect(result.current.errorByPurchase[7]).toBeUndefined();
    expect(result.current.loadingByPurchase[7]).toBe(false);
  });

  test('卸载时中止全部在飞请求，迟到响应不写入状态', async () => /* 用例断言对应契约行为 */ {
    // deferredA 是控制采购单 1 完成时机的延迟句柄。
    const deferredA = createDeferred<ResalePricingAdvice>();
    // deferredB 是控制采购单 2 完成时机的延迟句柄。
    const deferredB = createDeferred<ResalePricingAdvice>();
    // signals 保存适配器收到的全部取消信号，便于断言卸载时全部中止。
    const signals: Array<AbortSignal | undefined> = [];
    vi.mocked(adviseResalePricing)
      .mockImplementationOnce((_purchaseId, options) => /* 记录首个信号并返回采购单 1 的延迟结果 */ {
        signals.push(options?.signal);
        return deferredA.promise;
      })
      .mockImplementationOnce((_purchaseId, options) => /* 记录第二个信号并返回采购单 2 的延迟结果 */ {
        signals.push(options?.signal);
        return deferredB.promise;
      });
    // hook 是待测 Hook 的渲染句柄，保留 unmount 用于触发卸载清理。
    const { result, unmount } = renderHook(() => /* 渲染定价建议 Hook */ useResalePricingAdvice());
    // promiseA 是采购单 1 请求的等待结果。
    let promiseA: Promise<void> = Promise.resolve();
    // promiseB 是采购单 2 请求的等待结果。
    let promiseB: Promise<void> = Promise.resolve();
    await act(async () => /* 同时发起两张采购单的请求 */ {
      promiseA = result.current.request(1);
      promiseB = result.current.request(2);
    });
    act(() => /* 卸载 Hook 触发全部中止清理 */ {
      unmount();
    });
    expect(signals).toHaveLength(2);
    expect(signals[0]?.aborted).toBe(true);
    expect(signals[1]?.aborted).toBe(true);
    await act(async () => /* 卸载后两条迟到响应到达且不产生未处理拒绝 */ {
      deferredA.resolve(makeAdvice(1));
      deferredB.resolve(makeAdvice(2));
      await promiseA;
      await promiseB;
    });
    expect(signals[0]?.aborted).toBe(true);
    expect(signals[1]?.aborted).toBe(true);
  });
});
