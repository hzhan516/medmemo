#!/bin/bash
# The user manual shipped inside every installer. Paths mirror the repository so
# that relative links between the documents keep working.
set -euo pipefail

TARGET_DIR="${1:?target directory required}"
ZH="docs/i18n/zh-Hans-CN"

rm -rf "$TARGET_DIR"
mkdir -p "$TARGET_DIR"
for path in LICENSE CHANGELOG.md THIRD_PARTY_LICENSES.md \
  docs/user-guide docs/SECURITY.md docs/api/auth.md docs/api/provider.md docs/api/_generated/core-types.md \
  "$ZH/user-guide" "$ZH/CHANGELOG.md" "$ZH/THIRD_PARTY_LICENSES.md" "$ZH/SECURITY.md" "$ZH/api/auth.md" "$ZH/api/provider.md"; do
  mkdir -p "$TARGET_DIR/$(dirname "$path")"
  cp -R "$path" "$TARGET_DIR/$path"
done
