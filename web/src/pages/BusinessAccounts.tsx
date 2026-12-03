import { useEffect, useState } from 'react';
import { Alert, Button, Form, Input, InputNumber, Modal, Select, Space, Typography } from 'antd';
import { OneIDKeyInput } from '../components/OneIDConfiguration';
import { managementCall, type AuthProvider } from '../api';
import { XiaojunButton } from '../components/XiaojunButton';
import { buildConnectorZip } from '../connectorZip';
import { useI18n } from '../ui/preferences';

export type SpaceAccount = { id: number; username: string; name: string; active: boolean; revision: number; service?:boolean };
type Mode = 'NONE' | 'ONEID' | 'OAUTH' | 'TOKEN' | 'ACCOUNT';
type SpacePolicy = AuthProvider & { mode: Mode; service_account_id?: number };
const modes = {NONE:'无需认证', OAUTH:'SSO / MCP OAuth（mcp）', ONEID:'企业 OneID（oneid）', TOKEN:'Token / API Key', ACCOUNT:'空间个人 Token'};
const types = {NONE:'', OAUTH:'ENTERPRISE_OAUTH', ONEID:'ONEID', TOKEN:'STATIC_TOKEN', ACCOUNT:'BUSINESS_ACCOUNT'};
const fields = {issuer:'身份签发方（Issuer）', audience:'接收方（Audience）', authorize_url:'登录授权地址',token_url:'Token 地址',userinfo_url:'用户信息地址',client_id:'应用标识（Client ID）',business_id_claim:'业务员工编号字段',secret_env:'密钥环境变量',header_name:'API Key 请求头（留空使用 Bearer）'};
export interface SpaceAuthSettings {
  space_authentication: SpacePolicy;
}
type Grant = SpaceAccount & { business_user_id: number; permissions: string[] };
type Item = { id: string; name: string };
export function SpaceBusinessAccounts({
  org,
  accounts,
  sources,
  endpoint,
  auth,
  refresh,
}: {
  org: Item;
  accounts: SpaceAccount[];
  sources: Item[];
  endpoint: string;
  auth: SpaceAuthSettings;
  refresh: () => Promise<void>;
}) {
  const t = useI18n();
  const [error,setError] = useState('');
  const [busy,setBusy] = useState(false);
  const [issuedKey,setIssuedKey]=useState('');
  const [draft,setDraft]=useState<SpacePolicy>();
  const active = auth.space_authentication;
  const serviceAccount = accounts.find(account => account.id === active.service_account_id);
  const changeMode=(mode:Mode)=>setDraft(active?.mode===mode ? {...active} : {mode,id:'space-provider',type:types[mode],name:modes[mode],enabled:true});
  async function saveIndependent(){
    if(!draft)return;
    setBusy(true);
    try{
      await managementCall('configure_space_authentication',{organization_id:org.id,space_authentication:draft});
      setIssuedKey(''); await refresh(); setDraft(undefined);setError('');
    }catch(e){setError((e as Error).message)}finally{setBusy(false)}
  }
  const buildPackage = () => buildConnectorZip(org, new URL(endpoint, window.location.origin), {mode: active.mode, header: active.header_name});
  function download() {
    try {
      const { bytes, filename } = buildPackage();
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
      <section className="space-settings-section">
        <h3>{t('认证方式')}</h3>
        <div className="space-settings-controls">
          <Select aria-label={t('空间独立鉴权')} className="space-auth-mode"
            value={draft?.mode ?? active.mode} disabled={busy}
            options={Object.entries(modes).map(([value,label])=>({value:value as Mode,label:t(label)}))}
            onChange={changeMode} />
          {!draft && <Button onClick={()=>setDraft({...active})}>{t('编辑空间鉴权')}</Button>}
        </div>
        {draft && <Form className="space-auth-fields" layout="vertical" disabled={busy}>
          {Object.entries(fields).filter(([key])=>({
            NONE:[], ONEID:['issuer','audience','business_id_claim'], OAUTH:['issuer','authorize_url','token_url','userinfo_url','client_id','business_id_claim'],TOKEN:['header_name'],ACCOUNT:[]
          } as Record<Mode,string[]>)[draft.mode].includes(key)).map(([key,label])=><Form.Item key={key} label={t(label)}><Input aria-label={t(label)} value={String(draft[key as keyof SpacePolicy] ?? '')} onChange={e=>setDraft({...draft,[key]:e.target.value})}/></Form.Item>)}
          {draft.mode==='ONEID' && <OneIDKeyInput jwksUrl={draft.jwks_url} publicKeyPem={draft.public_key_pem} onChange={patch=>setDraft({...draft,...patch})}/>}
          {(draft.mode==='NONE'||draft.mode==='TOKEN') && <Typography.Paragraph>{t('保存后可为此模式的专用服务身份授予数据库权限。')}</Typography.Paragraph>}
          <Space><Button type="primary" loading={busy} onClick={()=>void saveIndependent()}>{t('保存空间鉴权')}</Button><Button onClick={()=>setDraft(undefined)}>{t('取消')}</Button></Space>
        </Form>}
      {active?.mode==='TOKEN' && !active.secret_env && !draft && <Space wrap>
        {(['rotate_space_api_key','revoke_space_api_key'] as const).map(op=><Button key={op} onClick={()=>Modal.confirm({title:t(op==='rotate_space_api_key'?'生成或重置 API Key':'撤销 API Key'),content:t('旧 API Key 将立即失效，请同步更新连接器。'),onOk:async()=>{
          setIssuedKey('');
          try{const r=await managementCall<{api_key:string}>(op,{organization_id:org.id});setIssuedKey(r.api_key);setError('')}catch(e){setError((e as Error).message)}
        }})}>{t(op==='rotate_space_api_key'?'生成或重置 API Key':'撤销 API Key')}</Button>)}
      </Space>}
      <Modal open={!!issuedKey} title={t('API Key 已生成')} onCancel={()=>setIssuedKey('')} onOk={()=>setIssuedKey('')}><Input.Password readOnly value={issuedKey}/><Button onClick={()=>void navigator.clipboard.writeText(issuedKey).catch(()=>setError(t('复制失败，请手动复制')))}>{t('复制 API Key')}</Button></Modal>
      {!draft && (active.mode==='ONEID' || active.mode==='OAUTH') && <Typography.Text type="secondary">{t('空间按平台用户的数据库权限开放已开启 MCP 的本空间数据源。')}</Typography.Text>}
      </section>
      {!draft && <section className="space-settings-section">
        <h3>{t('连接器地址')}</h3>
        <div className="space-settings-controls">
          <Typography.Text className="space-endpoint" copyable>{endpoint}</Typography.Text>
          <XiaojunButton buildPackage={buildPackage} />
          <Button onClick={download}>{t('下载连接器 ZIP')}</Button>
        </div>
      </section>}
      {!draft && (active.mode==='NONE' || active.mode==='TOKEN') && serviceAccount &&
        <section className="space-settings-section">
          <h3>{t('服务身份授权')}</h3>
          <ServiceGrants key={serviceAccount.id} org={org} sources={sources} service={serviceAccount}/>
        </section>}
      {error && <Alert type="error" title={error} />}
    </>
  );
}

function ServiceGrants({org,sources,service}:{org:Item;sources:Item[];service:SpaceAccount}) {
  const t=useI18n();
  const [source, setSource] = useState<string>();
  const [grants, setGrants] = useState<Grant[]>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [permissions, setPermissions] = useState<string[]>([]);
  const [subject, setSubject] = useState<number | null>(null);
  const [generation, setGeneration] = useState(0);
  const selected = service.username;
  const grant = grants?.find((a) => a.username === selected);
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
  }, [grant, selected, source]);
  async function saveGrant() {
    setBusy(true);
    try {
      await managementCall('save_space_source_grant', {
        organization_id: org.id,
        database_id: source,
        account: { database_id: source, username:selected, business_user_id: subject ?? 0, permissions },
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
  return <Space orientation="vertical" style={{width:'100%'}}>
      <Typography.Text>{service.name}</Typography.Text>
          <Select style={{width:"100%"}}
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
              <Select style={{width:"100%"}}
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
      {error && <Alert type="error" title={error}/>}
    </Space>;
}
