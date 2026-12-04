import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { Alert, Button, Card, Form, Input, Spin, Typography } from 'antd';
import { appURL, platformRequest } from './api';
import { useI18n } from './ui/preferences';

export interface PlatformUser {
  document_hub_enabled?: boolean;
  id: number; username: string; name: string; active: boolean; system_admin: boolean;
  source: 'platform' | 'oidc' | 'enterprise';
}
interface LoginMethod { mode: string; name: string; type: string; oidc_enabled?: boolean }
const AuthContext = createContext<{ user: PlatformUser; logout: () => void } | null>(null);
export function useAuth() { return useContext(AuthContext)!; }

export function AuthBoundary({ children }: { children: ReactNode }) {
  const t = useI18n();
  const [method, setMethod] = useState<LoginMethod>();
  const [user, setUser] = useState<PlatformUser>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  useEffect(() => {
    const expire = () => setUser(undefined);
    void platformRequest<PlatformUser>('/api/auth/me').then(setUser).catch(() => undefined).finally(() => setLoading(false));
    window.addEventListener('platform-session-expired', expire);
    return () => window.removeEventListener('platform-session-expired', expire);
  }, []);

  useEffect(() => {
    if (loading || user) return;
    let current = true;
    void platformRequest<LoginMethod>('/api/auth/method')
      .then(info => { if (current) setMethod(info); })
      .catch(() => { if (current) setMethod(undefined); });
    return () => { current = false; };
  }, [loading, user]);

  const login = async (values: { username: string; password: string }) => {
    setBusy(true);
    setError(undefined);
    try {
      const authenticated = await platformRequest<PlatformUser>('/api/auth/login', { method: 'POST', body: JSON.stringify(values) });
      if (authenticated.system_admin) {
        window.history.replaceState(window.history.state, '', '#/platform');
      }
      setUser(authenticated);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const logout = () => {
    void platformRequest('/api/auth/logout', { method: 'POST', body: '{}' })
      .then(() => { window.history.replaceState(window.history.state, '', '#/'); setUser(undefined); })
      .catch(e => setError(e.message));
  };
  if (loading) return <div style={{ padding: 80, textAlign: 'center' }}><Spin tip={t('正在检查登录状态')} /></div>;
  if (user) return <AuthContext.Provider value={{ user, logout }}>{children}</AuthContext.Provider>;

  return <main style={{ maxWidth: 420, margin: '12vh auto', padding: 20 }}><Card>
    <Typography.Title level={3}>DataScope</Typography.Title>
    <Typography.Paragraph type="secondary">{t('登录 DataScope 数据库管理与受控查询平台')}</Typography.Paragraph>
    {error && <Alert type="error" title={error} />}
    <Typography.Paragraph>{method?.name}</Typography.Paragraph>
    {method?.type === 'ENTERPRISE_OAUTH'
      ? <Button type="primary" block href={appURL('/api/auth/enterprise/start')}>{t('使用企业身份登录')}</Button>
      : <Form layout="vertical" onFinish={login}>
          <Form.Item name="username" label={t('用户名')} rules={[{ required: true }]}><Input autoComplete="username" autoFocus /></Form.Item>
          <Form.Item name="password" label={t('密码')} rules={[{ required: true }]}><Input.Password autoComplete="current-password" /></Form.Item>
          <Button type="primary" htmlType="submit" loading={busy} block>{t('登录')}</Button>
        </Form>}
    {method?.oidc_enabled && <Button block style={{ marginTop: 12 }} href={appURL('/api/auth/oidc/start')}>{t('使用 OIDC 登录')}</Button>}
  </Card></main>;
}
