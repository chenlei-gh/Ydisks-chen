import { describe, expect, test } from 'vitest';
import type { ReadinessAccountOption, ReadinessCheckItem, ReadinessSnapshot } from './types';
import {
  applyExecutedReadinessChecks,
  formatReadinessTimestamp,
  groupReadinessChecks,
  readinessAccountLabel,
  readinessActionKeys,
  readinessStatusBadgeClass,
  readinessStatusLabel,
  selectableReadinessAccounts,
  tallyReadinessChecks,
} from './view';

/**
 * makeItem 构造一条测试用检查项结论。
 * overrides 允许单个用例只覆盖关心的字段，其余字段使用「已通过、非阻塞、无动作键」的默认值。
 */
const makeItem = (overrides: Partial<ReadinessCheckItem> = {}): ReadinessCheckItem => ({
  key: 'item-key',
  title: '检查项',
  group: '账号',
  status: 'pass',
  blocking: false,
  detail: '结论说明',
  actionKey: '',
  ...overrides,
});

/**
 * makeSnapshot 构造一份测试用快照。
 * checks 是本用例关心的检查项列表；overrides 允许覆盖读数与预填建议等字段。
 */
const makeSnapshot = (checks: ReadinessCheckItem[], overrides: Partial<ReadinessSnapshot> = {}): ReadinessSnapshot => ({
  generatedAt: 1_700_000_000,
  ready: true,
  blockingCount: 0,
  warningCount: 0,
  notRunCount: 0,
  checks,
  categorySuggestions: [],
  ...overrides,
});

/**
 * makeAccount 构造一条测试用非敏感账号摘要。
 * overrides 允许单个用例只覆盖启用状态与凭证持有情况。
 */
const makeAccount = (overrides: Partial<ReadinessAccountOption> = {}): ReadinessAccountOption => ({
  id: 'cookie-1',
  nickname: '小明',
  username: 'xiaoming',
  enabled: true,
  hasCookie: true,
  ...overrides,
});

describe('状态文案与徽标', /* 当前测试组验证四种自检状态都能得到明确的中文文案与徽标类名。 */ () => {
  test('尚未检测必须显示为「尚未检测」而不是通过或失败', /* 当前回调验证 not_run 不会被渲染成已通过或未通过。 */ () => {
    expect(readinessStatusLabel('not_run')).toBe('尚未检测');
    expect(readinessStatusLabel('pass')).toBe('已通过');
    expect(readinessStatusLabel('warn')).toBe('存在隐患');
    expect(readinessStatusLabel('fail')).toBe('未通过');
  });

  test('四种状态各自得到互不相同的徽标类名', /* 当前回调验证徽标样式按状态区分，不会把四种状态渲染成同一种视觉。 */ () => {
    // badgeClasses 是四种状态各自的徽标类名集合。
    const badgeClasses = (['pass', 'warn', 'fail', 'not_run'] as const).map(/* status 是待取徽标类名的单个状态。 */ status => readinessStatusBadgeClass(status));
    expect(new Set(badgeClasses).size).toBe(4);
    for (const badgeClass /* badgeClass 是单个状态的徽标类名。 */ of badgeClasses) {
      expect(badgeClass.length).toBeGreaterThan(0);
    }
  });
});

