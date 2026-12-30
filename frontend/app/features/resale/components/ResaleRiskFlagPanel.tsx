import type React from 'react';
import type { ResaleRiskFlagPanelProps } from '../assistTypes';

/** 候选风险提醒面板只展示确定性红旗与疑似重复主键，提示人工复核而不阻断后续操作。 */
export const ResaleRiskFlagPanel: React.FC<ResaleRiskFlagPanelProps> = ({ riskFlags, duplicateOf }) => {
  if (riskFlags.length === 0 && duplicateOf.length === 0) return null;

  return (
    <section aria-label="候选风险提醒" className="mt-3 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-950">
      {riskFlags.length > 0 && (
        <div>
          <h3 className="font-bold">候选风险提示</h3>
          <ul className="mt-2 space-y-2">
            {riskFlags.map(/* flag 是当前红旗信号；index 用于区分同一规则的多次命中。 */ (flag, index) => (
              <li key={`${flag.ruleId}-${index}`}>
                <strong>{flag.name}</strong>
                <span className="ml-2">「{flag.excerpt}」</span>
              </li>
            ))}
          </ul>
          <p className="mt-2 text-xs">以下红旗信号仅提示人工复核，不构成真伪结论</p>
        </div>
      )}
      {duplicateOf.length > 0 && (
        <p className="mt-2 font-bold text-red-700">
          疑似与候选 {duplicateOf.map(/* id 是疑似重复的既有候选主键。 */ id => `#${id}`).join('、')} 重复（仅提醒，不阻断录入）
        </p>
      )}
    </section>
  );
};

export default ResaleRiskFlagPanel;
