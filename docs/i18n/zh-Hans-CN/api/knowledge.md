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

### `ExportKnowledge() (string, error)`

选择保存位置后，把全部文档、片段和向量写成 JSON（`format: "medmemo-knowledge"`，`version: 1`）。文件不加密（权限 `0600`）。返回路径；取消时返回 `""`。

---

### `CreateKnowledgeSnapshot(note string) (KnowledgeSnapshotDTO, error)` · `ListKnowledgeSnapshots()` · `DeleteKnowledgeSnapshot(id string) error`

快照与导出内容相同，存放在加密数据库内。之后删除的文档仍保留在快照中，直到删除快照或快照过期：超过记忆回收站保留期（默认 30 天）的快照会自动删除。`KnowledgeSnapshotDTO`：`id`、`note`、`documents`（篇数）、`created_at`（毫秒）。

---

### `RestoreKnowledgeSnapshot(id string) error`

先把当前状态存为新快照，再在一个事务中整体替换知识库。有未完成的导入时拒绝。缺失的向量随后补建。

---

### `RebuildKnowledgeIndex() (int, error)`

重新计算关键词词项；向量模型启用时同时重建向量，返回片段数。全部算完并核对之前不做任何改动；之后按批换入，每个片段的新索引一次换完，检索和保存照常进行。计算失败时保留旧索引。

---

### `SearchKnowledge(expression string) ([]KnowledgeHitDTO, error)`

对片段正文做布尔与短语检索，按 BM25 排序，最多返回 20 条。`AND`、`OR`、`NOT` 须大写；相邻的词视为 `AND`；`"短语"` 按原文匹配。优先级 `NOT` > `AND` > `OR`（不支持括号），每个 `OR` 分支都要有一个不带 `NOT` 的词。匹配不区分大小写。写法错误时返回包含 `invalid search expression` 的错误。聊天中的召回不受此语法影响。`KnowledgeHitDTO`：`document_id`、`chunk_id`、`title`、`snippet`。

---

*最后更新：2026-12-13*
