# Delegation with Missions and Pipelines

All code delegation uses ethos missions. Missions are typed contracts between a leader (claude) and a worker (bwk, rsc, mdm, djb, adb, kwb, jbh, jms, jra) that enforce write-set admission, frozen evaluators, bounded rounds, and append-only event logs. The roster is the `beadle` team in `.punt-labs/ethos/teams/beadle.yaml`, resolved repo-only — a handle not on it does not exist here. It is sized to what this repo dispatches: Go, Go toolchain, security, infrastructure, CLI, test, QA, and formal methods (Z/B). Python, UX, and product seats return by adding them to the team and re-running `ethos vendor --team beadle --apply --prune`.

Two seats never write production code: `kwb` (test-engineer, write set is test files only) and `jbh` (qa-engineer, no Write/Edit at all). They exist so the top of the testing pyramid — adversarial tests, integration tiers, end-to-end journeys through the real entry point — has an owner who is not the person whose code is under test.

## Pipeline Selection

Every non-trivial task uses an ethos pipeline. Select the pipeline based on the nature of the work:

| Pipeline | When to use |
|----------|------------|
| `build` | What to change is known: bug fixes with a known cause, single-file tasks, mechanical updates, features whose design is settled |
| `build` (test gap) | Test gap identified: measure, write tests, verify delta. `kwb` is the worker |
| `document` | Documentation-only: ADRs for settled decisions, README, CHANGELOG, architecture docs |
| `design`, then `build` | Features with clear goals but no settled design: 4+ files, needs design before implementation |
| `design` (Z-spec), then `build` | Complex stateful systems: Z-spec modeling before implementation. `jms` writes the spec, `jra` critiques it |
| `conceive` | New feature with product uncertainty: Working Backwards validation first |
| `diagnose` | Recurring bugs, data corruption, incidents: structured root cause analysis |
| `conceive`, `design`, one `build` per issue, then `accept` | Epics, cross-cutting work: product validation + formal spec + implementation + acceptance check. The leader writes a short retrospective after `accept`. |

Selection rules (evaluate in order):

1. Context mentions PR/FAQ, working backwards, product validation → `conceive`
2. Context mentions Z-spec, formal spec, model check, state machine → `design` with `jms`, then `build`
3. Context mentions cause of error, recurring bug, postmortem → `diagnose`
4. Write-set is all markdown or `docs/`, and nothing is being decided → `document`
5. Context mentions test gap → `build` with `kwb` as the worker
6. 11+ files or multi-repo context → `design` (skip it when the design is settled), then one `build` per issue in each repo, then `accept`
7. 4+ files or 3+ success criteria, and the design is not settled → `design`, then `build`
8. Otherwise → `build`

Escalation only goes up. Never demote mid-flight.

## Starting a run

Use the ethos `pipeline` MCP tool first (methods `list`, `show`, `start`; `start` takes `dry_run`). The command line writes the same records:

```bash
# Preview: add --dry-run. It checks every stage and creates no mission.
# Create: produces one mission per stage with depends_on wiring.
ethos pipeline start build \
  --leader claude --worker bwk --evaluator mdm \
  --stage-worker open=claude \
  --stage-worker review=djb --stage-evaluator review=bwk \
  --stage-evaluator fix=djb \
  --stage-worker demo=jbh --stage-evaluator demo=kwb \
  --stage-worker pr=claude --stage-worker land=claude \
  --ticket PL-1234 --budget-minutes 60 \
  --context "Read docs/ARCHITECTURE.md and docs/WORKFLOW.md first" \
  --var feature=pipeline-v2 \
  --var target=internal/daemon/
```

This creates 7 missions (open → implement → review → fix → demo → pr → land) with `depends_on` dependency edges. The leader is the quality gate between stages. `build`, `diagnose`, `document` and `accept` need `--ticket`.

**`--worker`/`--evaluator` set the default pair for every stage. `--stage-worker stage=handle` and `--stage-evaluator stage=handle` override one stage, and both are repeatable.** Set the seat split in the start command, so the contracts carry it:

- **`open`, `pr`, `land`**: `claude`. Workers never create branches, push or open PRs. At `pr`, the leader marks the ticket Done in Linear before the push; `land` confirms it.
- **`review`**: `djb` for security-critical work, otherwise the implementer's pair evaluator. The implementer never reviews its own code.
- **`fix`**: the implementer fixes; the reviewer who raised the findings is the evaluator.
- **`demo`**: `jbh` (qa-engineer), the verification gate against the installed artifact before the PR opens (`docs/WORKFLOW.md` § The demo gate).

