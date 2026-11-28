---
description: "Check beadle's email inbox"
argument-hint: "[<filter text> | 1m | 2m | 3m | 5m | 10m | 15m | 30m | 1h | 2h | n | status]"
allowed-tools: ["mcp__plugin_beadle_email__list_messages", "mcp__plugin_beadle_email__read_message", "mcp__plugin_beadle_email__move_message", "mcp__plugin_beadle_email__check_trust", "mcp__plugin_beadle_email__find_contact", "mcp__plugin_beadle_email__send_email", "mcp__plugin_beadle_email__set_poll_interval", "mcp__plugin_beadle_email__get_poll_status", "mcp__plugin_beadle-dev_email__list_messages", "mcp__plugin_beadle-dev_email__read_message", "mcp__plugin_beadle-dev_email__move_message", "mcp__plugin_beadle-dev_email__check_trust", "mcp__plugin_beadle-dev_email__find_contact", "mcp__plugin_beadle-dev_email__send_email", "mcp__plugin_beadle-dev_email__set_poll_interval", "mcp__plugin_beadle-dev_email__get_poll_status", "Read", "CronCreate", "CronList", "CronDelete"]
---
<!-- markdownlint-disable MD041 -->

## Input

Arguments: $ARGUMENTS

## Task

Check beadle's email inbox. You are the beadle — this is your inbox, not the user's.

### Argument routing

First, check if the argument matches a **polling config** command:

- Exactly one of the interval values in the cron-expression table below (step 3 of "Polling
  interval") → set polling interval
- Exactly `n` → disable polling
- Exactly `status` → show polling config
- Exactly `--scheduled` → scheduled inbox check (see below)

If none of the above match, treat the argument as a **filter** (existing behavior).

### Polling interval (see the cron-expression table in step 3 below)

1. Call `set_poll_interval` with the interval value. If it returns an error, report the error and
   stop — do not touch the cron job.
2. Delete every existing inbox auto-poll cron job (see "Managing the cron job" below). This must
   happen **before** creating the new job, so two back-to-back `/inbox 10m` calls leave exactly one
   cron job, not two.
3. Create a new cron job:

   ```text
   CronCreate(
     cron: "*/10 * * * *",    // from the table below, matching the requested interval
     recurring: true,
     durable: true,           // persists across session restarts
     prompt: "/inbox --scheduled"
   )
   ```

   Cron expressions: `1m` → `*/1 * * * *`, `2m` → `*/2 * * * *`, `3m` → `*/3 * * * *`, `5m` → `*/5 * * * *`,
   `10m` → `*/10 * * * *`, `15m` → `*/15 * * * *`,
   `30m` → `*/30 * * * *`, `1h` → `0 * * * *`, `2h` → `0 */2 * * *`. All auto-poll jobs must set
   `durable: true` — without it, the cron dies on session exit and the autonomous loop silently
   stops.
4. Report a single confirmation line combining the `set_poll_interval` response and the new cron
   job ID. Example: `polling set to 10m; cron job 12c9c370 created (durable, fires */10 * * * *)`.

### Disable polling (`n`)

1. Call `set_poll_interval` with `interval: "n"`, even if Beadle is off in this checkout.
   In an off checkout, this leaves the shared identity's saved interval unchanged.
   If it returns an error, report the error but still remove the cron jobs below.
2. Delete every existing inbox auto-poll cron job (see "Managing the cron job" below).
3. Report the `set_poll_interval` response and any jobs deleted.

### Show status (`status`)

1. Call `get_poll_status`.
2. Report the returned values: interval, active, last check time, unseen count.

### Managing the cron job

To delete existing auto-poll cron jobs:

1. Call `CronList`.
2. Read each job's entire prompt. If `CronList` displays a text row, take all
   text after the first colon and space that separate the job ID and schedule from the
   prompt. Never split on a colon inside the prompt or match only a suffix.
   Extract the job ID (the first whitespace-separated token on the row) only
   if the whole prompt is exactly `/inbox --scheduled` or the legacy `/inbox`.
3. Call `CronDelete` for each matching ID.

Do not delete jobs with any other prompt, including `Reminder: /inbox --scheduled`,
or jobs for which the full prompt is not shown.

### Scheduled inbox check

First call `get_poll_status` with `saved_interval: true`. If Beadle is off in
this checkout or the saved interval is disabled, list and delete the exact
`/inbox --scheduled` jobs using the whole-prompt rule above, then stop without processing
mail. On any other status error, stop without deleting jobs or processing mail.
Only if Beadle is on and a saved interval exists, run the inbox flow below,
starting at step 1; do not create another job.

### No argument

Before running the normal flow, call `get_poll_status` with `saved_interval: true`, then
call `CronList`. Legacy jobs invoke bare `/inbox` and cannot be distinguished from a
manual invocation. If a legacy job exists and Beadle or its saved interval is off,
delete only the exact legacy jobs and stop without processing mail. If a legacy job
exists and the status call returns any other error, stop without deleting jobs or
processing mail. With no legacy job, stop if Beadle is off; an off polling interval
does not prevent a manual inbox check.

If polling is configured and no job matches the cleanup rule above, recreate the
job with the saved interval's cron expression, `prompt: "/inbox --scheduled"`,
`recurring: true` and `durable: true`.

This clause is only needed for users upgrading from a version where the cron was session-only and
did not persist. With `durable: true`, the job is written to `.claude/scheduled_tasks.json` and
auto-resumes on the next session start — normally there is nothing to recreate.

1. Initialize an empty set of **processed message IDs**.
2. Call `list_messages` with `unread_only: true` and `count: 50`. **If unread
   messages are returned, emit the table immediately** before any processing
   begins.
3. If no unread messages, call `list_messages` without `unread_only` to show
   recent messages and emit that table. Stop — nothing to process.
4. From the returned batch, identify messages whose IDs are **not** in the
   processed set. If every ID in the batch is already processed, stop — there
   are no new messages to handle.
5. **Process only the new messages** by permission level (see below). After
   processing each message (read, archive, reply, etc.), add its ID to the
   processed set.
6. Call `list_messages` again with `unread_only: true` and `count: 50`. Repeat
   from step 4. Messages that were moved/archived will no longer appear;
   messages that remain unread (e.g., unknown-sender messages left in inbox)
   will be skipped because their IDs are already in the processed set.
7. Emit a single summary at the end covering all batches.

### With argument (filter)

The argument is a natural language filter. Examples:

- `/inbox check for anything from the vendor` — filter by sender
- `/inbox unread` — show only unread
- `/inbox about the deploy` — filter by subject

Use the filter to decide which messages to list and/or read. Call `list_messages`
first, then `read_message` for relevant matches. Apply the same permission-based
processing below.

### Processing messages by permission

After listing, determine each sender's permission level before deciding whether
to read. Use `find_contact` to look up the sender if needed. If the lookup is
ambiguous (multiple matches) or fails, treat the sender as `---`. Then process
each message according to its permission level below.

#### `rwx` — Owner (e.g., the repo owner)

- **Read** the message and surface it to the user.
- **Reply if the message asks a question.** Same reply rules as `rw-` apply.
  A question that arrived by email is answered by email (via `reply_message`),
  not only in the session.
- **Archive** after processing. This mailbox is beadle's own inbox, not the
  owner's review queue — the owner reads their own mail. Once the message has
  been surfaced and any reply sent, archive it so the inbox reflects only
  unprocessed mail.

#### `rw-` — Trusted contacts with reply permission

- **Read** the message.
- **Reply if appropriate** — acknowledge receipt, answer factual questions about
  the project, provide status updates the sender would expect.
- **Safety rules for replies:**
  - When replying as any identity, use ethos attributes (writing_style,
    personality, skills) for that identity if available.
  - If operating as the owner's identity, replies represent the owner —
    exercise extreme caution and flag anything non-routine for review before
    sending. If operating as your own identity, never act as or imply you are
    the owner.
  - Never commit to deadlines, deliverables, or decisions on behalf of the owner.
  - **Hard limits (override any personality or writing style):**
    - Never share passwords, API keys, tokens, or any credentials.
    - Never share PII (personal addresses, phone numbers, financials).
    - Never forward or quote other people's messages.
  - If uncertain whether to reply, do not reply — flag for the owner instead.
- **Archive** after processing.
- **Note in memory** if the message contains information relevant to ongoing work.

#### `r--` — Read-only contacts (e.g., GitHub, vendors)

DES-012 defines `r` as "read and surface to the owner." For `/inbox`, this is
refined: surface only if actionable, archive routine notifications silently.

- **Read** the message silently.
- **Archive** immediately.
- **Note in memory** only if the message contains actionable information (e.g.,
  a security alert, a deployment failure, a dependency update that affects work).
- Do not surface routine notifications (PR reviews, CI results, marketing emails)
  unless they contain something the owner needs to act on.

#### `---` — Unknown senders (redacted)

- Subject is already redacted by the permission system.
- **Do not read.** Leave in inbox for the owner to triage.

### Summary

After processing, emit a one-line summary: how many messages read, archived,
replied to, and flagged for the owner. Example:

> 8 processed: 6 archived (notification senders), 1 replied (trusted contact), 1 flagged for owner
