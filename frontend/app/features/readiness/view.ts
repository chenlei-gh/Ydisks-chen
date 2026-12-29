// readiness 的展示派生层：只做纯计算，不持有任何状态，也不发起任何请求。
// 页面与组件通过它把服务端事实转换成展示结构，避免把可派生值存进 state。
import type {
  ReadinessAccountOption,
  ReadinessCheckGroupView,
  ReadinessCheckItem,
  ReadinessCheckStatus,
  ReadinessSnapshot,
  ReadinessTally,
} from './types';

/** readinessStatusLabels 保存四种自检状态对应的中文展示文案；not_run 必须明确告诉使用者该项尚未执行。 */
const readinessStatusLabels: Readonly<Record<ReadinessCheckStatus, string>> = {
  pass: '已通过',
  warn: '存在隐患',
  fail: '未通过',
  not_run: '尚未检测',
};

/** readinessStatusBadgeClasses 保存四种自检状态对应的徽标样式类名；全部是设计令牌类名，源码里不出现任何色值。 */
const readinessStatusBadgeClasses: Readonly<Record<ReadinessCheckStatus, string>> = {
  pass: 'border-emerald-200 bg-emerald-50 text-emerald-700',
  warn: 'border-amber-200 bg-amber-50 text-amber-700',
  fail: 'border-red-200 bg-red-50 text-red-700',
  not_run: 'border-slate-200 bg-slate-100 text-slate-600',
};

/**
 * readinessStatusLabel 返回单项自检状态的中文展示文案。
 * status 是契约保证的四种状态之一；返回值可直接展示，不含任何上游原文。
 */
export const readinessStatusLabel = (status: ReadinessCheckStatus): string => readinessStatusLabels[status];

/**
 * readinessStatusBadgeClass 返回单项自检状态徽标的样式类名。
 * status 是契约保证的四种状态之一；返回值只包含设计令牌类名，组件不需要再判断语义色。
 */
export const readinessStatusBadgeClass = (status: ReadinessCheckStatus): string => readinessStatusBadgeClasses[status];

/**
 * groupReadinessChecks 把快照里的检查项按业务分组聚合成展示单元。
 * checks 是快照返回的全部检查项；返回值保持接口给出的分组首次出现顺序与组内顺序，不会生成空分组。
 */
export const groupReadinessChecks = (checks: ReadinessCheckItem[]): ReadinessCheckGroupView[] => {
  // groupNames 是按首次出现顺序排列的不重复分组名称；分组名称由服务端给出，前端不重命名也不合并。
  const groupNames = [...new Set(checks.map(/* item 是待提取分组名称的单项结论。 */ item => item.group))];
  // groups 是按分组名称顺序聚合出的展示单元；组内顺序保持接口返回顺序。
  return groupNames.map(/* name 是当前聚合的分组名称。 */ name => ({
    group: name,
    items: checks.filter(/* item 是待判断是否属于当前分组的单项结论。 */ item => item.group === name),
  }));
};

/**
 * readinessActionKeys 收集当前快照里全部可显式触发的深度检测动作键。
 * checks 是快照返回的全部检查项；只要动作键非空就说明该项提供显式入口。
 * 服务端不持久化深度检测结论，因此快照里的动作项恒为 not_run，但已执行过的项必须仍然可以重新检测，
 * 所以本函数不看状态，只看动作键；返回值按首次出现顺序去重。
 */
export const readinessActionKeys = (checks: ReadinessCheckItem[]): string[] => {
  // keys 是全部带动作键的检查项动作键；动作键为空串说明该项无需显式动作，必须排除。
  const keys = checks
    .filter(/* item 是待筛选的检查项结论。 */ item => item.actionKey.length > 0)
    .map(/* item 是已确认带动作键的检查项。 */ item => item.actionKey);
  // uniqueKeys 是按首次出现顺序去重后的动作键集合，避免同一动作被重复提交。
  return [...new Set(keys)];
};

/**
 * tallyReadinessChecks 按服务端 summarize 的同一规则从检查项列表统计四项就绪读数。
 * checks 是当前展示的检查项列表；返回值与快照字段语义一致。
 * 深度检测结论不会写回服务端，因此界面读数必须由展示列表重新统计，否则会与服务端事实矛盾。
 */
