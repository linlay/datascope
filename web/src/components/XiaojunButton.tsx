import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Form, Input, Modal } from 'antd';
import { appURL } from '../api';
import { prepareChat, type Archive, type Ask } from '../xiaojun';
import { useI18n } from '../ui/preferences';

type Prompt = {
  action: Parameters<Ask>[0];
  finish: (values: Record<string,string>) => void;
  cancel: () => void;
};

export function XiaojunButton({buildPackage}: {buildPackage: () => Archive}) {
  const t = useI18n();
  const running = useRef<AbortController>();
  const pending = useRef<Prompt>();
  const [prompt, setPrompt] = useState<Prompt>();
  const [status, setStatus] = useState('');
  const [error, setError] = useState('');
  const [form] = Form.useForm();
  useEffect(() => () => {running.current?.abort(); pending.current?.cancel()}, []);

  async function launch() {
    if (running.current) return;
    const controller = new AbortController();
    running.current = controller;
    setError('');
    const ask: Ask = action => new Promise<Record<string,string>>((resolve,reject) => {
      if (action.type === 'open_url' && !/^https?:\/\//i.test(action.url || '')) {
        reject(new Error('授权地址无效')); return;
      }
      const dialog = {action, finish: resolve, cancel: () => reject(new DOMException('取消','AbortError'))};
      pending.current = dialog;
      form.resetFields();
      setPrompt(dialog);
    }).finally(() => {
      pending.current = undefined;
      if (!controller.signal.aborted) setPrompt(undefined);
    });
    try {
      const url = await prepareChat(appURL('/api/xiaojun/'), buildPackage, controller.signal, ask, setStatus);
      if (!controller.signal.aborted) window.location.assign(url);
    } catch (e) {
      if (!controller.signal.aborted && !(e instanceof DOMException && e.name === 'AbortError'))
        setError(t((e as Error).message));
    } finally {
      running.current = undefined;
      if (!controller.signal.aborted) {setStatus(''); setPrompt(undefined)}
    }
  }

  return <>
    <Button type="primary" loading={!!status} onClick={() => void launch()}>{t(status || '去小君AI问')}</Button>
    {error && <Alert type="error" title={error} />}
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
