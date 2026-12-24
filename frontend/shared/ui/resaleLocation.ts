import type { ComponentType } from 'react';

/** ResaleLocationValue 是转卖上架草稿使用的发货地；字段采用驼峰命名，与生成契约的蛇形字段逐一对应。 */
export interface ResaleLocationValue {
  /** area 是发货地的区县名称。 */
  area: string;
  /** city 是发货地的城市名称。 */
  city: string;
  /** divisionId 是平台行政区划标识；发布实物时必须非空。 */
  divisionId: string;
  /** longitude 是发货地经度，合法范围为负 180 到 180。 */
  longitude: number;
  /** latitude 是发货地纬度，合法范围为负 90 到 90。 */
  latitude: number;
  /** poiId 是地图服务返回的兴趣点标识，可为空串。 */
  poiId: string;
  /** poiName 是地图服务返回的兴趣点名称，可为空串。 */
  poiName: string;
  /** province 是发货地的省份名称；发布实物时必须非空。 */
  province: string;
}

/** ResaleLocationPickerProps 是应用壳注入转卖页面的发货地选择器属性；未打开时不发起任何地图请求。 */
export interface ResaleLocationPickerProps {
  /** open 表示是否显示选择器；未打开时选择器不挂载，也不读取高德行政区数据。 */
  open: boolean;
  /** onClose 关闭选择器而不改动调用方已持有的发货地。 */
  onClose: () => void;
  /** onConfirm 返回用户在高德弹窗中确认的完整发货地，供调用方写入草稿。 */
  onConfirm: (location: ResaleLocationValue) => void;
}

/** ResaleLocationPickerComponent 是应用壳按需注入的发货地选择器组件类型。 */
export type ResaleLocationPickerComponent = ComponentType<ResaleLocationPickerProps>;
