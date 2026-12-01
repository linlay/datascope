import { Fragment, useEffect, useState, type ReactNode } from 'react';
import { Alert, Segmented } from 'antd';
import { platformRequest, type Database } from '../api';
import { WorkbookEditor } from '../components/WorkbookEditor';
import { useRouteChoice } from '../navigation';
import { useI18n } from '../ui/preferences';

export function WorkbookDataPage({ db, canEdit, children }: { db: Database; canEdit: boolean; children: ReactNode }) {
  const t = useI18n();
  const [mode, setMode] = useRouteChoice('display', canEdit ? 'preview' : 'database', canEdit ? ['preview', 'edit', 'database'] : ['database']);
  const [error, setError] = useState('');
  const [syncError, setSyncError] = useState('');
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (mode !== 'database') return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try {
        const status = await platformRequest<{sync_error: string; revision: number}>('/api/databases/' + encodeURIComponent(db.id) + '/workbook/status');
        if (live) { setSyncError(status.sync_error); setRevision(status.revision); }
      } catch (e) { if (live) setSyncError((e as Error).message); }
      if (live) timer = setTimeout(refresh, 5000);
    };
    void refresh();
    return () => { live = false; clearTimeout(timer); };
  }, [db.id, mode]);
  return <>
    {canEdit && <Segmented value={mode} options={[
      { value: 'preview', label: t('预览') }, { value: 'edit', label: t('编辑') }, { value: 'database', label: t('数据库') },
    ]} onChange={value => { if (mode === 'database' || value === 'database') setError(''); setMode(value); }}/>}
    {mode === 'database' ? <>{syncError && <Alert type="warning" showIcon title={t('工作簿同步失败')} description={syncError}/>} <Fragment key={revision}>{children}</Fragment></> :
      <>{error && <Alert type="error" showIcon title={t(error)}/>}<WorkbookEditor id={db.id} database onError={setError}/></>}
  </>;
}
