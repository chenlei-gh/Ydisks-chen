import { useState } from 'react';
import { AdviceCardShell, AdviceErrorAlert, DARK_BUTTON_CLASS, MUTED_TEXT_CLASS, PANEL_BORDER_CLASS, SKY_BUTTON_CLASS } from './AdviceShared';
import type { StaleCopyAdvice } from './staleAdviceTypes';

/** ResaleCopyAdviceCardProps 描述换题文案卡所需的选中采购单、建议结果与手动生成回调。 */
export interface ResaleCopyAdviceCardProps {
  /** selectedPurchaseId 是当前选中的采购单主键；null 表示未选择，禁止生成。 */
  selectedPurchaseId: number | null;
  /** selectedTitle 是当前选中压货商品标题，供未生成时提示目标商品。 */
  selectedTitle: string;
  /** advice 是最近一次成功生成的换题文案建议；未生成时为 null。 */
  advice: StaleCopyAdvice | null;
  /** loading 表示换题文案建议正在生成。 */
  loading: boolean;
  /** error 是最近一次生成失败的用户可见原因；空串表示无错误。 */
  error: string;
  /** onGenerate 在用户显式点击「生成换题文案建议」时触发；未点击绝不调用。 */
  onGenerate: (purchaseId: number) => void;
}

/** CopyTextBlockProps 描述建议文本块及其复制按钮所需的展示属性。 */
interface CopyTextBlockProps {
  /** text 是待展示的完整建议文本。 */
  text: string;
  /** copyLabel 是复制按钮可见文案（复制标题或复制描述）。 */
  copyLabel: string;
  /** onCopy 是点击复制按钮时触发的剪贴板写入回调。 */
  onCopy: () => void;
}

/** CopyTextBlock 展示一段建议文本及对应的复制按钮，绝不提供写回平台入口。 */
function CopyTextBlock(props: CopyTextBlockProps) {
  return (
    <div className={`space-y-3 ${PANEL_BORDER_CLASS} p-4`}>
      <p className="whitespace-pre-wrap text-sm text-slate-800">{props.text}</p>
      <button type="button" onClick={props.onCopy} className={SKY_BUTTON_CLASS}>{props.copyLabel}</button>
    </div>
  );
}

/**
 * ResaleCopyAdviceCard 展示换题标题与描述供人工复制。
 * 只提供剪贴板复制，绝不渲染任何写回或应用到平台商品的按钮。
 */
export function ResaleCopyAdviceCard(props: ResaleCopyAdviceCardProps) {
  // copyHint 是复制成功后的轻提示文本；空串表示无成功提示。
  const [copyHint, setCopyHint] = useState('');
  // copyError 是剪贴板写入失败后的兜底提示文本；空串表示无复制错误。
  const [copyError, setCopyError] = useState('');
  // advice 是当前已生成的换题建议，在 advice 非空分支内直接访问具体字段。
  const advice = props.advice;

  // copyText 调用浏览器剪贴板 API 写入文本，并区分成功与拒绝两种分支给出提示。
  const copyText = async (text: string): Promise<void> => {
    try {
      if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') {
        throw new Error('no clipboard');
      }
      await navigator.clipboard.writeText(text);
      setCopyError('');
      setCopyHint('已复制到剪贴板');
    } catch {
      setCopyHint('');
      setCopyError('复制失败，请手动选中文本复制');
    }
  };

  return (
    <AdviceCardShell
      titleId="resale-copy-advice-title"
      title="换题文案建议"
      subtitle="基于本地事实生成，仅供人工复制。"
      textSource={advice ? advice.textSource : undefined}
    >
      <div>
        <button
          type="button"
          disabled={props.selectedPurchaseId === null || props.loading}
          onClick={/* 用户显式点击后才发起换题文案请求。 */ () => {
            if (props.selectedPurchaseId !== null) props.onGenerate(props.selectedPurchaseId);
          }}
          className={DARK_BUTTON_CLASS}
        >
          {props.loading ? '正在生成换题文案…' : '生成换题文案建议'}
        </button>
      </div>

      <AdviceErrorAlert message={props.error} />

      {advice ? (
        <div className="space-y-4">
          <div className="rounded-2xl bg-slate-50 px-4 py-3 text-xs text-slate-600">
            <p>{'原标题：'}<span className="font-bold text-slate-800">{advice.originalTitle}</span></p>
            <p className="mt-1">{`参考买家提问 ${advice.buyerTopicCount} 条`}</p>
          </div>

          {advice.originalFlaw.trim() !== '' && (
            <p className="rounded-xl border border-amber-300 bg-amber-50 px-4 py-2.5 text-sm font-bold text-amber-900">
              原文瑕疵已完整保留在描述末尾
            </p>
          )}

          {advice.aiNote !== '' && <p className="text-xs text-amber-700">{`降级说明：${advice.aiNote}`}</p>}

          <CopyTextBlock text={advice.title} copyLabel="复制标题" onCopy={/* 点击后把建议标题写入剪贴板，不写回平台。 */ () => void copyText(advice.title)} />
          <CopyTextBlock text={advice.description} copyLabel="复制描述" onCopy={/* 点击后把建议描述写入剪贴板，不写回平台。 */ () => void copyText(advice.description)} />

          {copyHint !== '' && <p role="status" className="text-xs font-bold text-emerald-700">{copyHint}</p>}
          {copyError !== '' && <p className="text-xs font-bold text-red-600">{copyError}</p>}

          {!advice.writebackAvailable && (
            <p className="rounded-xl border border-slate-200 bg-slate-50 px-4 py-3 text-xs font-bold text-slate-700">
              改标题/描述接口尚未实测，请复制后人工到闲鱼修改
            </p>
          )}
        </div>
      ) : (
        !props.loading && <p className={MUTED_TEXT_CLASS}>点击「生成换题文案建议」后查看，生成前不发请求。</p>
      )}
    </AdviceCardShell>
  );
}
