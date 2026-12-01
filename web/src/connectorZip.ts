import { strToU8, zipSync } from 'fflate';
function connectorId(origin: string, spaceId: string) {
  let hash = 2166136261;
  for (const byte of strToU8(origin + '/' + spaceId)) hash = Math.imul(hash ^ byte, 16777619);
  return `datascope-${spaceId.toLowerCase().slice(0, 45)}-${(hash >>> 0).toString(16).padStart(8, '0')}`;
}

export function buildConnectorZip(space: { id: string; name: string }, endpoint: URL) {
  const local = ['localhost', '127.0.0.1', '[::1]'].includes(endpoint.hostname);
  if (endpoint.protocol !== 'https:' && !(local && endpoint.protocol === 'http:')) {
    throw new Error('连接器需要 HTTPS 地址，本机测试可使用回环 HTTP 地址');
  }
  if (endpoint.username || endpoint.password || endpoint.search || endpoint.hash)
    throw new Error('MCP 地址不能包含凭据、查询参数或片段');
  const id = connectorId(endpoint.origin, space.id);
  const version = '1.0.0';
  const files: Record<string, Uint8Array> = {};
  const addJSON = (name: string, value: unknown) => {
    files[name] = strToU8(JSON.stringify(value, null, 2) + '\n');
  };
  addJSON('connector.json', { id, name: space.name, type: 'mcp', authMode: 'token', version });
  const headers = { Authorization: 'Bearer ${BUSINESS_TOKEN}' };
  addJSON('token-schema.json', {
    title: space.name,
    fields: [{ key: 'BUSINESS_TOKEN', label: '空间业务 Token', required: true, type: 'password' }],
  });
  addJSON('mcp.json', { mcpServers: { main: { type: 'streamableHttp', url: endpoint.href, headers } } });
  return { filename: `${id}-${version}.zip`, bytes: zipSync(files, { level: 0, mtime: new Date(2000, 0, 1) }) };
}