describe('groupReadinessChecks', /* 当前测试组验证分组聚合保持接口顺序且不产生空分组。 */ () => {
  test('同名分组跨位置出现时仍聚合为一组并保持首次出现顺序', /* 当前回调验证分组顺序来自首次出现位置而不是字母序。 */ () => {
    // checks 是同名分组被其它分组隔开的检查项列表。
    const checks = [
      makeItem({ key: 'a', group: '通知' }),
      makeItem({ key: 'b', group: '账号' }),
      makeItem({ key: 'c', group: '通知' }),
    ];
    // groups 是聚合后的展示单元。
    const groups = groupReadinessChecks(checks);
    expect(groups.map(/* group 是单个展示单元。 */ group => group.group)).toEqual(['通知', '账号']);
    expect(groups[0].items.map(/* item 是该分组下的单项结论。 */ item => item.key)).toEqual(['a', 'c']);
    expect(groups[1].items.map(/* item 是该分组下的单项结论。 */ item => item.key)).toEqual(['b']);
  });

  test('空检查项列表不生成任何分组', /* 当前回调验证空快照不会渲染出空分组卡片。 */ () => {
    expect(groupReadinessChecks([])).toEqual([]);
  });

  test('组内顺序保持接口返回顺序', /* 当前回调验证前端不重排组内检查项。 */ () => {
    // checks 是同一分组下顺序敏感的三条结论。
    const checks = [makeItem({ key: 'z' }), makeItem({ key: 'y' }), makeItem({ key: 'x' })];
    // groups 是聚合结果。
    const groups = groupReadinessChecks(checks);
    expect(groups).toHaveLength(1);
    expect(groups[0].items.map(/* item 是该分组下的单项结论。 */ item => item.key)).toEqual(['z', 'y', 'x']);
  });
});

describe('readinessActionKeys', /* 当前测试组验证可显式触发的动作键收集规则。 */ () => {
  test('动作键为空串的检查项不提供深度检测入口', /* 当前回调验证无需显式动作的项不会出现在提交集合里。 */ () => {
    // checks 是混合了有无动作键的检查项列表。
    const checks = [makeItem({ key: 'a', actionKey: '' }), makeItem({ key: 'b', actionKey: 'ai_text_ping' })];
    expect(readinessActionKeys(checks)).toEqual(['ai_text_ping']);
  });

  test('重复动作键按首次出现顺序去重', /* 当前回调验证同一动作不会被重复提交给服务端。 */ () => {
    // checks 是两个检查项共享同一动作键的列表。
    const checks = [
      makeItem({ key: 'a', actionKey: 'ai_text_ping' }),
      makeItem({ key: 'b', actionKey: 'ai_vision_ping' }),
      makeItem({ key: 'c', actionKey: 'ai_text_ping' }),
    ];
    expect(readinessActionKeys(checks)).toEqual(['ai_text_ping', 'ai_vision_ping']);
  });

  test('已执行过的动作项仍然可以重新检测', /* 当前回调验证动作键收集不看状态，否则使用者改完配置后无法重跑。 */ () => {
    // checks 是状态已经变成通过的动作项。
    const checks = [makeItem({ key: 'a', status: 'pass', actionKey: 'notification_channel_send_test' })];
    expect(readinessActionKeys(checks)).toEqual(['notification_channel_send_test']);
  });

  test('空检查项列表不产生任何动作键', /* 当前回调验证没有快照时不会凭空产生可提交的动作键。 */ () => {
    expect(readinessActionKeys([])).toEqual([]);
  });
});

