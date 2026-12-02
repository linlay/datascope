import { Fragment, useEffect, useRef, useState, type ReactNode } from 'react';
import { Alert, Button, Modal, Select, Segmented, Space } from 'antd';
import { CloudUploadOutlined, SwapOutlined } from '@ant-design/icons';
import { platformRequest, uploadWorkbooks, validateWorkbookFiles, workbookFileTypes, type SourceWorkbook, type Database } from '../api';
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
  const [dragging, setDragging] = useState(false);
  const [dropTarget, setDropTarget] = useState<'append' | 'replace' | null>(null);
  const [replacement, setReplacement] = useState<{files: File[]; book: SourceWorkbook} | null>(null);
  const appendInput = useRef<HTMLInputElement>(null);
  const replaceInput = useRef<HTMLInputElement>(null);
  const book = books.find(b => b.id === selection) || books[0];
  const path = '/api/databases/'+encodeURIComponent(db.id)+'/workbooks';
  useEffect(() => {
    if (!canEdit) { setDragging(false); setDropTarget(null); return; }
    if (busy || replacement) { setDragging(false); setDropTarget(null); }
    let timer: ReturnType<typeof setTimeout>;
    const clear = () => { clearTimeout(timer); setDragging(false); setDropTarget(null); };
    const enter = (event: DragEvent) => {
      if (!event.dataTransfer?.types.includes('Files')) return;
      event.preventDefault();
      if (busy || replacement) { event.dataTransfer.dropEffect = 'none'; return; }
      setDragging(true);
      clearTimeout(timer);
      // External file drags do not reliably emit dragend when Escape is used.
      timer = setTimeout(clear, 1000);
    };
    const leave = (event: DragEvent) => {
      if (!event.relatedTarget && (event.clientX <= 0 || event.clientY <= 0 || event.clientX >= window.innerWidth || event.clientY >= window.innerHeight)) clear();
    };
    const drop = (event: DragEvent) => {
      if (event.dataTransfer?.types.includes('Files')) event.preventDefault();
      clear();
    };
    const key = (event: KeyboardEvent) => { if (event.key === 'Escape') clear(); };
    document.addEventListener('dragenter', enter, true);
    document.addEventListener('dragover', enter, true);
    document.addEventListener('dragleave', leave, true);
    document.addEventListener('drop', drop, true);
    document.addEventListener('dragend', clear, true);
    document.addEventListener('keydown', key);
    window.addEventListener('blur', clear);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('dragenter', enter, true);
      document.removeEventListener('dragover', enter, true);
      document.removeEventListener('dragleave', leave, true);
      document.removeEventListener('drop', drop, true);
      document.removeEventListener('dragend', clear, true);
      document.removeEventListener('keydown', key);
      window.removeEventListener('blur', clear);
    };
  }, [canEdit, busy, replacement]);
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
  function choose(files: File[], replace: boolean) {
    if (!files.length || busy || replacement) return;
    try { validateWorkbookFiles(files, replace); }
    catch (e) { setError((e as Error).message); return; }
    setError('');
    if (replace) { if (book) setReplacement({files, book}); }
    else void upload(files);
  }
  async function upload(files: File[], target?: SourceWorkbook) {
    setBusy(true); setError('');
    try {
      await uploadWorkbooks(target ? path+'/'+encodeURIComponent(target.id) : path, files, target ? 'PUT' : 'POST');
      if (target) setEditorVersion(n=>n+1);
      setRefresh(n=>n+1);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  return <>
    <Space wrap>
      <Select aria-label={t('工作簿')} value={book?.id} style={{minWidth:160}} disabled={busy || !!replacement}
        options={books.map(b=>({value:b.id,label:b.title}))} onChange={id=>{setSelection(id);setError('');}}/>
      {canEdit && <>
        <Button loading={busy} disabled={busy} onClick={()=>appendInput.current?.click()}>{t('追加工作簿')}</Button>
        <input ref={appendInput} type="file" accept={workbookFileTypes} multiple hidden onChange={e=>{choose(Array.from(e.target.files || []),false);e.target.value='';}}/>
        <Button disabled={busy || !book} onClick={()=>replaceInput.current?.click()}>{t('替换所选工作簿')}</Button>
        <input ref={replaceInput} type="file" accept={workbookFileTypes} hidden onChange={e=>{choose(Array.from(e.target.files || []),true);e.target.value='';}}/>
        <Segmented value={mode} options={[
          {value:'preview',label:t('预览')},{value:'edit',label:t('编辑')},{value:'database',label:t('数据库')},
        ]} onChange={value=>{setError('');setMode(value);}}/>
      </>}
    </Space>
    {canEdit && <p>{t('追加的工作簿共享数据源「{0}」的访问权限。', {'0': db.name})}</p>}
    {book && <p>{t('查询表')} · {book.tables.join('、')}</p>}
    {error && <Alert type="error" showIcon title={t(error)}/>}
    {book?.sync_error && <Alert type="warning" showIcon title={t('工作簿同步失败')} description={book.sync_error}/>}
    <div className="workbook-drop-host">
      {mode === 'database' ? <Fragment key={books.map(b=>b.id+'-'+b.revision).join(',')}>{children}</Fragment> :
        book && <WorkbookEditor key={editorVersion} id={db.id} book={book.id} database onError={setError}/>}
      {dragging && canEdit && !busy && !replacement && <div className="workbook-drop-mask"
        onDragOver={e=>{e.preventDefault();if(!(e.target as Element).closest('[data-workbook-drop]')) {setDropTarget(null);e.dataTransfer.dropEffect='none';}}}>
        <div className="workbook-drop-panel" role="region" aria-label={t('拖拽上传')}>
          <div className="workbook-drop-heading"><strong>{t('松开文件以导入')}</strong><span>{t('移出页面或按 Esc 取消')}</span></div>
          <div className="workbook-drop-targets">
            {(['append','replace'] as const).map(target=><div key={target} data-workbook-drop={target}
              className={'workbook-drop-target '+target+(dropTarget===target?' is-over':'')+(!book && target==='replace'?' is-disabled':'')}
              aria-disabled={!book && target==='replace'}
              onDragOver={e=>{e.preventDefault();e.stopPropagation();e.dataTransfer.dropEffect=!book && target==='replace'?'none':'copy';setDropTarget(target);}}
              onDrop={e=>{e.preventDefault();e.stopPropagation();setDragging(false);setDropTarget(null);choose(Array.from(e.dataTransfer.files),target==='replace');}}>
              {target==='append'?<CloudUploadOutlined/>:<SwapOutlined/>}
              <div><strong>{t(target==='append'?'追加工作簿':'替换当前工作簿')}</strong>
                {target==='replace' && <div className="workbook-drop-filename" title={book?.title}>{book?.title || t('请先选择工作簿')}</div>}
                <small>{t(target==='append'?'支持多个文件 · XLSX / CSV / TSV':'单个文件 · 确认后替换')}</small></div>
            </div>)}
          </div>
        </div>
      </div>}
    </div>
    <Modal open={!!replacement} title={t('确认替换工作簿？')} okText={t('确认替换')} cancelText={t('取消')}
      onCancel={()=>setReplacement(null)} onOk={()=>{if(replacement){const pending=replacement;setReplacement(null);void upload(pending.files,pending.book);}}}>
      <p>{t('将使用「{0}」替换「{1}」。表头必须兼容，失败时保留原文件和数据。', {'0': replacement?.files[0]?.name, '1': replacement?.book.title})}</p>
      <p>{t('CSV、TSV 只能替换单工作表工作簿，原表名保持不变。')}</p>
    </Modal>
  </>;
}
