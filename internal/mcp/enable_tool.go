package mcp

import (
	"context"
	"fmt"
	"strings"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/punt-labs/beadle/internal/enable"
)

// action is the enable tool's verb — the one vocabulary shared with the CLI
// (§2.14), not an enabled:bool. The two consts are the single source for the
// tool's Enum values, its validation, and its dispatch, so a typo cannot slip
// in at one use site and disagree with another.
type action string

const (
	actionEnable  action = "enable"
	actionDisable action = "disable"
)

// enableTool is the Claude Code surface for beadle's enable/disable verbs
// (§2.14). It writes the same <repo>/.punt-labs/beadle/enabled marker the CLI
// writes and never runs git: the working-tree change is committed through a PR
// like any other.
func enableTool() mcplib.Tool {
	return mcplib.NewTool("enable",
		mcplib.WithDescription(
			"Enable or disable beadle for this checkout (local) or for the project. Project changes should be committed through a PR.",
		),
		mcplib.WithString("scope", mcplib.Enum("local", "project"), mcplib.DefaultString("local")),
		mcplib.WithBoolean("refresh", mcplib.Description("Refresh the deposited guide on enable")),
		mcplib.WithBoolean("opt_out", mcplib.Description("Record a project-wide opt-out on disable")),
		mcplib.WithBoolean("clear_opt_out", mcplib.Description("Lift the project-wide opt-out on enable")),
		mcplib.WithString("action",
			mcplib.Required(),
			mcplib.Description("enable or disable"),
			mcplib.Enum(string(actionEnable), string(actionDisable)),
		),
	)
}

func (h *handler) enable(_ context.Context, req mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
	raw, err := req.RequireString("action")
	if err != nil {
		return mcplib.NewToolResultError("action is required"), nil
	}
	act := action(raw)
	if act != actionEnable && act != actionDisable {
		return mcplib.NewToolResultError(fmt.Sprintf("action must be %q or %q, got %q", actionEnable, actionDisable, raw)), nil
	}

	// A handler built outside RegisterTools has no resolver; guard rather than
	// panic on a nil func.
	if h.repoRoot == nil {
		return mcplib.NewToolResultError("repo-root resolver not configured"), nil
	}
	root, err := h.repoRoot()
	if err != nil {
		return mcplib.NewToolResultError(err.Error()), nil
	}

	// Progress is collected, not printed: the MCP surface reports through the
	// tool result, which repeats the settings.json lines.
	var report progressLog
	opts := enable.Options{
		Scope:       req.GetString("scope", "local"),
		Refresh:     req.GetBool("refresh", false),
		OptOut:      req.GetBool("opt_out", false),
		ClearOptOut: req.GetBool("clear_opt_out", false),
	}
	if err := enable.Apply(root, string(act), opts, report.printf); err != nil {
		return mcplib.NewToolResultError(fmt.Sprintf("%s: %v", act, err)), nil
	}
	if opts.Scope == "project" {
		report.printf("Commit the project changes through a PR.\n")
	}
	state := enable.Effective(root)
	report.printf("Beadle is %s", state)
	if act == actionEnable && state.Enabled && h.poller != nil {
		if cfg, _, err := h.pollConfig(); err == nil {
			if _, configured := cfg.PollDuration(); configured {
				report.printf("\nSaved inbox polling interval: %s", cfg.PollInterval)
			}
		}
	}
	return textResult(strings.Join(report.lines, ""))
}

func statusTool() mcplib.Tool {
	return mcplib.NewTool("status", mcplib.WithDescription("Report beadle's effective repository enablement."))
}

func (h *handler) status(_ context.Context, _ mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
	if h.repoRoot == nil {
		return mcplib.NewToolResultError("repo-root resolver not configured"), nil
	}
	root, _ := h.repoRoot()
	return textResult("Beadle is " + enable.Effective(root).String())
}

// GateTools blocks automatic MCP activity before operational handlers or their
// telemetry run. The enablement and status tools stay available while off.
func GateTools(checkout string) server.ToolHandlerMiddleware {
	return func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
			if checkout != "" && req.Params.Name != "enable" && req.Params.Name != "status" {
				if state := enable.Effective(checkout); !state.Enabled {
					if req.Params.Name == "set_poll_interval" && req.GetString("interval", "") == "n" {
						return textResult("Polling is off in this checkout. The shared identity's saved interval was not changed.")
					}
					return mcplib.NewToolResultError("Beadle is " + state.String() + ". Run beadle-email enable or /beadle:beadle enable in this checkout."), nil
				}
			}
			return next(ctx, req)
		}
	}
}

// progressLog collects enable/disable progress so the tool result can repeat
// the permission rules changed, which the CLI prints to stderr.
type progressLog struct{ lines []string }

func (l *progressLog) printf(format string, a ...any) {
	l.lines = append(l.lines, fmt.Sprintf(format, a...))
}
