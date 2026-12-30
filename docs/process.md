# Beadle Development Process

How the COO executes multi-task epics using ethos pipelines, missions,
and specialist sub-agents. This is the approved process for all
non-trivial feature work in beadle.

## Principles

1. **The COO does not write code.** All implementation is delegated
   via ethos missions to specialist sub-agents.
2. **Sub-agents are stateless.** Each spawn is fresh — no memory of
   prior runs. The mission contract carries context between stages: it
   names the mission it depends on (`depends_on`) and the files to read.
3. **The architecture doc is not the design.** An architecture doc
   describes the end state. A task-level design describes how to get
   from the current code to that state — exact struct changes, function
   signatures, migration steps, test cases. Both must exist before
   implementation begins.
4. **The pipeline is the sequencer.** The ethos `pipeline` MCP tool
   (method `start`), or `ethos pipeline start` on the command line,
   creates one mission per stage with `depends_on` wiring. The COO is
   the quality gate between stages, not a scheduler.
5. **One branch, one PR.** All stages of a `build` run commit to the same
   feature branch. One PR at the end. Tests must pass at every commit. A
   `design` run merges its document in its own PR before the build starts.

## Pipeline Selection

Every non-trivial task uses an ethos pipeline. Select by the situation:

| Pipeline | When |
|----------|------|
| `build` | What to change is known: bug fixes with a known cause, single-file tasks, mechanical updates, a known test gap, features whose design is settled |
| `document` | Documentation-only changes |
| `design`, then `build` | Features of 4+ files with a clear goal and no settled design; complex stateful systems needing a Z-spec |
| `conceive` | New feature with product uncertainty |
| `diagnose` | Recurring bugs and incidents whose cause is unknown |
| `conceive`, `design`, one `build` per issue, then `accept` | Epics, cross-cutting work. Skip `conceive` or `design` when its question is already settled |

`build`, `diagnose`, `document` and `accept` need `--ticket PL-<n>`.

Escalation only goes up. Never demote mid-flight. When a `build` run shows
that the design is undecided, stop it and start a `design` run. When it shows
that a bug's cause is unknown, stop it and start a `diagnose` run.

## Before the Run: The Task-Level Design

A `build` run has no design stage. Its input is a finished task-level design.

**Who:** Worker (bwk for Go work, jms for a Z-spec).

**Input:** The architecture doc (end-state description) and the current
codebase.

**Where it comes from:** A `design` run when the internals are undecided. That
run has 6 stages: `design`, `critique`, `decide`, `revise`, `land`, `tracker`.
A person rules at `decide`. When the approach is already settled, the issue
named by `--ticket` holds the task-level design.

**Output:** A task-level implementation design. For each task in the
epic:

- Exact struct changes (fields added, fields removed, new types)
- Exact function signature changes
- Exact migration steps (YAML files, test fixtures, validators)
- Exact test cases to write
- Dependency order between tasks

The design must be concrete enough that implementation requires no
architectural judgment. If bwk has to make a design decision during
the `implement` stage, the design was incomplete.

**COO role:** Review the design. Verify it matches the architecture
doc. Verify every task is covered. Verify migrations are atomic where
required (e.g., struct + YAML + test fixtures in one commit when
`KnownFields(true)` is in play). Reflect with findings or pass.

## Execution: The Build Pipeline

The `build` pipeline has 7 stages: `open`, `implement`, `review`, `fix`,
`demo`, `pr`, `land`. This is the default for feature work. Each stage's
output feeds the next.

### Stage 1: Open

**Who:** COO directly. Workers never create branches.

**Output:** The ticket is In Progress in Linear, and the feature branch exists
from an up-to-date `main`. The mission result names the branch.

### Stage 2: Implement

**Who:** Worker (bwk for Go work).

**Input:** The task-level design, from the merged design document or the ticket.

**Output:** Working code. All tasks implemented in dependency order.
Each behavior change starts from a failing test. `go vet` and
`go test -race` passing.

The worker reads the design and executes it mechanically.
Deviations from the design are findings in review — not creative
latitude.

**COO role:** Review the diff against the design. Any
deviation is a finding. Verify tests pass. Reflect, advance if needed.
Verify the commits when clean.

### Between Stages 2 and 3: The Test Mission

`build` has no separate test stage. The COO dispatches one mission into the
same run once `implement` closes, and holds the `review` spawn until it closes.
The command is in
[`delegation.md`](../.claude/rules/delegation.md) § Starting a run.

