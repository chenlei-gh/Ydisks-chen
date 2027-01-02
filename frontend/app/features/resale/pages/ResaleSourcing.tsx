import { ExternalLink, Link2, Package, Plus, RefreshCw } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import { libraryImageContentUrl, type LibraryImageIDPickerComponent } from '../../../../shared/ui/imageSource';
import { PageHeader } from '../../../../shared/ui/PageHeader';
import StatusNotice, { type StatusNoticeState } from '../../../../shared/ui/StatusNotice';
import { listResaleListedItems } from '../api';
import { useResaleSourcing } from '../sourcingHooks';
import {
  formatCents,
  isValidHttpUrl,
  parseSkusInput,
  parseYuanToCents,
  SOURCING_IMPORT_MODE_LABELS,
  SOURCING_OFFER_STATUS_LABELS,
  SOURCING_PLATFORM_LABELS,
  sourcingPlatformLabel,
  sourcingRiskFlagLabel,
  type BindDropshipListingInput,
  type CreateSourcingOfferInput,
  type ResaleDropshipListing,
  type ResaleSourcingOffer,
  type ResaleSourcingProvider,
  type SourcingImportMode,
  type SourcingPlatform,
} from '../sourcingTypes';
import type { ResaleAccountOption, ResaleListedItem } from '../types';

/** FALLBACK_SOURCING_PROVIDERS 是接口返回前的静态能力占位，与服务端「仅手动可用、API 未启用」口径一致。 */
const FALLBACK_SOURCING_PROVIDERS: readonly ResaleSourcingProvider[] = [
  { platform: '1688', displayName: '1688 批发', manualEnabled: true, apiEnabled: false, statusNote: '官方 API 未接入，当前仅支持人工录入。' },
  { platform: 'pdd_wholesale', displayName: '拼多多批发', manualEnabled: true, apiEnabled: false, statusNote: '预留平台，当前仅支持人工录入。' },
  { platform: 'yiwugo', displayName: '义乌购', manualEnabled: true, apiEnabled: false, statusNote: '预留平台，当前仅支持人工录入。' },
];

/** RESALE_SOURCING_MAX_IMAGES 是单个货源最多关联的图片库图片张数。 */
const RESALE_SOURCING_MAX_IMAGES = 9;

/** ResaleSourcingProps 描述货源导入页由应用壳注入的依赖。 */
export interface ResaleSourcingProps {
  /** libraryImageIDPicker 是多选图片库选择器组件，由应用壳懒加载注入。 */
  libraryImageIDPicker: LibraryImageIDPickerComponent;
}

/** FIELD_INPUT_CLASS 是货源表单输入框统一样式。 */
const FIELD_INPUT_CLASS = 'mt-1 w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm text-slate-800 outline-none focus:border-brand';
/** FIELD_LABEL_CLASS 是货源表单字段标签统一样式。 */
const FIELD_LABEL_CLASS = 'block text-xs font-bold text-slate-600';
/** SECONDARY_BUTTON_CLASS 是次级按钮统一样式。 */
const SECONDARY_BUTTON_CLASS = 'inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs font-bold text-slate-700 transition hover:bg-slate-50 disabled:opacity-50';

/** numericImageIds 把后端字符串图片 ID 中可解析为正整数的项转换为数字，用于缩略图预览。 */
const numericImageIds = (ids: string[]): number[] => ids
  .map(/* convertId 将单个字符串 ID 转为正整数或 0。 */ id => Number(id))
  .filter(/* keepPositive 过滤掉非正整数，避免拼出无效预览地址。 */ id => Number.isInteger(id) && id > 0);

/** OfferCreateFormProps 描述货源录入表单子组件接收的属性。 */
interface OfferCreateFormProps {
  /** defaultPlatform 是当前筛选平台或默认 1688。 */
  defaultPlatform: SourcingPlatform;
  /** saving 表示是否有写入正在进行。 */
  saving: boolean;
  /** libraryImageIDPicker 是多选图片库选择器组件。 */
  libraryImageIDPicker: LibraryImageIDPickerComponent;
  /** onCreate 提交校验通过的货源入参并返回是否成功。 */
  onCreate: (input: CreateSourcingOfferInput) => Promise<boolean>;
  /** onLocalError 报告本地校验失败文案，不发起后端请求。 */
  onLocalError: (message: string) => void;
}

/**
 * OfferCreateForm 是手动/半自动货源录入表单。
 * 元金额在本地转换为分，图片库图片至少选择一张，URL 与起批量先做本地校验再调用后端。
 */
