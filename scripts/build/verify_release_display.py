#!/usr/bin/env python3
"""Release page check: read GitHub and verify downloaded bytes without installing them."""

import argparse
import hashlib
import json
import re
import subprocess
import sys
import tempfile
import urllib.request
from pathlib import Path

REPO = "hzhan516/medmemo"
API = "repos/" + REPO
SITE = "https://github.com/" + REPO
ROOT = Path(__file__).resolve().parents[2]
BASE = "v" + json.loads((ROOT / "wails.json").read_text(encoding="utf-8"))["info"]["productVersion"]
MANIFEST = ROOT / "scripts/build/release-assets-manifest.json"
PHASES = {
    "rc": (re.escape(BASE) + r"-rc\.[1-9][0-9]*", False, True),
    "rehearsal": (r"v0\.0\.0-rehearsal\.[1-9][0-9]*", True, True),
    "draft": (re.escape(BASE), True, False),
    "public": (re.escape(BASE), False, False),
}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def github(path, *options, output=subprocess.PIPE):
    return subprocess.run(
        ["gh", "api", "--hostname", "github.com", "--method", "GET", API + path, *options],
        stdout=output, timeout=300, check=True,
    ).stdout


def read(path, *options):
    return json.loads(github(path, *options))


def anonymous(path):
    with urllib.request.urlopen("https://api.github.com/" + API + path, timeout=30) as response:
        return json.load(response)


def resolve(tag):
    obj = read("/git/ref/tags/" + tag)["object"]
    seen = set()
    while obj["type"] == "tag":
        sha = obj["sha"]
        require(sha not in seen and re.fullmatch("[0-9a-f]{40}", sha), "invalid annotated tag")
        seen.add(sha)
        obj = read("/git/tags/" + sha)["object"]
    require(obj["type"] == "commit", "tag does not point to a commit")
    return obj["sha"]


def identity(release):
    return tuple(release[k] for k in ("id", "tag_name", "name", "draft", "prerelease", "immutable"))


def assets(release):
    return sorted((a["name"], a["id"], a["state"], a["size"], a["digest"]) for a in release["assets"])


def check_metadata(a):
    pattern, draft, pre = PHASES[a.phase]
    require(re.fullmatch(pattern, a.tag), "tag does not match the selected phase")
    require(re.fullmatch("[0-9a-f]{40}", a.sha), "supply the full tested commit SHA")
    require(a.release_id > 0, "invalid release ID")
    require(read("")["permissions"]["push"] is True, "draft visibility required")
    pages = read("/releases?per_page=100", "--paginate", "--slurp")
    matches = [r["id"] for page in pages for r in page if r["tag_name"] == a.tag]
    require(matches == [a.release_id], f"expected one release for {a.tag}, found {matches}")
    require(resolve(a.tag) == a.sha, "tag commit differs from tested commit")
    if a.phase != "public":
        branch = "release/" + BASE if pre else "main"
        head = read("/git/ref/heads/" + branch)["object"]
        require(head["type"] == "commit" and head["sha"] == a.sha, f"stale candidate for {branch}")
    r = read(f"/releases/{a.release_id}")
    want = (a.release_id, a.tag, "MedMemo " + a.tag, draft, pre, not draft)
    require(identity(r) == want, "wrong ID, title, tag, publication state or immutability")
    require(bool(r["published_at"]) != draft, "inconsistent publication timestamp")
    if not pre:
        notes = SITE + "/blob/" + BASE + "/docs/release-notes/" + BASE + ".md"
        require(notes in (r.get("body") or ""), "missing tag-pinned release notes")
    if a.phase == "public":
        latest = (a.tag, a.release_id)
    else:
        require(a.previous_latest, "supply the previous stable tag and release ID")
        tag, rid = a.previous_latest
        require(re.fullmatch(r"v\d+\.\d+\.\d+", tag) and tag != BASE, "invalid previous stable tag")
        latest = (tag, int(rid))
    stable = anonymous("/releases/latest")
    require((stable["tag_name"], stable["id"]) == latest and
            stable["draft"] is False and stable["prerelease"] is False, "unexpected public Latest")
    if not draft:
        public = anonymous("/releases/tags/" + a.tag)
        require(identity(public) == want and assets(public) == assets(r) and public["body"] == r["body"],
                "public tag endpoint differs from the checked release")
    if a.phase == "public":
        require(identity(stable) == want and assets(stable) == assets(r), "Latest metadata mismatch")
        with urllib.request.urlopen(SITE + "/releases/latest", timeout=30) as response:
            require(response.geturl() == SITE + "/releases/tag/" + a.tag, "wrong Latest redirect")
    names = [x["name"].replace("${VERSION}", a.tag)
             for x in json.loads(MANIFEST.read_text(encoding="utf-8"))["assets"]]
    require(len(set(names)) == len(names) == 6 and
            all(re.fullmatch(r"MedMemo[A-Za-z0-9._-]+", n) for n in names), "invalid local manifest")
    require(sorted(names + ["checksums.txt"]) == [x[0] for x in assets(r)], "unexpected asset list")
    require(len({x[1] for x in assets(r)}) == 7, "duplicate asset IDs")
    for name, aid, state, size, digest in assets(r):
        require(isinstance(aid, int) and aid > 0 and state == "uploaded" and 0 < size < 200_000_000
                and re.fullmatch(r"sha256:[0-9a-f]{64}", digest or ""), "invalid asset " + name)
    return r, set(names)


