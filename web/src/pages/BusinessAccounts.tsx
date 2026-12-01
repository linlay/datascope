import { useEffect, useState } from 'react';
import { Alert, Button, Divider, Form, Input, InputNumber, Modal, Radio, Select, Space, Switch, Typography } from 'antd';
import { useAuth } from '../Auth';
import { OneIDKeyInput } from '../components/OneIDConfiguration';
import { managementCall, type AuthProvider } from '../api';
import { buildConnectorZip, type ConnectorOption } from '../connectorZip';
import { useI18n } from '../ui/preferences';

export type SpaceAccount = { id: number; username: string; name: string; active: boolean; revision: number; service?:boolean };
type Mode = 'NONE' | 'ONEID' | 'OAUTH' | 'TOKEN' | 'ACCOUNT';
type SpacePolicy = AuthProvider & { mode: Mode; service_account_id?: number };
const modes = {NONE:'无需认证', OAUTH:'SSO / MCP OAuth（mcp）', ONEID:'企业 OneID（oneid）', TOKEN:'Token / API Key', ACCOUNT:'空间个人 Token'};
const types = {NONE:'', OAUTH:'ENTERPRISE_OAUTH', ONEID:'ONEID', TOKEN:'STATIC_TOKEN', ACCOUNT:'BUSINESS_ACCOUNT'};
const fields = {issuer:'身份签发方（Issuer）', audience:'接收方（Audience）', authorize_url:'登录授权地址',token_url:'Token 地址',userinfo_url:'用户信息地址',client_id:'应用标识（Client ID）',business_id_claim:'业务员工编号字段',secret_env:'密钥环境变量',header_name:'API Key 请求头（留空使用 Bearer）'};
export interface SpaceAuthSettings {
  space_authentication?: SpacePolicy | null;
  space_oneid?: { name: string; issuer: string; audience: string } | null;
  oneid_choices: { key: string; name: string; profile: string }[];
}
type Grant = SpaceAccount & { business_user_id: number; permissions: string[] };
type Item = { id: string; name: string };
export function SpaceBusinessAccounts({
  org,
  accounts,
  sources,
  endpoint,
  options,
  auth,
  refresh,
}: {
  org: Item;
  accounts: SpaceAccount[];
  sources: Item[];
  endpoint: string;
  options: ConnectorOption[];
  auth: SpaceAuthSettings;
  refresh: () => Promise<void>;
}) {
  const t = useI18n();
  const [username, setUsername] = useState<string>();
  const [source, setSource] = useState<string>();
  const [grants, setGrants] = useState<Grant[]>();
  const [editing, setEditing] = useState<SpaceAccount | null>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [permissions, setPermissions] = useState<string[]>([]);
  const [subject, setSubject] = useState<number | null>(null);
  const [generation, setGeneration] = useState(0);
  const [form] = Form.useForm();
  const account = accounts.find((a) => a.username === username);
  const grant = grants?.find((a) => a.username === username);
  useEffect(() => {
    let live = true;
    setGrants(undefined);
    if (source)
      managementCall<Grant[]>('list_space_source_grants', { organization_id: org.id, database_id: source })
        .then((rows) => {
          if (live) setGrants(rows);
        })
        .catch((e) => {
          if (live) setError(e.message);
        });
    return () => {
      live = false;
    };
  }, [org.id, source, generation]);
  useEffect(() => {
    setPermissions(grant?.permissions ?? []);
    setSubject(grant?.business_user_id || null);
  }, [grant, username, source]);
  const edit = (current?: SpaceAccount) => {
    form.resetFields();
    form.setFieldsValue(current ?? { active: true, revision: 0 });
    setError('');
    setEditing(current ?? null);
  };
  async function saveAccount() {
    try {
      const { password, ...values } = await form.validateFields();
      setBusy(true);
      await managementCall('save_space_account', {
        organization_id: org.id,
        account: values,
        password: password || '',
        revision: values.revision,
      });
      await refresh();
      setGeneration((n) => n + 1);
      setUsername(values.username);
      setEditing(undefined);
      setError('');
    } catch (e) {
      if (e instanceof Error) setError(e.message);
    } finally {
      setBusy(false);
    }
  }
  async function saveGrant() {
    setBusy(true);
    try {
      await managementCall('save_space_source_grant', {
        organization_id: org.id,
        database_id: source,
        account: { database_id: source, username, business_user_id: subject ?? 0, permissions },
        revision: grant?.revision ?? 0,
      });
      setGeneration((n) => n + 1);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const [connectorSource, setConnectorSource] = useState('');
  const [authChoice, setAuthChoice] = useState<string>();
  const {user}=useAuth();
  const [issuedKey,setIssuedKey]=useState('');
  const [draft,setDraft]=useState<SpacePolicy>();
  const active = auth.space_authentication;
  const changeMode=(mode:Mode)=>setDraft(active?.mode===mode ? {...active} : {mode,id:'space-provider',type:types[mode],name:modes[mode],enabled:true});
  async function saveIndependent(){
    if(!draft)return;
    setBusy(true);
    try{
      await managementCall('configure_space_authentication',{organization_id:org.id,space_authentication:draft});
      setIssuedKey(''); await refresh(); setDraft(undefined);setAuthChoice(undefined);setConnectorSource('');setError('');
    }catch(e){setError((e as Error).message)}finally{setBusy(false)}
  }
  const currentChoice = active ? 'current' : 'fallback';
  const picked = authChoice ?? currentChoice;
  async function saveSpaceAuth() {
    const template = auth.oneid_choices?.find(item => item.key === picked);
    if (picked !== 'fallback' && !template) return;
    setBusy(true);
    try {
      await managementCall('configure_space_oneid', { organization_id: org.id, enabled: !!template, source: template?.key, id: template?.profile });
      await refresh();
      setAuthChoice(undefined);
      setConnectorSource('');
      setError('');
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  useEffect(()=>{
    if(active?.service_account_id) setUsername(accounts.find(a=>a.id===active.service_account_id)?.username);
  },[active?.service_account_id,accounts]);
  const selected = options.find(o => o.source === connectorSource);
  const downloadable = !draft && picked === currentChoice && (!!active || connectorSource === '' || selected?.published === true);
  const connectorEndpoint = !active && selected ? endpoint + '/auth/' + selected.profile : endpoint;
  const modeLabels = { NONE: '无需认证', ONEID: '企业 OneID（oneid）', TOKEN: 'Token / API Key', OAUTH: 'SSO / MCP OAuth（mcp）', ACCOUNT: 'Token · 账号密码' };
  const loginParams = new URLSearchParams({ space: org.id });
  if (selected?.mode === 'ACCOUNT') loginParams.set('database', selected.source);
  async function publish(enabled: boolean) {
    if (!selected) return;
    setBusy(true);
    try {
      await managementCall('publish_space_auth', { organization_id: org.id, database_id: selected.source, id: selected.profile, enabled });
      await refresh();
      setError('');
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  function download() {
    try {
      const { bytes, filename } = buildConnectorZip(org, new URL(connectorEndpoint, window.location.origin), active ? {source: org.id, profile: 'space', mode: active.mode, header:active.header_name, provider: active.name, published: true} : selected);
      const url = URL.createObjectURL(new Blob([bytes], { type: 'application/zip' }));
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      setError((e as Error).message);
    }
  }
  return (
    <>
      <Divider>{t('空间 MCP 连接器')}</Divider>
      {user.system_admin && <Space orientation="vertical" style={{width:'100%'}}>
        <Radio.Group aria-label={t('空间独立鉴权')} value={draft?.mode ?? active?.mode} disabled={busy} options={Object.entries(modes).map(([value,label])=>({value,label:t(label)}))} onChange={e=>changeMode(e.target.value)} />
        {active && !draft && <Button onClick={()=>setDraft({...active})}>{t('编辑空间鉴权')}</Button>}
        {draft && <Form layout="vertical" disabled={busy}>
          {Object.entries(fields).filter(([key])=>({
            NONE:[], ONEID:['issuer','audience','business_id_claim'], OAUTH:['issuer','authorize_url','token_url','userinfo_url','client_id','business_id_claim'],TOKEN:['header_name'],ACCOUNT:[]
          } as Record<Mode,string[]>)[draft.mode].includes(key)).map(([key,label])=><Form.Item key={key} label={t(label)}><Input aria-label={t(label)} value={String(draft[key as keyof SpacePolicy] ?? '')} onChange={e=>setDraft({...draft,[key]:e.target.value})}/></Form.Item>)}
          {draft.mode==='ONEID' && <OneIDKeyInput jwksUrl={draft.jwks_url} publicKeyPem={draft.public_key_pem} onChange={patch=>setDraft({...draft,...patch})}/>}
          {(draft.mode==='NONE'||draft.mode==='TOKEN') && <Typography.Paragraph>{t('保存后可为此模式的专用服务身份授予数据库权限。')}</Typography.Paragraph>}
          <Space><Button type="primary" loading={busy} onClick={()=>void saveIndependent()}>{t('保存空间鉴权')}</Button><Button onClick={()=>setDraft(undefined)}>{t('取消')}</Button></Space>
        </Form>}
      </Space>}
      {active?.mode==='TOKEN' && !active.secret_env && !draft && user.system_admin && <Space>
        {(['rotate_space_api_key','revoke_space_api_key'] as const).map(op=><Button key={op} onClick={()=>Modal.confirm({title:t(op==='rotate_space_api_key'?'生成或重置 API Key':'撤销 API Key'),content:t('旧 API Key 将立即失效，请同步更新连接器。'),onOk:async()=>{
          setIssuedKey('');
          try{const r=await managementCall<{api_key:string}>(op,{organization_id:org.id});setIssuedKey(r.api_key);setError('')}catch(e){setError((e as Error).message)}
        }})}>{t(op==='rotate_space_api_key'?'生成或重置 API Key':'撤销 API Key')}</Button>)}
      </Space>}
      <Modal open={!!issuedKey} title={t('API Key 已生成')} onCancel={()=>setIssuedKey('')} onOk={()=>setIssuedKey('')}><Input.Password readOnly value={issuedKey}/><Button onClick={()=>void navigator.clipboard.writeText(issuedKey).catch(()=>setError(t('复制失败，请手动复制')))}>{t('复制 API Key')}</Button></Modal>
      {!draft && <details><summary>{t('兼容配置与 OneID 模板')}</summary>
      <Select aria-label={t('空间鉴权')} value={picked} onChange={setAuthChoice} style={{width:'100%'}}
        options={[
          { value:'fallback', label:t('沿用数据源鉴权') },
          ...(active ? [{value:'current',label:t('空间独立鉴权') + ' · ' + t(modes[active.mode])}] : []),
          ...(auth.oneid_choices ?? []).map(item => ({value:item.key,label:t(item.key.startsWith('global/') ? '复制全局 OneID 配置' : '复制数据源 OneID 配置') + ' · ' + item.name})),
        ]} />
      <Button loading={busy} disabled={picked === currentChoice} onClick={() => void saveSpaceAuth()}>{t('保存空间鉴权')}</Button>
      </details>}
      {(active?.mode==='ONEID' || active?.mode==='OAUTH') && <Typography.Text>{t('空间按平台用户的数据库权限开放已开启 MCP 的本空间数据源。')}</Typography.Text>}
      {!active && picked === currentChoice && <Select aria-label={t('认证方式')} value={connectorSource} onChange={setConnectorSource} style={{ width: '100%' }}
        options={[{ value: '', label: t('空间个人 Token') }, ...options.map(o => ({
          value: o.source, label: t(modeLabels[o.mode]) + ' · ' + (sources.find(s => s.id === o.source)?.name || o.source),
        }))]} />}
      {!active && picked === currentChoice && selected && <Space><Switch aria-label={t('通过空间开放此数据源')} checked={selected.published} loading={busy} onChange={v => void publish(v)} />{t('通过空间开放此数据源')}</Space>}
      {downloadable && <Typography.Text copyable>{connectorEndpoint}</Typography.Text>}
      <Space wrap>
        <Button disabled={!downloadable} onClick={download}>{t('下载连接器 ZIP')}</Button>
        {(downloadable && !active && selected?.mode==='ACCOUNT') && <Button href={'#/business-login?' + loginParams} target="_blank" rel="noreferrer">
          {t('登录并获取个人 Token')}
        </Button>}
      </Space>
      {(!active || active.mode==='ACCOUNT' || active.mode==='NONE' || active.mode==='TOKEN' || draft?.mode==='NONE' || draft?.mode==='TOKEN') && <>
      <Divider>{t('空间业务账号')}</Divider>
      <Select
        placeholder={t('选择业务账号')}
        value={username}
        onChange={setUsername}
        options={accounts.map((a) => ({
          value: a.username,
          label: a.name + ' (' + a.username + ')' + (a.active ? '' : ' · ' + t('已禁用')),
        }))}
      />
      <Space>
        <Button onClick={() => edit()}>{t('创建业务账号')}</Button>
        <Button disabled={!account || account.service} onClick={() => edit(account)}>
          {t('编辑 / 重置密码')}
        </Button>
      </Space>
      {account && (
        <>
          <Select
            placeholder={t('选择数据源')}
            value={source}
            onChange={(id) => {
              setGrants(undefined);
              setSource(id);
            }}
            options={sources.map((s) => ({ value: s.id, label: s.name }))}
          />
          {grants && (
            <>
              <Select
                mode="multiple"
                aria-label={t('业务能力')}
                placeholder={t('业务能力')}
                value={permissions}
                onChange={setPermissions}
                options={[
                  { value: 'query', label: t('权限查询') },
                  { value: 'knowledge.read', label: t('读取知识') },
                  { value: 'raw_query', label: t('全量只读查询（绕过行权限）') },
                  { value: 'action', label: t('执行业务操作') },
                ]}
              />
              <InputNumber
                min={1}
                precision={0}
                aria-label={t('业务身份')}
                placeholder={t('行权限身份编号（可选）')}
                value={subject}
                onChange={setSubject}
                style={{ width: '100%' }}
              />
              <Button loading={busy} disabled={!grant && !permissions.length} onClick={saveGrant}>
                {t('保存数据源授权')}
              </Button>
            </>
          )}
        </>
      )}
      </>}
      {error && <Alert type="error" title={error} />}
      <Modal
        open={editing !== undefined}
        title={t('空间业务账号')}
        onCancel={() => setEditing(undefined)}
        onOk={saveAccount}
        confirmLoading={busy}
      >
        <Form form={form} layout="vertical">
          <Form.Item name="revision" hidden>
            <InputNumber />
          </Form.Item>
          <Form.Item name="username" label={t('工号 / 账号')} rules={[{ required: true }]}>
            <Input disabled={!!editing} />
          </Form.Item>
          <Form.Item name="name" label={t('姓名')} rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="password" label={t('密码')} rules={[{ required: !editing, min: 6 }]}>
            <Input.Password autoComplete="new-password" />
          </Form.Item>
          <Form.Item name="active" valuePropName="checked" label={t('启用账号')}>
            <Switch />
          </Form.Item>
        </Form>
        {error && <Alert type="error" title={error} />}
      </Modal>
    </>
  );
}
