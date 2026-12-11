import { useEffect, useRef, useState, type Ref } from 'react';
import { Button, Modal, Tooltip } from 'antd';
import { DesktopOutlined } from '@ant-design/icons';
import { ApiError, managementCall } from '../api';
import { useI18n } from '../ui/preferences';

export function CuteJButton({ organization, buttonRef, restricted, permissionHint }: { organization: string; buttonRef: Ref<HTMLButtonElement>; restricted: boolean; permissionHint: string }) {
  const t = useI18n();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [link, setLink] = useState('');
  const active = useRef(false);
  useEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);
  async function launch() {
    if (restricted) { setError(permissionHint); return; }
    setLoading(true);
    try {
      const { mcp_endpoint } = await managementCall<{ mcp_endpoint: string }>('space_cutej_connector', { organization_id: organization });
      if (!active.current) return;
      const mcpUrl = new URL(mcp_endpoint, window.location.origin).href;
      const href = `cutej://use/mcp?url=${encodeURIComponent(mcpUrl)}`;
      if (navigator.userActivation && !navigator.userActivation.isActive) setLink(href);
      else window.location.assign(href);
    } catch (e) {
      setError(e instanceof ApiError && e.status === 403 ? permissionHint : t((e as Error).message));
    } finally {
      setLoading(false);
    }
  }
  return <>
    <Tooltip trigger={['hover','focus']} title={restricted ? permissionHint : t('在桌面端连接当前空间的数据')}><Button ref={buttonRef} className="assistant-cutej" type="text" aria-disabled={restricted} icon={<DesktopOutlined aria-hidden="true"/>} loading={loading} onClick={launch}>{t('问CuteJ')}</Button></Tooltip>
    <Modal open={!!(error || link)} title={t('问CuteJ')} footer={null} onCancel={() => { setError(''); setLink(''); }}>
      {error ? <p role="alert">{error}</p> : <Button type="primary" href={link} onClick={() => setLink('')}>{t('打开 cuteJ 桌面端')}</Button>}
    </Modal>
  </>;
}
