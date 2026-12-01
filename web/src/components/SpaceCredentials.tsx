import { useEffect, useState } from 'react';
import { Alert, Button, Input, Modal, Popconfirm, Select, Space, Table, Typography } from 'antd';
import { managementCall } from '../api';
import { useI18n } from '../ui/preferences';

interface Credential {id:string; name:string; username:string; created:number; expires:number; legacy:boolean}
type Listing={items:Credential[];can_issue:boolean};

export function SpaceCredentials({org}:{org:string}) {
 const t=useI18n();
 const [open,setOpen]=useState(false);
 const [list,setList]=useState<Listing>();
 const [name,setName]=useState('');
 const [seconds,setSeconds]=useState(3600);
 const [secret,setSecret]=useState('');
 const [error,setError]=useState('');
 const [busy,setBusy]=useState(false);
 const load=()=>managementCall<Listing>('list_space_credentials',{organization_id:org});
 useEffect(()=>{let live=true;if(open)load().then(data=>{if(live)setList(data)}).catch(e=>{if(live)setError(e.message)});return()=>{live=false}},[org,open]);
 const close=()=>{setOpen(false);setSecret('');setName('');setError('');setList(undefined)};
 async function issue(){setBusy(true);setError('');try{
  const out=await managementCall<{access_token:string}>('issue_personal_token',{organization_id:org,name,expires_in:seconds});
  setSecret(out.access_token);setName('');setList(await load())
 }catch(e){setError((e as Error).message)}finally{setBusy(false)}}
 async function revoke(id:string){setBusy(true);setError('');try{
  await managementCall('revoke_space_credential',{organization_id:org,id});setSecret('');setList(await load())
 }catch(e){setError((e as Error).message)}finally{setBusy(false)}}
 return <><Button onClick={()=>setOpen(true)}>{t('管理个人 Token')}</Button>
 <Modal open={open} title={t('空间个人 Token')} width={800} closable={!busy} maskClosable={!busy} keyboard={!busy} onCancel={close} footer={<Button disabled={busy} onClick={close}>{t('关闭')}</Button>}>
 <Space orientation="vertical" style={{width:'100%'}}>
 {error&&<Alert type="error" title={error}/>}
 {list?.can_issue&&<Space wrap><Input value={name} placeholder={t('凭据名称')} onChange={e=>setName(e.target.value)}/><Select value={seconds} onChange={setSeconds} options={[{value:3600,label:t('1 小时（默认）')},{value:86400,label:t('24 小时')},{value:2592000,label:t('30 天')}]}/><Button type="primary" loading={busy} disabled={!name.trim()} onClick={issue}>{t('签发个人 Token')}</Button></Space>}
 {secret&&<><Typography.Text>{t('请立即复制并保存，关闭后无法再次查看。')}</Typography.Text><Input.Password readOnly value={secret}/><Button onClick={()=>navigator.clipboard.writeText(secret).catch(()=>setError(t('复制失败，请手动复制')))}>{t('复制 Token')}</Button></>}
 <Table<Credential> size="small" rowKey="id" loading={!list&&!error} dataSource={list?.items} columns={[
 {title:t('凭据名称'),render:(_,r)=>r.legacy?t('历史空间业务 Token'):r.name},{title:t('用户名'),dataIndex:'username'},
 {title:t('创建时间'),render:(_,r)=>r.created?new Date(r.created*1000).toLocaleString():'—'},
 {title:t('有效期至'),render:(_,r)=>r.expires?new Date(r.expires*1000).toLocaleString():t('永久（直到撤销）')},
 {title:t('操作'),render:(_,r)=><Popconfirm title={t('撤销此凭据？')} onConfirm={()=>revoke(r.id)}><Button disabled={busy} danger>{t('撤销')}</Button></Popconfirm>}]}/>
 </Space></Modal></>
}
