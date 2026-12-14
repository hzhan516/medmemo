# Embedding API

> 🌐 [中文版本](../i18n/zh-Hans-CN/api/embedding.md)

This document describes the Wails bindings for the two optional local models. Both are off by default.

| ID | Model | Size | License | Effect when enabled |
|----|-------|------|---------|---------------------|
| `semantic` | `bge-small-zh-v1.5` (int8) | 23 MB | MIT | Semantic recall of memories and knowledge |
| `reranker` | `mmarco-mMiniLMv2-L12-H384-v1` (int8) | 129 MB | Apache-2.0 | Reorders the top 10 knowledge results |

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

The source is chosen in settings or with `MEDMEMO_MODEL_DOWNLOAD_URL`. An interrupted download continues at the next start.


### `GetModelDownloadSource() (string, error)`

Returns the base URL the optional models are downloaded from.

### `SetModelDownloadSource(address string) error`

Saves a new source (plain `https` address; empty restores `https://huggingface.co`). Running and failed downloads restart from it. The settings page offers the official source, `https://hf-mirror.com` (third party) and a custom address.
---

*Last updated: 2026-12-12*
