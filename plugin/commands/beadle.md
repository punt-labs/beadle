---
description: "Enable or disable beadle in this repo"
argument-hint: "enable | disable [local | project]"
allowed-tools: ["mcp__plugin_beadle_email__enable", "mcp__plugin_beadle-dev_email__enable", "CronList", "CronCreate", "CronDelete"]
---
<!-- markdownlint-disable MD041 -->

Arguments: $ARGUMENTS

Accept exactly one verb (`enable` or `disable`), optionally followed by a
scope (`local` or `project`). Default to `local`. For any other arguments,
explain the usage without calling a tool.

Call beadle's `enable` MCP tool with `action` set to the verb and `scope` set
to the selected scope. After a successful disable that reports Beadle is off,
call `CronList` and `CronDelete` every job whose prompt is exactly
`/inbox --scheduled` or the legacy `/inbox`. Match the entire prompt field,
not a suffix; for text rows, read the full text after the first colon and space
that separate the job ID and schedule from the prompt. Skip any job whose full
prompt is not shown.
If disable leaves Beadle on, leave the jobs alone. After a successful enable
that reports a saved inbox polling interval, call `CronList`. If there is no
job with either exact prompt, call `CronCreate` with `prompt: "/inbox --scheduled"`,
`recurring: true`, `durable: true` and the cron expression for that interval:
`1m` → `*/1 * * * *`, `2m` → `*/2 * * * *`, `3m` → `*/3 * * * *`,
`5m` → `*/5 * * * *`, `10m` → `*/10 * * * *`, `15m` → `*/15 * * * *`,
`30m` → `*/30 * * * *`, `1h` → `0 * * * *`, `2h` → `0 */2 * * *`.
Leave jobs alone on errors or if enable reports no saved interval.
Report the tool's result and any jobs created or deleted. For project scope, remind
the user to commit the changes through a PR; local scope is not committed.
