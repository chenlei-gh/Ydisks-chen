import { beforeEach, describe, expect, test, vi } from 'vitest';

// 契约客户端替身：每个 HTTP 方法记录调用参数，runMock 记录共享请求运行时的入参，用于验证取消信号确实被透传。
const { getMock, postMock, putMock, deleteMock, runMock } = vi.hoisted(/* clientMocksFactory 创建五个可断言的契约替身。 */ () => ({
  getMock: vi.fn(),
  postMock: vi.fn(),
  putMock: vi.fn(),
  deleteMock: vi.fn(),
  runMock: vi.fn(),
}));

vi.mock('../../../shared/api-contract/client', /* contractModuleFactory 提供开卖就绪适配层所需的契约依赖。 */ () => ({
  // contractClient 只暴露本适配器用到的方法。
  contractClient: { GET: getMock, POST: postMock, PUT: putMock, DELETE: deleteMock },
  // runContractRequest 由测试替身接管，用来断言取消信号与超时是否被原样交给共享运行时。
  runContractRequest: runMock,
}));

import { ApiError } from '../../../shared/http/client';
import {
  appendKeywordReply,
  createReadinessDeliveryTemplate,
  createReadinessDraft,
  getReadinessSnapshot,
  isReadinessAbortError,
  listReadinessAccountOptions,
  readAccountAISettings,
  readAccountDefaultReply,
  runReadinessChecks,
  saveAccountDefaultReply,
  saveAccountShopRules,
  toAccountOption,
  toCheckItem,
  toCheckRunResult,
  toDraftDeliveryTemplate,
  toDraftKeyword,
  toDraftResult,
  toReadinessErrorMessage,
  toSnapshot,
} from './api';

// checkItemTransport 是转换测试使用的单项结论传输对象；action_key 为空串表示该项无需显式动作。
const checkItemTransport = {
  key: 'ai_text',
  title: 'AI 文本连通性',
  group: 'AI',
  status: 'not_run' as const,
  blocking: false,
  detail: '该项会真实消耗 token，快照读取不会代为执行。',
  action_key: 'ai_text_ping',
};

// snapshotTransport 是转换测试使用的完整快照传输对象；时间保持 Unix 秒。
const snapshotTransport = {
  generated_at: 1_700_000_000,
  ready: false,
  blocking_count: 1,
  warning_count: 2,
  not_run_count: 3,
  checks: [checkItemTransport],
  category_suggestions: ['数码配件'],
};

// accountTransport 是账号摘要转换测试使用的传输对象；它只包含展示与可选性判断需要的非敏感字段。
const accountTransport = {
  id: 'cookie-1',
  has_cookie: true,
  enabled: true,
  auto_confirm: false,
  auto_consign: false,
  auto_bargain: false,
  remark: '',
  pause_duration: 0,
  paused_until: 0,
  paused: false,
  show_browser: false,
  username: 'xiaoming',
  nickname: '小明',
  avatar_url: '',
  login_method: 'qr',
  last_login_at: 0,
  profile_error: '',
  auto_rate_enabled: false,
  rate_content: '',
  auto_polish_enabled: false,
  polish_time: '',
  last_rate_scan_at: 0,
  last_polish_date: '',
  last_polish_at: 0,
};

// defaultReplyTransport 是默认回复读取测试使用的整行事实；图片库主键非零时与图片地址互斥。
const defaultReplyTransport = {
  enabled: true,
  reply_content: '旧默认回复',
  reply_image_url: '',
  reply_library_image_id: 0,
  reply_once: true,
};

// aiSettingsTransport 是账号 AI 设置读取测试使用的整行事实；十四个字段全部有值。
const aiSettingsTransport = {
  ai_enabled: true,
  auto_adjust_price_enabled: true,
  reverse_price_enabled: true,
  max_discount_percent: 15,
  max_discount_amount: 20,
  max_bargain_rounds: 4,
  max_completion_tokens: 512,
  custom_prompts: '旧店铺规则',
  ai_mode: 'full_service',
  sales_strategy: 'smart_sales',
  max_calls_per_chat: 8,
  max_calls_per_message: 2,
  max_duration_ms_per_chat: 30_000,
  max_duration_ms_per_message: 6_000,
};

