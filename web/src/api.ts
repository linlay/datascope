// Typed client for the Go admin API (proxied at /ds/api by the dev server).

const appBase = import.meta.env.BASE_URL.replace(/\/$/, '');

export function appURL(path: string): string {
  return `${appBase}/ds${path.startsWith('/') ? path : `/${path}`}`;
}

export type Scheme = string;
export type Row = Record<string, unknown>;

export interface TableInfo {
  display_name?: string;
  name: string;
  comment: string;
  row_count: number;
  row_count_estimated?: boolean;
  scheme: Scheme;
}

export interface Masking {type:'none'|'full'|'partial'|'omit'|'hmac';keep_prefix?:number;keep_suffix?:number}
export interface Column {
  masking?: Masking;
  display_name?: string;
  name: string;
  type: string;
  not_null: boolean;
  primary_key: boolean;
  default?: string;
  references?: string;
  comment: string;
}

export interface FieldPair {from:string; to:string}
export interface ForeignKey {key:string; target:string; pairs:FieldPair[]}
export interface Relationship {
  id:string; name:string; reverse_name?:string; from:string; to:string; pairs:FieldPair[];
  cardinality:'one_to_one'|'many_to_one'|'one_to_many'|'many_to_many'|'unknown';
  foreign_key?:string; enabled:boolean
}
export const cardinalityLabels:Record<Relationship['cardinality'],string>={many_to_one:'多对一',one_to_many:'一对多',one_to_one:'一对一',many_to_many:'多对多',unknown:'待确认'};
export interface TableSchema {
  foreign_keys?:ForeignKey[];
  display_name?: string;
  name: string;
  comment: string;
  columns: Column[];
  indexes: string[];
  ddl: string;
}

export interface BrowseResult {
  table: string;
  columns: string[];
  rows: Row[];
  total: number;
  limit: number;
  offset: number;
}

export interface QueryResult {
  columns: string[];
  rows: Row[];
  row_count: number;
  truncated: boolean;
}

export interface TableRef {
  table: string;
  alias: string;
  scheme: Scheme;
}

export interface Guard {
  table: string;
  sql: string;
  params: string[];
  message: string;
}

export interface RewritePreview {
  rewritten_sql: string;
  tables: TableRef[];
  params: string[];
  guards: Guard[];
  binds: Record<string, unknown>;
}

export interface RewriteResult extends QueryResult, RewritePreview {}

export interface UserSummary {
  id: number | string;
  emp_no: string;
  name: string;
  role_code: string;
 department_code: string | null;
  branch_code: string | null;
  status: string;
  roles: string;
}

export interface SchemeInfo {
  scheme: Scheme;
  name: string;
  description: string;
}

export interface PolicyView {
  table: string;
  enabled?: boolean;
  columns: string[] | null;
  max_rows: number;
  scheme: Scheme;
  reason: string;
  alternative?: string;
  divergent: boolean;
  passthrough: boolean;
  sql?: string;
  deny_unless?: string;
  deny_message?: string;
  compiled_sql?: string;
  compiled_deny_unless?: string;
  params: string[];
  comment: string;
}

export interface VariableInfo {
  name: string;
  description: string;
}

export interface PoliciesResponse {
  path: string;
  schemes: SchemeInfo[];
  variables: VariableInfo[];
  policies: PolicyView[];
  as_of: string;
}

export interface McpTool {
  name: string;
  title?: string;
  description?: string;
  inputSchema?: { properties?: Record<string, { type?: string; description?: string }>; required?: string[] };
  outputSchema?: unknown;
  annotations?: { readOnlyHint?: boolean };
}

export interface ServerInfo {
  endpoint: string;
  protocol_version: string;
  latest_protocol_version: string;
  server: { name: string; title?: string; version: string };
  instructions: string;
  capabilities: unknown;
  tools: McpTool[];
  user_header: string;
 auth_mode: string;
  elapsed_ms: number;
}

export interface CallToolResult {
  content?: { type: string; text?: string }[];
  structuredContent?: unknown;
  isError?: boolean;
}

export interface CallResult {
  tool: string;
  user_id: number;
  arguments: Record<string, unknown>;
  result: CallToolResult;
  elapsed_ms: number;
}

export type CheckStatus = 'pass' | 'fail' | 'warn' | 'skip';

