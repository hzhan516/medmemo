#!/bin/bash
# download-model.sh — 下载随安装包分发的 NER 模型（脱敏用）。
# 用法: ./scripts/build/download-model.sh
# 环境变量: OUTPUT_DIR（安装目录）、MODEL_BASE_URL（镜像源，内容由 SHA-256 校验）
#
# 模型: Davlan/distilbert-base-multilingual-cased-ner-hrl (AFL-3.0) 的 int8 ONNX 导出版。

set -euo pipefail

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
OUTPUT_DIR="${OUTPUT_DIR:-${PROJECT_ROOT}/resources/models/distilbert-ner}"
MODEL_BASE_URL="${MODEL_BASE_URL:-https://huggingface.co}"
REVISION="Xenova/distilbert-base-multilingual-cased-ner-hrl/resolve/c2a4dbf593c57f47004c5bc2d3770d311aee9c43"

sha256_of() {
    if command -v sha256sum &>/dev/null; then
        sha256sum "$1" | awk '{print $1}'
    else
        shasum -a 256 "$1" | awk '{print $1}'
    fi
}

# fetch <仓库内路径> <本地文件名> <sha256>
fetch() {
    local target="${OUTPUT_DIR}/$2"
    if [ -f "$target" ] && [ "$(sha256_of "$target")" = "$3" ]; then
        echo "$2 is up to date"
        return
    fi
    echo "Downloading $2..."
    curl -fL --retry 3 -C - -o "${target}.partial" "${MODEL_BASE_URL}/${REVISION}/$1"
    if [ "$(sha256_of "${target}.partial")" != "$3" ]; then
        rm -f "${target}.partial"
        echo "Error: checksum mismatch for $2" >&2
        exit 1
    fi
    mv "${target}.partial" "$target"
}

mkdir -p "$OUTPUT_DIR"
fetch onnx/model_quantized.onnx model.onnx 24a0b98f4dd4cd92842f5a541272f86f760225a64a29928eddef14bdb2edb986
fetch tokenizer.json tokenizer.json bf1b59b7b11c95f194f51708d918eea378e09d05f84c0e1656dc5180e8117088
fetch config.json config.json 38847be4dc6699b1218a749ed69f888c2ccc7b4deba98e3c4a1cac8cb34d54c8
# 应用加载时据此复核模型完整性
echo "$(sha256_of "${OUTPUT_DIR}/model.onnx")  model.onnx" > "${OUTPUT_DIR}/model.onnx.sha256"
echo "NER model ready at ${OUTPUT_DIR}"
