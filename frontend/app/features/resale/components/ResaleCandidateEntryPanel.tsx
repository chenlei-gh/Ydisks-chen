import React, { useState } from 'react';
import { RESALE_ASSIST_IMAGE_MAX, type ResaleCandidateEntryPanelProps } from '../assistTypes';
import { RESALE_RAW_TEXT_MAX_CHARS } from '../types';

/** 候选录入面板维护原文、实拍图主键与选图弹窗草稿，只在用户确认后把输入交给页面提交。 */
export const ResaleCandidateEntryPanel: React.FC<ResaleCandidateEntryPanelProps> = ({
  saving,
  libraryImageIDPicker: LibraryImageIDPicker,
  onSubmit,
  onInvalid,
}) => {
  // rawText 是候选原文的本地表单草稿；输入过程不触发解析，提交成功后才会清空。
  const [rawText, setRawText] = useState('');
  // imageIDs 是用户已确认选择的实拍图主键；面板只保存主键，不读取图片内容。
  const [imageIDs, setImageIDs] = useState<number[]>([]);
  // pickerOpen 控制选图弹窗的瞬时可见状态，取消选择不会清空已有主键。
  const [pickerOpen, setPickerOpen] = useState(false);

  // handleRawTextChange 把 textarea 的最新原文写入本地草稿，事件本身不发起任何请求。
  const handleRawTextChange = (event: React.ChangeEvent<HTMLTextAreaElement>): void => {
    setRawText(event.target.value);
  };

  // handleOpenPicker 在用户点击选择实拍图时打开弹窗，并保留此前已选主键供再次编辑。
  const handleOpenPicker = (): void => {
    setPickerOpen(true);
  };

  // handleClosePicker 只关闭选图弹窗，不改变已经确认的图片主键。
  const handleClosePicker = (): void => {
    setPickerOpen(false);
  };

  // handleSelectImages 接收选择器确认的图片主键快照，更新草稿后关闭弹窗。
  const handleSelectImages = (ids: number[]): void => {
    setImageIDs([...ids]);
    setPickerOpen(false);
  };

  // handleClearImages 清空当前已选实拍图，但保留卖家原文供继续录入。
  const handleClearImages = (): void => {
    setImageIDs([]);
  };

  // handleSubmit 在本地校验原文与图片数量后提交；仅成功时清空草稿，失败时保留用户输入。
  const handleSubmit = async (): Promise<void> => {
    // trimmed 是去除首尾空白后的候选原文，提交与长度校验都使用这一口径。
    const trimmed = rawText.trim();
    if (trimmed === '' && imageIDs.length === 0) {
      onInvalid('请粘贴卖家的标题、描述或聊天记录，或至少选择一张实拍图');
      return;
    }
    if (trimmed.length > RESALE_RAW_TEXT_MAX_CHARS) {
      onInvalid('候选原文超过 20000 字符上限');
      return;
    }
    if (imageIDs.length > RESALE_ASSIST_IMAGE_MAX) {
      onInvalid('单次最多选择 20 张实拍图');
      return;
    }
    try {
      await onSubmit(trimmed, imageIDs);
      setRawText('');
      setImageIDs([]);
      setPickerOpen(false);
    } catch {
      // 录入失败保留面板草稿，由页面统一展示失败原因。
    }
  };

  // startSubmit 把主按钮点击转换为一次受控异步提交，并显式接管其完成状态。
  const startSubmit = (): void => {
    void handleSubmit();
  };

  return (
    <section aria-label="录入候选" aria-labelledby="resale-candidate-input-title" className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <h2 id="resale-candidate-input-title" className="font-black text-slate-900">录入候选</h2>
      <p className="mt-1 text-xs text-slate-500">把看到的整段东西直接贴进来：卖家的标题、描述、聊天记录、截图里的文字，一坨也行。AI 只负责拆成结构，不判断真伪、不判断真实成色。</p>
      <div className="mt-4 space-y-2">
        <label htmlFor="resale-candidate-raw-text" className="block text-sm font-bold text-gray-800">卖家原文</label>
        <textarea
          id="resale-candidate-raw-text"
          value={rawText}
          onChange={handleRawTextChange}
          disabled={saving}
          maxLength={RESALE_RAW_TEXT_MAX_CHARS}
          placeholder="例如：iPad Pro 11 256G 深空灰 几乎全新 原装充电器 1200 包邮"
          className="ios-input min-h-32 w-full resize-y rounded-xl px-4 py-3"
        />
      </div>
      {LibraryImageIDPicker !== undefined && (
        <div className="mt-4 rounded-xl border border-slate-200 bg-slate-50 p-3">
          <p className="text-xs text-slate-500">可附加实拍图一起解析；附实拍图时原文可留空。图片不存在或不属于当前账号时整张录入不会写入</p>
          <div className="mt-3 flex flex-wrap items-center gap-3">
            <button type="button" disabled={saving} onClick={handleOpenPicker} className="rounded-xl bg-white px-4 py-2 text-sm font-bold text-slate-700 ring-1 ring-slate-200 disabled:opacity-50">选择实拍图</button>
            <span className="text-xs text-slate-600">已选 {imageIDs.length} 张实拍图</span>
            {imageIDs.length > 0 && (
              <>
                <span className="text-xs text-slate-500">已选主键：{imageIDs.join('、')}</span>
                <button type="button" disabled={saving} onClick={handleClearImages} className="text-xs font-bold text-red-600 disabled:opacity-50">清空实拍图</button>
              </>
            )}
          </div>
          <LibraryImageIDPicker
            open={pickerOpen}
            maxSelect={RESALE_ASSIST_IMAGE_MAX}
            initialSelected={imageIDs}
            title="选择候选实拍图"
            onClose={handleClosePicker}
            onSelect={handleSelectImages}
          />
        </div>
      )}
      <div className="mt-5 flex items-center justify-between gap-3">
        <p className="text-xs text-slate-500">{rawText.length} / {RESALE_RAW_TEXT_MAX_CHARS} 字符</p>
        <button type="button" disabled={saving} onClick={startSubmit} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white transition-colors hover:bg-slate-800 disabled:opacity-50">{saving ? '正在录入…' : '录入并解析'}</button>
      </div>
    </section>
  );
};

export default ResaleCandidateEntryPanel;
