# 业务 MCP 认证与 Platform 接入

业务认证页面与 agent-platform 的 MCP 地址导入对应四种模式：

| 页面 | Platform `authMode` | 服务端策略 | 凭据 |
| --- | --- | --- | --- |
| 无需认证 | `none` | `NONE` | 配置的匿名业务身份及能力 |
| SSO / MCP OAuth | `mcp` | `OAUTH` | 标准资源发现、浏览器跳转登录、授权码与 PKCE；企业 SSO 使用 `ENTERPRISE_OAUTH` 提供方 |
| 企业 OneID | `oneid` | `ONEID` | 客户端直接提供自身已有的 ID Token，服务端验签后直接读取业务身份 |
| Token / API Key | `token` | `TOKEN` 或兼容的 `ACCOUNT` | 手工填写的 Bearer、API Key 或 Basic 账号密码 |

策略枚举保留原有大写存储格式；旧 `ACCOUNT` 配置继续有效，在页面归入 Token 下的账号密码方式。Platform 的 token 表单只保存并发送凭据，不会调用账号接口自动换票。业务认证与平台管理登录分开，新增 ONEID/TOKEN 不用于平台管理登录或管理 MCP。

认证配置优先使用本库 `authentication.access`，其次使用逐库 `policyId` 绑定，最后使用全局业务默认策略。`MCP_AUTH_MODE=oauth` 不能覆盖本库明确保存的 NONE/TOKEN/ONEID 策略。更新 Docker 镜像会保留挂载数据中的策略。

## 导出 gen-agent 连接器

本地业务账号按空间创建，逐数据源配置业务能力及可选行权限身份编号。在「组织设置」下载空间连接器 ZIP、打开空间登录页取得个人 Token，导入客户端后填写 Token。空间端点为 `/mcp/spaces/<空间ID>`。客户端调用 `list_sources` 发现数据源，通过 `source_id` 指定工具操作目标。逐库本地账号和连接器请重新配置。企业 SSO、OneID 和静态密钥仍使用各库独立端点。

## SSO 跳转登录

选择“SSO / MCP OAuth → 企业 SSO（跳转登录）”，配置 `ENTERPRISE_OAUTH` 提供方，也可引用全局同类提供方。数据库仍保存 `mode: OAUTH`；连接器在 Platform 选择 `mcp`。未认证请求返回带 `resource_metadata` 的 401 挑战，资源发现元数据中的 `authorization_servers` 指向配置的企业 Issuer。Platform 继续发现该 Issuer 的授权与令牌端点，打开 SSO 登录页，完成授权码与 PKCE 流程后以访问令牌调用本库。DataScope 通过配置的 UserInfo 接口校验身份，再应用本库业务权限。

企业 Issuer 必须提供 Platform 可发现的授权服务器元数据。配置中的登录授权、Token、UserInfo 地址及 Client ID 同时供 DataScope 自身的企业登录与本人确认使用；连接器的授权与令牌地址由 Platform 从 Issuer 发现。使用本地业务账号的连接器通过空间登录页获取个人 Token。

## OneID

在“企业 OneID → 本库独立配置”填写受信任的签发方 Issuer、客户端 ID Token 的接收方 Audience，并选择 JWKS 地址或 PEM 公钥作为验签来源；也可在全局认证设置中定义 ONEID 提供方并引用。地址要求 HTTPS，本机回环 HTTP 仅用于测试。Platform 选择 `oneid` 并使用 HTTPS 默认端口的完整 MCP 地址，客户端按请求发送自身已有的 ID Token，无需为该数据库跳转 SSO 登录。客户端自身的登录与 Token 更新由客户端管理。

服务端只接受 RS256，校验签名、精确 issuer/audience、必填 exp，以及存在时的 nbf/iat。多 audience 时要求 azp 与配置的 audience 一致。JWKS 模式只从管理员配置的地址获取公钥，不使用令牌中的 URL，不跟随重定向；最多缓存一分钟。公钥过期后获取失败则拒绝认证，未知 kid 不会触发无限刷新。PEM 模式可以在页面导入 `publickey.pem` 或直接粘贴公钥内容，支持单个 2048–8192 位 RSA 的 `PUBLIC KEY`（SPKI）或 `RSA PUBLIC KEY`（PKCS#1），不接受私钥、证书或多段公钥；配置保存公钥正文，不保存客户端文件路径。JWKS 与 PEM 必须且只能配置一种，验签失败不尝试另一来源。PEM 模式由管理员更新公钥，`kid` 不用于另行获取密钥。

默认 `sub` 作为稳定主体，`employee_id` 直接作为 SQL 行权限使用的正整数员工编号。姓名默认读取 `name`。可配置 `subjectClaim`、`usernameClaim`、`businessIdClaim`；例如员工编号放在其他 JWT 字段时填写该字段名。缺少合法业务身份时拒绝访问，不回退到匿名或平台管理员。签发方需要提供业务库实际使用的员工编号；只有姓名或邮箱的 ID Token 不能直接作为数字业务身份。业务库员工编号应直接使用签发方提供的工号；权限由本库员工和范围表决定。能力来自本库配置，不采用令牌中的 permissions。JWT 有效期内的身份撤销由签发方有效期及本库策略控制；没有在线 UserInfo 撤销查询。

