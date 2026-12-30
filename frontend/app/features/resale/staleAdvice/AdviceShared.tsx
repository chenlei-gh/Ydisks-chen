import type { ReactNode } from 'react';

/** INPUT_CLASS 是托管表单下拉与输入框共用的边框、留白与字号样式。 */
export const INPUT_CLASS = 'rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-normal text-slate-800';

/** FIELD_LABEL_CLASS 是托管表单纵向字段标签的排版样式。 */
export const FIELD_LABEL_CLASS = 'flex flex-col gap-1 text-xs font-bold text-slate-600';

/** DARK_BUTTON_CLASS 是生成建议与保存白名单主按钮共用的深色样式。 */
export const DARK_BUTTON_CLASS = 'rounded-xl bg-slate-950 px-4 py-2 text-xs font-bold text-white transition-colors hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-50';

/** SKY_BUTTON_CLASS 是复制文本与执行托管检查按钮共用的蓝色样式。 */
export const SKY_BUTTON_CLASS = 'rounded-xl bg-sky-600 px-3 py-1.5 text-xs font-bold text-white hover:bg-sky-700 disabled:opacity-50';

/** MUTED_TEXT_CLASS 是说明文字与辅助信息共用的浅灰小字样式。 */
export const MUTED_TEXT_CLASS = 'text-xs text-slate-500';

/** CARD_TITLE_TEXT_CLASS 是卡片内小标题与重点数值共用的深色加粗样式。 */
export const CARD_TITLE_TEXT_CLASS = 'text-sm font-black text-slate-900';

/** SUB_TEXT_CLASS 是描述列表名称与次级标签共用的浅灰文字颜色。 */
export const SUB_TEXT_CLASS = 'text-slate-500';

/** ROW_BETWEEN_CLASS 是卡片标题栏与列表行左右两端对齐布局的公共样式。 */
export const ROW_BETWEEN_CLASS = 'flex flex-wrap items-center justify-between gap-3';

/** PANEL_BORDER_CLASS 是圆角浅边框子面板与列表项共用的基础边框样式。 */
export const PANEL_BORDER_CLASS = 'rounded-2xl border border-slate-200';

/** AdviceSourceBadgeProps 描述文本来源徽标所需的已收敛来源值。 */
interface AdviceSourceBadgeProps {
  /** textSource 是已归一化的文本来源，ai 显示 AI 生成，其余显示规则降级。 */
  textSource: string;
}

/** AdviceSourceBadge 渲染建议卡右上角的 AI 生成或规则降级徽标。 */
export function AdviceSourceBadge(props: AdviceSourceBadgeProps) {
  return (
    <span className={`rounded-full px-2.5 py-1 text-xs font-bold ${props.textSource === 'ai' ? 'bg-sky-50 text-sky-700' : 'bg-slate-100 text-slate-700'}`}>
      {props.textSource === 'ai' ? 'AI 生成' : '规则降级'}
    </span>
  );
}

/** AdviceErrorAlertProps 描述错误横幅所需的非空错误提示文本。 */
interface AdviceErrorAlertProps {
  /** message 是待展示的错误原因；空串时不渲染任何节点。 */
  message: string;
}

/** AdviceErrorAlert 在存在错误消息时渲染带 alert 语义的错误横幅。 */
export function AdviceErrorAlert(props: AdviceErrorAlertProps) {
  return props.message === '' ? null : (
    <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{props.message}</div>
  );
}

/** AdviceCardShellProps 描述三张建议/托管面板共用的卡片标题区与正文容器属性。 */
interface AdviceCardShellProps {
  /** titleId 是卡片标题元素 id，同时作为 section 的 aria-labelledby。 */
  titleId: string;
  /** title 是卡片主标题文本。 */
  title: string;
  /** subtitle 是标题下方的说明文本。 */
  subtitle: string;
  /** textSource 提供时渲染来源徽标；未提供时不渲染徽标。 */
  textSource?: string;
  /** action 是标题栏右侧的额外操作节点（如托管开关），未提供时不渲染。 */
  action?: ReactNode;
  /** children 是卡片标题栏下方的正文内容。 */
  children: ReactNode;
}

/** AdviceCardShell 渲染滞销参谋、换题文案与托管面板共用的标题卡片骨架。 */
export function AdviceCardShell(props: AdviceCardShellProps) {
  return (
    <section aria-labelledby={props.titleId} className="space-y-5 rounded-3xl border border-slate-200 bg-white p-5 shadow-sm">
      <div className={ROW_BETWEEN_CLASS}>
        <div>
          <h3 id={props.titleId} className="text-base font-black text-slate-900">{props.title}</h3>
          <p className={`mt-1 ${MUTED_TEXT_CLASS}`}>{props.subtitle}</p>
        </div>
        {props.textSource !== undefined && <AdviceSourceBadge textSource={props.textSource} />}
        {props.action}
      </div>
      {props.children}
    </section>
  );
}

/** AdviceSectionHeading 渲染面板内部小标题，统一层级字号与字重。 */
export function AdviceSectionHeading(props: { /** children 是小标题文本。 */ children: ReactNode }) {
  return <h4 className={CARD_TITLE_TEXT_CLASS}>{props.children}</h4>;
}
