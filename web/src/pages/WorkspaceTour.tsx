import { useEffect, useLayoutEffect, useRef } from 'react';
import { CloseOutlined } from '@ant-design/icons';
import { usePreferences } from '../ui/preferences';
import tourAsset from '../../../docs/workspace-tour.html?url';

type Props = { close: () => void; openChat?: () => void };

export default function WorkspaceTour({ close, openChat }: Props) {
  const { language, t } = usePreferences();
  const dialog = useRef<HTMLDialogElement>(null);
  const frame = useRef<HTMLIFrameElement>(null);
  const params = new URLSearchParams({ mode: 'workspace', lang: language, chat: openChat ? '1' : '0' });

  useLayoutEffect(() => {
    const modal = dialog.current!;
    modal.showModal();
    return () => modal.close();
  }, []);

  useEffect(() => {
    function onTourMessage(event: MessageEvent) {
      const child = frame.current?.contentWindow;
      if (!child || event.source !== child || event.origin !== 'null') return;
      if (event.data === 'datascope:tour:close') close();
      if (event.data === 'datascope:tour:open-chat' && openChat) {
        close();
        openChat();
      }
    }
    window.addEventListener('message', onTourMessage);
    return () => window.removeEventListener('message', onTourMessage);
  }, [close, openChat]);

  return (
    <dialog className="workspace-tour-dialog" ref={dialog} aria-label={t('系统导览')}
      onCancel={event => { event.preventDefault(); close(); }}>
      <button type="button" className="workspace-tour-close" onClick={close}
        title={t('退出导览')} aria-label={t('退出导览')}><CloseOutlined /></button>
      <iframe ref={frame} src={tourAsset + '?' + params} title={t('系统导览')}
        sandbox="allow-scripts" referrerPolicy="no-referrer" />
    </dialog>
  );
}
