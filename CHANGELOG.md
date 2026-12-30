# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Fixed

- **Upgrading in place no longer leaves a `beadle-email` that macOS kills on
  launch.** `make install` and `install.sh` copied the new binary over the
  installed one, reusing its file; macOS then killed every launch (exit 137)
  because the cached code signature no longer matched. Both now write a new
  file and rename it onto the installed name. `make install` honors
  `INSTALL_DIR` (default `~/.local/bin`).

- `beadle-email serve` no longer waits up to 30 seconds at exit for a mail
  server that has stopped answering.

- `beadle-email serve` exits with status 0 when stopped by SIGTERM or SIGINT. It
  printed `Error: context canceled` and exited 1.

- `beadle-email serve --transport ws` exits within a few seconds of a stop
  signal. An unfinished HTTP request could keep it running indefinitely.

- The WebSocket server no longer hangs a session on a reply longer than 64 KiB,
  on a client that stops reading, or on a second client; it disconnects the
  last two. Clients still cannot log in to this transport, because the server
  does not disclose its access token (PL-2718).

- `make check` no longer fails in one checkout on lint findings recorded in
  another: the strict lint step keeps its cache per checkout, under `.tmp/`.

- Resolve telemetry settings from the declared `~/.punt-labs/beadle/` home
  directory, and keep enable/disable serialized even when callers use
  different temporary directories. When upgrading, let any in-flight
  enable/disable command finish before running either command with the new
  binary: older versions do not use the checkout lock.

- `beadle-daemon` starts biff for its workers with
  `mcp-proxy --config biff --profile-version 1`, as biff's own plugin does. A
  daemon command that lists `biff` under `mcp_servers` needs mcp-proxy 0.7.0
  or newer, the profile from `biff proxy-profile install`, and biff's daemon
  running. If the profile is missing or invalid, the stage fails with an error
  that names the fix.

- MCP cancellation requests over stdio now reach queued `beadle-email` tool
  calls, so they start with a canceled context (mcp-go 1.5.0).

- **An unclosed code fence in `CLAUDE.md` runs to the end of the file
  (PL-1087).** Claude Code's Markdown lexer treats a fence that never closes
  as code through EOF, so an `@`-import after it never loads.
  `beadle-email enable` now refuses (`ErrUnclosedFence`), before granting any
  rule, instead of appending an inert import; an import before the open fence
  is unaffected. A triple-backtick inline span such as ```` ```x``` ```` is
  not a fence.

### Changed

- Contributor instructions follow ethos 6.0.0: `docs/process.md` and
  `.claude/rules/delegation.md` use its pipelines (`build`, `design`,
  `diagnose`, `document`, `conceive`, `accept`), start runs with
  `ethos pipeline start`, and assign the reviewer, tester and QA seats per
  stage.

- Align repository enablement with Punt Labs' scoped standard: personal by
  default, shared on request, with opt-out, pinned guide refresh, and the same
  controls from the CLI, MCP and slash command. Hooks, inbox polling and
  operational MCP tools stay dormant in disabled checkouts. Disable removes
  beadle's exact grants without deleting the guide or local data.

- Add private local usage telemetry through `punt-observe-go` (PL-1317):
  versioned, closed-set CLI, MCP and daemon decision spans with outcomes and
  elapsed duration. Store at `~/.punt-labs/beadle/telemetry.db`; honor both
  environment off switches and tool-wide JSON configuration vetoes.
  Capture is independent of logs, excludes content and identifiers, and
  never changes command or tool results.

- Adopt shared `punt-observe-go` diagnostics (PL-1317): CLI, MCP and daemon
  processes write private, rotating `~/.punt-labs/beadle/logs/beadle.log` files.
  Remove per-binary sinks and stderr tees; enable durable Debug with verbose
  mode or `BEADLE_DEBUG`. Replace content-bearing diagnostic fields with safe
  metadata and byte counts; escape diagnostic errors and subprocess stderr,
  retain summaries for content-bearing failures, and log security rejections
  at Warning.

