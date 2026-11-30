# 数据库与 MCP

## 组织与登记

使用 datascope_query 的 organization.list 查询所属组织，organization.settings 按 organization_id 获取成员、库和授权。datascope_manage 的 organization.create 接受 name；organization.add_member、organization.remove_member、organization.transfer 接受 organization_id 和平台 username。新增或上传可传 organization_id、request_id；普通用户省略组织时登记到个人空间。重复提交同一次登记应复用 request_id。选择已有库继续按 database_id 操作。

## 编辑连接与移除数据源

已有网络库先 database.get 获取当前配置。使用 `datascope_inspect({action:"test_edited_connection",args:{resourceType:"database",database_id,database,password?}})` 测试候选连接，通过后使用 `datascope_manage({action:"edit_connection",args:{resourceType:"database",database_id,database,password?}})` 保存；两者均需要 connection.maintain。database 必须带匹配的 id、最新 revision 和 connection，connection 从当前配置复制后修改 host、port、username、tls_mode。仅这些连接字段可编辑，密码省略或留空保留；不能切换驱动、目标 database、service_name 或 Schema 范围，SQLite 不支持此操作。保存会再次测试连接、已登记字段结构与独立写连接，并递增版本。与 database.test_connection（测试已保存连接）及 connection.test（测试新建连接）不同，候选连接测试还验证现有结构兼容性，且不保存密码或配置。密码不要回显。

显式要求移除登记时，使用 `datascope_manage({action:"remove",args:{resourceType:"database",database_id}})`，组织所有者或系统管理员可用。只移除数据源登记，保留业务数据文件；随后 database.list 核对。不要用移除操作代替暂时关闭 MCP。

所有调用使用 `{action,args}`；下表参数均位于 args，另加对应 `resourceType`。除列出的可选参数外，其余参数必需；不接受 null 或无关参数。数字使用 JSON number，布尔值使用 true/false。

| 工具 | resourceType | action | 参数 | 权限 |
| --- | --- | --- | --- | --- |
| datascope_query | database | list | 无 | 返回当前用户有权限的数据库 |
| datascope_query | database | get | database_id | config.read |
| datascope_manage | database | create | database；可选 password、organization_id、create_sqlite、request_id | 目标组织成员 |
| datascope_manage | database | import_file | name、format、content_base64；可选 organization_id、request_id | 目标组织成员 |
| datascope_manage | database | update | database_id、database | config.read + config.write，修改名称及 Schema 范围 |
| datascope_manage | database | save | database_id、database | config.read + 实际变更部分的权限 |
| datascope_manage | mcp | save | database_id、database | config.read + mcp.write |
| datascope_inspect | database | test_connection | database_id | config.read |
| datascope_inspect | database | preview_clone_configuration | database_id、clone | 来源 config.read + 目标所选项写权限 |
| datascope_manage | database | clone_configuration | database_id、clone | 同预览；重新校验 |

发现数据库：

```json
{"action":"list","args":{"resourceType":"database"}}
```

读取配置：

```json
{"action":"get","args":{"resourceType":"database","database_id":"default"}}
```

读取结果将数据库字段直接放在返回对象顶层，并附带 mcp_endpoint、permissions、business_user_id。构造 `args.database` 时只复制数据库字段：id、name、driver、path、connection、mcp_enabled、mcp_path、tools、config、revision，以及返回时存在的 etag。不要把整份返回对象直接作为 database 传回。

普通成员新建托管 SQLite 时传 `create_sqlite:true` 和 `database:{name,driver:"sqlite"}`。系统管理员登记服务端已有 SQLite 文件时传 `database:{name,driver:"sqlite",path}，id 可省略，由服务端自动生成`，path 是 DataScope 服务端已有 SQLite 文件的路径，必须在服务端允许的数据根内。客户端本机路径不一定属于服务端。创建后服务端生成策略，默认关闭 MCP、禁用所有表，并预选 list_tables、describe_table、query 三个基础工具；回读实际配置再准备策略，不能假设传入策略已生效。

