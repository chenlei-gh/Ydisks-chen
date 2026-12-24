import type { LibraryImageIDPickerProps } from '../../../../shared/ui/imageSource';
import { ImagePickerDialog } from './ImagePickerDialog';

/** LibraryImageIDPicker 多选图片库图片并只回传主键，不取回图片字节（提交时由服务端按主键读取）。 */
const LibraryImageIDPicker = ({ open, maxSelect, initialSelected, title, onClose, onSelect }: LibraryImageIDPickerProps) => (
  <ImagePickerDialog
    open={open}
    maxSelect={maxSelect}
    initialSelected={initialSelected}
    title={title}
    onClose={onClose}
    onConfirm={/* images 是按选择顺序排列的所选图片，只取主键交给调用方。 */ images => onSelect(images.map(/* image 取图片库主键。 */ image => image.id))}
  />
);

export default LibraryImageIDPicker;
