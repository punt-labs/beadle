# Architecture

## Repository Layout

Everything the Claude Code plugin ships lives under `plugin/`, and nothing
else does:

| Path | Contents |
|------|----------|
| `plugin/.claude-plugin/plugin.json` | Plugin manifest. `mcpServers` names the `beadle-email` binary on `PATH`, so no compiled code ships. |
| `plugin/.claude-plugin/hooks/hooks.json` | Hook registrations. This path, not `hooks/hooks.json`, is where Claude Code discovers them for this plugin (v0.6.1). |
| `plugin/commands/` | Slash commands (`/beadle`, `/contacts`, `/inbox`, `/mail`, `/send`). |
| `plugin/hooks/` | The two hook scripts: `session-start.sh` and `suppress-output.sh`. |

The marketplace installs this directory with Claude Code's `git-subdir`
source (`"source": "git-subdir"`, `"path": "plugin"`), which is a blobless
partial clone plus `git sparse-checkout set --cone plugin` — so an install
never fetches `cmd/`, `internal/`, `docs/`, `scripts/`, `.github/`, or this
repo's own `.claude/` and `.punt-labs/` working state.

Two rules follow from that, and both are load-bearing:

- **The plugin surface must not reach outside itself at runtime.** A hook
  script may use `$HOME`, the `beadle-email` binary, and paths under the
  *consumer's* home or repo; it may not reference a file elsewhere in this
  repo, because that file will not exist on an installed plugin.
  `${CLAUDE_PLUGIN_ROOT}` is `plugin/`, and `session-start.sh` falls back to
  its own parent directory — never the git toplevel, which is no longer the
  plugin root.
- **Cone mode does not materialize the repo root.** Verified directly against
  `~/.claude/plugins/cache/punt-labs/<plugin>/<version>/` for every
  punt-labs git-subdir plugin, including a fresh beadle install (`beadle/install.sh`):
  the installed cache contains only the `path` directory's contents
  (`plugin/hooks/`, `plugin/commands/`, `plugin/.claude-plugin/`) — no `.git`,
  no root-level files, no other top-level directories. A tracked root file
  such as `.envrc` does not reach a plugin consumer's install. This corrects
  an earlier (2026-08-23 and prior) claim in this document that cone mode
  "always materializes the files in the repo root" — that claim was never
  checked against the actual installer output and does not hold. The root
  document set is still worth keeping small for repo hygiene, but not because
  of a distribution leak.

## Package Map

| Package | Responsibility |
|---------|---------------|
| `cmd/beadle-email/` | CLI entry point: product commands (`list`, `read`, `send`, `move`, `folders`, `contact`) plus admin (`serve`, `install`, `uninstall`, `doctor`, `status`, `identity`, `health`, `version`) |
| `cmd/beadle-daemon/` | Daemon entry point: the mail-triggered mission pipeline runner |
| `internal/channel/` | Channel interface — shared contract for Beadle communication channels (`Message`, `TrustLevel`, shared types) |
| `internal/email/` | IMAP client (Proton Bridge), MIME parser, trust classifier, SMTP/Resend senders |
| `internal/pgp/` | GPG signature verification and signing via `gpg` CLI. Verification runs in an isolated GNUPGHOME; signing and decryption use the owner's system keyring |
| `internal/mcp/` | MCP tool definitions and handlers (22 tools, plus 2 poll tools that `serve` always registers) |
| `internal/daemon/` | Mail-triggered mission pipeline: planner, spawner, runner, mission/command model, persistence |
| `internal/contacts/` | Address book storage and lookup |
| `internal/identity/` | Resolves which identity beadle operates as |
| `internal/session/` | Reads the ethos session roster to enumerate participants |
| `internal/secret/` | Credential resolution: OS keychain → file → env var |
| `internal/paths/` | Single root directory for all beadle data |

## Trust Model

Four levels based on sender identity and encryption:

| Level | Sender | Signature | Detection |
|-------|--------|-----------|-----------|
| `trusted` | Proton→Proton | E2E (Proton) | `X-Pm-Content-Encryption: end-to-end` + `X-Pm-Origin: internal` |
| `verified` | External | Valid PGP | `gpg --verify` returns 0 |
| `untrusted` | External | Invalid PGP | `gpg --verify` returns non-zero |
| `unverified` | External | None | No `multipart/signed` |