```yaml
authentication:
  type: local
  source: DATABASE
  access:
    id: database-auth
    name: 本库业务认证
    mode: ONEID
    providerId: desktop-oneid
    permissions: [query]
  provider:
    id: desktop-oneid
    name: Desktop 企业身份
    type: ONEID
    enabled: true
    issuer: https://identity.example.com
    jwksUrl: https://identity.example.com/oidc/jwks
    audience: desktop-client
    subjectClaim: sub
    businessIdClaim: employee_id
```


例如业务库员工编号直接使用企业工号时，设置 `businessIdClaim: staffno`。

若使用固定PEM公钥，将上面的 `jwksUrl` 删除，改为：

```yaml
publicKeyPem: |
  -----BEGIN PUBLIC KEY-----
  ...实际RSA公钥内容...
  -----END PUBLIC KEY-----
```

签名验证及声明检查成功后，直接使用 Token 中的正整数 `staffno` 作为 SQL 查询员工编号。
Token中的姓名、roles、groups不自动授予数据库管理能力或总部权限。
仅解码Token只能读取字段，不能证明签名有效；Token本身不能恢复RSA验签公钥。

## Token / API Key

选择“Token / API Key → 本库独立配置 → Token / API Key”，填写固定的正整数业务身份及能力。保存后点击“生成或重置 API Key”。服务端生成 32 字节随机密钥，只在该次响应中返回原文；关闭弹窗后不能再次查看。重置后旧密钥立即失效，也可直接撤销。

每个数据库独立保存 SHA-256 校验摘要：`data/databases/<ID>/auth/api-key.sha256`。API Key 原文不写入 YAML、`.env` 或审计。认证配置只定义方式、请求头、业务身份与能力，不包含密钥或摘要。摘要文件与目录权限分别为 `0600`、`0700`；删除或损坏摘要后拒绝认证，不回退到其他数据库的密钥。旧部署明确配置的 `secretEnv` 引用保留兼容，点击生成/撤销时会移除本库的旧环境变量引用。

请求头留空时使用 `Authorization: Bearer <密钥>`，连接器选择 Bearer；配置 `X-API-Key` 时，选择 Header 并填写同名请求头。此时 Authorization Bearer 不作为替代入口。

```yaml
authentication:
  type: local
  source: DATABASE
  access:
    id: database-auth
    name: 服务密钥
    mode: TOKEN
    providerId: finance-key
    permissions: [query]
    businessUserId: 10
  provider:
    id: finance-key
    name: Finance API Key
    type: STATIC_TOKEN
    enabled: true
    headerName: X-API-Key
```

普通 API Key 是随机共享秘密，使用摘要比较，不依赖公私钥。登录签发的个人 JWT 则使用 RSA 私钥签名与公钥验签。业务库的密钥对保存在各自 `data/databases/<ID>/auth/signing.pem` 和 `public.pem`，公钥通过 `/auth/databases/<ID>/oauth/jwks.json` 发布；平台管理令牌继续使用平台自己的签名密钥。升级到逐库密钥后，旧业务 Token 需重新登录获取。

账号密码子方式沿用 BUSINESS_ACCOUNT 或 ENTERPRISE_ACCOUNT_API；Platform 可选择 `token` 的 Basic 类型，填写账号密码。也可先从本库账号接口获取短期业务 Token，再手动填入 Platform Bearer 表单。

## 业务工作台与本人确认

业务工作台允许粘贴业务 Bearer/ID Token/API Key，仅在页面内存保留；自定义 API Key 由后端按配置写入对应上游请求头。OneID 本人确认页通过重新验证本人 ID Token，比对原预览主体和配置版本后执行。共享 Token/API Key 不能代替个人确认，需要本人确认的动作须使用账号、OAuth 或 OneID；无需本人确认的动作仍按当前业务权限和写入策略检查。

ONEID/TOKEN 不发布浏览器 OAuth 授权服务器元数据。切换模式后应在 Platform 使用相应模式重新配置连接器；仅 OAuth 模式应发起浏览器授权。

## 空间业务登录与个人 Token

打开「组织设置 → 登录并获取个人 Token」，使用空间账号密码登录。页面从 `GET /api/spaces/<空间ID>/login-info` 读取空间名称和 MCP 地址，通过 `POST /api/spaces/<空间ID>/token` 换取个人 Bearer Token。请求包含 `username`、`password` 和可选的 `expires_in`，默认 3600 秒，60–31536000 为有限期限，0 为永久。浏览器仅在当前页面内存中显示凭据，服务端存储 Token 摘要。

空间账号停用、重置密码或修改账号资料后，需要重新登录。逐源授权变更立即作用于下次请求，其他数据源授权继续生效。空间所有者或平台管理员可在「组织设置」创建账号、管理逐源能力和行权限身份编号。原逐库本地账号需在所属空间重建并授权。同名账号不会自动合并。
