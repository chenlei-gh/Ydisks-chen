// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import ConfirmDialog from './ConfirmDialog';

afterEach(cleanup);

describe('ConfirmDialog', /* 覆盖开合、无障碍关联、确认与取消回调。 */ () => {
  test('renders nothing while closed', /* 关闭时不渲染任何节点，不影响页面既有按钮与弹窗计数。 */ () => {
    // container 是渲染根节点，用于断言组件没有输出任何子节点。
    const { container } = render(<ConfirmDialog open={false} title="删除候选" message="删除后无法恢复。" confirmLabel="确认删除" cancelLabel="取消" onConfirm={vi.fn()} onCancel={vi.fn()} />);
    expect(container.firstChild).toBeNull();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  test('exposes the alertdialog role only and links title with message', /* 只占用 alertdialog 角色，不与页面编辑器的 dialog 角色冲突。 */ () => {
    render(<ConfirmDialog open title="删除候选" message="删除后无法恢复。" confirmLabel="确认删除" cancelLabel="取消" onConfirm={vi.fn()} onCancel={vi.fn()} />);
    // dialog 是确认框本体，用于核对标题与正文的无障碍关联。
    const dialog = screen.getByRole('alertdialog');
    expect(dialog.getAttribute('aria-modal')).toBe('true');
    expect(dialog.getAttribute('aria-labelledby')).toBe(screen.getByText('删除候选').id);
    expect(dialog.getAttribute('aria-describedby')).toBe(screen.getByText('删除后无法恢复。').id);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('reports confirmation and cancellation separately', /* 确认与取消必须走不同回调，取消不能触发确认。 */ () => {
    // onConfirm 记录用户是否确认执行动作。
    const onConfirm = vi.fn();
    // onCancel 记录用户是否放弃动作。
    const onCancel = vi.fn();
    render(<ConfirmDialog open title="删除候选" message="删除后无法恢复。" confirmLabel="确认删除" cancelLabel="取消" onConfirm={onConfirm} onCancel={onCancel} />);

    fireEvent.click(screen.getByRole('button', { name: '取消' }));
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(onConfirm).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '确认删除' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  test('keeps two instances independent when both are mounted', /* 同页两个确认框各自持有独立标识，互不串改对方的标题关联。 */ () => {
    render(
      <>
        <ConfirmDialog open title="删除候选" message="候选删除后无法恢复。" confirmLabel="确认删除候选" cancelLabel="取消" onConfirm={vi.fn()} onCancel={vi.fn()} />
        <ConfirmDialog open title="删除采购单" message="采购单删除后无法恢复。" confirmLabel="确认删除采购单" cancelLabel="取消" onConfirm={vi.fn()} onCancel={vi.fn()} />
      </>,
    );
    // dialogs 是同页两个确认框本体，用于核对各自的标题关联没有互相覆盖。
    const dialogs = screen.getAllByRole('alertdialog');
    expect(dialogs).toHaveLength(2);
    expect(dialogs[0].getAttribute('aria-labelledby')).toBe(screen.getByText('删除候选').id);
    expect(dialogs[1].getAttribute('aria-labelledby')).toBe(screen.getByText('删除采购单').id);
  });
});
