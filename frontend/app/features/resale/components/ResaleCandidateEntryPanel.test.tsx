// @vitest-environment jsdom
import React from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { ResaleCandidateEntryPanelProps } from '../assistTypes';
import { RESALE_RAW_TEXT_MAX_CHARS } from '../types';
import { ResaleCandidateEntryPanel } from './ResaleCandidateEntryPanel';

/** LibraryImageIDPickerProps 从注入组件契约推导，避免测试另写一套选图器属性。 */
type LibraryImageIDPickerProps = React.ComponentProps<NonNullable<ResaleCandidateEntryPanelProps['libraryImageIDPicker']>>;

// fakePickerSelection 是选图替身确认时回传的主键；各用例开始前会恢复为两张普通图片。
let fakePickerSelection = [101, 102];
// TOO_MANY_IMAGE_IDS 提供 21 个主键，用于验证面板在上层提交前拦截超图数输入。
const TOO_MANY_IMAGE_IDS = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21];

/** FakePicker 用两个确定性按钮模拟图片库确认与取消，不读取图片库也不发起请求。 */
const FakePicker: React.FC<LibraryImageIDPickerProps> = ({ open, onClose, onSelect }) => {
  if (!open) return null;
  // handleConfirmSelect 把当前替身主键列表交给面板，模拟用户确认选图。
  const handleConfirmSelect = (): void => {
    onSelect(fakePickerSelection);
  };
  // handleCancelSelect 只调用关闭回调，模拟用户放弃本次选择。
  const handleCancelSelect = (): void => {
    onClose();
  };
  return (
    <div>
      <button type="button" onClick={handleConfirmSelect}>确认选图</button>
      <button type="button" onClick={handleCancelSelect}>取消选图</button>
    </div>
  );
};

beforeEach(() => {
  /* 每个用例开始前恢复两张图片的默认选择，隔离超限场景的替身状态。 */
  fakePickerSelection = [101, 102];
});

afterEach(() => {
  /* 每个用例结束后卸载录入面板与选图替身，清理本地草稿。 */
  cleanup();
});

test('纯文本提交使用去除首尾空白的原文并在成功后清空', async () => {
  /* 当前用例验证纯文本提交的参数归一、图片空数组和成功清稿行为。 */
  // onSubmit 记录面板提交参数，并以成功结果模拟页面完成录入。
  const onSubmit = vi.fn();
  onSubmit.mockResolvedValue(undefined);
  // onInvalid 捕获不应发生的本地校验拦截。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.change(screen.getByLabelText('卖家原文'), { target: { value: '  iPad Pro 11 几乎全新  ' } });
  fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
  await waitFor(/* 等待异步录入成功后核对提交参数。 */ () => expect(onSubmit).toHaveBeenCalledWith('iPad Pro 11 几乎全新', []));
  await waitFor(/* 等待成功清稿后核对原文输入框。 */ () => expect((screen.getByLabelText('卖家原文') as HTMLTextAreaElement).value).toBe(''));
  expect(onInvalid).not.toHaveBeenCalled();
});

test('仅选择实拍图也能提交并在成功后清空图片', async () => {
  /* 当前用例验证原文留空时图片可独立提交，且主键顺序与选择器一致。 */
  // onSubmit 记录仅图片录入的原文与主键参数。
  const onSubmit = vi.fn();
  onSubmit.mockResolvedValue(undefined);
  // onInvalid 捕获不应触发的空内容或图片数量校验。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} libraryImageIDPicker={FakePicker} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
  fireEvent.click(screen.getByRole('button', { name: '确认选图' }));
  expect(screen.getByText('已选 2 张实拍图')).not.toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
  await waitFor(/* 等待仅图片提交完成后核对空原文与两张主键。 */ () => expect(onSubmit).toHaveBeenCalledWith('', [101, 102]));
  await waitFor(/* 等待成功清稿后核对图片张数归零。 */ () => expect(screen.getByText('已选 0 张实拍图')).not.toBeNull());
});

test('取消选图只关闭弹窗而不改变已选图片', () => {
  /* 当前用例验证再次打开选择器后取消不会覆盖此前确认的主键。 */
  // onSubmit 是本场景不需要触发的提交替身。
  const onSubmit = vi.fn();
  // onInvalid 是本场景不需要触发的校验替身。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} libraryImageIDPicker={FakePicker} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
  fireEvent.click(screen.getByRole('button', { name: '确认选图' }));
  fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
  fireEvent.click(screen.getByRole('button', { name: '取消选图' }));
  expect(screen.getByText('已选 2 张实拍图')).not.toBeNull();
  expect(screen.getByText('已选主键：101、102')).not.toBeNull();
  expect(screen.queryByRole('button', { name: '确认选图' })).toBeNull();
});

