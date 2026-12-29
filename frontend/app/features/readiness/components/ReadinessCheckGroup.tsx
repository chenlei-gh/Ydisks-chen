import React from 'react';
import type { ReadinessCheckGroupView } from '../types';
import { readinessStatusBadgeClass, readinessStatusLabel } from '../view';

/** ReadinessCheckGroupProps 描述单个分组卡片接收的展示数据与深度检测勾选入口。 */
interface ReadinessCheckGroupProps {
  /** group 是按业务域聚合后的检查项展示单元；组件只展示它，不重排、不合并、不重算任何读数。 */
  group: ReadinessCheckGroupView;
  /** selectedActionKeys 是使用者当前勾选待执行的动作键集合；空集合表示本次不会执行任何深度检测。 */
  selectedActionKeys: string[];
  /** onToggleActionKey 在使用者切换某一项的深度检测勾选时触发；勾选本身不发起任何请求。 */
  onToggleActionKey: (actionKey: string) => void;
  /** checking 表示显式深度检测是否正在等待；为真时禁用全部勾选入口，避免在飞期间改变本次执行范围。 */
  checking: boolean;
}

// ReadinessCheckGroup 渲染一个业务分组下的全部检查项：状态徽标、阻塞标记、中文结论说明与深度检测勾选入口。
// 深度检测入口只对动作键非空的项渲染；勾选本身零请求、零 token、零外部副作用，真正执行只在页面点击按钮时发生。
const ReadinessCheckGroup: React.FC<ReadinessCheckGroupProps> = ({ group, selectedActionKeys, onToggleActionKey, checking }) => (
  <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby={`readiness-group-${group.group}`}>
    <h3 id={`readiness-group-${group.group}`} className="font-black text-slate-900">{group.group}</h3>
    <ul className="mt-4 space-y-3">
      {group.items.map(/* item 是当前分组下的单项自检结论。 */ item => (
        <li key={item.key} className="rounded-2xl border border-slate-100 bg-slate-50 p-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <p className="text-sm font-bold text-slate-900">{item.title}</p>
              <p className="mt-1 whitespace-pre-wrap text-xs text-slate-600">{item.detail}</p>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              {item.blocking && <span className="rounded-full border border-slate-200 bg-white px-2 py-1 text-xs font-bold text-slate-600">失败即阻塞开卖</span>}
              <span className={`rounded-full border px-2 py-1 text-xs font-bold ${readinessStatusBadgeClass(item.status)}`}>{readinessStatusLabel(item.status)}</span>
            </div>
          </div>
          {item.actionKey.length > 0 && (
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <input
                id={`readiness-action-${item.key}`}
                type="checkbox"
                className="h-4 w-4 rounded border-slate-300"
                checked={selectedActionKeys.includes(item.actionKey)}
                disabled={checking}
                onChange={/* toggleAction 使用者切换该项的深度检测勾选；勾选本身不发起请求。 */ () => onToggleActionKey(item.actionKey)}
              />
              <label htmlFor={`readiness-action-${item.key}`} className="text-xs font-bold text-slate-700">深度检测：{item.title}</label>
              {item.status === 'not_run' && <span className="text-xs text-slate-500">该项耗 token 或有真实副作用，读取快照不会代为执行</span>}
            </div>
          )}
        </li>
      ))}
    </ul>
  </section>
);

export default ReadinessCheckGroup;
