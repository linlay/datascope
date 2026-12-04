import { useI18n } from '../ui/preferences';
import { useEffect, useMemo, useState } from 'react';
import { Alert, Button, Card, Descriptions, Empty, Input, Segmented, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType, SorterResult } from 'antd/es/table/interface';
import { api, type BrowseResult, type QueryResult, type Row, type TableInfo, type TableSchema } from '../api';
import { CellValue, ResultTable, SchemeTag, SqlBlock } from '../components/shared';
import { selectResource, setRouteParams, useRoute, useRouteChoice } from '../navigation';

import { CodeEditor } from '../components/CodeEditor';

const { Text } = Typography;

interface Filter {
  col: string;
  val: string;
}

export function DataBrowser({ table, driver = 'sqlite', onOpenTable }: { table?: string; driver?: string; onOpenTable: (table: string, filter?: Filter) => void }) {
 const t=useI18n();
  const [tables, setTables] = useState<TableInfo[]>([]);
  const [error, setError] = useState<string>();
  const [search, setSearch] = useState('');
  useEffect(()=>{
   if(!tables.length)return;
   if(!table||!tables.some(item=>item.name===table))selectResource(tables[0].name,true);
  },[table,tables]);

  useEffect(() => {
    api.tables().then(setTables).catch((e: Error) => setError(e.message));
  }, []);

  const groups = useMemo(() => {
    const term = search.trim().toLowerCase();
    const visible = tables.filter((tableInfo) => !term || tableInfo.name.toLowerCase().includes(term) || tableInfo.comment.toLowerCase().includes(term) || (tableInfo.display_name??'').toLowerCase().includes(term));
    return Array.from(new Set(tables.map(tableInfo=>tableInfo.scheme)))
      .map((scheme) => ({ scheme, tables: visible.filter((tableInfo) => tableInfo.scheme === scheme) }))
      .filter((g) => g.tables.length > 0);
  }, [tables, search]);

  const current = table ?? tables[0]?.name;

  return (
    <div className="browser">
      <Card size="small" className="browser-tables" title={t("数据表（{0}）", {"0":(tables.length)})}>
        <Input.Search placeholder={t("按表名或中文注释筛选")} allowClear onChange={(e) => setSearch(e.target.value)} style={{ marginBottom: 8 }} />
        {error && <Alert type="error" message={error} showIcon />}
        {groups.map((g) => (
          <div key={g.scheme} className="table-group">
            <div className="table-group-title">
              <SchemeTag scheme={g.scheme} />
            </div>
            {g.tables.map((tableInfo) => (
              <button
                key={tableInfo.name}
                type="button"
                className={`table-item${tableInfo.name === current ? ' active' : ''}`}
                onClick={() => onOpenTable(tableInfo.name)}
              >
                <span className="table-item-name mono">{tableInfo.name}</span>
                <span className="table-item-count mono">{tableInfo.row_count_estimated?t("约 "):''}{tableInfo.row_count}</span>
                <span className="table-item-comment">{tableInfo.display_name||tableInfo.comment}</span>
              </button>
            ))}
          </div>
        ))}
      </Card>
      <div className="browser-main">{current ? <TableView driver={driver} key={current} table={current} tables={tables} onOpenTable={onOpenTable} /> : <Empty />}</div>
    </div>
  );
}

function initialFilter(params:URLSearchParams): Filter | undefined {
  const col = params.get('col');
  return col ? { col, val: params.get('val') ?? '' } : undefined;
}

function BrowseSqlEditor({ table, driver }: { table: string; driver: string }) {
  const t = useI18n();
  const [open, setOpen] = useState(false);
  const [sql, setSql] = useState(() => {
    const quote = ['mysql', 'oceanbase'].includes(driver) ? '`' : '"';
    const parts = driver === 'sqlite' ? [table] : table.split('.');
    const name = parts.map(part => quote + part.split(quote).join(quote + quote) + quote).join('.');
    return `SELECT * FROM ${name}`;
  });
  const [result, setResult] = useState<QueryResult>();
  const [error, setError] = useState<string>();
  const [running, setRunning] = useState(false);

  async function run() {
    setRunning(true);
    setResult(undefined);
    setError(undefined);
    try {
      setResult(await api.rawQuery(sql, 200));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setRunning(false);
    }
  }

  return <details className="browse-sql" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t('SQL 编辑器')}</summary>
    {open && <>
      <CodeEditor language="sql" height="144px" wrap value={sql} readOnly={running} onChange={value => {
        setSql(value);
        setResult(undefined);
        setError(undefined);
      }} />
      <Space wrap>
        <Button type="primary" size="small" loading={running} disabled={!sql.trim()} onClick={run}>{t('执行')}</Button>
        <Text type="secondary">{t('最多 {0} 行', { '0': 200 })}</Text>
        {result?.truncated && <Text type="warning">{t('结果已截断')}</Text>}
      </Space>
      {error && <Alert type="error" showIcon title={error} />}
      {result && <ResultTable columns={result.columns} rows={result.rows} />}
    </>}
  </details>;
}

