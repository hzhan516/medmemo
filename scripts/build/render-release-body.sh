#!/bin/bash
# Release page text: user-facing notes first, process evidence (stdin) last.
# Links are pinned to the tag so the page keeps matching the released files.
# Usage: render-release-body.sh <owner/repo> <tag> < evidence-lines
set -euo pipefail

REPO=${1:?owner/repo}
TAG=${2:?tag}
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# Rehearsal tags carry no notes of their own; they rehearse the product version.
VERSION="v$(jq -r '.info.productVersion' "$ROOT/wails.json")"
NOTES="docs/release-notes/$VERSION.md"
BASE="https://github.com/$REPO/blob/$TAG"

[ -f "$ROOT/$NOTES" ] || { echo "ERROR: release notes not found: $NOTES" >&2; exit 1; }
sed "s#](\.\./#]($BASE/docs/#g" "$ROOT/$NOTES"
printf '\n### Links\n\n'
printf -- '- [Release notes](%s/%s)\n' "$BASE" "$NOTES"
printf -- '- [简体中文发布说明](%s/docs/i18n/zh-Hans-CN/release-notes/%s.md)\n' "$BASE" "$VERSION"
printf '\n---\n\n### Release process evidence\n\n'
cat