**`build` has no test stage, and the implementer is never the test author of record for its own code.** When `implement` closes, the leader dispatches `kwb` (test-engineer) into the same run, and holds the `review` spawn until that mission closes:

```bash
ethos mission dispatch \
  --pipeline <run-id> --depends-on <implement-mission-id> \
  --worker kwb --evaluator bwk \
  --write-set "internal/daemon/pipeline_edge_test.go" \
  --criteria "the untested error paths have tests" \
  --criteria "make check passes" \
  --ticket PL-1234 --budget-minutes 60
```

`--pipeline` lets this mission claim files that the run's open stages also claim. The evaluator is the implementing specialist.

A `design` run needs the same split. Its critique stage takes the default worker unless you override it, so name a different handle:

```bash
ethos pipeline start design \
  --leader claude --worker jms --evaluator jra \
  --stage-worker critique=jra --stage-evaluator critique=jms \
  --stage-worker decide=claude --stage-worker land=claude \
  --stage-worker tracker=claude \
  --budget-minutes 60 \
  --context "Read docs/ARCHITECTURE.md and docs/WORKFLOW.md first" \
  --var feature=pipeline-v2 \
  --var target=docs/pipeline-v2.tex
```

For a Go design, use `bwk` and `mdm` in place of `jms` and `jra`. At `decide`, the leader puts the question to the operator and records the answer. `design` has no `open` stage. The leader creates the document's branch before spawning the first worker.

## Execution Loop

For each stage in the pipeline:

1. **Spawn or continue** (see "Reuse vs respawn" below): for a stage's first pass, run `ethos mission claim <id>` so the spawn is recorded under that mission, then `Agent(subagent_type=<worker>, run_in_background=true)` with a prompt pointing at the mission ID. For a re-examination of work the same agent just did — a reviewer looking at a fix to findings it raised, a worker reworking its own round — `SendMessage` to that agent instead, so it keeps the context it already built.
2. **Wait**: notification arrives when agent completes.
3. **Review**: read the diff and the result artifact.
4. **Reflect**: `ethos mission reflect <id> --file <path>`. Pass or findings.
5. **Advance or close**: if findings → `ethos mission advance <id>`; `SendMessage` the same worker to fix (not a fresh spawn) when the fix builds on its own round. If clean → `ethos mission close <id>`, next stage unblocks. `review` and `demo` have one round: close a complete review with a pass, and send its findings to `fix`.
6. **Verify commits**: the worker commits; tests must pass at every commit.

### Reuse vs respawn

A fresh `Agent()` reads everything from scratch — the diff, what the bug was,
why the last attempt failed. When the next task *builds on context the agent
already holds*, that re-read is wasted tokens and a worse result: a reviewer
spawned fresh for round 2 cannot tell "they fixed finding #2 but #3 is still
open," because it never held the findings. The harness supports continuing an
agent: `SendMessage` to its ID or name resumes it with context intact; a new
`Agent()` call starts cold.

The discriminator is **whether the next task builds on context the agent
already has:**

- **Spawn fresh** (`Agent()`): a stage's first pass, or genuinely new,
  unrelated work. There is nothing to carry, and stale context would be noise.
- **Continue** (`SendMessage` to the same agent): the *same work re-examined* —
  a code-reviewer verifying a fix to findings it raised, a test-engineer
  looking at the next round of the same code, a QA agent re-running a journey
  after a fix, a worker reworking its own prior round. It still holds the code
  model, the findings list, and the reasoning, so it only looks at what
  changed.

Two bounds: reuse is **within** a round-trip on one piece of work, not "keep
one agent alive forever" — an agent carried across different files or different
missions accumulates irrelevant context and degrades. And the mission contract
still frames the work (dispatch is two operations); `SendMessage` reuse is an
optimization on the follow-up, not a replacement for the contract.

For security-critical stages, spawn djb (security engineer — cryptographic implementation, threat-modeling, and policy) as a separate background review agent before reflecting.

## When NOT to Use Pipelines

- Exploratory research — no write-set, no success criteria
- Work you do directly (docs, ADRs, CLAUDE.md, memory files)
- Copilot/Bugbot fix rounds — mechanical, tight scope, 1 round. Use bare `Agent()` calls with the specific fix instructions.

