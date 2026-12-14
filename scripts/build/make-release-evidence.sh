#!/bin/bash
# Turns a tester's report into evidence.json. The workflow never invents a
# result: PASS only when every required step in the report passed.
# Usage: make-release-evidence.sh <downloaded-assets-dir> <output.json>
# Env:   REPORT_JSON PLATFORM TAG RELEASE_ID APPROVED_MAIN_SHA APPROVED_TREE RUN_ID ACTOR
set -euo pipefail

fail() { echo "ERROR: $*" >&2; exit 1; }

ASSETS_DIR=${1:?assets directory}
OUTPUT=${2:?output path}
: "${REPORT_JSON:?}" "${PLATFORM:?}" "${TAG:?}" "${RELEASE_ID:?}" "${APPROVED_MAIN_SHA:?}" "${APPROVED_TREE:?}" "${RUN_ID:?}" "${ACTOR:?}"

case "$PLATFORM" in
    windows-11) EXPECTED=("MedMemoSetup.exe") ;;
    fedora-rpm-appimage) EXPECTED=("MedMemo-${TAG}-1.x86_64.rpm" "MedMemo-x86_64.AppImage") ;;
    debian-deb-container) EXPECTED=("MedMemo_${TAG}_amd64.deb") ;;
    macos-intel-quickemu) EXPECTED=("MedMemo_x86_64.dmg") ;;
    macos-arm-ci) EXPECTED=("MedMemo_arm64.dmg") ;;
    *) fail "unknown platform: $PLATFORM" ;;
esac

jq -e --arg platform "$PLATFORM" '
    def filled: type == "string" and test("\\S");
    ["install", "launch", "upgrade", "rollback", "restart"] as $required
    | type == "object"
    and .platform == $platform
    and (.tester | filled)
    and (.environment.os | filled) and (.environment.version | filled)
    and (.environment.level | IN("physical", "vm", "container", "ci"))
    and (.testedAt | filled)
    and (.steps | type == "array" and ($required - map(.name)) == [] and all(.result | IN("PASS", "FAIL")))
    and (.testedAssets | type == "array")
' <<< "$REPORT_JSON" > /dev/null || fail "report is incomplete or not valid JSON for $PLATFORM"

TESTED=$(jq -r '.testedAssets[].name' <<< "$REPORT_JSON" | sort)
[ "$TESTED" = "$(printf '%s\n' "${EXPECTED[@]}" | sort)" ] \
    || fail "$PLATFORM must test exactly: ${EXPECTED[*]}"
for name in "${EXPECTED[@]}"; do
    actual=$(sha256sum "$ASSETS_DIR/$name" | awk '{print $1}')
    claimed=$(jq -r --arg n "$name" '.testedAssets[] | select(.name == $n) | .sha256' <<< "$REPORT_JSON")
    [ "$actual" = "$claimed" ] || fail "tester digest of $name differs from the release file"
done
CHECKSUMS_SHA256=$(sha256sum "$ASSETS_DIR/checksums.txt" | awk '{print $1}')

jq --arg tag "$TAG" --arg releaseId "$RELEASE_ID" --arg sha "$APPROVED_MAIN_SHA" \
   --arg tree "$APPROVED_TREE" --arg sums "$CHECKSUMS_SHA256" --arg runId "$RUN_ID" --arg actor "$ACTOR" '
    . + {
        schemaVersion: "2.0", tag: $tag, releaseId: $releaseId, approvedMainSha: $sha,
        approvedTree: $tree, checksumsFileSha256: $sums, runId: $runId, actor: $actor,
        result: (if (.steps | all(.result == "PASS")) then "PASS" else "FAIL" end)
    }
' <<< "$REPORT_JSON" > "$OUTPUT"
