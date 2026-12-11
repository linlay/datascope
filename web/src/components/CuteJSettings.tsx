import { useEffect, useState } from 'react';
import { Alert, Button, Card, Form, Input, Switch, message } from 'antd';
import { managementCall } from '../api';
import { useI18n } from '../ui/preferences';
import { OneIDKeyInput } from './OneIDConfiguration';

interface Settings {
  enabled: boolean;
  client_id: string;
  issuer: string;
  jwks_url: string;
  public_key_pem: string;
  business_id_claim: string;
}

export function CuteJSettings() {
  const t = useI18n();
  const [settings, setSettings] = useState<Settings>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => {
    managementCall<Settings>('get_cutej_settings').then(setSettings).catch(e => setError(e.message));
  }, []);
  async function save() {
    setBusy(true);
    setError('');
    try {
      setSettings(await managementCall<Settings>('save_cutej_settings', { cutej: settings }));
      message.success(t('已保存'));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return <Card size="small" title="cuteJ OneID">
    {error && <Alert type="error" showIcon title={error} />}
    {settings && <Form layout="vertical" disabled={busy} onFinish={save}>
      <Form.Item label={t('启用')}><Switch checked={settings.enabled} onChange={enabled => setSettings({ ...settings, enabled })} /></Form.Item>
      <Form.Item label="Client ID (Audience)" required={settings.enabled}><Input value={settings.client_id} onChange={e => setSettings({ ...settings, client_id: e.target.value.trim() })} /></Form.Item>
      <Form.Item label="Issuer" required={settings.enabled}><Input value={settings.issuer} onChange={e => setSettings({ ...settings, issuer: e.target.value.trim() })} /></Form.Item>
      <OneIDKeyInput jwksUrl={settings.jwks_url} publicKeyPem={settings.public_key_pem} disabled={busy} onChange={patch => setSettings({ ...settings, ...patch })} />
      <Form.Item label={t('业务员工编号字段')}><Input value={settings.business_id_claim} placeholder="employee_id" onChange={e => setSettings({ ...settings, business_id_claim: e.target.value.trim() })} /></Form.Item>
      <Button htmlType="submit" type="primary" loading={busy}>{t('保存')}</Button>
    </Form>}
  </Card>;
}