// draftResponseTransport 是草拟结果转换测试使用的传输对象；既有配置事实与中文声明都原样保留。
const draftResponseTransport = {
  category: '数码配件',
  keywords: [{ keyword: '包邮吗', reply: '本店满 99 元包邮。' }],
  default_reply: '您好，客服稍后回复。',
  existing_default_reply: '旧的默认回复',
  delivery_templates: [{ name: '默认发货', messages: ['第一句', '第二句'] }],
  shop_rules: '新的店铺规则',
  existing_shop_rules: '旧的店铺规则',
  notices: ['本次结果只是草拟建议。', '关键词只能追加。'],
};

describe('传输对象转换为 UI 模型', /* 当前测试组验证字段改名、脏载荷归一与原样保留三类转换语义。 */ () => {
  test('单项结论把动作键改名并原样保留状态与阻塞标记', /* 当前回调验证转换不做任何重算。 */ () => {
    expect(toCheckItem(checkItemTransport)).toEqual({
      key: 'ai_text',
      title: 'AI 文本连通性',
      group: 'AI',
      status: 'not_run',
      blocking: false,
      detail: '该项会真实消耗 token，快照读取不会代为执行。',
      actionKey: 'ai_text_ping',
    });
  });

  test('快照读数与品类预填建议按契约字段名映射', /* 当前回调验证计数与时间不会被前端改写。 */ () => {
    // model 是转换后的快照 UI 模型。
    const model = toSnapshot(snapshotTransport);
    expect(model.generatedAt).toBe(1_700_000_000);
    expect(model.ready).toBe(false);
    expect(model.blockingCount).toBe(1);
    expect(model.warningCount).toBe(2);
    expect(model.notRunCount).toBe(3);
    expect(model.checks).toHaveLength(1);
    expect(model.categorySuggestions).toEqual(['数码配件']);
  });

  test('快照的检查项与品类建议为非数组时归一为空数组', /* 当前回调验证异常载荷不会让页面的分组遍历失败。 */ () => {
    // broken 是两个数组字段被错误序列化的异常响应。
    const broken = { ...snapshotTransport, checks: null as never, category_suggestions: '数码配件' as never };
    // model 是归一化后的快照 UI 模型。
    const model = toSnapshot(broken);
    expect(model.checks).toEqual([]);
    expect(model.categorySuggestions).toEqual([]);
  });

  test('深度检测结果按契约映射并保留单项失败状态', /* 当前回调验证单项失败不会被整体翻成失败。 */ () => {
    // model 是转换后的检测结果 UI 模型。
    const model = toCheckRunResult({ ran_at: 1_700_000_100, checks: [{ ...checkItemTransport, status: 'fail' as const, detail: '连接失败' }] });
    expect(model.ranAt).toBe(1_700_000_100);
    expect(model.checks[0].status).toBe('fail');
    expect(model.checks[0].detail).toBe('连接失败');
  });

  test('深度检测结果的检查项为非数组时归一为空数组', /* 当前回调验证异常载荷不会让合并逻辑崩溃。 */ () => {
    expect(toCheckRunResult({ ran_at: 1, checks: undefined as never }).checks).toEqual([]);
  });

  test('草拟关键词与发货模板按契约映射且消息顺序不变', /* 当前回调验证消息发送顺序不会被前端重排。 */ () => {
    expect(toDraftKeyword({ keyword: '包邮吗', reply: '本店满 99 元包邮。' })).toEqual({ keyword: '包邮吗', reply: '本店满 99 元包邮。' });
    expect(toDraftDeliveryTemplate({ name: '默认发货', messages: ['第一句', '第二句'] })).toEqual({ name: '默认发货', messages: ['第一句', '第二句'] });
    expect(toDraftDeliveryTemplate({ name: '空模板', messages: null as never }).messages).toEqual([]);
  });

  test('草拟结果原样保留既有配置事实与全部中文声明', /* 当前回调验证覆盖确认与声明展示所依赖的字段一个都不丢。 */ () => {
    // model 是转换后的草拟结果 UI 模型。
    const model = toDraftResult(draftResponseTransport);
    expect(model.category).toBe('数码配件');
    expect(model.defaultReply).toBe('您好，客服稍后回复。');
    expect(model.existingDefaultReply).toBe('旧的默认回复');
    expect(model.shopRules).toBe('新的店铺规则');
    expect(model.existingShopRules).toBe('旧的店铺规则');
    expect(model.notices).toEqual(['本次结果只是草拟建议。', '关键词只能追加。']);
    expect(model.keywords).toHaveLength(1);
    expect(model.deliveryTemplates).toHaveLength(1);
  });

  test('草拟结果的三类集合为非数组时归一为空数组', /* 当前回调验证异常载荷不会让逐条勾选界面崩溃。 */ () => {
    // broken 是三个集合字段被错误序列化的异常响应。
    const broken = { ...draftResponseTransport, keywords: null as never, delivery_templates: 0 as never, notices: undefined as never };
    // model 是归一化后的草拟结果 UI 模型。
    const model = toDraftResult(broken);
    expect(model.keywords).toEqual([]);
    expect(model.deliveryTemplates).toEqual([]);
    expect(model.notices).toEqual([]);
  });

  test('账号摘要只保留展示与可选性判断需要的字段', /* 当前回调验证适配层不会把凭证相关字段带进 UI 模型。 */ () => {
    expect(toAccountOption(accountTransport)).toEqual({
      id: 'cookie-1',
      nickname: '小明',
      username: 'xiaoming',
      enabled: true,
      hasCookie: true,
    });
  });
});

