# Embedding API

> 🌐 [English Version](../../../api/embedding.md)

本文档描述两个可选本地模型的 Wails 绑定方法。两者默认关闭。

| ID | 模型 | 大小 | 许可 | 启用后的作用 |
|----|------|------|------|--------------|
| `semantic` | `bge-small-zh-v1.5`（int8） | 25 MB | MIT | 记忆与知识的语义召回 |
| `reranker` | `mmarco-mMiniLMv2-L12-H384-v1`（int8） | 130 MB | Apache-2.0 | 对知识检索前 10 条重排 |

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

## 方法

### `GetOptionalModels() ([]OptionalModelStatus, error)`

返回两个模型的开关状态、下载进度和最近一次错误。

### `SetOptionalModelEnabled(id string, enabled bool) error`

保存用户选择。启用时在后台下载缺失文件（固定版本、SHA-256 校验、断点续传）并加载模型；启用 `semantic` 后还会为已有记忆和知识补建向量。关闭时停止下载并停用能力，已下载文件保留。

默认从 `https://huggingface.co` 下载，可用 `model_download_base_url`（或 `MEDMEMO_MODEL_DOWNLOAD_URL`）指向镜像站。中断的下载在下次启动时继续。

---

*最后更新: 2026-12-12*
