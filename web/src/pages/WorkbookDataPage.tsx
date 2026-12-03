import { Fragment, useEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal, flushSync } from 'react-dom';
import { Alert, Button, Input, Modal, Select, Segmented, Tooltip } from 'antd';
import { CloudUploadOutlined, InfoCircleOutlined, SwapOutlined } from '@ant-design/icons';
import { platformRequest, uploadWorkbooks, validateWorkbookFiles, workbookFileTypes, type SourceWorkbook, type Database } from '../api';
import { ImportSchemaEditor } from '../components/ImportSchemaEditor';
import { WorkbookEditor } from '../components/WorkbookEditor';
import { TableFileActions } from '../components/TableFileActions';
import { navigate, useRouteChoice } from '../navigation';
import { useI18n } from '../ui/preferences';

export function WorkbookDataPage(props: { db: Database; canEdit: boolean; children: ReactNode }) {
  return <WorkbookSource key={props.db.id} {...props}/>;
}

function WorkbookSource({ db, canEdit, children }: { db: Database; canEdit: boolean; children: ReactNode }) {
  const t = useI18n();
  const [mode, setMode] = useRouteChoice('display', canEdit ? 'edit' : 'database', canEdit ? ['edit', 'database'] : ['database']);
  const [error, setError] = useState('');
  const [books, setBooks] = useState<SourceWorkbook[]>([]);
  const [selection, setSelection] = useState('');
  const [refresh, setRefresh] = useState(0);
  const [editorVersion, setEditorVersion] = useState(0);
  const [sheetName, setSheetName] = useState<string | null>(null);
  const [sheetNotice, setSheetNotice] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [tableBounds, setTableBounds] = useState({top:0,left:0,width:0,height:0});
  const [dropTarget, setDropTarget] = useState<'append' | 'replace' | null>(null);
  const [importing, setImporting] = useState<{files: File[]; books: SourceWorkbook[]} | null>(null);
  const [replacement, setReplacement] = useState<{files: File[]; book: SourceWorkbook} | null>(null);
  const appendInput = useRef<HTMLInputElement>(null);
  const replaceInput = useRef<HTMLInputElement>(null);
  const tableHost = useRef<HTMLDivElement>(null);
  const dragActive = useRef(false);
  const createdTable = useRef<string>();
  const book = books.find(b => b.id === selection) || books[0];
  const path = '/api/databases/'+encodeURIComponent(db.id)+'/workbooks';
  useEffect(() => {
    if (!canEdit) { setDragging(false); setDropTarget(null); return; }
    if (busy || replacement || importing) { setDragging(false); setDropTarget(null); }
    let timer: ReturnType<typeof setTimeout>;
    const bounds = () => {
      const rect = tableHost.current?.getBoundingClientRect();
      if (rect) {
        const top=Math.max(0,rect.top), left=Math.max(0,rect.left);
        setTableBounds({top,left,width:Math.max(0,Math.min(window.innerWidth,rect.right)-left),height:Math.max(0,Math.min(window.innerHeight,rect.bottom)-top)});
      }
    };
    const clear = () => { clearTimeout(timer); dragActive.current=false; setDragging(false); setDropTarget(null); };
    const enter = (event: DragEvent) => {
      if (!event.dataTransfer?.types.includes('Files')) return;
      event.preventDefault();
      if (busy || replacement || importing) { event.dataTransfer.dropEffect = 'none'; return; }
      if (!dragActive.current) {
        dragActive.current=true;
        // Install the page-wide drop surface before the cursor can enter the
        // cross-origin editor, whose drag events cannot bubble to this page.
        flushSync(() => { bounds(); setDragging(true); });
      }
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
    // React handles portal drops at the body before they reach document.
    // Clearing in capture can unmount the target before its onDrop runs.
    document.addEventListener('drop', drop);
    document.addEventListener('dragend', clear, true);
    document.addEventListener('keydown', key);
    window.addEventListener('blur', clear);
    const reposition = () => { if (dragActive.current) bounds(); };
    window.addEventListener('resize', reposition);
    window.addEventListener('scroll', reposition, true);
    return () => {
      clearTimeout(timer);
      dragActive.current=false;
      document.removeEventListener('dragenter', enter, true);
      document.removeEventListener('dragover', enter, true);
      document.removeEventListener('dragleave', leave, true);
      document.removeEventListener('drop', drop);
      document.removeEventListener('dragend', clear, true);
      document.removeEventListener('keydown', key);
      window.removeEventListener('blur', clear);
      window.removeEventListener('resize', reposition);
      window.removeEventListener('scroll', reposition, true);
    };
  }, [canEdit, busy, replacement, importing]);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const load = async () => {
      try {
        const items = await platformRequest<SourceWorkbook[]>(path);
        if (live) {
          setBooks(items);
          if (createdTable.current) {
            const selected = items.find(item => item.tables.includes(createdTable.current!));
            if (selected) { setSelection(selected.id); createdTable.current = undefined; }
          }
        }
      } catch (e) { if (live) setError((e as Error).message); }
      if (live && mode === 'database') timer = setTimeout(load, 5000);
    };
    void load();
    return () => { live = false; clearTimeout(timer); };
  }, [path, refresh, mode]);
  function choose(files: File[], replace: boolean) {
    if (!files.length || busy || replacement || importing) return;
    try { validateWorkbookFiles(files, replace); }
    catch (e) { setError((e as Error).message); return; }
    setError('');
    if (replace) { if (book) setReplacement({files, book}); }
    else void preview(files);
  }
  async function preview(files: File[]) {
    setBusy(true); setError('');
    try { setImporting({files,books:await uploadWorkbooks<SourceWorkbook[]>(path+'?preview=1',files)}); }
    catch(e) {setError((e as Error).message);}
    finally {setBusy(false);}
  }
  async function upload(files: File[], target?: SourceWorkbook, schema?: SourceWorkbook[]) {
    setBusy(true); setError('');
    try {
      await uploadWorkbooks(target ? path+'/'+encodeURIComponent(target.id) : path, files, target ? 'PUT' : 'POST', schema?.map(book => book.schema || []));
      setImporting(null);
      if (target) setEditorVersion(n=>n+1);
      setRefresh(n=>n+1);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  async function addSheet() {
    if (!book || !sheetName?.trim() || busy) return;
    setBusy(true);
    setError('');
    try {
      await platformRequest(path+'/'+encodeURIComponent(book.id)+'/sheets', {
        method:'POST', body:JSON.stringify({name:sheetName.trim()}),
      });
      setSheetName(null);
      setMode('database');
      setSheetNotice(true);
      setRefresh(n=>n+1);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  return <>
    <div className="workbook-toolbar" role="group" aria-label={t('工作簿工具栏')}>
      {canEdit && <TableFileActions source={db.id} onSaved={table=>{
        createdTable.current = table;
        setRefresh(n=>n+1);
        navigate('table',table,{database:db.id,display:'database'});
      }}/>}
      <Select className="workbook-picker" aria-label={t('工作簿')} value={book?.id} disabled={busy || !!replacement || !!importing}
        options={books.map(b=>({value:b.id,label:b.title}))} onChange={id=>{setSelection(id);setError('');}}/>
      {canEdit && <>
        <Button loading={busy} disabled={busy} onClick={()=>appendInput.current?.click()}>{t('追加工作簿')}</Button>
        <input ref={appendInput} type="file" accept={workbookFileTypes} multiple hidden onChange={e=>{choose(Array.from(e.target.files || []),false);e.target.value='';}}/>
        <Button disabled={busy || !book} onClick={()=>{setSheetName('');setSheetNotice(false);setError('');}}>{t('新增辅助页')}</Button>
        <Button disabled={busy || !book} onClick={()=>replaceInput.current?.click()}>{t('替换所选工作簿')}</Button>
        <input ref={replaceInput} type="file" accept={workbookFileTypes} hidden onChange={e=>{choose(Array.from(e.target.files || []),true);e.target.value='';}}/>
        <Tooltip trigger={['hover','focus']} title={<>
          <div>{t('追加的工作簿共享数据源「{0}」的访问权限。', {'0': db.name})}</div>
          <div>{t('可拖入 XLSX、CSV、TSV 文件追加或替换工作簿。')}</div>
        </>}>
          <Button type="text" icon={<InfoCircleOutlined/>} aria-label={t('工作簿说明')}/>
        </Tooltip>
      </>}
      {book && <Tooltip trigger={['hover','focus']} title={<div className="workbook-table-tooltip">{book.tables.join('、')}</div>}>
        <span className="workbook-table-summary" tabIndex={0} aria-label={t('查询表')+'：'+book.tables.join('、')}>
          <span>{t('查询表')}</span><span className="workbook-table-names">{book.tables.join('、')}</span>
        </span>
      </Tooltip>}
      {canEdit && <Segmented className="workbook-mode" value={mode} options={[
          {value:'edit',label:t('编辑')},{value:'database',label:t('数据库')},
        ]} onChange={value=>{setError('');setMode(value);}}/>}
    </div>
    {sheetNotice && <Alert type="success" showIcon closable onClose={()=>setSheetNotice(false)} title={t('辅助页已保存。当前协作会话结束后，重新进入「编辑」即可使用。')}/>}
    {error && sheetName === null && <Alert type="error" showIcon title={t(error)}/>}
    {book?.sync_error && <Alert type="warning" showIcon title={t('工作簿同步失败')} description={book.sync_error}/>}
    <div className="workbook-drop-host" ref={tableHost}>
      {mode === 'database' ? <Fragment key={books.map(b=>b.id+'-'+b.revision).join(',')}>{children}</Fragment> :
        book && <WorkbookEditor key={editorVersion} id={db.id} book={book.id} database onError={setError}/>}
    </div>
      {dragging && canEdit && !busy && !replacement && !importing && createPortal(<div className="workbook-drop-layer"
        onDragOver={e=>{e.preventDefault();if(!(e.target as Element).closest('[data-workbook-drop]')) {setDropTarget(null);e.dataTransfer.dropEffect='none';}}}>
        <div className="workbook-drop-mask" style={tableBounds}/>
        <div className="workbook-drop-panel" role="region" aria-label={t('拖拽上传')}>
          <div className="workbook-drop-heading"><strong>{t('松开文件以导入')}</strong><span>{t('移出页面或按 Esc 取消')}</span></div>
          <div className="workbook-drop-targets">
            {(['append','replace'] as const).map(target=><div key={target} data-workbook-drop={target}
              className={'workbook-drop-target '+target+(dropTarget===target?' is-over':'')+(!book && target==='replace'?' is-disabled':'')}
              aria-disabled={!book && target==='replace'}
              onDragOver={e=>{e.preventDefault();e.stopPropagation();e.dataTransfer.dropEffect=!book && target==='replace'?'none':'copy';setDropTarget(target);}}
              onDrop={e=>{e.preventDefault();e.stopPropagation();dragActive.current=false;setDragging(false);setDropTarget(null);choose(Array.from(e.dataTransfer.files),target==='replace');}}>
              {target==='append'?<CloudUploadOutlined/>:<SwapOutlined/>}
              <div><strong>{t(target==='append'?'追加工作簿':'替换当前工作簿')}</strong>
                {target==='replace' && <div className="workbook-drop-filename" title={book?.title}>{book?.title || t('请先选择工作簿')}</div>}
                <small>{t(target==='append'?'支持多个文件 · XLSX / CSV / TSV':'单个文件 · 确认后替换')}</small></div>
            </div>)}
          </div>
        </div>
      </div>,document.body)}
    <Modal open={sheetName !== null} title={t('新增辅助页')} okText={t('新增辅助页')} cancelText={t('取消')}
      confirmLoading={busy} okButtonProps={{disabled:!sheetName?.trim()}} onOk={()=>void addSheet()}
      onCancel={()=>{if (!busy) {setSheetName(null);setError('');}}}>
      <p>{t('辅助页随工作簿保存，仅用于在线编辑，不生成查询表。')}</p>
      <Input aria-label={t('工作表名称')} placeholder={t('工作表名称')} maxLength={31} value={sheetName ?? ''}
        disabled={busy} onChange={e=>setSheetName(e.target.value)} onPressEnter={()=>void addSheet()}/>
      {error && <Alert type="error" showIcon title={t(error)}/>}
    </Modal>
    <Modal open={!!importing} title={t('确认导入结构')} width={860} okText={t('确认导入')} cancelText={t('取消')}
      confirmLoading={busy} closable={!busy} maskClosable={!busy} cancelButtonProps={{disabled:busy}}
      styles={{body:{maxHeight:'65vh',overflowY:'auto'}}}
      onCancel={()=>{if(!busy)setImporting(null);}} onOk={()=>{if(importing)void upload(importing.files,undefined,importing.books);}}>
      {error && <Alert type="error" showIcon title={t(error)}/>}
      {importing && <ImportSchemaEditor books={importing.books} disabled={busy} onChange={books=>{setImporting({...importing,books});setError('');}}/>}
    </Modal>
    <Modal open={!!replacement} title={t('确认替换工作簿？')} okText={t('确认替换')} cancelText={t('取消')}
      onCancel={()=>setReplacement(null)} onOk={()=>{if(replacement){const pending=replacement;setReplacement(null);void upload(pending.files,pending.book);}}}>
      <p>{t('将使用「{0}」替换「{1}」。表头必须兼容，失败时保留原文件和数据。', {'0': replacement?.files[0]?.name, '1': replacement?.book.title})}</p>
      <p>{t('CSV、TSV 只能替换单工作表工作簿，原表名保持不变。')}</p>
    </Modal>
  </>;
}
