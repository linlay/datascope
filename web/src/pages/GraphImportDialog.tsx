import { useEffect, useState } from 'react';
import { Alert, Modal, Select, Space } from 'antd';
import { databases, managementCall, type Database } from '../api';
import { useAuth } from '../Auth';
import { useI18n } from '../ui/preferences';
import { graphLayoutKey, readGraphLayout, type Layout } from './graphLayout';

type Props = {
  target: Database;
  revision: { number: number; etag?: string };
  userID: number;
  onCancel: () => void;
  onImported: (next?: Database, positions?: Layout) => void;
};

export function GraphImportDialog({ target, revision, userID, onCancel, onImported }: Props) {
  const t = useI18n();
  const { user } = useAuth();
  const [sources, setSources] = useState<Database[]>();
  const [sourceID, setSourceID] = useState<string>();
  const [preview, setPreview] = useState<{ source: Database; positions?: Layout }>();
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    let active = true;
    databases.list().then(items => {
      if (active) setSources(items.filter(s => s.id !== target.id &&
        (user.system_admin || s.permissions?.includes('config.read'))));
    }).catch(e => { if (active) setError(e.message); });
    return () => { active = false; };
  }, [target.id, user.system_admin]);

  useEffect(() => {
    if (!sourceID) return;
    let active = true;
    managementCall<Database>('get_discovery', { database_id: sourceID }).then(source => {
      if (active) setPreview({
        source, positions: readGraphLayout(graphLayoutKey(userID, sourceID), target.discovery?.tables ?? []),
      });
    }).catch(e => { if (active) setError(e.message); });
    return () => { active = false; };
  }, [sourceID, userID, target.discovery?.tables]);

  const relationships = preview?.source.discovery?.relationships ?? [];
  const positions = preview?.positions;
  const ready = preview && (relationships.length > 0 || positions !== undefined);
  async function submit() {
    if (!ready || saving) return;
    setSaving(true);
    setError('');
    try {
      const next = relationships.length
        ? await databases.saveRelationships(target.id, revision.number, revision.etag, relationships)
        : undefined;
      onImported(next, positions);
    } catch (e) {
      setError((e as Error).message);
      setSaving(false);
    }
  }

  return <Modal open title={t('从其他数据源导入')} okText={t('确认导入')}
    confirmLoading={saving} okButtonProps={{ disabled: !ready }}
    onCancel={() => { if (!saving) onCancel(); }} onOk={() => void submit()}>
    <Space orientation="vertical" style={{ width: '100%' }}>
      <div>{t('目标库')} · {target.name}</div>
      <Select style={{ width: '100%' }} aria-label={t('来源库')} placeholder={t('选择来源库')}
        showSearch optionFilterProp="label" disabled={saving} loading={!sources && !error}
        options={sources?.map(s => ({ value: s.id, label: s.name + ' · ' + s.id }))}
        onChange={(id: string) => { setPreview(undefined); setError(''); setSourceID(id); }} />
      {sources?.length === 0 && <Alert type="info" title={t('没有可读取的其他数据源')} />}
      {preview && <>
        <div>{t('将合并 {count} 条表关系，同 ID 的关系会更新。', {count: relationships.length})}</div>
        <div>{positions === undefined ? t('当前浏览器没有来源布局，将保留目标布局。')
          : t('将替换当前画布布局，显示 {count} 张已登记的表卡片。', {count: Object.keys(positions).length})}</div>
      </>}
      {error && <Alert type="error" title={error} />}
    </Space>
  </Modal>;
}
