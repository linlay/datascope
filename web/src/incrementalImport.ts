// One bounded batch per run. A unique target key makes replay after a lost checkpoint safe.
export function incrementalScript(source:string,driver:string) {
 const limit=['oracle','dameng'].includes(driver)?' FETCH FIRST 500 ROWS ONLY':' LIMIT 500';
 return `function main(params, context) {
  const source = sources.get(${JSON.stringify(source)});
  const target = db.target();
  function identifier(value) {
    if (typeof value !== "string" || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(value)) throw Error("Invalid SQL identifier");
    return value;
  }
  const from = identifier(params.source_table), to = identifier(params.target_table);
  const key = identifier(params.unique_key), cursor = identifier(params.cursor);
  const fields = params.columns.map(identifier);
  if (!fields.includes(key) || !fields.includes(cursor) || key === cursor || new Set(fields).size !== fields.length) throw Error("Check columns, unique_key and cursor");
  const spec = JSON.stringify([${JSON.stringify(source)}, from, to, key, cursor, fields]);
  const start = context.checkpoint;
  if (Object.keys(start).length && (start.spec !== spec || start.cursor == null || start.key == null)) throw Error("Checkpoint belongs to another mapping");
  const where = start.spec ? " WHERE (" + cursor + " > ? OR (" + cursor + " = ? AND " + key + " > ?))" : "";
  const rows = source.query("SELECT " + fields.join(",") + " FROM " + from + where + " ORDER BY " + cursor + "," + key + "${limit}", start.spec ? [start.cursor,start.cursor,start.key] : []);
  const updates = fields.filter(col => col !== key);
  for (const row of rows) {
    const value = col => {
      const name = Object.keys(row).find(k => k.toLowerCase() === col.toLowerCase());
      if (name === undefined) throw Error("Missing column " + col);
      return row[name];
    };
    if (value(key) == null || value(cursor) == null) throw Error("Null key or cursor");
    const exists = target.query("SELECT " + key + " FROM " + to + " WHERE " + key + " = ?", [value(key)]);
    if (exists.length > 1) throw Error("Duplicate target key");
    if (exists.length) target.update("UPDATE " + to + " SET " + updates.map(col => col + " = ?").join(",") + " WHERE " + key + " = ?", updates.map(value).concat([value(key)]));
    else target.update("INSERT INTO " + to + " (" + fields.join(",") + ") VALUES (" + fields.map(() => "?").join(",") + ")", fields.map(value));
    context.saveCheckpoint({spec, cursor:value(cursor), key:value(key)});
  }
}`;
}
