// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import StatusNotice from './StatusNotice';

afterEach(cleanup);

describe('StatusNotice', /* 覆盖空文案、语义色调与关闭入口。 */ () => {
  test('renders nothing for a blank message', /* 空文案不产生任何节点，避免空白占位。 */ () => {
    // container 是渲染根节点，用于断言组件没有输出任何子节点。
    const { container } = render(<StatusNotice message="" />);
    expect(container.firstChild).toBeNull();
  });

  test('exposes the message through the status role only', /* 提示只占用 status 角色，不与页面的 alert 横幅冲突。 */ () => {
    render(<StatusNotice message="已录入候选池" tone="success" />);
    expect(screen.getByRole('status').textContent).toContain('已录入候选池');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  test('omits the dismiss action unless a handler is given', /* 未提供关闭回调时不渲染按钮，避免出现无效入口。 */ () => {
    render(<StatusNotice message="请选择搜索账号" />);
    expect(screen.queryByRole('button')).toBeNull();
  });

  test('reports dismissal through the handler', /* 点击关闭入口把控制权交回调用方。 */ () => {
    // onDismiss 记录用户是否点击了关闭入口。
    const onDismiss = vi.fn();
    render(<StatusNotice message="行情搜索失败" tone="warning" onDismiss={onDismiss} />);
    fireEvent.click(screen.getByRole('button', { name: '知道了' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});