**Who:** Test engineer (kwb), who writes test files only. The implementer is
never the test author of record for its own code.

**Input:** The stage 2 implementation (via `--depends-on`).

**Output:** Additional integration and edge-case tests beyond what
stage 2 produced. Focus areas:

- Happy path through the full feature
- Error paths and boundary conditions
- Cross-component interactions (e.g., hybrid pipelines with mixed runners)
- Failure modes (e.g., mid-chain abort, schema rejection)
- Security-relevant behavior (e.g., whitelist enforcement)

**COO role:** Review test coverage. Are the critical paths tested? Are
the edge cases from the architecture doc covered? Reflect, advance if
needed. Verify the commits when clean.

### Stage 3: Review

**Who:** Security engineer (djb) for security-critical work; otherwise
the default evaluator. Set it with `--stage-worker review=<handle>`.

**Input:** The full branch diff: stage 2 plus the test mission.

**Output:** A review report with findings categorized by severity, in
`.tmp/<feature>/review.md`. The stage passes when the review is complete,
whatever it found.

**COO role:** Read every finding. An invalid finding needs a documented
reason in the reflection. Every valid finding goes to stage 4.

### Stage 4: Fix

**Who:** The implementing worker. The stage 3 reviewer is the evaluator
(`--stage-evaluator fix=<handle>`), so whoever raised a finding
verifies its fix.

**Input:** The stage 3 findings file.

**Output:** Each finding fixed at a named commit, or answered with a reason.

**COO role:** Run the review cycle below until the reviewer reports clean.
This cycle may take multiple rounds. Each is a new round within stage 4 — not
a new stage.

Do not skip findings. Do not defer findings to follow-up work. Fix
everything in this stage.

### Stage 5: Demo

**Who:** QA engineer (jbh), read-only plus Bash. The COO runs the MCP-tool
journeys that jbh cannot reach.

**Input:** The fixed branch, after `make check` and the local review sequence
([`WORKFLOW.md`](WORKFLOW.md) § Local review before the PR) are clean.

**Output:** The tested commit, each command run through the installed binary,
and expected versus actual output ([`WORKFLOW.md`](WORKFLOW.md) § The demo gate).

**COO role:** Read the evidence. A broken journey is a defect. Before the demo
result is submitted, dispatch kwb (failing test), then the implementer (fix),
into the run with `--pipeline`. Then jbh repeats the demo and submits.

If a failing result was already submitted, close the demo with
`ethos mission close <demo-mission-id> --status failed`. Dispatch the same two
fix missions, then create a new demo with `ethos mission create --file <path>`.
Its contract sets `type: demo`, `write_set: []`, the run's `pipeline` id,
`depends_on: [<fix-mission-id>]` and `replaces: <demo-mission-id>`.
`ethos mission dispatch` cannot create it, because it requires a write set.

### Stage 6: PR

**Who:** COO directly (documentation and GitHub operations are not delegated).

**Output:** The documentation commit, then an open PR with green checks and
every review thread answered and resolved. The documentation commit covers:

- CHANGELOG entry under `## [Unreleased]`
- DESIGN.md ADR status updates (PROPOSED → SETTLED)
- DESIGN.md example updates if the implementation changed field names
- README updates if user-facing behavior changed

Commit the documentation before pushing. Then mark the ticket Done in Linear,
and push. If the PR is abandoned or closed unmerged, reopen the ticket.

### Stage 7: Land

**Who:** COO directly.

**Output:** The merge commit on `main`, the branch deleted, and the ticket
confirmed Done.

If code changed after the demo passed, jbh repeats the demo on the new head
before the merge. The `land` result records the tested commit and the output.
A broken journey gets the same two fix missions as in stage 5, then another
demo.

## Execution Loop Per Stage

The COO performs `open`, `pr` and `land` directly and submits their results.
Every other stage runs this loop:

```text
1. Claim: ethos mission claim <id>
   The next agent spawn is recorded under this mission.
   Spawn: Agent(subagent_type=<worker>, run_in_background=true)
   Prompt: "Mission <id> is yours. Read it: ethos mission show <id>."
   Fresh agent — no memory of prior stages.

2. Wait: notification arrives when agent completes.

3. Review: read the diff and the result artifact.

4. Reflect: ethos mission reflect <id> --file <path>
   Pass → ethos mission close <id>, next stage unblocks.
   Findings on this stage's own work → ethos mission advance <id>.
   review and demo have one round and cannot advance. A complete review
   passes and closes; its findings go to fix.

5. If advanced: spawn fresh worker to address findings.
   Go to step 2. Repeat until clean.

6. Verify: the worker's commits are on the branch and tests pass at each one.
```

