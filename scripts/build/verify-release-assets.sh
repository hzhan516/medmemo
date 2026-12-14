#!/bin/bash
# Release asset whitelist verification.
# Usage: ./scripts/build/verify-release-assets.sh <directory> <version>
#
# Allowed release asset patterns are defined in scripts/build/release-assets-manifest.json
# and substituted with the provided version (required: the caller decides which version it expects).
#
# Any other file in the directory causes a non-zero exit.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MANIFEST="$SCRIPT_DIR/release-assets-manifest.json"

DIR="${1:-release-assets}"
VERSION="${2:-}"

if [ ! -d "$DIR" ]; then
    echo "ERROR: directory not found: $DIR"
    exit 1
fi

if [ -z "$(ls -A "$DIR")" ]; then
    echo "ERROR: release asset directory is empty: $DIR"
    exit 1
fi

if [ ! -f "$MANIFEST" ]; then
    echo "ERROR: release asset manifest not found: $MANIFEST"
    exit 1
fi

if ! command -v jq &>/dev/null; then
    echo "ERROR: jq is required"
    exit 1
fi

# 版本必须由调用方给出：从待校验的文件名反推，任何版本的资产都能“自证”通过。
if [ -z "$VERSION" ]; then
    echo "ERROR: usage: $0 <directory> <version>"
    exit 1
fi

# 构建白名单（checksums.txt + manifest 中替换 ${VERSION} 后的名称）
WHITELIST=("checksums.txt")
while IFS= read -r name_template; do
    name="${name_template/\$\{VERSION\}/$VERSION}"
    WHITELIST+=("$name")
done < <(jq -r '.assets[].name' "$MANIFEST")

EXIT_CODE=0

shopt -s nullglob
for path in "$DIR"/*; do
    if [ ! -f "$path" ]; then
        echo "ERROR: non-file entry is not allowed as a release asset: $path"
        EXIT_CODE=1
        continue
    fi

    name=$(basename "$path")
    found=false
    for allowed in "${WHITELIST[@]}"; do
        if [ "$name" = "$allowed" ]; then
            found=true
            break
        fi
    done

    if [ "$found" = "true" ]; then
        echo "OK: $name"
    else
        echo "ERROR: disallowed release asset: $name"
        EXIT_CODE=1
    fi
done

if [ "$EXIT_CODE" -ne 0 ]; then
    echo "ERROR: release asset whitelist check failed for $DIR"
    exit 1
fi

EXPECTED_COUNT=$((${#WHITELIST[@]}))
ACTUAL_COUNT=$(find "$DIR" -maxdepth 1 -type f | wc -l)
if [ "$ACTUAL_COUNT" -ne "$EXPECTED_COUNT" ]; then
    echo "ERROR: release asset count mismatch: expected $EXPECTED_COUNT, found $ACTUAL_COUNT"
    exit 1
fi

# checksums.txt 必须恰好覆盖每个安装包一次，否则 sha256sum -c 会静默漏检。
LISTED=$(sed -nE 's/^[0-9a-f]{64} [ *]([A-Za-z0-9._-]+)$/\1/p' "$DIR/checksums.txt" | sort)
EXPECTED=$(printf '%s\n' "${WHITELIST[@]:1}" | sort)
if [ "$LISTED" != "$EXPECTED" ] || [ "$(wc -l < "$DIR/checksums.txt")" -ne "$((EXPECTED_COUNT - 1))" ]; then
    echo "ERROR: checksums.txt must list every installer exactly once"
    exit 1
fi
if ! (cd "$DIR" && sha256sum --strict --quiet -c checksums.txt); then
    echo "ERROR: checksum mismatch in $DIR"
    exit 1
fi

echo "OK: all release assets in $DIR match the whitelist (version=$VERSION)"
