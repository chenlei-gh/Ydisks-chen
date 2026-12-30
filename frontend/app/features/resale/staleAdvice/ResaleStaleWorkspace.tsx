import { useState } from 'react';
import type { ResalePressure } from '../types';
import { MUTED_TEXT_CLASS } from './AdviceShared';
import { ResaleCopyAdviceCard } from './ResaleCopyAdviceCard';
import { ResaleManagedPanel } from './ResaleManagedPanel';
import { ResaleStaleLadderCard } from './ResaleStaleLadderCard';
import { useCopyAdviceRequest, useStaleAdviceRequest } from './staleAdviceHooks';

/** ResaleStaleWorkspaceProps 是滞销参谋工作台的入口属性；由压货页传入当前用户压货列表。 */
export interface ResaleStaleWorkspaceProps {
  /** pressures 是当前用户的压货商品列表，供选择调价/换题对象。 */
  pressures: readonly ResalePressure[];
}

/**
 * ResaleStaleWorkspace 组合滞销调价参谋、换题文案建议与白名单托管面板。
 * 默认选中第一件压货仅用于下拉展示，绝不自动发起任何调价或换题建议请求。
 */
export function ResaleStaleWorkspace(props: ResaleStaleWorkspaceProps) {
  // selectedPurchaseId 是当前工作台选中的压货采购单主键；空列表时为 null。
  const [selectedPurchaseId, setSelectedPurchaseId] = useState<number | null>(props.pressures.length > 0 ? props.pressures[0].purchaseId : null);
  // staleState 是调价参谋建议的手动请求状态与动作。
  const staleState = useStaleAdviceRequest();
  // copyState 是换题文案建议的手动请求状态与动作。
  const copyState = useCopyAdviceRequest();
  // selectedPressure 是当前选中的压货项（若选中项已不在压货列表中则为 undefined）。
  const selectedPressure = props.pressures.find(/* pressure 是候选压货项，按当前选中的采购单主键匹配。 */ pressure => pressure.purchaseId === selectedPurchaseId);

  // handleSelectPurchase 在切换压货项时更新选中主键，并同步清空两张建议卡的旧结果与在飞请求。
  const handleSelectPurchase = (purchaseId: number | null): void => {
    setSelectedPurchaseId(purchaseId);
    staleState.resetStaleAdvice();
    copyState.resetCopyAdvice();
  };

  return (
    <div className="space-y-6">
      <div className="space-y-1">
        <h2 className="text-lg font-black text-slate-900">滞销参谋与托管改价</h2>
        <p className={MUTED_TEXT_CLASS}>建议手动生成；托管默认关闭，熔断复位需确认。</p>
      </div>

      {props.pressures.length === 0 && (
        <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-6 text-center text-sm text-slate-500">
          当前暂无压货商品，不可生成建议。
        </div>
      )}

      <ResaleStaleLadderCard
        pressures={props.pressures}
        selectedPurchaseId={selectedPurchaseId}
        onSelectPurchase={handleSelectPurchase}
        advice={staleState.staleAdvice}
        loading={staleState.staleLoading}
        error={staleState.staleError}
        onGenerate={/* purchaseId 是用户点击生成调价参谋时选中的采购单主键。 */ purchaseId => { void staleState.requestStaleAdvice(purchaseId); }}
      />

      <ResaleCopyAdviceCard
        selectedPurchaseId={selectedPurchaseId}
        selectedTitle={selectedPressure ? selectedPressure.title : ''}
        advice={copyState.copyAdvice}
        loading={copyState.copyLoading}
        error={copyState.copyError}
        onGenerate={/* purchaseId 是用户点击生成换题文案时选中的采购单主键。 */ purchaseId => { void copyState.requestCopyAdvice(purchaseId); }}
      />

      <ResaleManagedPanel pressures={props.pressures} />
    </div>
  );
}