export interface Check {
  group: string;
  name: string;
  status: CheckStatus;
  detail?: string;
  expected?: unknown;
  actual?: unknown;
}

export interface Report {
  endpoint: string;
  protocol_version: string;
  debug_tools: string[];
  passed: number;
  failed: number;
  warned: number;
  skipped: number;
  checks: Check[];
  elapsed_ms: number;
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly body: Record<string, unknown>,
    readonly requestID?: string,
  ) {
    super(message);
  }
}

export let selectedDatabase = localStorage.getItem('datascope-database') || localStorage.getItem('sql-rewrite-database') || 'default';
export function selectDatabase(id: string) {
 selectedDatabase = id; localStorage.setItem('datascope-database', id); usersPromise = undefined;
}
export interface DatabaseConnection {
 host:string; port:number; database?:string; service_name?:string; schema:string; allowed_schemas?:string[]; username:string; password_env?:string; credential_id?:string; tls_mode?:string;
}
export interface NewDatabase {create_sqlite?:boolean;id?:string; password?:string; name:string; driver:string; path?:string; connection?:DatabaseConnection}
export interface BIField { role?: string; default_aggregation?: string; format?: string }
export interface Annotation { display_name: string; comment: string | null; bi?: BIField }
export interface TableAnnotation extends Annotation { columns: Record<string, Annotation> }
export interface SchemaChange { table:string; column?:string; kind:'added'|'removed'|'modified'; property:string; before:string; after:string; manual?:string; conflict:boolean }
export interface SchemaReport { version:number; at:string; changes:SchemaChange[] }
export interface AnnotationResolution {table:string;column?:string;follow_source:boolean}
export interface PendingDiscovery {id:string;base_version:number;detected_at:string;tables:TableSchema[];changes:SchemaChange[]}
export interface Discovery { relationships?:Relationship[]; pending?:PendingDiscovery;version:number; checked_at:string; error?:string; tables:TableSchema[]; annotations:Record<string,TableAnnotation>; reports:SchemaReport[] }
export interface ActionParameter { type: "string"|"integer"|"number"|"boolean"; description: string; optional?: boolean; enum?: unknown[]; min?: number; max?: number; max_length?: number; pattern?: string }
export interface ViewDefinition { id:string; name:string; description:string; type:"view"; html:string; published:boolean }
export interface ViewResource { uri:string; name:string; title?:string; description?:string; mimeType?:string; _meta?:{type?:string} }
export interface ActionDefinition { published?:boolean; view_id?:string; name: string; title: string; description: string; confirm: boolean; parameters: Record<string, ActionParameter>; script: string }
export interface ActionLibrary { name: string; title: string; description: string; script: string }
export interface ActionSchema { type: string; additionalProperties: boolean; required: string[]; properties: Record<string, {type:string;description?:string;enum?:unknown[];minimum?:number;maximum?:number;maxLength?:number;pattern?:string}> }
export interface ActionDescription { view_id?:string; view_uri?:string; name:string;title:string;description:string;confirm:boolean;parameters?:ActionSchema }
export interface ActionPreview { status:string;message?:string;result?:unknown;preview?:{result:unknown;writes:{sql:string;rows:number;binds:unknown[]}[]};sql?:unknown[] }
export interface AuthProvider {id:string;name:string;type:string;enabled:boolean;issuer?:string;authorize_url?:string;token_url?:string;userinfo_url?:string;account_url?:string;client_id?:string;secret_env?:string;subject_claim?:string;username_claim?:string;business_id_claim?:string;jwks_url?:string;public_key_pem?:string;audience?:string;header_name?:string}
export interface AuthPolicy {id:string;name:string;mode:'SPACE'|'ACCOUNT'|'OAUTH'|'NONE'|'ONEID'|'TOKEN';provider_id?:string;permissions?:string[];business_user_id?:number}
export interface PlatformOIDCConfig {
 revision: number;
 enabled: boolean;
 auto_create_users: boolean;
 issuer?: string;
 client_id?: string;
 token_endpoint_auth_method?: '' | 'client_secret_basic' | 'client_secret_post';
 username_claim?: string;
 authorize_url?: string;
 token_url?: string;
 public_jwk?: string;
}
export interface AuthConfig {revision:number;default_policy_id:string;providers:AuthProvider[];policies:AuthPolicy[];bindings:{target_type:'API'|'DATABASE';target_id:string;policy_id:string}[]}
export interface SQLExample { label: string; sql: string }
export interface Database {
 last_check?:{at:string;failed:boolean};
 workbook?:boolean;
 organization_id?:string; can_remove?:boolean;
 query_timeout_seconds?: number; connect_timeout_seconds?: number;
 effective_query_timeout_seconds?: number; effective_connect_timeout_seconds?: number;
 views_enabled?: boolean; capabilities?: {actions:boolean;knowledge:boolean;views:boolean;bi?:boolean};
 description?: string; documentation?: string;
	ddl_enabled?:boolean;
 schema_identity_version?:number;
 schema_editable?:boolean;
 views?:ViewDefinition[]; query_view_id?:string;
 sql_examples?: SQLExample[];
 management_path?:string; audit_path?:string; access?:{policy:AuthPolicy;provider:AuthProvider;revision:number;source?:'DATABASE'};
 actions?: ActionDefinition[];
 action_libraries?: ActionLibrary[];
 write_enabled?: boolean;
 write_connection?: DatabaseConnection;
 discovery?:Discovery;
 connection?:DatabaseConnection;
 authentication?: {type:"local";label?:string;employee_directory?:boolean;access?:AuthPolicy;source?:'GLOBAL'|'DATABASE';provider?:AuthProvider};
 permissions?: string[]; business_user_id?: number; business_username?: string;
 id: string; name: string; driver: string; path: string; mcp_enabled: boolean; knowledge_enabled?:boolean; mcp_path?: string; mcp_endpoint?: string; tools: string[]; revision: number; etag?: string;
 config: { version: number; schemes: SchemeInfo[]; tables: PolicyView[] };
}
export interface CandidateTable {name:string;schema?:string;table_name?:string}
export interface CandidatePage {items:CandidateTable[];total:number;limit:number;offset:number}
const importExtensions: Record<string,string> = {
 csv:'csv', tsv:'tsv', xlsx:'xlsx', json:'json', jsonl:'jsonl', ndjson:'ndjson', jsonld:'jsonld',
 db:'sqlite', sqlite:'sqlite', sqlite3:'sqlite',
};
export const uploadFileTypes = Object.keys(importExtensions).map(ext=>'.'+ext).join(',');
export function uploadFormat(name:string) {
 const ext=name.toLowerCase().match(/\.([a-z0-9]+)$/)?.[1];
 return ext && Object.prototype.hasOwnProperty.call(importExtensions,ext) ? importExtensions[ext] : undefined;
}

