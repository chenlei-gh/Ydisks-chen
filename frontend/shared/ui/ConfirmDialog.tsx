import React, { useId } from 'react';
import { createPortal } from 'react-dom';

/** ConfirmDialogProps 描述二次确认弹窗的输入。 */
export interface ConfirmDialogProps {
  /** open 表示确认框是否展示；为 false 时不渲染任何节点，也不占用 portal。 */
  open: boolean;
  /** title 是确认框标题，说明正在确认的动作。 */
  title: string;
  /** message 是确认框正文，说明动作后果；不可逆动作必须写明无法恢复。 */
  message: string;
  /** confirmLabel 是确认按钮文案；由调用方给出具体动作，避免与页面上同名的普通按钮混淆。 */
  confirmLabel: string;
  /** cancelLabel 是取消按钮文案。 */
  cancelLabel: string;
  /** onConfirm 在用户确认后触发；调用方负责在回调内发起请求。 */
  onConfirm: () => void;
  /** onCancel 在用户取消时触发；确认框必须可取消，不可逆动作不能只有确认入口。 */
  onCancel: () => void;
}

/**
 * ConfirmDialog 提供不可逆动作的二次确认。
 * 刻意使用 role="alertdialog" 而不是 role="dialog"：各业务页面已用 role="dialog" 承载编辑器弹窗，
 * 两者共存会让按 role 查询的断言命中多个节点，无法区分「编辑器」与「确认框」。
 */
export const ConfirmDialog: React.FC<ConfirmDialogProps> = ({ open, title, message, confirmLabel, cancelLabel, onConfirm, onCancel }) => {
  // titleId 是本实例唯一的标题关联标识；同页可能同时存在编辑器弹窗，不能使用固定 id。
  const titleId = useId();
  // messageId 是本实例唯一的正文关联标识，供 aria-describedby 指向。
  const messageId = useId();
  if (!open) return null;
  return createPortal(
    <div className="modal-overlay">
      <div className="modal-container" style={{ maxWidth: '28rem' }} role="alertdialog" aria-modal="true" aria-labelledby={titleId} aria-describedby={messageId}>
        <div className="modal-header">
          <h2 id={titleId} className="text-lg font-black text-slate-900">{title}</h2>
        </div>
        <div className="modal-body">
          <p id={messageId} className="text-sm leading-6 text-slate-600">{message}</p>
        </div>
        <div className="modal-footer flex items-center justify-end gap-2">
          <button type="button" onClick={/* cancelClick 用户放弃本次不可逆动作。 */ () => onCancel()} className="rounded-xl border border-slate-200 px-4 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50">{cancelLabel}</button>
          <button type="button" onClick={/* confirmClick 用户确认执行不可逆动作。 */ () => onConfirm()} className="rounded-xl bg-slate-950 px-4 py-2 text-sm font-bold text-white hover:bg-slate-800">{confirmLabel}</button>
        </div>
      </div>
    </div>,
    document.body,
  );
};

export default ConfirmDialog;
