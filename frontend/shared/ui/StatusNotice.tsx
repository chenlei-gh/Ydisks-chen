import React from 'react';

/** StatusNoticeTone 是页内提示的语义色调；成功与失败共用同一组件，靠色调区分，不靠 role。 */
export type StatusNoticeTone = 'info' | 'success' | 'warning';

/** STATUS_NOTICE_TONE_CLASSES 保存每种色调对应的边框、底色与文字样式；组件不带图标，避免引入额外依赖。 */
const STATUS_NOTICE_TONE_CLASSES: Readonly<Record<StatusNoticeTone, string>> = {
  info: 'border-slate-200 bg-slate-50 text-slate-700',
  success: 'border-emerald-100 bg-emerald-50 text-emerald-700',
  warning: 'border-amber-100 bg-amber-50 text-amber-700',
};

/**
 * StatusNoticeState 描述页面保存在 state 里的一条页内提示。
 * 刻意与 StatusNoticeProps 分开：props 的 tone 可省略（组件内部按中性信息兜底），
 * 而 state 的 tone 必须由写入方显式给出，避免页面在读取时再补一层 undefined 判断。
 */
export interface StatusNoticeState {
  /** message 是用户可见的提示文案；空串等价于当前没有提示。 */
  message: string;
  /** tone 是提示的语义色调；写入方必须显式给出，页面不做二次兜底。 */
  tone: StatusNoticeTone;
}

/** StatusNoticeProps 描述页内一次性提示的输入。 */
export interface StatusNoticeProps {
  /** message 是用户可见的提示文案；空串表示当前没有提示，组件不渲染任何节点。 */
  message: string;
  /** tone 是提示的语义色调；省略时按中性信息展示。 */
  tone?: StatusNoticeTone;
  /** onDismiss 在用户点击关闭按钮时触发；省略时不渲染关闭入口，提示由下一次操作自然替换。 */
  onDismiss?: () => void;
}

/**
 * StatusNotice 展示页内一次性提示（校验拦截、操作成功、操作失败）。
 * 刻意使用 role="status" 而不是 role="alert"：各业务页面已用 role="alert" 承载服务端请求失败横幅，
 * 两者共存会让按 role 查询的断言命中多个节点，无法区分「请求失败」与「操作反馈」。
 */
export const StatusNotice: React.FC<StatusNoticeProps> = ({ message, tone = 'info', onDismiss }) => {
  if (!message) return null;
  return (
    <div role="status" className={`flex items-start justify-between gap-3 rounded-xl border px-4 py-3 text-sm ${STATUS_NOTICE_TONE_CLASSES[tone]}`}>
      <span className="min-w-0 break-words">{message}</span>
      {onDismiss && (
        <button type="button" onClick={/* dismissClick 用户主动关闭本次提示。 */ () => onDismiss()} className="shrink-0 text-xs font-bold opacity-70 hover:opacity-100">
          知道了
        </button>
      )}
    </div>
  );
};

export default StatusNotice;
