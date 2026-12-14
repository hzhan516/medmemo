# MedMemo Agent Guide

> Primary reference for AI coding agents working on MedMemo. Read it in full before changing code, and keep it accurate when conventions change. This file is English-only by design (see Directive 10); human-facing docs live under `docs/`.

MedMemo is an open-source, local-first desktop health-information assistant (Wails v2: Go backend + React/TypeScript frontend). It is positioned as a triage and health-consultation information tool and is **not a medical device**: it never diagnoses, prescribes, or recommends treatment.

Version source of truth: `wails.json` → `info.productVersion`. Exact dependency versions: `go.mod`, `web/package.json`. Locked major versions: [Dependency locks](#dependency-locks).

---

## Directives

Self-check these before every change.

1. **Domain has zero dependencies.** `internal/domain/` imports only the Go standard library and `pkg/models/`.
2. **Compliance red lines.** Before writing AI prompts, chat logic, or UI copy, check [Compliance red lines](#compliance-red-lines). Never output definitive diagnoses, drug dosages, or treatment plans.
3. **Frontend type safety.** Every React component declares `interface Props` (or equivalent). No `any` in production code. `strict` stays on.
4. **Wire-only DI.** Wire new dependencies through `wire.go` and run `wire .`. Never edit `wire_gen.go` by hand.
5. **Wrap errors.** No bare `return err`; use `fmt.Errorf("...: %w", err)`.
6. **ONNX is not thread-safe.** `Session.Run` goes through the fixed worker pool (2 workers, one mutex each). Never share a session across goroutines without serialization.
7. **Required skills.** Documentation work: `codebase-documenter`, then `submission-checker`. Writing, modifying, reviewing, or refactoring code comments: `code-comment`.
8. **Debt markers are GitHub issues.** Every `TODO/FIXME/HACK/BUG/XXX` references a GitHub issue. Follow [Issue workflow](#issue-workflow).
9. **Frozen stubs.** `DuckDBConnector` and `FamilyRepoKuzu` are v2+ stubs. Do not implement them, or work on issues labeled `frozen`, without explicit maintainer approval.
10. **Docs language.** Top-level docs are English, with a Simplified Chinese translation under `docs/i18n/zh-Hans-CN/` at the same relative path; update both together. Exception: `AGENTS.md` is English-only and has no translation.
11. **Version bumps.** Change `wails.json` `info.productVersion`, `web/package.json`, refresh `web/package-lock.json`, and add an entry to `internal/domain/entity/changelog/zh-Hans.json`. `node scripts/check-version-consistency.js` verifies this.

---

## Architecture

Clean Architecture; dependencies point inward.

| Layer | Package | May import | Must not import |
|-------|---------|------------|-----------------|
| Domain | `internal/domain/*` | stdlib, `pkg/models/` | any other `internal/`, `pkg/desensitizer/` |
| Application | `internal/application/*` | `internal/domain/*`, `pkg/models/`, stdlib | `internal/adapters/*`, `internal/infrastructure/*` |
| Adapters | `internal/adapters/*` | `internal/domain/*`, `internal/infrastructure/*`, `pkg/models/`, stdlib | `internal/application/*` |
| Infrastructure | `internal/infrastructure/*` | stdlib, third-party | `internal/domain/*`, `internal/application/*`, `internal/adapters/*` |
| Public | `pkg/*` | stdlib | any `internal/` |

- `depguard` in `.golangci.yml` enforces these rules in `make lint`.
- Ports are declared by the consumer: application ports in `internal/application/port/`, domain repository interfaces in `internal/domain/repository/`.
- DTO conversion delegates validation to domain constructors (`domain.NewXxx()`).
- Entry point, `wire.go`, and `wire_gen.go` are at the repository root (no `cmd/`). Wails bindings live in `wails_app*.go`.
- Active storage is SQLCipher/SQLite with `sqlite-vec`. Full design: `docs/ARCHITECTURE.md`.

### Wire

Each layer exposes a `ProviderSet`; `wire.go` assembles them in `InitializeApp()`. Providers return **concrete types**; bind interfaces with `wire.Bind`. To add a dependency: write the constructor, add it to the layer's `ProviderSet`, add bindings in `wire.go` if needed, run `wire .` (or `make wire`), and commit the regenerated `wire_gen.go`.

---

## Build and test

Use the `Makefile`: `dev`, `build`, `build-linux|darwin|windows`, `test` (race + coverage), `test-integration`, `test-e2e`, `coverage`, `lint`, `fmt`, `wire`, `download-resources`, `release-local`. Frontend: `cd web && npm run build|lint|test`. Setup and platform dependencies: `docs/DEVELOPMENT.md`.

| Build tag | Meaning |
|-----------|---------|
| `ORT` | ONNX Runtime CGO bindings (`cgo_ort_libs_*.go`) |
| `webkit2_41` | Linux distros shipping webkit2gtk-4.1 |
| `integration` | Integration tests |
| `e2e` | E2E tests in `e2e/go/` |
| `benchmark` | Benchmarks in `internal/benchmark/` |

- Building or vetting the root package links native libraries (`libtokenizers`, ONNX Runtime) from `resources/lib/<platform>/`. If they are missing, run `make download-resources`, or verify with package-scoped commands (`go test ./internal/...`).
- Coverage targets: domain 100%, overall ≥ 70%; coverage must not drop in PRs.
- Critical paths that must have tests: compliance engine (all four levels), emergency keywords, de-identification round trip, conversation lifecycle, model switching, offline fallback.
- Repo checks run in CI (`docs` job): `scripts/check-doc-links.sh`, `check-doc-mirrors.js`, `check-terminology.js`, `check-version-consistency.js`, `check-todo-issues.js`.

---

## Coding conventions

### Go

- `gofmt`/`goimports`, `go vet`, and `golangci-lint` run in CI.
- Comments explain **why**. Prefer Chinese for domain logic, compliance rules, and business intent; English is fine for purely technical details.
- All I/O takes `context.Context`; session-level work uses `context.WithTimeout(ctx, 30*time.Second)`.
- Concurrency: ONNX via the worker pool (Directive 6); database writes serialized through one goroutine where required.

### Frontend

- `strict`, `noUnusedLocals`, `noUnusedParameters`, `noFallthroughCasesInSwitch` stay enabled.
- Components are PascalCase files; hooks are `useXxx`. Tailwind first; theming through CSS variables.
- Aliases: `@/*` → `src/*`, `@wails/*` → `wailsjs/*`. Routing uses `HashRouter` (no server in the desktop bundle).
- Colors: user bubble `#4F8CFF` → `#3B7AF7` gradient with white text; AI bubble white (light) / `#2A2A2A` (dark) with `#333333` / `#E5E5E5` text; system notices `#F0F0F5` / `#FFF3E0` / `#E3F2FD`.

### Dependency locks

Do not cross these major versions without following `docs/DEPENDENCY_UPGRADE_POLICY.md`: Go 1.26, Wails v2, React 18, TypeScript 5, Vite 6, Tailwind CSS 3, Zustand 5, React Router 7. Never add a dependency without confirming the capability is missing from `go.mod` / `web/package.json`.

---

## Compliance red lines

Release blockers. Every code path, prompt, and UI string must respect them. Full reference: `docs/COMPLIANCE.md`.

| Category | Prohibited |
|----------|------------|
| Diagnosis | Definitive conclusions such as "You have X disease" |
| Prescription | Specific drugs, dosages, or lab orders |
| Treatment | Treatment plans or surgery recommendations |
| AI identity | "AI doctor", "smart diagnosis", "digital doctor" |
| Data commercialization | Ads, insurance targeting, selling health data |
| Emergency handling | Missing a mandatory medical reminder for emergency symptoms |

| Scenario | Safe | Prohibited |
|----------|------|------------|
| Symptoms | "may be related to…", "commonly seen in…" | "diagnosed as", "confirmed", "suffering from" |
| Advice | "recommended consultation", "may consider" | "must immediately" (non-emergency), "definitely need to" |
| Tests | "a doctor may suggest…" | "you need to do … test" |
| Treatment | "to be determined by a doctor after the visit" | "recommended to take…", "can be cured with…" |
| Risk | "risk factors include…" | "your risk is …%", "definitely will/won't…" |

### Privacy pipeline

- **De-identification before any model call**: L1 rule engine (Aho-Corasick: ID cards, phones, bank cards, emails, URLs; < 1 ms), then L2 NER (Hugot + ONNX DistilBERT: PER/LOC/ORG; 20–50 ms). Levels: `P1Public`, `P2Internal` (reversible), `P3Confidential` (irreversible). The user's level applies to every model, local ones included; only `off`, confirmed by the user in the UI, sends text as typed.
- **Four-level output interception** after generation, before display: L1 Block (diagnosis, dosage, surgery → replaced), L2 Warning (implied diagnosis, OTC/test suggestion → orange warning), L3 Notice (severe-disease education → blue disclaimer), L4 Normal. Streams are buffered by sentence; an L1 hit interrupts the stream.
- **Emergency detection** runs locally on every user input, independent of the LLM, in < 5 ms. Level A: full-screen red overlay ("Call 120", "Find Nearby ER", "Continue Consulting"). Level B: red banner the user must acknowledge.
- **Data stays local** in `~/.medmemo/data` (or `MEDMEMO_DATA_DIR`), SQLCipher AES-256. API keys and the DB key live in the OS keyring. Nothing is sent to MedMemo-controlled servers.

---

## Issue workflow

Every `TODO/FIXME/HACK/BUG/XXX` marker tracks a GitHub issue in `hzhan516/medmemo`. `scripts/check-todo-issues.js` fails CI on any other format.

**Marker format:** `// TODO(<github-user>): <description> (#<issue>)`. Plain references in ordinary comments use `#<issue>` without a marker keyword.

**Agent authority:** agents may create, comment on, and close issues labeled `tech-debt` without asking. On any other issue (user reports, features) agents may only comment.

**Create** — when adding a marker:

1. Fill the sections of `.github/ISSUE_TEMPLATE/tech_debt.yml` (Marker type, Code location, Module, Priority, Context, Acceptance criteria) into a Markdown body. Acceptance criteria must be executable: test names or commands, plus "marker removed and `node scripts/check-todo-issues.js` passes".
2. `gh issue create -t "[Debt] <imperative summary>" -F body.md -l tech-debt,<P0|P1|P2>,<M01..M07>` (add `frozen` for v2+ stub work). `gh` cannot render YAML forms, so always pass `-F`.
3. Put the returned number in the marker and commit the issue reference together with the code.

**Resolve:**

1. Implement the fix and remove the marker.
2. Run every acceptance-criteria command and confirm it passes.
3. Commit with `Fixes #<issue>` in the body.
4. `gh issue comment <issue>` with the commands run, a short result summary, and the local commit SHA, noting that the commit is unpushed. Do not close manually: GitHub closes the issue when the commit reaches `main`.

Use `gh issue close <issue> --reason "not planned" --comment "<why>"` only for `tech-debt` issues that became obsolete, after removing any remaining marker.

Labels: `tech-debt`, `frozen`, `P0` (blocks release), `P1` (core feature), `P2` (improvement), `M01`–`M07`. The old local ledger `medmemo/开发日志/issues.md` is a frozen archive; do not update it.

---

## Git and commits

Branches: `main` (releasable, default), `develop` (integration), `feature/M<module>-<brief>`, `release/v<version>`, `hotfix/<brief>`. Feature branches squash-merge into `develop` after CI is green.

Conventional Commits: `type(scope)!: subject`.

| Type | Use |
|------|-----|
| `feat` | New feature |
| `fix` | Bug fix, including security fixes |
| `refactor` | No behavior change, including performance work |
| `test` | Tests only |
| `docs` | Documentation |
| `chore` | Build, CI, tooling, formatting, dependency bumps |

Do not use `perf`, `security`, `ci`, or `style`. Scopes: `M01` chat engine, `M02` multi-model switching, `M03` layered memory, `M04` family health graph, `M05` memory console, `M06` edge-cloud AI collaboration, `M07` compliance and privacy; or a layer/area such as `domain`, `ci`, `adr`.

CI and release: workflows are in `.github/workflows/` (`ci.yml`, `build-and-release.yml`, `release.yml` on `v*` tags, `security-scan.yml`). Packaging uses `scripts/build/wails-build.sh` and `.goreleaser.yml`. The Linux binary has a 150 MB size gate.

---

## References

`README.md` (overview), `docs/DEVELOPMENT.md` (workflow), `docs/ARCHITECTURE.md`, `docs/API.md` (Wails bindings), `docs/COMPLIANCE.md`, `docs/SECURITY.md`, `docs/adr/`, `CONTRIBUTING.md`, `.skill/medmemo/SKILL.md` (project skill).

*Last updated: 2026-12-11*

<!-- aoci:begin -->
## AOCI Repository Cognition

AOCI maintains a stable, versioned, incrementally updatable repository-level cognition layer so models can reuse their understanding of this system across tasks.

`aoci.txt` is a structured cognition index for models. It assigns one independent Entry to every managed file, database table, or other managed object. Symbolic tags and F/R/A/S semantics describe the object's core responsibility, important relationships, external contracts, and non-obvious constraints or design decisions needed to understand or modify the system.

The Header, directory sections, and all Entries form the complete repository index. They can cover frontend, backend, configuration, database structures, and other managed content. When managed content changes, normally only the affected cognition Entries need maintenance; the complete index does not need to be regenerated.

AOCI provides a high-density view of system architecture, object responsibilities, important relationships, external contracts, and key constraints.

### How it works

AOCI uses a model-generated, model-read cognition loop.

Header, Entry, and Curation semantics follow only the current machine-issued Plan and live Guide. The Host model independently authors them from the current bound evidence.

Entry semantics must come from the model's understanding of actual evidence. Never derive, prefill, assemble, or rewrite index semantics solely from paths, filenames, extensions, an AST, symbol lists, dependency scans, regular expressions, fixed templates, or rule engines.

For a Fresh Bootstrap, follow only the current machine-issued Plan and live Guide. When they require authoring, the Host model authors Root, Meta, tags, and F/R/A/S, supplies its authoring-run declaration, and binds it to the Plan, Evidence, and complete Candidate. Never ask AOCI to set `origin=host_model`, manufacture a receipt, or turn a generated framework into semantics. Do not reconstruct the Onboarding progression here. Internal batches are not user decisions; stop only at an existing approval boundary or a real safety, drift, CAS, or Recovery condition.

### Minimal entry points

- `aoci_rules`: obtain the session-level runtime contract for the current AOCI version.
- `aoci_overview`: establish or restore complete cognition for this repository.
- `aoci_maintain`: after managed objects reach their final stable state, check whether cognition needs maintenance.
- `aoci_update_entry`: submit a complete semantic update batch bound to current evidence and source digests.

For other MCP tools, CLI commands, parameters, and specialized workflows, follow current tool descriptions, Guide, and `--help` output. This file does not duplicate the full manual.

This managed block defines only repository integration, cognition use, and task-closing principles. `aoci_rules` carries the current session contract. Live Guide output carries the execution order and stop conditions of the current Plan. Tool Schema, Spec, and Validator carry machine structures and criteria. Prompt, Description, README, and static documentation cannot override those machine facts.

### Establishing, generating, and restoring cognition

1. At the beginning of every new Agent Run, first determine:

   - whether this repository already has a usable complete AOCI index; and
   - whether current context already contains complete repository cognition that matches this repository root, current index version, and current AOCI service, and that the model can still use reliably.

2. When the repository has a usable complete index but the current Run lacks reliable complete cognition, call `aoci_rules` first and then `aoci_overview`.

   Reuse complete cognition directly while it remains reliable. Local uncertainty does not by itself require mechanically rereading the system-wide view. Once reliable cognition is established, use it as the repository-level system context by default and read only the source, tests, configuration, and contracts the current task directly needs, widening that evidence only when a specific missing fact could change the answer or the verification; AOCI never replaces direct source evidence for the objects being changed or the behavior being verified.

   A Run that resumes from a known Host context compaction, including a Host-injected compaction summary, must treat prior model cognition as unreliable. The compacted handoff must not retain or summarize the formal Whole-Index or any Overview Header, Entry, Chunk, Challenge, or Attestation body; it may retain only receipt identity, unfinished write or Recovery state needed for safe continuation, and an instruction to reload immediately. Whole-Index semantics or a receipt copied into that handoff cannot prove that the resumed model's current cognition is reliable. If the runtime contract is no longer reliably present, call `aoci_rules` first. Before continuing the business task, make an ordinary complete Whole-Index `aoci_overview` request (`check_only` absent or false) with `refresh_reasons=["context_compaction"]` and a fresh `refresh_event_id`; do not use `check_only` or a cognition probe. Follow every exact `next_cursor` through `completed=true`, confirm delivery, and submit one Attestation based only on the newly delivered body. After that fresh complete transport, a partial or failed Attestation consumes the generation and permits the existing source-bound continuation without another automatic Overview. If that request answers `delivery_mode=capacity_stop`, the Whole-Index does not fit this Host's context: do not retry or lower `chunk_tokens`; the stop consumes the generation, and the task continues source-bound without an unqualified complete-system claim.

   AOCI can report checkpoint and cognition-status facts for `context_compaction`, the machine `semantic_threshold` under the project `cognition_refresh_threshold`, or a major `phase_transition`. Use `check_only=true` when only those compact facts are needed. They advise the Agent but do not decide whether the model needs the system-wide view.

   When the Agent explicitly calls ordinary `aoci_overview` (`check_only` absent or false), AOCI must deliver the complete requested scope whenever a coherent CognitionSet can be formed. It must not suppress that body because a receipt already exists, a threshold was not reached, or no refresh reason is pending; the one exception is that capacity stop of a pending compaction refresh. Dirty or stale formal cognition is still delivered but is marked unreliable. Pending recovery or an incoherent snapshot fails closed without a mixed body.

   When an ordinary Overview reports `continuation_required=true`, submit its exact `next_cursor` automatically until `completed=true`. Do not ask the user to continue, begin the business task, or state a partial system conclusion. Request each Chunk in its own tool call; never fetch several in one script or merge their output. Stop the cognition chain on a missing, duplicate, or reordered Chunk, cursor failure, Index change, or `chunk_tokens` change. Until Attestation completes, never use Memory, source, Spec, `aoci.txt`, historical sessions, scope, search, or Entry reads to repair or supplement Whole-Index cognition. A challenge ordinal is the 1-based position in the formal Entry sequence; Header content, comments, blank lines, Section/Overview/Chunk markers, receipts, and Metadata are excluded, and Chunk Receipt ordinals use that same sequence. The Attestation must echo the Challenge's exact current `index_sha256`, `entry_sequence_sha256`, and `entry_count`; a prior Index, Entry sequence, count, or Attestation is invalid. After the complete chain, submit the existing model cognition Attestation once. One same-response JSON Schema or field-format error may be corrected once without changing semantic answers; a result short of pass (fewer than 80 percent of the ordinals fully correct, or more than one object identity miss) records an uncertain receipt, with no semantic retry or information bypass. During initial cognition it also blocks Root/Meta, Migration, layout-wide, or other unbound system decisions. During a context-compaction refresh with complete transport, unchanged cognition identity, aligned governance, and no Recovery or third-party conflict, the attempt consumes that refresh generation even when Attestation is partial or failed; continue the existing task without another automatic Overview. `system_mastery_percent` self-assesses only the system framework—architecture, responsibilities, strong relationships, stable external contracts, and high-entropy safety and maintenance constraints—not complete implementation or runtime knowledge. Keep machine Index coverage separate, and normally give the user only the prescribed single success or failure sentence derived from actual coverage, Challenge, Chunk, token, and mastery results. If the Host collapses this call's output inline but saves the complete output to a per-call file, reading that file through its end (including the chunk-end marker) counts as received rather than truncated—do not stop, adjust `chunk_tokens`, or hash the saved file yourself (a pseudoterminal may normalize line endings); integrity is still proved by `host_delivery_confirmation` and Attestation. Only when bytes are genuinely missing with no complete carrier, request the same cursor once more and check its `chunk_sha256`; the server returns the identical bytes. Only if it is truncated again, stop and ask the user to set `overview_delivery.chunk_tokens` to a smaller valid value and restart; do not change it automatically.

   Interpret the additive cognition level independently from strict proof fields. `delivery_verified` means the Index was loaded and Host delivery was confirmed while complete cognition verification is still unfinished; describe that state as loaded and delivery-verified, never as no cognition or failure to understand the system. `cognition_verified` requires a passing Attestation (at least 80 percent of Challenge ordinals fully correct with at most one object identity miss), and `cognition_governed` additionally requires governance alignment. A generic complete-read failure sentence is reserved for an actual delivery fault.

   When an Overview response contains the optional `cognition-state/v2` projection, use its dimensions independently. Its Level ends at `model_cognition_usable`; `strict_attestation_verified`, `governance_aligned`, and `current_system_cognition_reliable` are independent states and never participate in that Level. An ordinal, object identity, Tag, or core F mismatch can make strict Attestation fail while model cognition remains usable; do not report that mismatch alone as proof that the model did not understand the system. Only `current_system_cognition_reliable=true` permits an unqualified current complete-system cognition claim. When the projection is absent, keep using the legacy interpretation above.

   An ordinary read-only audit, analysis, or check, a request not to modify code, or a request not to commit or push does not automatically mean strictly zero writes and does not alter the cognition-validity decision above. Codex Memory and historical Skills may only help recover experience, user preferences, and investigation directions. They cannot replace a current cognition receipt matching the repository root, index digest, AOCI service identity, and cognition scope. Project AGENTS and current AOCI identity take precedence over historical Memory for AOCI state.

   Treat a task as strictly zero-write only when the user explicitly prohibits Ledger, metadata, `.aoci` runtime assets, and every filesystem write. If necessary cognition establishment conflicts with that boundary, report the conflict and ask the user to decide or recommend an isolated copy. Never silently substitute Memory for current repository cognition.

3. If the repository has no usable complete index, or has only a minimal skeleton, an incomplete Header, unfinished Entries, or undecided required Curation, obtain `aoci_rules` and enter the current AOCI Guide when a formal complete AOCI index is required. Let Guide choose the next phase from actual repository state and complete the required safety steps.

   `aoci_maintain` does not replace the index-establishment workflow.

   Do not reconstruct or hard-code the full-index generation state machine in this file.

4. During a long-running task, the model is responsible for preserving the current cognition receipt and using the refresh gate correctly:

   - when the Host reports context compaction or the model knows the system-wide view was lost, follow the mandatory `context_compaction` reload rule above; AOCI cannot infer the Host event;
   - when entering a genuinely major phase, declare `phase_transition`, not a function, test run, or small step;
   - at a plausible stable checkpoint, use `check_only=true` to obtain the machine semantic count when that fact is useful;
   - except for the mandatory known-compaction reload, decide whether the current task needs another explicit scoped or complete Overview; and
   - keep the Dirty or Stale reliability state reported by AOCI until maintenance and alignment complete.

### Task closing and cognition maintenance

5. A purely read-only question, analysis, version check, or task that changes no AOCI-managed object does not require a maintenance-tool call. The AOCI version in use is `cognition_receipt.mcp_service_version` in any `aoci_overview` check_only or `aoci_maintain` response; the binary path is the `command` in the project's `.mcp.json`, and the CLI need not be on PATH.

6. When AOCI-managed objects change, wait until they reach the task's final stable state before calling `aoci_maintain` to start closing—do not maintain files individually after each intermediate edit. Follow the returned next steps until aligned; once aligned, do not maintain or write again. When the repository has a configured database source and this task may have changed database schema (entities, migrations, DDL scripts), run `aoci database verify --source <id>` before closing to inspect the database read-only (without advancing Baseline; credentials supplied by the host for the command); on drift, run `aoci database snapshot --source <id>`, `aoci database baseline accept --source <id> --snapshot-sha <sha>`, and no-argument `aoci_maintain`. If `database verify` cannot run (e.g., missing credential env var), `terminal_proof` covers only code and accepted database Evidence—stop, tell the user the database part was not verified, and do not claim overall alignment.

7. If maintenance returns actual semantic candidates, the Host model must independently author the complete tag and F/R/A/S updates from each candidate's bound object and necessary evidence. Submit the complete candidate set for that current machine-issued batch in one `aoci_update_entry` call while preserving each path and the domain batch identity; `source_sha256` and `candidate_id` may be omitted, since the server takes them from the issued batch. `max_entries` limits one request and atomic transaction, not the logical plan, Whole-Index, or Managed Scope. When `remaining` is nonzero, call Maintain again after the successful Apply and continue from the new preimage; never shrink Index coverage or slice a returned batch to satisfy transport limits.

   When evidence is insufficient, do not guess, apply a template, or generate unsupported cognition merely to eliminate follow-up work; since 0.2.0 `aoci_report` writes nothing, so carry such uncertainty through `aoci_maintain` findings and Guide.

8. Obey structured tool states and safety boundaries:

   - `repair_required`: on `aoci_maintain`, `status=repair_required` with `result=authoring_required` is the normal authoring-batch pickup state (not a failure); on `aoci_update_entry`, `repair_required` with `findings` means the write was rejected, so repair only the explicitly identified candidates and resubmit the complete current machine-issued batch;
   - `stopped`: end that write attempt and inspect `failed_step`, error, formal-write evidence, and Recovery. In auto mode, a proven zero-write closure is followed by a fresh Plan; a complete Intent with provable postimage is resumed; a policy-selected Rollback with exact preimage is completed and replanned. Stop the user task only when proof is unavailable, third-party bytes conflict, approval or external action is required, or another real safety boundary applies;
   - never ignore conflicts, approvals, human decisions, permissions, or safety signals; and
   - after alignment, do not repeat maintenance or writes; `refresh_ready_for_overview` is a checkpoint fact, and the Agent decides whether to request an ordinary complete Overview for its next phase.

   If any managed object changes after maintenance completes, the previous result is invalid. Complete closing again from the new final stable state.

9. When the user limits only business-file scope and does not explicitly forbid repository-managed assets, AOCI-managed assets may be updated during closing to preserve cognition consistency. Distinguish them from business files in audits and commits.

   When the user explicitly forbids changes to `aoci.txt`, `.aoci`, metadata, or any additional file, obey that restriction, do not write, and report any remaining inconsistency accurately.

### Specialized workflows

Initialization, complete-index generation, Header generation, Entries generation, database-structure indexing, Curation, human review, and failure recovery must follow only the instructions, commands, and safety stops returned by the current AOCI Guide or tool at the corresponding stage.

Do not preload, guess, or reconstruct these specialized workflows. The relevant Guide, tool descriptions, model Prompt, and CLI help provide platform invocation, request format, batch limits, approval rules, index-format details, and recovery steps as needed.
<!-- aoci:end -->
