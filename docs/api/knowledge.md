# Knowledge API

> 🌐 [中文版本](../i18n/zh-Hans-CN/api/knowledge.md)

This document describes Wails bindings for local knowledge document import and management.

---

## Methods

### `SelectKnowledgeFiles() ([]string, error)`

Opens a native multi-file picker. Cancelling returns an empty list.

### `QueueKnowledgeImports(paths []string) []ImportKnowledgeResponse`

Queues each file (`.md`, `.markdown`, `.jsonl`, at most 100 MB). A file that cannot be queued is reported in its own entry with an empty `job_id`; the others continue. Imports run one at a time and resume after a restart from the last stored batch. A file that changed since it was queued fails.

### `ListKnowledgeImports() ([]ImportKnowledgeResponse, error)`

Returns the 50 most recent import jobs with their progress.

### `CancelKnowledgeImport(jobID string) error`

Cancels a queued or running job and removes what it had indexed.

#### `ImportKnowledgeResponse`

| Field | Type | Description |
|-------|------|:------------|
| `job_id` | `string` | Import job ID |
| `file_name` | `string` | Source file name |
| `status` | `string` | `pending` (queued or running), `indexed`, `indexed_vector_unavailable`, `error`, `cancelled` |
| `total` | `int` | Chunks to index |
| `processed` | `int` | Chunks indexed |
| `error` | `string` | Error message if failed |

---

### `ListKnowledgeDocuments() ([]KnowledgeDocumentDTO, error)`

Returns imported knowledge documents.

#### `KnowledgeDocumentDTO`

| Field | Type | Description |
|-------|------|:------------|
| `id` | `string` | Document ID |
| `title` | `string` | Document title |
| `source` | `string` | Source type |
| `citation` | `string` | Citation string |
| `url` | `string` | Optional source URL |
| `language` | `string` | Document language |
| `checksum` | `string` | Content checksum |
| `created_at` | `int64` | Creation timestamp (ms) |
| `updated_at` | `int64` | Last update timestamp (ms) |

---

### `DeleteKnowledgeDocument(id string) error`

Deletes an imported knowledge document and its indexed chunks.

---

*Last updated: 2026-12-12*
