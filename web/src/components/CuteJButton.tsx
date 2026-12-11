import { useEffect, useRef, useState } from 'react';
import { Button, Modal } from 'antd';
import { DesktopOutlined } from '@ant-design/icons';
import { managementCall } from '../api';
import { useI18n } from '../ui/preferences';

export function CuteJButton({ organization }: { organization: string }) {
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
    setLoading(true);
    try {
      const { mcp_endpoint } = await managementCall<{ mcp_endpoint: string }>('space_cutej_connector', { organization_id: organization });
      if (!active.current) return;
      const mcpUrl = new URL(mcp_endpoint, window.location.origin).href;
      const href = `cutej://use/mcp?url=${encodeURIComponent(mcpUrl)}`;
      if (navigator.userActivation && !navigator.userActivation.isActive) setLink(href);
      else window.location.assign(href);
    } catch (e) {
      setError(t((e as Error).message));
    } finally {
      setLoading(false);
    }
  }
  return <>
    <Button icon={<DesktopOutlined />} loading={loading} onClick={launch}>{t('问cuteJ')}</Button>
    <Modal open={!!(error || link)} title={t('问cuteJ')} footer={null} onCancel={() => { setError(''); setLink(''); }}>
      {error ? <p role="alert">{error}</p> : <Button type="primary" href={link} onClick={() => setLink('')}>{t('打开 cuteJ 桌面端')}</Button>}
    </Modal>
  </>;
}
