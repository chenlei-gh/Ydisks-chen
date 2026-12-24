import type { ResaleLocationPickerProps, ResaleLocationValue } from '../../../../shared/ui/resaleLocation';
import type { PublishLocation } from '../models';
import { ManualLocationPicker } from './ManualLocationPicker';

/** toResaleLocation 把商品发布使用的蛇形发货地转换为转卖草稿使用的驼峰发货地，保证两个 feature 的 UI 模型互不泄漏。 */
const toResaleLocation = (location: PublishLocation): ResaleLocationValue => ({
  area: location.area,
  city: location.city,
  divisionId: location.division_id,
  longitude: location.longitude,
  latitude: location.latitude,
  poiId: location.poi_id,
  poiName: location.poi_name,
  province: location.province,
});

/** ResaleLocationPicker 复用高德手动发货地弹窗并把确认结果归一为转卖草稿的发货地，避免转卖页面直接依赖商品发布的 UI 模型。 */
const ResaleLocationPicker = ({ open, onClose, onConfirm }: ResaleLocationPickerProps) => (
  <ManualLocationPicker
    open={open}
    onClose={onClose}
    onConfirm={/* location 是用户在高德弹窗中确认的蛇形发货地，转换后交给转卖草稿。 */ location => onConfirm(toResaleLocation(location))}
  />
);

export default ResaleLocationPicker;
