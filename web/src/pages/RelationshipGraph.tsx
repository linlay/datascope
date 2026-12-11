import { useEffect, useRef, useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  ConfigProvider,
  Empty,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Tag,
} from 'antd';
import { cardinalityLabels, databases, type Database, type Relationship, type TableSchema } from '../api';
import { useI18n } from '../ui/preferences';
import { GraphJSONDialog } from './GraphJSONDialog';
import { GraphImportDialog } from './GraphImportDialog';
import { graphLayoutKey, readGraphLayout, type Layout } from './graphLayout';
import './relationships.css';

type Point = { x: number; y: number };
type Drag = { table: string; field?: string; offset?: Point };
type Props = {
  db: Database;
  selected?: string;
  userID: number;
  writable: boolean;
  onDraft: (value: boolean) => void;
  onSaved: (db: Database) => void;
};
const symbols = {
  many_to_one: 'N:1',
  one_to_many: '1:N',
  one_to_one: '1:1',
  many_to_many: 'N:M',
  unknown: '?',
};
const cardWidth = 220,
  headerHeight = 48,
  rowHeight = 30;
function newID() {
  return (
    'rel_' +
    Array.from(crypto.getRandomValues(new Uint32Array(4)), (n) => n.toString(16).padStart(8, '0')).join('')
  );
}
function initialLayout(key: string, tables: TableSchema[], first: string, rels: Relationship[]): Layout {
  const saved = readGraphLayout(key, tables);
  if (saved) return saved;
  const neighbors = rels
    .filter((r) => r.from === first || r.to === first)
    .map((r) => (r.from === first ? r.to : r.from));
  return Object.fromEntries(
    [...new Set([first, ...neighbors])]
      .filter(Boolean)
      .map((name, i) => [name, { x: 32 + (i % 2) * 360, y: 56 + Math.floor(i / 2) * 280 }]),
  );
}
export function RelationshipGraph({ db, selected, userID, writable, onDraft, onSaved }: Props) {
  const t = useI18n(),
    tables = db.discovery?.tables ?? [],
    relations = db.discovery?.relationships ?? [];
  const key = graphLayoutKey(userID, db.id);
  const [layout, setLayout] = useState<Layout>(() =>
    initialLayout(key, tables, selected || tables[0]?.name || '', relations),
  );
  const [expanded, setExpanded] = useState<string[]>([]);
  const [search, setSearch] = useState('');
  const [zoom, setZoom] = useState(1);
  const [allRelations, setAllRelations] = useState(false);
  const [draft, setDraft] = useState<Relationship>();
  const [revision, setRevision] = useState({number:db.revision,etag:db.etag});
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [imports, setImports] = useState<Relationship[]>();
  const [checked, setChecked] = useState<string[]>([]);
  const [selectedTable, setSelectedTable] = useState(selected || tables[0]?.name || '');
  const canvas = useRef<HTMLDivElement>(null);
  const [drag, setDrag] = useState<Drag>();
  const [target, setTarget] = useState<{table: string; field: string}>();
  function finishDrag() {
    setDrag(undefined);
    setTarget(undefined);
  }
  const [graphImport, setGraphImport] = useState<'source' | 'json'>();
  const openImport = (mode: 'source' | 'json') => {
    setRevision({number: db.revision, etag: db.etag});
    setError('');
    setGraphImport(mode);
  };
  const editing = !!draft || !!imports || !!graphImport;
  useEffect(() => {
    onDraft(editing);
    return () => onDraft(false);
  }, [editing, onDraft]);
  useEffect(() => {
    try {
      localStorage.setItem(key, JSON.stringify(layout));
    } catch {
      /* optional preference */
    }
  }, [key, layout]);
  const find = (name: string) => tables.find((x) => x.name === name);
  const title = (name: string) => db.discovery?.annotations?.[name]?.display_name || name;
  const tableOptions = tables.map((x) => ({
    value: x.name,
    label: title(x.name) === x.name ? x.name : title(x.name) + ' · ' + x.name,
  }));
  const show = (name: string, point?: Point) =>
    setLayout((prev) => ({
      ...prev,
      [name]: point ||
        prev[name] || {
          x: 32 + (Object.keys(prev).length % 2) * 360,
          y: 56 + Math.floor(Object.keys(prev).length / 2) * 280,
        },
    }));
  const open = (r: Relationship) => {
    setRevision({number:db.revision,etag:db.etag});
    setError('');
    setDraft(structuredClone(r));
    if (find(r.from)) show(r.from);
    if (find(r.to)) show(r.to);
  };
  const create = (from: string, to: string, src = '', dst = '') =>
    open({
      id: newID(),
      name: '',
      from,
      to,
      pairs: [{ from: src, to: dst }],
      cardinality: 'unknown',
      enabled: true,
    });
  const patch = (v: Partial<Relationship>) => setDraft((prev) => (prev ? { ...prev, ...v } : prev));
  const close = () => {
    setDraft(undefined);
    setImports(undefined);
    setGraphImport(undefined);
    setError('');
  };
  const save = async (changes: Relationship[], positions?: Layout) => {
    setBusy(true);
    setError('');
    try {
      const next = await databases.saveRelationships(db.id, revision.number, revision.etag, changes);
      if (positions) setLayout(positions);
      onSaved(next);
      close();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const importKeys = () => {
    const items: Relationship[] = tables.flatMap((table) =>
      (table.foreign_keys || [])
        .filter(
          (f) => find(f.target) && !relations.some((r) => r.foreign_key === f.key && r.from === table.name),
        )
        .map((f) => ({
          id: newID(),
          name: title(f.target) + ' (' + f.pairs.map((p) => p.from).join(', ') + ')',
          from: table.name,
          to: f.target,
          pairs: f.pairs,
          cardinality: 'many_to_one',
          foreign_key: f.key,
          enabled: true,
        })),
    );
    setImports(items);
    setChecked([]);
    setRevision({number:db.revision,etag:db.etag});
    setError('');
  };
  const graphRelations = draft ? [...relations.filter((r) => r.id !== draft.id), draft] : relations;
  const columns = (table: TableSchema) => {
    if (expanded.includes(table.name)) return table.columns;
    const used = new Set(
      graphRelations.flatMap((r) =>
        r.pairs.flatMap((p) => [
          ...(r.from === table.name ? [p.from] : []),
          ...(r.to === table.name ? [p.to] : []),
        ]),
      ),
    );
    return table.columns.filter((c, i) => i < 4 || c.primary_key || used.has(c.name));
  };
  const visible = tables.filter((x) => Object.prototype.hasOwnProperty.call(layout, x.name));
  const width = Math.max(740, ...visible.map((x) => layout[x.name].x + cardWidth + 120));
  const height = Math.max(
    470,
    ...visible.map((x) => layout[x.name].y + headerHeight + columns(x).length * rowHeight + 70),
  );
  const startDrag = (e: React.DragEvent, payload: Drag) => {
    setDrag(payload);
    e.dataTransfer.setData('text/plain', payload.field || payload.table);
    e.dataTransfer.effectAllowed = 'move';
  };
  const drop = (e: React.DragEvent) => {
    e.preventDefault();
    const d = drag,
      box = canvas.current?.getBoundingClientRect();
    finishDrag();
    if (!d || d.field || !box) return;
    show(d.table, {
      x: Math.max(0, (e.clientX - box.left) / zoom - (d.offset?.x || 0)),
      y: Math.max(0, (e.clientY - box.top) / zoom - (d.offset?.y || 0)),
    });
    setSelectedTable(d.table);
  };
  const invalid = (r: Relationship) =>
    r.pairs
      .flatMap((p) => [
        [r.from, p.from],
        [r.to, p.to],
      ])
      .find(([name, col]) => !find(name)?.columns.some((c) => c.name === col));
  const relationList = relations.filter(
    (r) => allRelations || r.from === selectedTable || r.to === selectedTable,
  );
  return (
    <div className="rel-root" onDragEnd={finishDrag}>
      <div className="rel-toolbar">
        <strong>{t('表关系')}</strong>
        {drag?.field && <span className="rel-drag-status" role="status">
          <code>{drag.table}.{drag.field}</code> → {target ? <code>{target.table}.{target.field}</code> : t('拖到目标字段')}
        </span>}
        <Space wrap>
          <Button
            disabled={editing || busy}
            onClick={async () => {
              try {
                onSaved(await databases.get(db.id));
                setError('');
              } catch (e) {
                setError((e as Error).message);
              }
            }}
          >
            {t('刷新配置')}
          </Button>
          <Button
            disabled={!writable || editing || !tables.length}
            onClick={() => create(selectedTable || tables[0].name, '')}
          >
            {t('新建关系')}
          </Button>
          <Button disabled={!writable || editing} onClick={importKeys}>
            {t('从数据库外键导入')}
          </Button>
          <Button disabled={!writable || editing || !tables.length} onClick={() => openImport('source')}>
            {t('从其他数据源导入')}
          </Button>
          <Button disabled={!writable || editing || !tables.length} onClick={() => openImport('json')}>
            {t('从 JSON 导入')}
          </Button>
        </Space>
      </div>
      {!editing && error && <Alert type="error" title={error} />}
      <div className="rel-body">
        <aside className="rel-library">
          <strong>{t('数据表')}</strong>
          <Input.Search
            placeholder={t('搜索数据表')}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          {tables
            .filter((x) => (x.name + title(x.name)).toLowerCase().includes(search.toLowerCase()))
            .map((x) => (
              <button
                key={x.name}
                className={selectedTable === x.name ? 'selected' : ''}
                draggable
                onDragStart={(e) => startDrag(e, { table: x.name })}
                onClick={() => {
                  show(x.name);
                  setSelectedTable(x.name);
                }}
              >
                {title(x.name)}
                {title(x.name) !== x.name && <small>{x.name}</small>}
              </button>
            ))}
        </aside>
        <div className="rel-scroll">
          <div style={{ width: width * zoom, height: height * zoom }}>
            <div
              ref={canvas}
              className="rel-canvas"
              style={{ width, height, transform: 'scale(' + zoom + ')' }}
              onDragOver={(e) => { if (drag && !drag.field) e.preventDefault(); }}
              onDrop={drop}
            >
              <svg width={width} height={height} aria-label={t('关系连线')}>
                {graphRelations.map((r) => {
                  const a = find(r.from),
                    b = find(r.to),
                    p = layout[r.from],
                    q = layout[r.to];
                  if (!a || !b || !p || !q || !r.pairs.length) return null;
                  const i = columns(a).findIndex((c) => c.name === r.pairs[0].from),
                    j = columns(b).findIndex((c) => c.name === r.pairs[0].to);
                  if (i < 0 || j < 0) return null;
                  const self = a.name === b.name,
                    dir = self || p.x <= q.x ? 1 : -1;
                  const x = p.x + (dir === 1 ? cardWidth : 0),
                    x2 = q.x + (self || dir < 0 ? cardWidth : 0);
                  const y = p.y + headerHeight + (i + 0.5) * rowHeight,
                    y2 = q.y + headerHeight + (j + 0.5) * rowHeight;
                  const bend = self ? 90 : Math.max(45, Math.abs(x2 - x) * 0.45),
                    label = r.name || t('新建关系');
                  return (
                    <g
                      key={r.id}
                      className={r.id === draft?.id ? 'draft' : !r.enabled ? 'off' : ''}
                      onClick={() => !editing && open(r)}
                    >
                      <path
                        d={`M ${x} ${y} C ${x + dir * bend} ${y}, ${x2 + (self ? 1 : -dir) * bend} ${y2}, ${x2} ${y2}`}
                      />
                      <text x={self ? x + 65 : (x + x2) / 2} y={(y + y2) / 2 - 5} textAnchor="middle">
                        {label} · {symbols[r.cardinality]}
                        {r.pairs.length > 1 ? ' ×' + r.pairs.length : ''}
                      </text>
                    </g>
                  );
                })}
              </svg>
              {visible.map((table) => (
                <section
                  className="rel-node"
                  style={{ left: layout[table.name].x, top: layout[table.name].y, width: cardWidth }}
                  key={table.name}
                >
                  <header
                    draggable
                    onDragStart={(e) => {
                      const box = e.currentTarget.getBoundingClientRect();
                      startDrag(e, {
                        table: table.name,
                        offset: { x: (e.clientX - box.left) / zoom, y: (e.clientY - box.top) / zoom },
                      });
                    }}
                    onClick={() => setSelectedTable(table.name)}
                  >
                    <span title={table.name}>
                      {title(table.name)}
                      <small>{table.name}</small>
                    </span>
                    <button
                      title={t('从画布移除')}
                      onClick={(e) => {
                        e.stopPropagation();
                        setLayout((prev) =>
                          Object.fromEntries(Object.entries(prev).filter(([k]) => k !== table.name)),
                        );
                      }}
                    >
                      ×
                    </button>
                  </header>
                  {columns(table).map((col) => (
                    <div
                      className="rel-field"
                      data-link-state={!drag?.field ? undefined : target?.table === table.name && target.field === col.name
                        ? 'target' : drag.table === table.name && drag.field === col.name ? 'source' : 'candidate'}
                      key={col.name}
                      draggable={writable && !editing}
                      onDragStart={(e) => startDrag(e, { table: table.name, field: col.name })}
                      onDragOver={(e) => {
                        if (!drag?.field || !writable || editing) return;
                        e.preventDefault();
                        if (target?.table !== table.name || target.field !== col.name) setTarget({table:table.name, field:col.name});
                      }}
                      onDragLeave={(e) => {
                        if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setTarget(undefined);
                      }}
                      onDrop={(e) => {
                        const d = drag;
                        if (!d?.field || !writable || editing) return;
                        e.preventDefault();
                        e.stopPropagation();
                        finishDrag();
                        create(d.table, table.name, d.field, col.name);
                      }}
                    >
                      <i />
                      <span title={col.name}>{col.name}</span>
                      <small>{col.type}</small>
                      <i />
                    </div>
                  ))}
                  {table.columns.length > 4 && (
                    <button
                      className="rel-expand"
                      onClick={() =>
                        setExpanded((prev) =>
                          prev.includes(table.name)
                            ? prev.filter((s) => s !== table.name)
                            : [...prev, table.name],
                        )
                      }
                    >
                      {t(expanded.includes(table.name) ? '收起字段' : '展开字段')}
                    </button>
                  )}
                </section>
              ))}
            </div>
          </div>
        </div>
        {draft && (
          <aside className="rel-editor">
            <strong>{t(relations.some((r) => r.id === draft.id) ? '编辑关系' : '新建关系')}</strong>
            <ConfigProvider componentDisabled={!writable || busy}>
              <label>
                {t('业务名称')}
                <Input value={draft.name} onChange={(e) => patch({ name: e.target.value })} />
              </label>
              <label>
                {t('反向名称')}
                <Input value={draft.reverse_name} onChange={(e) => patch({ reverse_name: e.target.value })} />
              </label>
              {(['from', 'to'] as const).map((side) => (
                <label key={side}>
                  {t(side === 'from' ? '当前表' : '关联表')}
                  <Select
                    showSearch
                    optionFilterProp="label"
                    value={draft[side] || undefined}
                    options={tableOptions}
                    onChange={(v) => {
                      show(v);
                      patch({
                        [side]: v,
                        foreign_key: undefined,
                        pairs: draft.pairs.map((p) => ({ ...p, [side]: '' })),
                      });
                    }}
                  />
                </label>
              ))}
              {draft.foreign_key && (
                <Button disabled={!writable} onClick={() => patch({ foreign_key: undefined })}>
                  {t('转为手工关系')}
                </Button>
              )}
              <strong>{t('字段映射')}</strong>
              {draft.pairs.map((p, i) => (
                <div key={i} className="rel-pair">
                  {(['from', 'to'] as const).map((side) => (
                    <Select
                      key={side}
                      aria-label={t(side === 'from' ? '源字段' : '目标字段')}
                      showSearch
                      value={p[side] || undefined}
                      options={find(draft[side])?.columns.map((c) => ({ value: c.name, label: c.name }))}
                      onChange={(v) =>
                        patch({
                          foreign_key: undefined,
                          pairs: draft.pairs.map((old, j) => (j === i ? { ...old, [side]: v } : old)),
                        })
                      }
                    />
                  ))}
                  <Button
                    size="small"
                    aria-label={t('移除映射')}
                    disabled={draft.pairs.length === 1}
                    onClick={() =>
                      patch({ foreign_key: undefined, pairs: draft.pairs.filter((_, j) => j !== i) })
                    }
                  >
                    −
                  </Button>
                </div>
              ))}
              <Button
                onClick={() =>
                  patch({ foreign_key: undefined, pairs: [...draft.pairs, { from: '', to: '' }] })
                }
              >
                + {t('添加字段映射')}
              </Button>
              <code>
                {draft.pairs
                  .map(
                    (p) =>
                      (draft.from || '?') +
                      '.' +
                      (p.from || '?') +
                      ' = ' +
                      (draft.to || '?') +
                      '.' +
                      (p.to || '?'),
                  )
                  .join(' AND ')}
              </code>
              <label>
                {t('关系基数')}
                <Select
                  value={draft.cardinality}
                  options={Object.entries(symbols).map(([value, label]) => ({
                    value,
                    label: t(cardinalityLabels[value as Relationship['cardinality']]) + ' (' + label + ')',
                  }))}
                  onChange={(v) => patch({ cardinality: v })}
                />
              </label>
              <label>
                {t('启用关系')} <Switch checked={draft.enabled} onChange={(enabled) => patch({ enabled })} />
              </label>
            </ConfigProvider>
            {error && <Alert type="error" title={error} />}
            <Space>
              <Button disabled={busy} onClick={close}>
                {t('取消')}
              </Button>
              <Button
                type="primary"
                loading={busy}
                disabled={!writable || !draft.name.trim() || !draft.to}
                onClick={() => void save([draft])}
              >
                {t('保存关系')}
              </Button>
            </Space>
          </aside>
        )}
      </div>
      <div className="rel-toolbar">
        <Space>
          <Button size="small" disabled={zoom <= 0.6} onClick={() => setZoom((z) => Math.max(0.6, z - 0.1))}>
            −
          </Button>
          {Math.round(zoom * 100)}%
          <Button size="small" disabled={zoom >= 1.5} onClick={() => setZoom((z) => Math.min(1.5, z + 0.1))}>
            +
          </Button>
        </Space>
        <span>{t('拖动表头移动卡片，拖动字段建立关系')}</span>
      </div>
      <div className="rel-list">
        <Space>
          <strong>{allRelations ? t('全部关系') : title(selectedTable) + ' · ' + t('表关系')}</strong>
          <Checkbox checked={allRelations} onChange={(e) => setAllRelations(e.target.checked)}>
            {t('显示全部关系')}
          </Checkbox>
        </Space>
        {!relationList.length && (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('尚未配置关系')} />
        )}
        {relationList.map((r) => {
          const missing = invalid(r),
            stale =
              r.foreign_key &&
              !find(r.from)?.foreign_keys?.some(
                (k) =>
                  k.key === r.foreign_key &&
                  k.target === r.to &&
                  k.pairs.length === r.pairs.length &&
                  k.pairs.every((p, i) => p.from === r.pairs[i].from && p.to === r.pairs[i].to),
              );
          return (
            <div key={r.id}>
              <Button type="link" disabled={editing} onClick={() => open(r)}>
                {r.to === selectedTable ? r.reverse_name || r.name : r.name}
              </Button>
              <span>
                {r.from} → {r.to} · {symbols[r.cardinality]}
              </span>
              <Tag>{t(r.foreign_key ? '数据库外键' : '手工配置')}</Tag>
              {!r.enabled && <Tag>{t('已停用')}</Tag>}
              {missing && (
                <Tag color="red">
                  {t('缺失字段')} {missing.join('.')}
                </Tag>
              )}
              {stale && <Tag color="orange">{t('外键需复核')}</Tag>}
            </div>
          );
        })}
      </div>
      {graphImport === 'json' && <GraphJSONDialog db={db} busy={busy} error={error}
        onCancel={close} onEdit={() => setError('')} onSave={g => void save(g.relationships, g.layout)} />}
      {graphImport === 'source' && (
        <GraphImportDialog target={db} revision={revision} userID={userID}
          onCancel={() => setGraphImport(undefined)}
          onImported={(next, positions) => {
            if (positions) setLayout(positions);
            setGraphImport(undefined);
            if (next) onSaved(next);
          }}
        />
      )}
      <Modal
        open={!!imports}
        title={t('从数据库外键导入')}
        confirmLoading={busy}
        okText={t('确认导入')}
        okButtonProps={{ disabled: !checked.length }}
        onCancel={() => !busy && close()}
        onOk={() => void save((imports || []).filter((r) => checked.includes(r.id)))}
      >
        {imports?.length === 0 && <Empty description={t('没有可导入的已登记外键，请先检查表结构')} />}
        {imports?.map((r) => (
          <p key={r.id}>
            <Checkbox
              checked={checked.includes(r.id)}
              onChange={(e) =>
                setChecked((prev) => (e.target.checked ? [...prev, r.id] : prev.filter((x) => x !== r.id)))
              }
            >
              {r.from} → {r.to}
              <br />
              {r.pairs.map((p) => p.from + ' = ' + p.to).join(' AND ')}
            </Checkbox>
            <Input
              aria-label={t('业务名称')}
              value={r.name}
              onChange={(e) =>
                setImports((prev) =>
                  prev?.map((item) => (item.id === r.id ? { ...item, name: e.target.value } : item)),
                )
              }
            />
          </p>
        ))}
        {error && <Alert type="error" title={error} />}
      </Modal>
    </div>
  );
}