test('原文与图片均为空时只调用本地校验回调', () => {
  /* 当前用例验证全空输入被本地拦截，不产生提交。 */
  // onSubmit 用于确认空内容不会进入页面提交流程。
  const onSubmit = vi.fn();
  // onInvalid 接收全空输入的用户可见提示。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
  expect(onInvalid).toHaveBeenCalledTimes(1);
  expect(onInvalid).toHaveBeenCalledWith('请粘贴卖家的标题、描述或聊天记录，或至少选择一张实拍图');
  expect(onSubmit).not.toHaveBeenCalled();
});

test('实拍图超过二十张时拦截提交', () => {
  /* 当前用例验证即使选择器异常回传超限主键，面板也不会提交。 */
  fakePickerSelection = TOO_MANY_IMAGE_IDS;
  // onSubmit 用于确认超图数输入没有进入提交流程。
  const onSubmit = vi.fn();
  // onInvalid 接收单次图片数量上限提示。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} libraryImageIDPicker={FakePicker} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.click(screen.getByRole('button', { name: '选择实拍图' }));
  fireEvent.click(screen.getByRole('button', { name: '确认选图' }));
  fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
  expect(onInvalid).toHaveBeenCalledWith('单次最多选择 20 张实拍图');
  expect(onSubmit).not.toHaveBeenCalled();
});

test('原文超过字符上限时拦截提交', () => {
  /* 当前用例直接注入超长 textarea 值，验证本地长度校验不依赖浏览器 maxLength。 */
  // onSubmit 用于确认超长原文没有进入提交流程。
  const onSubmit = vi.fn();
  // onInvalid 接收原文上限提示。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.change(screen.getByLabelText('卖家原文'), { target: { value: '字'.repeat(RESALE_RAW_TEXT_MAX_CHARS + 1) } });
  fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
  expect(onInvalid).toHaveBeenCalledWith('候选原文超过 20000 字符上限');
  expect(onSubmit).not.toHaveBeenCalled();
});

test('提交失败时保留原文草稿且接管拒绝结果', async () => {
  /* 当前用例验证上层录入失败不会清空原文，也不会形成未接管的异步拒绝。 */
  // onSubmit 模拟页面录入失败，面板应捕获拒绝并保留草稿。
  const onSubmit = vi.fn();
  onSubmit.mockRejectedValue(new Error('录入失败'));
  // onInvalid 确认服务端失败不会被误写成本地校验提示。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} onSubmit={onSubmit} onInvalid={onInvalid} />);
  fireEvent.change(screen.getByLabelText('卖家原文'), { target: { value: '保留这段原文' } });
  fireEvent.click(screen.getByRole('button', { name: '录入并解析' }));
  await waitFor(/* 等待失败提交被面板接管后核对原文仍然保留。 */ () => expect((screen.getByLabelText('卖家原文') as HTMLTextAreaElement).value).toBe('保留这段原文'));
  expect(onSubmit).toHaveBeenCalledTimes(1);
  expect(onInvalid).not.toHaveBeenCalled();
});

test('保存期间禁用提交与选图入口', () => {
  /* 当前用例验证在飞状态同时禁用两个入口，避免重复操作。 */
  // onSubmit 是禁用场景下不应触发的提交替身。
  const onSubmit = vi.fn();
  // onInvalid 是禁用场景下不应触发的校验替身。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving libraryImageIDPicker={FakePicker} onSubmit={onSubmit} onInvalid={onInvalid} />);
  // submitButton 是显示保存中文案的主提交按钮。
  const submitButton = screen.getByRole('button', { name: '正在录入…' }) as HTMLButtonElement;
  // pickerButton 是保存期间不可打开的图片选择按钮。
  const pickerButton = screen.getByRole('button', { name: '选择实拍图' }) as HTMLButtonElement;
  expect(submitButton.disabled).toBe(true);
  expect(pickerButton.disabled).toBe(true);
});

test('未注入选图器时完全不显示选图入口', () => {
  /* 当前用例验证纯文本部署形态不会出现无效的图片选择按钮。 */
  // onSubmit 是纯文本面板提交替身。
  const onSubmit = vi.fn();
  // onInvalid 是纯文本面板校验替身。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} onSubmit={onSubmit} onInvalid={onInvalid} />);
  expect(screen.queryByRole('button', { name: '选择实拍图' })).toBeNull();
});

test('面板不渲染额外的状态角色', () => {
  /* 当前用例验证本地提示交由页面统一呈现，面板内没有状态角色竞争。 */
  // onSubmit 是本场景不需要触发的提交替身。
  const onSubmit = vi.fn();
  // onInvalid 是本场景不需要触发的校验替身。
  const onInvalid = vi.fn();
  render(<ResaleCandidateEntryPanel saving={false} onSubmit={onSubmit} onInvalid={onInvalid} />);
  expect(screen.queryByRole('status')).toBeNull();
});
