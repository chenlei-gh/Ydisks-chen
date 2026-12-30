import React, { useState } from 'react';
import {
  RESALE_ASSIST_IMAGE_MAX,
  RESALE_ASSIST_PREFILL_NOTICE,
  RESALE_VISION_PREFILL_FIELD_LABELS,
  type ResaleVisionPrefillPanelProps,
} from '../assistTypes';
import { formatAssistConfidence } from './assistDisplay';

// PREFILL_FIELD_KEYS 固定视觉预填的展示顺序，确保四项建议与人工核对顺序一致。
const PREFILL_FIELD_KEYS = ['appearance', 'suspectedDefects', 'accessories', 'serialNo'] as const;

/** 视觉预填面板展示画面可见信息与字段置信，只转发生成和回填草稿操作，不提交验货记录。 */
export const ResaleVisionPrefillPanel: React.FC<ResaleVisionPrefillPanelProps> = ({ prefill, loading, error, imageIDs, onRequest, onApply }) => {
  // localHint 保存图片校验的瞬时提示，与服务端错误分开显示，避免覆盖真实失败原因。
  const [localHint, setLocalHint] = useState('');

  // handleClickRequest 在校验当前草稿图片后请求一次视觉预填；本地拦截时不调用上层请求。
  const handleClickRequest = (): void => {
    if (imageIDs.length === 0) {
      setLocalHint('请先选择实拍图再生成视觉预填建议');
      return;
    }
    if (imageIDs.length > RESALE_ASSIST_IMAGE_MAX) {
      setLocalHint('单次最多选择 20 张实拍图');
      return;
    }
    setLocalHint('');
    onRequest(imageIDs);
  };

  // handleApply 把当前建议交回验货编辑器回填草稿；建议不存在时没有可应用的内容。
  const handleApply = (): void => {
    if (prefill !== null) onApply(prefill);
  };

  return (
    <section aria-label="视觉预填建议" className="rounded-xl border border-sky-200 bg-sky-50 p-4 text-sm text-slate-700">
      <p className="text-xs text-slate-600">只描述画面可见外观、疑似瑕疵、配件与序列号，不判断真伪与真实成色，也不会自动提交验货结论</p>
      <button type="button" disabled={loading} onClick={handleClickRequest} className="mt-3 rounded-lg bg-sky-700 px-4 py-2 text-sm font-bold text-white disabled:opacity-50">{loading ? '正在生成…' : '生成视觉预填建议'}</button>
      {localHint !== '' && <p className="mt-2 text-xs text-amber-700">{localHint}</p>}
      {error !== '' && <p className="mt-2 text-xs text-red-700">{error}</p>}
      {prefill !== null && (
        <div className="mt-4 space-y-3">
          <p className="rounded-lg bg-white px-3 py-2 text-xs font-bold text-sky-800">{RESALE_ASSIST_PREFILL_NOTICE}</p>
          {PREFILL_FIELD_KEYS.map(/* fieldKey 是当前展示的视觉预填字段名。 */ fieldKey => {
            // fieldValue 是当前字段的建议文本；空串必须显式提示人工填写。
            const fieldValue = prefill[fieldKey];
            return (
              <div key={fieldKey} className="rounded-lg bg-white px-3 py-2">
                <p className="font-bold text-slate-800">{RESALE_VISION_PREFILL_FIELD_LABELS[fieldKey]}</p>
                <p className="mt-1 whitespace-pre-wrap">{fieldValue.trim() === '' ? '未识别到，请人工填写' : fieldValue}</p>
                <p className="mt-1 text-xs text-slate-500">置信：{formatAssistConfidence(prefill.confidence[fieldKey])}</p>
              </div>
            );
          })}
          {prefill.notes.length > 0 && (
            <ul aria-label="视觉预填注意事项" className="list-inside list-disc text-xs text-slate-600">
              {prefill.notes.map(/* note 是单条人工核对提示；index 用于区分内容相同的提示。 */ (note, index) => <li key={`${note}-${index}`}>{note}</li>)}
            </ul>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <button type="button" onClick={handleApply} className="rounded-lg bg-slate-900 px-4 py-2 text-sm font-bold text-white">应用到当前草稿</button>
            <p className="text-xs text-slate-500">只回填草稿，不会提交验货记录，也不会改变验货结论选择</p>
          </div>
        </div>
      )}
    </section>
  );
};

export default ResaleVisionPrefillPanel;