已有数据库修改时，database.id 必须等于 database_id，database.revision 必须是最近回读的正整数版本。update 只采用 database.name；mcp.save 只采用 database 中的 mcp_enabled、mcp_path、tools；policy.save 见策略文档。其他字段不随局部动作修改。使用完整 database.save 时保留当前配置，服务端按名称、策略、MCP 部分的实际差异逐项检查 config.write/policy.write/mcp.write；文件路径与驱动保持原值。

SQLite DDL 管理：database.update 另接受 `database.ddl_enabled`（布尔值，开关仅系统管理员可改），此时 name 可省略。默认关闭，开启后可通过三组管理工具的 ddl 资源查看、预览、执行和查询历史，完整参数见 [SQLite DDL](ddl.md)。Web 与 admin MCP 使用同一后端；Action 写入开关与本开关独立。

配置 MCP 前先完成策略并验证。基础 tools 允许 list_tables、describe_table、query、raw_query、customer_scope、list_actions、describe_action、invoke_action；raw_query 绕过行字段策略且需要单独权限，customer_scope 仅适用于证券样例库，按用户需要选择。mcp_path 是地址路径段，admin 为保留名称。不要在没有用户需求时开放全量查询。


保存后重新 database.get 核对 revision 和目标字段。test_connection 检查保存配置下的数据库连接，不证明 OAuth 登录、所有业务 SQL 或数据库 MCP 均可用。管理地址的授权不能复用于数据库地址。


数据库 authentication 可设为 `{type:"local",label:"员工认证",employee_directory:false}`，由 DataScope 为本库模拟独立的员工账号认证；省略配置时也使用本库独立业务账号，不支持平台账号登录业务 MCP。通过 database.save 保存完整数据库配置及最新 revision，authentication 只能由系统管理员修改。authentication_revision 由服务端维护，不要自行设置或回退。每个数据库有各自 issuer，MCP 资源发现自动返回相应登录入口；账号通过 business_account.list/save 单独维护，不创建平台用户。企业认证提供方由全局系统设置维护；`authentication.access` 可为本库单独指定认证策略：`{id:"database-auth",name:"本库业务认证",mode:"NONE"|"ACCOUNT"|"OAUTH",provider_id:"提供方ID",permissions:["query"],business_user_id:0}`。NONE 不指定 provider_id；ACCOUNT 支持 BUSINESS_ACCOUNT / ENTERPRISE_ACCOUNT_API；OAUTH 支持 DEMO_OAUTH / ENTERPRISE_OAUTH。策略保存在本库 management/authentication.yml，未设置时沿用全局绑定。账号密码可经 `POST /auth/databases/<database_id>/token` 换取一小时有效的 Bearer Token。


## 网络数据库

支持 mysql、oceanbase（仅 MySQL 模式）、postgresql、oracle、dameng，创建时使用 `connection` 对象代替 `path`：host、username、可选 schema 和 allowed_schemas；port 可省略，自动采用对应默认端口；PG 还需 database，MySQL database 为可选默认库，Oracle 需 service_name。MySQL/OceanBase schema 与 database 相同。OceanBase 直连默认 2881，ODP 通常使用 2883；username 原样填写 user@tenant 或 user@tenant#cluster。密码可直接通过 args.password 传入，服务端加密保存；不要将密码放入 database 或 connection。旧 connection.password_env 继续兼容，必须为 DATASCOPE_DB_ 开头的大写变量名。两种密码来源二选一，禁止 DSN。MySQL/OceanBase/PG 默认 TLS verify-full，可信开发网络可显式 tls_mode=disable。

未保存连接测试：`datascope_inspect`，`{action:"test",args:{resourceType:"connection",database:{name,driver,connection},password:"实际密码"}}`，已登录成员可直接填写新服务器的地址、端口及数据库凭据，测试连接并登记到所属组织。已有数据源继续使用 database.test_connection。创建后仍需回读，所有表默认禁止、MCP 关闭。驱动和目标连接登记后固定，默认 Schema 和 allowed_schemas 可修改；保存策略需保留读取到的连接配置。