describe('只读快照读取', /* 当前测试组验证读取快照既不触发动作端点也不提交任何请求体。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    getMock.mockResolvedValue({ data: snapshotTransport });
    postMock.mockResolvedValue({ data: { ran_at: 1, checks: [] } });
    putMock.mockResolvedValue({ data: { success: true } });
    deleteMock.mockResolvedValue({ data: { success: true } });
  });

  test('读取快照只请求快照端点且不带任何请求体', /* 当前回调验证读取快照零平台请求、零 token、零外部副作用。 */ async () => {
    // model 是读取返回的快照 UI 模型。
    const model = await getReadinessSnapshot();
    expect(getMock).toHaveBeenCalledTimes(1);
    expect(getMock).toHaveBeenCalledWith('/api/v1/readiness/snapshot', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(postMock).not.toHaveBeenCalled();
    expect(model.notRunCount).toBe(3);
  });

  test('取消信号被原样交给共享请求运行时', /* 当前回调验证调用方的取消与超时能力没有被适配层吞掉。 */ async () => {
    // controller 是测试持有的取消控制器。
    const controller = new AbortController();
    await getReadinessSnapshot({ signal: controller.signal });
    expect(runMock).toHaveBeenCalledWith(expect.any(Function), { signal: controller.signal });
  });

  test('不传控制参数时共享请求运行时收到未定义的第二参数', /* 当前回调验证默认超时由共享运行时接管而不是适配层硬编码。 */ async () => {
    await getReadinessSnapshot();
    expect(runMock.mock.calls[0][1]).toBeUndefined();
  });
});

describe('显式深度检测', /* 当前测试组验证动作键提交规则与空集合本地拦截。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    getMock.mockResolvedValue({ data: snapshotTransport });
    postMock.mockResolvedValue({ data: { ran_at: 1_700_000_100, checks: [checkItemTransport] } });
  });

  test('空动作键集合在本地拦下且不发请求', /* 当前回调验证服务端必然返回 400 的情况不会真的打到服务端。 */ async () => {
    await expect(runReadinessChecks([])).rejects.toThrow('请先勾选至少一项深度检测。');
    expect(postMock).not.toHaveBeenCalled();
  });

  test('全是空白动作键时同样在本地拦下且不发请求', /* 当前回调验证空白输入不会被当成有效动作键提交。 */ async () => {
    await expect(runReadinessChecks(['  ', ''])).rejects.toThrow('请先勾选至少一项深度检测。');
    expect(postMock).not.toHaveBeenCalled();
  });

  test('提交的动作键去除首尾空白并按首次出现顺序去重', /* 当前回调验证同一动作不会被重复提交。 */ async () => {
    await runReadinessChecks([' ai_text_ping ', 'ai_vision_ping', 'ai_text_ping']);
    expect(postMock).toHaveBeenCalledWith('/api/v1/readiness/checks', expect.objectContaining({ body: { keys: ['ai_text_ping', 'ai_vision_ping'] } }));
  });

  test('请求体只包含动作键，不包含检查项标识', /* 当前回调验证前端不会把检查项标识当作动作键提交。 */ async () => {
    await runReadinessChecks(['ai_text_ping']);
    // body 是深度检测请求实际提交的请求体。
    const body = postMock.mock.calls[0][1].body;
    expect(Object.keys(body)).toEqual(['keys']);
  });

  test('深度检测结果转换为 UI 模型', /* 当前回调验证本次实际执行的结论被原样带出。 */ async () => {
    // result 是本次检测返回的 UI 模型。
    const result = await runReadinessChecks(['ai_text_ping']);
    expect(result.ranAt).toBe(1_700_000_100);
    expect(result.checks[0].actionKey).toBe('ai_text_ping');
  });
});

