import { useId, useRef, type AriaAttributes } from 'react';
import { Button, Typography } from 'antd';
import { FolderOpenOutlined } from '@ant-design/icons';
import { useI18n } from '../ui/preferences';

type Props = AriaAttributes & {
 id?: string;
 label: string;
 accept: string;
 multiple?: boolean;
 disabled?: boolean;
 names: string[];
 onChange?: (files: File[]) => void;
};

export function FilePicker({ label, accept, multiple, disabled, names, onChange, ...buttonProps }: Props) {
 const t = useI18n();
 const input = useRef<HTMLInputElement>(null);
 const status = useId();
 return <div className="file-picker">
  <input ref={input} hidden type="file" accept={accept} multiple={multiple} disabled={disabled} onChange={event => {
   const files = Array.from(event.currentTarget.files || []);
   event.currentTarget.value = '';
   if (files.length) onChange?.(files);
  }} />
  <Button {...buttonProps} htmlType="button" disabled={disabled} icon={<FolderOpenOutlined />}
   aria-describedby={[buttonProps['aria-describedby'], status].filter(Boolean).join(' ')}
   onClick={() => input.current?.click()}>{label}</Button>
  <Typography.Text type={names.length ? undefined : 'secondary'} id={status} role="status">
   {names.length ? names.join(t('、')) : t('尚未选择文件')}
  </Typography.Text>
 </div>;
}
