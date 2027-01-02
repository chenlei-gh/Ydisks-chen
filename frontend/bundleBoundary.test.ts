import { readdirSync,readFileSync,statSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe,expect,test } from 'vitest';

// staticRoot 是 Go 服务嵌入的前端生产资源目录。
const staticRoot = resolve(__dirname, '../internal/webui/static');
// indexHtml 是生产构建生成的入口 HTML。
const indexHtml = readFileSync(resolve(staticRoot, 'index.html'), 'utf8');
// PAGE_CHUNK_BUDGETS 定义每个业务页面动态分片允许的原始字节上限。
const PAGE_CHUNK_BUDGETS: Record<string, number> = {
  Dashboard: 30 * 1024,
  // AccountList 页面承载账号列表、启用/暂停、AI 设置弹窗与调用预算配置，实际约 70.2 KiB，71 KiB 预算容纳该功能并保留少量余量。
  AccountList: 71 * 1024,
  OrderList: 40 * 1024,
  // cURL 请求解析与安全导入能力随卡密页按路由加载，52 KiB 覆盖该完整交互而仍限制页面总下载量。
  // 卡密页新增库存记录弹窗（已售/未售记录、导出）与导出下载逻辑，实际约 59.3 KiB，60 KiB 预算容纳该功能并保留少量余量。
  CardList: 60 * 1024,
  // ItemList 页面承载商品列表、规则筛选及跨标签页发布协调锁逻辑，实际约 67.77 KiB，70 KiB 预算容纳该功能并保留少量余量。
  ItemList: 70 * 1024,
  // 单商品发布操作恢复作为独立 feature chunk，限制新增逻辑体积且不放宽 ItemList 主分片预算。
  // 第十批新增「上架事实一键重同步」时本分片一度达 8597 字节超预算 405 字节；根因是重同步 adapter 写在
  // app/features/items/api.ts，而该文件只因被 singlePublishOperation.ts 引用就整块归入本分片并被 10 个页面分片共享。
  // 瘦身做法：在 vite.config.ts 的 manualChunks 中给 api.ts 显式独立分片 items-api，
  // 实测本分片降到 2087 字节（净省 6510 字节），因此本条预算保持不变。
  'item-publish-operation': 8 * 1024,
  // items-api 是商品 feature 的 API 适配器独立分片，被 10 个页面分片共享；新增预算以防 adapter 无限增长。
  // 实测 6583 字节，8 KiB 预算保留余量。
  'items-api': 8 * 1024,
  // ItemAISettingsModal 弹窗分片承载商品级 AI 配置读写与系统区只读展示，改前实测 7755 字节。
  // 本批新增「上架事实一键重同步」：重同步回调与代次保护、两个状态与一个取消控制器、
  // 三条分类失败文案（中文按 UTF-8 三字节计）、重同步按钮与分类错误段落，实测 9235 字节（余量 1005）。
  // 瘦身核查结论：复用的 Loader2 与 AlertCircle 均在 icons-vendor 共享 chunk，分片内不重复携带图标代码；
  // 三条失败文案均为单处使用，提取常量净收益低于声明开销；分片内无未用导出残留；
  // 该弹窗按需懒加载、不进入首屏，因此只新增预算而不调整任何既有条目。
  ItemAISettingsModal: 10 * 1024,
  // Settings 页面新增“费用单价”输入区块后实际约 31.3 KiB，32 KiB 预算容纳系统配置、AI 模型与用量面板并保留少量余量。
  Settings: 32 * 1024,
  // Rules 页面包含模板发货模式入口、模板变量编辑器、规则筛选和商品首次回复面板，实际约 80 KiB，81 KiB 预算保留少量余量。
  Rules: 81 * 1024,
  // DeliveryTemplates 页面承载模板 CRUD 编辑器。
  DeliveryTemplates: 12 * 1024,
  // ResaleLedger 页面承载采购台账列表、状态筛选、成本参数面板与 15 个字段的采购单编辑器，实际约 23.0 KiB，24 KiB 预算容纳该功能并保留少量余量。
  ResaleLedger: 24 * 1024,
  // ResaleMarket 页面承载账号选择、关键词搜索与行情样本/统计展示，实际约 6.65 KiB，8 KiB 预算容纳该功能并保留少量余量。
  ResaleMarket: 8 * 1024,
  // ResaleCandidates 页面承载原文录入、候选卡片、结论选择与四层筛选留痕面板，原实际约 8.21 KiB。
  // 第七批新增「回收底价」展示单元格、底价来源行与录入表单（两个输入框、保存/取消按钮与语义说明文案），
  // 实际升至约 11.63 KiB（11909 字节），12 KiB 预算容纳该功能并保留少量余量。
  // 第九批新增「一键筛选全部候选」与批量筛选排序面板（BatchRankingPanel、批量主键收集与排序结果状态），
  // 实际升至 13415 字节（13.10 KiB，净增 1506 字节），因此预算从 12 KiB 放宽到 14 KiB。
  // 瘦身核查结论为剩余可压缩空间不足：图标与格式化函数已拆到 icons-vendor / format 共享 chunk，
  // 页面内最长重复类名仅三处且单串不足 60 字节（提取为常量的净收益低于常量自身声明开销），
  // 未用导出已被 noUnusedLocals 与 tree-shake 清除；把排序面板拆成独立 chunk 也只省约 900 字节仍超预算，
  // 反而引入 Suspense 复杂度，故只放宽预算。
  ResaleCandidates: 14 * 1024,
  // ResaleInspections 页面承载采购单选择、验货记录卡片与六字段验货编辑器，实际约 10.04 KiB，11 KiB 预算容纳该功能并保留少量余量。
  ResaleInspections: 11 * 1024,
  // ResaleDrafts 页面承载门禁读数、十五项草稿编辑器、类目推荐与发布/删除入口，第六批前实际 22429 字节（21.90 KiB），22 KiB 预算。
  // 第六批新增「受控单品下架」：已上架卡片的第二个操作块、下架二次确认文案、已下架状态段落与下架时间展示，
  // 实际升至 23787 字节（23.23 KiB，净增 1358 字节）。零风险瘦身核查结论为无可删内容：未用导出已被 tree-shake 清除（0 残留）、
  // 图标与格式化函数已拆到 icons-vendor / format 共享 chunk、页面内标识符全部至少使用三次，因此预算从 22 KiB 放宽到 24 KiB。
  // 第九批新增「受控改价」：改价金额面板、目标价与方向提示文案、改价失败分档提示、二次确认文案、
  // 改价审计区块与压货提醒跳转定位副作用，瘦身前实测 29638 字节（净增 5851 字节）。
  // 本批已执行零风险瘦身：十六处逐字相同的字段标签类名、十二处输入类名、三处卡片容器类名与三处次级按钮类名
  // 提取为模块级常量，实测降至 28254 字节（净省 1384 字节，净增 4467 字节）。
  // 剩余瘦身核查结论为无可删内容：未用导出已被 tree-shake 清除、图标与格式化函数仍在共享 chunk、
  // 剩余重复类名均为单串不足 60 字节且重复不超过三次；把改价审计区块拆成独立 chunk 也只省约 1200 字节仍超预算，
  // 故预算从 24 KiB 放宽到 29 KiB。
  ResaleDrafts: 29 * 1024,
  // ResaleSales 页面承载候选订单卡片、销售单卡片、退货记录卡片与两个登记浮窗，实际约 17.57 KiB，19 KiB 预算容纳该功能并保留少量余量。
  ResaleSales: 19 * 1024,
  // ResaleProfits 页面承载三类毛利聚合卡片、截断与警示横幅与压货提醒卡片，实际约 10.14 KiB，11 KiB 预算容纳该功能并保留少量余量。
  ResaleProfits: 11 * 1024,
  // resale-listed-item 是老商品接入与受控改价两块面板的独立分片；两块面板被采购台账页静态引用，
  // 单独成块后它们的代码不再计入 ResaleLedger 主分片，避免已接近预算上限的台账页继续膨胀。
  // 本批实测：未显式拆共享块时，Rollup 把 api/hooks/format/types 四个共享模块全吸进本分片而达 54837 字节；
  // 拆出 resale-api / resale-runtime / resale-format / resale-types 后实测降到 8417 字节，因此本条预算保持不变。
  'resale-listed-item': 12 * 1024,
  // resale-api 是转卖 feature 的接口适配器独立分片，被七个转卖页面共享；实测 15271 字节，16 KiB 预算保留余量。
  'resale-api': 16 * 1024,
  // resale-runtime 是转卖 feature 的状态 Hook 独立分片，含七个页面的状态机与代次保护；实测 21266 字节，23 KiB 预算保留余量。
  'resale-runtime': 23 * 1024,
  // resale-format 是转卖 feature 的展示格式化独立分片，被七个转卖页面共享；实测 5322 字节，8 KiB 预算保留余量。
  'resale-format': 8 * 1024,
  // resale-types 是转卖 feature 的常量表与空草稿工厂独立分片，被七个转卖页面共享；实测 6024 字节，8 KiB 预算保留余量。
  'resale-types': 8 * 1024,
  // resale-assist 是第十二批新增的带图录入、视觉预填、行情去噪与三档建议适配器、Hook、常量与面板共享分片；
  // 独立成块后避免挤占选品池、行情、验货与接口适配器分片余量；预算 24 KiB，本批实测 18272 字节、仅 1 个 chunk。
  'resale-assist': 24 * 1024,
  // resale-draft-panels 是第十三批从草稿页拆出的编辑弹窗、改价面板、改价审计与格式化共享分片；只追加新 key，不改任何既有预算。
  // 设计初值 24 KiB，D.5 允许按实测收紧；本批生产构建实测 16999 字节，收紧为 20 KiB（余量 3481 字节）。
  'resale-draft-panels': 20 * 1024,
  // resale-reconcile 是第十三批新增的自动成交/退款对账与草稿生效价汇总共享分片，供草稿页与成交页共同复用。
  // 设计初值 20 KiB，D.5 允许按实测收紧；本批生产构建实测 8853 字节，收紧为 12 KiB（余量 3435 字节）。
  'resale-reconcile': 12 * 1024,
  Notifications: 45 * 1024,
  Chat: 50 * 1024,
  // RuntimeLogs 页面承载运行日志过滤与日志流展示。
  RuntimeLogs: 20 * 1024,
  // ReadinessPanel 页面承载开卖就绪自检的快照读取、显式深度检测与草拟写入三组状态，
  // 连同同一 feature 的三个展示组件与 Hook 一起按路由下载，32 KiB 预算覆盖整页的按需下载量。
  ReadinessPanel: 32 * 1024,
  // resale-stale-advice 是第十四批新增的滞销调价参谋、换题文案建议与白名单托管面板共享分片，只追加该 key，不改任何既有预算。
  // 设计初值预算 24 KiB（24576 字节），精简后生产构建实测 23421 字节，按定稿明示授权收紧到 23 KiB（余量 131 字节）。
  'resale-stale-advice': 23 * 1024,
  // resale-daily-brief 是第十五批新增的每日简报与进阶模型只读观察共享分片，只追加该 key，不改任何既有预算。
  // 设计初值预算 32 KiB（32768 字节），生产构建实测 24251 字节，按定稿明示授权收紧到 24 KiB（余量 325 字节，实测严格小于预算）。
  'resale-daily-brief': 24 * 1024,
  // settings-ai-usage 是第十六批从 Settings 路由分片拆出的 AI 用量面板与请求 Hook 独立分片，只追加该 key，不改任何既有预算。
  // 本批生产构建实测 9076 字节，超过 8 KiB 故取 10 KiB（余量 1164 字节）；拆分后 Settings 主分片实测降至 24455 字节，Settings 预算保持 32 KiB 不变。
  'settings-ai-usage': 10 * 1024,
  // chat-buyer-assistant 是买家侧 AI 采购助手面板与独立 Hook 共享分片，只追加该 key，不改任何既有预算。
  // 本批生产构建实测 8218 字节，10 KiB 预算保留 2022 字节余量；Chat 主分片预算保持 50 KiB 不变。
  'chat-buyer-assistant': 10 * 1024,
  // account-ai-settings 是账号 AI 设置弹窗的独立静态分片，只追加该 key，AccountList 不改变 71 KiB 既有预算。
  // 本批生产构建实测 12356 字节，14 KiB 预算保留 1980 字节余量；AccountList 主分片实测下降至 61.77 KiB。
  'account-ai-settings': 14 * 1024,
  // logs-recovery-panel 是从 RuntimeLogs 拆出的断线恢复与核对面板独立静态分片；RuntimeLogs 预算保持 20 KiB 不变（实测 8.95 kB）。
  // 本次生产构建实测 20.73 kB，22 KiB 预算保留少量余量。
  'logs-recovery-panel': 22 * 1024,
  // ResaleSourcing 货源导入与直发绑定页生产构建实测 19013 字节（18.57 KiB），22 KiB 预算保留 3515 字节余量。
  ResaleSourcing: 22 * 1024,
  // ResaleDropship 厂家直发待采购队列页生产构建实测 13124 字节（12.82 KiB），15 KiB 预算保留 2236 字节余量。
  ResaleDropship: 15 * 1024,
  // resale-sourcing-api 是货源与直发接口适配器独立分片，实测 4599 字节（4.49 KiB），6 KiB 预算保留 1545 字节余量。
  'resale-sourcing-api': 6 * 1024,
  // resale-sourcing-runtime 是货源与直发状态 Hook 独立分片，实测 8113 字节（7.92 KiB），10 KiB 预算保留 2127 字节余量。
  'resale-sourcing-runtime': 10 * 1024,
};

