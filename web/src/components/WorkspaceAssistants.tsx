import { useRef, type RefObject } from 'react';
import { CommentOutlined, DesktopOutlined, DownOutlined } from '@ant-design/icons';
import { Button, Dropdown } from 'antd';
import { useI18n } from '../ui/preferences';
import type { Organization } from './Organizations';
import { CuteJButton } from './CuteJButton';
import { XiaojunButton } from './XiaojunButton';

export function WorkspaceAssistants({ org, mobile, chatButton }: {
  org: Organization; mobile: boolean; chatButton: RefObject<HTMLButtonElement>;
}) {
  const t = useI18n();
  const cuteJButton = useRef<HTMLButtonElement>(null);
  const restricted = org.is_member === false;
  const permissionHint = org.personal
    ? t('这是其他用户的个人空间。请切换到自己的空间，或选择已加入的团队空间。')
    : t('你还不是这个空间的成员。请联系空间所有者添加你，或切换到已加入的空间。');
  const menuLabel = (name: string, hint: string) => <span className="assistant-menu-label"><span>{name}</span><small>{hint}</small></span>;

  return <div className="workspace-chat-buttons">
    {/* Keep launchers mounted so menu selections and the workspace tour share the same launch flows and dialogs. */}
    <div className="assistant-pair" role="group" aria-label={t('问助手')} hidden={mobile}>
      <XiaojunButton buttonRef={chatButton} org={org}/>
      <span className="assistant-divider" aria-hidden="true"/>
      <CuteJButton buttonRef={cuteJButton} organization={org.id} restricted={restricted} permissionHint={permissionHint}/>
    </div>
    {mobile && <Dropdown trigger={['click']} placement="bottomRight" classNames={{root:'assistant-popup'}} menu={{
      items: [
        {key:'xiaojun', icon:<CommentOutlined aria-hidden="true"/>, label:menuLabel(t('问小君'), t('在网页中询问当前空间的数据'))},
        {key:'cutej', icon:<DesktopOutlined aria-hidden="true"/>, disabled:restricted, label:menuLabel(t('问CuteJ'), restricted ? permissionHint : t('在桌面端连接当前空间的数据'))},
      ],
      onClick: ({key}) => (key === 'cutej' ? cuteJButton : chatButton).current?.click(),
    }}>
      <Button icon={<CommentOutlined aria-hidden="true"/>}>{t('问助手')}<DownOutlined aria-hidden="true"/></Button>
    </Dropdown>}
  </div>;
}
