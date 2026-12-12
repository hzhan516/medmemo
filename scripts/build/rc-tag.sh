#!/bin/bash
# RC tags are allocated from the remote and only pushed once all builds passed,
# so a failed run leaves no tag behind. Run inside a clone of the repository.
#   rc-tag.sh next    <base-version> <sha>   print vX.Y.Z-rc.N for this commit
#   rc-tag.sh publish <tag> <sha>            push the tag, never move it
set -euo pipefail

fail() { echo "ERROR: $*" >&2; exit 1; }

next() {
    local base=$1 sha=$2 refs
    # A failed query must not be read as "no tags yet".
    refs=$(git ls-remote --tags origin "v${base}-rc.*") || fail "cannot list remote tags"
    awk -v prefix="refs/tags/v${base}-rc." -v sha="$sha" -v base="$base" '
        {
            ref = $2; sub(/\^\{\}$/, "", ref)
            n = substr(ref, length(prefix) + 1)
            if (index(ref, prefix) != 1 || n !~ /^[1-9][0-9]*$/) next
            if (n + 0 > max) max = n + 0
            if ($1 == sha && n + 0 > own) own = n + 0
        }
        END { printf "v%s-rc.%d\n", base, own ? own : max + 1 }
    ' <<< "$refs"
}

remote_commit() {
    local refs
    refs=$(git ls-remote --tags origin "refs/tags/$1" "refs/tags/$1^{}") || fail "cannot read remote tag $1"
    # The peeled ^{} line sorts last and wins for annotated tags.
    sort -k2 <<< "$refs" | awk 'END { print $1 }'
}

publish() {
    local tag=$1 sha=$2 existing
    [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-rc\.[1-9][0-9]*$ ]] || fail "not an RC tag: $tag"
    existing=$(remote_commit "$tag")
    if [ -z "$existing" ]; then
        git push -q origin "$sha:refs/tags/$tag" || fail "cannot push $tag"
    elif [ "$existing" != "$sha" ]; then
        fail "$tag already names $existing, not $sha"
    fi
}

case "${1:-}" in
    next) next "$2" "$3" ;;
    publish) publish "$2" "$3" ;;
    *) fail "usage: $0 next|publish ..." ;;
esac
