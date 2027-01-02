import React, { useState } from 'react';
import {
  Bell, Box, ChevronDown, ChevronLeft, ChevronRight, ClipboardCheck, ClipboardList, Coins, CreditCard, FileStack, Library, LayoutDashboard, Package, PackageCheck, Receipt, Repeat, Search,
  GitCommitHorizontal, LogOut, MessageCircleMore, ScrollText, Settings, ShoppingBag, TrendingUp, Truck, Users, Zap,
} from 'lucide-react';
import type { LucideIcon } from 'lucide-react';
import { YdisksBrandIcon } from './YdisksLogo';

// SidebarBuildInfo 描述应用壳传递给侧边栏的公开构建版本信息。
export interface SidebarBuildInfo {
  // version 是当前服务构建版本，只用于界面展示。
  version: string;
  // commit 是当前服务构建提交标识，只用于界面展示。
  commit: string;
}

// SidebarProps 描述侧边栏所需的导航和会话回调。
interface SidebarProps {
  /** activeTab 表示当前Tab。 */ activeTab: string;
  /** isAdmin 表示当前用户是否为管理员。 */ isAdmin?: boolean;
  /** collapsed 表示侧边栏是否折叠。 */ collapsed: boolean;
  /** onToggleCollapsed 表示切换侧边栏折叠状态的回调。 */ onToggleCollapsed: () => void;
  /** onNavigate 表示切换主导航页面的回调。 */ onNavigate: (tab: string) => void;
  /** onLogout 表示注销当前会话的回调。 */ onLogout: () => void;
  /** buildInfo 是由应用壳加载并传入的公开构建版本信息。 */ buildInfo: SidebarBuildInfo;
  /** hasUnreadChatMessage 表示在线聊天入口是否仍有未读消息，需要展示红点。 */ hasUnreadChatMessage?: boolean;
}

// SidebarNavItem 描述侧边栏中的一个导航入口。
interface SidebarNavItem {
  // id 是与应用壳 activeTab 及路由表一一对应的稳定入口标识，路由同步测试会直接读取该字段的字面量。
  id: string;
  // icon 是入口的图标组件；窄栏模式下它是用户识别入口的唯一视觉信息。
  icon: LucideIcon;
  // label 是入口显示名称，同时充当按钮的无障碍名称和窄栏模式下的悬浮提示。
  label: string;
}

// SidebarNavGroup 描述一个可折叠的导航分组。
interface SidebarNavGroup {
  // key 是分组在展开状态表中的稳定键；刻意不命名为 id，避免被路由同步测试的正则误读为路由标识。
  key: string;
  // label 是分组标题文字；窄栏模式下不渲染标题。
  label: string;
  // defaultExpanded 表示当前页面不在本组且用户未手动操作时，分组是否默认展开。
  defaultExpanded: boolean;
  // items 是本组内的导航入口，数组顺序即界面展示顺序。
  items: SidebarNavItem[];
}

