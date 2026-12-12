#!/bin/bash
# Fail-closed check of everything that must hold before a stable draft is published.
# Usage: verify-release-evidence.sh <tag> <release_id> <approved_main_sha> \
#          <rehearsal_run_id> <checksums_file_sha256> <evidence_run_ids,comma-separated>
# Env:   GH_TOKEN, GITHUB_REPOSITORY; RELEASE_NOTES_PATH optional;
#        EVIDENCE_DIR optional (pre-downloaded <run_id>/evidence.json, used by tests).
set -euo pipefail

fail() { echo "ERROR: $*" >&2; exit 1; }

[ "$#" -eq 6 ] || fail "expected 6 arguments, got $#"
TAG=$1 RELEASE_ID=$2 APPROVED_MAIN_SHA=$3 REHEARSAL_RUN_ID=$4 CHECKSUMS_FILE_SHA256=$5 EVIDENCE_RUN_IDS=$6
REPO=${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
NOTES=${RELEASE_NOTES_PATH:-$SCRIPT_DIR/../../docs/release-notes/$TAG.md}

[[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "only a stable tag can be finalized: $TAG"
PRODUCT_VERSION=$(jq -r '.info.productVersion' "$SCRIPT_DIR/../../wails.json")
[ "$TAG" = "v$PRODUCT_VERSION" ] || fail "$TAG does not match productVersion $PRODUCT_VERSION"
[[ "$RELEASE_ID" =~ ^[0-9]+$ && "$REHEARSAL_RUN_ID" =~ ^[0-9]+$ ]] || fail "IDs must be numeric"
[[ "$APPROVED_MAIN_SHA" =~ ^[0-9a-f]{40}$ ]] || fail "approved SHA must be a full commit SHA"

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

api() { gh api "$@" || fail "GitHub API request failed: $*"; }
tree_of() { api "repos/$REPO/git/commits/$1" --jq '.tree.sha'; }

APPROVED_TREE=$(tree_of "$APPROVED_MAIN_SHA")

check_run() { # <run id> <workflow file> -> prints "<head_sha> <head_branch> <event>"
    local run
    run=$(api "repos/$REPO/actions/runs/$1")
    jq -e --arg path ".github/workflows/$2" '.path == $path and .conclusion == "success"' <<< "$run" > /dev/null \
        || fail "run $1 is not a successful $2 run"
    jq -r '"\(.head_sha) \(.head_branch) \(.event)"' <<< "$run"
}

read -r rehearsal_sha rehearsal_branch _ <<< "$(check_run "$REHEARSAL_RUN_ID" release.yml)"
[[ "$rehearsal_branch" == v0.0.0-rehearsal.* ]] || fail "run $REHEARSAL_RUN_ID is not a rehearsal"
[ "$(tree_of "$rehearsal_sha")" = "$APPROVED_TREE" ] || fail "rehearsal tree differs from the approved tree"

TAG_SHA=$("$SCRIPT_DIR/release-api.sh" resolve-tag "$REPO" "$TAG")
[ "$TAG_SHA" = "$APPROVED_MAIN_SHA" ] || fail "$TAG names $TAG_SHA, not the approved commit"

CHECK_RUNS=$(api "repos/$REPO/commits/$APPROVED_MAIN_SHA/check-runs?per_page=100" --paginate --jq '.check_runs[] | {name, conclusion}' | jq -s .)
for name in "Lint" "Documentation Check" "Unit Test" "Integration Test" "E2E Test" "Build" \
            "API Docs Drift" "Windows Config Test" "Go Vulnerability Check" "npm Audit Policy" "Secret Detection"; do
    jq -e --arg n "$name" '[.[] | select(.name == $n)] | length > 0 and all(.conclusion == "success")' \
        <<< "$CHECK_RUNS" > /dev/null || fail "required check '$name' is missing or not successful"
done

[ "$("$SCRIPT_DIR/release-api.sh" release-id "$REPO" "$TAG")" = "$RELEASE_ID" ] \
    || fail "release $RELEASE_ID is not the only release for $TAG"
api "repos/$REPO/releases/$RELEASE_ID" \
    | jq -e --arg tag "$TAG" '.tag_name == $tag and .name == "MedMemo " + $tag and .draft == true and .prerelease == false' \
    > /dev/null || fail "release $RELEASE_ID must be the draft 'MedMemo $TAG'"

"$SCRIPT_DIR/release-api.sh" download "$REPO" "$RELEASE_ID" "$WORK/assets"
"$SCRIPT_DIR/verify-release-assets.sh" "$WORK/assets" "$TAG"
[ "$(sha256sum "$WORK/assets/checksums.txt" | awk '{print $1}')" = "$CHECKSUMS_FILE_SHA256" ] \
    || fail "checksums.txt differs from the hash recorded at build time"

IFS=',' read -r -a RUN_IDS <<< "$EVIDENCE_RUN_IDS"
PLATFORMS=("windows-11" "fedora-rpm-appimage" "debian-deb-container" "macos-intel-quickemu" "macos-arm-ci")
[ "${#RUN_IDS[@]}" -eq "${#PLATFORMS[@]}" ] || fail "expected ${#PLATFORMS[@]} evidence runs"
SEEN=()
for run_id in "${RUN_IDS[@]}"; do
    [[ "$run_id" =~ ^[0-9]+$ ]] || fail "invalid evidence run ID: $run_id"
    read -r sha branch event <<< "$(check_run "$run_id" record-release-test.yml)"
    [ "$sha $branch $event" = "$APPROVED_MAIN_SHA main workflow_dispatch" ] \
        || fail "evidence run $run_id was not dispatched from the approved main commit"
    dir=${EVIDENCE_DIR:-$WORK/evidence}/$run_id
    if [ -z "${EVIDENCE_DIR:-}" ]; then
        gh run download "$run_id" --repo "$REPO" --dir "$dir" || fail "cannot download evidence of run $run_id"
    fi
    mapfile -t files < <(find "$dir" -type f -name evidence.json)
    [ "${#files[@]}" -eq 1 ] || fail "run $run_id must carry exactly one evidence.json"

    jq -e --arg run "$run_id" --arg id "$RELEASE_ID" --arg tag "$TAG" --arg sha "$APPROVED_MAIN_SHA" \
          --arg tree "$APPROVED_TREE" --arg sums "$CHECKSUMS_FILE_SHA256" '
        .runId == $run and .releaseId == $id and .tag == $tag and .approvedMainSha == $sha
        and .approvedTree == $tree and .checksumsFileSha256 == $sums and .result == "PASS"
        and (.tester // "" | test("\\S"))' "${files[0]}" > /dev/null \
        || fail "evidence of run $run_id does not match this release or did not pass"
    while read -r digest name; do
        grep -qxF "$digest  $name" "$WORK/assets/checksums.txt" \
            || fail "run $run_id tested a different $name"
    done < <(jq -r '.testedAssets[] | "\(.sha256) \(.name)"' "${files[0]}")
    SEEN+=("$(jq -r '.platform' "${files[0]}")")
done
[ "$(printf '%s\n' "${SEEN[@]}" | sort)" = "$(printf '%s\n' "${PLATFORMS[@]}" | sort)" ] \
    || fail "each platform needs exactly one evidence run, got: ${SEEN[*]}"

[ -f "$NOTES" ] || fail "release notes not found: $NOTES"
for section in "Windows" "DEB" "RPM" "checksum" "Known Limitations" "Not a Medical Device"; do
    grep -qiF "$section" "$NOTES" || fail "release notes lack: $section"
done

[ "$(api "repos/$REPO/immutable-releases" --jq '.enabled')" = true ] || fail "immutable releases are not enabled"

for label in P0 P1; do
    open=$(api "repos/$REPO/issues?state=open&labels=$label&per_page=100" --paginate \
        --jq '.[] | select((has("pull_request") or any(.labels[]; .name == "frozen")) | not) | .number')
    [ -z "$open" ] || fail "open $label issues: $(tr '\n' ' ' <<< "$open")"
done

echo "Rehearsal-Run-ID: $REHEARSAL_RUN_ID"
echo "Approved-Main-SHA: $APPROVED_MAIN_SHA"
echo "Approved-Tree: $APPROVED_TREE"
echo "Required-Checks: PASS"
echo "P0-P1-Open: 0"
echo "Checksums-File-SHA256: $CHECKSUMS_FILE_SHA256"
echo "Evidence-Runs: $EVIDENCE_RUN_IDS"
