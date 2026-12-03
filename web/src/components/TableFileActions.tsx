import { useRef, useState } from 'react';
import { Alert, Button, Input, Modal, Space } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { platformRequest, type Database, type SourceWorkbook } from '../api';
import { useI18n } from '../ui/preferences';
import { ImportSchemaEditor } from './ImportSchemaEditor';

type Destination =
  | { source: string; onSaved: (table: string) => void }
  | { organization: string; onCreated: (db: Database, table: string) => void };

function worksheetTsv(input: string) {
  if (input.includes('\t')) return input;
  const lines = input.split(/\r?\n/);
  const header = lines.find(line => line.trim() !== '')?.trim();
  if (!header?.includes(' ')) return input;
  return lines.map(line => line.trim().replace(/ +/g, '\t')).join('\n');
}

export function TableFileActions(props: Destination) {
  const t = useI18n();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState('');
  const [cells, setCells] = useState('');
  const [preview, setPreview] = useState<SourceWorkbook[]>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const submitting = useRef(false);
  const request = useRef('');
  const title = name.trim().replace(/\.xlsx$/i, '').trim();

  async function save() {
    if (!title || !cells.trim() || submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError('');
    try {
      if (/[/\\]/.test(title)) throw new Error(t('请提供有效的 .xlsx 文件名'));
      const body = new FormData();
      body.append('worksheet_tsv', new Blob([worksheetTsv(cells)]), title + '.xlsx');
      const params = new URLSearchParams();
      let path = '/api/databases/import';
      if ('source' in props) path = '/api/databases/' + encodeURIComponent(props.source) + '/workbooks';
      else {
        params.set('organization_id', props.organization);
        params.set('request_id', request.current);
        params.set('name', title);
      }
      if (!preview) params.set('preview', '1');
      else body.append('schema', JSON.stringify(preview.map(book => book.schema)));
      const url = path + '?' + params;
      const init = {method: 'POST', body};
      if (!preview) {
        setPreview(await platformRequest<SourceWorkbook[]>(url, init));
      } else {
        const table = preview[0].schema![0].name;
        if ('source' in props) {
          await platformRequest(url, init);
          props.onSaved(table);
        } else {
          props.onCreated(await platformRequest<Database>(url, init), table);
        }
        setOpen(false);
      }
    } catch (e) { setError((e as Error).message); }
    finally { submitting.current = false; setBusy(false); }
  }

  return <>
    <Button type="primary" icon={<PlusOutlined/>} onClick={() => {
      setName(t('未命名表格')); setCells(''); setPreview(undefined); setError('');
      request.current = Array.from(crypto.getRandomValues(new Uint32Array(4)), n => n.toString(16).padStart(8, '0')).join('');
      setOpen(true);
    }}>{t('新建 Excel')}</Button>
    <Modal open={open} title={t(preview ? '确认导入结构' : '新建 Excel')} width={preview ? 860 : 560}
      okText={t(preview ? '保存并创建数据表' : '预览并编辑导入结构')} cancelText={t('取消')}
      confirmLoading={busy} closable={!busy} maskClosable={!busy} cancelButtonProps={{disabled: busy}}
      okButtonProps={{disabled: !title || !cells.trim()}} onOk={() => void save()} onCancel={() => setOpen(false)}>
      <Space direction="vertical" style={{width:'100%'}}>
        {error && <Alert type="error" showIcon title={t(error)}/>}
        {preview ? <>
          <ImportSchemaEditor books={preview} disabled={busy} onChange={setPreview}/>
          <Button disabled={busy} onClick={()=>setPreview(undefined)}>{t('返回编辑')}</Button>
        </> : <>
          <Alert type="info" showIcon title={t('source' in props ? '保存到当前工作簿数据源' : '在当前空间创建工作簿数据源')}/>
          <label htmlFor="new-excel-name">{t('文件名')}</label>
          <Input id="new-excel-name" maxLength={150} value={name} disabled={busy} onChange={e=>setName(e.target.value)}/>
          <label htmlFor="new-excel-cells">{t('首行为表头，列之间用 Tab 或一个及以上空格分隔，也可从 Excel 粘贴')}</label>
          <Input.TextArea id="new-excel-cells" rows={6} value={cells} disabled={busy}
            placeholder={'ID\tName\n001\tAlice'} onChange={e=>setCells(e.target.value)}/>
        </>}
      </Space>
    </Modal>
  </>;
}
