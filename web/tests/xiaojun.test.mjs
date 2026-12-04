import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { buildConnectorZip } from '../src/connectorZip.ts';
import { prepareChat, packageDigest, compareRelease } from '../src/xiaojun.ts';
import { unzipSync, zipSync, strToU8 } from 'fflate';

const pkg = buildConnectorZip({id:'a',name:'A'},new URL('https://space.example/mcp/spaces/a'),{mode:'NONE'});
pkg.files['skills/SKILL.md'] = strToU8('---\nname: example\ndescription: test\n---\n');
pkg.bytes = zipSync(pkg.files);
const expected = createHash('sha256');
for (const [path, bytes] of Object.entries(unzipSync(pkg.bytes))) {
  expected.update(path + '\0').update(createHash('sha256').update(bytes).digest());
}
const digest = expected.digest('hex');
const ready = {installationState:'installed', installation:{version:pkg.version,digest}, activeOperations:[], enabled:true,authState:'not_required', authSessions:[], capabilities:{enable:{supported:true}}};
const chatURL = 'https://example.test/chat';
const detail = 'connectors/' + pkg.id;
const run = (t, steps, ask = () => assert.fail('unexpected auth'), archive = pkg) => {
  t.mock.method(globalThis,'fetch',async (path, options) => {
    const [method,route,data,status=200] = steps.shift() || [];
    assert.equal(path,route);
    assert.equal(options.method,method);
    if (path.endsWith('/member-credentials')) assert.deepEqual(JSON.parse(options.body),{organization_id:'a'});
    if (path === 'connector-packages') {
      const file = options.body.get('file');
      assert.deepEqual(new Uint8Array(await file.arrayBuffer()),pkg.bytes);
    }
    return Response.json(route === 'config' ? data : {code:status>=400?-1:0, msg:status>=400?data:'', data}, {status});
  });
  return prepareChat('',()=>archive,new AbortController().signal,ask,()=>{});
};
const config = ['GET','config',{chatURL}];
test('ready and newer packages open chat without uploads', async t => {
  assert.equal(packageDigest(pkg.files),digest);
  assert.equal(compareRelease('1.10.0','1.2.0'),1);
  assert.equal(compareRelease('1.0.0-beta.2','1.0.0'),-1);
  for (const installation of [ready.installation,{version:'2.0.0',digest:'other'}]) {
    const steps = [config,['GET',detail,{...ready,installation}]];
    assert.equal(await run(t,steps),chatURL);
    assert.equal(steps.length,0);
    t.mock.restoreAll();
  }
});
test('missing, outdated and changed packages upload all bytes, wait and enable',async t => {
  for (const first of [['GET',detail,'NOT_FOUND: missing',404],
    ['GET',detail,{...ready,installation:{version:'0.9.0',digest}}],
    ['GET',detail,{...ready,installation:{version:pkg.version,digest:'old'}}]]) {
    const op = {kind:'install',operationId:'op_1',state:'running'};
    const steps = [config, first, ['POST','connector-packages',{packageId:'p',manifest:{id:pkg.id},digest},201],
      ['PUT',detail+'/installation',op,202],['GET','connector-operations/op_1',{...op,state:'succeeded'}],
      ['GET',detail,{...ready,enabled:false}],['PATCH',detail,ready]];
    assert.equal(await run(t,steps), chatURL);
    assert.equal(steps.length,0);
    t.mock.restoreAll();
  }
});
test('an existing failed operation never opens chat or installs another package', async t => {
  const op={operationId:'op_2',kind:'update',state:'running'};
  const steps=[config,['GET',detail,{...ready,activeOperations:[op]}],
    ['GET','connector-operations/op_2',{...op,state:'failed',error:{message:'failure'}}]];
  await assert.rejects(run(t,steps),/failure/);
  assert.equal(steps.length,0);
});

test('resumes token authorization before enabling an installed package', async t => {
  const session = {authSessionId:'auth_a',state:'waiting_user',nextAction:{type:'form',schema:{fields:[{key:'API_KEY',required:true,label:'API Key'}]}}};
  const steps = [config,['GET',detail,{...ready,enabled:false,authState:'unconfigured',authSessions:[session]}],
    ['POST','connector-auth-sessions/auth_a/credentials',{...session,state:'succeeded'}],
    ['GET',detail,{...ready,enabled:false,authState:'verified'}],['PATCH',detail,{...ready,authState:'verified'}]];
  const ask = async action => {
    assert.equal(action.schema.fields[0].key,'API_KEY');
    return {API_KEY:'test-value'};
  };
  assert.equal(await run(t,steps,ask),chatURL);
  assert.equal(steps.length,0);
});

test('member credential form is completed by the server without prompting', async t => {
  const session={authSessionId:'auth_m',state:'waiting_user',nextAction:{type:'form',schema:{fields:[{key:'BUSINESS_TOKEN'}]}}};
  const steps=[config,['GET',detail,{...ready,authState:'unconfigured',authSessions:[session]}],
    ['POST','connector-auth-sessions/auth_m/member-credentials',{state:'succeeded'}],['GET',detail,ready]];
  assert.equal(await run(t,steps,undefined,{...pkg,memberSpace:'a'}),chatURL);
  assert.equal(steps.length,0);
});

test('enterprise OAuth member refreshes from the signed-in session even when already configured',async t=>{
  const pending={authSessionId:'oidc',state:'waiting_user',nextAction:{type:'form',schema:{fields:[{key:'BUSINESS_TOKEN'}]}}};
  const steps=[config,['GET',detail,{...ready,authState:'verified',authSessions:[{...pending,state:'succeeded'}]}],
    ['POST',detail+'/auth-sessions',pending],['POST','connector-auth-sessions/oidc/member-credentials',{state:'succeeded'}],['GET',detail,ready]];
  assert.equal(await run(t,steps,undefined,{...pkg,memberSpace:'a',refreshMemberAuth:true}),chatURL);
  assert.equal(steps.length,0);
});