Inbound PGP verification runs in an isolated GNUPGHOME per operation. When
the message carries no key, public keys are exported from the system keyring
(`~/.gnupg/`) into the isolated home; this bridge is read-only and never writes
to the system keyring.

beadle-email computes and shows the trust level (`list_messages`,
`read_message`, `check_trust`) but does not block reading or replying on it;
those tools enforce only per-contact `rwx` permissions
(`internal/contacts.CheckPermission`). The trust level is a hard requirement
only in `beadle-daemon`, where `internal/daemon/handler.go`'s `OnNewMail`
creates no mission below `verified`.

### Planned shared trust model

Biff's [shared identity and trust model (DES-094)][shared-trust-model]
plans to bring beadle onto the shared Nostr identity keys and owner-signed
`ext/trust` address book in wave (d). Beadle keeps GPG for email signatures.
The signature-checking fixes (PL-1663, PL-1664, PL-1665, PL-1666) follow
wave (a). The address-book move follows wave (c), using
`biff grant --import-beadle` to carry over per-mailbox grants and denies.
This is planned, not shipped; the trust model above still applies.

[shared-trust-model]: https://github.com/punt-labs/biff/blob/main/docs/design/trust-model.md

## Identity Resolution

`internal/identity` resolves the operating identity by reading ethos files
directly (sidecar pattern: file reads, no import of ethos code and no
subprocess). The chain is: repo-local `.punt-labs/ethos.yaml` `agent:` handle,
then the global `~/.punt-labs/ethos/active` handle, then the handle's identity
YAML, then the optional `<handle>.ext/beadle.yaml` extension, and finally the
plain `~/.punt-labs/beadle/default-identity` file. The identity YAML is always
read from the global `~/.punt-labs/ethos/identities/`, never from a repo-local
vendored copy; the repo supplies only the handle. A resolved handle whose
identity file is missing or corrupt is an error, not a fallback.

`EnsureIdentityDir` (`internal/identity/migrate.go`) creates
`~/.punt-labs/beadle/identities/<email>/` on startup and copies a root
`email.json` and `contacts.json` into it when the identity directory lacks
them. It copies rather than moves, so after the first run the identity-scoped
copy is the one in use.

## Diagnostic Logging

Each Go entry point opens `logging.New("beadle", role)` from
`github.com/punt-labs/punt-observe-go` and closes the handler after its work ends.
The email CLI selects `cli`; both `serve` transports select `mcp`; every daemon
command selects `daemon`. Hook-invoked CLI commands and worker-spawned
`beadle-email serve` processes initialize the same way, independently of their
standard streams. There are no separate Go hook or detached-worker binaries.
The current installer does not configure launchd or systemd stderr redirects.

All processes append to `~/.punt-labs/beadle/logs/beadle.log`. The shared package
owns private modes, cross-process locking, redaction, bounded records and
rotation (5 MiB, five backups). Internal packages receive component-bound
`slog.Logger` instances and never configure sinks or a global default logger.
Info is the durable default; verbose mode or `BEADLE_DEBUG` enables Debug.
There is no stderr tee. Startup errors use stderr independently and fail closed.
MCP dependency error output is suppressed, never written to transport stdout.

Log calls omit email addresses, subjects, bodies, notification text and raw
worker stdout. Content-bearing errors and output retain error types and byte
counts; provider errors, bounded subprocess stderr and untrusted metadata are
escaped with `logging.Escape` before final-record redaction. Permission
rejections, signature failures and authentication failures are warnings.
Diagnostics remain separate from mission state, usage telemetry and the
planned audit trail.

## Usage Telemetry

`internal/usage` is the only package importing `punt-observe-go/telemetry`.
It owns the client and v1 span schemas; call sites use typed helpers, not
attribute maps, raw OTel or exporters. All fields below are required:

