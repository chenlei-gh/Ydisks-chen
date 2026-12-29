import { PackagePlus, X } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import { parseResaleFloorYuanCents } from '../format';
import { useResaleListedItemAdoption } from '../hooks';
import {
  RESALE_LISTED_ITEM_ADOPTION_DONE,
  RESALE_LISTED_ITEM_ADOPTION_EMPTY,
  RESALE_LISTED_ITEM_ADOPTION_FLOOR_HINT,
  RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID,
  RESALE_LISTED_ITEM_ADOPTION_FLOOR_LABEL,
  RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_AVAILABLE,
  RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_UNAVAILABLE,
  RESALE_LISTED_ITEM_ADOPTION_LOADING,
  RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_HINT,
  RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_OPTION_SUFFIX,
  RESALE_LISTED_ITEM_ADOPTION_PANEL_TITLE,
  RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION,
  RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION_UNAVAILABLE,
  RESALE_LISTED_ITEM_ADOPTION_SELECT_LABEL,
  RESALE_LISTED_ITEM_ADOPTION_SELECT_PLACEHOLDER,
  RESALE_LISTED_ITEM_ADOPTION_SELECT_REQUIRED,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_CONFIRM,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_CHANGED,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_UNCHANGED,
  RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT,
  RESALE_LISTED_ITEM_ADOPTION_SUBMIT,
  RESALE_LISTED_ITEM_ADOPTION_SUBMITTING,
  RESALE_LISTED_ITEM_PANEL_CLOSE,
  type ResaleListedItem,
  type ResaleListedItemAdoptionDraft,
} from '../types';

/** ResaleListedItemAdoptionPanelProps 描述老商品接入面板从台账页接收的输入与回调。 */
export interface ResaleListedItemAdoptionPanelProps {
  /** onClose 在使用者关闭面板时触发；面板内未提交的输入随卸载一起作废，不写回台账页。 */
  onClose: () => void;
  /** onAdopted 在接入成功后触发；台账页据此重新读取列表，让新建的采购单出现在台账里。 */
  onAdopted: () => void;
}

/**
 * toAdoptionDraft 把使用者选中的在售商品与已填写的底价、确认标记装配成接入草稿。
 * 标题与类目刻意留空由服务端用本地商品事实预填：前端回填会让「使用者填的」与「服务端推导的」无法区分，
 * 而接入的唯一事实来源是本地 item_info，前端回填只是在同一份事实上多绕一圈。
 * 买入价、运费与目标毛利一律送空串：老商品的买入成本未知，页面不得凭空填数；
 * 送出空串后服务端按 0 与成本参数默认值处理，冻结底价仍由服务端统一计算。
 */
const toAdoptionDraft = (
  selected: /* selected 是使用者选中的那一行在售商品。 */ ResaleListedItem,
  floorPrice: /* floorPrice 是底价输入框的原文；留空表示按成本公式推导。 */ string,
  confirmPhysicalShipment: /* confirmPhysicalShipment 是使用者是否已勾选发货门禁确认。 */ boolean,
): ResaleListedItemAdoptionDraft => ({
  cookieId: selected.cookieId,
  itemId: selected.itemId,
  title: '',
  category: '',
  conditionNote: '',
  accessories: '',
  buyPrice: '',
  buyShipping: '',
  sellShipping: '',
  targetProfit: '',
  floorPrice,
  boughtAt: 0,
  confirmPhysicalShipment,
});

/**
 * 老商品接入面板；把一件已在售的平台商品接入转卖工作台，为它建立一张已上架采购单。
 * 本面板零平台请求，只读本地 item_info 事实；接入会改变该商品全部订单的发货门禁行为，
 * 因此发货确认文案常驻展示、不可折叠、不可默认勾选，提交时逐字提交使用者的勾选状态。
 */
