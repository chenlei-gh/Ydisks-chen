import React,{ lazy,Suspense,useEffect,useState } from 'react';
import type { Item } from '../features/items/api';
import Sidebar from '../../shared/ui/Sidebar';
import { useChatTitleNotification } from '../features/chat/titleNotification';
import { getHealth } from '../features/system/api';
import type { BuildInfo } from '../features/system/types';

// DeliveryRuleTarget 描述商品页跳转到自动化规则页时需要携带的目标信息。
export interface DeliveryRuleTarget {
  // cookieId 表示目标闲鱼账号标识。
  cookieId: string;
  // itemId 表示目标商品标识。
  itemId: string;
  // requestId 用于区分连续发起的跳转请求。
  requestId: number;
}

// RepriceTarget 描述压货提醒页跳转到上架草稿页时需要携带的目标信息。
export interface RepriceTarget {
  // purchaseId 表示需要在草稿页定位的采购单主键。
  purchaseId: number;
  // requestId 用于区分对同一采购单的连续两次跳转。
  requestId: number;
}

// AuthenticatedShellProps 描述认证后应用壳需要的导航、权限和联动回调。
export interface AuthenticatedShellProps {
  // activeTab 表示当前正在展示的业务页面标识。
  activeTab: string;
  // isAdmin 表示当前会话是否拥有管理员权限。
  isAdmin: boolean;
  // collapsed 表示侧边栏是否处于折叠状态。
  collapsed: boolean;
  // deliveryRuleTarget 表示待传递给规则页的商品发货目标。
  deliveryRuleTarget?: DeliveryRuleTarget;
  // repriceTarget 表示待传递给上架草稿页的压货改价目标；缺省表示当前没有跳转来源。
  repriceTarget?: RepriceTarget;
  // onToggleCollapsed 负责切换侧边栏折叠状态。
  onToggleCollapsed: () => void;
  // onNavigate 负责切换业务页面并同步外部路由。
  onNavigate: (tab: string) => void;
  // onLogout 负责注销当前会话并清理认证状态。
  onLogout: () => void;
  // onConfigureDelivery 负责接收商品页发起的规则配置目标。
  onConfigureDelivery: (target: DeliveryRuleTarget) => void;
  // onDeliveryTargetHandled 负责确认规则页已经消费跳转目标。
  onDeliveryTargetHandled: () => void;
  // onOpenReprice 负责接收压货提醒页发起的改价跳转目标；缺省时压货页不渲染任何跳转入口。
  onOpenReprice?: (purchaseId: number) => void;
  // onRepriceTargetHandled 负责确认上架草稿页已经消费改价跳转目标。
  onRepriceTargetHandled?: () => void;
}

// Dashboard 是按需加载的仪表盘页面，避免首屏同步载入图表依赖。
const Dashboard = lazy(/* Dashboard 页面按路由激活时加载。 */ () => import('../features/dashboard/pages/Dashboard'));
// AccountList 是按需加载的账号管理页面，避免未访问时载入账号弹窗和二维码代码。
const AccountList = lazy(/* AccountList 页面按路由激活时加载。 */ () => import('../features/accounts/pages/AccountList'));
// OrderList 是按需加载的订单页面，避免首屏载入订单导入与刷新代码。
const OrderList = lazy(/* OrderList 页面按路由激活时加载。 */ () => import('../features/orders/pages/OrderList'));
// SalesStats 是按需加载的销售统计页面，避免首屏载入图表代码。
const SalesStats = lazy(/* SalesStats 页面按路由激活时加载。 */ () => import('../features/sales/pages/SalesStats'));
// CardList 是按需加载的卡密页面，避免首屏载入卡密批量处理代码。
const CardList = lazy(/* CardList 页面按路由激活时加载。 */ () => import('../features/cards/pages/CardList'));
// ItemList 是按需加载的商品页面，避免首屏载入商品发布编辑器代码。
const ItemList = lazy(/* ItemList 页面按路由激活时加载。 */ () => import('../features/items/pages/ItemList'));
// PublishSpecsEditor 在商品页面中按需加载，保持规格编辑器与商品主分片解耦。
const PublishSpecsEditor = lazy(/* 规格编辑器随商品页面路由加载。 */ () => import('../../shared/ui/publish/PublishSpecsEditor').then(/* module 提供规格编辑器的具名导出。 */ module => ({ default: module.PublishSpecsEditor })));
// PublishImagesEditor 在商品页面中按需加载，避免图片编辑交互增大商品主分片。
const PublishImagesEditor = lazy(/* 图片编辑器随商品页面路由加载。 */ () => import('../features/items/components/PublishImagesEditor').then(/* module 提供图片编辑器的具名导出。 */ module => ({ default: module.PublishImagesEditor })));
// ItemAISettingsModal 在商品页面中按需加载，保持商品主分片在预算内。
const ItemAISettingsModal = lazy(/* 商品 AI 弹窗随商品页面路由加载。 */ () => import('../features/items/components/ItemAISettingsModal').then(/* module 提供商品 AI 弹窗的具名导出。 */ module => ({ default: module.ItemAISettingsModal })));
// LibraryImagePicker 供商品页单品发布按需使用，图片库代码仅在打开选择器时加载。
const LibraryImagePicker = lazy(/* 图片库选择器随商品页面路由按需加载。 */ () => import('../features/library/components/LibraryImagePicker'));
// ResourceLibrary 是按需加载的本地资源库页面（商品模板与图片库）。
// LibraryImageChooser 供规则、卡密、发货模板和聊天页单选图片库图片，仅在打开选择器时加载。
const LibraryImageChooser = lazy(/* 图片库单选器随使用它的页面按需加载。 */ () => import('../features/library/components/LibraryImageChooser'));