describe('tallyReadinessChecks', /* 当前测试组验证四项就绪读数与服务端 summarize 完全一致的统计规则。 */ () => {
  test('阻塞且失败的项才阻塞开卖并计入阻塞条数', /* 当前回调验证 blocking 与 fail 必须同时成立才计数。 */ () => {
    // checks 是包含一条阻塞失败项的列表。
    const checks = [makeItem({ key: 'a', blocking: true, status: 'fail' })];
    expect(tallyReadinessChecks(checks)).toEqual({ ready: false, blockingCount: 1, warningCount: 0, notRunCount: 0 });
  });

  test('非阻塞的失败项不阻塞开卖', /* 当前回调验证仅 status 为 fail 不足以阻塞开卖。 */ () => {
    // checks 是包含一条非阻塞失败项的列表。
    const checks = [makeItem({ key: 'a', blocking: false, status: 'fail' })];
    expect(tallyReadinessChecks(checks)).toEqual({ ready: true, blockingCount: 0, warningCount: 0, notRunCount: 0 });
  });

  test('阻塞但仅是隐患的项不阻塞开卖但计入隐患条数', /* 当前回调验证 warn 永不阻塞开卖。 */ () => {
    // checks 是包含一条阻塞隐患项的列表。
    const checks = [makeItem({ key: 'a', blocking: true, status: 'warn' })];
    expect(tallyReadinessChecks(checks)).toEqual({ ready: true, blockingCount: 0, warningCount: 1, notRunCount: 0 });
  });

  test('尚未检测的项计入未检测条数且不阻塞开卖', /* 当前回调验证 not_run 不会把就绪结论翻成未就绪。 */ () => {
    // checks 是包含一条阻塞但尚未检测项的列表。
    const checks = [makeItem({ key: 'a', blocking: true, status: 'not_run' })];
    expect(tallyReadinessChecks(checks)).toEqual({ ready: true, blockingCount: 0, warningCount: 0, notRunCount: 1 });
  });

  test('混合列表同时统计四项读数', /* 当前回调验证四类状态共存时各项计数互不串扰。 */ () => {
    // checks 是四种状态共存的列表。
    const checks = [
      makeItem({ key: 'a', blocking: true, status: 'fail' }),
      makeItem({ key: 'b', blocking: true, status: 'fail' }),
      makeItem({ key: 'c', status: 'warn' }),
      makeItem({ key: 'd', status: 'not_run' }),
      makeItem({ key: 'e', status: 'pass' }),
    ];
    expect(tallyReadinessChecks(checks)).toEqual({ ready: false, blockingCount: 2, warningCount: 1, notRunCount: 1 });
  });

  test('空列表视为已就绪且四项读数全为零', /* 当前回调验证没有检查项时不会误报阻塞。 */ () => {
    expect(tallyReadinessChecks([])).toEqual({ ready: true, blockingCount: 0, warningCount: 0, notRunCount: 0 });
  });
});

describe('applyExecutedReadinessChecks', /* 当前测试组验证显式深度检测结论并入本地快照的合并规则。 */ () => {
  test('快照为空时原样返回空', /* 当前回调验证没有快照时不会凭空造出一份快照。 */ () => {
    expect(applyExecutedReadinessChecks(null, [makeItem({ key: 'a' })])).toBeNull();
  });

  test('同名结论按 key 覆盖且保持快照原有顺序', /* 当前回调验证覆盖不会打乱检查项顺序也不会产生重复项。 */ () => {
    // snapshot 是两条动作项都尚未检测的快照。
    const snapshot = makeSnapshot([
      makeItem({ key: 'a', actionKey: 'ai_text_ping', status: 'not_run' }),
      makeItem({ key: 'b', actionKey: 'ai_vision_ping', status: 'not_run' }),
    ]);
    // executed 是本次只执行了第一项的结论。
    const executed = [makeItem({ key: 'a', actionKey: 'ai_text_ping', status: 'pass', detail: '连通正常' })];
    // merged 是合并后的快照。
    const merged = applyExecutedReadinessChecks(snapshot, executed);
    expect(merged?.checks.map(/* item 是合并后的单项结论。 */ item => item.key)).toEqual(['a', 'b']);
    expect(merged?.checks[0].status).toBe('pass');
    expect(merged?.checks[0].detail).toBe('连通正常');
    expect(merged?.checks[1].status).toBe('not_run');
  });

  test('快照中不存在的结论追加在末尾', /* 当前回调验证服务端新增的检查项不会丢失。 */ () => {
    // snapshot 是只有一条结论的快照。
    const snapshot = makeSnapshot([makeItem({ key: 'a' })]);
    // executed 是包含一条快照中没有的结论。
    const executed = [makeItem({ key: 'new', title: '新增项' })];
    // merged 是合并后的快照。
    const merged = applyExecutedReadinessChecks(snapshot, executed);
    expect(merged?.checks.map(/* item 是合并后的单项结论。 */ item => item.key)).toEqual(['a', 'new']);
  });

  test('合并后按新列表重新统计四项读数', /* 当前回调验证读数不会停留在服务端旧事实上。 */ () => {
    // snapshot 是读数全为零且动作项尚未检测的快照。
    const snapshot = makeSnapshot([makeItem({ key: 'a', blocking: true, actionKey: 'ai_text_ping', status: 'not_run' })]);
    // executed 是本次检测把该项翻成失败。
    const executed = [makeItem({ key: 'a', blocking: true, actionKey: 'ai_text_ping', status: 'fail' })];
    // merged 是合并后的快照。
    const merged = applyExecutedReadinessChecks(snapshot, executed);
    expect(merged?.ready).toBe(false);
    expect(merged?.blockingCount).toBe(1);
    expect(merged?.notRunCount).toBe(0);
  });

  test('合并保留快照的生成时刻与品类预填建议', /* 当前回调验证合并只改写检查项与读数，不破坏其它服务端事实。 */ () => {
    // snapshot 是带有品类预填建议的快照。
    const snapshot = makeSnapshot([makeItem({ key: 'a' })], { generatedAt: 42, categorySuggestions: ['数码配件'] });
    // merged 是并入一条无关结论后的快照。
    const merged = applyExecutedReadinessChecks(snapshot, [makeItem({ key: 'b' })]);
    expect(merged?.generatedAt).toBe(42);
    expect(merged?.categorySuggestions).toEqual(['数码配件']);
  });

  test('本次没有执行任何项时快照保持不变', /* 当前回调验证空执行结果不会把读数清零。 */ () => {
    // snapshot 是含一条隐患项的快照。
    const snapshot = makeSnapshot([makeItem({ key: 'a', status: 'warn' })]);
    // merged 是并入空执行结果后的快照。
    const merged = applyExecutedReadinessChecks(snapshot, []);
    expect(merged?.checks).toHaveLength(1);
    expect(merged?.warningCount).toBe(1);
  });
});

