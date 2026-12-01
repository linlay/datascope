import { strToU8, zipSync } from 'fflate';
function connectorId(origin: string, spaceId: string) {
  let hash = 2166136261;
  for (const byte of strToU8(origin + '/' + spaceId)) hash = Math.imul(hash ^ byte, 16777619);
  return `datascope-${spaceId.toLowerCase().slice(0, 45)}-${(hash >>> 0).toString(16).padStart(8, '0')}`;
}

export interface ConnectorOption {
  source: string;
  profile: string;
  mode: 'NONE' | 'OAUTH' | 'ONEID' | 'TOKEN' | 'ACCOUNT';
  provider: string;
  header?: string;
  published: boolean;
}

export function buildConnectorZip(space: { id: string; name: string }, endpoint: URL, option?: ConnectorOption) {
  const local = ['localhost', '127.0.0.1', '[::1]'].includes(endpoint.hostname);
  if (endpoint.protocol !== 'https:' && !(local && endpoint.protocol === 'http:')) {
    throw new Error('连接器需要 HTTPS 地址，本机测试可使用回环 HTTP 地址');
  }
  if (endpoint.username || endpoint.password || endpoint.search || endpoint.hash)
    throw new Error('MCP 地址不能包含凭据、查询参数或片段');
  const id = connectorId(option ? endpoint.href : endpoint.origin, space.id);
  const version = '1.0.0';
  const files: Record<string, Uint8Array> = {};
  const addJSON = (name: string, value: unknown) => {
    files[name] = strToU8(JSON.stringify(value, null, 2) + '\n');
  };
  const modes = { NONE: 'none', OAUTH: 'mcp', ONEID: 'oneid', TOKEN: 'token', ACCOUNT: 'token' } as const;
  const authMode = option ? modes[option.mode] : 'token';
  addJSON('connector.json', { id, name: option ? space.name + ' · ' + (option.provider || option.mode) : space.name, type: 'mcp', authMode, version });
  const headers: Record<string, string> = Object.create(null);
  if (authMode === 'oneid') headers.Authorization = 'Bearer ${ONEID_TOKEN}';
  if (authMode === 'token') {
    const apiKey = option?.mode === 'TOKEN';
    const key = apiKey ? 'API_KEY' : 'BUSINESS_TOKEN';
    const placeholder = '${' + key + '}';
    if (apiKey && option.header) headers[option.header] = placeholder;
    else headers.Authorization = 'Bearer ' + placeholder;
    addJSON('token-schema.json', {
      title: space.name,
      fields: [{ key, label: apiKey ? 'API Key' : option ? '业务 Token' : '空间业务 Token', required: true, type: 'password' }],
    });
  }
  addJSON('mcp.json', { mcpServers: { main: { type: 'streamableHttp', url: endpoint.href, ...(Object.keys(headers).length && { headers }) } } });
  return { filename: `${id}-${version}.zip`, bytes: zipSync(files, { level: 0, mtime: new Date(2000, 0, 1) }) };
}
