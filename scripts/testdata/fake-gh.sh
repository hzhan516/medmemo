#!/bin/bash
# Offline stand-in for `gh api`: serves $FAKE_GH_DIR/<path with / as __>.
echo "$*" >> "$FAKE_GH_DIR/calls.log"
[ "$1" = api ] || { echo "fake gh: unsupported command: $1" >&2; exit 1; }
shift
filter="" path=""
while [ $# -gt 0 ]; do
    case $1 in
        --jq) filter=$2; shift 2 ;;
        -H|-X|--method|-f|-F) shift 2 ;;
        --paginate|--slurp) shift ;;
        *) path=$1; shift ;;
    esac
done
file="$FAKE_GH_DIR/$(printf %s "$path" | sed 's/?.*//; s#/#__#g')"
[ -f "$file" ] || { echo "fake gh: 404 $path" >&2; exit 1; }
if [ -n "$filter" ]; then jq -r "$filter" "$file"; else cat "$file"; fi
