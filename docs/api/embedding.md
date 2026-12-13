# Embedding API

> 🌐 [中文版本](../i18n/zh-Hans-CN/api/embedding.md)

This document describes the Wails bindings for the two optional local models. Both are off by default.

| ID | Model | Size | License | Effect when enabled |
|----|-------|------|---------|---------------------|
| `semantic` | `bge-small-zh-v1.5` (int8) | 25 MB | MIT | Semantic recall of memories and knowledge |
| `reranker` | `mmarco-mMiniLMv2-L12-H384-v1` (int8) | 130 MB | Apache-2.0 | Reorders the top 10 knowledge results |

---

## DTOs

```go
type OptionalModelStatus struct {
    ID          string `json:"id"`          // "semantic" | "reranker"
    Enabled     bool   `json:"enabled"`
    Installed   bool   `json:"installed"`
    Ready       bool   `json:"ready"`
    Downloading bool   `json:"downloading"`
    DoneBytes   int64  `json:"done_bytes"`
    TotalBytes  int64  `json:"total_bytes"`
    Error       string `json:"error"`
}
```

---

## Methods

### `GetOptionalModels() ([]OptionalModelStatus, error)`

Returns both models with their switch, download progress, and last error.

### `SetOptionalModelEnabled(id string, enabled bool) error`

Saves the choice. Enabling downloads missing files in the background (pinned revision, SHA-256 verified, resumable) and loads the model; enabling `semantic` then vectorises existing memories and knowledge. Disabling stops the download and switches the capability off; downloaded files are kept.

Files come from `https://huggingface.co` unless `model_download_base_url` (or `MEDMEMO_MODEL_DOWNLOAD_URL`) points to a mirror. An interrupted download continues at the next start.

---

*Last updated: 2026-12-12*