## Single-Mission Dispatch

For work that genuinely doesn't fit a pipeline (rare):

```bash
ethos mission dispatch \
  --worker bwk --evaluator mdm \
  --write-set "internal/email/config.go,internal/email/config_test.go" \
  --criteria "1m is a valid poll interval" \
  --criteria "make check passes" \
  --context "Add 1m to validPollIntervals map" \
  --ticket PL-1234 --budget 1
```

## Contract Schema (Required Fields)

```yaml
leader: claude
worker: bwk                    # bwk|rsc|mdm|djb|adb|kwb|jbh|jms|jra
evaluator:
  handle: mdm                  # must differ from worker, no shared role
inputs:
  ticket: PL-1234              # optional Linear issue link
write_set:                     # repo-relative paths, at least one
  - internal/email/smtp.go
  - internal/email/smtp_test.go
success_criteria:              # at least one verifiable criterion
  - implicit TLS connects to smtp.fastmail.com:465
  - make check passes
budget:
  rounds: 2                    # 1-10
  reflection_after_each: true  # leader reflects after each round
```

## Worker Prompt Template

```text
Mission <id> is yours. Read it first: `ethos mission show <id>`.
The contract names the write set, success criteria, and budget.
Only write to files listed in the write set. After your work for
this round, submit a result artifact:
`ethos mission result <id> --file <path>`. See
`ethos mission result --help` for the YAML shape. Commit locally on
the current branch when the stage changes tracked files. Do not
create branches, push, or merge — return results to me.
```

Write-set admission is advisory — the leader verifies compliance during review, not the runtime.

## Evaluator Defaults

Two specialists per domain. Within each row, the worker and evaluator must be distinct handles.

| Task type | Worker | Evaluator |
|-----------|--------|-----------|
| Go internals / library design | `bwk` (Kernighan) | `rsc` (Cox) — toolchain, supply-chain |
| Go module / dependency / vuln | `rsc` | `bwk` |
| CLI / command design, help text, 80-column table output | `mdm` (McIlroy) | `bwk` — the implementer whose code renders it |
| Crypto / PGP implementation | `bwk` | `djb` (Bernstein) — security |
| Security / threat-modeling / policy (findings only) | `djb` | `bwk` |
| Infrastructure / CI / Makefile provisioning / install.sh | `adb` (Lovelace) | `djb` — provisioning is a trust boundary; `rsc` for a pure toolchain-pin change |
| Test mission of any `build` or `diagnose` run; regression test for a bug; coverage gap | `kwb` (Beck) — `*_test.go` only | the implementing specialist (`bwk`, `mdm`, `adb`) — it is their code the tests indict |
| Test infrastructure (`testserver`, `daemontest`, fixtures, helpers) | `kwb` | `bwk` |
| QA / verification gate: installed binary, CLI and daemon entry points, `scripts/`, example recipes, the manual live tier — expected-vs-actual evidence, bug reproduction | `jbh` (Bach) — read-only + Bash | `kwb` — a broken journey becomes a failing test |
| Formal methods (Z): daemon-pipeline and trust-model schemas, model-checking a formal class before implementation | `jms` (Spivey) | `jra` (Abrial) — B method |
| Formal methods (B): refinement, Event-B | `jra` | `jms` |

## Task Tracking

Pipelines handle stage sequencing via `depends_on`. Use Linear issues for tracking at the epic/task level. Use `ethos mission show <id>` and `ethos mission log <id>` for per-stage tracking. Do not duplicate pipeline sequencing in TaskCreate.

Mission contract YAMLs go in `.tmp/missions/`. Result artifact YAMLs go in `.tmp/missions/results/`.

## Biff Coordination

Biff is the team messaging system. Use it for presence, coordination, and async communication.

- `/tty <name>` — name this session
- `/plan <summary>` — set what you're working on
- `/who` — check who's active before destructive git operations
- `/read` — check inbox for messages
- `/write @<agent> <message>` — send a direct message
- `/wall <message>` — broadcast to all active agents

Start every session with `/tty beadle`, `/plan`, and `/loop 5m /biff:read`. All three before any issue work.

Every biff message requires a reply. Acknowledge instructions, answer questions, or confirm receipt. Silence is not acceptable.
