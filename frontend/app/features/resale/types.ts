/** ResalePurchaseStatus 是采购单在台账中的生命周期状态，取值与后端契约枚举逐值一致。 */
export type ResalePurchaseStatus = 'pending_inspect' | 'inspected' | 'listed' | 'sold' | 'returned' | 'abandoned';

/** ResalePurchase 是采购台账页面使用的服务端模型；金额保留服务端给出的元字符串，页面不重算。 */
export interface ResalePurchase {
  /** id 是采购单主键。 */
  id: number;
  /** sourceItemId 是原卖家商品标识，无法获取时为空串。 */
  sourceItemId: string;
  /** sourceUrl 是原商品链接，仅作为人工核对依据。 */
  sourceUrl: string;
  /** title 是买入时记录的商品标题。 */
  title: string;
  /** category 是类目文本。 */
  category: string;
  /** conditionNote 是成色备注。 */
  conditionNote: string;
  /** accessories 是配件清单。 */
  accessories: string;
  /** buyPrice 是买入价，单位为元，不含运费。 */
  buyPrice: string;
  /** buyShipping 是买入运费，单位为元。 */
  buyShipping: string;
  /** sellShipping 是本单卖出运费，单位为元；"0.00" 表示沿用成本参数默认值。 */
  sellShipping: string;
  /** targetProfit 是本单目标毛利，单位为元；"0.00" 表示沿用成本参数默认值。 */
  targetProfit: string;
  /** expectedPrice 是预期售价，单位为元；"0.00" 表示尚未校准。 */
  expectedPrice: string;
  /** floorPrice 是服务端按成本参数冻结的最低售价，单位为元；页面只展示，不重算。 */
  floorPrice: string;
  /** status 是采购单当前生命周期状态。 */
  status: ResalePurchaseStatus;
  /** listedCookieId 是上架账号标识，未上架时为空串。 */
  listedCookieId: string;
  /** listedItemId 是上架后的平台商品标识，AI 议价靠它反查底价。 */
  listedItemId: string;
  /** boughtAt 是买入时间（Unix 秒），0 表示未填写。 */
  boughtAt: number;
  /** createdAt 是记录创建时间（Unix 秒）。 */
  createdAt: number;
  /** updatedAt 是最近更新时间（Unix 秒）。 */
  updatedAt: number;
}

/** ResalePurchaseDraft 是采购单编辑器提交的草稿；底价不在草稿中，由服务端冻结。 */
export interface ResalePurchaseDraft {
  /** sourceItemId 是原卖家商品标识，可留空。 */
  sourceItemId: string;
  /** sourceUrl 是原商品链接，仅作为人工核对依据。 */
  sourceUrl: string;
  /** title 是商品标题，必填。 */
  title: string;
  /** category 是类目文本。 */
  category: string;
  /** conditionNote 是成色备注。 */
  conditionNote: string;
  /** accessories 是配件清单。 */
  accessories: string;
  /** buyPrice 是买入价，单位为元，不含运费。 */
  buyPrice: string;
  /** buyShipping 是买入运费，单位为元。 */
  buyShipping: string;
  /** sellShipping 是本单卖出运费，单位为元；空串表示沿用成本参数默认值。 */
  sellShipping: string;
  /** targetProfit 是本单目标毛利，单位为元；空串表示沿用成本参数默认值。 */
  targetProfit: string;
  /** expectedPrice 是预期售价，单位为元；空串表示尚未校准。 */
  expectedPrice: string;
  /** status 是采购单状态；空串表示使用默认的待验货。 */
  status: ResalePurchaseStatus | '';
  /** listedCookieId 是上架账号标识，未上架时为空串。 */
  listedCookieId: string;
  /** listedItemId 是上架后的平台商品标识，未上架时为空串。 */
  listedItemId: string;
  /** boughtAt 是买入时间（Unix 秒），0 表示未填写。 */
  boughtAt: number;
}

/** ResaleCostSettings 是成本参数页面使用的服务端模型；费率单位为万分比，金额单位为元。 */
export interface ResaleCostSettings {
  /** platformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。 */
  platformFeeBps: number;
  /** returnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。 */
  returnLossBps: number;
  /** defaultSellShipping 是默认卖出运费，单位为元。 */
  defaultSellShipping: string;
  /** defaultTargetProfit 是默认目标毛利，单位为元。 */
  defaultTargetProfit: string;
  /** updatedAt 是最近更新时间（Unix 秒）；从未保存过时为 0。 */
  updatedAt: number;
}

/** ResaleCostSettingsDraft 是成本参数表单提交的草稿；费率仍为万分比整数。 */
export interface ResaleCostSettingsDraft {
  /** platformFeeBps 是平台服务费率，单位为万分比（100 表示 1%）。 */
  platformFeeBps: number;
  /** returnLossBps 是退货损耗率，单位为万分比（100 表示 1%）。 */
  returnLossBps: number;
  /** defaultSellShipping 是默认卖出运费，单位为元。 */
  defaultSellShipping: string;
  /** defaultTargetProfit 是默认目标毛利，单位为元。 */
  defaultTargetProfit: string;
}

/** RESALE_STATUS_LABELS 保存状态到中文标签的固定映射，供列表与筛选共用。 */
export const RESALE_STATUS_LABELS: Readonly<Record<ResalePurchaseStatus, string>> = {
  pending_inspect: '待验货',
  inspected: '已验货',
  listed: '已上架',
  sold: '已售出',
  returned: '已退回',
  abandoned: '已放弃',
};

/** RESALE_STATUS_OPTIONS 保存筛选下拉使用的状态顺序，与台账生命周期顺序一致。 */
export const RESALE_STATUS_OPTIONS: readonly ResalePurchaseStatus[] = ['pending_inspect', 'inspected', 'listed', 'sold', 'returned', 'abandoned'];

/** emptyResalePurchaseDraft 返回一份可直接编辑的新建采购单草稿。 */
export const emptyResalePurchaseDraft = (): ResalePurchaseDraft => ({
  sourceItemId: '',
  sourceUrl: '',
  title: '',
  category: '',
  conditionNote: '',
  accessories: '',
  buyPrice: '',
  buyShipping: '',
  sellShipping: '',
  targetProfit: '',
  expectedPrice: '',
  status: 'pending_inspect',
  listedCookieId: '',
  listedItemId: '',
  boughtAt: 0,
});

/** emptyResaleCostSettingsDraft 返回一份零值成本参数草稿，对应从未保存过的用户。 */
export const emptyResaleCostSettingsDraft = (): ResaleCostSettingsDraft => ({
  platformFeeBps: 0,
  returnLossBps: 0,
  defaultSellShipping: '0.00',
  defaultTargetProfit: '0.00',
});