describe('AI 草拟请求', /* 当前测试组验证草拟请求的两个必填字段都由使用者给出。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    postMock.mockResolvedValue({ data: draftResponseTransport });
  });

  test('账号标识为空时本地拦下且不发请求', /* 当前回调验证前端不会用占位账号去触发真实模型调用。 */ async () => {
    await expect(createReadinessDraft('   ', '数码配件')).rejects.toThrow('请先选择草拟使用的账号。');
    expect(postMock).not.toHaveBeenCalled();
  });

  test('主营品类为空时本地拦下且不发请求', /* 当前回调验证聚合预填不会被当作事实直接提交。 */ async () => {
    await expect(createReadinessDraft('cookie-1', '  ')).rejects.toThrow('请先填写主营品类。');
    expect(postMock).not.toHaveBeenCalled();
  });

  test('草拟请求只提交去除首尾空白后的账号与品类', /* 当前回调验证请求体不包含任何前端硬编码的占位值。 */ async () => {
    await createReadinessDraft(' cookie-1 ', ' 数码配件 ');
    expect(postMock).toHaveBeenCalledWith('/api/v1/readiness/drafts', expect.objectContaining({ body: { cookie_id: 'cookie-1', category: '数码配件' } }));
  });

  test('草拟结果中的既有配置与声明被原样带出', /* 当前回调验证页面强制确认与声明展示所依赖的事实没有被适配层丢弃。 */ async () => {
    // result 是草拟返回的 UI 模型。
    const result = await createReadinessDraft('cookie-1', '数码配件');
    expect(result.existingDefaultReply).toBe('旧的默认回复');
    expect(result.existingShopRules).toBe('旧的店铺规则');
    expect(result.notices).toHaveLength(2);
  });
});

describe('账号摘要读取', /* 当前测试组验证草拟账号下拉的读取端点与脏载荷归一。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    getMock.mockResolvedValue({ data: [accountTransport] });
  });

  test('账号摘要读取使用账号详情列表端点', /* 当前回调验证读取路径与契约一致。 */ async () => {
    // options 是读取返回的账号摘要列表。
    const options = await listReadinessAccountOptions();
    expect(getMock).toHaveBeenCalledWith('/api/v1/accounts/details', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(options).toHaveLength(1);
    expect(options[0].id).toBe('cookie-1');
  });

  test('账号详情响应为非数组时归一为空列表', /* 当前回调验证异常载荷不会让下拉渲染失败。 */ async () => {
    getMock.mockResolvedValue({ data: null });
    expect(await listReadinessAccountOptions()).toEqual([]);
  });
});

describe('关键词只能追加', /* 当前测试组验证关键词写入绝不触发服务端的全量覆盖分支。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    postMock.mockResolvedValue({ data: { success: true, id: 7 } });
  });

  test('追加关键词走单项端点且请求体不含批量键', /* 当前回调验证服务端读到批量键就会删掉重建全部规则，因此请求体必须没有它。 */ async () => {
    await appendKeywordReply('cookie-1', ' 包邮吗 ', ' 本店满 99 元包邮。 ');
    expect(postMock).toHaveBeenCalledWith('/api/v1/reply-rules/{cid}/items', expect.objectContaining({ params: { path: { cid: 'cookie-1' } } }));
    // body 是关键词追加请求实际提交的请求体。
    const body = postMock.mock.calls[0][1].body;
    expect(body).not.toHaveProperty('keywords');
    expect(body).toEqual({
      keyword: '包邮吗',
      expressions: ['包邮吗'],
      match_type: 'contains',
      reply: '本店满 99 元包邮。',
      item_id: '',
      item_ids: [],
      type: 'text',
      image_url: '',
    });
  });

  test('关键词为空时本地拦下且不发请求', /* 当前回调验证空关键词不会产生一条必然被服务端拒绝的规则。 */ async () => {
    await expect(appendKeywordReply('cookie-1', '   ', '回复')).rejects.toThrow('关键词不能为空。');
    expect(postMock).not.toHaveBeenCalled();
  });

  test('回复内容为空时本地拦下且不发请求', /* 当前回调验证文字类型规则必须带回复正文。 */ async () => {
    await expect(appendKeywordReply('cookie-1', '包邮吗', '  ')).rejects.toThrow('关键词回复内容不能为空。');
    expect(postMock).not.toHaveBeenCalled();
  });
});

