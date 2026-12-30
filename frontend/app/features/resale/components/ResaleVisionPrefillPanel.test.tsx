// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import {
  RESALE_ASSIST_PREFILL_NOTICE,
  type ResaleVisionPrefill,
} from '../assistTypes';
import { ResaleVisionPrefillPanel } from './ResaleVisionPrefillPanel';

// PREFILL 提供四个视觉字段与三条人工提示；序列号刻意留空且缺少置信键，用于验证保守回落。
const PREFILL: ResaleVisionPrefill = {
  appearance: '银色机身，屏幕显示正常',
  suspectedDefects: '左上角疑似轻微磕碰',
  accessories: '充电器与数据线',
  serialNo: '',
  confidence: {
    appearance: 'high',
    suspectedDefects: 'medium',
    accessories: 'low',
  },
  notes: ['序列号需人工核对', '画面无法反映内部维修史'],
  isPrefillSuggestion: true,
};

// TOO_MANY_IMAGE_IDS 提供 21 个图片主键，用于验证生成前的本地张数门禁。
const TOO_MANY_IMAGE_IDS = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21];

afterEach(() => {
  /* 每个用例结束后卸载视觉预填面板，隔离本地提示与建议详情。 */
  cleanup();
});

test('尚未生成建议时只展示入口与固定说明边界', () => {
  /* 当前用例验证空建议不展示固定声明，也不产生额外状态角色。 */
  // onRequest 是尚未点击时不会被调用的生成替身。
  const onRequest = vi.fn();
  // onApply 是没有建议时不会被调用的回填替身。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={null} loading={false} error="" imageIDs={[1]} onRequest={onRequest} onApply={onApply} />);
  expect(screen.getByRole('button', { name: '生成视觉预填建议' })).not.toBeNull();
  expect(screen.queryByText(RESALE_ASSIST_PREFILL_NOTICE)).toBeNull();
  expect(screen.queryByRole('status')).toBeNull();
});

test('没有实拍图时本地提示且不请求生成', () => {
  /* 当前用例验证空图片输入在面板内被拦截。 */
  // onRequest 用于确认空图片不会进入生成流程。
  const onRequest = vi.fn();
  // onApply 是本场景不需要触发的回填替身。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={null} loading={false} error="" imageIDs={[]} onRequest={onRequest} onApply={onApply} />);
  fireEvent.click(screen.getByRole('button', { name: '生成视觉预填建议' }));
  expect(screen.getByText('请先选择实拍图再生成视觉预填建议')).not.toBeNull();
  expect(onRequest).not.toHaveBeenCalled();
});

test('实拍图超过二十张时本地拦截生成', () => {
  /* 当前用例验证超图数输入不会进入生成流程。 */
  // onRequest 用于确认超限图片不会进入生成流程。
  const onRequest = vi.fn();
  // onApply 是本场景不需要触发的回填替身。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={null} loading={false} error="" imageIDs={TOO_MANY_IMAGE_IDS} onRequest={onRequest} onApply={onApply} />);
  fireEvent.click(screen.getByRole('button', { name: '生成视觉预填建议' }));
  expect(screen.getByText('单次最多选择 20 张实拍图')).not.toBeNull();
  expect(onRequest).not.toHaveBeenCalled();
});

test('合法图片主键原样转发给生成回调', () => {
  /* 当前用例验证一次用户点击只转发当前草稿中的图片主键。 */
  // onRequest 接收当前草稿中的两张实拍图主键。
  const onRequest = vi.fn();
  // onApply 是生成入口场景不需要触发的回填替身。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={null} loading={false} error="" imageIDs={[1, 2]} onRequest={onRequest} onApply={onApply} />);
  fireEvent.click(screen.getByRole('button', { name: '生成视觉预填建议' }));
  expect(onRequest).toHaveBeenCalledTimes(1);
  expect(onRequest).toHaveBeenCalledWith([1, 2]);
});

test('生成期间禁用按钮并展示上层错误', () => {
  /* 当前用例验证在飞状态与失败原因可以同时被使用者看到。 */
  // onRequest 是生成期间不应再次触发的请求替身。
  const onRequest = vi.fn();
  // onApply 是错误场景不需要触发的回填替身。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={null} loading error="视觉服务暂不可用" imageIDs={[1]} onRequest={onRequest} onApply={onApply} />);
  // loadingButton 是显示生成中文案的入口按钮。
  const loadingButton = screen.getByRole('button', { name: '正在生成…' }) as HTMLButtonElement;
  expect(loadingButton.disabled).toBe(true);
  expect(screen.getByText('视觉服务暂不可用')).not.toBeNull();
});

test('展示四个字段、置信标签、固定声明与全部注意事项', () => {
  /* 当前用例验证建议详情完整展示，缺失序列号置信也按低处理。 */
  // onRequest 是详情展示场景不需要再次触发的生成替身。
  const onRequest = vi.fn();
  // onApply 是本用例仅用于构造属性的回填替身。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={PREFILL} loading={false} error="" imageIDs={[1]} onRequest={onRequest} onApply={onApply} />);
  expect(screen.getByText('外观')).not.toBeNull();
  expect(screen.getByText('银色机身，屏幕显示正常')).not.toBeNull();
  expect(screen.getByText('疑似瑕疵')).not.toBeNull();
  expect(screen.getByText('左上角疑似轻微磕碰')).not.toBeNull();
  expect(screen.getByText('配件')).not.toBeNull();
  expect(screen.getByText('充电器与数据线')).not.toBeNull();
  expect(screen.getByText('序列号')).not.toBeNull();
  expect(screen.getByText('未识别到，请人工填写')).not.toBeNull();
  expect(screen.getByText('置信：高')).not.toBeNull();
  expect(screen.getByText('置信：中')).not.toBeNull();
  expect(screen.getAllByText('置信：低')).toHaveLength(2);
  expect(screen.getByText(RESALE_ASSIST_PREFILL_NOTICE)).not.toBeNull();
  expect(screen.getByText('序列号需人工核对')).not.toBeNull();
  expect(screen.getByText('画面无法反映内部维修史')).not.toBeNull();
  expect(screen.queryByRole('button', { name: /通过/ })).toBeNull();
});

test('应用建议时只把同一份建议交给回填回调', () => {
  /* 当前用例验证应用操作仅转发预填对象，不发生其他提交。 */
  // onRequest 用于确认应用草稿不会再次请求生成。
  const onRequest = vi.fn();
  // onApply 接收与面板输入相同的建议对象。
  const onApply = vi.fn();
  render(<ResaleVisionPrefillPanel prefill={PREFILL} loading={false} error="" imageIDs={[1]} onRequest={onRequest} onApply={onApply} />);
  fireEvent.click(screen.getByRole('button', { name: '应用到当前草稿' }));
  expect(onApply).toHaveBeenCalledTimes(1);
  expect(onApply).toHaveBeenCalledWith(PREFILL);
  expect(onRequest).not.toHaveBeenCalled();
});
