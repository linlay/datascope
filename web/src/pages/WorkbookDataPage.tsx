import { Fragment, useEffect, useState, type ReactNode } from 'react';
import { Alert, Button, Select, Segmented, Space } from 'antd';
import { platformRequest, uploadWorkbooks, type SourceWorkbook, type Database } from '../api';
import { WorkbookEditor } from '../components/WorkbookEditor';
import { useRouteChoice } from '../navigation';
import { useI18n } from '../ui/preferences';

export function WorkbookDataPage(props: { db: Database; canEdit: boolean; children: ReactNode }) {
  return <WorkbookSource key={props.db.id} {...props}/>;
}

function WorkbookSource({ db, canEdit, children }: { db: Database; canEdit: boolean; children: ReactNode }) {
  const t = useI18n();
  const [mode, setMode] = useRouteChoice('display', canEdit ? 'preview' : 'database', canEdit ? ['preview', 'edit', 'database'] : ['database']);
  const [error, setError] = useState('');
  const [books, setBooks] = useState<SourceWorkbook[]>([]);
  const [selection, setSelection] = useState('');
  const [refresh, setRefresh] = useState(0);
  const [editorVersion, setEditorVersion] = useState(0);
  const [busy, setBusy] = useState(false);
  const book = books.find(b => b.id === selection) || books[0];
  const path = '/api/databases/'+encodeURIComponent(db.id)+'/workbooks';
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const load = async () => {
      try {
        const items = await platformRequest<SourceWorkbook[]>(path);
        if (live) setBooks(items);
      } catch (e) { if (live) setError((e as Error).message); }
      if (live && mode === 'database') timer = setTimeout(load, 5000);
    };
    void load();
    return () => { live = false; clearTimeout(timer); };
  }, [path, refresh, mode]);
  async function upload(files: File[], replace: boolean) {
    if (!files.length || (replace && !book)) return;
    setBusy(true); setError('');
    try {
      await uploadWorkbooks(replace ? path+'/'+encodeURIComponent(book.id) : path, files, replace ? 'PUT' : 'POST');
      if (replace) setEditorVersion(n=>n+1);
      setRefresh(n=>n+1);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  return <>
    <Space wrap>
      <Select aria-label={t('工作簿')} value={book?.id} style={{minWidth:160}} disabled={busy}
        options={books.map(b=>({value:b.id,label:b.title}))} onChange={id=>{setSelection(id);setError('');}}/>
      {canEdit && <>
        <Button disabled={busy} onClick={()=>document.getElementById('append-books')?.click()}>{t('追加工作簿')}</Button>
        <input id="append-books" type="file" accept=".xlsx" multiple hidden onChange={e=>{void upload(Array.from(e.target.files || []),false);e.target.value='';}}/>
        <Button disabled={busy || !book} onClick={()=>document.getElementById('replace-book')?.click()}>{t('替换所选工作簿')}</Button>
        <input id="replace-book" type="file" accept=".xlsx" hidden onChange={e=>{void upload(Array.from(e.target.files || []),true);e.target.value='';}}/>
        <Segmented value={mode} options={[
          {value:'preview',label:t('预览')},{value:'edit',label:t('编辑')},{value:'database',label:t('数据库')},
        ]} onChange={value=>{setError('');setMode(value);}}/>
      </>}
    </Space>
    {canEdit && <p>{t('追加的工作簿共享数据源「{0}」的访问权限。', {'0': db.name})}</p>}
    {book && <p>{t('查询表')} · {book.tables.join('、')}</p>}
    {error && <Alert type="error" showIcon title={t(error)}/>}
    {book?.sync_error && <Alert type="warning" showIcon title={t('工作簿同步失败')} description={book.sync_error}/>}
    {mode === 'database' ? <Fragment key={books.map(b=>b.id+'-'+b.revision).join(',')}>{children}</Fragment> :
      book && <WorkbookEditor key={editorVersion} id={db.id} book={book.id} database onError={setError}/>}
  </>;
}