const OfferCreateForm: React.FC<OfferCreateFormProps> = ({
  defaultPlatform,
  saving,
  libraryImageIDPicker: LibraryImageIDPicker,
  onCreate,
  onLocalError,
}) => {
  // platform 是表单当前选择的货源平台。
  const [platform, setPlatform] = useState<SourcingPlatform>(defaultPlatform);
  // sourceItemId 是上游商品标识文本。
  const [sourceItemId, setSourceItemId] = useState('');
  // title 是货源商品标题。
  const [title, setTitle] = useState('');
  // sourceUrl 是上游商品链接。
  const [sourceUrl, setSourceUrl] = useState('');
  // costYuan 是单件进价的元文本。
  const [costYuan, setCostYuan] = useState('');
  // shippingYuan 是运费的元文本，空串按 0 处理。
  const [shippingYuan, setShippingYuan] = useState('');
  // moqText 是最小起批量的整数字符串，默认 1。
  const [moqText, setMoqText] = useState('1');
  // skusText 是逗号或换行分隔的规格文本。
  const [skusText, setSkusText] = useState('');
  // imageNumbers 是已选择的图片库数字主键列表，提交时转成字符串数组。
  const [imageNumbers, setImageNumbers] = useState<number[]>([]);
  // importMode 是录入方式。
  const [importMode, setImportMode] = useState<SourcingImportMode>('manual');
  // notes 是人工备注。
  const [notes, setNotes] = useState('');
  // pickerOpen 表示多选图片选择器是否打开。
  const [pickerOpen, setPickerOpen] = useState(false);

  // handleSubmit 在本地完成必填、金额、起批量、URL 与图片张数校验后再提交。
  const handleSubmit = async (): Promise<void> => {
    if (title.trim() === '' || sourceItemId.trim() === '') {
      onLocalError('请填写上游商品 ID 和货源标题');
      return;
    }
    if (!isValidHttpUrl(sourceUrl)) {
      onLocalError('上游商品链接必须是有效的 http 或 https 地址');
      return;
    }
    // costCents 解析单件进价；空串视为 0 元进价。
    const costCents = costYuan.trim() === '' ? 0 : parseYuanToCents(costYuan);
    // shippingCents 解析运费；空串视为 0 元运费。
    const shippingCents = shippingYuan.trim() === '' ? 0 : parseYuanToCents(shippingYuan);
    if (costCents === null || shippingCents === null) {
      onLocalError('进价和运费必须是非负数字，最多两位小数');
      return;
    }
    // moq 解析起批量；空串按默认 1 处理。
    const moq = moqText.trim() === '' ? 1 : Number(moqText.trim());
    if (!Number.isInteger(moq) || moq < 1) {
      onLocalError('最小起批量必须是大于等于 1 的整数');
      return;
    }
    if (imageNumbers.length === 0) {
      onLocalError('必须至少从本地图片库选择一张商品图片');
      return;
    }
    // payload 是转换后的创建入参，金额为整数分。
    const payload: CreateSourcingOfferInput = {
      platform,
      sourceItemId: sourceItemId.trim(),
      title: title.trim(),
      sourceUrl: sourceUrl.trim(),
      costCents,
      shippingCents,
      moq,
      skus: parseSkusInput(skusText),
      imageIds: imageNumbers.map(/* toImageString 把图片库数字主键转成后端要求的字符串 ID。 */ id => String(id)),
      importMode,
      notes: notes.trim(),
    };
    // ok 表示服务端是否成功创建。
    const ok = await onCreate(payload);
    if (ok) {
      setSourceItemId('');
      setTitle('');
      setSourceUrl('');
      setCostYuan('');
      setShippingYuan('');
      setMoqText('1');
      setSkusText('');
      setImageNumbers([]);
      setNotes('');
    }
  };

  return (
    <section className="rounded-2xl border border-slate-200/80 bg-white p-6 shadow-sm">
      <div className="flex items-center gap-2">
        <Plus className="h-4 w-4 text-brand" />
        <h2 className="text-lg font-extrabold text-slate-900">手动导入货源</h2>
      </div>
      <p className="mt-1 text-xs text-slate-500">
        服务端不爬取上游网页；请人工核对链接、进价与规格后录入。图片必须来自本地图片库（用于后续自有素材合规管理，勿直接搬运带水印图片）。
      </p>
      <div className="mt-4 grid gap-4 md:grid-cols-3">
        <label className={FIELD_LABEL_CLASS}>
          <span>货源平台</span>
          <select className={FIELD_INPUT_CLASS} value={platform} onChange={/* 切换录入平台下拉值。 */ e => setPlatform(e.target.value as SourcingPlatform)}>
            {Object.entries(SOURCING_PLATFORM_LABELS).map(([key, label]) => /* 渲染录入表单的平台选项。 */ (
              <option key={key} value={key}>{label}</option>
            ))}
          </select>
        </label>
        <label className={FIELD_LABEL_CLASS}>
          <span>上游商品 ID</span>
          <input className={FIELD_INPUT_CLASS} value={sourceItemId} onChange={/* 更新上游商品 ID 文本。 */ e => setSourceItemId(e.target.value)} placeholder="如 9988776655" />
        </label>
        <label className={FIELD_LABEL_CLASS}>
          <span>录入方式</span>
          <select className={FIELD_INPUT_CLASS} value={importMode} onChange={/* 切换录入方式下拉值。 */ e => setImportMode(e.target.value as SourcingImportMode)}>
            <option value="manual">{SOURCING_IMPORT_MODE_LABELS.manual}</option>
            <option value="semi_auto">{SOURCING_IMPORT_MODE_LABELS.semi_auto}</option>
          </select>
        </label>
        <label className={`${FIELD_LABEL_CLASS} md:col-span-2`}>
          <span>货源标题</span>
          <input className={FIELD_INPUT_CLASS} value={title} onChange={/* 更新货源标题文本。 */ e => setTitle(e.target.value)} placeholder="填写上游商品标题" />
        </label>
        <label className={FIELD_LABEL_CLASS}>
          <span>最小起批量</span>
          <input className={FIELD_INPUT_CLASS} inputMode="numeric" value={moqText} onChange={/* 更新起批量文本。 */ e => setMoqText(e.target.value)} />
        </label>
        <label className={`${FIELD_LABEL_CLASS} md:col-span-3`}>
          <span>上游商品链接</span>
          <input className={FIELD_INPUT_CLASS} value={sourceUrl} onChange={/* 更新上游商品链接。 */ e => setSourceUrl(e.target.value)} placeholder="https://detail.1688.com/offer/..." />
        </label>
        <label className={FIELD_LABEL_CLASS}>
          <span>单件进价（元）</span>
          <input className={FIELD_INPUT_CLASS} inputMode="decimal" value={costYuan} onChange={/* 更新进价元文本。 */ e => setCostYuan(e.target.value)} placeholder="0.00" />
        </label>
        <label className={FIELD_LABEL_CLASS}>
          <span>运费（元）</span>
          <input className={FIELD_INPUT_CLASS} inputMode="decimal" value={shippingYuan} onChange={/* 更新运费元文本。 */ e => setShippingYuan(e.target.value)} placeholder="0.00" />
        </label>
        <label className={FIELD_LABEL_CLASS}>
          <span>规格（逗号或换行分隔）</span>
          <input className={FIELD_INPUT_CLASS} value={skusText} onChange={/* 更新规格分隔文本。 */ e => setSkusText(e.target.value)} placeholder="白色, 黑色, 大号" />
        </label>
        <label className={`${FIELD_LABEL_CLASS} md:col-span-3`}>
          <span>备注（选填，含风险词会触发后端标记复核）</span>
          <input className={FIELD_INPUT_CLASS} value={notes} onChange={/* 更新备注文本。 */ e => setNotes(e.target.value)} />
        </label>
      </div>
      <div className="mt-4 flex flex-wrap items-center gap-3">
        <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 打开图片库多选器以选择货源图片。 */ () => setPickerOpen(true)}>
          选择图片库图片（已选 {imageNumbers.length} 张）
        </button>
        <div className="flex flex-wrap gap-2">
          {imageNumbers.map(/* renderThumb 渲染单张已选图片库图片缩略图。 */ id => (
            <img key={id} src={libraryImageContentUrl(id)} alt={`货源图 ${id}`} className="h-12 w-12 rounded-lg border border-slate-200 object-cover" />
          ))}
        </div>
      </div>
      <div className="mt-5">
        <button
          type="button"
          disabled={saving}
          onClick={/* 点击提交货源录入。 */ () => { void handleSubmit(); }}
          className="rounded-xl bg-brand px-5 py-2.5 text-sm font-bold text-white shadow-brand-active transition hover:opacity-95 disabled:opacity-50"
        >
          {saving ? '提交中…' : '导入货源'}
        </button>
      </div>
      {pickerOpen && (
        <LibraryImageIDPicker
          open={pickerOpen}
          maxSelect={RESALE_SOURCING_MAX_IMAGES}
          initialSelected={imageNumbers}
          title="选择货源图片"
          onClose={/* 关闭图片选择器。 */ () => setPickerOpen(false)}
          onSelect={/* 确认图片选择并更新已选图片列表。 */ ids => { setImageNumbers(ids); setPickerOpen(false); }}
        />
      )}
    </section>
  );
};