const ResourceLibrary = lazy(/* ResourceLibrary 页面按路由激活时加载。 */ () => import('../features/library/pages/ResourceLibrary'));
// Settings 是按需加载的系统设置页面，仅在管理员访问时加载。
const Settings = lazy(/* Settings 页面按路由激活时加载。 */ () => import('../features/settings/pages/Settings'));
// Rules 是按需加载的自动化规则页面，避免首屏载入规则编辑器代码。
const Rules = lazy(/* Rules 页面按路由激活时加载。 */ () => import('../features/rules/pages/Rules'));
// AutomationAuditPanel 是规则日志面板，仅在规则页打开“规则日志”页签时才下载，避免撑大规则页分片。
const AutomationAuditPanel = lazy(/* 规则日志面板随规则页签按需加载。 */ () => import('../features/rules/components/AutomationAuditPanel'));
// DeliveryTemplates 是按需加载的发货模板管理页面。
const DeliveryTemplates = lazy(/* DeliveryTemplates 页面按路由激活时加载。 */ () => import('../features/delivery-templates/pages/DeliveryTemplates'));
// ResaleLedger 是按需加载的采购台账页面，避免首屏载入转卖台账与成本参数代码。
const ResaleLedger = lazy(/* ResaleLedger 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleLedger'));
// ResaleMarket 是按需加载的行情搜索页面，避免未访问时载入账号选项与样本展示代码。
const ResaleMarket = lazy(/* ResaleMarket 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleMarket'));
// ResaleCandidates 是按需加载的选品池页面，避免未访问时载入原文录入与四层筛选留痕代码。
const ResaleCandidates = lazy(/* ResaleCandidates 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleCandidates'));
// ResaleInspections 是按需加载的验货记录页面，避免未访问时载入验货编辑器与实拍图选择代码。
const ResaleInspections = lazy(/* ResaleInspections 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleInspections'));
// ResaleDrafts 是按需加载的上架草稿页面，避免未访问时载入类目推荐与发布门禁代码。
const ResaleDrafts = lazy(/* ResaleDrafts 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleDrafts'));
// ResaleSales 是按需加载的成交与退货页面，避免未访问时载入候选核对与退货对账代码。
const ResaleSales = lazy(/* ResaleSales 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleSales'));
// ResaleProfits 是按需加载的毛利与压货页面，避免未访问时载入毛利聚合与压货建议代码。
const ResaleProfits = lazy(/* ResaleProfits 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleProfits'));
// ResaleDailyBrief 是按需加载的每日简报与进阶只读模型页面，避免未访问时载入简报与模型面板代码。
const ResaleDailyBrief = lazy(/* ResaleDailyBrief 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleDailyBrief'));
// ResaleSourcing 是按需加载的货源导入与直发绑定页面。
const ResaleSourcing = lazy(/* ResaleSourcing 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleSourcing'));
// ResaleDropship 是按需加载的直发待采购队列页面。
const ResaleDropship = lazy(/* ResaleDropship 页面按路由激活时加载。 */ () => import('../features/resale/pages/ResaleDropship'));
// LibraryImageIDPicker 供验货页与上架草稿页多选图片库实拍图，仅在打开选择器时加载。
const LibraryImageIDPicker = lazy(/* 多选图片库选择器随转卖页面路由按需加载。 */ () => import('../features/library/components/LibraryImageIDPicker'));
// ResaleLocationPicker 供上架草稿页选择发货地，仅在打开选择器时加载。
const ResaleLocationPicker = lazy(/* 发货地选择器随上架草稿页路由按需加载。 */ () => import('../features/items/components/ResaleLocationPicker'));
// Notifications 是按需加载的通知页面，避免首屏载入通知配置代码。
const Notifications = lazy(/* Notifications 页面按路由激活时加载。 */ () => import('../features/notifications/pages/Notifications'));
// Chat 是按需加载的聊天页面，避免未访问时载入聊天历史和 WebSocket 视图。
const Chat = lazy(/* Chat 页面按路由激活时加载。 */ () => import('../features/chat/pages/Chat'));
// RuntimeLogs 是按需加载的运行日志页面，仅在管理员访问时加载，避免普通用户下载诊断代码。
const RuntimeLogs = lazy(/* RuntimeLogs 页面按路由激活时加载。 */ () => import('../features/logs/pages/RuntimeLogs'));
// ReadinessPanel 是按需加载的开卖就绪自检页面，仅在管理员访问时加载，避免普通用户下载自检与草拟代码。
const ReadinessPanel = lazy(/* ReadinessPanel 页面按路由激活时加载。 */ () => import('../features/readiness/pages/ReadinessPanel'));

