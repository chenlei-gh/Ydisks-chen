import path from 'path';
import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: '/static/',
  server: {
    port: 3000,
    host: '0.0.0.0',
    proxy: {
      // 代理API请求到后端
      '/api': {
        target: 'http://localhost:59188',
        changeOrigin: true,
		ws: true,
      },
      '/health': {
        target: 'http://localhost:59188',
        changeOrigin: true,
      },
    },
  },
  plugins: [react()],
  test: {
    environment: 'node',
    coverage: {
      provider: 'v8',
      reporter: ['text', 'json-summary', 'html'],
      reportsDirectory: './coverage',
      include: ['**/*.{ts,tsx}'],
      exclude: [
        '**/*.test.{ts,tsx}',
        '**/node_modules/**',
        '**/dist/**',
        '**/scripts/**',
        '**/vite.config.ts',
        // 纯 UI 组件不属于本项目的业务覆盖率目标，交互逻辑应在业务 Hook/状态模块中验证。
        '**/components/**',
        'components/**',
        'App.tsx',
        'index.tsx',
        'chatEmojis.tsx',
        'app/features/dashboard/DashboardTrendChart.tsx',
        // 路由页面、路由装配、应用外壳与通用 UI 同属纯展示层，业务行为由各 feature 的 Hook/状态/Action 模块验证。
        'app/features/*/pages/**',
        'app/router/AppRouter.tsx',
        'app/shell/**',
        'shared/ui/**',
        // 顶层错误边界只渲染静态恢复界面，不含业务规则。
        'app/errors/**',
      ],
    },
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, '.'),
    },
  },
  build: {
    outDir: '../internal/webui/static',
    sourcemap: false,
    rollupOptions: {
      output: {
        // manualChunks 按依赖领域拆分生产构建文件，控制首屏资源体积。
        manualChunks(id) {
          // modulePath 是统一分隔符后的模块绝对路径，用于稳定匹配依赖目录。
          const modulePath = id.split(path.sep).join('/');
          // 商品 feature 的 API 适配器被十个页面分片共享，单独成块避免它被单品发布分片连带吞入。
          if (modulePath.includes('/app/features/items/api.')) {
            return 'items-api';
          }
          // 单商品发布的持久化恢复提示与请求协调独立成块，避免商品列表主分片超出预算。
          if (modulePath.includes('/app/features/items/singlePublishOperation.')) {
            return 'item-publish-operation';
          }
          // 聊天接口适配器在列表、发送和未知结果收口之间复用，独立分片保持聊天主页面预算稳定。
          if (modulePath.includes('/app/features/chat/api.')) {
            return 'chat-api';
          }
          // 买家侧采购助手面板与独立 Hook 归入小写专用分片，避免低频采购配置挤占 50 KiB 的聊天主页面预算。
          if (
            modulePath.includes('/app/features/chat/components/BuyerAssistantPanel.') ||
            modulePath.includes('/app/features/chat/useBuyerAssistant.')
          ) {
            return 'chat-buyer-assistant';
          }
          // 聊天状态 Hook 含有分页与并发收口逻辑，独立分片避免状态机增长挤压页面预算。
          if (modulePath.includes('/app/features/chat/hooks.')) {
            return 'chat-runtime';
          }
          // 聊天元数据包含快捷回复和备注弹窗等低频交互，独立分片可避免挤占会话阅读首屏。
          if (modulePath.includes('/app/features/chat/components/ChatMetadataFeature.') || modulePath.includes('/app/features/chat/metadata.')) {
            return 'chat-metadata';
          }
          // 商品选择、查询状态和商品消息卡片组成独立静态分片，避免新增低频能力挤占聊天主页面预算。
          if (
            modulePath.includes('/app/features/chat/components/ChatItemPickerDialog.') ||
            modulePath.includes('/app/features/chat/components/ItemMessageCard.') ||
            modulePath.includes('/app/features/chat/useChatItemPicker.')
          ) {
            return 'chat-items';
          }
          // 会话行选择/删除交互与确认框独立分片，避免列表操作细节挤占聊天消息主页面预算。
          if (
            modulePath.includes('/app/features/chat/components/ConversationListItem.') ||
            modulePath.includes('/app/features/chat/components/DeleteConversationDialog.')
          ) {
            return 'chat-session-actions';
          }
          // 模板请求 Hook 只服务模板管理页，独立分片可保持编辑器页面在既有下载预算内。
          if (modulePath.includes('/app/features/delivery-templates/hooks.')) {
            return 'delivery-template-runtime';
          }
          // 规则安全确认和异常处置控件共用独立静态分片，控制规则主页面体积并保留集中审计入口。
          if (
            modulePath.includes('/app/features/rules/components/AllItemsConfirmation.') ||
            modulePath.includes('/app/features/rules/components/AutomationIssuePanel.')
          ) {
            return 'rules-safety-controls';
          }
          // 关键词回复编辑器只在打开回复规则弹窗时使用，独立分片避免多表达式表单挤占规则主页面预算。
          if (modulePath.includes('/app/features/rules/components/ReplyRuleEditor.')) {
            return 'rules-reply-editor';
          }
          // 关键词回复的商品多选与轻提示仅在回复规则交互中使用，独立分片避免挤占规则主页面预算。
          if (
            modulePath.includes('/app/features/rules/components/ItemMultiSelect.') ||
            modulePath.includes('/app/features/rules/components/Toast.')
          ) {
            return 'rules-reply-controls';
          }
          // 手动地点选择只在发布表单中使用，独立静态分片可控制商品页主分片预算并保留 feature 边界。
          if (
            modulePath.includes('/app/features/items/manualLocation.') ||
            modulePath.includes('/app/features/items/components/ManualLocationPicker.') ||
            modulePath.includes('/app/features/items/amapLocation.')
          ) {
            return 'item-location-picker';
          }
          // 转卖 feature 的接口适配器、状态 Hook、格式化与常量表被七个转卖页面共享；
          // 不显式成块时 Rollup 会把它们全部吸进第一个引用它们的分片（实测老商品面板分片因此达 54837 字节），
          // 因此按 items-api / chat-api 的既有做法逐个显式拆块。
          if (modulePath.includes('/app/features/resale/api.')) {
            return 'resale-api';
          }
          if (modulePath.includes('/app/features/resale/hooks.')) {
            return 'resale-runtime';
          }
          if (modulePath.includes('/app/features/resale/format.')) {
            return 'resale-format';
          }
          if (modulePath.includes('/app/features/resale/types.')) {
            return 'resale-types';
          }
          // 老商品接入与受控改价两块面板被采购台账页静态引用，独立成块可把它们的代码从台账主分片里移出，
          // 避免已接近预算上限的台账页面继续膨胀；两个面板同属一条在售商品链路，共用一个分片名保证只产出一个文件。
          if (modulePath.includes('/app/features/resale/pages/ResaleListedItem')) {
            return 'resale-listed-item';
          }
          // 第十三批从草稿页拆出的编辑弹窗、改价面板、改价审计与共享格式化归入独立静态分片；
          // 规则必须写在通用 components/ 之前，且精确匹配这四个前缀，避免误伤其他转卖面板或撞 resale-types 规则。
          if (
            modulePath.includes('/app/features/resale/components/ResaleDraftEditorModal.') ||
            modulePath.includes('/app/features/resale/components/ResaleRepricePanel.') ||
            modulePath.includes('/app/features/resale/components/ResaleRepriceAudit.') ||
            modulePath.includes('/app/features/resale/components/resaleDraftRepriceFormat.')
          ) {
            return 'resale-draft-panels';
          }
          // 第十三批新增的自动成交/退款对账适配器、Hook、类型、面板与草稿生效价汇总 Hook 共用独立静态分片；
          // 草稿页与成交页同时引用这些模块，独立成块避免挤占余量极小的 ResaleDrafts 与 ResaleSales 主分片。
          if (
            modulePath.includes('/app/features/resale/reconcileApi.') ||
            modulePath.includes('/app/features/resale/reconcileHooks.') ||
            modulePath.includes('/app/features/resale/reconcileTypes.') ||
            modulePath.includes('/app/features/resale/components/ResaleReconcilePanel.')
          ) {
            return 'resale-reconcile';
          }
          // 货源导入与直发队列的类型、Hook、适配器显式拆小写共享块，避免被吸进首个引用的页面分片。
          if (modulePath.includes('/app/features/resale/sourcingApi.')) {
            return 'resale-sourcing-api';
          }
          if (modulePath.includes('/app/features/resale/sourcingHooks.') || modulePath.includes('/app/features/resale/sourcingTypes.')) {
            return 'resale-sourcing-runtime';
          }
          // 第十五批每日简报与进阶模型只读观察的页面、面板、Hook 与适配器共用独立静态分片，避免挤占 ResaleProfits 主分片预算。
          if (
            modulePath.includes('/app/features/resale/pages/ResaleDailyBrief.') ||
            modulePath.includes('/app/features/resale/dailyBrief/')
          ) {
            return 'resale-daily-brief';
          }
          // 第十四批新增的滞销调价参谋、换题文案建议与白名单托管面板独立成静态分片；
          // 页面受架构门禁约束使用顶层静态 import，由 manualChunks 隔离体积并避免挤占 ResaleProfits 主分片预算。
          if (modulePath.includes('/app/features/resale/staleAdvice/')) {
            return 'resale-stale-advice';
          }
          // 第十二批新增的候选带图录入、视觉预填、去噪与三档建议的适配器、Hook、类型与面板共用独立静态分片；
          // 选品池、行情、验货与接口适配器分片余量均已不足 1.2 KiB，独立成块避免挤爆既有预算。
          if (
            modulePath.includes('/app/features/resale/assist') ||
            modulePath.includes('/app/features/resale/components/')
          ) {
            return 'resale-assist';
          }
          // AI 用量面板与其请求 Hook 从 Settings 路由分片拆出为独立静态分片，避免用量图表逻辑挤占设置页主分片预算；
          // chunk 名必须用小写 settings-ai-usage：bundleBoundary.test.ts 按 `Settings-` 前缀匹配产物，大写会匹配到 2 个文件而失败。
          if (
            modulePath.includes('/app/features/settings/components/AIUsagePanel.') ||
            modulePath.includes('/app/features/settings/useAIUsage.')
          ) {
            return 'settings-ai-usage';
          }
          // 账号 AI 设置弹窗自包含且不与其他账号弹窗共享内部模块，独立小写分片避免低频配置挤占 71 KiB 的账号列表主分片预算。
          if (modulePath.includes('/app/features/accounts/components/AccountAISettingsModal.')) {
            return 'account-ai-settings';
          }
          // 断线恢复与核对面板仅在运行日志切换页签时使用，拆成独立小写分片以保持 RuntimeLogs 主分片在 20 KiB 预算内。
          if (
            modulePath.includes('/app/features/logs/components/RecoveryPanel.') ||
            modulePath.includes('/app/features/logs/recoveryHooks.') ||
            modulePath.includes('/app/features/logs/recoveryModels.')
          ) {
            return 'logs-recovery-panel';
          }
          if (!modulePath.includes('/node_modules/')) {
            return undefined;
          }
          if (
            modulePath.includes('/react/') ||
            modulePath.includes('/react-dom/') ||
            modulePath.includes('/scheduler/')
          ) {
            return 'react-vendor';
          }
          if (
            modulePath.includes('/recharts/') ||
            modulePath.includes('/victory-vendor/') ||
            modulePath.includes('/d3-')
          ) {
            return 'charts-vendor';
          }
          if (modulePath.includes('/lucide-react/')) {
            return 'icons-vendor';
          }
          // AMR 解码器体积较大，随聊天懒加载路由使用独立块，避免拖慢应用首屏并保持依赖可审计。
          if (modulePath.includes('/benz-amr-recorder/')) {
            return 'audio-codec';
          }
          return 'vendor';
        },
      },
    },
    emptyOutDir: true,
  },
});
