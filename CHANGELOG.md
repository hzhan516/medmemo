# Changelog

Notable changes to MedMemo. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [Semantic Versioning](https://semver.org/).

简体中文版本见 [`docs/i18n/zh-Hans-CN/CHANGELOG.md`](docs/i18n/zh-Hans-CN/CHANGELOG.md).

## [1.1.10] - Unreleased

Release candidates `rc.5` to `rc.13` are included in this entry.

### Added

- A confirmation card before outdated health records are used: still about right, update, skip this time, or cancel the question.
- Measurement time recorded separately from entry time, with a validity period per data type.
- Verified, encrypted copy of the database before a schema upgrade, and offline recovery to roll back to it from Settings or after a failed start. The newer database is preserved for the recycle-bin period.
- Failed memory extraction is retried three times, then listed on the memory page with a retry button.
- Weights for keyword and vector knowledge search in `config.yaml`.

### Changed

- Memory, keyword and vector retrieval run concurrently.
- Knowledge import accepts several files (100 MB each), shows progress, can be cancelled and resumes after a restart.
- Low confidence scores no longer urge the user to seek care; they still suggest asking a doctor. Urgency comes only from the emergency check.
- The memory console filters by category, sorts by confidence, edits records (keeping earlier versions) and shows the message each new record came from. Deleted records stay in a recycle bin (30 days by default, adjustable), can be restored or erased at once, are never read by the AI meanwhile, and are erased when the period ends.
- The confidence score no longer includes "history accuracy", which was the share of "helpful" clicks (75% when there were none). The other four parts are rescaled, so scores differ from earlier versions; stored answers keep their old score.
- Imported documents are treated as unverified user material.
- Conversation titles are generated once by the model that answered, after the same privacy and wording checks as other output; otherwise the title stays "New conversation". The conversation list no longer shows message text.

### Fixed

- Skipped or superseded values could still reach the model.
- The memory page showed nothing while records waited for review.
- The header showed no model after the first provider was added.
- Importing knowledge could split Chinese characters and question–answer pairs.
- Update checks could offer a wrong channel, architecture or package.

### Security

- Requests are blocked when redaction fails at the standard level, and injected records and earlier turns are redacted too.
- The de-identification level applies to local models as well as cloud models. `off` sends text as typed to any model; it is marked high-risk and asks for confirmation. Users who already had it off are asked once after upgrading.
- The disclaimer states this exception (version 1.1), so everyone is asked to accept it again.
- Fact extraction goes through redaction before reaching a cloud model.
- Updates are refused without a matching checksum.

## Earlier versions

See [GitHub Releases](https://github.com/hzhan516/medmemo/releases).

[1.1.10]: https://github.com/hzhan516/medmemo/compare/v1.1.7...main