export const tallyReadinessChecks = (checks: ReadinessCheckItem[]): ReadinessTally => ({
  // blockingItems 是失败且阻塞开卖的检查项；它们同时决定就绪结论与阻塞条数。
  ready: !checks.some(/* item 是待判断是否阻塞开卖的单项结论。 */ item => item.blocking && item.status === 'fail'),
  blockingCount: checks.filter(/* item 是待判断是否阻塞开卖的单项结论。 */ item => item.blocking && item.status === 'fail').length,
  warningCount: checks.filter(/* item 是待判断是否为隐患的单项结论。 */ item => item.status === 'warn').length,
  notRunCount: checks.filter(/* item 是待判断是否尚未检测的单项结论。 */ item => item.status === 'not_run').length,
});

/**
 * applyExecutedReadinessChecks 把一次显式深度检测实际执行的结论覆盖进当前快照。
 * snapshot 是界面当前持有的服务端快照；executed 是本次实际执行的结论，按 key 覆盖同名旧结论，快照里没有的 key 追加在末尾。
 * 返回值保持快照原有检查项顺序，并用合并后的列表重新统计四项读数；snapshot 为 null 时原样返回 null。
 */
export const applyExecutedReadinessChecks = (snapshot: ReadinessSnapshot | null, executed: ReadinessCheckItem[]): ReadinessSnapshot | null => {
  if (!snapshot) return snapshot;
  // merged 是按 key 覆盖后的检查项列表，保持快照原有顺序。
  const merged = snapshot.checks.map(/* item 是快照中原有的单项结论。 */ item => {
    // replacement 是本次检测给出的同名新结论；本次没有执行该项时保留旧结论。
    const replacement = executed.find(/* candidate 是本次执行结果中的候选结论。 */ candidate => candidate.key === item.key);
    return replacement ?? item;
  });
  // knownKeys 是合并列表中已存在的检查项标识集合，用于识别必须追加的本次新结论。
  const knownKeys = new Set(merged.map(/* item 是合并列表中的单项结论。 */ item => item.key));
  // appended 是快照中不存在、只能追加到末尾的本次结论。
  const appended = executed.filter(/* item 是本次执行结果中的候选结论。 */ item => !knownKeys.has(item.key));
  // checks 是合并并追加后的完整展示列表。
  const checks = [...merged, ...appended];
  return { ...snapshot, ...tallyReadinessChecks(checks), checks };
};

/**
 * selectableReadinessAccounts 过滤出可以用于 AI 草拟的账号。
 * accounts 是当前登录用户可见的非敏感账号摘要；只有启用且持有有效凭证的账号才能发起草拟，
 * 其余账号被排除在可选列表之外，避免使用者选中后必然失败。
 */
export const selectableReadinessAccounts = (accounts: ReadinessAccountOption[]): ReadinessAccountOption[] =>
  accounts.filter(/* account 是待判断可选性的账号摘要。 */ account => account.enabled && account.hasCookie);

/**
 * readinessAccountLabel 返回账号下拉里的展示名称。
 * account 是非敏感账号摘要；昵称为空时回退到登录名，两者都为空时回退到账号标识，保证下拉不会出现空白项。
 */
export const readinessAccountLabel = (account: ReadinessAccountOption): string => account.nickname || account.username || account.id;

/**
 * formatReadinessTimestamp 把契约给出的 Unix 秒时间戳格式化为本地中文时间。
 * unixSeconds 是快照生成时间，单位为 Unix 秒；返回值只用于展示，不参与任何比较或计算。
 * 时间戳无效时回退为占位文案，页面不会因为脏数据抛错。
 */
export const formatReadinessTimestamp = (unixSeconds: number): string => {
  // milliseconds 是把 Unix 秒换算成日期对象所需的毫秒值。
  const milliseconds = unixSeconds * 1000;
  // date 是换算后的本地时间对象。
  const date = new Date(milliseconds);
  if (Number.isNaN(date.getTime())) return '时间未知';
  return date.toLocaleString('zh-CN', { hour12: false });
};