网络查询与权限 SQL使用受限 SELECT 子集。网络策略使用完整 Schema.表名，内部 main."Schema.表名" 映射到物理表；不支持的语法会拒绝，不能绕过改写执行原 SQL。详细范围见仓库 docs/databases.md。

## 自动侦查与人工映射

SQLite 创建时建立完整快照；网络源先登记 Schema 范围、再选表建立快照。新登记表默认禁止。管理 API 默认每 5 分钟自动检查结构变化；DISCOVERY_INTERVAL=0s 可关闭。扫描只读源库，不复制业务数据。表内容继续使用后台分页浏览。

- 读取：`datascope_query`，action=`get`，args=`{"resourceType":"discovery","database_id":"目标 ID"}`。返回数据库配置、discovery.tables 原始结构、annotations 人工覆盖和 reports 最近 20 次结构变化报告。
- 检查结构变化：`datascope_manage`，action=`refresh`，args=`{"resourceType":"discovery","database_id":"目标 ID"}`。需要 config.read + config.write；返回 discovery.pending 候选及 changes；没有确认前不改变结构或权限。扫描失败保留旧快照。
- 确认更新：`datascope_manage`，action=`apply`，args=`{"resourceType":"discovery","database_id":"目标 ID","id":"pending.id","revision":当前配置版本,"resolutions":[{"table":"表名","column":"字段名","follow_source":true}]}`。需要 config.read + config.write + policy.write。resolutions 可省略，默认保留人工说明；follow_source=true 对对应注释采用数据库新值。确认前必须向用户展示对比并获得确认；服务端重新检查源结构，拒绝过期候选。新增表关闭、字段白名单不自动扩张。
- 保存映射：`datascope_manage`，action=`save`，args=`{"resourceType":"annotation","database_id":"目标 ID","table":"物理表名","column":"物理字段名","revision":当前数据库版本,"annotation":{"display_name":"展示名称","comment":"人工说明"}}`。column 省略或为空表示表。comment=null 表示跟随源注释，comment="" 表示明确清空说明。需要 config.read + config.write；整项替换当前对象的映射，保留既有值时需带回 display_name 和 comment。

结构快照和人工覆盖不能通过 database.save 修改。扫描会保留人工覆盖，源注释变化导致冲突时展示旧值、新值和人工值；取消该项 comment 覆盖即可采用数据库新说明。扫描不自动修复行过滤 SQL 或业务工具，也不比较业务记录内容。


认证连接来源：`authentication.source` 为 `GLOBAL`（或省略）时引用全局提供方；为 `DATABASE` 时必须同时给出 `authentication.provider` 和 `authentication.access`，且 `access.provider_id` 与本库提供方 ID 一致。独立提供方字段与全局 AuthProvider 相同，支持 BUSINESS_ACCOUNT、DEMO_OAUTH、ENTERPRISE_ACCOUNT_API、ENTERPRISE_OAUTH，禁止 PLATFORM_ACCOUNT。无需认证时使用 GLOBAL 且省略 provider / provider_id。本库连接只保存在该库的 management/authentication.yml，失败不回退；企业密钥使用 DATASCOPE_AUTH_* 环境变量名。保存仍需要系统管理员和最新数据库版本。OAuth 资源发现自动发布最终选定的 issuer。

知识使用独立 knowledge_enabled 开关，统一控制 search_knowledge 和 read_knowledge 两个只读工具的发现与调用，不需要逐项加入 tools。显式 true/false 优先；旧配置缺少 knowledge_enabled 时，tools 中任一旧知识工具项兼容映射为开启，工作台保存 MCP 配置时清理旧项。search 的 keyword 可选，留空分页返回全部可读已发布条目；read 按精确 id 返回正文。知识 Prompts 已下线，视图 Resources 保留。

## 克隆配置

