"""Offline tests for verify_release_display: GitHub is replaced by in-memory replies."""

import hashlib
import unittest
from unittest import mock

import verify_release_display as q08

TAG = "v1.1.10"
SHA = "a" * 40
NAMES = [f"MedMemo{i}" for i in range(6)]


def draft_release(payloads):
    assets = [
        {"name": name, "id": i + 1, "state": "uploaded", "size": len(data),
         "digest": "sha256:" + hashlib.sha256(data).hexdigest()}
        for i, (name, data) in enumerate(payloads.items())
    ]
    return {"id": 7, "tag_name": TAG, "draft": True, "assets": assets}


class ChecksumTest(unittest.TestCase):
    def setUp(self):
        self.files = {name: name.encode() for name in NAMES}
        lines = "".join(f"{hashlib.sha256(d).hexdigest()}  {n}\n" for n, d in self.files.items())
        self.files["checksums.txt"] = lines.encode()
        self.release = draft_release(self.files)
        self.trusted = hashlib.sha256(lines.encode()).hexdigest()

    def check(self, trusted):
        def fake_github(path, *options, output=None):
            asset_id = int(path.rsplit("/", 1)[1])
            output.write(list(self.files.values())[asset_id - 1])

        with mock.patch.object(q08, "github", fake_github):
            q08.check_bytes(self.release, set(NAMES), trusted)

    def test_accepts_bytes_matching_the_trusted_manifest(self):
        self.check(self.trusted)

    def test_rejects_a_manifest_the_build_did_not_record(self):
        with self.assertRaises(ValueError):
            self.check("0" * 64)

    def test_rejects_a_replaced_installer(self):
        self.files[NAMES[0]] = b"x" * len(self.files[NAMES[0]])
        with self.assertRaises(ValueError):
            self.check(self.trusted)


class PhaseTest(unittest.TestCase):
    def test_stable_tag_is_not_an_rc_candidate(self):
        pattern = q08.PHASES["rc"][0]
        self.assertIsNone(q08.re.fullmatch(pattern, TAG))
        self.assertIsNotNone(q08.re.fullmatch(pattern, TAG + "-rc.14"))

    def test_base_version_follows_wails_json(self):
        self.assertEqual(q08.BASE, TAG)


if __name__ == "__main__":
    unittest.main()
