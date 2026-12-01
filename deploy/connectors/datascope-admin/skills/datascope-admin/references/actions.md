# 业务 Action

先用 datascope_query 的 database.get 读取当前配置和 revision。Action 共有 name、title、description、confirm、parameters、script 六个基础字段，可选 view_id 关联本库已发布视图，保存于 database.actions。编写脚本、write_enabled、write_connection 和写入密码需要 action.write；mcp.write 无法代替。

- 列出动作：`datascope_query({action:"list",args:{resourceType:"action",database_id}})`，对应 list_actions。查看单个动作：`datascope_query({action:"describe",args:{resourceType:"action",database_id,name}})`，对应 describe_action(name)。需要 action.write，返回与业务 MCP 相同格式的元数据，不包含脚本。MCP 或写入关闭时仍可查看。
- 保存：`datascope_manage({action:"save",args:{resourceType:"action",database_id,database,write_password?}})`。仅修改 actions、action_libraries、write_enabled、write_connection，保留其他配置。公共库使用 `{name,title,description,script}`，通过 `const { fn } = require("./库名称")` 引用，库内用 `exports.fn` 或 `module.exports` 导出；不增加 uses 字段。action_libraries 省略时保留现有库，显式空数组表示清空；存在引用时拒绝删除。网络写账号必须与查询账号指向同一库和 schema。write_password 直接加密保存，不能写进配置 JSON；已有密码留空保留。
- 试运行：`datascope_inspect({action:"try",args:{resourceType:"action",database_id,name,arguments,request_id,business_user_id}})`。需要 action.write 和 impersonate；始终回滚，显示 SQL 和结果。修改后先保存再试运行。
- 对业务 MCP 开放 list_actions / describe_action / invoke_action 另用 mcp.save；给空间业务账号授予数据源 action 能力使用 business_grant.save。不要自动扩大现有授权。

script 定义 `function main(params,context)`；`context.userId` 是可信业务身份，`context.databaseId` 是当前库，`context.now` 是固定时间。`const conn=db.session()` 绑定当前库，显式填写当前库 ID 也可使用，其他库暂未开放。`conn.query/queryOne` 执行 SELECT，`conn.update` 执行 INSERT/UPDATE/DELETE 并返回 `{rowsAffected,lastInsertId}`。SQL 必须是直接调用中的静态字符串，用 `:name`+对象或 `?`+数组绑定参数。Action 不自动继承普通查询策略，脚本须显式检查业务权限；没有新的 my.* API。UPDATE/DELETE 必须有 WHERE，建议附归属和状态条件并检查 rowsAffected。未捕获异常、SQL 错误、超时回滚；捕获 SQL 错误仍不能提交，不能手动 commit。金额用整数分，BIGINT/DECIMAL 为字符串。旧 run、ESM 和标签模板脚本保留兼容；新 main 使用 CommonJS，不能混用。

业务调用使用 invoke_action 的 name、arguments、request_id。confirm:true 先完整执行并回滚，返回预览和 confirmation_url。模型只能展示预览/链接，由同一业务账号本人打开确认页登录并确认；管理 MCP 不能代替人工确认。确认后用相同 request_id 调用 invoke_action，指定 result_only:true 只读获取回执；没有回执返回 unknown，绝不再次执行。结果未知时先核对审计及业务记录，绝不盲目换 ID 重试。回执只在 MCP 运行实例内存中保留，重启清空，独立实例不共享；API 确认页通过本地 Unix socket 访问同一实例，不提供跨重启幂等。
