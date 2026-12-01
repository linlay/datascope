import assert from 'node:assert/strict';
import { test } from 'node:test';
import { strFromU8, unzipSync } from 'fflate';
import { buildConnectorZip } from '../src/connectorZip.ts';

const space = { id: 'personal-42', name: '我的空间' };
const endpoint = new URL('https://mcp.example.com/mcp/spaces/personal-42');
test('space connector retains its identity across renames and prompts for a personal token', () => {
  const archive = unzipSync(buildConnectorZip(space, endpoint).bytes);
  const read = (key) => JSON.parse(strFromU8(archive[key]));
  const manifest = read('connector.json');
  assert.equal(manifest.authMode, 'token');
  assert.equal(manifest.name, space.name);
  assert.match(manifest.id, /^[a-z0-9][a-z0-9._-]{0,63}$/);
  assert.equal(
    buildConnectorZip(space, endpoint).filename,
    buildConnectorZip({ ...space, name: 'renamed' }, endpoint).filename,
  );
  const server = read('mcp.json').mcpServers.main;
  assert.equal(server.url, endpoint.href);
  const [field] = read('token-schema.json').fields;
  assert.equal(field.type, 'password');
  assert.equal(field.required, true);
  assert.equal(field.defaultValue, undefined);
  assert.equal(server.headers.Authorization, 'Bearer ${' + field.key + '}');
});
test('remote endpoints require HTTPS and cannot carry credentials', () => {
  assert.throws(() => buildConnectorZip(space, new URL('http://remote.test/mcp')), /HTTPS/);
  assert.throws(() => buildConnectorZip(space, new URL('https://remote.test/mcp?token=secret')), /查询参数/);
});

test('space profiles produce distinct connector manifests and credential contracts', () => {
  const filesFor = (mode, header) => {
    const url = new URL(endpoint.href + '/auth/' + mode);
    const files = unzipSync(buildConnectorZip(space, url, { mode, header }).bytes);
    const json = name => files[name] && JSON.parse(strFromU8(files[name]));
    const server = json('mcp.json').mcpServers.main;
    assert.equal(server.url, url.href);
    return { manifest: json('connector.json'), schema: json('token-schema.json'), headers: server.headers };
  };
  const ids = new Set();
  for (const [mode, expected] of Object.entries({ OAUTH: 'mcp', ONEID: 'oneid', NONE: 'none', ACCOUNT: 'token', TOKEN: 'token' })) {
    const { manifest, schema, headers } = filesFor(mode, 'X-API-Key');
    ids.add(manifest.id);
    assert.equal(manifest.authMode, expected);
    assert.equal(Boolean(schema), expected === 'token');
    if (mode === 'TOKEN') assert.deepEqual(headers, { 'X-API-Key': '${API_KEY}' });
    if (mode === 'ACCOUNT') assert.deepEqual(headers, { Authorization: 'Bearer ${BUSINESS_TOKEN}' });
    if (mode === 'ONEID') assert.deepEqual(headers, { Authorization: 'Bearer ${ONEID_TOKEN}' });
    if (mode === 'OAUTH' || mode === 'NONE') assert.equal(headers, undefined);
  }
  assert.equal(ids.size, 5);
});