当前 database_id 是目标库。先调用 `datascope_inspect`，`action:"preview_clone_configuration"`，args 包含 `resourceType:"database"`、`database_id` 和 `clone:{source_database_id,scope:{tables:true,policies:true,actions:true,knowledge:true,authentication:false}}`。省略 scope 默认四项全部选择。返回覆盖摘要、issues、warnings、source_revision、target_revision、source_token、target_token、confirmation。展示摘要并得到用户确认；issues 非空不能执行。

确认后调用 `datascope_manage`，`action:"clone_configuration"`，使用相同 args.clone，补齐上述六个版本/确认字段及 `confirmed:true`。配置或目标结构变化需要重新预览。同名表配置覆盖、目标独有表保留；Actions 和知识整组替换，包含删除目标独有项。知识 ID 保留、归属改为目标库。保留目标连接/密码/密钥、ID/名称、账号、人员授权和身份绑定、MCP 与写入开关、审计和回执；不复制业务数据。静态依赖检查不证明 JavaScript / SQL 的业务兼容性。

认证配置为默认不选的独立范围 scope.authentication:true，仅系统管理员可预览和提交。复制认证方式及全局提供方引用或本库独立连接，环境变量密钥仅复制引用。保留目标业务能力、默认身份、账号、人员授权和身份绑定，认证版本递增使旧业务 Token 与待确认操作失效。未选择时保留目标认证。确认指纹包含解析后的认证策略、提供方及全局认证 revision；全局引用更新后必须重做预览。

## 多 Schema 范围与选表（更新）

MySQL、Oracle、PostgreSQL、达梦均支持同连接允许范围内的跨 Schema JOIN。connection.schema 可空，allowed_schemas 为明确的允许范围；MySQL database 是与 schema 相同的可选默认数据库；PG database 和 Oracle service_name 仍必填。没有默认 Schema 时必须使用完整表名。SQLite 保留单库行为。

- `datascope_query({action:"schemas",args:{resourceType:"database",database_id}})`：发现当前连接可见的 Schema，需 config.read。
- `datascope_query({action:"candidates",args:{resourceType:"discovery",database_id,query?,limit?,offset?}})`：只发现允许范围内的候选表，返回 items/total，不读取字段、不开放 MCP。
- `datascope_manage({action:"enroll",args:{resourceType:"discovery",database_id,revision,table_names:["SALES.ORDERS"]}})`：所选完整表名列表替换已登记表集合，需 config.read + policy.write。读取所选表字段、注释并确认 SELECT 权限，新表默认关闭。
- `database.update` 的 database 可包含完整 connection，只允许改变 schema、allowed_schemas（MySQL 同步 database）。主机、Service/PG database、账号和凭据保持固定。移除范围会移除该 Schema 的登记表和查询策略。

网络源创建时不读取所有字段；先登记范围、再选表登记和开放。网络策略使用完整 Schema.表名；内部 main."Schema.表名" 映射到对应物理表。raw_query 继续作为单独授权的高权限只读测试入口，绕过表开放、行字段访问策略，保留 Schema 范围和脱敏。

数据库说明：`database.update` 的 `database` 可仅传 `id`、当前 `revision` 以及 `description`（简介）或 `documentation`（Markdown 使用说明）。省略字段保留原值，空字符串清空。需 `config.read` 与 `config.write`，按配置版本检查冲突。字段保存在逐库 `management/database.yml`，面向本库使用者和业务 MCP 共享；完整说明通过 `datascope://database/<数据库 ID>/documentation` 资源按需读取。

功能组总开关：`datascope_manage({action:"set",args:{resourceType:"capability",database_id,capability:"actions"|"knowledge"|"views",enabled:true|false,revision}})`，与 Web 两处开关同源并立即生效。动作组需 action.write，原子调整 write_enabled 及三个动作工具；知识需 knowledge.write 或 mcp.write；视图需 view.write 或 mcp.write。网络动作首次开启可另传 database:{id,revision,write_connection} 与 write_password。操作只调整一组开关，不覆盖定义和发布状态；旧 revision 拒绝。