| Schema | Fields |
| ------ | ------ |
| `beadle.cli.command` | `command`: closed enum of CLI commands (nested paths use underscores); `outcome`: `ok` / `error`; `elapsed_ms`: duration |
| `beadle.mcp.tool` | `tool`: closed enum of the 24 registered tool names; `outcome`: `ok` / `error` / `denied`; `elapsed_ms`: duration |
| `beadle.daemon.mission` | `outcome`: `created` / `below_trust` / `no_permission` / `no_command` / `failed`; `elapsed_ms`: duration |

The shared package also stores span timestamps and schema version. No
identifiers, content or counts are currently needed. Unknown enum values,
fields and versions are rejected before enqueueing.

The CLI records completion independently of command output. `serve` initializes
the same client but records tool calls instead of a long-lived CLI command.
MCP middleware covers both transports and dynamically re-registered poll tools.
Permission gates mark the call context directly; neither log messages nor
tool-response text are inspected to classify a denial.

The daemon records each message's permission/trust/mission decision. In the
pipeline path, duration runs through the pipeline outcome; absent or unknown
commands are distinguished using a typed error without changing error text.
Capacity exhaustion and creation/execution failures are `failed`; setup
failures before individual messages are available record one failed decision.

All entry points initialize capture and allow a one-second bounded shutdown
before closing diagnostic logging. The shared package owns the bounded queue,
asynchronous startup, private SQLite database, 90-day retention, and
rate-limited metadata-only degradation diagnostics. Beadle configures no
network exporter. Recording never changes an operation's result.

Either environment veto (`PUNT_TELEMETRY=off`, `BEADLE_TELEMETRY=off`) or
`telemetry_disabled: true` in either tool-wide `email.json` or `daemon.json`
sets capture off before store initialization. These JSON files live in
`~/.punt-labs/beadle/`; mailbox overrides are not telemetry configuration.
Unreadable or malformed configuration fails closed for telemetry only.

## Credentials

Resolved at runtime by name through a priority chain:

1. **macOS Keychain** (`security` CLI) — v0.1.0
2. **Linux** (`pass` primary, `secret-tool`/libsecret fallback; if both are installed, `pass` wins) — v0.1.1
3. **Secret file** (`~/.punt-labs/beadle/secrets/<name>`, mode 600)
4. **Environment variable** (`BEADLE_IMAP_PASSWORD`, `BEADLE_RESEND_API_KEY`)

The config file stores only connection parameters, never secrets. It is resolved per identity: `~/.punt-labs/beadle/identities/<email>/email.json` is preferred, with the root `~/.punt-labs/beadle/email.json` kept as a legacy fallback (and migrated into the identity dir on demand).

`~/.punt-labs/beadle/daemon.json` is daemon-scoped, not identity-scoped — it names the owner key `beadle-daemon` trusts for command-file signature enforcement (DES-035, `docs/wire-verifysignature.md`), separate from any identity's own email or PGP config.

## Design Invariants

- **Zero agent authority (scope: what the daemon executes).** Every command the daemon executes requires a GPG-signed command file authorized by the owner — the daemon holds no independent decision-making about *what to run*. `internal/daemon/signature.go`'s `VerifySignature` performs real signature verification (DES-034) — canonical-subset signing, isolated single-key verification, GnuPG status-fd classification — and is wired into the command-file loader (`LoadCommands`/`loadCommand` in `internal/daemon/command.go`, DES-035, `docs/wire-verifysignature.md`, tracked as beadle-iru). `~/.punt-labs/beadle/daemon.json` names the authorizer key via `owner_handle` or `owner_gpg_key_id`; when it does, an unsigned or tampered command file is rejected. When `daemon.json` is absent, unresolvable, or ambiguous, command loading is disabled entirely (beadle-kua) — the daemon starts with zero commands rather than falling back to unsigned execution. The `beadle-daemon init`/`sign`/`verify` onboarding flow lets a new operator write `daemon.json` and sign their own command files (shipped in PR #263, beadle-7gm); a deployment that has not run it simply runs no daemon-triggered commands at all.
  **Known gap, not yet closed:** this invariant covers command *execution*, not every action the daemon takes on inbound mail. `internal/daemon/handler.go`'s `OnNewMail` still creates a mission record (`h.missions.Create`) or starts a pipeline goroutine purely on trust-level + `x`-permission, with no GPG-signed command anywhere in that decision. With zero commands loaded, nothing downstream actually runs (`StubPlanner`/`Executor.Run` fails at the planning step) — but the mission/pipeline record itself is still created unconditionally. Closing this gap for real is `beadle-tl6` (`LLMPlanner`), which will need its own authorization story once trusted mail can drive an actual plan, not just a no-op record.