describe('默认回复整行覆盖', /* 当前测试组验证写入前必须先读回当前整行再整行提交。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    getMock.mockResolvedValue({ data: defaultReplyTransport });
    putMock.mockResolvedValue({ data: { success: true } });
  });

  test('读取默认回复把契约字段映射为整行事实', /* 当前回调验证写入基底来自服务端当前值。 */ async () => {
    // row 是读取返回的默认回复整行事实。
    const row = await readAccountDefaultReply('cookie-1');
    expect(getMock).toHaveBeenCalledWith('/api/v1/default-replies/{cid}', expect.objectContaining({ params: { path: { cid: 'cookie-1' } } }));
    expect(row).toEqual({ enabled: true, replyContent: '旧默认回复', replyImageUrl: '', replyLibraryImageId: 0, replyOnce: true });
  });

  test('读取默认回复兼容历史包裹对象', /* 当前回调验证包裹层不会让整行事实退化成全零值。 */ async () => {
    getMock.mockResolvedValue({ data: { data: defaultReplyTransport } });
    // row 是读取返回的默认回复整行事实。
    const row = await readAccountDefaultReply('cookie-1');
    expect(row.replyContent).toBe('旧默认回复');
    expect(row.replyOnce).toBe(true);
  });

  test('账号未配置默认回复时读取到全零基底', /* 当前回调验证服务端返回的未配置占位不会让写入基底出现脏值。 */ async () => {
    getMock.mockResolvedValue({ data: { enabled: false, reply_content: '', reply_once: false } });
    // row 是读取返回的默认回复整行事实。
    const row = await readAccountDefaultReply('cookie-1');
    expect(row).toEqual({ enabled: false, replyContent: '', replyImageUrl: '', replyLibraryImageId: 0, replyOnce: false });
  });

  test('写入前先读取当前整行，再只替换正文整行提交', /* 当前回调验证覆盖写入不会静默冲掉同行其它字段。 */ async () => {
    await saveAccountDefaultReply('cookie-1', '新的默认回复');
    expect(getMock).toHaveBeenCalledTimes(1);
    expect(putMock).toHaveBeenCalledWith('/api/v1/default-replies/{cid}', expect.objectContaining({ params: { path: { cid: 'cookie-1' } } }));
    // body 是默认回复写入实际提交的请求体。
    const body = putMock.mock.calls[0][1].body;
    expect(body).toEqual({
      enabled: true,
      reply_content: '新的默认回复',
      reply_image_url: '',
      reply_library_image_id: 0,
      reply_once: true,
    });
  });

  test('引用图片库时写入体清空图片地址', /* 当前回调验证图片地址与图片库主键互斥，避免服务端把两者同时生效。 */ async () => {
    getMock.mockResolvedValue({ data: { ...defaultReplyTransport, reply_image_url: 'https://example.invalid/legacy.png', reply_library_image_id: 9 } });
    await saveAccountDefaultReply('cookie-1', '新的默认回复');
    // body 是默认回复写入实际提交的请求体。
    const body = putMock.mock.calls[0][1].body;
    expect(body.reply_library_image_id).toBe(9);
    expect(body.reply_image_url).toBe('');
  });

  test('未引用图片库时写入体保留当前图片地址', /* 当前回调验证只改正文不会顺手删掉已配置的图片回复。 */ async () => {
    getMock.mockResolvedValue({ data: { ...defaultReplyTransport, reply_image_url: 'https://example.invalid/legacy.png' } });
    await saveAccountDefaultReply('cookie-1', '新的默认回复');
    expect(putMock.mock.calls[0][1].body.reply_image_url).toBe('https://example.invalid/legacy.png');
  });
});

