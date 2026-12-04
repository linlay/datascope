import { useState } from 'react';
import { Alert, Button, Drawer, Empty, Select, Typography } from 'antd';
import { cardinalityLabels, databases, type Relationship } from '../api';
import { useI18n } from '../ui/preferences';

export function QueryRelationships({ id, driver }: { id: string; driver: string }) {
  const t = useI18n(),
    [open, setOpen] = useState(false),
    [loading, setLoading] = useState(false);
  const [rows, setRows] = useState<Relationship[]>([]),
    [table, setTable] = useState<string>(),
    [error, setError] = useState('');
  const load = async () => {
    setRows([]);
    setError('');
    setTable(undefined);
    setOpen(true);
    setLoading(true);
    try {
      setRows(await databases.queryRelationships(id));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  };
  const quote = driver === 'mysql' || driver === 'oceanbase' ? '\u0060' : '"';
  const ident = (name: string) => quote + name.split(quote).join(quote + quote) + quote;
  const qualified = (name: string) => driver==='sqlite'?ident(name):name.split('.').map(ident).join('.');
  return (
    <>
      <Button size="small" onClick={() => void load()}>
        {t('查看关联')}
      </Button>
      <Drawer open={open} onClose={() => setOpen(false)} title={t('表关系')} loading={loading}>
        {error && <Alert type="error" title={error} />}
        <Select
          showSearch
          allowClear
          style={{ width: '100%' }}
          placeholder={t('搜索数据表')}
          value={table}
          onChange={setTable}
          options={[...new Set(rows.flatMap((r) => [r.from, r.to]))].map((value) => ({ value }))}
        />
        {!loading && !rows.length && !error && <Empty description={t('没有可见关系')} />}
        {rows
          .filter((r) => !table || r.from === table || r.to === table)
          .map((r) => {
            const self = r.from === r.to;
            const condition = r.pairs
              .map(
                (p) =>
                  (self ? 'src' : qualified(r.from)) +
                  '.' +
                  ident(p.from) +
                  ' = ' +
                  (self ? 'dst' : qualified(r.to)) +
                  '.' +
                  ident(p.to),
              )
              .join(' AND ');
            return (
              <section key={r.id}>
                <h4>{table === r.to ? r.reverse_name || r.name : r.name}</h4>
                <div>
                  {r.from} → {r.to} · {t(cardinalityLabels[r.cardinality])}
                </div>
                <Typography.Paragraph copyable={{ text: condition }}>
                  <code>{condition}</code>
                </Typography.Paragraph>
                {self && <small>{t('自关联请使用 src 和 dst 表别名')}</small>}
                {r.cardinality !== 'one_to_one' && (
                  <small>{t('聚合前请确认每行代表的业务记录，避免重复计数。')}</small>
                )}
              </section>
            );
          })}
      </Drawer>
    </>
  );
}
