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

### `ExportKnowledge() (string, error)`

Asks where to save, then writes every document, chunk and vector as JSON (`format: "medmemo-knowledge"`, `version: 1`). The file is not encrypted (mode `0600`). Returns the path, or `""` if cancelled.

---

### `CreateKnowledgeSnapshot(note string) (KnowledgeSnapshotDTO, error)` · `ListKnowledgeSnapshots()` · `DeleteKnowledgeSnapshot(id string) error`

A snapshot is the same content as an export, stored inside the encrypted database. It keeps documents deleted later, until the snapshot is deleted or expires: snapshots are removed after the memory recycle bin retention period (default 30 days). `KnowledgeSnapshotDTO`: `id`, `note`, `documents` (count), `created_at` (ms).

---

### `RestoreKnowledgeSnapshot(id string) error`

Replaces the knowledge base in one transaction, after saving the current state as a new snapshot. Refused while an import is pending. Missing vectors are rebuilt afterwards.

---

### `RebuildKnowledgeIndex() (int, error)`

Recomputes keyword terms and, when the embedding model is enabled, vectors; returns the chunk count. Nothing changes until everything is computed and checked; the new index is then swapped in batches, each chunk at once, so search and saving keep working. If computing fails the old index stays.

---

### `SearchKnowledge(expression string) ([]KnowledgeHitDTO, error)`

Boolean and phrase search over chunk text, at most 20 hits ranked by BM25. `AND`, `OR`, `NOT` must be upper case; adjacent words mean `AND`; `"a phrase"` matches literally. Precedence is `NOT` > `AND` > `OR` (no parentheses), and every `OR` alternative needs a term without `NOT`. Matching ignores letter case. A malformed expression returns an error containing `invalid search expression`. Chat recall is not affected by this syntax. `KnowledgeHitDTO`: `document_id`, `chunk_id`, `title`, `snippet`.

---

*Last updated: 2026-12-13*
