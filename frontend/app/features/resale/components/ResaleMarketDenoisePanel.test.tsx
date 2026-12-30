// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import {
  RESALE_ASSIST_CONFORMAL_NOTICE,
  type ResaleConformalBandStatus,
  type ResaleMarketDenoise,
} from '../assistTypes';
import type { ResaleMarketSample } from '../types';
import { ResaleMarketDenoisePanel } from './ResaleMarketDenoisePanel';

// MARKET_SAMPLE 提供完整的本地行情样本字段，测试只覆盖展示，不读取或修改真实样本。
const MARKET_SAMPLE: ResaleMarketSample = {
  id: 1,
  keyword: 'iPad Pro',
  category: '平板电脑',
  itemId: 'item-1',
  title: '保留成色良好主机',
  price: '1234.56',
  shipping: '0.00',
  freeShipping: true,
  wantCount: 12,
  soldCount: 3,
  conditionText: '几乎全新',
  sellerId: 'seller-public-id',
  detailUrl: 'https://example.invalid/item-1',
  imageUrl: 'https://example.invalid/item-1.jpg',
  sampledAt: 1700000000,
  createdAt: 1700000001,
};

// OK_DENOISE 提供可采信区间、一条保留样本与一条缺价剔除样本，覆盖完整结果展示。
const OK_DENOISE: ResaleMarketDenoise = {
  keyword: 'iPad Pro',
  results: [
    { sample: MARKET_SAMPLE, keep: true, reason: '' },
    {
      sample: { ...MARKET_SAMPLE, id: 2, itemId: 'item-2', title: '剔除单独出售充电头', price: '0.00' },
      keep: false,
      reason: '配件/壳膜',
    },
  ],
  keptCount: 1,
  droppedCount: 1,
  degraded: false,
  degradedReason: '',
  band: {
    status: 'ok',
    validSamples: 1,
    lowerCents: 123456,
    upperCents: 150000,
    medianCents: 130000,
    relativeWidthBps: 2000,
    reason: '',
  },
  notes: ['仅使用本地已落库样本', '区间仅供人工核对'],
};

/** denoiseWithStatus 构造指定拒答状态的零金额区间，验证面板不会把占位零值展示成价格。 */
const denoiseWithStatus = (status: ResaleConformalBandStatus): ResaleMarketDenoise => ({
  keyword: 'iPad Pro',
  results: [],
  keptCount: 0,
  droppedCount: 0,
  degraded: false,
  degradedReason: '',
  band: {
    status,
    validSamples: 0,
    lowerCents: 0,
    upperCents: 0,
    medianCents: 0,
    relativeWidthBps: 0,
    reason: '有效样本不足，无法输出保守区间',
  },
  notes: ['本次仅展示拒答原因'],
});

afterEach(() => {
  /* 每个用例结束后卸载去噪面板，清理关键词校验提示。 */
  cleanup();
});

test('空关键词与纯空白关键词都在本地拦截', () => {
  /* 当前用例逐一验证两种空白输入不会触发去噪请求。 */
  // onRequest 用于确认全部空白关键词均未进入上层流程。
  const onRequest = vi.fn();
  for (const /* keyword 是当前待验证的空白关键词。 */ keyword of ['', '   ']) {
    // view 是当前空白关键词对应的独立渲染结果，断言后立即卸载。
    const view = render(<ResaleMarketDenoisePanel keyword={keyword} denoise={null} loading={false} error="" onRequest={onRequest} />);
    fireEvent.click(screen.getByRole('button', { name: '去噪校准' }));
    expect(screen.getByText('请先填写要校准的搜索关键词')).not.toBeNull();
    view.unmount();
  }
  expect(onRequest).not.toHaveBeenCalled();
});

test('关键词超过六十字符时在本地拦截', () => {
  /* 当前用例验证超长关键词不会触发去噪请求。 */
  // onRequest 用于确认超长关键词没有进入上层流程。
  const onRequest = vi.fn();
  render(<ResaleMarketDenoisePanel keyword={'词'.repeat(61)} denoise={null} loading={false} error="" onRequest={onRequest} />);
  fireEvent.click(screen.getByRole('button', { name: '去噪校准' }));
  expect(screen.getByText('搜索关键词超过 60 字符上限')).not.toBeNull();
  expect(onRequest).not.toHaveBeenCalled();
});

test('合法关键词点击后只调用一次去噪回调', () => {
  /* 当前用例验证关键词校验通过后由用户操作触发一次回调。 */
  // onRequest 记录合法关键词对应的用户去噪操作。
  const onRequest = vi.fn();
  render(<ResaleMarketDenoisePanel keyword="  iPad Pro  " denoise={null} loading={false} error="" onRequest={onRequest} />);
  fireEvent.click(screen.getByRole('button', { name: '去噪校准' }));
  expect(onRequest).toHaveBeenCalledTimes(1);
  expect(screen.getByText('校准关键词：iPad Pro')).not.toBeNull();
});