/** BindListingDialogProps 描述绑定闲鱼商品弹窗的属性。 */
interface BindListingDialogProps {
  /** offer 是正在绑定的启用中货源。 */
  offer: ResaleSourcingOffer;
  /** accounts 是可选闲鱼账号摘要。 */
  accounts: ResaleAccountOption[];
  /** saving 表示绑定请求是否在飞。 */
  saving: boolean;
  /** onLoadListedItems 在选定账号变化时通知父级按需读取本地商品。 */
  onLoadListedItems: (cookieId: string) => void;
  /** onClose 关闭弹窗。 */
  onClose: () => void;
  /** onBind 提交绑定入参并返回是否成功。 */
  onBind: (offerId: number, input: BindDropshipListingInput) => Promise<boolean>;
}

/** BindListingDialog 把一条货源绑定到指定闲鱼账号下的商品与规格；本地商品按需只读读取，零平台请求。 */
const BindListingDialog: React.FC<BindListingDialogProps> = ({ offer, accounts, saving, onLoadListedItems, onClose, onBind }) => {
  // cookieId 是弹窗内当前选择的闲鱼账号标识。
  const [cookieId, setCookieId] = useState('');
  // itemId 是弹窗内填写的闲鱼商品标识。
  const [itemId, setItemId] = useState('');
  // skuLabel 是规格标签；空串表示默认规格。
  const [skuLabel, setSkuLabel] = useState(offer.skus[0] ?? '');
  // salePriceYuan 是闲鱼售价元文本。
  const [salePriceYuan, setSalePriceYuan] = useState('');
  // costYuan 是可选进价覆盖元文本；留空表示继承货源进价。
  const [costYuan, setCostYuan] = useState(formatCents(offer.costCents));
  // shippingYuan 是可选运费覆盖元文本；留空表示继承货源运费。
  const [shippingYuan, setShippingYuan] = useState(formatCents(offer.shippingCents));
  // enabled 表示是否立即启用该直发映射。
  const [enabled, setEnabled] = useState(true);
  // localError 保存弹窗内本地校验失败文案。
  const [localError, setLocalError] = useState('');
  // items 保存当前所选账号在本地已同步的商品列表（组件内按需读取，避免把整个列表 Hook 状态耦合到弹窗）。
  const [items, setItems] = useState<ResaleListedItem[]>([]);
  // itemsLoading 标记当前账号本地商品是否正在读取。
  const [itemsLoading, setItemsLoading] = useState(false);

  // 账号变化时读取该账号本地商品，供快速选择并带出本地售价；卸载或切换账号时中止上一笔读取。
  useEffect(() => /* 在账号变化时读取本地商品并在清理时中止请求。 */ {
    onLoadListedItems(cookieId);
    if (cookieId.trim() === '') {
      setItems([]);
      return undefined;
    }
    // controller 取消切换账号后的旧商品列表请求。
    const controller = new AbortController();
    setItemsLoading(true);
    void (async () => /* loadAccountItems 读取所选账号的本地商品列表并处理取消。 */ {
      try {
        // result 是本地已同步商品列表。
        const result = await listResaleListedItems(cookieId, { signal: controller.signal });
        if (!controller.signal.aborted) {
          setItems(result);
          setItemsLoading(false);
        }
      } catch {
        if (!controller.signal.aborted) {
          setItems([]);
          setItemsLoading(false);
        }
      }
    })();
    return () => /* 清理当前账号商品读取请求。 */ { controller.abort(); };
  }, [cookieId, onLoadListedItems]);

  // handleBind 校验必填项与金额格式后提交绑定。
  const handleBind = async (): Promise<void> => {
    // saleCents 是闲鱼售价分。
    const saleCents = parseYuanToCents(salePriceYuan);
    if (cookieId.trim() === '' || itemId.trim() === '') {
      setLocalError('请选择闲鱼账号并填写闲鱼商品 ID');
      return;
    }
    if (saleCents === null) {
      setLocalError('请填写有效的闲鱼售价（非负、最多两位小数）');
      return;
    }
    // costCents 为可选进价覆盖；输入留空时不传给后端，由后端继承货源当前进价。
    const costCents = costYuan.trim() === '' ? undefined : (parseYuanToCents(costYuan) ?? undefined);
    // shippingCents 为可选运费覆盖。
    const shippingCents = shippingYuan.trim() === '' ? undefined : (parseYuanToCents(shippingYuan) ?? undefined);
    if ((costYuan.trim() !== '' && costCents === undefined) || (shippingYuan.trim() !== '' && shippingCents === undefined)) {
      setLocalError('进价与运费覆盖值必须是非负金额（最多两位小数），或留空继承货源值');
      return;
    }
    // ok 表示绑定是否成功落库。
    const ok = await onBind(offer.id, {
      cookieId: cookieId.trim(),
      itemId: itemId.trim(),
      skuLabel: skuLabel.trim(),
      salePriceCents: saleCents,
      costCents,
      shippingCents,
      enabled,
    });
    if (ok) onClose();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4" role="dialog" aria-modal="true" aria-label="绑定闲鱼商品">
      <div className="max-h-[90vh] w-full max-w-xl overflow-y-auto rounded-2xl bg-white p-6 shadow-xl">
        <h3 className="text-lg font-extrabold text-slate-900">绑定直发商品</h3>
        <p className="mt-1 text-xs text-slate-500">
          货源：{offer.title}（进价 ¥{formatCents(offer.costCents)} + 运费 ¥{formatCents(offer.shippingCents)}）
        </p>
        <div className="mt-4 grid gap-4 md:grid-cols-2">
          <label className={FIELD_LABEL_CLASS}>
            <span>闲鱼账号</span>
            <select
              className={FIELD_INPUT_CLASS}
              value={cookieId}
              onChange={/* 切换绑定目标闲鱼账号并清空已选商品。 */ e => { setCookieId(e.target.value); setItemId(''); }}
            >
              <option value="">请选择账号</option>
              {accounts.map(/* renderAccountOption 渲染单个可选账号选项。 */ account => (
                <option key={account.id} value={account.id}>{account.nickname || account.username || account.id}</option>
              ))}
            </select>
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>本地商品（可选快捷带出）</span>
            <select
              className={FIELD_INPUT_CLASS}
              value=""
              disabled={cookieId === '' || itemsLoading}
              onChange={/* 选中本地商品后回填商品 ID 与本地售价。 */ e => {
                // selected 是本地匹配到的商品对象。
                const selected = items.find(/* matchItem 按商品 ID 匹配下拉选中的本地商品。 */ entry => entry.itemId === e.target.value);
                if (selected) {
                  setItemId(selected.itemId);
                  setSalePriceYuan(selected.price);
                }
              }}
            >
              <option value="">{itemsLoading ? '正在读取本地商品…' : `选择本地商品（共 ${items.length} 件）`}</option>
              {items.map(/* renderLocalItem 渲染单个本地商品快捷选项。 */ entry => (
                <option key={`${entry.cookieId}-${entry.itemId}`} value={entry.itemId}>{entry.title}（¥{entry.price}）</option>
              ))}
            </select>
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>闲鱼商品 ID</span>
            <input className={FIELD_INPUT_CLASS} value={itemId} onChange={/* 更新手填闲鱼商品 ID。 */ e => setItemId(e.target.value)} placeholder="输入商品 ID" />
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>规格标签</span>
            <select className={FIELD_INPUT_CLASS} value={skuLabel} onChange={/* 切换绑定规格标签。 */ e => setSkuLabel(e.target.value)}>
              <option value="">默认规格（不限定）</option>
              {offer.skus.map(/* renderSkuOption 渲染货源已有规格选项。 */ sku => (
                <option key={sku} value={sku}>{sku}</option>
              ))}
            </select>
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>闲鱼售价（元）</span>
            <input className={FIELD_INPUT_CLASS} inputMode="decimal" value={salePriceYuan} onChange={/* 更新闲鱼售价文本。 */ e => setSalePriceYuan(e.target.value)} />
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>启用该直发映射</span>
            <select className={FIELD_INPUT_CLASS} value={enabled ? '1' : '0'} onChange={/* 切换映射启用开关。 */ e => setEnabled(e.target.value === '1')}>
              <option value="1">启用</option>
              <option value="0">暂停</option>
            </select>
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>进价快照覆盖（留空继承货源）</span>
            <input className={FIELD_INPUT_CLASS} inputMode="decimal" value={costYuan} onChange={/* 更新进价覆盖文本。 */ e => setCostYuan(e.target.value)} />
          </label>
          <label className={FIELD_LABEL_CLASS}>
            <span>运费快照覆盖（留空继承货源）</span>
            <input className={FIELD_INPUT_CLASS} inputMode="decimal" value={shippingYuan} onChange={/* 更新运费覆盖文本。 */ e => setShippingYuan(e.target.value)} />
          </label>
        </div>
        {localError && <p className="mt-3 text-xs font-bold text-rose-600">{localError}</p>}
        <div className="mt-6 flex justify-end gap-2">
          <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 关闭绑定弹窗不保存。 */ onClose}>取消</button>
          <button
            type="button"
            disabled={saving}
            onClick={/* 提交直发商品绑定。 */ () => { void handleBind(); }}
            className="rounded-xl bg-brand px-4 py-2 text-xs font-bold text-white disabled:opacity-50"
          >
            {saving ? '保存中…' : '确认绑定'}
          </button>
        </div>
      </div>
    </div>
  );
};

