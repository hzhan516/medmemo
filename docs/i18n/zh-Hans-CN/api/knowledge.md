# 知识库 API

> 🌐 [English Version](../../../api/knowledge.md)

本文档描述本地知识文档导入与管理相关的 Wails 绑定方法。

---

## 方法

### `SelectKnowledgeFiles() ([]string, error)`

打开原生多选文件对话框。用户取消时返回空列表。

### `QueueKnowledgeImports(paths []string) []ImportKnowledgeResponse`

把每个文件（`.md`、`.markdown`、`.jsonl`，不超过 100 MB）加入队列。无法入队的文件单独返回一条 `job_id` 为空的结果，其余继续。导入逐个执行，应用重启后从最后一批已保存的位置续传。排队后内容发生变化的文件会失败。

### `ListKnowledgeImports() ([]ImportKnowledgeResponse, error)`

返回最近 50 个导入任务及其进度。

### `CancelKnowledgeImport(jobID string) error`

取消排队中或执行中的任务，并删除已写入的索引。

#### `ImportKnowledgeResponse`

| 字段 | 类型 | 说明 |
|------|------|:----|
| `job_id` | `string` | 导入任务 ID |
| `file_name` | `string` | 来源文件名 |
| `status` | `string` | `pending`（排队或执行中）、`indexed`、`indexed_vector_unavailable`、`error`、`cancelled` |
| `total` | `int` | 待索引分块数 |
| `processed` | `int` | 已索引分块数 |
| `error` | `string` | 失败时的错误信息 |

---

### `ListKnowledgeDocuments() ([]KnowledgeDocumentDTO, error)`

返回已导入的知识文档列表。

#### `KnowledgeDocumentDTO`

| 字段 | 类型 | 说明 |
|------|------|:----|
| `id` | `string` | 文档 ID |
| `title` | `string` | 文档标题 |
| `source` | `string` | 来源类型 |
| `citation` | `string` | 引用字符串 |
| `url` | `string` | 可选来源 URL |
| `language` | `string` | 文档语言 |
| `checksum` | `string` | 内容校验和 |
| `created_at` | `int64` | 创建时间戳（毫秒） |
| `updated_at` | `int64` | 最后更新时间戳（毫秒） |

---

### `DeleteKnowledgeDocument(id string) error`

删除已导入知识文档及其索引分块。

---

*最后更新：2026-12-12*