## Review and Fix Cycle (Detail)

Stage 3 is one complete review. Stage 4 can take multiple rounds. Each round is:

```text
Round N:
  1. COO reads findings
  2. Worker (bwk) fixes, submits result
  3. Reviewer (djb or evaluator) re-reviews the fix
  4. COO reflects
  5. If findings remain: advance to round N+1, go to step 1
  6. If no findings: close stage
```

The `fix` stage has a budget of 3 rounds, enough for 2-3 review cycles.
Security-critical stages (whitelist, exec, crypto) typically need
2 cycles. Interface changes typically need 1.

## Task Tracking

Every epic has Linear issues (label `repo:beadle`) that map to the work. The task list
is the COO's primary tracking instrument — it shows what's done,
what's in progress, and what's blocked.

**Issue structure for an epic:**

- One epic issue (type label `Epic`)
- The epic issue is the `--ticket` of its `build` run when one run covers the
  epic. When the epic splits into several runs, each run's `--ticket` is its
  own child issue, and `accept` closes the epic
- One task issue per pipeline stage (type label `Improvement` or `Feature`)
- Each task issue's description includes the stage name, worker, and
  evaluator

**Lifecycle per task issue:**

```text
set the issue In Progress   # when stage starts
  → spawn worker, review, reflect loop
set the issue Done          # when stage closes clean
```

The issues mirror the pipeline stages. When a stage closes in ethos,
the corresponding issue closes. The `open` stage marks the run's ticket
In Progress. The `pr` stage marks it Done before the push, and the `land` stage
confirms it. An epic that is the run's ticket follows the same rule. Reopen the
ticket if the PR is abandoned or closed unmerged.

**In-session tracking:** Use `TaskCreate` for the active session's
task list. Map each task to its Linear issue ID. Mark tasks `in_progress`
when starting, `completed` when the issue closes. This gives the
user visibility into progress without checking Linear directly.

## Setup Checklist

Before starting an epic:

1. Confirm the task-level design exists (see "Before the Run")
2. Create task issues for each pipeline stage (if not already created)
3. `/plan` with epic summary
4. Preview the run with the `pipeline` MCP tool (`dry_run`), or with `--dry-run`
   on the command below. Read the contracts
5. Start the run:

   ```bash
   ethos pipeline start build \
     --leader claude --worker bwk --evaluator mdm \
     --stage-worker open=claude \
     --stage-worker review=djb --stage-evaluator review=bwk \
     --stage-evaluator fix=djb \
     --stage-worker demo=jbh --stage-evaluator demo=kwb \
     --stage-worker pr=claude --stage-worker land=claude \
     --ticket PL-<n> --budget-minutes 60 \
     --context "<files to read, rules>" \
     --var feature=<name> --var target=<paths>
   ```

   `feature` is a short name with no spaces. `target` names every file or
   directory the change touches, tests and docs included
6. Create session task list (`TaskCreate`) mapping each task to its issue
7. Begin stage 1: set the ticket In Progress in Linear, then
   `git checkout -b feat/<name> main`

## Shipping

After stage 4:

1. `make check` — all quality gates pass, then the local review sequence on the full diff ([`WORKFLOW.md`](WORKFLOW.md) § Local review before the PR)
2. Stage 5: demo the reviewed commit
3. Stage 6: commit the documentation, mark the ticket Done in Linear, push branch, create PR
4. Qodo and Bugbot review once at open, at most two rounds ([`WORKFLOW.md`](WORKFLOW.md))
5. Stage 7: merge
6. Confirm the ticket is Done, and close the `pr` and `land` task issues in Linear
7. Recap email to the CEO

## What Can Go Wrong

| Risk | Mitigation |
|------|-----------|
| The task-level design is incomplete | Stage 2 worker makes design decisions → caught in review as deviations |
| Stage 2 is too large (many tasks) | Reflect with specific findings per task, not a blanket "redo" |
| Stage 3 review finds many issues | Multiple rounds in stage 4 — budget for it. Don't rush to close. |
| Worker misreads the mission contract | Fresh spawn with clearer prompt. The contract is the spec — if the contract is ambiguous, fix the contract. |
| Tests pass but the feature doesn't work | The test mission must include e2e tests, not just unit tests. Stage 5 runs the installed binary. COO verifies by running the code. |
