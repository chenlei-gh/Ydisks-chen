// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import Sidebar from './Sidebar';

describe('Sidebar', /* 当前测试组验证全局聊天新消息状态在侧边栏中的可见标记。 */ () => {
  // vitest 默认环境为 node，不会自动注册 testing-library 的 cleanup；逐用例卸载 DOM，避免多次 render 累积导致按名称查询命中多个元素。
  afterEach(/* 当前回调清理当前用例挂载的侧边栏 DOM。 */ () => cleanup());

  test('发货模板入口位于自动化规则上方', /* 当前回调验证两个相关自动化入口保持连续且符合操作顺序。 */ () => {
    // navigationHandler 是侧边栏导航测试使用的无副作用回调。
    const navigationHandler = vi.fn();
    // logoutHandler 是侧边栏注销测试使用的无副作用回调。
    const logoutHandler = vi.fn();
    // collapseHandler 是侧边栏折叠测试使用的无副作用回调。
    const collapseHandler = vi.fn();
    // buildInfo 是渲染侧边栏所需的最小公开构建标识。
    const buildInfo = { version: 'dev', commit: 'test' };
    render(<Sidebar activeTab="dashboard" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);

    // navigationLabels 保存侧边栏按钮的可见顺序，包含业务入口和底部操作入口。
    const navigationLabels = screen.getAllByRole('button').map(/* button 是当前侧边栏中的可见按钮。 */ button => button.textContent?.trim() || '');
    expect(navigationLabels.indexOf('发货模板')).toBe(navigationLabels.indexOf('自动化规则') - 1);
  });

  test('转卖五个入口按采购台账、行情搜索、选品池、验货记录、上架草稿顺序紧邻排列', /* 当前回调验证转卖链路的导航顺序与业务阶段一致且不被其他业务入口打断。 */ () => {
    // navigationHandler 是侧边栏导航测试使用的无副作用回调。
    const navigationHandler = vi.fn();
    // logoutHandler 是侧边栏注销测试使用的无副作用回调。
    const logoutHandler = vi.fn();
    // collapseHandler 是侧边栏折叠测试使用的无副作用回调。
    const collapseHandler = vi.fn();
    // buildInfo 是渲染侧边栏所需的最小公开构建标识。
    const buildInfo = { version: 'dev', commit: 'test' };
    render(<Sidebar activeTab="resale" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);

    // navigationLabels 保存侧边栏按钮的可见顺序，包含业务入口和底部操作入口。
    const navigationLabels = screen.getAllByRole('button').map(/* button 是当前侧边栏中的可见按钮。 */ button => button.textContent?.trim() || '');
    // resaleLabels 是转卖链路五个入口在可见顺序中的位置，用于校验它们连续且顺序正确。
    const resaleLabels = ['采购台账', '行情搜索', '选品池', '验货记录', '上架草稿'].map(/* label 是转卖链路中的单个入口名称。 */ label => navigationLabels.indexOf(label));
    expect(resaleLabels.every(/* index 是单个入口在可见顺序中的位置；-1 表示入口缺失。 */ index => index >= 0)).toBe(true);
    expect(resaleLabels[1]).toBe(resaleLabels[0] + 1);
    expect(resaleLabels[2]).toBe(resaleLabels[1] + 1);
    expect(resaleLabels[3]).toBe(resaleLabels[2] + 1);
    expect(resaleLabels[4]).toBe(resaleLabels[3] + 1);
  });

  test('货源导入与直发待采购入口位于转卖分组每日简报之后且点击触发导航', /* 当前回调验证新增两个入口的位置与导航回调参数。 */ () => {
    // harness 是侧边栏渲染所需的最小回调与构建信息。
    const harness = {
      // navigationHandler 记录导航点击的目标页面标识。
      navigationHandler: vi.fn(),
      // logoutHandler 是注销测试回调。
      logoutHandler: vi.fn(),
      // collapseHandler 是折叠测试回调。
      collapseHandler: vi.fn(),
      // buildInfo 是公开构建标识。
      buildInfo: { version: 'dev', commit: 'test' },
    };
    render(<Sidebar activeTab="dashboard" collapsed={false} onToggleCollapsed={harness.collapseHandler} onNavigate={harness.navigationHandler} onLogout={harness.logoutHandler} buildInfo={harness.buildInfo} />);
    fireEvent.click(screen.getByRole('button', { name: '转卖工作台' }));

    // navigationLabels 保存可见按钮文字顺序，包含分组标题与底部按钮。
    const navigationLabels = screen.getAllByRole('button').map(/* button 是当前侧边栏中的按钮元素。 */ button => button.textContent?.trim() || '');
    expect(navigationLabels.indexOf('货源导入')).toBe(navigationLabels.indexOf('每日简报') + 1);
    expect(navigationLabels.indexOf('直发待采购')).toBe(navigationLabels.indexOf('货源导入') + 1);

    fireEvent.click(screen.getByRole('button', { name: '货源导入' }));
    expect(harness.navigationHandler).toHaveBeenLastCalledWith('resale-sourcing');
    fireEvent.click(screen.getByRole('button', { name: '直发待采购' }));
    expect(harness.navigationHandler).toHaveBeenLastCalledWith('resale-dropship');
  });

  test('未查看聊天消息时仅在在线聊天入口显示红点', /* 当前回调验证红点出现与消失不依赖页面标题状态。 */ () => {
    // navigationHandler 是侧边栏导航测试使用的无副作用回调。
    const navigationHandler = vi.fn();
    // logoutHandler 是侧边栏注销测试使用的无副作用回调。
    const logoutHandler = vi.fn();
    // collapseHandler 是侧边栏折叠测试使用的无副作用回调。
    const collapseHandler = vi.fn();
    // buildInfo 是渲染侧边栏所需的最小公开构建标识。
    const buildInfo = { version: 'dev', commit: 'test' };
    // view 保存带有新消息状态的侧边栏渲染控制器。
    const view = render(
      <Sidebar
        activeTab="dashboard"
        collapsed={false}
        onToggleCollapsed={collapseHandler}
        onNavigate={navigationHandler}
        onLogout={logoutHandler}
        buildInfo={buildInfo}
        hasUnreadChatMessage
      />,
    );
    // unreadIndicator 表示挂载在聊天图标右上角的未读提示元素。
    const unreadIndicator = screen.getByLabelText('在线聊天有未读消息');
    expect(unreadIndicator).toBeTruthy();
    expect(unreadIndicator.classList.contains('absolute')).toBe(true);
    expect(unreadIndicator.classList.contains('-right-1')).toBe(true);
    expect(unreadIndicator.classList.contains('-top-1')).toBe(true);
    expect(unreadIndicator.classList.contains('h-3')).toBe(true);
    expect(unreadIndicator.classList.contains('w-3')).toBe(true);
    view.rerender(
      <Sidebar
        activeTab="dashboard"
        collapsed={false}
        onToggleCollapsed={collapseHandler}
        onNavigate={navigationHandler}
        onLogout={logoutHandler}
        buildInfo={buildInfo}
        hasUnreadChatMessage={false}
      />,
    );
    expect(screen.queryByLabelText('在线聊天有未读消息')).toBeNull();
  });

  // createSidebarHarness 构造渲染侧边栏所需的最小无副作用回调与构建信息，供分组行为用例复用。
  const createSidebarHarness = () => ({
    // navigationHandler 记录导航入口点击，不产生任何副作用。
    navigationHandler: vi.fn(),
    // logoutHandler 记录注销按钮点击，不产生任何副作用。
    logoutHandler: vi.fn(),
    // collapseHandler 记录折叠按钮点击，不产生任何副作用。
    collapseHandler: vi.fn(),
    // buildInfo 是渲染侧边栏所需的最小公开构建标识。
    buildInfo: { version: 'dev', commit: 'test' },
  });

  test('当前页面不在转卖工作台时该分组默认收起，其余分组默认展开', /* 当前回调验证默认展开策略与各分组的使用频率一致。 */ () => {
    // navigationHandler、logoutHandler、collapseHandler 与 buildInfo 是渲染侧边栏所需的最小依赖。
    const { navigationHandler, logoutHandler, collapseHandler, buildInfo } = createSidebarHarness();
    render(<Sidebar activeTab="dashboard" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);

    expect(screen.getByRole('button', { name: '转卖工作台' }).getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByRole('button', { name: '采购台账' })).toBeNull();
    expect(screen.getByRole('button', { name: '仪表盘' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '卡密库存' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '发货模板' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '常用' }).getAttribute('aria-expanded')).toBe('true');
  });

  test('点击分组标题可手动展开或收起分组且不影响其他分组', /* 当前回调验证分组标题是独立的折叠开关。 */ () => {
    // navigationHandler、logoutHandler、collapseHandler 与 buildInfo 是渲染侧边栏所需的最小依赖。
    const { navigationHandler, logoutHandler, collapseHandler, buildInfo } = createSidebarHarness();
    render(<Sidebar activeTab="dashboard" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);

    fireEvent.click(screen.getByRole('button', { name: '转卖工作台' }));
    expect(screen.getByRole('button', { name: '采购台账' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '转卖工作台' }).getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: '转卖工作台' }));
    expect(screen.queryByRole('button', { name: '采购台账' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '商品与订单' }));
    expect(screen.queryByRole('button', { name: '卡密库存' })).toBeNull();
    expect(screen.getByRole('button', { name: '商品与订单' }).getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByRole('button', { name: '发货模板' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '商品与订单' }));
    expect(screen.getByRole('button', { name: '卡密库存' })).toBeTruthy();
    expect(navigationHandler).not.toHaveBeenCalled();
  });

  test('页面切换进入已收起分组时自动展开该分组', /* 当前回调验证默认收起的分组在页面进入后立即可见。 */ () => {
    // navigationHandler、logoutHandler、collapseHandler 与 buildInfo 是渲染侧边栏所需的最小依赖。
    const { navigationHandler, logoutHandler, collapseHandler, buildInfo } = createSidebarHarness();
    // view 保存可在不同 activeTab 之间重新渲染的侧边栏控制器。
    const view = render(<Sidebar activeTab="dashboard" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);
    expect(screen.queryByRole('button', { name: '行情搜索' })).toBeNull();

    view.rerender(<Sidebar activeTab="resale-market" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);
    expect(screen.getByRole('button', { name: '行情搜索' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('button', { name: '转卖工作台' }).getAttribute('aria-expanded')).toBe('true');
  });

  test('手动收起当前页面所在分组后，再次切换页面会重新展开该分组', /* 当前回调验证用户的手动收起不会让后续页面的入口持续隐藏。 */ () => {
    // navigationHandler、logoutHandler、collapseHandler 与 buildInfo 是渲染侧边栏所需的最小依赖。
    const { navigationHandler, logoutHandler, collapseHandler, buildInfo } = createSidebarHarness();
    // view 保存可在不同 activeTab 之间重新渲染的侧边栏控制器。
    const view = render(<Sidebar activeTab="resale" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);
    expect(screen.getByRole('button', { name: '采购台账' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '转卖工作台' }));
    expect(screen.queryByRole('button', { name: '采购台账' })).toBeNull();

    view.rerender(<Sidebar activeTab="resale-inspections" collapsed={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);
    expect(screen.getByRole('button', { name: '验货记录' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('button', { name: '转卖工作台' }).getAttribute('aria-expanded')).toBe('true');
  });

  test('窄栏模式隐藏分组标题并以图标展示全部分组入口', /* 当前回调验证折叠侧边栏时默认收起的分组仍可直达。 */ () => {
    // navigationHandler、logoutHandler、collapseHandler 与 buildInfo 是渲染侧边栏所需的最小依赖。
    const { navigationHandler, logoutHandler, collapseHandler, buildInfo } = createSidebarHarness();
    render(<Sidebar activeTab="dashboard" collapsed onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} hasUnreadChatMessage />);

    expect(screen.queryByText('常用')).toBeNull();
    expect(screen.queryByText('转卖工作台')).toBeNull();
    // marketEntry 是默认收起分组中的入口按钮，窄栏下只保留图标和悬浮提示。
    const marketEntry = screen.getByRole('button', { name: '行情搜索' });
    expect(marketEntry.getAttribute('title')).toBe('行情搜索');
    expect(marketEntry.textContent).toBe('');
    expect(screen.getByLabelText('在线聊天有未读消息')).toBeTruthy();
    // 非管理员会话共 21 个导航入口，加上折叠与退出两个底部按钮，且不存在任何分组标题按钮。
    expect(screen.getAllByRole('button')).toHaveLength(23);
  });

  test('系统与AI、运行日志和开卖就绪仅对管理员显示且位于自动化与系统分组', /* 当前回调验证管理员门控在分组结构下保持不变。 */ () => {
    // navigationHandler、logoutHandler、collapseHandler 与 buildInfo 是渲染侧边栏所需的最小依赖。
    const { navigationHandler, logoutHandler, collapseHandler, buildInfo } = createSidebarHarness();
    // view 保存可在管理员与非管理员之间重新渲染的侧边栏控制器。
    const view = render(<Sidebar activeTab="dashboard" collapsed={false} isAdmin={false} onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);
    expect(screen.queryByRole('button', { name: '系统与AI' })).toBeNull();
    expect(screen.queryByRole('button', { name: '运行日志' })).toBeNull();
    expect(screen.queryByRole('button', { name: '开卖就绪' })).toBeNull();

    view.rerender(<Sidebar activeTab="dashboard" collapsed={false} isAdmin onToggleCollapsed={collapseHandler} onNavigate={navigationHandler} onLogout={logoutHandler} buildInfo={buildInfo} />);
    // automationGroup 是“自动化与系统”分组的无障碍分组容器，用于确认管理员入口没有落入其他分组。
    const automationGroup = screen.getByRole('group', { name: '自动化与系统' });
    expect(within(automationGroup).getByRole('button', { name: '系统与AI' })).toBeTruthy();
    expect(within(automationGroup).getByRole('button', { name: '运行日志' })).toBeTruthy();
    expect(within(automationGroup).getByRole('button', { name: '开卖就绪' })).toBeTruthy();
    // 展开默认收起的转卖工作台后，全部 24 个导航入口、4 个分组标题和 2 个底部按钮应同时可见，证明管理员入口是在原有基础上追加而非替换。
    fireEvent.click(screen.getByRole('button', { name: '转卖工作台' }));
    expect(screen.getAllByRole('button')).toHaveLength(30);
  });
});
