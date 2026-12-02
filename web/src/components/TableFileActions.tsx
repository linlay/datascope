import { useRef, useState } from 'react';
import { Alert, Button, Input, Modal, Space, Typography, type InputRef } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { platformRequest } from '../api';
import { navigate } from '../navigation';
import { useI18n } from '../ui/preferences';

export function TableFileActions() {
  const t = useI18n();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const submitting = useRef(false);
  const input = useRef<InputRef>(null);
  async function create() {
    const title = name.trim();
    if (!title || submitting.current) return;
    submitting.current = true;
    setBusy(true); setError('');
    try {
      const filename = /\.xlsx$/i.test(title) ? title : title + '.xlsx';
      const file = await platformRequest<{id: string}>('/api/personal-files?name=' + encodeURIComponent(filename), {method: 'POST'});
      navigate('files', file.id, {returnTo: window.location.hash});
    } catch (e) { setError((e as Error).message); }
    finally { submitting.current = false; setBusy(false); }
  }
  return <>
    <Button type="primary" icon={<PlusOutlined aria-hidden/>} onClick={() => {setName(t('未命名表格')); setError(''); setOpen(true);}}>{t('新建 Excel')}</Button>
    <Button onClick={() => navigate('files', undefined, {returnTo: window.location.hash})}>{t('我的文件')}</Button>
    <Modal open={open} title={t('新建 Excel')} okText={t('创建并编辑')} cancelText={t('取消')}
      confirmLoading={busy} closable={!busy} maskClosable={!busy} cancelButtonProps={{disabled: busy}}
      okButtonProps={{disabled: !name.trim()}} onOk={() => void create()} onCancel={() => {if (!busy) setOpen(false);}}
      afterOpenChange={visible => {if (visible) input.current?.focus({cursor: 'all'});}}>
      <Space direction="vertical" style={{width: '100%'}}>
        {error && <Alert type="error" showIcon title={t(error)}/>}
        <label htmlFor="new-excel-name">{t('文件名')}</label>
        <Input ref={input} id="new-excel-name" maxLength={150} value={name} disabled={busy}
          onChange={e => setName(e.target.value)} onPressEnter={() => void create()}/>
        <Typography.Text type="secondary">{t('创建空白工作簿并保存在「我的文件」，可自由编辑表头和内容。')}</Typography.Text>
      </Space>
    </Modal>
  </>;
}