def download(release, item, expected):
    name = item["name"]
    require(item["digest"] == "sha256:" + expected, "unexpected GitHub digest for " + name)
    with tempfile.TemporaryFile() as f:
        if release["draft"]:
            github(f'/releases/assets/{item["id"]}', "-H", "Accept: application/octet-stream", output=f)
        else:
            url = SITE + "/releases/download/" + release["tag_name"] + "/" + name
            require(item["browser_download_url"] == url, "unexpected download URL for " + name)
            with urllib.request.urlopen(url, timeout=90) as stream:
                while chunk := stream.read(1024 * 1024):
                    require(f.tell() + len(chunk) <= item["size"], "oversized download " + name)
                    f.write(chunk)
        require(f.tell() == item["size"], "download size mismatch for " + name)
        f.seek(0)
        digest = hashlib.sha256()
        while chunk := f.read(1024 * 1024):
            digest.update(chunk)
        require(digest.hexdigest() == expected, "checksum mismatch for " + name)
        print("ASSET", item["id"], item["size"], "SHA256", expected, name)
        if name == "checksums.txt":
            require(f.tell() <= 16384, "oversized checksum manifest")
            f.seek(0)
            return f.read().decode("ascii")


def check_bytes(release, names, trusted):
    by_name = {item["name"]: item for item in release["assets"]}
    lines = download(release, by_name["checksums.txt"], trusted).splitlines()
    checks = {}
    for line in lines:
        pair = re.fullmatch(r"([0-9a-f]{64}) [ *]([A-Za-z0-9._-]+)", line)
        require(pair and pair[2] in names and pair[2] not in checks, "unexpected or duplicate checksum entry")
        checks[pair[2]] = pair[1]
    require(set(checks) == names, "missing installer checksums")
    for name in sorted(names):
        download(release, by_name[name], checks[name])


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("phase", choices=PHASES)
    p.add_argument("tag")
    p.add_argument("sha", help="independently recorded tested commit")
    p.add_argument("release_id", type=int)
    p.add_argument("--previous-latest", nargs=2, metavar=("TAG", "ID"))
    mode = p.add_mutually_exclusive_group(required=True)
    mode.add_argument("--checksums-sha256", help="trusted build hash of checksums.txt")
    mode.add_argument("--metadata-only", action="store_true", help="diagnostic only, always exits nonzero")
    a = p.parse_args()
    if not a.metadata_only:
        require(re.fullmatch("[0-9a-f]{64}", a.checksums_sha256), "invalid trusted SHA256")
    release, names = check_metadata(a)
    print(a.phase, a.tag, a.sha, a.release_id, "7 assets")
    if a.metadata_only:
        print("INCOMPLETE  No installer bytes checked")
        return 2
    check_bytes(release, names, a.checksums_sha256)
    again, _ = check_metadata(a)
    require(assets(again) == assets(release) and again["body"] == release["body"], "release changed during download")
    print("PASS  Release metadata and files only. Platform, UI and approval checks are separate.")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError) as error:
        print("BLOCKED ", error, file=sys.stderr)
        sys.exit(1)