- **Preflight before execute.** All permissions are validated before any command runs. No partial execution.
- **Isolated verification.** Inbound signature verification (`internal/pgp/verify.go`) and command-file signature verification (`internal/daemon/signature.go`'s `VerifySignature`, DES-034) each run in their own temporary GNUPGHOME so an untrusted sender's key, or a command file's claimed signer, never touches the system keyring. Signing and decryption (`internal/pgp/sign.go`, `decrypt.go`) use the owner's own key from the system keyring, since that's where the owner's private key already lives — there is no isolation to provide there.
- **Expired and non-expiring keys rejected.** All command-signing keys must carry an expiration date that has not yet passed — enforced on the primary key and on any signing-capable subkey (`internal/pgp/expiry.go`). This is a security invariant.
- **Audit log is tamperproof (intended invariant — NOT yet implemented).** The design calls for an append-only, GPG-signed audit log only the owner can clear. No such implementation exists today: there is no `AuditLog`/`AuditSink`/append-only writer in `internal/` or `cmd/` (DES-035 says as much, and `artifacts/daemon-status.html` marks this invariant absent). Tracked as beadle-623. Until it lands, treat this as a design goal, not a guarantee the running daemon provides.
- **MCP server binaries resolve at spawn time, never via the worker's PATH.** An MCP server `Command` reaching a worker's `mcp-config.json` is always an absolute path `BuildMCPConfig` (`internal/daemon/templates.go`) resolves with `exec.LookPath` in the daemon's own environment at config-build time — never a bare name the worker's own (deliberately restricted) `PATH` resolves. The daemon's own `PATH` is an operator-trusted input outside the worker-sandbox threat model, the same trust already placed in it for the `ethos`/`gpg` subprocess calls `internal/daemon/mission.go`, `runner.go`, and `cmd/beadle-daemon/main.go` make today; this invariant does not introduce that trust, it extends it to MCP resolution. `cmd.MCPServers` — which servers a stage is granted — remains the signed command-file content the zero-agent-authority invariant above already governs; this invariant covers only how an already-authorized server name resolves to an executable path. See `docs/worker-mcp-path.md` (DES-037) for the design and the rejected alternatives (widening the worker's `PATH`; a `daemon.json` allowlist).
- **The daemon never writes a pipeline stage's payload into a mission-record field.** The triggering email's body, the stage's call args, and the prior stage's pipeline output are delivered to the worker only through the per-spawn, untracked system prompt file (`BuildSystemPromptForTools`'s `StagePayload` parameter, `internal/daemon/templates.go`) — never through the mission contract `buildStageContract` (`internal/daemon/pipeline.go`) generates. `ethos mission create`/`show` persist and may redact a contract's free-text fields (ethos PR #539, DES-080, walks every tracked writer via `internal/redact`); a worker's actual stage input must not depend on which ethos version is installed, so it travels through a channel ethos's mission-record writers never touch. `buildStageContract`'s `context` field carries only a fixed, daemon-generated reference naming the pipeline ID and stage index. For the same reason, operator-authored stage text — `cmd.Prompt` (becomes `success_criteria`) and any other command-file field that lands in the tracked contract — must never interpolate email-derived content: those fields carry no `redact` exemption either, and would be redacted on a later read exactly like the payload this invariant moves out. This invariant binds only what the daemon itself writes: a worker granted `Bash` can still call `ethos mission result` and render its own view of the stage input into the tracked results field, as any mission result can. That artifact is the worker's own output, outside this invariant's scope, and the daemon never reads it back into a later stage or a later pipeline run. See `docs/email-payload-handoff.md` (DES-038) for the design and the rejected alternatives (a per-stage file under the daemon's own store; a daemon-side MCP tool).