// PageLoading 展示路由页面代码加载期间的统一占位状态。
const PageLoading: React.FC = () => (
  <div className="flex min-h-[24rem] items-center justify-center" role="status" aria-label="正在加载页面">
    <div className="h-8 w-8 animate-spin rounded-full border-4 border-brand/20 border-t-brand" />
  </div>
);

// AppContentProps 描述页面组合器接收的路由和跨页面联动状态。
export interface AppContentProps {
  // activeTab 表示当前需要渲染的业务页面标识。
  activeTab: string;
  // isAdmin 表示当前会话是否允许访问管理员页面。
  isAdmin: boolean;
  // deliveryRuleTarget 表示商品页传递给规则页的目标信息。
  deliveryRuleTarget?: DeliveryRuleTarget;
  // repriceTarget 表示压货提醒页传递给上架草稿页的改价目标信息；缺省表示当前没有跳转来源。
  repriceTarget?: RepriceTarget;
  // onConfigureDelivery 负责接收商品页面发起的规则配置目标。
  onConfigureDelivery: (target: DeliveryRuleTarget) => void;
  // onDeliveryTargetHandled 负责确认规则页已经消费跳转目标。
  onDeliveryTargetHandled: () => void;
  // onOpenReprice 负责接收压货提醒页发起的改价跳转目标；缺省时压货页不渲染任何跳转入口。
  onOpenReprice?: (purchaseId: number) => void;
  // onRepriceTargetHandled 负责确认上架草稿页已经消费改价跳转目标。
  onRepriceTargetHandled?: () => void;
  // onNavigateToItems 在模板批次启动后跳转到商品页查看批量铺货进度。
  onNavigateToItems?: () => void;
}

// AppContent 按当前导航标识选择业务页面，并隔离页面代码的动态加载边界。
export const AppContent: React.FC<AppContentProps> = ({
  activeTab,
  isAdmin,
  deliveryRuleTarget,
  repriceTarget,
  onConfigureDelivery,
  onDeliveryTargetHandled,
  onOpenReprice,
  onRepriceTargetHandled,
  onNavigateToItems,
}) => {
  // handleConfigureDelivery 将商品页面对象转换成路由壳使用的最小联动载荷。
  const handleConfigureDelivery = (item /* item 表示用户选择的商品。 */: Item) => {
    onConfigureDelivery({
      cookieId: item.cookie_id,
      itemId: item.item_id,
      requestId: Date.now(),
    });
  };

  // renderPage 根据当前页面标识选择唯一的业务页面组件。
  const renderPage = () => {
    switch (activeTab) {
      case 'dashboard': return <Dashboard />;
      case 'accounts': return <AccountList />;
      case 'chat': return <Chat libraryImageChooser={LibraryImageChooser} isAdmin={isAdmin} />;
      case 'orders': return <OrderList libraryImageIDPicker={LibraryImageIDPicker} />;
      case 'sales': return <SalesStats />;
      case 'cards': return <CardList libraryImageChooser={LibraryImageChooser} />;
      case 'items': return <ItemList onConfigureDelivery={handleConfigureDelivery} publishSpecsEditor={PublishSpecsEditor} publishImagesEditor={PublishImagesEditor} itemAISettingsModal={ItemAISettingsModal} libraryImagePicker={LibraryImagePicker} />;
      case 'rules': return <Rules
        initialDeliveryTarget={deliveryRuleTarget}
        onDeliveryTargetHandled={onDeliveryTargetHandled}
        auditPanel={AutomationAuditPanel}
        libraryImageChooser={LibraryImageChooser}
      />;
      case 'delivery-templates': return <DeliveryTemplates libraryImageChooser={LibraryImageChooser} />;
      case 'library': return <ResourceLibrary onBatchStarted={onNavigateToItems} />;
      case 'resale': return <ResaleLedger />;
      case 'resale-market': return <ResaleMarket />;
      case 'resale-candidates': return <ResaleCandidates libraryImageIDPicker={LibraryImageIDPicker} />;
      case 'resale-inspections': return <ResaleInspections libraryImageIDPicker={LibraryImageIDPicker} />;
      case 'resale-drafts': return <ResaleDrafts libraryImageIDPicker={LibraryImageIDPicker} resaleLocationPicker={ResaleLocationPicker} focusPurchaseId={repriceTarget?.purchaseId} onRepriceTargetHandled={onRepriceTargetHandled} />;
      case 'resale-sales': return <ResaleSales />;
      case 'resale-profits': return <ResaleProfits onOpenReprice={onOpenReprice} />;
      case 'resale-daily-brief': return <ResaleDailyBrief />;
      case 'resale-sourcing': return <ResaleSourcing libraryImageIDPicker={LibraryImageIDPicker} />;
      case 'resale-dropship': return <ResaleDropship />;
      case 'notifications': return <Notifications isAdmin={isAdmin} />;
      case 'logs': return isAdmin ? <RuntimeLogs /> : <Dashboard />;
      case 'settings': return isAdmin ? <Settings /> : <Dashboard />;
      // 开卖就绪页面组件零 props 且自身不做权限判断，管理员身份只由本分支与路由层导航守卫共同把关。
      case 'readiness': return isAdmin ? <ReadinessPanel /> : <Dashboard />;
      default: return <Dashboard />;
    }
  };

  return (
    <Suspense fallback={<PageLoading />}>
      {renderPage()}
    </Suspense>
  );
};

