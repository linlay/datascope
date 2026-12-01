import { useEffect, useState } from 'react';
import { Alert, Button, Divider, Form, Input, InputNumber, Modal, Select, Space, Switch, Typography } from 'antd';
import { managementCall } from '../api';
import { buildConnectorZip } from '../connectorZip';
import { useI18n } from '../ui/preferences';

export type SpaceAccount = { id: number; username: string; name: string; active: boolean; revision: number };
type Grant = SpaceAccount & { business_user_id: number; permissions: string[] };
type Item = { id: string; name: string };
export function SpaceBusinessAccounts({
  org,
  accounts,
  sources,
  endpoint,
  refresh,
}: {
  org: Item;
  accounts: SpaceAccount[];
  sources: Item[];
  endpoint: string;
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
  function download() {
    try {
      const { bytes, filename } = buildConnectorZip(org, new URL(endpoint, window.location.origin));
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
      <Typography.Text copyable>{endpoint}</Typography.Text>
      <Space wrap>
        <Button onClick={download}>{t('下载连接器 ZIP')}</Button>
        <Button href={'#/business-login?space=' + encodeURIComponent(org.id)} target="_blank" rel="noreferrer">
          {t('登录并获取个人 Token')}
        </Button>
      </Space>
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
        <Button disabled={!account} onClick={() => edit(account)}>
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
