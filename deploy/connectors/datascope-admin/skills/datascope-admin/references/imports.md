# 本机文件与逐库导入任务

## 从文件创建数据源

调用 `datascope_manage` 的 `database.import_file`，需要是目标空间成员，可选 organization_id 和 request_id。客户端从用户选定的文件读取字节，编码为无换行的标准 Base64 后传入 `content_base64`。文件内容可由客户端代码直接传给工具，无需粘贴到聊天。原文件最多 20 MiB。format 支持 `csv`、`tsv`、`xlsx`、`json`、`jsonl`、`ndjson`、`jsonld`、`sqlite`。XLSX 的每个非空可见工作表按原名建表，首个非空行为表头，单元格按显示文本保存。CSV 和 TSV 首行是表头，分别使用逗号和制表符。JSON 支持单个对象或对象数组；JSONL 和 NDJSON 每行一个对象；JSON-LD 支持节点对象、对象数组及顶层 `@graph` 数组。JSON 系列格式将顶层字段作为 data 表的列，缺失值为 NULL，嵌套对象和数组保留为 JSON 文本，不加载远程上下文。文本文件使用 UTF-8。CSV 使用 UTF-8，第一行是列名，列名唯一。导入后表名为 `data`，各列为文本。SQLite 使用已写回磁盘的完整数据库文件。

例如，CSV 内容为 `id`、换行、`1`、换行时，调用参数为

```json
{"action":"import_file","args":{"resourceType":"database","name":"CSV 导入测试","format":"csv","content_base64":"aWQKMQo="}}
```

SQLite 使用相同字段，`format` 填 `sqlite`。例如，在已经连好管理 MCP 的 Node.js 客户端中直接上传磁盘文件：

```js
import { readFile } from "node:fs/promises";

const file = await readFile(localFilePath);
const result = await client.callTool({
  name: "datascope_manage",
  arguments: {
    action: "import_file",
    args: { resourceType: "database", name: "库存副本", format: "sqlite", content_base64: file.toString("base64") }
  }
});
```

成功时返回含 `id` 和结构发现结果的数据库配置。使用 `database.get` 回读。对于超时或断线，先用 `database.list` 核对是否已创建，再决定是否重试。若网关返回 HTTP 413，检查原文件大小，以及管理 MCP 路径的请求体上限。20 MiB 文件经 Base64 编码后的请求约为 26.7 MiB。

## 管理逐库外部来源

以下动作都在目标数据库的 `database_id` 下执行，需要该库的 `config.read` 和 `source.write`。连接或任务首次保存时 `revision` 为 0，后续保存使用最新返回的对象版本。

| 工具 | 资源与动作 | `database_id` 以外的参数 |
| --- | --- | --- |
| `datascope_query` | `data_source.list` | 返回连接、任务及最近 100 条运行记录 |
| `datascope_manage` | `source_connection.save` | `source_connection`，网络连接可传 `password`，编辑时省略以沿用密码 |
| `datascope_inspect` | `source_connection.inspect` | 已保存连接的 `id` 或候选 `source_connection`，可传 `password`，指定 `table` 查看字段，省略时列出表 |
| `datascope_manage` | `source_connection.delete` | 连接 `id`，先解除任务对它的引用 |
| `datascope_manage` | `import_task.save` | `import_task` 包含 `id`、`name`、`script` 和 `schedule`。在 `sources` 列出脚本使用的来源连接 ID |
| `datascope_manage` | `import_task.trial`、`import_task.run` | 任务 `id` 和可选的 `parameters` 对象，返回运行记录 |
| `datascope_query` | `import_run.get` | 运行记录的 `id`，返回状态、行数、日志和错误 |
| `datascope_manage` | `import_run.stop` | 正在执行的运行记录 `id` |
| `datascope_manage` | `import_task.delete` | 任务 `id` |

用 `datascope_describe({"tool":"datascope_manage","resourceType":"import_task","action":"save"})` 查看任务和调度字段。手动任务设置 `schedule: {"mode":"manual"}`。试运行也会生成运行记录，目标事务回滚。正式运行提交目标数据并推进检查点。启动后用返回的运行 ID 查询最终状态，避免重复启动。