// AuthenticatedShell 组合认证后的侧边栏、主内容区域和页面动态加载边界。
const AuthenticatedShell: React.FC<AuthenticatedShellProps> = ({
  activeTab,
  isAdmin,
  collapsed,
  deliveryRuleTarget,
  repriceTarget,
  onToggleCollapsed,
  onNavigate,
  onLogout,
  onConfigureDelivery,
  onDeliveryTargetHandled,
  onOpenReprice,
  onRepriceTargetHandled,
}) => {
  // buildInfo 保存壳层加载的公开构建版本，侧边栏保持为无请求的共享展示组件。
  const [buildInfo, setBuildInfo] = useState<BuildInfo>({ version: 'dev', commit: 'unknown' });
  // hasUnreadChatMessage 保存侧边栏在线聊天入口的服务端/实时聚合未读状态，不因导航动作改变。
  const { hasUnreadChatMessage } = useChatTitleNotification();

  useEffect(/* effect 在壳层挂载时读取版本信息，并在卸载时中止尚未完成的请求。 */ () => {
    // controller 取消壳层卸载后不再需要的健康检查请求。
    const controller = new AbortController();
    getHealth({ signal: controller.signal })
      .then(/* response 是健康接口返回的公开构建标识。 */ response => setBuildInfo({
        version: String(response.version || 'dev'),
        commit: String(response.commit || 'unknown'),
      }))
      .catch(/* error 是健康检查失败原因，取消请求不需要改变默认展示版本。 */ error => {
        if (error instanceof DOMException && error.name === 'AbortError') return;
      });
    return /* cleanup 在壳层卸载时释放健康检查请求。 */ () => controller.abort();
  }, []);

  return (
    <div className="flex min-h-screen bg-canvas text-ink">
    <Sidebar
      activeTab={activeTab}
      isAdmin={isAdmin}
      collapsed={collapsed}
      onToggleCollapsed={onToggleCollapsed}
      onNavigate={onNavigate}
      onLogout={onLogout}
      buildInfo={buildInfo}
      hasUnreadChatMessage={hasUnreadChatMessage}
    />

    <main className={`h-screen min-w-0 flex-1 overflow-x-hidden overflow-y-auto scroll-smooth transition-[margin] duration-300 ${collapsed ? 'ml-16' : 'ml-64'} ${activeTab === 'chat' ? 'p-4 md:p-6' : 'p-8 md:p-12'}`}>
      {/* 主内容区域的背景装饰不参与交互，避免遮挡业务页面。 */}
      <div className="fixed top-0 right-0 -z-10 h-[800px] w-[800px] pointer-events-none rounded-full bg-gradient-to-bl from-blue-50 to-transparent opacity-60 blur-[120px]" />

      <div className={`${activeTab === 'chat' ? 'mx-auto max-w-[1680px]' : 'mx-auto max-w-[1400px] pb-10'}`}>
        <AppContent
          activeTab={activeTab}
          isAdmin={isAdmin}
          deliveryRuleTarget={deliveryRuleTarget}
          repriceTarget={repriceTarget}
          onConfigureDelivery={onConfigureDelivery}
          onDeliveryTargetHandled={onDeliveryTargetHandled}
          onOpenReprice={onOpenReprice}
          onRepriceTargetHandled={onRepriceTargetHandled}
          onNavigateToItems={/* 批次启动后进入商品页查看进度。 */ () => onNavigate('items')}
        />
      </div>
    </main>
    </div>
  );
};

export default AuthenticatedShell;
