import { useEffect, useRef, useState, type Ref } from 'react';
import { CommentOutlined } from '@ant-design/icons';
import { Button, Form, Input, Modal, Tooltip } from 'antd';
import { buildConnectorZip, type ConnectorOption } from '../connectorZip';
import { appURL, managementCall } from '../api';
import { prepareChat, type Ask } from '../xiaojun';
import { useI18n } from '../ui/preferences';
import waitPage from './xiaojun-wait.html?raw';
import connectorArt from '../assets/xiaojun-connector.png';

type Prompt = {
  action: Parameters<Ask>[0];
  finish: (values: Record<string,string>) => void;
  cancel: () => void;
};

export function XiaojunButton({org,buttonRef}: {buttonRef?:Ref<HTMLButtonElement>; org: {id: string; name: string}}) {
  const t = useI18n();
  const running = useRef<AbortController>();
  const pending = useRef<Prompt>();
  const [prompt, setPrompt] = useState<Prompt>();
  const [status, setStatus] = useState('');
  const [chatLink, setChatLink] = useState('');
  const [error, setError] = useState('');
  const [form] = Form.useForm();
  useEffect(() => () => {running.current?.abort(); pending.current?.cancel()}, []);

  async function launch() {
    if (running.current) return;
    const controller = new AbortController();
    running.current = controller;
    let tab = window.open('about:blank', '_blank');
    let heading: HTMLHeadingElement | null = null;
    if (tab) {
      tab.opener = null;
      const doc = tab.document;
      const viewport = doc.createElement('meta');
      viewport.name = 'viewport';
      viewport.content = 'width=device-width, initial-scale=1';
      doc.head.append(viewport);
      doc.body.innerHTML = waitPage;
      doc.documentElement.lang = document.documentElement.lang;
      doc.title = t('问小君');
      doc.querySelector('header span')!.textContent = doc.title;
      doc.querySelector('img')!.src = new URL(connectorArt, document.baseURI).href;
      doc.querySelector('p')!.textContent = t('如需安装，将自动继续。');
      heading = doc.querySelector('h1');
    }
    const closePendingTab = () => { tab?.close(); tab = null; };
    controller.signal.addEventListener('abort', closePendingTab, {once:true});
    setError('');
    const ask: Ask = action => new Promise<Record<string,string>>((resolve,reject) => {
      if (action.type === 'open_url' && !/^https?:\/\//i.test(action.url || '')) {
        reject(new Error('授权地址无效')); return;
      }
      closePendingTab();
      const dialog = {action, finish: resolve, cancel: () => reject(new DOMException('取消','AbortError'))};
      pending.current = dialog;
      form.resetFields();
      setPrompt(dialog);
    }).finally(() => {
      pending.current = undefined;
      if (!controller.signal.aborted) setPrompt(undefined);
    });
    try {
      const buildPackage = async () => {
        const settings = await managementCall<ConnectorOption & {mcp_endpoint:string; auto_authorize_space?:string; session_auth?:string}>('space_chat_connector', {organization_id:org.id});
        controller.signal.throwIfAborted();
        return {...buildConnectorZip(org, new URL(settings.mcp_endpoint, window.location.origin), settings), memberSpace:settings.auto_authorize_space, refreshMemberAuth:settings.session_auth === 'oauth'};
      };
      const url = await prepareChat(appURL('/api/xiaojun/'), buildPackage, controller.signal, ask, stage => {
        setStatus(stage);
        if (tab && !tab.closed && heading) heading.textContent = t(stage);
      });
      if (controller.signal.aborted) return;
      if (tab && !tab.closed) {
        tab.location.replace(url);
        tab = null;
      } else {
        setChatLink(url);
      }
    } catch (e) {
      if (!controller.signal.aborted && !(e instanceof DOMException && e.name === 'AbortError'))
        setError(t((e as Error).message));
    } finally {
      controller.signal.removeEventListener('abort', closePendingTab);
      closePendingTab();
      running.current = undefined;
      if (!controller.signal.aborted) {setStatus(''); setPrompt(undefined)}
    }
  }

  return <>
    <Tooltip trigger={['hover','focus']} title={t('在网页中询问当前空间的数据')}><Button ref={buttonRef} className="assistant-xiaojun" type="text" aria-busy={!!status} icon={<CommentOutlined aria-hidden="true"/>} loading={!!status} onClick={() => void launch()}>{t('问小君')}</Button></Tooltip>
    <Modal open={!!chatLink} title={t('问小君')} footer={null} onCancel={() => setChatLink('')}>
      <Button type="primary" href={chatLink} target="_blank" rel="noopener noreferrer"
        onClick={() => setChatLink('')}>{t('打开聊天页面')}</Button>
    </Modal>
    <Modal open={!!error} title={t('问小君')} footer={null} onCancel={()=>setError('')}><p role="alert">{error}</p></Modal>
    <Modal open={!!prompt} title={t('授权空间连接器')} onCancel={() => prompt?.cancel()}
      okText={t('提交')} onOk={() => form.submit()} footer={prompt?.action.type === 'open_url' ? null : undefined}>
      {prompt?.action.type === 'open_url'
        ? <Button type="primary" href={prompt.action.url} target="_blank" rel="noopener noreferrer"
            onClick={() => prompt.finish({})}>{t('打开授权页面')}</Button>
        : <Form form={form} layout="vertical" onFinish={values => prompt?.finish(values)} preserve={false}>
            {prompt?.action.schema?.fields.map(field => <Form.Item key={field.key} name={field.key}
              label={t(field.label)} rules={[{required:field.required}]}><Input.Password autoComplete="off" /></Form.Item>)}
          </Form>}
    </Modal>
  </>;
}