function TableView({
  table,
  driver,
  tables,
  onOpenTable,
}: {
  table: string;
  driver: string;
  tables: TableInfo[];
  onOpenTable: (table: string, filter?: Filter) => void;
}) {
 const t=useI18n();
 const route=useRoute();
  const info = tables.find((tableInfo) => tableInfo.name === table);
  const [schema, setSchema] = useState<TableSchema>();
  const [page, setPage] = useState<BrowseResult>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const routeQuery=route.params.toString();
  const query=useMemo(()=>{
   const params=new URLSearchParams(routeQuery);
   const limit=Number(params.get('limit'));
   const offset=Number(params.get('offset'));
   return {limit:[20,50,100,200,500].includes(limit)?limit:20,offset:Number.isSafeInteger(offset)&&offset>=0?offset:0,order:params.get('order')||'',desc:params.get('desc')==='1',q:params.get('q')||'',filter:initialFilter(params)};
  },[routeQuery]);
  const setQuery=(update:(current:typeof query)=>typeof query)=>{
   const next=update(query);
   setRouteParams({limit:next.limit===20?undefined:String(next.limit),offset:next.offset?String(next.offset):undefined,order:next.order||undefined,desc:next.desc?'1':undefined,q:next.q||undefined,col:next.filter?.col,val:next.filter?.val},false,true);
  };
  const [view, setView] = useRouteChoice('view','rows',['rows','schema']);

  useEffect(() => {
    let live=true;
    api.describe(table).then(value=>{if(live)setSchema(value)}).catch((e: Error) => {if(live)setError(e.message)});
    return()=>{live=false};
  }, [table]);

  useEffect(() => {
    let live=true;
    setLoading(true);
    api
      .rows(table, { ...query, col: query.filter?.col, val: query.filter?.val })
      .then((p) => {
        if(!live)return;
        setPage(p);
        setError(undefined);
      })
      .catch((e: Error) => {if(live)setError(e.message)})
      .finally(() => {if(live)setLoading(false)});
    return()=>{live=false};
  }, [table, query]);

  const rowKeys = useMemo(() => new WeakMap((page?.rows ?? []).map((row, index) => [row, String(query.offset + index)] as const)), [page, query.offset]);
  const columns: ColumnsType<Row> = (schema?.columns ?? []).filter(c => !page || page.columns.includes(c.name)).map((c) => ({
    key: c.name,
    dataIndex: c.name,
    sorter: true,
    filteredValue: query.filter?.col === c.name ? [query.filter.val] : null,
    filterOnClose: false,
    filterDropdownProps: { destroyOnHidden: true },
    filterDropdown: ({ close }) => (
      <form className="browse-column-filter" onSubmit={event => {
        event.preventDefault();
        const val = String(new FormData(event.currentTarget).get('value') ?? '');
        setQuery(q => ({ ...q, filter: { col: c.name, val }, offset: 0 }));
        close();
      }} onKeyDown={event => { if (event.key !== 'Escape') event.stopPropagation(); }}>
        <label>{t('精确匹配')} · {c.name}
          <Input autoFocus name="value" defaultValue={query.filter?.col === c.name ? query.filter.val : ''} />
        </label>
        <Button type="primary" size="small" htmlType="submit">{t('应用筛选')}</Button>
      </form>
    ),
    sortOrder: query.order === c.name ? (query.desc ? 'descend' : 'ascend') : null,
    title: (
      <Tooltip title={`${c.type}${c.references ? ` → ${c.references}` : ''}`}>
        <div className="col-title">
          <span className="mono">
            {c.primary_key && <Tag color="gold" style={{ marginRight: 4 }}>PK</Tag>}
            {c.name}
          </span>
          <span className="col-comment">{c.display_name?`${c.display_name} · ${c.comment}`:c.comment}</span>
        </div>
      </Tooltip>
    ),
    render: (value: unknown) => {
      if (c.references && (!c.masking || c.masking.type === 'none') && value !== null && value !== undefined) {
        const [refTable, refColumn] = c.references.split('.');
        return (
          <a onClick={() => onOpenTable(refTable, { col: refColumn, val: String(value) })} title={t("查看 {0} = {1}", {"0":(c.references),"1":(value)})}>
            <CellValue column={c.name} value={value} />
          </a>
        );
      }
      return <CellValue column={c.name} value={value} />;
    },
  }));

  return (
    <Card
      size="small"
      title={
        <Space wrap>
          <span className="mono" style={{ fontSize: 16 }}>{table}</span>
          <Text type="secondary">{schema?.display_name?`${schema.display_name} · ${schema.comment}`:schema?.comment}</Text>
          {info && <SchemeTag scheme={info.scheme} />}
        </Space>
      }
      extra={
        <Segmented
          size="small"
          value={view}
          onChange={(v) => setView(v as 'rows' | 'schema')}
          options={[
            { label: t("数据"), value: 'rows' },
            { label: t("结构"), value: 'schema' },
          ]}
        />
      }
    >
      {view === 'rows' ? (
        <>
                <BrowseSqlEditor table={table} driver={driver} />
                <Space wrap style={{ marginBottom: 12, maxWidth: '100%' }} styles={{ item: { maxWidth: '100%' } }}>
                  <Input.Search
                    key={query.q}
                    defaultValue={query.q}
                    placeholder={t("在所有字段中搜索")}
                    allowClear
                    enterButton
                    style={{ width: 300, maxWidth: '100%' }}
                    onSearch={(q) => setQuery((s) => ({ ...s, q, offset: 0 }))}
                  />
                  {query.filter && (
                    <Tag closable color="processing" onClose={() => setQuery((s) => ({ ...s, filter: undefined, offset: 0 }))}>
                      {query.filter.col} = {query.filter.val}
                    </Tag>
                  )}
                  <Text type="secondary">{t("全量行范围，字段按配置脱敏")}</Text>
                </Space>
                {error && <Alert type="error" message={error} showIcon style={{ marginBottom: 12 }} />}
                <Table<Row>
                  size="small"
                  bordered
                  loading={loading}
                  columns={columns}
                  dataSource={page?.rows ?? []}
                  rowKey={row => rowKeys.get(row) ?? ''}
                  scroll={{ x: 'max-content' }}
                  pagination={{
                    current: Math.floor(query.offset / query.limit) + 1,
                    pageSize: query.limit,
                    total: page?.total ?? 0,
                    showSizeChanger: true,
                    pageSizeOptions: [20, 50, 100, 200, 500],
                    showTotal: (total, [from, to]) => t("{0}–{1} / 共 {2} 行", {"0":(from),"1":(to),"2":(total)}),
                  }}
                  onChange={(pagination, _filters, sorter, extra) => {
                    const s = sorter as SorterResult<Row>;
                    const limit = pagination.pageSize ?? query.limit;
                    setQuery((q) => ({
                      ...q,
                      limit,
                      offset: extra.action === 'sort' || limit !== query.limit ? 0 : ((pagination.current ?? 1) - 1) * limit,
                      order: s.order ? String(s.columnKey) : '',
                      desc: s.order === 'descend',
                    }));
                  }}
                />
        </>
      ) : (
        schema && (
          <Space orientation="vertical" style={{ width: '100%' }} size="middle">
            <Table
              size="small"
              bordered
              pagination={false}
              rowKey="name"
              dataSource={schema.columns}
              columns={[
                { title: t("字段"), dataIndex: 'name', render: (v: string) => <span className="mono">{v}</span> },
                { title: t("类型"), dataIndex: 'type', render: (v: string) => <span className="mono">{v}</span> },
                { title: t("主键"), dataIndex: 'primary_key', render: (v: boolean) => (v ? <Tag color="gold">PK</Tag> : null) },
                { title: t("非空"), dataIndex: 'not_null', render: (v: boolean) => (v ? t("是") : '') },
                {
                  title: t("引用"),
                  dataIndex: 'references',
                  render: (v?: string) => (v ? <a onClick={() => onOpenTable(v.split('.')[0])} className="mono">{v}</a> : null),
                },
                { title: t("中文说明"), dataIndex: 'comment' },
              ]}
            />
            <Descriptions size="small" column={1} bordered items={[{ key: 'idx', label: t("索引"), children: schema.indexes.join('、') || '无' }]} />
            <SqlBlock sql={schema.ddl} format={false} />
          </Space>
        )
      )}
    </Card>
  );
}