- **`beadle-email enable` allows each surface broadly with exact `ask`
  carve-outs (PL-718, punt-kit#471).** It adds `Bash(beadle-email:*)`,
  `mcp__plugin_beadle_email__*` and `Skill(beadle:*)` to
  `permissions.allow`, and `ask` rules for `serve`, `install`, `uninstall`,
  `enable`, `disable`, `identity set`, `contact add`/`remove`, and the
  `enable`, `switch_identity`, `add_contact` and `remove_contact` MCP tools.
  Those prompt even though the broad allow matches; new safe commands, MCP
  tools and skills work with no rule update. There is no `-*` catch-all, so
  `beadle-email --version` and `--help` do not prompt (punt-kit DES-039);
  `enable` strips `Bash(beadle-email -*)`, `identity -*` and `contact -*`
  from a repo an earlier version enabled, and `disable` removes them. Both
  touch only rules `.beadle-granted.json` records, so a hand-written one
  stays. Only the plugin's MCP namespace is
  granted, since `install` registers a native server only with
  `--standalone`; `mcp__beadle-email__*` is dropped. `disable` removes every
  rule its record lists, from either tier, including rules retired from the
  set, and never creates an absent tier. CLI `send`/`reply` parity with the
  MCP send path's recipient checks and encryption is tracked in PL-1047.

- **Formal-methods seats added to the beadle team.** `jms` (z-specialist,
  Spivey) and `jra` (b-specialist, Abrial) join the roster — beadle carries
  Z schemas for the daemon pipeline and trust model (`docs/*.tex`,
  beadle-8zti), so they are first-class members. Both roles are opus
  (model-checking and proofs); see the model-tier entry below. The vendored closure
  is re-run to 11 identities; `ethos doctor` passes "Repo-only completeness:
  11 identities resolve with no global fallback". delegation.md gains the
  Z and B evaluator rows (jms↔jra).
- **The ethos team is now product-scoped and the vendored tree is a
  verified closure.** `.punt-labs/ethos/teams/beadle.yaml` names the nine
  seats this repo dispatches (CEO, COO, Go, Go toolchain, security,
  infrastructure, CLI, test, QA); `.punt-labs/ethos.yaml` sets
  `resolution: repo-only`; `ethos vendor --team beadle --apply --prune`
  wrote the catalog as that team's closure and recorded it in
  `.vendor.yaml`. The previous 17-member org `engineering` team (PR #293)
  generated 15 agents per session for a repo whose 33 closed missions had
  only ever dispatched four handles; it is now 7 agents plus the three
  review-checklist agents, and 136 catalog files no identity referenced
  (personalities, roles, talents, writing styles) are gone, alongside the
  8 off-team identities and 15 hand-written agent sources. `ethos doctor`
  passes "Repo-only completeness: 9 identities resolve with no global
  fallback" (beadle-56zd).
- **QA and test seats scoped to every tier, not only the Go suite.** The
  `qa-engineer` role now names the installed binary, the `beadle-email`
  and `beadle-daemon` entry points, `install.sh`, the `scripts/`
  directory, the example recipes, and the manual live-mailbox tier from
  `docs/TESTING.md`, and carries an `output_format` (verdict, expected-vs-
  actual table, verified/inferred/unknown). `test-engineer` names the
  `testserver`, `daemontest`, and `-tags integration` tiers. Both edits
  live in the role YAML because that is what the generator reads; the
  hand-written `.punt-labs/ethos/agents/*.md` files were never an input
  and are removed.
- **Model tiers corrected to opus only where it earns its place.** opus is
  reserved for djb (security — a wrong call ships a trust defect) and the
  two formal-methods seats jms/jra (model-checking and proofs). The
  implementation and execution roles — go-specialist, go-toolchain,
  infra-engineer, test-engineer, qa-engineer — are sonnet. This undoes the
  opus-everywhere tiering PR #293 introduced and PR #308 initially carried
  forward.

### Removed

- Three unused test helpers: no-expiry GPG key creation, unsigned
  trusted-message construction, and manual SMTP fixture shutdown.

- `.punt-labs/ethos/missions-closed/` (66 files, 408 KB of exported
  contracts and results) is no longer tracked; the mission store is
  `.punt-labs/local/ethos/`, and no sibling repo tracks exports.
- A stale `.punt-labs/ethos/.git` gitdir pointer to the retired
  `punt-labs/team` submodule, plus the `.biff` and `.claude/settings.json`
  that clone carried. The pointer made git and `ethos doctor` treat the
  vendored tree as a separate working tree, which hid a mis-rooted
  `.punt-labs/ethos/.punt-labs/local/` runtime zone and blocked the
  DES-079 storage checks. The orphan `.git/modules/.punt-labs/ethos`
  directory and `submodule..punt-labs/ethos.*` config entries are
  per-clone residue outside the tree; remove them by hand.

### Security

- `install.sh` downloads the binary and its checksums over HTTPS only, and
  refuses a redirect to plain HTTP.

- Update Gorilla WebSocket to `v1.5.4-0.20240701034025-d67f41855da4`
  to fix weak WebSocket masking randomness (GO-2026-6278).

- Clear 3 open Dependabot alerts (1 high): `google.golang.org/grpc`
  1.83.1 → 1.83.2 (GHSA-2v4p-qf9q-27wj) and the `go.opentelemetry.io/otel`
  modules 1.45.0 → 1.47.0 (GHSA-q7gw-24fr-5p69).

- Go toolchain pinned to go1.26.12, which fixes five standard library
  vulnerabilities in `net/http` and `mime/multipart` that beadle's code
  reaches: GO-2026-7037, GO-2026-7039, GO-2026-7049, GO-2026-7051 and
  GO-2026-7052. It also carries the go1.26.11 fix for GO-2026-6859 (HTTP/1
  server crash from a `MaxBytesReader` header race). `golang.org/x/net` moves
  0.60.0 → 0.64.0 for its copies of GO-2026-7051 and GO-2026-7052.
  The pin lives in two places that must agree: the `go.mod` `toolchain`
  line, which CI reads through `go-version-file`, and the Makefile's
  `GOTOOLCHAIN` export, which every `make` target forces for its `go`
  invocations.

## [0.17.0] - 2026-11-07

### Removed

- **The push-guard `PreToolUse` hook (`no-push-to-main.sh`) is gone.**
  GitHub branch protection on `main`, with zero bypass actors, is the
  real enforcement; the hook was a 50-line convenience layer that never
  added protection of its own, and no sibling repo carries one. An
  attempt to fix its worktree false-deny grew it to a 586-line shell
  parser over three review rounds on an unmerged branch, and each round
  surfaced a new class of under- and over-deny, so the operator ruled
  to remove it rather than merge that work (beadle-fc6o).

### Added

- **`beadle-daemon` now actually persists pipeline records, and its crash
  recovery actually runs.** Both features existed in code and neither
  worked: `Executor.Store` was never assigned outside tests, so every
  `save()` was a silent no-op and nothing reached disk, which in turn meant
  the startup sweep for pipelines a dead daemon left `"running"` always
  scanned an empty directory. The code read as though a durable record and
  crash recovery both existed; if the daemon died mid-job the sender who
  emailed it waited forever with no trace the job had started. The store is
  now threaded from `cmd/beadle-daemon` through `NewMailHandler` into the
  `Executor` — the same instance the startup sweep uses, so both halves
  agree on one directory — and a pipeline orphaned by a daemon crash is
  marked failed with `"daemon stopped while pipeline was running"`. Per
  `PipelineStore.LoadRunning`'s trust boundary, state read back from disk is
  still only relabelled and saved, never resumed: on-disk JSON is untrusted
  input and must not drive execution (beadle-aw4).

- **Pipeline records are pruned after 30 days (`PipelineStore.Prune`).**
  Each record carries email metadata (sender, subject, message ID) plus
  every stage's output, so unbounded retention is a data-retention concern
  and not only a disk one. Thirty days is long enough to debug a failed run
  days later, short enough that a long-lived mailbox does not accumulate an
  open-ended audit trail. A record still `"running"` is never removed
  regardless of age, and pruning is deliberately sequenced after the stale
  sweep so a pipeline just marked failed becomes eligible in the same pass.
  **Pruning currently runs only at daemon startup**, so a daemon that never
  restarts never prunes — periodic pruning is tracked as beadle-721a. The
  30-day window is an engineering default, not a ratified data-retention
  policy; if beadle mail ever carries regulated content it needs a policy
  owner rather than a default.

- Release assets now include `beadle-daemon` for all four platforms,
  matching `beadle-email`'s existing build/upload loop (beadle-5ma).

### Changed

- **Delegation docs: continue an agent across rounds instead of respawning
  it.** `delegation.md` and `docs/WORKFLOW.md` now distinguish spawning a fresh
  agent (a stage's first pass, or unrelated work) from continuing one via
  `SendMessage` (the same work re-examined — a reviewer verifying a fix to its
  own findings, a worker reworking its round). A fresh agent re-reads the diff
  and re-derives context it already built; continuation keeps the findings list
  and code model, so a review round 2 is "did they address what I said?" rather
  than a cold re-read. Bounded to within a round-trip on one piece of work.
- **Permission rules are repo-level, granted by `beadle-email enable`.** The
  SessionStart hook used to create `~/.claude/settings.json` if needed and add
  `mcp__plugin_beadle_email__*` (or the `-dev` glob), `mcp__beadle-email__*`
  and four `Skill(...)` rules to it in every session. Now `beadle-email
  enable` (and the MCP `enable` tool) adds beadle's rules
  (`Bash(beadle-email:*)`, the MCP wildcards and the `Skill(...)` rules) to the repo's
  `.claude/settings.json`, prints each one, and `disable` removes exactly
  those. It refuses a malformed or symlinked settings file and the home
  directory, and never grants the `beadle-dev` rules. `beadle-email
  uninstall` no longer edits `~/.claude/settings.json`; delete rules earlier
  versions wrote there by hand
  ([punt-kit#396](https://github.com/punt-labs/punt-kit/pull/396)).
  Security hardening of that edit (beadle-s5yx): every access to `.claude/`,
  the lock file included, goes through one `os.Root` handle, so a `.claude`
  or lock symlink swapped in during the lock wait cannot redirect a read or
  write out of the repo. Unrelated settings keep their key order, number
  text (integers above 2^53 included) and escaping byte-for-byte; only
  `permissions.allow` changes. `disable` removes only the rules `enable`
  added, recorded in `.claude/.beadle-granted.json` (commit it with
  `settings.json`), so a rule the repo allowed beforehand survives. `enable`
  grants rules only after the import registers and rolls them back if a
  later step fails; `disable` revokes before clearing the marker.
- **Inbox polling accepts `2m` and `3m`.** The allowed interval set had
  nothing between `1m` and `5m`, so the only way to poll an agent mailbox
  at least every three minutes was the one-minute floor. The set is now
  `1m, 2m, 3m, 5m, 10m, 15m, 30m, 1h, 2h`; the `set_poll_interval` MCP
  tool, the `/inbox` skill, and every error message list the same set,
  and the README example config uses `3m` instead of `30m`. Poller
  first-poll suppression and its minimum interval are unchanged
  (beadle-1ljl).
- **BREAKING: `beadle-daemon` now loads zero commands when `daemon.json` is
  absent, instead of loading every command file unsigned.** DES-035
  (previous entry below) preserved a legacy fallback for a genuinely
  absent `daemon.json`, returning to the pre-DES-035 unsigned-loading
  behavior. That contradicted `docs/ARCHITECTURE.md`'s "zero agent
  authority" invariant and defended a backward-compatibility need that
  does not exist, since nothing consuming this feature has shipped yet
  (beadle-kua). An absent `daemon.json` now behaves identically to a
  present-but-unresolvable one: command loading is disabled entirely,
  `daemon.LoadCommands` is never called, and the daemon starts with zero
  commands. Mail polling and the MCP server are unaffected either way. The
  absent case still logs nothing at Error — it remains the ordinary,
  expected "not configured yet" state, distinct from a misconfiguration.
  Anyone relying on unsigned command loading with no `daemon.json` must
  now configure `owner_handle`/`owner_gpg_key_id` and sign their command
  files (no `beadle sign` tooling exists yet — tracked as beadle-7gm).

### Security

- **Go toolchain pinned to 1.26.10** (was 1.26.6). `govulncheck` reported
  ten Go standard-library advisories reachable from beadle's code
  (`GO-2026-6603`, `-6605`, `-6607`, `-6608`, `-6610` through `-6613`,
  `-6617` in `net/http`, `mime/multipart`, and `crypto/tls`, all fixed in
  1.26.9; `GO-2026-6809` in `crypto/x509`, fixed in 1.26.10), which turned
  the `vulncheck` gate red on main and on every open PR. The toolchain
  bump clears all ten. Rides with the `mark3labs/mcp-go` 1.1.0 → 1.2.1
  and `astral-sh/setup-uv` 10.2.0 → 10.3.0 Dependabot bumps (#273, #274),
  which could not merge until the gate was green.

- **`internal/daemon.VerifySignature` now performs real GPG signature
  verification** (DES-034), replacing a hard-coded `return nil` that made
  the "zero agent authority" invariant unenforceable — anything trusting
  the old stub's return value was trusting nothing at all. Verification
  signs/checks the canonical YAML re-serialization of a command file
  (`Signature` cleared), imports only the configured owner's key into an
  isolated GNUPGHOME per check, asserts exactly one key with that exact
  40-hex fingerprint landed there, checks its expiry against that same
  isolated keyring, and classifies the outcome via GnuPG's `--status-fd`
  machine-readable protocol rather than locale-dependent stderr matching.
  `pgp.CheckKeyExpiry` gained a `Homedir` functional option so expiry is
  checked against the same key material the signature is verified
  against, never a stale ambient-keyring copy. This function had no
  caller at merge time; wiring it into the daemon's command-file loader
  is DES-035 (`docs/wire-verifysignature.md`), tracked under beadle-iru
  — see `docs/gpg-signature-verification.md` for `VerifySignature`'s own
  design.
- **`VerifySignature` is now wired into the daemon's command-file loader**
  (DES-035, `docs/wire-verifysignature.md`), closing the gap the entry
  above left open — this is what actually makes the "zero agent
  authority" invariant enforceable, not just implemented. A new
  `internal/daemon.Config` (`daemon.json`) names the owner key via
  `owner_handle` (resolved through ethos, `internal/identity.Resolver`)
  or `owner_gpg_key_id` (a direct 40-hex fingerprint, for a no-ethos
  deployment); setting both is rejected as ambiguous. `LoadCommands` and
  `loadCommand` now take a `gpgBinary`/`ownerKeyID` pair and call
  `VerifySignature` immediately after YAML decode, before
  `validateCommand` — but only when `ownerKeyID != ""`, so an
  unconfigured daemon has zero behavior change. A missing or
  unresolvable owner-key configuration disables command loading only —
  never mail polling or the MCP server, which have no dependency on it —
  logged at Error except for the common, expected case of no
  `daemon.json` at all (an absent-file `LoadConfig` error), which stays
  silent. Enforcement is opt-in until an operator configures
  `daemon.json`; there is not yet a `beadle init`/`sign` onboarding flow
  to make that configuration step easy.

### Fixed

- **`beadle-daemon` no longer hands a pipeline stage's email body, stage
  args, or prior stage output to the worker through the tracked ethos
  mission contract.** `buildStageContract` wrote all three into the
  contract's `context` field, and ethos PR #539 (DES-080) redacts every
  mission-record writer, so on a future `ETHOS_VERSION` bump a worker
  reading its own contract would have seen `[redacted-email]` and a
  scrubbed body with no error or test failure on beadle's side. The
  payload now travels only through the per-spawn, untracked system prompt
  file (`StagePayload`, `BuildSystemPromptForTools`), which reaches the
  worker before its first turn regardless of which built-in tools the
  recipe grants; the contract carries a fixed reference naming the
  pipeline and stage. Each payload field is fenced with a per-render
  nonce so sender-controlled text cannot forge a field boundary, the body
  is sanitized and capped exactly once with its truncation and
  sanitization state stated in the fence header, and a CLI stage's 1MB
  output cap is reported with the value it describes instead of a marker
  spliced into the bytes passed between stages. The auto-reply, which the
  sender reads, additionally gets a fixed daemon-authored
  `[output truncated at 1MB]` notice. The stage output stays raw between
  stages and is sanitized only where it is rendered into the fence. A
  pipeline record now persists `body_truncated` and `body_sanitized`. DES-038, `docs/email-payload-handoff.md`
  (beadle-4gm1).

- **Mission workers can reach their MCP servers on a provisioned host.**
  The daemon handed each worker an MCP config naming `ethos`,
  `beadle-email`, and `biff` by bare command, which Claude Code resolved
  against the worker's deliberately restricted PATH; none of the three
  provisioning targets install into that PATH, so every worker on a
  correctly provisioned host started unable to connect to its own
  servers. `BuildMCPConfig` now resolves each selected server's command
  to an absolute path in the daemon's own environment and writes that
  into the per-spawn config; the worker's PATH is unchanged and plays no
  part. A binary missing at spawn time fails the pipeline stage before
  any worker starts, naming the entry and command, the same preflight
  path declared env vars already use. Found by Qodo on PR #280; design
  in `docs/worker-mcp-path.md`, DES-037 (beadle-tsku).

- **The daemon's built-in `ethos` MCP server entry named a subcommand
  ethos does not have.** `DefaultMCPRegistry` declared `ethos mcp`; the
  installed CLI starts its stdio server with `ethos serve`. No shipped
  recipe names the entry yet, so the defect was latent, and it would have
  surfaced as a silent spawn failure the first time one did. The entry
  now says `serve`, and a new test runs every stdio entry's real binary
  with `--help` and requires exit 0, the literal `Usage:`, and the entry's
  own subcommand path in the output, so a registry entry that names a
  subcommand its binary lacks, or a binary with no provisioning story in
  `make test`, fails on every host rather than only in CI (beadle-f34m).

- **`beadle-email serve` rejects stray positional arguments.** It used
  to start the MCP server on `beadle-email serve bogus` and exit 0 at
  EOF; it now refuses the argument before any IMAP dial, matching
  `ethos serve` and `biff mcp` (beadle-f34m).

- **`TestOnNewMail_EndToEnd` asserts a pipeline record actually reaches
  disk.** The daemon harness checked the spawner but never the store, so
  the un-wired `Executor.Store` that the record above fixes was invisible
  to it. The table now carries the expected on-disk status per row, and a
  can-fail proof (removing the store wiring breaks only the positive row)
  is recorded in the commit history (beadle-fbhp).

- **A daemon command's `prompt` was silently truncated at 500 runes when it
  became a mission's `success_criteria`.**
  `internal/daemon.buildStageContract` escaped `cmd.Prompt` with
  `escapeYAMLValue`, whose rune cap exists to bound *adversarial*
  email-derived metadata (`message_id`, `from`, `subject`). A command's
  prompt is neither adversarial nor short: it comes from a GPG-signed
  command file and carries the worker's actual task instructions. It was
  being cut mid-sentence with no marker and no log — observed live, when a
  spawned worker noticed and reported that its own success criteria ended
  mid-word. `cmd.Prompt` now uses the uncapped `escapeYAMLPipe`; the
  adversarial metadata fields remain capped, proven by a test that parses
  the generated contract and asserts both properties at once (beadle-bvo).

- **Five guard clauses in the mail-triggered pipeline abandoned work with no
  log line.** `internal/daemon`'s auto-reply path and `fireElse` between them
  had five early returns that left an operator with a pipeline that simply
  never replied and nothing to diagnose from. Most consequential:
  `fireElse`'s unregistered-`reply`-command branch, whose own doc comment
  claimed the case *was* logged — so with no `reply.yaml`, or one whose
  signature failed at startup, every failed pipeline logged `"pipeline
  failed, else handler"` at Error and returned without notifying the sender,
  while the operator reasonably read that line as meaning the sender had been
  told. All five now log with the pipeline ID and the underlying error. The
  two auto-reply configuration guards log at Error rather than Warn: a signed
  `reply` command that declares an arg the daemon never supplies, or names an
  unregistered runner, fails on every pipeline forever rather than
  transiently. A failed auto-reply is now also recorded on the pipeline
  record via `Error`, which previously reported success with the failure
  visible only in an ephemeral log line (beadle-5k5).

- **`beadle-daemon`'s mail-triggered `ClaudeRunner` execution path never
  actually worked against a real `ethos` CLI, ever, until now.**
  `internal/daemon.buildStageContract` generated a mission contract with
  `inputs.args` and `inputs.pipeline_output`, both unknown fields under
  `ethos mission create`'s strict-decode schema — every real invocation
  failed at contract creation with `inputs: unknown field "args"`. This
  went undiscovered because `VerifySignature` had zero callers until
  DES-035 shipped, so no signed command file had ever loaded successfully
  in a live daemon before, and this was the first real inbound-email
  trigger run against a correctly configured `beadle-daemon`. Fixed by
  moving the stage's args and prior-stage pipe output into the
  top-level `context` field (a documented, valid field) instead of
  inventing unrecognized `inputs` sub-fields; `inputs.trigger` is
  unchanged. New regression test shells out to the real `ethos` binary
  (same as production) and asserts the generated contract is accepted,
  not just a string-shape check on the Go side — the entire failure mode
  here was "never validated against the real CLI."
- **`pgp.CheckKeyExpiry` now rejects a key whose expiry date has actually
  passed, not just a key with no expiry field set.** Previously it only
  checked that a `pub`/`sub` record's expiry field was present and
  non-zero — since gpg keeps that field's timestamp unchanged whether or
  not the date has passed, a genuinely expired key was silently accepted
  as valid. This is a real behavior change on the already-shipped
  outbound email-signing path (`internal/pgp/sign.go`'s two existing
  callers): an owner whose signing key has already expired will now
  correctly fail to sign, where before this went undetected. It also
  extends to any signing-capable subkey. `CheckKeyExpiry`'s own gpg
  subprocess handling is now symmetric with the rest of the file's
  exec-failure classification — a legitimate non-zero exit (e.g. the
  keyID genuinely not found) is parsed as a domain outcome, and only a
  true process-start failure surfaces as an unwrapped operational error.
  Found and fixed during full-diff pre-PR review of the `VerifySignature`
  work above, not part of its original scope.
- **`internal/daemon.VerifySignature`'s status-line classification now
  recognizes GnuPG's `EXPKEYSIG`/`EXPSIG` outcomes**, mapping an
  expired-key signature to `ReasonKeyExpired` instead of the generic
  "unrecognized gpg verification outcome" it previously fell into.

## [0.16.5] - 2026-08-29

### Fixed

- **`doctor` and `status` now share one config-resolution precedence,
  implemented once in `email.LoadIdentityConfig`, and both respect an
  explicit `-c`/`--config` override.** `doctor` previously always loaded
  `email.DefaultConfigPath()` and never fell back to the identity-scoped
  config the way `status` did — so `doctor` always honored an explicit `-c`
  on `main`, but reported against the default file even when an identity
  resolved and had its own config. `status`, conversely, unconditionally
  preferred the identity-scoped config whenever identity resolution
  succeeded, silently ignoring an explicit `-c`/`--config`. The
  identity-config-with-fallback precedence rule — previously duplicated,
  with these inconsistent semantics, across `internal/email/poller.go`,
  `internal/mcp/poll_tools.go`, `cmd/beadle-email/admin_cmd.go`,
  `cmd/beadle-email/email_cmd.go`'s `resolveConfig`, and
  `internal/mcp/tools.go`'s `resolveIdentityAndConfig` — is now implemented
  once, in `email.LoadIdentityConfig`, with `poller.go`'s existing
  fail-closed behavior (a corrupt identity config is a hard error, never
  silently masked by an older fallback file) adopted as the one standard.
  `doctor` and `status` call it only when `-c`/`--config` was not explicitly
  passed; an explicit flag always wins and skips identity-config lookup
  entirely. `install`'s doctor step invokes `doctorCmd` with no flag forced,
  so it reports on whatever config is actually in effect — the just-written
  root config when no identity resolves or its config is absent, or the
  identity-scoped config when one exists and loads cleanly — matching what a
  bare `doctor` invocation reports immediately after install.

- **`list`, `search`, `read`, `send`, `reply`, `move`, `mark`, and `folders`
  now fail closed on a corrupt identity-scoped config, instead of silently
  falling back to the explicit `--config` path, and now also honor an
  explicit `-c`/`--config` the same way `doctor`/`status` do.** These
  commands share `resolveConfig`, which previously logged a warning and fell
  back to the explicit config on *any* identity-config load error, including
  a corrupt or malformed file — the same failure mode the `doctor`/`status`
  fix above eliminates, but on the live mail-sending path instead of just
  health checks. `resolveConfig` now calls `email.LoadIdentityConfig` for
  that decision: identity-resolution failures upstream of a known identity
  (no resolver, a resolve error, an unavailable data or identity directory)
  still fall back silently, unchanged; once an identity is known and its
  directory exists, a corrupt identity config is now a hard error. Fixing
  `doctor`/`status` first without these eight commands left a real
  diagnostic hole — `doctor -c X` could report OK while every mail command
  still consulted a different, possibly-corrupt identity config `doctor`'s
  `-c` had bypassed checking — so `resolveConfig` is now flag-aware too:
  when `-c` is passed explicitly, that exact path is used directly and
  identity-config lookup is skipped entirely.

- **`internal/email/poller.go`'s background poll loop and
  `internal/mcp/poll_tools.go`'s `set_poll_interval` no longer risk a panic
  on a `HOME`-resolution failure.** Both fell back to
  `email.DefaultConfigPath()` when the identity-scoped config was absent
  (`os.ErrNotExist`), and `DefaultConfigPath()` panics via
  `paths.MustDataDir()` on a `HOME`-resolution failure — so a poll tick or
  tool invocation that fell back could crash the process instead of
  returning an error, a robustness regression for a long-running background
  goroutine and an MCP handler, neither of which may crash on an environment
  failure. Both now build the fallback path via the non-panicking
  `paths.DataDir()` and return a clean error instead.

- **`switch_identity`'s preflight config check no longer hand-rolls the
  identity config path or discards `paths.DataDir()`'s error.** It now uses
  `paths.IdentityConfigPath(id.Email)` — the same helper
  `email.LoadIdentityConfig` consults — instead of duplicating that layout
  with `filepath.Join(beadleDir, "identities", id.Email, "email.json")`, and
  logs a `paths.DataDir()` resolution failure instead of silently discarding
  it with `beadleDir, _ := paths.DataDir()`.

- **`.envrc` is tracked again, and `docs/ARCHITECTURE.md`'s cone-mode claim is
  corrected.** PR #238 untracked `.envrc` on the theory that git-subdir's
  cone-mode sparse checkout materializes every root-level file to plugin
  consumers regardless of the `"path": "plugin"` scoping. That theory is
  disproven: direct inspection of
  `~/.claude/plugins/cache/punt-labs/<plugin>/<version>/` for every
  punt-labs git-subdir plugin, including a fresh beadle v0.16.4 install via
  `beadle/install.sh`, shows the installed cache contains only the `path`
  directory's contents — no root-level files reach a consumer's disk.
  `.envrc` is retracked, matching every other punt-labs repo that tracks a
  canonical `.envrc`.

- **`.punt-labs/ethos/` is now an inline vendored copy of the `punt-labs/team`
  registry, tracked in git, matching every other punt-labs repo.** This repo
  used a git submodule for it from #77 (2026-03-30) until #227
  (2026-08-18), which dropped it under the theory that a `git-subdir`
  install's cone-mode sparse checkout still fetches a submodule's gitlink
  regardless of path — the same payload-leak theory the `.envrc` fix above
  disproves for plain tracked files (a submodule's gitlink genuinely is
  fetched by any `--recurse-submodules` clone; a plain file is not — that
  half of #227's reasoning holds). #227 never replaced the submodule with
  an inline vendored copy, leaving the `ethos` CLI's agent personas and
  delegation worker/evaluator roster (`bwk`, `mdm`, `rop`, etc.) —
  `.claude/agents/<handle>.md` generation, `ethos identity list`, the
  session roster — entirely dependent on whatever happened to already be
  populated in a machine's global ethos directory — silently broken on any
  fresh machine. `beadle-email`'s own identity resolution was never
  affected by this gap and is unchanged: it has always read the operating
  identity's YAML from the global `~/.punt-labs/ethos/identities/<handle>.yaml`,
  by design, regardless of any repo-local copy.
  `.punt-labs/ethos/{identities,personalities,writing-styles,talents,roles,teams}/`
  are now tracked, `docs/setup-guide.md`'s identity step (which still described the
  `git submodule init` flow #227 dropped) is corrected, and `CLAUDE.md`'s
  Identity section now documents
  both layers accurately: the vendored copy supplies the `ethos` CLI's
  personas, while `beadle-email`'s own identity resolution continues to read
  the global directory.

## [0.16.4] - 2026-08-19

### Changed

- **The shippable plugin surface moved to `plugin/`, so a marketplace install
  fetches only the plugin.** `.claude-plugin/`, `commands/`, and `hooks/` now
  live under a single `plugin/` directory, which lets the marketplace entry use
  Claude Code's `git-subdir` source (`"source": "git-subdir"`, `"path":
  "plugin"`). That source is a blobless partial clone plus a `sparse-checkout
  set --cone`, so an install stops fetching whole directories: `cmd/`,
  `internal/`, `docs/`, `scripts/`, `.github/`, `.beads/`, and this repo's own
  `.punt-labs/` working data and `.claude/` dev config are all absent. Measured
  against this branch on GitHub: 29 files / 253 KB of working tree (672 KB
  including `.git`) versus 227 files / 12 MB (18 MB including `.git`) for the
  equivalent shallow full clone today's `url` source performs — 7.8x fewer
  files and 35x less working tree. Nothing in the surface reaches outside
  itself at runtime — the MCP server is the `beadle-email` binary on `PATH`,
  and the two hook scripts depend only on `$HOME`, `jq`, and that binary — and
  `${CLAUDE_PLUGIN_ROOT}/hooks/*.sh` in `hooks.json` stays correct because the
  whole `hooks/` directory moved together. The repo's own references did break
  and are fixed: `make deploy-commands` reads `plugin/commands/*.md`, and both
  release scripts point at `plugin/.claude-plugin/plugin.json`. No user-visible
  behavior change; existing installs are unaffected until the marketplace entry
  is repointed.
- Note for anyone trimming the payload further: cone mode always materializes
  the files sitting in the *repo root*, so 224 KB of root-level documents
  (`DESIGN.md` at 115 KB, `CHANGELOG.md` at 45 KB, `README.md` at 18 KB) still
  travel with an install — 88% of what remains. `plugin/` itself is 29 KB.
  Shrinking that remainder means moving root documents into a subdirectory,
  which this change does not attempt.

### Fixed

- **`session-start.sh` would have silently deployed nothing and written the
  wrong permission glob after the move.** Its `CLAUDE_PLUGIN_ROOT` fallback was
  the git toplevel, which is no longer the plugin root: `$PLUGIN_ROOT/`
  `.claude-plugin/plugin.json` and `$PLUGIN_ROOT/commands/` are both absent
  there, so the `grep '"beadle-dev"'` dev-mode probe reads false and the deploy
  loop (`shopt -s nullglob`) iterates an empty glob — neither failure prints
  anything. Demonstrated against the sparse checkout with an isolated `HOME`:
  the pre-move script reported only "Created ~/.claude/settings.json" and
  allowed `mcp__plugin_beadle_email__*`, while the fixed script reported
  "Deployed commands: /beadle /contacts /inbox /mail /send" and allowed
  `mcp__plugin_beadle-dev_email__*`. The fallback is now the script's own parent
  directory, which is the plugin root both in an installed plugin and in a dev
  checkout, and needs no git at all. It also now asserts that
  `.claude-plugin/plugin.json` actually exists under the resolved root before
  trusting anything derived from it, and skips with the resolved path in the
  message when it does not — so the next relayout or misconfigured
  `CLAUDE_PLUGIN_ROOT` produces a loud, actionable skip instead of re-creating
  this same silent zero-deploy.
- **A 9.7 MB `beadle-daemon` binary was tracked at the repo root** — a `make
  build-daemon` artifact committed by accident, while `.gitignore` already
  ignored its sibling `/beadle-email`. It was 98% of the root-level payload
  (10.13 MB of 10.35 MB), and because cone mode always materializes root files,
  leaving it tracked would have dominated every git-subdir install and
  cancelled most of the restructure's win. Untracked with `git rm --cached`, so
  the local build artifact survives; root files drop from 10.35 MB to 220 KB.
- **Not one of the repo's eleven shell scripts was linted.** `make lint` ran
  gofmt, go vet, and staticcheck; CI ran the same three. The Go standard
  requires shellcheck for a project with `.sh` files, and the two plugin hook
  scripts are the plugin's entire executable surface, so an unlinted regression
  there ships straight to every install. New `make lint-shell` target, which
  `make lint` depends on and the Test workflow calls directly so there is one
  definition of the file set. That set is *discovered*, not enumerated:
  `git ls-files --cached --others --exclude-standard '*.sh'`, so a newly added
  script — even one not yet `git add`ed — is linted the first time the gate
  runs, and an empty result fails loudly rather than passing vacuously. The
  tree was already clean, so this adopts at zero findings across all eleven.

## [0.16.3] - 2026-08-19

### Fixed

- Action pin comments now state the version actually pinned.
  `actions/checkout` was labelled `# v4` on v7.0.1's SHA,
  `actions/setup-go` was labelled `# v5` on v7.0.0's, and
  `softprops/action-gh-release` was labelled `# v2` on v3.0.2's. The SHA
  is the security control, but the comment is the only part a human
  reads, so a wrong one hides a stale pin from every review. No SHA was
  changed.
- `markdownlint-cli2-action` is repinned from an unreleased commit on the
  action's default branch — ahead of every release tag including v24.2.0 —
  to the v24.2.0 release commit, and its `# v22` comment corrected. The
  workflow was already running code past v24.2.0 while the comment claimed
  v22; the pin now names an immutable released artifact rather than a
  moving branch head.

### Added

- `OPENROUTER_API_KEY` wired up in `.envrc` (canonical envrc rollout).

### Removed

- Untracked several dev- and internal-facing paths that were shipping to every
  marketplace-plugin user via the tag-clone distribution channel: `research/`
  (three files, ~90 KB including a Word doc), `meetings/` (one internal
  meeting summary), `prfaq.tex` / `prfaq.pdf` / `prfaq.bib` (product-vision
  materials, ~215 KB combined), and `.envrc` (developer environment config
  naming the credential lookup keys). These have no runtime dependency and
  the plugin distribution channel had no reason to carry them. Added
  matching entries to `.gitignore` so they cannot be re-tracked by accident.
  Extends the beadle-efv cleanup from v0.16.2 (bead beadle-efv).
- The `.punt-labs/ethos` git submodule. Claude Code clones the whole tracked
  tree — submodules included — so every plugin user received ~1 MB / 245 files
  of the org-wide identity registry (identities, roles, personalities, writing
  styles), none of it beadle-specific. Beadle already resolves identity from
  the global `~/.punt-labs/ethos/` at runtime, with `.punt-labs/ethos.yaml` as
  the repo-local pin; both that file and `.punt-labs/biff/` stay tracked. The
  submodule used an HTTPS URL, so keyless installs were never broken — this is
  payload, not a fix.
- `.ethos/missions.jsonl` — 37 append-only mission records naming internal
  handles, ticket ids, and team email addresses, tracked and therefore shipped
  to every plugin user. Nothing reads it, and a live session appends to it, so
  tracking it also dirtied the tree mid-release.

## [0.16.2] - 2026-08-13

### Removed

- A 495 KB quarry session capture transcript
  (`.punt-labs/quarry/captures/session-b35aca1d.md`, 6151 lines) is no longer
  tracked, and so is no longer carried in the published plugin payload. Plugin
  distribution clones the whole tracked tree from the tag the marketplace pins,
  so this file reached every user who installed v0.16.0 or v0.16.1. It held
  internal session deliberation — no credentials and no email addresses — but a
  session transcript is not part of the plugin and should never have been
  published (beadle-efv).

### Fixed

- Two dead `Write(path)` deny rules are gone from `.claude/settings.json`.
  Claude Code matches path-scoped permission rules only under `Edit(path)` —
  that one form covers Write, Edit, and NotebookEdit — so `Write(.env)` and
  `Write(.envrc)` matched nothing and printed a startup warning every session.
  The paired `Edit(.env)` and `Edit(.envrc)` rules remain and do all the
  enforcing, so no guard is weakened (beadle-9ku).
- `.envrc` now exports a secret only when its lookup returns a non-empty value,
  so a failed keychain or `pass` lookup no longer exports an empty variable that
  masks the failure.
- `.gitignore` excludes quarry session captures and punt CLI lock artifacts
  (`.*.lock`), so neither can be committed by accident again.

### Changed

- The `.punt-labs/ethos` submodule advances to team `58019b3`.

## [0.16.1] - 2026-07-28

### Changed

- `/inbox` now archives owner (`rwx`) mail after processing instead of leaving
  it in the inbox. The mailbox is beadle's own inbox, not the owner's review
  queue — the owner reads their own mail — so a message that has been surfaced
  (and answered by email when it asks a question) is archived, leaving only
  unprocessed mail in the inbox (beadle-g1r).

## [0.16.0] - 2026-07-27

### Added

- New-mail signal for agents (completes DES-015). The `get_poll_status` MCP
  tool's description now carries the current repo-scoped unread count (e.g.
  `(3 unread)`), updated in place by the background poller and cleared once the
  inbox is read down, so a connected agent sees new mail on its next turn. The
  MCP server also advertises an `instructions` string describing the inbox/poll
  protocol (process with `/inbox`, or set a poll interval). The count is
  bucketed (exact 1–9, then `10+`/`50+`/`100+`) and re-registered only on a
  bucket change to bound prompt-cache cost.
- Automatic repo/agent tagging on outbound email (DES-033). Every message now
  carries a `[owner/repo]` subject tag (matching the GitHub convention, and
  inserted after any `Re:`/`Fwd:` marker) plus `X-Beadle-Repo` and
  `X-Beadle-Agent` headers, so a mailbox shared by an agent across repos can be
  filtered by origin. The repo is resolved from the git `origin` remote; when no
  repo context is available the message sends untagged. Tagging is idempotent
  (replies are not double-tagged) and does not affect PGP signature
  verification.
- Per-repo inbox scoping (DES-033). `beadle-email list` and the `list_messages`
  MCP tool now show only the current repo's mail by default — the read-side
  payoff of the tagging above — via one server-side IMAP `SEARCH` matching the
  `X-Beadle-Repo` header or the `[owner/repo]` subject tag. `--all-repos`
  (CLI) / `all_repos` (MCP) widens to the whole mailbox; an unknown repo shows
  all (never hides mail); on a search error the list falls back to show-all with
  a warning. The background new-mail poller's unread count is likewise scoped to
  the current repo, so the "you have mail" signal means *your* repo. The
  `beadle-daemon` mission poller stays all-repos: owner commands are untagged and
  repo-agnostic, so the daemon must see the entire mailbox.
- `beadle-email enable` / `disable` — repo-scoped agent guidance per the org
  Tool Enable/Disable standard. `enable`, run in a repo, deposits beadle's
  agent user-guide at `.punt-labs/beadle/CLAUDE.md`, writes an `enabled`
  marker, and adds the single `@.punt-labs/beadle/CLAUDE.md` import line to the
  repo's `CLAUDE.md` (idempotent; re-running is the upgrade). `disable` removes
  the import line and the marker, leaving the guide dormant; `disable --purge`
  deletes the `.punt-labs/beadle/` directory. The `CLAUDE.md` edit is atomic,
  lock-serialized, and byte-preserving — it touches only its own import line.
  `install`/`uninstall` are unchanged and remain once-per-machine.
- Inbox reading — search, mark read/unread, and pagination. `beadle-email search`
  and the `search_messages` MCP tool query the mailbox by `from` / `subject` /
  `since` / `text` via server-side IMAP SEARCH (repo-scoped by default,
  `--all-repos` / `all_repos` to widen). `beadle-email mark [--unread]` and the
  `mark_message` / `batch_mark_messages` tools set or clear the read flag;
  reading a message never changes it (kept behind an IMAP Peek), so the scoped
  new-mail count stays a real worklist. `list` and `search` take `--offset` /
  `offset` to page beyond the first window.
- Reply to a message — `beadle-email reply <uid>` and the `reply_message` MCP
  tool. Threads the reply via `In-Reply-To` / `References` (written as top-level
  headers outside the signed body, so a PGP signature still verifies), preserves
  the `Re:` prefix and the `[owner/repo]` tag idempotently, and quotes the
  original beneath the new text. Replying is write-gated like `send_email` —
  beadle replies only to contacts granted `w`.
- `/beadle enable` / `disable` and an `enable` MCP tool — the Claude Code
  surface for the enable/disable above (Tool Enable/Disable standard §2.14).
  Both write the same `.punt-labs/beadle/enabled` marker as the CLI through one
  shared implementation, so a repo enabled from either surface is identical. The
  MCP tool takes an `action` of `enable` or `disable` (a verb, not a boolean);
  neither surface runs git — the marker is a working-tree change committed via a
  PR.

### Fixed

- Batch mark and move now report the number of messages actually changed, not
  the number requested — an operation targeting a stale or absent UID no longer
  reports a false success (it reports "M of N", naming the shortfall). On a
  transient IMAP search failure, an unread listing (including the daemon's inbox
  scan) fails closed rather than surfacing already-read mail, and a page past the
  end reports the true total instead of reading as an empty mailbox.
- beadle-email no longer double-registers its MCP server. The beadle plugin
  (which declares the server in its `plugin.json`) is now the single automatic
  source: `beadle-email install`, `install.sh`, and `doctor` all converge on it
  instead of also running a standalone `claude mcp add`. A standalone server is
  registered only via the new explicit `beadle-email install --standalone` flag
  (for a no-plugin machine), always at user scope with remove-before-add so
  re-running is idempotent; using `--standalone` while the plugin is installed
  warns that it creates a duplicate. `doctor` gains checks that flag a standalone
  server coexisting with the plugin and any project-scope registration.
- Compound CLI pipeline steps could intermittently return empty output under
  load: the last step's stdout was read from a pipe that a concurrent `Wait()`
  could close mid-read. The last step's output is now captured into a buffer
  that `Wait()` completes before it is read, so compound results are reliable.
- `disable` no longer strands a dead `@.punt-labs/beadle/CLAUDE.md` import when
  an unclosed code fence sits above it in the host `CLAUDE.md`. The scanner now
  uses balanced-pair fence detection (a dangling opener delimits nothing,
  matching the reference parser), so beadle always recognizes and prunes its own
  top-level import. The `CLAUDE.md` write lock also moved to the standard's
  tool-agnostic sibling path (`.CLAUDE.md.punt-import.lock`), so beadle
  serializes against the other Punt Labs tools that edit the same file, not just
  against itself.

## [0.15.0] - 2026-04-18

### Added

- `batch_move_messages` MCP tool: move multiple messages to another folder
  in one call. Accepts an array of UIDs, returns an aggregate summary
  ("moved N messages to Archive").
- Pipeline v2: CLI runner executes binaries directly (milliseconds, not
  45-second Claude sessions). Binary whitelist with `filepath.EvalSymlinks`
  at both load and execution time. Typed arg assembly (fixed, positional,
  named flags). 1MB output cap via `io.LimitReader`. (beadle-mvd)
- Pipeline v2: process/passthrough data flow. Commands declare `mode:
  process` (output replaces pipe) or `mode: passthrough` (side-effect,
  pipe unchanged). Initial pipe is EmailMeta JSON. (beadle-mvd)
- Pipeline v2: compound CLI steps — chain binaries (e.g., jq | biff)
  via goroutine-per-step with `io.Pipe`. First nonzero exit cancels all
  steps. Per-step stderr logging. (beadle-mvd)
- Pipeline v2: JSON output schema validation via `santhosh-tekuri/jsonschema/v6`.
  Process-mode stages validated against declared schema. `output_schema: text`
  bypasses validation. Schema compiled at pipeline start. (beadle-mvd)
- Pipeline v2: Runner interface decouples executor from spawn mechanism.
  ClaudeRunner wraps existing mission/spawner logic. CLIRunner for
  deterministic operations. Executor dispatches by `command.Runner` field.
  (beadle-mvd)
- DES-030: Multi-runner commands (claude + cli). DES-031: Pipeline v2
  data flow with process/passthrough, compound steps, JSON pipe, schema
  validation. (beadle-mvd)
- 1m poll interval option for faster testing and low-latency use cases.
  (beadle-0sv)
- Pipeline orchestrator implementation: command YAML loader with typed arg
  validation, Planner interface (Rule + LLM stub), sequential pipeline
  executor with try/else error handling, per-command MCP config wiring,
  crash-safe pipeline state persistence with startup recovery.
  (beadle-5tk, beadle-uce, beadle-5ck, beadle-85e, beadle-e3w)
- DES-027: Orchestrator design — daemon spawns Claude Code workers via
  `claude -p --bare` print mode with per-mission MCP config, system prompt,
  safety bounds, and ethos missions as control plane. (beadle-vyv)
- `beadle-daemon` binary with `run` subcommand — daemon skeleton with signal
  handling, graceful shutdown, and file-based logging at
  `~/.punt-labs/beadle/logs/beadle-daemon.log`. (beadle-nv7)
- x-bit enforcement: daemon checks sender's `x` permission before creating
  missions. `internal/daemon/` package with `MailHandler` (x-bit gate) and
  `EthosMissionCreator` (contract YAML generation + `ethos mission create`).
  Fetch capped at 20 messages to prevent first-run flood. (beadle-z16, beadle-dsv)
- Worker spawner: daemon spawns `claude -p --bare` with per-mission MCP config
  and system prompt. 30m timeout, $5 budget cap, 50 turn limit. Minimal env
  (no daemon credentials leaked to subprocess). Mission ID format validated
  before exec. (beadle-btr)
- Mission templates: generates per-mission MCP config (ethos + beadle-email)
  and system prompt with mission ID. Temp files cleaned up after subprocess
  exits. (beadle-msy)
- DES-028: Pipeline orchestrator design — missions as typed commands
  with composition. GPG-signed command YAML, typed args (no string
  interpolation), Planner interface, persisted pipeline state,
  try/else error handling, fixed-text error replies. (beadle-88g)
- DES-029: Auto-reply as pipeline stage — executor auto-appends a
  `reply` CommandCall after work stages complete. Args: `to` = original
  sender, `message` = final output. Multi-channel ready (email, chat).
  (beadle-buw)
- Auto-reply in pipeline executor: Executor.Run appends reply stage
  after planner's work stages. Else handler sends fixed-text error
  reply to originator. Missions closed between stages to release
  write_set locks. (beadle-buw)

### Fixed

- Trust gate accepts Proton E2E trusted messages (was PGP-only after
  security hardening in v0.14.1). Proton `X-Pm-Content-Encryption:
  end-to-end` + `X-Pm-Origin: internal` headers are safe when IMAP
  source is Bridge on localhost. (beadle-buw)
- Worker spawner uses real HOME instead of isolated tmpdir. MCP servers
  (ethos, beadle-email) need `~/.punt-labs/` for config. Defense layer:
  `--bare` mode and adversarial system prompt. (beadle-buw)

### Security

- CLI runner environment isolation: explicit minimal env (PATH, HOME,
  USER + declared vars). Daemon credentials (ANTHROPIC_API_KEY, IMAP
  password) no longer leak to CLI subprocesses. (beadle-mvd)
- CLI runner stderr capped at 1MB via cappedWriter. Prevents memory
  exhaustion from malicious or runaway binaries. (beadle-mvd)
- `escapeYAMLPipe` for pipeline_output: NUL-strip + YAML quoting with
  no length cap. Prevents silent truncation of large pipe values in
  mission contracts. `escapeYAMLValue` (500-char cap) unchanged for
  email subjects and short fields. (beadle-mvd)
- `fireElse` no longer accepts pipe parameter. Fixed-text error only.
  No internal pipeline state can leak to originator. (beadle-mvd)
- Transport trust required for x-bit execution: daemon rejects unverified
  messages even from rwx contacts. Only PGP-verified messages trigger
  missions. Proton E2E headers are insufficient — they are SMTP-injectable.
- PGP key bound to sender: `pgp.Verify` result KeyID checked against
  contact's registered GPGKeyID. Prevents impersonation via wrong key.
- Worker isolation: `--bare` mode, restricted PATH, adversarial system
  prompt. Real HOME preserved (MCP servers need `~/.punt-labs/`).
- Concurrency semaphore: max 2 concurrent workers (configurable).
- Adversarial robustness instructions in worker system prompt.
- Email subject removed from success_criteria — uses fixed text.
  Subject in inputs.trigger only (audit metadata, not instructions).
- escapeYAMLValue strips NUL bytes, caps at 500 chars.
- Mission ID validated at creation, not just at spawn.
- All temp dirs 0700 (owner-only).

### Changed

- Poller refactored: `*server.MCPServer` dependency replaced with
  `NewMailFunc` callback. MCP server passes a closure that fires
  `tools/list_changed` and `notifications/claude/channel`. Daemon passes a
  logging callback. Enables Poller reuse outside MCP context. (beadle-6ob)

## [0.14.1] - 2026-04-13

### Changed

- Removed `channels` declaration from plugin manifest. The MCP server still
  declares the `claude/channel` capability and the poller still fires
  `notifications/claude/channel` on new mail, but the plugin no longer
  advertises itself as a channel provider to Claude Code. Users whose
  organizations have channels disabled will no longer see a "channel
  cannot register" warning at startup. Re-enable by adding `"channels":
  [{"server": "email"}]` back to `.claude-plugin/plugin.json`. Tracking
  the client-side gate blocker in `docs/channels-testing-blocked.md`.
  (beadle-9rb)

### Added

- File-based logging for `beadle-email serve` at
  `~/.punt-labs/beadle/logs/beadle-email.log` (tee'd alongside stderr,
  append mode). Poller emits an INFO `"poller: tick"` line per poll
  with `unseen`, `previous`, and `first` fields for diagnostics.

## [0.14.0] - 2026-04-12

## [0.13.0] - 2026-04-12

### Added

- Channels support: beadle-email declares `experimental['claude/channel']`
  capability. When the poller detects new mail, it fires
  `notifications/claude/channel` to push a prompt directly into Claude
  Code's conversation queue. Sessions with channels enabled process inbox
  autonomously without CronCreate. Requires `--channels plugin:beadle@punt-labs`
  on Claude Code launch. (beadle-9rb)

### Changed

- Upgraded mcp-go from v0.45.0 to v0.46.0 (adds `WithExperimental` for
  capability declaration).

## [0.12.0] - 2026-04-12

### Fixed

- `SendResult.Method` now reports `"smtp"` instead of hardcoded
  `"proton-bridge-smtp"` for all SMTP sends. Reflects that the SMTP host
  can be Fastmail, Gmail, or any other server since `smtp_host` was added
  in v0.11.3. (beadle-j25)
- `intParam` uses `math.Trunc(n) != n` for the fractional check instead of
  `n != float64(int(n))`, which is implementation-defined outside the int
  range per the Go spec. Adds explicit int32 bounds guard before
  conversion. (beadle-1tk)
- `read_message` now extracts text from nested multipart structures
  (e.g., `multipart/signed` wrapping `multipart/alternative`). Previously
  returned "(no text body)" for any message where text/plain was deeper
  than one MIME level. Fixes unreadable GPG Mail replies. (beadle-qoa)

### Added

- WebSocket transport: `beadle-email serve --transport ws --port 8420` starts
  a WebSocket server for Docker and mcp-proxy deployments. Each connection
  gets its own MCP session. 16 MB message size limit. (beadle-o1w)
- Health subcommand: `beadle-email health --port 8420` for Docker HEALTHCHECK.
  HTTP GET to /health, exits 0 on 200, 1 otherwise. (beadle-o1w)
- `tls_skip_verify` config field: when true, skips TLS certificate verification
  for IMAP and SMTP connections. Required for Proton Bridge via
  host.docker.internal in Docker deployments. (beadle-o1w)
- Docker image: `ghcr.io/punt-labs/beadle-email` based on debian:bookworm-slim
  with gnupg. GPG keyring copied from read-only mount to tmpfs at startup
  (private keys exist only in memory). Makefile `docker` and `docker-push`
  targets. (beadle-o1w)
- Outbound PGP encryption: when all recipients have a `gpg_key_id` in the
  contact book, `send_email` encrypts the message to their keys (RFC 3156
  `multipart/encrypted`). Messages are signed first, then encrypted
  (sign-then-encrypt). Falls back to signed-only when any recipient lacks
  a GPG key. (beadle-oep)
- Inbound PGP decryption: `read_message` automatically decrypts messages
  encrypted to the agent's GPG key (`multipart/encrypted`, RFC 3156).
  Decrypted content is parsed recursively for nested MIME (text, attachments,
  inner signatures). Encrypted+signed messages go through the normal
  verification path after decryption. (beadle-ksk)
- Implicit TLS support for IMAP (port 993) and SMTP (port 465). Standard
  email providers (Fastmail, Gmail, Migadu) use implicit TLS by default.
  Port-based auto-detection: 993 → IMAPS, 465 → SMTPS, others → STARTTLS.
  SMTP STARTTLS now sets ServerName for proper certificate verification
  with non-loopback hosts. (beadle-zle)
- Outbound PGP signing: when `gpg_signer` is configured in `email.json`,
  all outbound email via SMTP is signed as PGP/MIME (`multipart/signed`,
  RFC 3156). The signing key must have an expiration date (design invariant).
  Resend API fallback is blocked when signing is configured -- PGP signatures
  require raw MIME transport. (beadle-atz)

## [0.11.3] - 2026-04-11

### Changed

- README: updated prerequisites to reflect non-Bridge SMTP support, added
  external SMTP config example, documented CLI global flag support scope,
  added plugin vs standalone distinction in Quick Start, added Go and
  Go Report Card badges. (beadle-95l)

### Added

- `smtp_host` and `smtp_user` config fields in `email.json`. When omitted,
  both default to the corresponding IMAP values, preserving backward
  compatibility with existing configs. Allows IMAP and SMTP to be served
  by different hosts (required for standard IMAP/SMTP deployments without
  Proton Bridge). beadle-0ut.
- `SMTPPassword()` credential method. Resolves the `smtp-password` secret
  first; falls back to `IMAPPassword()` when absent, so single-password
  setups require no config change. beadle-0ut.
- GPG key expiry enforcement: `CheckKeyExpiry` validates that a signing key
  has a non-zero expiration date before any sign operation proceeds. Keys
  without an expiry date are rejected with an error. beadle-72e.

### Fixed

- `/inbox <interval>` (`5m`/`10m`/`15m`/`30m`/`1h`/`2h`) now creates a durable
  `CronCreate` job that survives session restarts, and cleanup reliably finds
  existing auto-poll jobs by prompt match instead of a nonexistent `description`
  field. Fixes a regression from #123 where the autonomous inbox loop silently
  failed to take effect. (beadle-07h)
- `smtp.go` was using `cfg.IMAPHost` and `cfg.IMAPUser` for all SMTP
  connections. Now uses `cfg.SMTPHost`, `cfg.SMTPUser`, and
  `cfg.SMTPPassword()`. beadle-0ut.
- `secret.Get` previously swallowed credential file permission errors
  (e.g., wrong mode on `~/.punt-labs/beadle/secrets/smtp-password`) by
  silently falling through to the next backend. Permission errors are now
  returned directly with a diagnostic message. A new `secret.ErrNotFound`
  sentinel distinguishes "credential absent" from "credential inaccessible".
  beadle-0ut.

## [0.11.2] - 2026-04-10

### Fixed

- `/inbox <interval>` now creates a CronCreate loop job in addition to setting
  the MCP server poll interval. Previously, the MCP poller ran but only sent
  `tools/list_changed` notifications — nothing autonomously invoked `/inbox`,
  so mail was never processed unless the user was interactive. beadle-by4.
- `/inbox n` now deletes the CronCreate loop job when polling is disabled.
- Session-start: `/inbox` with no argument now checks `get_poll_status` and
  recreates the CronCreate job if polling is active but no loop job exists,
  restoring autonomous operation after a Claude Code restart.

## [0.11.1] - 2026-04-10

### Fixed

- `/inbox` now emits the `list_messages` table before processing unread
  messages. Previously the table was only shown in the no-unread fallback,
  making `/inbox` appear to silently skip the listing.
- `install.sh` no longer silently swallows plugin uninstall failures. On a
  fresh machine (plugin not installed) uninstall is skipped entirely. On an
  upgrade, if `claude plugin uninstall` exits non-zero the script now prints an
  actionable error to stderr and exits 1 rather than continuing and leaving the
  user on the old version. beadle-2nk.
- `intParam` now returns an error when the argument is present but has the
  wrong type (e.g. string instead of number). Previously it silently returned
  the fallback value. Affects `count`, `max_body_length`, and `part_index`.
  beadle-1l3.
- `intParam` rejects fractional `float64` values (e.g. `count: 10.5`) instead
  of silently truncating to `10`.
- `max_body_length` validation in `readMessage` moved before `withClient` so
  type and range errors fail fast without an IMAP round-trip.

### Changed

- `/inbox` skill removed hardcoded personal names from examples; all behavior
  is permission-driven via `find_contact`/`check_trust`.
- `/contacts add` flow now prompts for permissions (was silently omitted).
  Hint text updated to `[list | add <name> <email> [permissions] | ...]`.
- README: MCP tool count corrected from 15 to 17; added `whoami`,
  `set_poll_interval`, `get_poll_status` to the tools table.
- `.biff` team members now includes `claude-puntlabs` for inter-agent
  routing.

### Added

- `TestFormatMessages_EmptyFrom` — pins the empty-From rendering path with
  an 80-rune width assertion. beadle-2x8.

## [0.11.0] - 2026-04-09

### Added

- Contact matching supports glob patterns in the `email` field. A
  single entry like `*@mail.anthropic.com` with `r--` covers rotating
  sender addresses (e.g. `no-reply-abc123@mail.anthropic.com`) that
  previously missed exact-match lookup and fell through to the
  default `---` redaction. Pattern contacts may not grant write or
  execute — allowed permissions are `r--` (read-only) or `---`
  (blocked, for negative grants); full `rwx` grants require an exact
  address. Exact contacts always take precedence over patterns; among
  matching patterns, the longest pattern wins. Uses `path.Match`
  syntax (`*`, `?`, `[set]`). See `DESIGN.md` § DES-019 for the full
  precedence rules and rationale. beadle-a7v.

## [0.10.2] - 2026-04-08

### Changed

- `list_messages` output has been redesigned to fit the 80-column row
  budget while surfacing the full sender email address on every row.
  The new 5-column layout is a 3-character right-aligned ID row
  prefix, a single `FROM` column carrying `Name <email>` in RFC 5322
  form (width 37), a 6-character `DATE` column showing `Apr 08` (no
  time, no year), a 1-character trust glyph `T`, and a variable
  `SUBJECT` column (22 characters in the typical case). Display
  names are truncated when necessary so the email address stays
  visible in full — permission enforcement keys on the raw address,
  and the operator must be able to read it. Bot names on 24-character
  relay domains (e.g. `cursor[bot] <notifications@github.com>`)
  truncate to `cursor[bo… <notifications@github.com>` so the email
  stays intact. Every rendered row is exactly 80 runes wide, enforced
  by a row-width assertion helper in the test suite.

  Two earlier iterations on this branch are superseded by this
  layout and did not ship to users: a standalone `EMAIL` column
  between `FROM` and `DATE`, and a `(via <domain>)` annotation on
  the `FROM` cell for notification relays. Both are unnecessary now
  that the full email address is visible inside `FROM` — a row like
  `Pat Singh <notifications@github.com>` shows the actual sender
  domain without an annotation. See `DESIGN.md` § DES-018 for the
  byte-accurate mockup, slot widths, FROM column rules, and the
  complete test requirements. beadle-z34, beadle-0he.

### Fixed

- `beadle-email doctor` no longer flags a missing `gpg-passphrase`
  credential as a failure when the configured signing key has no
  passphrase. Doctor now probes the key with
  `gpg --batch --pinentry-mode=error --passphrase '' --dry-run --sign`
  after the `gpg_signing_key` check passes. Three-way classification:
  - Key needs passphrase, credential stored → `[+] gpg_passphrase`
  - Key needs passphrase, credential missing → `[!] gpg_passphrase
    credential "gpg-passphrase" not found`
  - Key has no passphrase → `[+] gpg_passphrase not required (<signer>
    has no passphrase — filesystem access grants signing authority)`.
    The detail text surfaces the posture concern so the unprotected
    state is visible, not silenced, but it does not fail doctor.
  New helper: `pgp.KeyRequiresPassphrase(gpgBinary, signer)`. beadle-cbo.

## [0.10.1] - 2026-04-08

### Fixed

- `.claude-plugin/hooks/hooks.json` SessionStart entry declared
  `"matcher": ""` (empty string), which Claude Code rejects as an
  invalid matcher. Result: beadle's SessionStart hook has never fired
  across any install — no top-level commands deployed to
  `~/.claude/commands/`, no permission rules written to
  `~/.claude/settings.json`, no session-start `additionalContext`
  emitted. Every other Punt Labs plugin (biff, quarry, ethos,
  dungeon, vox, lux) either omits the `matcher` field or uses a
  specific value (`startup`, `resume|compact`). beadle was the only
  outlier. Fix: remove the `"matcher": ""` line. The
  `session-start.sh` script itself is correct — verified by running
  it manually with `CLAUDE_PLUGIN_ROOT` set, after which it deploys
  all 4 commands and writes all 6 permission rules on first try.
  beadle-1aj.

## [0.10.0] - 2026-04-08

### Added

- Linux keychain backend: `internal/secret/keychain_linux.go` now
  resolves credentials via `pass` (primary) and `secret-tool`
  (libsecret / GNOME Keyring, fallback), replacing the v0.1.1-era
  stub that returned empty/false for everything. If both are
  installed, `pass` wins (GPG-encrypted at rest, matches Proton
  Bridge vault). Namespace: pass `beadle/<name>`, secret-tool
  `service=beadle account=<name>`. See DES-017 for the rationale
  and rejected alternatives. Closes beadle-9t8.
- `Available()` now reports the specific Linux backends present
  on the host (e.g. `["pass", "secret-tool", "file (…)",
  "environment variable"]`) instead of a hard-coded `"libsecret"`
  label that never fired.

### Changed

- `secret.Available()` delegates to per-platform
  `keychainBackendNames()` so each OS file contributes its own
  list. Removes the `runtime.GOOS` switch in `secret.go`.

### Fixed

- `contacts.Store.Contacts()` now returns contacts sorted alphabetically
  by name (case-insensitive). Previously they were returned in insertion
  order, which made `list_contacts` MCP tool output and `beadle-email
  contact list` CLI output unpredictable as the address book grew. The
  on-disk JSON layout is unchanged — sorting only affects the slice
  returned to callers, so existing files do not need rewriting.

## [0.9.0] - 2026-04-01

### Added

- Background inbox poller in the MCP server. The server checks INBOX via
  IMAP STATUS on a configurable interval and fires `tools/list_changed`
  when new mail arrives — no CronCreate or model cooperation needed.
  Polling survives session restarts because the server reads
  `poll_interval` from `email.json` on startup.
- `set_poll_interval` MCP tool to configure polling (5m, 10m, 15m, 30m,
  1h, 2h, or n to disable). Persists to `email.json`.
- `get_poll_status` MCP tool to check poller state: interval, active,
  last check time, unseen count.
- `Client.Status()` lightweight IMAP STATUS method for unseen count.
- `email.SaveConfig()` for writing config changes back to disk.
- `read_message`: optional `max_body_length` parameter for lightweight
  preview. When set, truncates the body to the specified character count
  and appends a truncation indicator with the original length.

### Removed

- `poll-reminder.sh` UserPromptSubmit hook — replaced by server-side poller.
- SessionStart hook polling section — no longer needed.
- `.claude/beadle.local.md` and `.claude/beadle.poll.ts` — config moved to
  MCP server's own `email.json`.

## [0.8.0] - 2026-03-29

### Added

- Integration test layer with in-process IMAP and SMTP servers
  (`internal/testserver`). MCP smoke tests verify tool registration and
  identity error handling. Handler tests exercise the full stack via
  `HandleMessage` against memory-backed mail servers. IMAP/SMTP tests
  (build tag `integration`) cover Dial, ListFolders, ListMessages,
  FetchMessage, MoveMessage, SMTPSend, and SMTPAvailable.
- `email.Dialer` interface and `DefaultDialer` for test injection at the
  `withClient` seam. `RegisterTools` accepts `WithDialer` option.
- `make test-integration` target for running integration tests.
- `switch_identity` MCP tool for mid-session identity switching. Pass an
  ethos handle to operate as a different identity (e.g., switch from agent
  to human). Requires ethos identity files. Empty handle resets to default.
- `whoami` now shows override source when identity is switched, and lists
  session participants from the ethos session roster when available.
- `Resolver.ResolveHandle(handle)` for resolving arbitrary ethos handles.
- `internal/session` package for reading the ethos session roster (process
  tree walk + YAML sidecar).

### Removed

- Legacy `email.json` `from_address` fallback from identity resolution chain.
  Identity must now come from ethos (repo-local config or global active file) or
  the `default-identity` file. The per-identity `email.json` (connection config)
  is unchanged.

## [0.7.0] - 2026-03-21

### Added

- `beadle-email identity` subcommand: show resolved identity (email, handle,
  source, contacts path). `identity set <handle>` writes per-repo ethos config.
- `whoami` MCP tool: returns active identity so Claude sessions can
  self-diagnose permission errors caused by wrong identity resolution.

### Changed

- CLI framework: migrated from hand-rolled arg parsing to
  [cobra](https://cobra.dev/). All commands now support `--flag=value` syntax,
  auto-generated `--help` with per-flag documentation, and global flags
  (`--json`, `--verbose`, `--quiet`) in any position. Cobra is the Go CLI
  standard per punt-kit/standards/cli.md.
- Default behavior: running `beadle-email` without a subcommand now prints help
  instead of starting the MCP server. Use `beadle-email serve` explicitly.
- Contact commands now route through `g.printResult()` — `--json` and `--quiet`
  work for `contact list`, `contact add`, `contact remove`, and `contact find`.

### Fixed

- Repo-local ethos config reads `agent:` field (was `active:`). Ethos changed
  the contract in DES-011 because both a human and an agent are active in every
  Claude Code session. The old field name caused silent identity resolution
  failure — beadle fell through to fallback identity, breaking email permissions.
- `beadle-email contact add --name="Sam" --email="sam@x.com"` now works. The
  `--flag=value` syntax was rejected by the hand-rolled parser with "unexpected
  argument."
- Unknown flags now show cobra's auto-generated usage with all valid flags,
  instead of the vague "unexpected argument" error.
- Markdownlint config: added `.tmp/` to ignores so leaked pytest temp files
  don't break `make check`.

## [0.6.1] - 2026-03-21

### Fixed

- `/inbox` command: `rwx` (owner) messages now auto-reply when the message asks
  a question, using the same reply rules and safety constraints as `rw-`. Previously
  said "Never auto-reply," which was more restrictive than trusted contacts — the
  `x` bit is for command execution, not reply permission.
- Plugin hooks: moved `hooks/hooks.json` to `.claude-plugin/hooks/hooks.json`
  so Claude Code discovers PostToolUse output suppression. Previously the hook
  was not firing, causing raw MCP output to appear in the tool-result panel
  (truncated behind ctrl+o) instead of the two-channel display pattern.
- Plugin release: the release tooling now swaps `plugin.json`'s `"name"` field
  from `"beadle-dev"` (in the repo) to `"beadle"` in tagged builds, so
  marketplace installs show `/beadle:*` commands instead of `/beadle-dev:*`.
- README Quick Start: removed broken `claude plugin install` path that installed
  the plugin without the `beadle-email` binary, causing MCP server startup
  failures. `install.sh` is now the single recommended install method — it
  downloads the binary, verifies checksums, and installs the plugin.
- `install.sh`: bumped VERSION from 0.4.0 to 0.6.0 to match current release.
- README install SHA now uses `main` ref instead of pinned commit SHA that
  pointed to a stale version of `install.sh`.
- `make dist`: now generates `checksums.txt` alongside binaries. v0.5.0 and
  v0.6.0 were released without checksums, breaking `install.sh` at the SHA256
  verification step.

## [0.6.0] - 2026-03-20

### Added

- Table formatter (`internal/mcp/table.go`) matching biff's `format_table`
  pattern: `▶` header prefix, 3-space row prefix, aligned columns, 80-col
  budget, variable column with `…` truncation.
- `ExtractDisplayName` for clean FROM column display (name only, no email).
- `ListMessages` returns total count alongside messages. Panel summary
  shows "showing X of Y" (e.g., "showing 10 of 178 messages").
- Trust column uses single-char icons: `✓` trusted, `+` verified, `?`
  unverified, `✗` untrusted.
- Read status column (`R`) with `●` for unread.

### Changed

- All list tools (`list_messages`, `list_contacts`, `list_folders`,
  `show_mime`) use the table formatter with headers and aligned columns.
- `formatMessage` uses key-value block with 3-space prefix for consistency.
- SessionStart hook CronCreate instruction simplified (no unnecessary
  CronList/CronDelete since cron doesn't persist across sessions).

### Fixed

- `ExtractEmailAddress` now handles malformed RFC 5322 display names with
  unquoted brackets (e.g., `github-actions[bot] <notifications@github.com>`).
  Falls back to angle-bracket extraction when `net/mail.ParseAddress` fails.
- Rewrote `suppress-output.sh` PostToolUse hook to follow punt-kit two-channel
  display standard. Fixes: removed `set -euo pipefail` (hooks must degrade
  gracefully), switched `echo` to `printf '%s'`, added kill-switch, improved
  summaries (count-based instead of first-line for list tools).

## [0.5.0] - 2026-03-20

### Added

- `r` permission enforcement on `list_messages`, `read_message`, and
  `download_attachment`. Messages from senders without read permission show
  redacted subjects in listings, and return "permission denied" when read
  or when attachments are downloaded.
- `w` permission enforcement on `send_email`. All recipients (to, cc, bcc)
  must have write permission; unknown contacts are denied.
- Multi-identity support via ethos sidecar (DES-013). Beadle reads the active
  identity from ethos (`~/.punt-labs/ethos/identities/<handle>.yaml`) with
  fallback to `default-identity` file and legacy `email.json`. Identity is
  resolved per MCP tool call — no restart needed to switch identities.
- Identity-scoped directories (`~/.punt-labs/beadle/identities/<email>/`) for
  config, contacts, and attachments. Auto-migrates root files on first use.
- Repo-local ethos config (`.punt-labs/ethos.yaml`) pins beadle's
  identity to `claude` regardless of global active identity.
- Per-identity rwx contact permissions (DES-012). Each contact can have
  different permissions per identity: `r` (read/surface), `w` (reply),
  `x` (execute instructions). All permissions are stored explicitly.
  Default for contacts without explicit permissions: `---`.
- `add_contact` accepts optional `permissions` parameter (e.g., "rwx", "rw-").
- `list_contacts` and `find_contact` show effective permissions for active identity.
- `check_trust` includes identity permission alongside transport trust level.
- `beadle-email status` shows active identity, source, and handle.
- `beadle-email doctor` checks ethos availability.

### Changed

- Default permission for unknown contacts changed from `r--` to `---`.
  The address book is now a whitelist — only known contacts with explicit
  read permission have their messages surfaced.

### Fixed

- Removed incorrect owner override from `CheckPermission` — all permissions
  are now stored explicitly per DES-012. The owner identity no longer gets
  implicit `rwx`; permissions must be set in the contact's permissions map.
- Removed permission gate from `remove_contact` — rwx permissions govern
  inbound mail processing behavior, not address book CRUD operations.

## [0.4.0] - 2026-03-18

### Added

- CLI parity for email operations: `list`, `read`, `send`, `move`, `folders`
  subcommands calling the same internal functions as MCP tools. Contact
  name resolution works in CLI send (`--to sam` resolves to stored email).
- Global CLI flags: `--json`/`-j` for JSON output, `--verbose`/`-v` for
  debug logging, `--quiet`/`-q` for errors only. `-v` changed from
  `--version` to `--verbose` per punt-kit standard.
- `install` subcommand: creates `~/.punt-labs/beadle/` dirs, interactive
  `email.json` config creation, MCP server registration, runs doctor.
- `uninstall` subcommand: removes MCP registration, deployed commands,
  and beadle permissions from `settings.json`.
- `TrySendChain` extracted from MCP handler to `internal/email/chain.go`
  for CLI reuse. Contact resolve helpers extracted to `internal/email/resolve.go`.
- Configurable inbox polling. SessionStart hook auto-schedules `/inbox` via
  CronCreate at a configurable interval (default 30m). Configure with
  `/inbox 5m`, `/inbox 1h`, or `/inbox n` to disable. Settings persist in
  `.claude/beadle.local.md`. Run `/inbox status` to check current config.
- Address book with name-based recipient resolution. 4 new MCP tools
  (`list_contacts`, `find_contact`, `add_contact`, `remove_contact`) and
  matching CLI subcommands (`beadle-email contact list/add/remove/find`).
  `send_email` resolves names inline — `/mail sam` works in a single
  roundtrip. Contacts stored at `~/.punt-labs/beadle/contacts.json` with
  GPG key ID and alias support.
- Filesystem consolidation: all runtime data now under `~/.punt-labs/beadle/`.
  Config at `email.json`, secrets at `secrets/`, attachments at
  `attachments/<mailbox>/`, contacts at `contacts.json`. Single root function
  (`paths.DataDir()`) in `internal/paths/`.
- `send_email`: cc and bcc support. `to` now accepts comma-separated addresses
  for multiple recipients. New optional `cc` and `bcc` string parameters
  (comma-separated). BCC addresses are envelope-only (never in headers or tool
  output). Resend API path passes cc/bcc as native array fields.

### Fixed

- `ComposeRaw`: multipart boundary value now properly quoted via
  `mime.FormatMediaType` per RFC 2046 §5.1.1.

## [0.3.1] - 2026-03-15

### Added

- Version injection from git tags via ldflags at build time

### Fixed

- `list_messages`: use `UIDSearch` for unread filter instead of `Search`, return
  empty slice instead of nil when no messages match

## [0.3.0] - 2026-03-15

### Added

- `send_email`: file attachment support via `attachments` parameter (list of
  absolute file paths). Builds `multipart/mixed` MIME for SMTP and structured
  attachments for Resend API. Per-file 25 MB limit, auto-detected MIME types.
- `download_attachment`: extract attachment content by MIME part index (from
  `show_mime`). Saves to `~/.punt-labs/beadle/attachments/<mailbox>/` and returns the path.

### Fixed

- Trailing CRLF missing from text body in multipart MIME messages
- `ParseMIME` now surfaces unreadable parts as attachments with `(read error)`
  instead of silently dropping them
- PostToolUse suppress-output hook: add `download_attachment` handler to prevent
  raw JSON from leaking into the conversation panel.
- SessionStart hook: deploy top-level commands in dev mode when no prod plugin
  is installed. Previously, `/inbox`, `/mail`, and `/send` were never deployed.

## [0.2.0] - 2026-03-13

### Added

- Go MCP server (`beadle-email`) for the email communication channel
- 7 MCP tools: `list_messages`, `read_message`, `list_folders`, `send_email`,
  `verify_signature`, `show_mime`, `check_trust`
- IMAP client connecting to Proton Bridge via STARTTLS
- SMTP sender via Proton Bridge with Resend API fallback
- MIME parser with body extraction, attachment summary, and structure inspection
- Four-level trust classification: trusted (Proton-to-Proton), verified
  (external + valid PGP), untrusted (external + bad PGP), unverified (no sig)
- Inline PGP verification in `list_messages` — signed messages show `verified`
  or `untrusted` in the listing without a separate verification call
- PGP signature verification via `gpg` CLI with isolated GNUPGHOME and system
  keyring bridging for keys not attached to the message
- PGP signing infrastructure (`pgp/sign.go`) ready for future SES integration
- Credential resolution: macOS Keychain, secret files, environment variables
- CLI subcommands: `serve`, `version`, `doctor`, `status`
- `doctor` checks: secret backends, config, IMAP password, Resend API key, GPG
  binary, GPG signing key, GPG passphrase, Proton Bridge SMTP reachability
- Modular channel interface (`internal/channel/`) for future Signal etc.
