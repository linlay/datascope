import { sha256 } from 'js-sha256';
import type { buildConnectorZip } from './connectorZip';

export type Archive = ReturnType<typeof buildConnectorZip> & { memberSpace?: string; refreshMemberAuth?: boolean };
type Operation = { operationId: string; kind: string; state: string; error?: { message: string } };
type Session = { authSessionId: string; state: string; error?: {message: string}; nextAction: {
  type: string; url?: string; schema?: {fields: {key: string; label: string; required: boolean}[]};
}};
type Detail = {
  installationState: string; installation?: {version: string; digest: string};
  authState: string; enabled: boolean; activeOperations: Operation[]; authSessions: Session[];
  capabilities: { enable?: {supported: boolean; reason?: string} };
};
export type Ask = (action: Session['nextAction']) => Promise<Record<string,string>>;
export class AgentError extends Error {
  status: number;
  constructor(status: number, message: string) {super(message); this.status = status}
}

// DataScope publishes stable major.minor.patch releases. A prerelease ranks below its stable release.
export function compareRelease(installed: string, release: string) {
  const parse = (s: string) => {
    const match = /^(\d+)\.(\d+)\.(\d+)(-[0-9a-zA-Z.-]+)?(?:\+[0-9a-zA-Z.-]+)?$/.exec(s);
    if (!match) throw new Error('连接器版本无效');
    return [...match.slice(1, 4).map(BigInt), match[4] ? -1n : 0n];
  };
  const a = parse(installed), b = parse(release);
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return a[i] < b[i] ? -1 : 1;
  return 0;
}

// gen-agent hashes each ZIP entry in archive order, including its path and a NUL separator.
export function packageDigest(files: Archive['files']) {
  const hash = sha256.create();
  for (const [path, bytes] of Object.entries(files)) {
    hash.update(path).update([0]).update(sha256.array(bytes));
  }
  return hash.hex();
}

export async function prepareChat(base: string, build: () => Archive | Promise<Archive>, signal: AbortSignal, ask: Ask, progress: (s: string) => void) {
  async function request<T>(path: string, method = 'GET', data?: object) {
    signal.throwIfAborted();
    const headers: Record<string,string> = {'X-DataScope-Client':'xiaojun'};
    if (method !== 'GET') headers['Idempotency-Key'] = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2,'0')).join('');
    if (data && !(data instanceof FormData)) headers['Content-Type'] = 'application/json';
    const response = await fetch(base + path, {method, signal, headers,
      body: data instanceof FormData ? data : JSON.stringify(data)});
    const body = await response.json();
    if (!response.ok || body.code !== undefined && body.code !== 0)
      throw new AgentError(response.status, body.error || body.msg || response.statusText);
    return (path === 'config' ? body : body.data) as T;
  }
  async function poll<T extends {state: string; error?: {message: string}}>(path: string, value: T, advance?: (s:T)=>Promise<T|undefined>) {
    const deadline = Date.now() + 10 * 60_000;
    while (value.state !== 'succeeded') {
      if (!['queued','running','waiting_user','cancelling'].includes(value.state))
        throw new Error(value.error?.message || '小君 AI 操作未完成');
      if (Date.now() > deadline) throw new Error('等待小君 AI 超时，请重试');
      signal.throwIfAborted();
      const next = await advance?.(value);
      if (next) {value = next; continue}
      await new Promise(resolve => setTimeout(resolve, 1000));
      value = await request<T>(path);
    }
  }
  progress('正在检查连接器');
  const {chatURL} = await request<{chatURL:string}>('config');
  const pkg = await build(), path = 'connectors/' + encodeURIComponent(pkg.id);
  let detail: Detail | undefined;
  try { detail = await request<Detail>(path) }
  catch (e) {
    if (!(e instanceof AgentError && e.status === 404 && e.message.startsWith('NOT_FOUND'))) throw e;
  }
  const waitOp = (op: Operation) => poll('connector-operations/' + encodeURIComponent(op.operationId), op);
  const active = detail?.activeOperations.find(op => ['install','update'].includes(op.kind));
  if (active) {
    progress('正在安装或更新连接器');
    await waitOp(active);
    detail = await request<Detail>(path);
  }
  const digest = packageDigest(pkg.files);
  const matches = (d?: Detail) => {
    if (d?.installationState !== 'installed' || !d.installation) return false;
    const order = compareRelease(d.installation.version, pkg.version);
    return order > 0 || order === 0 && d.installation.digest === digest;
  };
  if (!matches(detail)) {
    progress('正在安装或更新连接器');
    const form = new FormData();
    form.append('file', new Blob([pkg.bytes], {type:'application/zip'}), pkg.filename);
    const staged = await request<{packageId:string; manifest:{id:string}; digest:string}>('connector-packages','POST',form);
    if (!staged.packageId || staged.manifest.id !== pkg.id || staged.digest !== digest) throw new Error('连接器包校验失败');
    const result = await request<Operation|Detail>(path + '/installation','PUT',{packageId:staged.packageId});
    if ('operationId' in result) await waitOp(result);
    detail = await request<Detail>(path);
    if (!matches(detail)) throw new Error('安装结果与当前连接器不一致，请重试');
  }
  if (!detail) throw new Error('无法读取连接器');
  if (pkg.refreshMemberAuth || !['not_required','self_managed','configured','verified'].includes(detail.authState)) {
    progress('正在授权连接器');
    let session = detail.authSessions.find(item => ['queued','running','waiting_user'].includes(item.state));
    if (!session) session = await request<Session>(path + '/auth-sessions','POST',{serverKey:'main'});
    const authPath = 'connector-auth-sessions/' + encodeURIComponent(session.authSessionId);
    let opened = false;
    try {
      await poll(authPath, session, async s => {
        if (pkg.memberSpace && ['form','open_url'].includes(s.nextAction.type)) {
          const fields = s.nextAction.schema?.fields;
          if (detail?.installation?.digest !== digest || s.nextAction.type !== 'form' ||
              fields?.length !== 1 || fields[0].key !== 'BUSINESS_TOKEN')
            throw new Error('连接器包校验失败');
          return request<Session>(authPath + '/member-credentials','POST',{organization_id:pkg.memberSpace});
        }
        if (s.nextAction.type === 'form') {
          const values = await ask(s.nextAction);
          return request<Session>(authPath + '/credentials','POST',{values});
        }
        if (s.nextAction.type === 'open_url' && !opened) {await ask(s.nextAction); opened = true}
      });
    } catch (err) {
      if (!signal.aborted && err instanceof DOMException && err.name === 'AbortError')
        await request(authPath + '/cancel','POST',{});
      throw err;
    }
    detail = await request<Detail>(path);
  }
  if (!detail.enabled) {
    if (!detail.capabilities.enable?.supported) throw new Error(detail.capabilities.enable?.reason || '连接器暂时无法启用');
    detail = await request<Detail>(path,'PATCH',{enabled:true});
  }
  if (!detail.enabled || !['not_required','self_managed','configured','verified'].includes(detail.authState))
    throw new Error('连接器尚未就绪');
  return chatURL;
}
