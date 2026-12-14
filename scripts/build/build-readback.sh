#!/usr/bin/env bash
# Build the old-release readers used by the protected rollback.
#
# Each reader is the unmodified source of a pinned tag plus one driver file.
# Usage: build-readback.sh [output dir] [driver]
# Defaults: resources/readback/<goos> and scripts/readback/main.go.txt. Tests pass
# another driver to write synthetic data through the old releases.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
out="${1:-$root/resources/readback/$(go env GOOS)}"
driver="$(realpath "${2:-$root/scripts/readback/main.go.txt}")"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# tag commit schema; keep in step with pinnedReaders in internal/infrastructure/recovery
readers=(
  "v1.1.3 ccbc31e197d4b26933b926f584ed2f47947deb08 10"
  "v1.1.10-rc.13 b1e7a763cdaad2d16271dde627ec8ad75fc8afb2 15"
)

mkdir -p "$out"
# go build runs inside each tag's source tree, so a relative path would end up there
out="$(cd "$out" && pwd)"
ldflags=""
# the reader starts with an empty environment, so it cannot rely on MinGW DLLs from PATH
[[ "$(go env GOOS)" == "windows" ]] && ldflags="-linkmode external -extldflags -static"
entries=()
for reader in "${readers[@]}"; do
  read -r tag commit schema <<<"$reader"
  # release jobs use shallow clones, which carry no old tags
  git -C "$root" rev-parse -q --verify "refs/tags/$tag" >/dev/null ||
    git -C "$root" fetch --depth 1 origin "refs/tags/$tag:refs/tags/$tag"
  actual="$(git -C "$root" rev-parse "refs/tags/$tag^{commit}")"
  if [[ "$actual" != "$commit" ]]; then
    echo "tag $tag points at $actual, expected $commit" >&2
    exit 1
  fi
  src="$work/$tag"
  mkdir -p "$src/cmd/medmemo-readback"
  git -C "$root" archive "$commit" | tar -x -C "$src"
  cp "$driver" "$src/cmd/medmemo-readback/main.go"
  file="medmemo-readback-$tag"
  [[ "$(go env GOOS)" == "windows" ]] && file="$file.exe"
  (cd "$src" && CGO_ENABLED=1 go build -trimpath -ldflags "$ldflags" -o "$out/$file" ./cmd/medmemo-readback)
  sum="$(sha256sum "$out/$file" 2>/dev/null || shasum -a 256 "$out/$file")"
  entries+=("{\"tag\":\"$tag\",\"commit\":\"$commit\",\"schema\":$schema,\"file\":\"$file\",\"sha256\":\"${sum%% *}\"}")
done
(IFS=,; printf '[%s]\n' "${entries[*]}") >"$out/manifest.json"
echo "readers written to $out"