const ResaleListedItemAdoptionPanel: React.FC<ResaleListedItemAdoptionPanelProps> = ({ onClose, onAdopted }) => {
  // adoptionState 是在售商品读取、提交与结论状态；读取与提交都由本面板在用户操作后触发。
  const { listedItems, loading, submitting, error, result, loadListedItems, adoptListedItem } = useResaleListedItemAdoption();
  // selectedKey 保存使用者选中的商品行键；空串表示尚未选择，提交时会被本地拦下。
  const [selectedKey, setSelectedKey] = useState('');
  // floorPrice 保存底价输入框原文；留空表示按成本公式推导，页面不把它改写成 0.00。
  const [floorPrice, setFloorPrice] = useState('');
  // confirmPhysicalShipment 保存使用者是否已勾选发货门禁确认；初值恒为 false，绝不默认勾选。
  const [confirmPhysicalShipment, setConfirmPhysicalShipment] = useState(false);
  // localError 保存提交前的本地校验提示；它是瞬时界面状态，与 Hook 里的服务端错误分开，避免覆盖真实失败原因。
  const [localError, setLocalError] = useState('');

  // 首屏读取当前用户的本地在售商品；该读取零平台请求，卸载后由 Hook 取消请求。
  useEffect(/* 首屏副作用在面板挂载时读取本地在售商品，卸载后由 Hook 取消请求。 */ () => {
    void loadListedItems().catch(/* listedItemsError 是在售商品读取失败原因，Hook 已保存用户可见错误。 */ () => undefined);
  }, [loadListedItems]);

  // selectedItem 是使用者选中的那一行在售商品；未选择或键已随列表刷新失效时为 null。
  const selectedItem = listedItems.find(/* candidate 是可选列表中的单行在售商品。 */ candidate => `${candidate.cookieId}::${candidate.itemId}` === selectedKey) ?? null;

  // submitAdoption 在本地校验通过后提交恰好一次接入；未勾选发货确认时由 Hook 直接拒绝发起请求。
  const submitAdoption = async (): Promise<void> => {
    if (selectedItem === null) {
      setLocalError(RESALE_LISTED_ITEM_ADOPTION_SELECT_REQUIRED);
      return;
    }
    // floorFilled 表示使用者是否人工指定了底价；必须先判原文留空，因为留空会被解析成 0 分而不是非法。
    const floorFilled = floorPrice.trim() !== '';
    // floorCents 是把底价原文解析出的分值；null 表示格式非法。
    const floorCents = parseResaleFloorYuanCents(floorPrice);
    if (floorFilled && (floorCents === null || floorCents <= 0)) {
      setLocalError(RESALE_LISTED_ITEM_ADOPTION_FLOOR_INVALID);
      return;
    }
    setLocalError('');
    try {
      // adoption 是本次接入的直接结论；null 表示未勾选确认或在飞期间重复点击被忽略，两种情况都不发起新的请求。
      const adoption = await adoptListedItem(toAdoptionDraft(selectedItem, floorPrice, confirmPhysicalShipment));
      if (adoption === null) return;
      onAdopted();
    } catch (/* adoptionFailure 是本次接入失败原因；Hook 已把它改写成用户可见文案并写入 error。 */ adoptionFailure) {
      // 失败提示一律取 Hook 已改写的 error，绝不把本次抛出的原始报错直接展示给使用者；
      // 面板保持打开：接入被拒的原因需要使用者读到，关闭面板等于把唯一提示藏起来。
      void adoptionFailure;
    }
  };

  // visibleError 是当前要展示给使用者的错误；本地校验提示优先，因为它描述的是用户刚做的动作。
  const visibleError = localError !== '' ? localError : error;

  return (
    <section className="rounded-3xl border border-slate-200 bg-white p-5 shadow-sm" aria-labelledby="resale-listed-item-adoption-title">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 id="resale-listed-item-adoption-title" className="font-black text-slate-900">{RESALE_LISTED_ITEM_ADOPTION_PANEL_TITLE}</h2>
          <p className="mt-1 text-xs text-slate-500">接入只读本地在售商品事实，零平台请求；接入后该商品获得冻结底价、议价护栏、毛利台账与受控改价能力。</p>
        </div>
        <button type="button" onClick={onClose} className="inline-flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-xs font-bold text-slate-700"><X className="h-3.5 w-3.5" />{RESALE_LISTED_ITEM_PANEL_CLOSE}</button>
      </div>

      <div className="mt-4 grid gap-4 md:grid-cols-2">
        <div className="space-y-2">
          <label htmlFor="resale-listed-item-select" className="block text-sm font-bold text-gray-800">{RESALE_LISTED_ITEM_ADOPTION_SELECT_LABEL}</label>
          <select
            id="resale-listed-item-select"
            value={selectedKey}
            onChange={/* selectionChange 记录使用者选中的商品行键，输入本身不发起任何请求。 */ event => setSelectedKey(event.target.value)}
            className="ios-input w-full rounded-xl px-4 py-3"
          >
            <option value="">{RESALE_LISTED_ITEM_ADOPTION_SELECT_PLACEHOLDER}</option>
            {listedItems.map(/* listedItem 是可选列表中的单行在售商品；多规格条目保留但禁用，由服务端 409 判定。 */ listedItem => (
              <option
                key={`${listedItem.cookieId}::${listedItem.itemId}`}
                value={`${listedItem.cookieId}::${listedItem.itemId}`}
                disabled={listedItem.isMultiSpec}
              >
                {listedItem.title || listedItem.itemId}（账号 {listedItem.cookieId} · 售价 {listedItem.price}）{listedItem.isMultiSpec ? RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_OPTION_SUFFIX : ''}
              </option>
            ))}
          </select>
          {loading && <p className="text-xs text-slate-500">{RESALE_LISTED_ITEM_ADOPTION_LOADING}</p>}
          {!loading && listedItems.length === 0 && <p className="text-xs text-amber-700">{RESALE_LISTED_ITEM_ADOPTION_EMPTY}</p>}
          <p className="text-xs text-slate-500">{RESALE_LISTED_ITEM_ADOPTION_MULTI_SPEC_HINT}</p>
        </div>

        <div className="space-y-2">
          <label htmlFor="resale-listed-item-floor" className="block text-sm font-bold text-gray-800">{RESALE_LISTED_ITEM_ADOPTION_FLOOR_LABEL}</label>
          <input
            id="resale-listed-item-floor"
            value={floorPrice}
            onChange={/* floorChange 记录底价输入原文，输入本身不发起任何请求。 */ event => setFloorPrice(event.target.value)}
            placeholder="留空则按成本公式自动推导"
            className="ios-input w-full rounded-xl px-4 py-3"
          />
          <p className="text-xs text-slate-500">{RESALE_LISTED_ITEM_ADOPTION_FLOOR_HINT}</p>
        </div>
      </div>

      <div className="mt-4 rounded-2xl border border-amber-200 bg-amber-50/60 p-4 text-xs leading-5 text-slate-700">
        <label htmlFor="resale-listed-item-shipment-confirm" className="flex items-start gap-2 font-bold text-amber-900">
          <input
            id="resale-listed-item-shipment-confirm"
            type="checkbox"
            checked={confirmPhysicalShipment}
            onChange={/* confirmChange 记录使用者的勾选状态；页面绝不代为勾选。 */ event => setConfirmPhysicalShipment(event.target.checked)}
            className="mt-1 h-4 w-4 shrink-0"
          />
          <span>{RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_CONFIRM}</span>
        </label>
        <p className="mt-2 text-slate-600">{RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_HINT}</p>
      </div>

      {visibleError !== '' && <p className="mt-4 text-xs font-bold text-amber-700">{visibleError}</p>}

      <div className="mt-5 flex items-center gap-3">
        <button type="button" disabled={submitting} onClick={/* submitClick 触发本地校验与一次接入提交。 */ () => void submitAdoption()} className="inline-flex items-center gap-2 rounded-xl bg-slate-950 px-5 py-2.5 text-sm font-bold text-white hover:bg-slate-800 disabled:opacity-50"><PackagePlus className="h-4 w-4" />{submitting ? RESALE_LISTED_ITEM_ADOPTION_SUBMITTING : RESALE_LISTED_ITEM_ADOPTION_SUBMIT}</button>
      </div>

      {result !== null && (
        <div className="mt-5 space-y-2 rounded-2xl border border-sky-100 bg-sky-50/60 p-4 text-xs leading-5 text-slate-700">
          <p className="font-bold text-sky-900">{RESALE_LISTED_ITEM_ADOPTION_DONE}</p>
          <p>{result.knowledgeSyncAvailable ? RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_AVAILABLE : RESALE_LISTED_ITEM_ADOPTION_KNOWLEDGE_UNAVAILABLE}</p>
          <p>{result.saleRegistrationAvailable ? RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION : RESALE_LISTED_ITEM_ADOPTION_SALE_REGISTRATION_UNAVAILABLE}</p>
          <p>{result.shipmentGateChanged ? RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_CHANGED : RESALE_LISTED_ITEM_ADOPTION_SHIPMENT_GATE_UNCHANGED}</p>
          {result.notices.map(/* notice 是服务端要求必须展示的单条中文声明；index 只用于稳定键，避免重复文案撞键。 */ (notice, index) => (
            <p key={`${index}:${notice}`} className="text-amber-800">{notice}</p>
          ))}
        </div>
      )}
    </section>
  );
};

export default ResaleListedItemAdoptionPanel;