test('校准期间禁用按钮并展示上层错误', () => {
  /* 当前用例验证在飞状态与失败原因展示，且面板没有额外状态角色。 */
  // onRequest 是校准期间不应再次触发的请求替身。
  const onRequest = vi.fn();
  render(<ResaleMarketDenoisePanel keyword="iPad Pro" denoise={null} loading error="去噪服务暂不可用" onRequest={onRequest} />);
  // loadingButton 是显示校准中文案的入口按钮。
  const loadingButton = screen.getByRole('button', { name: '正在校准…' }) as HTMLButtonElement;
  expect(loadingButton.disabled).toBe(true);
  expect(screen.getByText('去噪服务暂不可用')).not.toBeNull();
  expect(screen.queryByRole('status')).toBeNull();
});

test('可采信区间展示整数分金额、宽度、样本判定与说明', () => {
  /* 当前用例验证完整去噪结果及分值转元没有浮点误差。 */
  // onRequest 是结果展示场景不需要再次触发的请求替身。
  const onRequest = vi.fn();
  render(<ResaleMarketDenoisePanel keyword="iPad Pro" denoise={OK_DENOISE} loading={false} error="" onRequest={onRequest} />);
  // resultHeading 是包含本次关键词与保留、剔除条数的结果标题。
  const resultHeading = screen.getByRole('heading', { name: /去噪结果/ });
  expect(resultHeading.textContent).toBe('关键词「iPad Pro」去噪结果：保留 1 条，剔除 1 条');
  expect(screen.getByText(RESALE_ASSIST_CONFORMAL_NOTICE)).not.toBeNull();
  expect(screen.getByText('结论：可采信')).not.toBeNull();
  expect(screen.getByText('有效样本：1 条')).not.toBeNull();
  expect(screen.getByText('下界：¥1234.56')).not.toBeNull();
  expect(screen.getByText('中位价：¥1300.00')).not.toBeNull();
  expect(screen.getByText('上界：¥1500.00')).not.toBeNull();
  expect(screen.getByText('相对宽度：20.00%')).not.toBeNull();
  expect(screen.getByText('保留成色良好主机')).not.toBeNull();
  expect(screen.getByText('剔除单独出售充电头')).not.toBeNull();
  expect(screen.getByText('保留')).not.toBeNull();
  expect(screen.getByText('剔除')).not.toBeNull();
  expect(screen.getByText('原因：配件/壳膜')).not.toBeNull();
  expect(screen.getByText('平台未给价')).not.toBeNull();
  expect(screen.getByText('仅使用本地已落库样本')).not.toBeNull();
  expect(screen.getByText('区间仅供人工核对')).not.toBeNull();
});

test('全部非可采信状态只展示拒答原因而不展示零元金额', () => {
  /* 当前用例逐一验证样本不足、置信过低和全噪声状态都隐藏占位金额。 */
  // onRequest 是拒答结果展示场景不需要再次触发的请求替身。
  const onRequest = vi.fn();
  for (const /* status 是当前待验证的保守区间拒答状态。 */ status of ['insufficient', 'low_confidence', 'all_noise'] as const) {
    // view 是当前拒答状态的独立渲染结果，断言后立即卸载。
    const view = render(<ResaleMarketDenoisePanel keyword="iPad Pro" denoise={denoiseWithStatus(status)} loading={false} error="" onRequest={onRequest} />);
    expect(screen.getByText('拒答原因：有效样本不足，无法输出保守区间')).not.toBeNull();
    expect(screen.queryByText(/¥0\.00/)).toBeNull();
    view.unmount();
  }
});

test('确定性规则降级时展示原因与全部说明', () => {
  /* 当前用例验证模型不可用时的降级事实不会被隐藏。 */
  // onRequest 是降级结果展示场景不需要再次触发的请求替身。
  const onRequest = vi.fn();
  // degradedDenoise 在可采信结果上补充模型不可用原因与降级说明。
  const degradedDenoise: ResaleMarketDenoise = {
    ...OK_DENOISE,
    degraded: true,
    degradedReason: '模型不可用，已按本地规则完成',
    notes: ['模型调用失败，本次为规则降级', '请人工复核剔除项'],
  };
  render(<ResaleMarketDenoisePanel keyword="iPad Pro" denoise={degradedDenoise} loading={false} error="" onRequest={onRequest} />);
  expect(screen.getByText('已使用确定性规则降级（非模型判定）')).not.toBeNull();
  expect(screen.getByText('模型不可用，已按本地规则完成')).not.toBeNull();
  expect(screen.getByText('模型调用失败，本次为规则降级')).not.toBeNull();
  expect(screen.getByText('请人工复核剔除项')).not.toBeNull();
});
