import { useMemo, useState } from 'react';
import { Alert, Button, Input, Modal, Space } from 'antd';
import type { Database } from '../api';
import { useI18n } from '../ui/preferences';
import { graphJSONExample, parseGraphJSON } from './graphJSON';

type GraphData = ReturnType<typeof parseGraphJSON>;
type Props = {
  db: Database;
  busy: boolean;
  error: string;
  onCancel: () => void;
  onSave: (graph: GraphData) => void;
  onEdit: () => void;
};

export function GraphJSONDialog({ db, busy, error, onCancel, onSave, onEdit }: Props) {
  const t = useI18n();
  const [text, setText] = useState('');
  const [showPrompt, setShowPrompt] = useState(false);
  const parsed = useMemo(() => {
    if (!text.trim()) return {};
    try { return { graph: parseGraphJSON(text, db.discovery?.tables ?? [], t) }; }
    catch (e) { return { problem: (e as Error).message }; }
  }, [text, db.discovery?.tables, t]);
  const prompt = useMemo(() => {
    if (!showPrompt) return '';
    const tables = db.discovery?.tables.map(table => ({
      name: table.name, columns: table.columns.map(({name,type,primary_key}) => ({name,type,primary_key})),
      foreign_keys: table.foreign_keys,
    }));
    return [
      t('分析下列表结构，使用已登记的表名和字段名推断有依据的关系。按示例输出 JSON，使用稳定且唯一的关系 ID，复合键写在同一 pairs 数组中。layout 为可选表卡片坐标。'),
      JSON.stringify(graphJSONExample, null, 2),
      JSON.stringify({ tables, existing_relationships: db.discovery?.relationships ?? [] }, null, 2),
    ].join('\n\n');
  }, [showPrompt, db.discovery, t]);
  const graph = parsed.graph;
  const existingIDs = new Set(db.discovery?.relationships?.map(r => r.id));
  return <Modal open title={t('从 JSON 导入')} okText={t('确认导入')} width={720}
    okButtonProps={{disabled: !graph}} confirmLoading={busy}
    onCancel={() => { if (!busy) onCancel(); }} onOk={() => { if (graph && !busy) onSave(graph); }}>
    <Space orientation="vertical" style={{width:'100%'}}>
      <Button onClick={() => setShowPrompt(!showPrompt)}>{t('查看 AI 提示词和表结构')}</Button>
      {showPrompt && <Input.TextArea aria-label={t('AI 提示词')} value={prompt} readOnly rows={6}
        onFocus={e => e.target.select()} />}
      <Input.TextArea aria-label={t('关系 JSON')} value={text} disabled={busy} rows={9}
        placeholder={JSON.stringify(graphJSONExample, null, 2)}
        onChange={e => { setText(e.target.value); onEdit(); }} />
      {parsed.problem && <Alert type="error" title={parsed.problem} />}
      {graph && <>
        <div>{t('将合并 {count} 条表关系，同 ID 的关系会更新。', {count:graph.relationships.length})}</div>
        <ul style={{maxHeight:150,overflow:'auto',margin:0}}>
          {graph.relationships.map(r => <li key={r.id}>{t(existingIDs.has(r.id) ? '修改' : '新增')} · {r.name} · {
            r.pairs.map(p => r.from + '.' + p.from + ' → ' + r.to + '.' + p.to).join(' AND ')
          }</li>)}
        </ul>
        {graph.layout && <div>{t('将替换当前画布布局，显示 {count} 张已登记的表卡片。', {count:Object.keys(graph.layout).length})}</div>}
      </>}
      {error && <Alert type="error" title={error} />}
    </Space>
  </Modal>;
}
