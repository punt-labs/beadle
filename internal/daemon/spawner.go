package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var validMissionIDRe = regexp.MustCompile(`^m-[a-z0-9][a-z0-9-]{0,61}$`)

// ValidMissionID reports whether id matches the mission ID format.
func ValidMissionID(id string) bool {
	return validMissionIDRe.MatchString(id)
}

// WorkerResult holds the outcome of a Claude Code worker session.
type WorkerResult struct {
	MissionID string
	Output    string
	SessionID string
	IsError   bool
	ExitCode  int
}

// WorkerSpawner runs a Claude Code session for a mission.
type WorkerSpawner struct {
	APIKey    string
	MaxTurns  int
	MaxBudget string
	Timeout   time.Duration
	Logger    *slog.Logger
}

// Compile-time check: *WorkerSpawner satisfies Spawner (pipeline.go).
var _ Spawner = (*WorkerSpawner)(nil)

// workerJSON is the JSON shape returned by claude --output-format json.
type workerJSON struct {
	Result    string `json:"result"`
	SessionID string `json:"session_id"`
	IsError   bool   `json:"is_error"`
}

func (s *WorkerSpawner) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.New(slog.DiscardHandler)
}

// Run executes a Claude Code worker for the given mission.
// The context governs subprocess lifetime — cancel it for graceful shutdown.
// mcpConfigPath and systemPromptPath must be paths to existing files;
// the caller is responsible for cleanup. tools is the recipe's declared
// Command.Tools, passed verbatim to claude's --tools flag: a nil or empty
// slice joins to "", which --tools documents as disabling every built-in
// tool -- empty means none, not a default set. This governs only the
// built-in tool surface; MCP-server tools are a separate grant made by
// mcpConfigPath's contents. envOverrides are added to the subprocess
// environment (e.g. secrets resolved by the daemon for a command). Pass nil
// when no overrides are needed.
func (s *WorkerSpawner) Run(ctx context.Context, missionID, mcpConfigPath, systemPromptPath string, tools []string, envOverrides map[string]string) (WorkerResult, error) {
	if !ValidMissionID(missionID) {
		return WorkerResult{MissionID: missionID}, fmt.Errorf("invalid mission ID %q", missionID)
	}

	timeout := s.Timeout
	if timeout == 0 {
		timeout = 30 * time.Minute
	}
	maxTurns := s.MaxTurns
	if maxTurns == 0 {
		maxTurns = 50
	}
	maxBudget := s.MaxBudget
	if maxBudget == "" {
		maxBudget = "5.00"
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prompt := "Execute mission " + missionID
	args := []string{
		"-p",
		"--bare",
		"--mcp-config", mcpConfigPath,
		"--append-system-prompt-file", systemPromptPath,
		"--output-format", "json",
		"--max-turns", strconv.Itoa(maxTurns),
		"--max-budget-usd", maxBudget,
		"--permission-mode", "auto",
		// --tools ""  disables every built-in tool; --tools "Bash,Read" grants
		// exactly those. strings.Join(nil, ",") == "", so a recipe with no
		// declared Tools gets none by construction -- there is no separate
		// omit-the-flag branch to keep in sync with that rule. This governs
		// only the built-in surface (Bash, Read, Edit, ...); MCP-server tools
		// are granted separately, by what mcpConfigPath lists.
		"--tools", strings.Join(tools, ","),
		// -- ends option parsing; prompt is always positional even if it starts with -
		"--", prompt,
	}

	claudePath, err := exec.LookPath("claude")
	if err != nil {
		return WorkerResult{MissionID: missionID, ExitCode: -1},
			fmt.Errorf("find claude binary: %w", err)
	}

	// Worker needs real HOME so MCP servers (ethos, beadle-email) can find
	// their config at ~/.punt-labs/. --bare mode already skips CLAUDE.md,
	// hooks, plugins, and auto memory. The adversarial system prompt is the
	// defense against prompt injection reaching sensitive files.
	// TODO: container isolation (network namespace, seccomp) for defense-in-depth.
	workerHome := os.Getenv("HOME")

	// Restricted PATH: claude binary dir + /usr/bin (git, basic tools).
	// MCP server binaries (ethos, beadle-email, mcp-proxy) do not depend on this
	// PATH at all: BuildMCPConfig (templates.go) resolves each one's Command
	// in the daemon's own environment at config-build time and writes the
	// absolute path into the per-spawn mcp-config, before this worker ever
	// starts. Widening workerPATH is therefore never the right fix for an
	// MCP server a worker cannot reach -- see docs/worker-mcp-path.md
	// (DES-037).
	workerPATH := filepath.Dir(claudePath) + ":/usr/bin:/usr/local/bin"

	s.logger().Debug("Worker configuration resolved",
		"mission", missionID,
		"hasAPIKey", s.APIKey != "")
	cmd := exec.CommandContext(ctx, claudePath, args...)
	// Minimal env: only what claude needs. Do not leak daemon credentials
	// (BEADLE_IMAP_PASSWORD, BEADLE_RESEND_API_KEY, etc.) to the subprocess.
	// Build env as a map, apply overrides, then force-set protected vars
	// AFTER overrides so they always win.
	envMap := map[string]string{
		"ANTHROPIC_API_KEY": s.APIKey,
		"HOME":              workerHome,
		"PATH":              workerPATH,
		"USER":              os.Getenv("USER"),
	}
	for k, v := range envOverrides {
		envMap[k] = v
	}
	// Force-set protected vars AFTER overrides — never allow override.
	envMap["ANTHROPIC_API_KEY"] = s.APIKey
	envMap["HOME"] = workerHome
	envMap["PATH"] = workerPATH
	envMap["BEADLE_LOG_MISSION_ID"] = missionID
	for _, name := range []string{"PUNT_TELEMETRY", "BEADLE_TELEMETRY"} {
		if value, ok := os.LookupEnv(name); ok {
			envMap[name] = value
		}
	}

	cmd.Env = make([]string, 0, len(envMap))
	for k, v := range envMap {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	s.logger().Debug("Worker environment prepared", "variable_count", len(envMap))
	s.logger().Info("spawning worker", "mission", missionID, "timeout", timeout)

	out, err := cmd.CombinedOutput()

	// Worker stdout is email-derived model output, not diagnostic text.
	s.logger().Info("Worker process completed",
		"mission", missionID,
		"output_bytes", len(out), "success", err == nil)
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
			s.logger().Debug("Worker exit status received",
				"mission", missionID,
				"exitCode", exitCode)
		} else {
			return WorkerResult{MissionID: missionID, ExitCode: -1},
				fmt.Errorf("run claude for mission %s: %w", missionID, err)
		}
	}

	result, parseErr := parseWorkerOutput(missionID, out, exitCode)
	if parseErr != nil {
		return result, parseErr
	}
	// Non-zero exit is always an error, even if JSON parsed successfully.
	if exitCode != 0 {
		result.IsError = true
	}
	return result, nil
}

// parseWorkerOutput parses the JSON output from a claude --output-format json
// invocation and returns a WorkerResult.
func parseWorkerOutput(missionID string, out []byte, exitCode int) (WorkerResult, error) {
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return WorkerResult{
			MissionID: missionID,
			IsError:   true,
			ExitCode:  exitCode,
		}, fmt.Errorf("worker for mission %s produced empty output (exit code %d)", missionID, exitCode)
	}

	var parsed workerJSON
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return WorkerResult{
			MissionID: missionID,
			Output:    trimmed,
			IsError:   true,
			ExitCode:  exitCode,
		}, fmt.Errorf("parse worker output for mission %s: %w", missionID, err)
	}

	return WorkerResult{
		MissionID: missionID,
		Output:    parsed.Result,
		SessionID: parsed.SessionID,
		IsError:   parsed.IsError,
		ExitCode:  exitCode,
	}, nil
}
