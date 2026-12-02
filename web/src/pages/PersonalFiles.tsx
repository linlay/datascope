import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Empty, Input, Modal, Space, Spin, Table, Typography } from 'antd';
import { DownloadOutlined, FileExcelOutlined, PlusOutlined, UploadOutlined } from '@ant-design/icons';
import { appURL, platformRequest } from '../api';
import { useAuth } from '../Auth';
import { WorkbookEditor } from '../components/WorkbookEditor';
import { UserGuide } from '../components/UserGuide';
import { navigate, readRoute, useRoute } from '../navigation';
import { usePreferences } from '../ui/preferences';

interface PersonalFile { id:string; title:string; fileType:string; updatedAt:string }
const api='/api/personal-files';
interface OpenFile {revision:number}

export default function PersonalFiles({id}:{id?:string}){
 const {user,logout}=useAuth();const {t,language}=usePreferences();
 const returnTo=useRoute().params.get('returnTo');
 const returnRoute=returnTo?.startsWith('#/')?readRoute(returnTo):undefined;
 const fileParams=returnRoute?.page==='table'?{returnTo:returnTo!}:{};
 const [list,setList]=useState<PersonalFile[]>([]);const [current,setCurrent]=useState<OpenFile>();
 const [portal,setPortal]=useState('');
 const [loading,setLoading]=useState(true);const [busy,setBusy]=useState(false);const [error,setError]=useState('');
 const [uploadNotice,setUploadNotice]=useState(false);
 const [name,setName]=useState<string>();const [refresh,setRefresh]=useState(0);
 const input=useRef<HTMLInputElement>(null);
 useEffect(()=>{let live=true;setError('');setLoading(true);setCurrent(undefined);
  const read=id?platformRequest<OpenFile>(api+'/'+encodeURIComponent(id)+'/open').then(f=>{if(live)setCurrent(f)}):
   platformRequest<{items:PersonalFile[];portal?:string}>(api).then(res=>{if(live){setList(res.items);setPortal(res.portal || '')}});
  read.catch(e=>{if(live){setError(e.message);setPortal(e.body?.portal||'')}}).finally(()=>{if(live)setLoading(false)});return()=>{live=false};
 },[id,refresh]);
 const create=async(title:string,file?:File)=>{
  if(busy)return;
  setUploadNotice(false);
  setError('');
  if(file&&(!/\.xlsx$/i.test(file.name)||file.size>20*1024*1024)){setError(t('请选择不超过 20 MiB 的 .xlsx 文件'));return}
  setBusy(true);
  try{const f=await platformRequest<PersonalFile & {editorConfigured?:boolean}>(api+'?name='+encodeURIComponent(title),{method:file?'PUT':'POST',...(file?{body:file,headers:{'Content-Type':'application/octet-stream'}}:{})});
   setName(undefined);
   if(file && f.editorConfigured===false){setUploadNotice(true);setRefresh(n=>n+1)}
   else navigate('files',f.id,fileParams);
  }catch(e){setError((e as Error).message)}finally{setBusy(false)}
 };
 return <main className="personal-files">
 <header className="personal-file-toolbar"><strong>DataScope</strong>
 {returnRoute?.page==='table'&&<Button onClick={()=>navigate('table',returnRoute.selection,Object.fromEntries(returnRoute.params))}>{t('返回表数据')}</Button>}
 <Button onClick={()=>navigate('database')}>{t('数据库工作区')}</Button>{user.system_admin&&<Button onClick={()=>navigate('platform')}>{t('平台管理控制台')}</Button>}
 <span className="personal-spacer"/>{portal&&<Button href={portal} target="_blank" rel="noreferrer">{t('文档中心')}</Button>}<UserGuide/><span>{user.name||user.username}</span><Button onClick={logout}>{t('退出')}</Button></header>
 {!id&&uploadNotice&&<Alert type="info" showIcon title={t('文件已上传，可在列表中下载。在线编辑需要管理员完成配置。')}/>}
 {error&&<Alert type="error" showIcon title={t(error)} action={<Button onClick={()=>setRefresh(n=>n+1)}>{t('刷新')}</Button>}/>}
 {id?(current?<><div className="personal-file-toolbar"><Button onClick={()=>navigate('files',undefined,fileParams)}>{t('返回我的文件')}</Button><span>{t('打开时版本')} {current.revision}</span><Button href={window.location.href} target="_blank" rel="noreferrer">{t('在新窗口打开')}</Button><Button href={appURL(api+'/'+id+'/download')}>{t('下载已存版本')}</Button></div><WorkbookEditor key={id} id={id} onError={setError}/></>:loading?<Spin/>:<Button onClick={()=>navigate('files',undefined,fileParams)}>{t('返回我的文件')}</Button>):
 <section className="personal-file-list"><div className="personal-file-toolbar"><Typography.Title level={2}>{t('我的文件')}</Typography.Title>
 <span className="personal-spacer"/><Button onClick={()=>setRefresh(n=>n+1)} disabled={loading}>{t('刷新')}</Button><Button type="primary" icon={<PlusOutlined/>} disabled={busy} onClick={()=>setName(t('未命名表格'))}>{t('新建表格')}</Button>
 <Button icon={<UploadOutlined/>} loading={busy} onClick={()=>input.current?.click()}>{t('上传文件')}</Button>
 <input hidden ref={input} type="file" accept=".xlsx" onChange={e=>{const f=e.target.files?.[0];e.target.value='';if(f)void create(f.name,f)}}/></div>
 <Table rowKey="id" loading={loading} dataSource={list} pagination={{pageSize:15,hideOnSinglePage:true}} locale={{emptyText:<Empty description={t('新建表格或上传 Excel 工作簿开始编辑')}/>}}
 columns={[{title:t('文件名'),dataIndex:'title',render:(title:string,f:PersonalFile)=><Button type="link" icon={<FileExcelOutlined/>} onClick={()=>navigate('files',f.id,fileParams)}>{title}</Button>},
 {title:t('最近保存'),dataIndex:'updatedAt',render:(s:string)=>new Date(s).toLocaleString(language)},
 {title:t('下载'),render:(_,f)=><Button icon={<DownloadOutlined/>} href={appURL(api+'/'+f.id+'/download')} aria-label={t('下载')}/>}]} /></section>}
 <Modal open={name!==undefined} title={t('新建表格')} onCancel={()=>setName(undefined)} onOk={()=>{const n=name?.trim();if(n)void create(/\.xlsx$/i.test(n)?n:n+'.xlsx')}} okButtonProps={{disabled:!name?.trim()}} confirmLoading={busy}>
 <Space direction="vertical" style={{width:'100%'}}><label htmlFor="sheet-name">{t('文件名')}</label><Input id="sheet-name" maxLength={150} value={name} onChange={e=>setName(e.target.value)} autoFocus/></Space></Modal></main>
}
