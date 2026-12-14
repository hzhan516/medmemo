#!/bin/bash
# GitHub release lookups that also work for drafts: the by-tag endpoints only
# serve published releases, so drafts are located by listing and addressed by ID.
#   release-api.sh release-id  <owner/repo> <tag>   exit 3 = none, 1 = ambiguous or unreadable
#   release-api.sh resolve-tag <owner/repo> <tag>   commit SHA behind the tag
#   release-api.sh download    <owner/repo> <release-id> <dir>
set -euo pipefail

fail() { echo "ERROR: $*" >&2; exit 1; }

release_id() {
    local repo=$1 tag=$2 listing ids
    listing=$(gh api "repos/$repo/releases?per_page=100" --paginate --jq '.[] | {id, tag_name}') \
        || fail "cannot list releases of $repo"
    ids=$(jq -r --arg tag "$tag" 'select(.tag_name == $tag) | .id' <<< "$listing")
    [ -n "$ids" ] || { echo "no release for $tag" >&2; exit 3; }
    [ "$(wc -l <<< "$ids")" -eq 1 ] || fail "several releases for $tag: $(tr '\n' ' ' <<< "$ids")"
    echo "$ids"
}

resolve_tag() {
    local repo=$1 tag=$2 type sha object
    object=$(gh api "repos/$repo/git/ref/tags/$tag" --jq '.object.type + " " + .object.sha') \
        || fail "cannot read tag $tag"
    read -r type sha <<< "$object"
    while [ "$type" = tag ]; do
        object=$(gh api "repos/$repo/git/tags/$sha" --jq '.object.type + " " + .object.sha') \
            || fail "cannot read annotated tag $tag"
        read -r type sha <<< "$object"
    done
    [ "$type" = commit ] || fail "tag $tag does not point to a commit"
    echo "$sha"
}

download() {
    local repo=$1 id=$2 dir=$3 assets asset_id name
    mkdir -p "$dir"
    assets=$(gh api "repos/$repo/releases/$id/assets?per_page=100" --paginate --jq '.[] | "\(.id) \(.name)"') \
        || fail "cannot list assets of release $id"
    [ -n "$assets" ] || fail "release $id has no assets"
    while read -r asset_id name; do
        [[ "$name" =~ ^[A-Za-z0-9_][A-Za-z0-9._-]*$ ]] || fail "unsafe asset name: $name"
        [ ! -e "$dir/$name" ] || fail "duplicate asset name: $name"
        gh api -H 'Accept: application/octet-stream' "repos/$repo/releases/assets/$asset_id" > "$dir/$name" \
            || fail "cannot download $name"
    done <<< "$assets"
}

case "${1:-}" in
    release-id) release_id "$2" "$3" ;;
    resolve-tag) resolve_tag "$2" "$3" ;;
    download) download "$2" "$3" "$4" ;;
    *) fail "usage: $0 release-id|resolve-tag|download ..." ;;
esac