describe('账号可选项与展示名称', /* 当前测试组验证草拟账号下拉的可选性过滤与展示兜底。 */ () => {
  test('只有已启用且持有凭证的账号进入可选列表', /* 当前回调验证必然失败的账号不会被使用者选中。 */ () => {
    // accounts 是混合了可用、停用与无凭证账号的列表。
    const accounts = [
      makeAccount({ id: 'cookie-1' }),
      makeAccount({ id: 'cookie-2', enabled: false }),
      makeAccount({ id: 'cookie-3', hasCookie: false }),
      makeAccount({ id: 'cookie-4' }),
    ];
    expect(selectableReadinessAccounts(accounts).map(/* account 是可选账号。 */ account => account.id)).toEqual(['cookie-1', 'cookie-4']);
  });

  test('空账号列表不产生任何可选项', /* 当前回调验证没有账号时不会渲染出空白选项。 */ () => {
    expect(selectableReadinessAccounts([])).toEqual([]);
  });

  test('展示名称按昵称、登录名、账号标识依次兜底', /* 当前回调验证下拉不会出现空白项。 */ () => {
    expect(readinessAccountLabel(makeAccount({ nickname: '小明', username: 'xiaoming' }))).toBe('小明');
    expect(readinessAccountLabel(makeAccount({ nickname: '', username: 'xiaoming' }))).toBe('xiaoming');
    expect(readinessAccountLabel(makeAccount({ id: 'cookie-9', nickname: '', username: '' }))).toBe('cookie-9');
  });
});

describe('formatReadinessTimestamp', /* 当前测试组验证快照生成时刻的格式化与脏值兜底。 */ () => {
  test('有效 Unix 秒时间戳格式化为包含年份的本地时间', /* 当前回调验证契约给出的秒级时间戳能被正确换算。 */ () => {
    // unixSeconds 是 2024 年年中某一时刻的 Unix 秒；选年中可避免时区跨越年份边界。
    const unixSeconds = Date.UTC(2024, 5, 15, 12, 0, 0) / 1000;
    // formatted 是格式化后的展示文案。
    const formatted = formatReadinessTimestamp(unixSeconds);
    expect(formatted).not.toBe('时间未知');
    expect(formatted).toContain('2024');
  });

  test('无效时间戳回退为占位文案而不是抛错', /* 当前回调验证脏数据不会让页面崩溃。 */ () => {
    expect(formatReadinessTimestamp(Number.NaN)).toBe('时间未知');
    expect(formatReadinessTimestamp(Number.POSITIVE_INFINITY)).toBe('时间未知');
  });
});
