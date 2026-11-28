---
description: "Enable or disable beadle in this repo"
argument-hint: "enable | disable [local | project]"
allowed-tools: ["mcp__plugin_beadle_email__enable", "mcp__plugin_beadle-dev_email__enable"]
---
<!-- markdownlint-disable MD041 -->

Arguments: $ARGUMENTS

Accept exactly one verb (`enable` or `disable`), optionally followed by a
scope (`local` or `project`). Default to `local`. For any other arguments,
explain the usage without calling a tool.

Call beadle's `enable` MCP tool with `action` set to the verb and `scope` set
to the selected scope. Report the tool's result. For project scope, remind
the user to commit the changes through a PR; local scope is not committed.