/** OfferListPanelProps 描述货源列表区块的输入属性。 */
interface OfferListPanelProps {
  /** offers 是当前筛选下的货源列表。 */
  offers: ResaleSourcingOffer[];
  /** loading 表示列表是否在加载。 */
  loading: boolean;
  /** saving 表示是否有写操作在飞。 */
  saving: boolean;
  /** onArchiveToggle 归档或恢复一条货源。 */
  onArchiveToggle: (offerId: number, next: 'active' | 'archived') => void;
  /** onOpenBind 打开指定货源的绑定弹窗。 */
  onOpenBind: (offer: ResaleSourcingOffer) => void;
}

/** OfferListPanel 渲染货源卡片列表；归档货源禁用绑定入口并允许恢复。 */
const OfferListPanel: React.FC<OfferListPanelProps> = ({ offers, loading, saving, onArchiveToggle, onOpenBind }) => (
  <section className="space-y-3">
    <h2 className="text-lg font-extrabold text-slate-900">已导入货源（{offers.length}）</h2>
    {loading && <p className="text-sm text-slate-500">正在加载货源…</p>}
    {!loading && offers.length === 0 && (
      <div className="rounded-2xl border border-dashed border-slate-300 bg-white/60 p-8 text-center text-sm text-slate-500">
        当前筛选条件下还没有货源，可先在上方手动导入。
      </div>
    )}
    <div className="grid gap-4 lg:grid-cols-2">
      {offers.map(/* renderOfferCard 渲染单条货源卡片。 */ offer => {
        // archived 表示该货源是否已归档。
        const archived = offer.status === 'archived';
        // thumbs 是可预览的数字图片库 ID。
        const thumbs = numericImageIds(offer.imageIds).slice(0, 4);
        return (
          <article key={offer.id} className="rounded-2xl border border-slate-200/80 bg-white p-5 shadow-sm">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="rounded-full bg-brand/10 px-2.5 py-0.5 text-xs font-bold text-brand">{sourcingPlatformLabel(offer.platform)}</span>
              <span className={`rounded-full px-2.5 py-0.5 text-xs font-bold ${archived ? 'bg-slate-100 text-slate-600' : 'bg-emerald-50 text-emerald-700'}`}>
                {SOURCING_OFFER_STATUS_LABELS[offer.status] ?? offer.status}
              </span>
            </div>
            <h3 className="mt-3 text-base font-extrabold text-slate-900">{offer.title}</h3>
            <p className="mt-1 text-xs text-slate-500">上游 ID：{offer.sourceItemId} · 起批量 {offer.moq} · {SOURCING_IMPORT_MODE_LABELS[offer.importMode] ?? offer.importMode}</p>
            <p className="mt-2 text-sm font-bold text-slate-800">
              进价 ¥{formatCents(offer.costCents)} + 运费 ¥{formatCents(offer.shippingCents)}
            </p>
            {offer.skus.length > 0 && <p className="mt-1 text-xs text-slate-500">规格：{offer.skus.join('、')}</p>}
            {offer.riskFlags.length > 0 && (
              <div className="mt-3 flex flex-wrap gap-1.5">
                {offer.riskFlags.map(/* renderRiskBadge 渲染单个风险标记徽标。 */ flag => (
                  <span key={flag} className="rounded-md bg-amber-50 px-2 py-0.5 text-[11px] font-bold text-amber-700">{sourcingRiskFlagLabel(flag)}</span>
                ))}
              </div>
            )}
            {thumbs.length > 0 && (
              <div className="mt-3 flex gap-2">
                {thumbs.map(/* renderOfferThumb 渲染货源已关联图片库缩略图。 */ id => (
                  <img key={id} src={libraryImageContentUrl(id)} alt="货源图片" className="h-14 w-14 rounded-lg border border-slate-200 object-cover" />
                ))}
              </div>
            )}
            {offer.notes && <p className="mt-3 text-xs text-slate-600">备注：{offer.notes}</p>}
            <div className="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-3">
              <a href={offer.sourceUrl} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-xs font-bold text-brand hover:underline">
                <ExternalLink className="h-3.5 w-3.5" /> 打开上游商品
              </a>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={saving}
                  className={SECONDARY_BUTTON_CLASS}
                  onClick={/* 切换该货源的归档或恢复状态。 */ () => onArchiveToggle(offer.id, archived ? 'active' : 'archived')}
                >
                  {archived ? '恢复' : '归档'}
                </button>
                <button
                  type="button"
                  disabled={saving || archived}
                  className={SECONDARY_BUTTON_CLASS}
                  title={archived ? '已归档货源不能绑定' : undefined}
                  onClick={/* 打开当前货源的绑定弹窗。 */ () => onOpenBind(offer)}
                >
                  <Link2 className="h-3.5 w-3.5" /> 绑定商品
                </button>
              </div>
            </div>
          </article>
        );
      })}
    </div>
  </section>
);