export const databases = {
 candidates: (id:string,query:string,limit:number,offset:number)=>managementCall<CandidatePage>('list_table_candidates',{database_id:id,query,limit,offset}),
 enroll: (id:string,revision:number,table_names:string[])=>managementCall<Database>('enroll_tables',{database_id:id,revision,table_names}),
 schemas: (id:string)=>managementCall<string[]>('list_schemas',{database_id:id}),
 list: () => request<Database[]>('/api/databases'),
 applyDiscovery: (id:string,candidate:string,revision:number,resolutions:AnnotationResolution[]) => managementCall<Database>('apply_discovery',{database_id:id,id:candidate,revision,resolutions}),
 discover: (id:string) => managementCall<Database>('discover_database',{database_id:id}),
 saveRelationships: (id:string,revision:number,etag:string|undefined,relationships:Relationship[])=>managementCall<Database>('save_relationships',{database_id:id,revision,etag,relationships}),
 queryRelationships:(id:string)=>managementCall<Relationship[]>('list_query_relationships',{database_id:id}),
 annotate: (id:string,table:string,column:string,revision:number,annotation:Annotation) => managementCall<Database>('save_annotation',{database_id:id,table,column,revision,annotation}),
 get: (id: string) => request<Database>(`/api/databases/${encodeURIComponent(id)}`),
 test: (body: NewDatabase) => {const {password,...database}=body;return managementCall<{connected:boolean;table_count:number;schemas:string[];empty:boolean}>('test_database_connection', {database,password});},
 importFile: (name: string, file: File, organization_id="", request_id="") => {
   const format = uploadFormat(file.name);
   if (!format) throw new Error('Unsupported file extension');
   const params = new URLSearchParams({name, format, organization_id,request_id});
   return request<Database>(`/api/databases/import?${params}`, {method:'POST', headers:{'Content-Type':'application/octet-stream'}, body:file});
 },
 add: (body: NewDatabase, organization='', request='') => post<Database>('/api/databases?organization_id='+encodeURIComponent(organization)+"&request_id="+encodeURIComponent(request), body),
 save: (body: Database) => request<Database>(`/api/databases/${encodeURIComponent(body.id)}`, {method:'PUT', body: JSON.stringify(body)}),
};
async function request<T>(path: string, init?: RequestInit): Promise<T> {
 if (path.startsWith('/api/') && !path.startsWith('/api/databases')) path = `/api/databases/${encodeURIComponent(selectedDatabase)}/${path.slice(5)}`;
  const response = await fetch(appURL(path), {
 credentials: "same-origin",
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) {
 if(response.status===401)window.dispatchEvent(new Event("platform-session-expired"));
    const message = typeof body.error === 'string' ? body.error : `${response.status} ${response.statusText}`;
    throw new ApiError(message, response.status, body,response.headers.get('X-Request-ID') || undefined);
  }
  return body as T;
}

const post = <T>(path: string, body: unknown) => request<T>(path, { method: 'POST', body: JSON.stringify(body) });

export interface BrowseParams {
  limit: number;
  offset: number;
  order?: string;
  desc?: boolean;
  q?: string;
  col?: string;
  val?: string;
}

let usersPromise: Promise<UserSummary[]> | undefined;

export const api = {
  tables: () => request<TableInfo[]>('/api/tables'),
  describe: (table: string) => request<TableSchema>(`/api/tables/${encodeURIComponent(table)}`),
  rows: (table: string, p: BrowseParams) => {
    const qs = new URLSearchParams({ limit: String(p.limit), offset: String(p.offset) });
    if (p.order) qs.set('order', p.order);
    if (p.desc) qs.set('desc', '1');
    if (p.q) qs.set('q', p.q);
    if (p.col) {
      qs.set('col', p.col);
      qs.set('val', p.val ?? '');
    }
    return request<BrowseResult>(`/api/tables/${encodeURIComponent(table)}/rows?${qs}`);
  },
  users: () => (usersPromise ??= request<UserSummary[]>('/api/employees').catch((e) => {
    usersPromise = undefined;
    throw e;
  })),
  policies: () => request<PoliciesResponse>('/api/policies'),
  rawQuery: (sql: string, maxRows: number, parameters: Record<string, unknown> = {}) => post<QueryResult>('/api/query', { sql, max_rows: maxRows, parameters }),
  rewrite: (sql: string, userId: number | string, maxRows: number, parameters: Record<string, unknown> = {}) =>
    post<RewriteResult>('/api/rewrite', { sql, ...(typeof userId === 'string' ? {business_username:userId} : {user_id:userId}), max_rows: maxRows, parameters }),
  previewRewrite: (sql: string, userId: number | string, parameters: Record<string, unknown> = {}) =>
    post<RewritePreview>('/api/rewrite', { sql, ...(typeof userId === 'string' ? {business_username:userId} : {user_id:userId}), preview_only: true, parameters }),
  mcpInfo: () => request<ServerInfo>('/api/mcp/info'),
  mcpCall: (name: string, args: Record<string, unknown>, _userId: number) =>
    post<CallResult>('/api/mcp/call', { name, arguments: args }),
  mcpVerify: () => post<Report>('/api/mcp/verify', {}),
};

export interface KnowledgeEntry {id:string;name:string;description:string}
export interface KnowledgeSearch {items:KnowledgeEntry[];next_cursor?:string}
export interface Knowledge {id:string;database_id:string;name:string;description:string;content?:string;published:boolean;revision:number}

export interface AuditEvent {business_username?:string;business_account_id?:string;id:string;request_id:string;actor_id:number;subject_id:number;subject_username?:string;database_id:string;source:string;tool:string;kind:string;status:string;original_sql?:string;rewritten_sql?:string;executed_sql?:string;binds?:unknown;error?:string;started_at:string;finished_at?:string;rows:number;rows_kind?:'returned'|'affected';truncated:boolean;detail?:unknown;policy_version:number}
export interface AuditFilters {database_id?:string;platform_only?:boolean;request_id?:string;actor_id?:number;kind?:string;source?:string;status?:string;tool?:string;query?:string;started_from?:string;started_to?:string;min_duration_ms?:number;sort?:'time_desc'|'duration_desc'|'duration_asc'}
export interface AuditResult {items:AuditEvent[];total:number;limit:number;offset:number;kinds:string[];sources:string[];actors:number[];actor_names:Record<string,string>}

// Global platform endpoints must never be rewritten into a selected database path.
export interface ImportColumn { source: string; name: string; type: string; comment?: string }
export interface ImportTable { source: string; name: string; columns: ImportColumn[] }
export interface SourceWorkbook { schema?: ImportTable[]; id: string; prefix: string; title: string; tables: string[]; revision: number; sync_error?: string; synced_at?: string }
export const workbookFileTypes = '.xlsx,.csv,.tsv';
export const isWorkbookFile = (name: string) => ['xlsx', 'csv', 'tsv'].includes(uploadFormat(name) || '');
export function validateWorkbookFiles(files: File[], replace = false) {
 if (!files.length) throw new Error('请选择文件');
 if (replace && files.length !== 1) throw new Error('替换时请选择一个文件');
 if (files.length > 32 || files.reduce((sum,file)=>sum+file.size,0) > 80 * 1024 * 1024) throw new Error('每批最多 32 个工作簿，共 80 MiB');
 if (files.some(file=>!isWorkbookFile(file.name))) throw new Error('请选择 XLSX、CSV 或 TSV 文件');
 if (files.some(file=>file.size>20*1024*1024)) throw new Error('文件不能超过 20 MiB');
}
export function uploadWorkbooks<T>(path: string, files: File[], method = 'POST', schema?: ImportTable[][]) {
 if (files.length === 1 && !isWorkbookFile(files[0].name) && ['json','jsonl','ndjson','jsonld'].includes(uploadFormat(files[0].name) || '')) {
   if (files[0].size > 20 * 1024 * 1024) throw new Error('文件不能超过 20 MiB');
 } else validateWorkbookFiles(files, method === 'PUT');
 const body = new FormData();
 if (schema) body.append('schema', JSON.stringify(schema));
 for (const file of files) body.append('files', file);
 return platformRequest<T>(path, {method, body});
}
export async function platformRequest<T>(path: string, init?: RequestInit, received?: (requestID:string)=>void): Promise<T> {
 const response=await fetch(appURL(path),{...init,credentials:'same-origin',headers:{...(init?.body instanceof FormData ? {} : {'Content-Type':'application/json'}),...init?.headers}});
 const requestID=response.headers.get('X-Request-ID') || undefined;
 if(requestID) received?.(requestID);
 const data=await response.json().catch(()=>({}));
 if(!response.ok){if(response.status===401&&!path.endsWith('/login'))window.dispatchEvent(new Event('platform-session-expired'));throw new ApiError(data.error||String(response.status),response.status,data,requestID);}
 return data as T;
}
export const managementCall=<T>(action:string,args:Record<string,unknown>={})=>platformRequest<T>('/api/management/call',{method:'POST',body:JSON.stringify({action,arguments:args})});

export interface DDLColumn {name:string;type:string;not_null:boolean;default?:string;primary_key:number;hidden:number;sql?:string}
export interface DDLDefinition {sql?:string;columns?:Partial<DDLColumn>[];constraints?:string[];unique?:boolean;where?:string;strict?:boolean;without_rowid?:boolean}
export interface DDLObject {object_type:string;name:string;parent_name:string;sql:string;definition:DDLDefinition;dependencies:string[]}
export interface DDLChange {operation:'create'|'update'|'rename'|'drop';object_type:string;name:string;parent_name?:string;new_name?:string;definition?:DDLDefinition}
export interface DDLDifference {object_type:string;name:string;before:string;after:string}
export interface DDLPlan {plan_id:string;sql:string[];diff:DDLDifference[];warnings:string[];requires_rebuild:boolean}
export interface DDLExecution {execution_id:string;plan_id:string;actor_id:number;status:string;started_at:string;finished_at?:string;error?:string;backup_id?:string;discovery_status:string;sql:string[];diff:DDLDifference[]}
