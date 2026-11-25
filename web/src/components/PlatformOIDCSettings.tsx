import { useEffect, useState } from 'react';
import { Alert, Form, Input, Modal, Select, Switch, Typography } from 'antd';
import { appURL, managementCall, type PlatformOIDCConfig } from '../api';
import { useI18n } from '../ui/preferences';
import { useSaveModalProps } from './IconButton';

export function PlatformOIDCSettings({ onClose }: { onClose: () => void }) {
  const t = useI18n();
  const saveProps = useSaveModalProps();
  const [value, setValue] = useState<PlatformOIDCConfig>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    void managementCall<PlatformOIDCConfig>('get_platform_oidc').then(setValue).catch(e => setError(e.message));
  }, []);
  const save = async () => {
    if (!value) return;
    setBusy(true);
    setError('');
    try {
      await managementCall('save_platform_oidc', { platform_oidc: value });
      onClose();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const callback = new URL(appURL('/api/auth/oidc/callback'), window.location.origin).href;
  const set = (patch: Partial<PlatformOIDCConfig>) => setValue(current => current && ({ ...current, ...patch }));
  return <Modal title={t('平台 OIDC 登录')} open onCancel={onClose} onOk={save} confirmLoading={busy}
    {...saveProps} okButtonProps={{ ...saveProps.okButtonProps, disabled: !value }} styles={{ body: { maxHeight: '72vh', overflowY: 'auto' } }}>
    {error && <Alert type="error" showIcon title={error} />}
    {value && <Form layout="vertical" component="div">
    <Form.Item label={t('启用平台 OIDC 登录')}>
      <Switch aria-label={t('启用平台 OIDC 登录')} checked={value.enabled} onChange={enabled => set({ enabled })} />
    </Form.Item>
    {value.enabled && <>
      <Form.Item label="Issuer"><Input aria-label="Issuer" placeholder="https://identity.example.com" value={value.issuer} onChange={e => set({ issuer: e.target.value.trim() })} /></Form.Item>
      <Form.Item label="Client ID"><Input aria-label="Client ID" value={value.client_id} onChange={e => set({ client_id: e.target.value.trim() })} /></Form.Item>
      <Typography.Paragraph>{t('在管理 API 环境变量 DATASCOPE_AUTH_OIDC_CLIENT_SECRET 中设置客户端密钥。')}</Typography.Paragraph>
      <Form.Item label={t('令牌端点客户端认证方式')} extra={t('EIAM 对接可选择表单提交，授权地址、令牌地址和公钥仍可自动发现。')}>
        <Select<NonNullable<PlatformOIDCConfig['token_endpoint_auth_method']>> aria-label={t('令牌端点客户端认证方式')} value={value.token_endpoint_auth_method || ''} onChange={token_endpoint_auth_method => set({ token_endpoint_auth_method })}
          options={[{value:'',label:t('自动选择')},{value:'client_secret_post',label:t('表单提交（client_secret_post）')},{value:'client_secret_basic',label:'HTTP Basic（client_secret_basic）'}]} />
      </Form.Item>
      <Form.Item label={t('回调地址')} extra={t('在身份提供方登记此地址，并将 WEB_PUBLIC_URL 设为控制台公开地址。')}>
        <Typography.Text code copyable>{callback}</Typography.Text>
      </Form.Item>
      <Form.Item label={t('首次 OIDC 登录自动创建用户')} extra={t('新用户以普通账号登录，数据库权限由管理员分配。关闭时仅允许已有账号登录。')}>
        <Switch aria-label={t('首次 OIDC 登录自动创建用户')} checked={value.auto_create_users} onChange={auto_create_users => set({ auto_create_users })} />
      </Form.Item>
      <Form.Item label={t('平台用户名字段')} extra={t('首次登录用此字段匹配或创建账号。填写由身份提供方管理的唯一标识，例如 staffuserid，默认使用 sub。')}>
        <Input aria-label={t('平台用户名字段')} placeholder="sub" value={value.username_claim} onChange={e => set({ username_claim: e.target.value.trim() })} />
      </Form.Item>
      <details>
        <summary>{t('手动配置端点和公钥')}</summary>
        <Typography.Paragraph>{t('默认从 Issuer 自动发现。提供方使用固定配置时，请填写以下三项。')}</Typography.Paragraph>
        <Form.Item label={t('授权地址')}><Input aria-label={t('授权地址')} value={value.authorize_url} onChange={e => set({ authorize_url: e.target.value.trim() })} /></Form.Item>
        <Form.Item label={t('令牌地址')}><Input aria-label={t('令牌地址')} value={value.token_url} onChange={e => set({ token_url: e.target.value.trim() })} /></Form.Item>
        <Form.Item label={t('RSA 公钥 JWK')}><Input.TextArea aria-label={t('RSA 公钥 JWK')} rows={3} value={value.public_jwk} onChange={e => set({ public_jwk: e.target.value })} /></Form.Item>
      </details>
    </>}
    </Form>}
  </Modal>;
}