/** ListingListProps 描述直发映射列表的属性。 */
interface ListingListProps {
  /** listings 是已配置的直发映射。 */
  listings: ResaleDropshipListing[];
  /** offers 用于把映射的 offerId 关联回货源标题。 */
  offers: ResaleSourcingOffer[];
}

/** ListingList 展示直发商品映射快照与预估单件毛利（售价减退价再减运费）。 */
const ListingList: React.FC<ListingListProps> = ({ listings, offers }) => (
  <section className="rounded-2xl border border-slate-200/80 bg-white p-6 shadow-sm">
    <div className="flex items-center gap-2">
      <Package className="h-4 w-4 text-brand" />
      <h2 className="text-lg font-extrabold text-slate-900">直发商品映射（{listings.length}）</h2>
    </div>
    <p className="mt-1 text-xs text-slate-500">已付款的闲鱼订单命中启用中的映射后，在「直发待采购」页同步时进入待采购队列（幂等去重）。</p>
    {listings.length === 0 ? (
      <p className="mt-4 text-sm text-slate-500">尚未绑定任何闲鱼商品。</p>
    ) : (
      <div className="mt-4 overflow-x-auto">
        <table className="w-full min-w-[680px] text-left text-xs">
          <thead className="text-slate-500">
            <tr>
              <th className="py-2 pr-3">货源</th>
              <th className="py-2 pr-3">闲鱼账号 / 商品</th>
              <th className="py-2 pr-3">规格</th>
              <th className="py-2 pr-3">售价</th>
              <th className="py-2 pr-3">成本+运费</th>
              <th className="py-2 pr-3">预估毛利</th>
              <th className="py-2">状态</th>
            </tr>
          </thead>
          <tbody>
            {listings.map(/* renderListingRow 渲染单行直发映射。 */ row => {
              // offerTitle 是关联货源标题（若货源被筛选隐藏时回落为主键）。
              const offerTitle = offers.find(/* matchOffer 按主键查找映射对应的货源。 */ o => o.id === row.offerId)?.title ?? `货源 #${row.offerId}`;
              // profitCents 是预估单件毛利（分）。
              const profitCents = row.salePriceCents - row.costCents - row.shippingCents;
              return (
                <tr key={row.id} className="border-t border-slate-100 text-slate-700">
                  <td className="py-2.5 pr-3 font-bold">{offerTitle}</td>
                  <td className="py-2.5 pr-3">{row.cookieId} / {row.itemId}</td>
                  <td className="py-2.5 pr-3">{row.skuLabel || '默认'}</td>
                  <td className="py-2.5 pr-3">¥{formatCents(row.salePriceCents)}</td>
                  <td className="py-2.5 pr-3">¥{formatCents(row.costCents)} + ¥{formatCents(row.shippingCents)}</td>
                  <td className={`py-2.5 pr-3 font-bold ${profitCents < 0 ? 'text-rose-600' : 'text-emerald-700'}`}>¥{formatCents(profitCents)}</td>
                  <td className="py-2.5">{row.enabled ? '已启用' : '已暂停'}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    )}
  </section>
);

/**
 * ResaleSourcing 是货源平台导入与直发映射页面（Phase 1 手动/半自动模式）。
 * 不调用上游平台接口、不爬取网页、不使用个人号模拟登录；官方 1688 API 授权确认前统一人工录入。
 */
const ResaleSourcing: React.FC<ResaleSourcingProps> = ({ libraryImageIDPicker }) => {
  // state 是货源导入页 Hook 的全部状态与动作。
  const state = useResaleSourcing();
  // notice 保存本地校验或操作成功的页内提示。
  const [notice, setNotice] = useState<StatusNoticeState | null>(null);
  // bindingOffer 是正在绑定闲鱼商品的货源；null 表示弹窗关闭。
  const [bindingOffer, setBindingOffer] = useState<ResaleSourcingOffer | null>(null);

  // archiveToggle 提交归档或恢复并在成功后给出提示。
  const handleArchiveToggle = async (offerId: number, next: 'active' | 'archived'): Promise<void> => {
    // ok 表示状态更新是否成功。
    const ok = await state.setOfferStatus(offerId, next);
    if (ok) setNotice({ message: next === 'archived' ? '货源已归档，不再允许新建直发绑定。' : '货源已恢复为启用状态。', tone: 'success' });
  };

  // handleCreate 包装创建动作并在成功后给出提示。
  const handleCreate = async (input: CreateSourcingOfferInput): Promise<boolean> => {
    // ok 表示创建是否成功。
    const ok = await state.createOffer(input);
    if (ok) setNotice({ message: '货源导入成功，风险标记由服务端自动检测。', tone: 'success' });
    return ok;
  };

  // handleBind 包装绑定动作并在成功后给出提示。
  const handleBind = async (offerId: number, input: BindDropshipListingInput): Promise<boolean> => {
    // ok 表示绑定是否成功。
    const ok = await state.bindListing(offerId, input);
    if (ok) setNotice({ message: '直发商品映射已保存。', tone: 'success' });
    return ok;
  };

  return (
    <div className="space-y-6">
      <PageHeader title="货源导入" description="Phase 1：手动/半自动导入上游货源、本地图片库关联与直发商品绑定。">
        <button type="button" className={SECONDARY_BUTTON_CLASS} onClick={/* 手动刷新货源与映射列表。 */ state.reload}>
          <RefreshCw className="h-3.5 w-3.5" /> 刷新
        </button>
      </PageHeader>

      {state.error && (
        <div role="alert" className="rounded-xl border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-700">{state.error}</div>
      )}
      {notice && <StatusNotice message={notice.message} tone={notice.tone} onDismiss={/* 关闭页内操作提示。 */ () => setNotice(null)} />}

      <section className="rounded-2xl border border-slate-200/80 bg-white p-5 shadow-sm">
        <h2 className="text-sm font-extrabold text-slate-800">平台接入能力</h2>
        <div className="mt-3 grid gap-3 md:grid-cols-3">
          {(state.providers.length > 0 ? state.providers : FALLBACK_SOURCING_PROVIDERS).map(/* renderProviderCard 渲染单个货源平台能力说明。 */ provider => (
            <div key={provider.platform} className="rounded-xl border border-slate-100 bg-slate-50/80 p-3">
              <div className="flex items-center justify-between">
                <span className="text-sm font-bold text-slate-800">{provider.displayName}</span>
                <span className="text-[11px] font-bold text-slate-500">{provider.apiEnabled ? 'API 已启用' : '仅人工导入'}</span>
              </div>
              <p className="mt-1.5 text-xs text-slate-500">{provider.statusNote || '不爬取网页、不使用个人号模拟登录；官方 API 授权确认前仅开放人工录入。'}</p>
            </div>
          ))}
        </div>
      </section>

      <div className="flex flex-wrap items-center gap-3 rounded-2xl border border-slate-200/80 bg-white px-5 py-3">
        <label className="text-xs font-bold text-slate-600">
          <span className="mr-2">平台筛选</span>
          <select aria-label="平台筛选" className="rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs" value={state.platformFilter} onChange={/* 更新平台筛选条件。 */ e => state.setPlatformFilter(e.target.value)}>
            <option value="">全部平台</option>
            {Object.entries(SOURCING_PLATFORM_LABELS).map(([key, label]) => /* 渲染筛选栏的平台选项。 */ (
              <option key={key} value={key}>{label}</option>
            ))}
          </select>
        </label>
        <label className="text-xs font-bold text-slate-600">
          <span className="mr-2">状态筛选</span>
          <select aria-label="货源状态筛选" className="rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs" value={state.offerStatusFilter} onChange={/* 更新货源状态筛选条件。 */ e => state.setOfferStatusFilter(e.target.value as 'all' | 'active' | 'archived')}>
            <option value="all">全部状态</option>
            <option value="active">启用中</option>
            <option value="archived">已归档</option>
          </select>
        </label>
      </div>

      <OfferCreateForm
        defaultPlatform="1688"
        saving={state.saving}
        libraryImageIDPicker={libraryImageIDPicker}
        onCreate={handleCreate}
        onLocalError={/* 将本地校验失败展示为页内提示。 */ message => setNotice({ message, tone: 'warning' })}
      />
      <OfferListPanel
        offers={state.offers}
        loading={state.loading}
        saving={state.saving}
        onArchiveToggle={/* 处理归档或恢复按钮点击。 */ (id, next) => { void handleArchiveToggle(id, next); }}
        onOpenBind={/* 打开选定货源的绑定弹窗。 */ offer => setBindingOffer(offer)}
      />
      <ListingList listings={state.listings} offers={state.offers} />

      {bindingOffer && (
        <BindListingDialog
          offer={bindingOffer}
          accounts={state.accounts}
          saving={state.saving}
          onLoadListedItems={state.loadListedItems}
          onClose={/* 关闭绑定弹窗。 */ () => setBindingOffer(null)}
          onBind={handleBind}
        />
      )}
    </div>
  );
};

export default ResaleSourcing;