// Sidebar 渲染应用侧边栏：导航入口按业务域聚合为可折叠分组，页面切换后自动展开所在分组；窄栏模式下退化为纯图标直达。
const Sidebar: React.FC<SidebarProps> = ({
  activeTab, isAdmin = false, collapsed, onToggleCollapsed, onNavigate, onLogout, buildInfo, hasUnreadChatMessage = false,
}) => {
  // navGroups 按业务域聚合全部导航入口，数组顺序即界面顺序；管理员专属入口沿用 isAdmin 条件展开注入，非管理员会话不会渲染它们。
  const navGroups: SidebarNavGroup[] = [
    {
      key: 'common',
      label: '常用',
      defaultExpanded: true,
      items: [
        { id: 'dashboard', icon: LayoutDashboard, label: '仪表盘' },
        { id: 'accounts', icon: Users, label: '账号管理' },
        { id: 'chat', icon: MessageCircleMore, label: '在线聊天' },
        { id: 'library', icon: Library, label: '本地资源库' },
      ],
    },
    {
      // 转卖工作台入口最多且使用频率低于日常入口，默认收起以缩短首屏导航；页面进入本组时再自动展开。
      key: 'resale-workbench',
      label: '转卖工作台',
      defaultExpanded: false,
      items: [
        { id: 'resale', icon: Repeat, label: '采购台账' },
        { id: 'resale-market', icon: Search, label: '行情搜索' },
        { id: 'resale-candidates', icon: ClipboardList, label: '选品池' },
        { id: 'resale-inspections', icon: ClipboardCheck, label: '验货记录' },
        { id: 'resale-drafts', icon: PackageCheck, label: '上架草稿' },
        { id: 'resale-sales', icon: Receipt, label: '成交与退货' },
        { id: 'resale-profits', icon: Coins, label: '毛利与压货' },
        { id: 'resale-daily-brief', icon: ScrollText, label: '每日简报' },
        { id: 'resale-sourcing', icon: Package, label: '货源导入' },
        { id: 'resale-dropship', icon: Truck, label: '直发待采购' },
      ],
    },
    {
      key: 'goods-orders',
      label: '商品与订单',
      defaultExpanded: true,
      items: [
        { id: 'cards', icon: CreditCard, label: '卡密库存' },
        { id: 'items', icon: Box, label: '商品列表' },
        { id: 'orders', icon: ShoppingBag, label: '订单管理' },
        { id: 'sales', icon: TrendingUp, label: '销售统计' },
      ],
    },
    {
      key: 'automation-system',
      label: '自动化与系统',
      defaultExpanded: true,
      items: [
        { id: 'delivery-templates', icon: FileStack, label: '发货模板' },
        { id: 'rules', icon: Zap, label: '自动化规则' },
        { id: 'notifications', icon: Bell, label: '通知设置' },
        ...(isAdmin ? [{ id: 'settings', icon: Settings, label: '系统与AI' }, { id: 'logs', icon: ScrollText, label: '运行日志' }] : []),
        // 开卖就绪入口只在管理员会话下出现：自检会暴露账号与配置事实，服务端三个 readiness 端点同样只挂管理员组。
        ...(isAdmin ? [{ id: 'readiness', icon: ClipboardCheck, label: '开卖就绪' }] : []),
      ],
    },
  ];
  // activeGroupKey 是当前 activeTab 所属分组的键；页面不属于任何分组时为 undefined，此时不触发自动展开。
  const activeGroupKey = navGroups.find(/* group 是当前检查是否包含活动页面的分组。 */ group => group.items.some(/* item 是分组内与 activeTab 比对的导航入口。 */ item => item.id === activeTab))?.key;
  // expandedOverrides 记录各分组被显式设定的展开状态，键为分组键；未记录的分组沿用 defaultExpanded。惰性初始化只执行一次：把活动页面所在分组标记为展开，保证直接进入默认收起的分组时入口立即可见。
  const [expandedOverrides, setExpandedOverrides] = useState<Record<string, boolean>>(() => (activeGroupKey === undefined ? {} : { [activeGroupKey]: true }));
  // syncedActiveTab 保存最近一次同步到展开表的 activeTab，用于在渲染期间识别页面切换，而不是等副作用提交后再补一次展开。
  const [syncedActiveTab, setSyncedActiveTab] = useState(activeTab);
  if (syncedActiveTab !== activeTab) {
    setSyncedActiveTab(activeTab);
    if (activeGroupKey !== undefined) {
      // 页面切换后强制展开新页面所在分组，覆盖用户此前对该分组的手动收起，避免当前页面入口被折叠隐藏；其他分组的用户设置保持不变。
      setExpandedOverrides(/* previous 是上一次渲染的分组展开覆盖表。 */ previous => ({ ...previous, [activeGroupKey]: true }));
    }
  }
  // displayVersion 显示版本号。
  const displayVersion = /^\d+\.\d+\.\d+$/.test(buildInfo.version)
    ? `v${buildInfo.version}`
    : buildInfo.version;

  return (
    <aside className={`fixed inset-y-0 left-0 z-20 flex flex-col border-r border-slate-200/70 bg-white/90 shadow-sidebar backdrop-blur-xl transition-[width] duration-300 ${collapsed ? 'w-16' : 'w-64'}`}>
      <div className={`flex h-20 items-center border-b border-slate-100 ${collapsed ? 'justify-center px-2' : 'gap-3 px-5'}`}>
        <YdisksBrandIcon sizeClass="h-10 w-10" />
        {!collapsed && (
          <div className="min-w-0 leading-tight">
            <div className="truncate text-base font-black tracking-tight text-slate-950">闲鱼智控</div>
            <div className="mt-1 text-[10px] font-extrabold uppercase tracking-[0.22em] text-brand">Operations</div>
          </div>
        )}
      </div>

      <nav className={`flex-1 overflow-y-auto pt-5 ${collapsed ? 'px-2' : 'px-3'}`} aria-label="主导航">
        {navGroups.map(/* group 是当前渲染的导航分组；groupIndex 用于判断是否为首个分组，决定窄栏下是否绘制分隔线。 */ (group, groupIndex) => {
          // expanded 表示展开模式下该分组当前是否展开；用户显式设置优先于分组的默认策略。
          const expanded = expandedOverrides[group.key] ?? group.defaultExpanded;
          // groupClassName 是分组容器样式：窄栏下用分隔线和上下留白区分分组，展开模式下用底部外边距区分。
          const groupClassName = collapsed
            ? `py-1.5 ${groupIndex > 0 ? 'border-t border-slate-100' : ''}`
            : 'mb-3';
          return (
            <div key={group.key} role="group" aria-label={group.label} className={groupClassName}>
              {!collapsed && (
                <button
                  type="button"
                  aria-expanded={expanded}
                  onClick={/* 用户点击分组标题时反转该分组的展开状态，其他分组不受影响。 */ () => setExpandedOverrides(/* previous 是上一次渲染的分组展开覆盖表，按其中记录或默认策略取反。 */ previous => ({ ...previous, [group.key]: !(previous[group.key] ?? group.defaultExpanded) }))}
                  className="flex h-8 w-full items-center justify-between rounded-lg px-3.5 text-[11px] font-black tracking-[0.08em] text-slate-400 transition-colors hover:bg-slate-100 hover:text-slate-700"
                >
                  <span>{group.label}</span>
                  <ChevronDown className={`h-3.5 w-3.5 transition-transform ${expanded ? '' : '-rotate-90'}`} />
                </button>
              )}
              {(collapsed || expanded) && (
                <div className="space-y-1.5">
                  {group.items.map(/* item 是当前渲染的导航入口。 */ (item) => {
                    // Icon 是当前入口的图标组件。
                    const Icon = item.icon;
                    // active 表示该入口是否为当前页面，决定高亮样式与 aria-current。
                    const active = activeTab === item.id;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        title={collapsed ? item.label : undefined}
                        aria-label={item.label}
                        aria-current={active ? 'page' : undefined}
                        onClick={/* 用户点击入口后切换主导航页面。 */ () => onNavigate(item.id)}
                        className={`group relative flex h-11 w-full items-center rounded-xl transition-colors ${collapsed ? 'justify-center' : 'gap-3 px-3.5'} ${
                          active
                            ? 'bg-gradient-to-r from-brand to-brand-highlight text-white shadow-brand-active'
                            : 'text-slate-600 hover:bg-slate-100/90 hover:text-slate-900'
                        }`}
                      >
                        <span className="relative flex h-[19px] w-[19px] shrink-0">
                          <Icon className={`h-[19px] w-[19px] ${active ? 'text-white' : 'text-slate-400 group-hover:text-slate-700'}`} />
                          {item.id === 'chat' && hasUnreadChatMessage && <span className="absolute -right-1 -top-1 h-3 w-3 rounded-full border-2 border-white bg-red-500" role="status" aria-label="在线聊天有未读消息" />}
                        </span>
                        {!collapsed && <span className="truncate text-sm font-bold">{item.label}</span>}
                        {active && !collapsed && <span className="ml-auto h-1.5 w-1.5 rounded-full bg-white/90" />}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          );
        })}
      </nav>

      <div>
        <div
          title={collapsed ? `版本 ${buildInfo.version} · ${buildInfo.commit}` : undefined}
          className={`border-y border-slate-100 bg-slate-50/70 py-2.5 ${collapsed ? 'flex justify-center px-1' : 'px-6'}`}
        >
          {collapsed ? (
            <GitCommitHorizontal className="h-[18px] w-[18px] text-slate-400" aria-label={`版本 ${buildInfo.version}`} />
          ) : (
            <div className="min-w-0">
              <div className="flex items-center gap-2 text-[10px] font-extrabold uppercase tracking-[0.18em] text-slate-400">
                <GitCommitHorizontal className="h-3.5 w-3.5" />
                运行版本
              </div>
              <div className="mt-1 flex items-baseline gap-2">
                <span className="truncate font-mono text-xs font-bold text-slate-700">{displayVersion}</span>
                <span className="truncate font-mono text-[10px] text-slate-400">{buildInfo.commit}</span>
              </div>
            </div>
          )}
        </div>
        <div className={`space-y-2 p-2 ${collapsed ? '' : 'p-3'}`}>
          <button
            type="button"
            onClick={onToggleCollapsed}
            title={collapsed ? '展开侧边栏' : '收起侧边栏'}
            aria-label={collapsed ? '展开侧边栏' : '收起侧边栏'}
            className={`flex h-10 w-full items-center rounded-xl text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-900 ${collapsed ? 'justify-center' : 'gap-3 px-3'}`}
          >
            {collapsed ? <ChevronRight className="h-5 w-5" /> : <ChevronLeft className="h-5 w-5" />}
            {!collapsed && <span className="text-sm font-bold">收起侧边栏</span>}
          </button>
          <button
            type="button"
            onClick={onLogout}
            title={collapsed ? '退出登录' : undefined}
            aria-label="退出登录"
            className={`flex h-10 w-full items-center rounded-xl text-slate-500 transition-colors hover:bg-red-50 hover:text-red-600 ${collapsed ? 'justify-center' : 'gap-3 px-3'}`}
          >
            <LogOut className="h-5 w-5" />
            {!collapsed && <span className="text-sm font-bold">退出登录</span>}
          </button>
        </div>
      </div>
    </aside>
  );
};

export default Sidebar;
