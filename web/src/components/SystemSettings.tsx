import { CuteJSettings } from './CuteJSettings';
import { AuthenticationSettings } from './AuthenticationSettings';
import { PlatformOIDCSettings } from './PlatformOIDCSettings';
import { useEffect, useState } from 'react';
import { Alert, Button, Card, Input, Drawer, Select, Space, Typography } from 'antd';
import { usePreferences, type Appearance, type Language } from '../ui/preferences';
import { useAuth } from '../Auth';
import { PlatformUsersDialog } from './PlatformUsers';
import { appURL, platformRequest } from '../api';

export function SystemSettings({open,onClose}:{open:boolean;onClose:()=>void}){
 const {language,setLanguage,appearance,setAppearance,t}=usePreferences();
 const {user}=useAuth();
 const [authOpen,setAuthOpen]=useState(false);
 const [oidcOpen,setOIDCOpen]=useState(false);
 const [usersOpen,setUsersOpen]=useState(false);
 const close=()=>{setUsersOpen(false);onClose();};
 return <>
 <Drawer rootClassName="system-settings-drawer" title={t('系统设置')} open={open} onClose={close} size={440}>
  <Space orientation="vertical" size="large" style={{width:'100%'}}>
   <div className="configuration-inline-field">
    <Typography.Text>{t('界面语言')}</Typography.Text>
    <Select<Language> aria-label={t('界面语言')} value={language} onChange={setLanguage} style={{width:'100%'}} options={[{value:'zh-CN',label:'简体中文'},{value:'en',label:'English'}]}/>
   </div>
   <div className="configuration-inline-field">
    <Typography.Text>{t('外观')}</Typography.Text>
    <Select<Appearance> aria-label={t('外观')} value={appearance} onChange={setAppearance} style={{width:'100%'}} options={[{value:'system',label:t('跟随系统')},{value:'light',label:t('浅色')},{value:'dark',label:t('深色')}]}/>
    <Typography.Text className="configuration-field-hint" type="secondary">{t('设置应用于此浏览器的整个网站。')}</Typography.Text>
   </div>
   {user.system_admin&&<Card size="small" title={t('平台用户')}>
    <Typography.Paragraph>{t('管理平台账号、密码和数据库访问权限。')}</Typography.Paragraph>
    <Button type="primary" onClick={()=>setUsersOpen(true)}>{t('用户管理')}</Button>
   </Card>}
   {user.system_admin&&<Card size="small" title={t('全局认证')}><p>{t('配置普通账号、企业认证、演示 OAuth 与接口绑定。')}</p><Space wrap><Button onClick={()=>setAuthOpen(true)}>{t('认证配置')}</Button><Button onClick={()=>setOIDCOpen(true)}>{t('平台 OIDC 登录')}</Button></Space></Card>}
   {user.system_admin && open && <><XiaojunSettings/><CuteJSettings/></>}
   <Card size="small" title={t('管理连接器')}>
    <Typography.Paragraph>{t('使用平台账号授权，权限与管理后台一致。')}</Typography.Paragraph>
    <Button type="primary" href={appURL('/api/connectors/datascope-admin.zip')}>{t('下载连接器 ZIP')}</Button>
   </Card>
  </Space>
 </Drawer>
 {user.system_admin&&<AuthenticationSettings open={authOpen} onClose={()=>setAuthOpen(false)}/>}
 {user.system_admin&&oidcOpen&&<PlatformOIDCSettings onClose={()=>setOIDCOpen(false)}/>}
 {user.system_admin&&<PlatformUsersDialog open={usersOpen} onClose={()=>setUsersOpen(false)}/>}
 </>;
}

function XiaojunSettings() {
 const {t}=usePreferences();
 const [saved,setSaved]=useState<string>();
 const [url,setURL]=useState('');
 const [saving,setSaving]=useState(false);
 const [error,setError]=useState('');
 const [success,setSuccess]=useState(false);
 const path='/api/xiaojun/settings';
 useEffect(()=>{
   const abort=new AbortController();
   platformRequest<{chatURL:string}>(path,{signal:abort.signal})
     .then(config=>{setURL(config.chatURL);setSaved(config.chatURL)})
     .catch(e=>{if(!abort.signal.aborted)setError(e.message)});
   return ()=>abort.abort();
 },[]);
 async function save() {
   setSaving(true);setError('');setSuccess(false);
   try {
     const result=await platformRequest<{chatURL:string}>(path,{method:'PUT',body:JSON.stringify({chatURL:url.trim()})});
     setURL(result.chatURL);setSaved(result.chatURL);setSuccess(true);
   } catch(e) {setError((e as Error).message)} finally {setSaving(false)}
 }
 return <Card size="small" title={t('小君 AI')}>
   <Space orientation="vertical" style={{width:'100%'}}>
     <label htmlFor="xiaojun-chat-url">{t('聊天页地址')}</label>
     <Input id="xiaojun-chat-url" type="url" value={url} disabled={saved===undefined || saving}
       onChange={e=>{setURL(e.target.value);setSuccess(false);setError('')}}/>
     <Button onClick={()=>void save()} loading={saving} disabled={!url.trim() || url.trim()===saved}>{t('保存')}</Button>
     {success && <Alert type="success" title={t('聊天页地址已生效')}/>}
     {error && <Alert type="error" title={t(error)}/>}
   </Space>
 </Card>;
}