describe('frontend production bundle boundary', /* 当前回调验证生产入口包体和页面分片。 */ () => {
  test('入口脚本保持轻量且业务页面不被预加载', /* 当前回调验证首屏入口不同步载入所有页面。 */ () => {
    // entryMatch 保存入口脚本的静态资源匹配结果。
    const entryMatch = indexHtml.match(/src="\/static\/assets\/(index-[^"]+\.js)"/);
    expect(entryMatch).not.toBeNull();
    // entryBytes 保存入口 JavaScript 的原始字节数。
    const entryBytes = statSync(resolve(staticRoot, 'assets', entryMatch![1])).size;
    expect(entryBytes).toBeLessThan(100 * 1024);
    // preloadedAssets 保存 HTML 声明的模块预加载资源。
    const preloadedAssets = [...indexHtml.matchAll(/modulepreload[^>]+href="\/static\/assets\/([^"]+)"/g)].map(/* 当前回调提取模块预加载文件名。 */ match => match[1]);
    expect(preloadedAssets.some(/* 当前回调判断 React 运行时是否被预加载。 */ asset => asset.startsWith('react-vendor-'))).toBe(true);
    expect(preloadedAssets.some(/* 当前回调判断图表依赖是否被首屏预加载。 */ asset => asset.startsWith('charts-vendor-'))).toBe(false);
  });

  test('十一个业务页面都生成独立页面 chunk', /* 当前回调验证各页面可按路由延迟下载。 */ () => {
    // pageChunkNames 保存 Vite 输出的业务页面 chunk 文件名。
    const pageChunkNames = readdirSync(resolve(staticRoot, 'assets')).filter(/* 当前回调筛选业务页面分片文件。 */ fileName => /^(Dashboard|AccountList|OrderList|CardList|ItemList|Settings|Rules|Notifications|Chat|DeliveryTemplates|RuntimeLogs)-.+\.js$/.test(fileName));
    expect(pageChunkNames).toHaveLength(11);
  });

  test('每个业务页面 chunk 都保持在独立预算内', /* 当前回调验证单个页面不会重新膨胀首屏后的按需下载。 */ () => {
    // assetNames 保存当前生产构建输出的所有静态资源文件名。
    const assetNames = readdirSync(resolve(staticRoot, 'assets'));
    for (const budget /* budget 表示一个页面分片的预算条目。 */ of Object.entries(PAGE_CHUNK_BUDGETS)) {
      // pageName 表示预算对应的页面名称。
      const pageName = budget[0];
      // maxBytes 表示该页面分片允许的最大原始字节数。
      const maxBytes = budget[1];
      // pageChunkNames 保存该页面匹配到的生产分片文件。
      const pageChunkNames = assetNames.filter(/* 当前回调筛选当前页面的动态分片。 */ fileName => fileName.startsWith(`${pageName}-`) && fileName.endsWith('.js'));
      expect(pageChunkNames, `${pageName} 应只有一个动态分片`).toHaveLength(1);
      // actualBytes 保存当前页面分片的实际原始字节数。
      const actualBytes = statSync(resolve(staticRoot, 'assets', pageChunkNames[0])).size;
      expect(actualBytes, `${pageName} 分片超过 ${maxBytes} 字节预算`).toBeLessThanOrEqual(maxBytes);
    }
  });
});
