#!/bin/bash
# Read-only inventory of GitHub releases with a retention suggestion per ID.
# It deliberately has no delete mode: releases, drafts, tags and assets are
# only removed by a maintainer, by hand, after reviewing this list.
# Usage: cleanup-releases.sh [owner/repo]
set -euo pipefail

[ "$#" -le 1 ] && [[ "${1:-owner/repo}" == */* ]] || { echo "usage: $0 [owner/repo]" >&2; exit 2; }
REPO=${1:-hzhan516/medmemo}

LISTING=$(gh api "repos/$REPO/releases?per_page=100" --paginate \
    --jq '.[] | {id, tag_name, draft, prerelease, created_at, assets: [.assets[].name]}') \
    || { echo "ERROR: release listing is incomplete; no suggestions" >&2; exit 1; }

printf 'id\ttag\tstate\tcreated\tassets\tsuggestion\n'
jq -rs '
    (group_by(.tag_name) | map({key: .[0].tag_name, value: length}) | from_entries) as $count
    | sort_by(.tag_name, .id)[]
    | [ .id, .tag_name,
        (if .draft then "draft" elif .prerelease then "prerelease" else "published" end),
        .created_at, (.assets | join(",")),
        (if $count[.tag_name] > 1 then "keep: review duplicate tag (drafts may hold different platforms)"
         elif .draft then "keep: review draft"
         else "keep" end)
      ] | @tsv
' <<< "$LISTING"
