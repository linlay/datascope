import { useEffect, useState } from 'react';
import { Alert, Button, Input, message, Modal, Popconfirm, Select, Space, Table, Typography } from 'antd';
import { managementCall } from '../api';
import { useI18n } from '../ui/preferences';

interface Credential {id:string; name:string; username:string; created:number; expires:number; own_default?:boolean}
type Listing={items:Credential[];can_issue:boolean;default_token?:string};

export function SpaceCredentials({org}:{org:string}) {
 const t=useI18n();
 const [notice,noticeContext]=message.useMessage();
 const [open,setOpen]=useState(false);
 const [list,setList]=useState<Listing>();
 const [name,setName]=useState('');
 const [seconds,setSeconds]=useState(3600);
 const [secret,setSecret]=useState('');
 const [error,setError]=useState('');
 const [busy,setBusy]=useState(false);
 const load=(opening=false)=>managementCall<Listing>(opening?'open_space_credentials':'list_space_credentials',{organization_id:org});
 useEffect(()=>{let live=true;if(open)load(true).then(data=>{if(live)setList(data)}).catch(e=>{if(live)setError(e.message)});return()=>{live=false}},[org,open]);
 const close=()=>{setOpen(false);setSecret('');setName('');setError('');setList(undefined)};
 async function copy(value:string){try{await navigator.clipboard.writeText(value);notice.success(t('已复制'))}catch{setError(t('复制失败，请手动复制'))}}
 async function issue(){setBusy(true);setError('');try{
  const out=await managementCall<{access_token:string}>('issue_personal_token',{organization_id:org,name,expires_in:seconds});
  setSecret(out.access_token);setName('');setList({...await load(),default_token:list?.default_token})
 }catch(e){setError((e as Error).message)}finally{setBusy(false)}}
 async function revoke(row:Credential){setBusy(true);setError('');try{
  await managementCall('revoke_space_credential',{organization_id:org,id:row.id});setSecret('');const refreshed=await load();setList({...refreshed,default_token:row.own_default?undefined:list?.default_token})
 }catch(e){setError((e as Error).message)}finally{setBusy(false)}}
 return <>{noticeContext}<Button onClick={()=>setOpen(true)}>{t('管理个人 Token')}</Button>
 <Modal open={open} title={t('空间个人 Token')} width={800} closable={!busy} maskClosable={!busy} keyboard={!busy} onCancel={close} footer={<Button disabled={busy} onClick={close}>{t('关闭')}</Button>}>
 <Space orientation="vertical" style={{width:'100%'}}>
 {error&&<Alert type="error" title={error}/>}
 {list?.default_token&&<><Typography.Text>{t('默认个人 Token（永久，直到撤销）')}</Typography.Text><Space.Compact style={{width:'100%'}}><Input.Password readOnly value={list.default_token}/><Button onClick={()=>void copy(list.default_token!)}>{t('复制 Token')}</Button></Space.Compact></>}
 {list?.can_issue&&<Space wrap><Input value={name} placeholder={t('凭据名称')} onChange={e=>setName(e.target.value)}/><Select value={seconds} onChange={setSeconds} options={[{value:3600,label:t('1 小时（默认）')},{value:86400,label:t('24 小时')},{value:2592000,label:t('30 天')}]}/><Button type="primary" loading={busy} disabled={!name.trim()} onClick={issue}>{t('签发个人 Token')}</Button></Space>}
 {secret&&<><Typography.Text>{t('请立即复制并保存，关闭后无法再次查看。')}</Typography.Text><Input.Password readOnly value={secret}/><Button onClick={()=>void copy(secret)}>{t('复制 Token')}</Button></>}
 <Table<Credential> size="small" rowKey="id" loading={!list&&!error} dataSource={list?.items} columns={[
 {title:t('凭据名称'),dataIndex:'name'},{title:t('用户名'),dataIndex:'username'},
 {title:t('创建时间'),render:(_,r)=>r.created?new Date(r.created*1000).toLocaleString():'—'},
 {title:t('有效期至'),render:(_,r)=>r.expires?new Date(r.expires*1000).toLocaleString():t('永久（直到撤销）')},
 {title:t('操作'),render:(_,r)=><Popconfirm title={t('撤销此凭据？')} onConfirm={()=>revoke(r)}><Button disabled={busy} danger>{t('撤销')}</Button></Popconfirm>}]}/>
 </Space></Modal></>
}
