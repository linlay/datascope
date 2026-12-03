import { Alert, Input, Select, Table } from 'antd';
import type { ImportColumn, SourceWorkbook } from '../api';
import { useI18n } from '../ui/preferences';

const types = ['TEXT', 'INTEGER', 'REAL', 'BOOLEAN', 'DATE', 'DATETIME'];

export function ImportSchemaEditor({ books, onChange, disabled = false }: {
  books: SourceWorkbook[]; onChange: (books: SourceWorkbook[]) => void; disabled?: boolean;
}) {
  const t = useI18n();
  function update(bookIndex: number, tableIndex: number, columnIndex: number | null, field: string, value: string) {
    onChange(books.map((book, bi) => bi !== bookIndex ? book : { ...book, schema: book.schema?.map((table, ti) => ti !== tableIndex ? table :
      columnIndex === null ? { ...table, name: value } : { ...table, columns: table.columns.map((column, ci) => ci !== columnIndex ? column : { ...column, [field]: value }) }) }));
  }
  return <div>
    <Alert type="info" showIcon title={t('确认导入结构')} style={{ marginBottom: 12 }}
      description={t('英文名称自动规范化，其他名称使用编号兜底。可修改 SQL 表名、列名及类型，原文件名称保持不变。字段默认 TEXT；其他类型会严格校验，空值转为 NULL。')} />
    <p>{t('名称须以小写字母开头，仅含小写字母、数字、下划线，最长 63 字符，且不能重复或使用 SQL 保留字。')}</p>
    {books.map((book, bi) => <section key={bi} style={{ marginBottom: 20 }}>
      <strong>{book.title}</strong>
      {book.schema?.map((table, ti) => <div key={ti} style={{ marginTop: 12 }}>
        <label style={{ display: 'block', marginBottom: 8 }}>
          {t('原表名')}：<code>{table.source}</code> → {t('SQL 表名')}
          <Input aria-label={t('SQL 表名') + ' ' + table.source} value={table.name} disabled={disabled} maxLength={63}
            status={!/^[a-z][a-z0-9_]{0,62}$/.test(table.name) ? 'error' : undefined}
            onChange={e => update(bi, ti, null, 'name', e.target.value)} />
        </label>
        <Table<ImportColumn> size="small" scroll={{ x: 740 }} rowKey={(_, index) => String(index)} dataSource={table.columns}
          pagination={table.columns.length > 20 ? { pageSize: 20, showSizeChanger: false } : false}
          columns={[
            { title: t('原列名'), dataIndex: 'source', width: '22%', render: value => <span style={{ overflowWrap: 'anywhere' }}>{value}</span> },
            { title: t('SQL 列名'), width: '27%', render: (_, column, ci) => {
              // The renderer's index is relative to the current page.
              const index = table.columns.indexOf(column);
              return <Input aria-label={t('SQL 列名') + ' ' + column.source} value={column.name} maxLength={63} disabled={disabled}
                status={!/^[a-z][a-z0-9_]{0,62}$/.test(column.name) ? 'error' : undefined}
                onChange={e => update(bi, ti, index < 0 ? ci : index, 'name', e.target.value)} />;
            } },
            { title: t('字段类型'), width: 140, render: (_, column) => <Select aria-label={t('字段类型') + ' ' + column.source} value={column.type}
              disabled={disabled} style={{ width: '100%', minWidth: 110 }} options={types.map(value => ({ value, label: value }))}
              onChange={value => update(bi, ti, table.columns.indexOf(column), 'type', value)} /> },
            { title: t('字段说明（选填）'), render: (_, column) => <Input.TextArea
              aria-label={t('字段说明（选填）') + ' ' + column.source} value={column.comment ?? ''}
              disabled={disabled} autoSize={{ minRows: 1, maxRows: 4 }}
              onChange={e => update(bi, ti, table.columns.indexOf(column), 'comment', e.target.value)} /> },
          ]} />
      </div>)}
    </section>)}
    <p>{t('INTEGER 为 64 位整数；REAL 为有限小数；BOOLEAN 接受 true、false、1、0；DATE 使用 YYYY-MM-DD；DATETIME 使用 ISO 日期时间。')}</p>
  </div>;
}