describe('发货模板创建', /* 当前测试组验证发货模板按用户级归属提交且消息顺序不变。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    postMock.mockResolvedValue({ data: { success: true, id: 3 } });
  });

  test('发货模板按消息顺序逐条提交且默认启用', /* 当前回调验证发送顺序与启用状态由前端显式给出。 */ async () => {
    await createReadinessDeliveryTemplate({ name: '默认发货', messages: ['第一句', '第二句'] });
    expect(postMock).toHaveBeenCalledWith('/api/v1/delivery-templates', expect.objectContaining({
      body: { name: '默认发货', enabled: true, messages: [{ content: '第一句' }, { content: '第二句' }] },
    }));
  });

  test('空消息列表提交空数组而不是跳过请求', /* 当前回调验证模板结构由使用者勾选决定，前端不擅自补内容。 */ async () => {
    await createReadinessDeliveryTemplate({ name: '空模板', messages: [] });
    expect(postMock.mock.calls[0][1].body.messages).toEqual([]);
  });
});

describe('店铺规则整行覆盖', /* 当前测试组验证店铺规则写入前必须先读回账号 AI 设置整行。 */ () => {
  beforeEach(/* 当前回调重置契约替身并恢复共享请求运行时的直通实现。 */ () => {
    vi.clearAllMocks();
    runMock.mockImplementation(/* runImplementation 直接执行适配层构造的请求动作并返回成功数据。 */ async (/* execute 是适配层构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data);
    getMock.mockResolvedValue({ data: aiSettingsTransport });
    putMock.mockResolvedValue({ data: { success: true } });
  });

  test('读取账号 AI 设置把十四个字段映射为整行事实', /* 当前回调验证写入基底覆盖了全部同行字段。 */ async () => {
    // row 是读取返回的账号 AI 设置整行事实。
    const row = await readAccountAISettings('cookie-1');
    expect(getMock).toHaveBeenCalledWith('/api/v1/settings/ai-reply/{cookie_id}', expect.objectContaining({ params: { path: { cookie_id: 'cookie-1' } } }));
    expect(row).toEqual({
      aiEnabled: true,
      autoAdjustPriceEnabled: true,
      reversePriceEnabled: true,
      maxDiscountPercent: 15,
      maxDiscountAmount: 20,
      maxBargainRounds: 4,
      maxCompletionTokens: 512,
      customPrompts: '旧店铺规则',
      aiMode: 'full_service',
      salesStrategy: 'smart_sales',
      maxCallsPerChat: 8,
      maxCallsPerMessage: 2,
      maxDurationMsPerChat: 30_000,
      maxDurationMsPerMessage: 6_000,
    });
  });

  test('账号从未保存过配置时读取到安全默认值', /* 当前回调验证默认值不会让写入请求越界被服务端拒绝。 */ async () => {
    getMock.mockResolvedValue({ data: {} });
    // row 是读取返回的账号 AI 设置整行事实。
    const row = await readAccountAISettings('cookie-1');
    expect(row.aiEnabled).toBe(false);
    expect(row.maxDiscountPercent).toBe(10);
    expect(row.maxDiscountAmount).toBe(100);
    expect(row.maxBargainRounds).toBe(3);
    expect(row.aiMode).toBe('bargain_only');
    expect(row.salesStrategy).toBe('standard');
    expect(row.customPrompts).toBe('');
  });

  test('写入前先读取当前整行，再只替换自定义提示词整行提交', /* 当前回调验证覆盖写入不会静默关闭已开启的开关或改掉预算护栏。 */ async () => {
    await saveAccountShopRules('cookie-1', '新的店铺规则');
    expect(getMock).toHaveBeenCalledTimes(1);
    expect(putMock).toHaveBeenCalledWith('/api/v1/settings/ai-reply/{cookie_id}', expect.objectContaining({ params: { path: { cookie_id: 'cookie-1' } } }));
    // body 是店铺规则写入实际提交的请求体。
    const body = putMock.mock.calls[0][1].body;
    expect(body).toEqual({
      ai_enabled: true,
      auto_adjust_price_enabled: true,
      reverse_price_enabled: true,
      max_discount_percent: 15,
      max_discount_amount: 20,
      max_bargain_rounds: 4,
      max_completion_tokens: 512,
      custom_prompts: '新的店铺规则',
      ai_mode: 'full_service',
      sales_strategy: 'smart_sales',
      max_calls_per_chat: 8,
      max_calls_per_message: 2,
      max_duration_ms_per_chat: 30_000,
      max_duration_ms_per_message: 6_000,
    });
  });

  test('写入体不依赖服务端的省略保留语义', /* 当前回调验证十四个字段全部显式给出，避免旧响应把开关静默关闭。 */ async () => {
    await saveAccountShopRules('cookie-1', '新的店铺规则');
    // body 是店铺规则写入实际提交的请求体。
    const body = putMock.mock.calls[0][1].body;
    expect(Object.keys(body)).toHaveLength(14);
    for (const field /* field 是写入体中的单个字段名。 */ of Object.keys(body)) {
      expect(body[field]).not.toBeUndefined();
    }
  });
});

describe('失败提示固定为中文', /* 当前测试组验证界面永远不会回显上游原始报错、凭证或模型返回内容。 */ () => {
  // upstreamPayload 是模拟服务端统一错误信封；其中的 message 绝不能出现在用户可见文案里。
  const upstreamPayload = { code: 'readiness_failed', message: 'upstream-secret-detail-do-not-show', request_id: 'req-1' };

  test('七种已登记状态码各得到固定中文提示', /* 当前回调验证覆盖任务要求的全部失败状态码。 */ () => {
    // expectedMessages 是状态码到固定中文提示的期望映射。
    const expectedMessages: Readonly<Record<number, string>> = {
      400: '请求参数无效，请检查勾选的检测项与输入内容后重试。',
      401: '登录状态已失效，请重新登录后再试。',
      403: '当前登录用户无权执行该操作。',
      404: '目标账号不存在或不属于当前登录用户，本次没有调用任何模型。',
      409: '当前账号的 AI 议价与固定规则改价配置冲突，请先在账号 AI 设置中调整。',
      500: '服务内部处理失败，请稍后重试。',
      502: 'AI 上游服务不可用，本次草拟未完成，请稍后重试。',
    };
    for (const [status, expected] /* [status, expected] 是当前待校验的状态码与期望文案。 */ of Object.entries(expectedMessages)) {
      expect(toReadinessErrorMessage(new ApiError(Number(status), upstreamPayload), '兜底提示')).toBe(expected);
    }
  });

  test('已登记状态码的提示不含上游原始报错文本', /* 当前回调验证用户不会看到服务端内部信息。 */ () => {
    for (const status /* status 是当前待校验的状态码。 */ of [400, 401, 403, 404, 409, 500, 502]) {
      expect(toReadinessErrorMessage(new ApiError(status, upstreamPayload), '兜底提示')).not.toContain('upstream-secret-detail-do-not-show');
    }
  });

  test('未登记状态码回退为调用方给定的兜底提示', /* 当前回调验证未知状态码不会把上游原文透出。 */ () => {
    expect(toReadinessErrorMessage(new ApiError(418, upstreamPayload), '读取开卖就绪快照失败，请稍后重试。')).toBe('读取开卖就绪快照失败，请稍后重试。');
  });

  test('取消与超时得到固定中文提示', /* 当前回调验证共享运行时抛出的取消与超时语义能被识别。 */ () => {
    expect(toReadinessErrorMessage(new Error('请求已取消'), '兜底提示')).toBe('请求已取消。');
    expect(toReadinessErrorMessage(new Error('请求超时，请稍后重试'), '兜底提示')).toBe('请求超时，请稍后重试。');
  });

  test('其它失败原因一律回退为兜底提示', /* 当前回调验证未知异常不会把内部堆栈或原文展示给用户。 */ () => {
    expect(toReadinessErrorMessage(new Error('TypeError: cannot read property'), '兜底提示')).toBe('兜底提示');
    expect(toReadinessErrorMessage('字符串失败原因', '兜底提示')).toBe('兜底提示');
    expect(toReadinessErrorMessage(undefined, '兜底提示')).toBe('兜底提示');
  });

  test('取消与超时被识别为可静默收口的失败', /* 当前回调验证被取代的旧请求不会把失败提示写进当前界面。 */ () => {
    expect(isReadinessAbortError(new Error('请求已取消'))).toBe(true);
    expect(isReadinessAbortError(new Error('请求超时，请稍后重试'))).toBe(true);
    expect(isReadinessAbortError(new ApiError(500, upstreamPayload))).toBe(false);
    expect(isReadinessAbortError(new Error('其它失败'))).toBe(false);
    expect(isReadinessAbortError('请求已取消')).toBe(false);
  });
});
