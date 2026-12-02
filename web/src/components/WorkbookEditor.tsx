import { useEffect, useRef } from 'react';
import { platformRequest } from '../api';
import { usePreferences } from '../ui/preferences';

interface EditorInstance { destroyEditor(): void }
interface EditorApi { DocEditor: new (id: string, config: object) => EditorInstance }
declare global { interface Window { DocsAPI?: EditorApi } }

let scriptLoad: Promise<EditorApi> | undefined;
function loadEditor(url: string): Promise<EditorApi> {
  if (scriptLoad) return scriptLoad;
  const src = new URL(url);
  if (!['https:', 'http:'].includes(src.protocol) || src.pathname !== '/web-apps/apps/api/documents/api.js') {
    throw new Error('无法加载在线表格编辑器');
  }
  scriptLoad = new Promise<EditorApi>((resolve, reject) => {
    const script = document.createElement('script');
    const fail = () => {
      script.remove();
      scriptLoad = undefined;
      reject(new Error('无法加载在线表格编辑器'));
    };
    script.onload = () => window.DocsAPI ? resolve(window.DocsAPI) : fail();
    script.onerror = fail;
    script.src = src.href;
    document.head.appendChild(script);
  });
  return scriptLoad;
}

export function WorkbookEditor({ id, onError, database = false, book = '' }: { book?: string; id: string; database?: boolean; onError: (message: string) => void }) {
  const host = useRef<HTMLDivElement>(null);
  const { language } = usePreferences();
  // Apply language on the next open without destroying an active edit session.
  const nextLanguage = useRef(language);
  nextLanguage.current = language;
  useEffect(() => {
    let closed = false;
    let editor: EditorInstance | undefined;
    async function open() {
      const params = new URLSearchParams({lang:nextLanguage.current});
      if (database) params.set('book',book);
      const endpoint = database ? '/api/databases/'+encodeURIComponent(id)+'/workbook/editor-config' : '/api/personal-files/' + encodeURIComponent(id) + '/editor-config';
      const { documentServerApiUrl, sessionId, ...config } = await platformRequest<{
        documentServerApiUrl: string; sessionId: string; token: string;
      }>(endpoint+'?'+params, { method: 'POST' });
      if (closed) return;
      const api = await loadEditor(documentServerApiUrl);
      if (closed || !host.current) return;
      const target = document.createElement('div');
      target.id = 'sheet-' + sessionId;
      host.current.replaceChildren(target);
      editor = new api.DocEditor(target.id, { ...config, events: {
        onError: () => onError('在线表格编辑器发生错误，请刷新后重试'),
      } });
    }
    open().catch(error => { if (!closed) onError(error.message); });
    return () => { closed = true; editor?.destroyEditor(); };
  }, [id, book, database, onError]);
  return <div ref={host} className="personal-sheet-host" />;
}
