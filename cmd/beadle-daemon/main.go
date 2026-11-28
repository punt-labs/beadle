// Command beadle-daemon is a background daemon that monitors email
// and executes GPG-signed owner instructions.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/punt-labs/punt-observe-go/logging"
	"github.com/spf13/cobra"

	"github.com/punt-labs/beadle/internal/daemon"
	"github.com/punt-labs/beadle/internal/email"
	"github.com/punt-labs/beadle/internal/enable"
	"github.com/punt-labs/beadle/internal/identity"
	"github.com/punt-labs/beadle/internal/paths"
	"github.com/punt-labs/beadle/internal/secret"
	"github.com/punt-labs/beadle/internal/usage"
)

var (
	version    = "dev"
	verbose    bool
	logHandler *logging.Handler
	appUsage   *usage.Client
	appLogger  = slog.New(slog.DiscardHandler)
)

var rootCmd = &cobra.Command{
	Use:   "beadle-daemon",
	Short: "beadle-daemon: background daemon for Beadle",
	// Without this, every `verify` verdict is buried under a help dump
	// whose --signer line alone wraps and dominates the screen -- the
	// operator reads "I used the command wrong" when the command actually
	// worked and returned a verdict. cmd/beadle-email/main.go already sets
	// this; beadle-daemon had drifted from its own sibling's pattern.
	SilenceUsage: true,
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		level := slog.LevelInfo
		if verbose || os.Getenv("BEADLE_DEBUG") != "" {
			level = slog.LevelDebug
		}
		var err error
		logHandler, err = logging.New(paths.Namespace, "daemon", logging.WithLevel(level))
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return fmt.Errorf("initialize logging: log lock busy; another beadle process may be holding it; retry: %w", err)
			}
			return fmt.Errorf("initialize logging: %w", err)
		}
		appLogger = slog.New(logHandler).With("component", "beadle.daemon")
		appUsage = usage.New(appLogger.With("component", "beadle.usage"))
		appLogger.Debug("Diagnostic logging configured")
		appLogger.Info("Command started", "command", cmd.Name())
		return nil
	},
}

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Start the daemon",
	Long:  "Start the background daemon. Polls for new mail and blocks until SIGTERM or SIGINT.",
	RunE: func(cmd *cobra.Command, _ []string) error {
		logger := appLogger
		checkout, _ := enable.RepoRoot()
		canPoll := func() bool { return checkout == "" || enable.Effective(checkout).Enabled }

		resolver, err := newResolver()
		if err != nil {
			return fmt.Errorf("create resolver: %w", err)
		}

		dataDir, err := paths.DataDir()
		if err != nil {
			return fmt.Errorf("resolve data dir: %w", err)
		}

		store := &daemon.PipelineStore{
			Dir:    filepath.Join(dataDir, "pipelines"),
			Logger: logger,
		}
		sweepStalePipelines(store, logger)

		// StartPruning runs Prune once immediately -- after the sweep
		// above, so a pipeline this daemon just marked "failed" is
		// eligible for removal on that first pass -- and then on
		// DefaultPruneInterval for as long as the daemon runs. A daemon
		// that stays up for months must keep enforcing retention, not
		// just once at startup.
		store.StartPruning(daemon.DefaultRetention)
		defer store.StopPruning()

		missionsTmpDir := filepath.Join(dataDir, "tmp", "missions")
		if err := os.MkdirAll(missionsTmpDir, 0o750); err != nil {
			return fmt.Errorf("create missions tmp dir: %w", err)
		}
		missions := &daemon.EthosMissionCreator{
			TmpDir: missionsTmpDir,
		}

		// Resolve API key: keychain → file → BEADLE_ANTHROPIC_API_KEY env.
		var apiKey string
		var apiSource string
		apiKey, secretErr := secret.Get("anthropic-api-key")
		if secretErr == nil {
			apiSource = "beadle secret"
		} else if errors.Is(secretErr, secret.ErrNotFound) {
			// Not in any beadle backend — fall back to standard Claude env var.
			apiKey = os.Getenv("ANTHROPIC_API_KEY")
			if apiKey != "" {
				apiSource = "ANTHROPIC_API_KEY env"
			}
		} else {
			// Non-ErrNotFound error (e.g., unsafe file perms) — fail closed.
			logger.Error("secret backend error for anthropic-api-key, worker spawning disabled", "error", logging.Escape(secretErr.Error()))
		}
		var spawner *daemon.WorkerSpawner
		var templates *daemon.MissionTemplate
		if apiKey != "" {
			spawner = &daemon.WorkerSpawner{
				APIKey: apiKey,
				Logger: logger,
			}
			templates = &daemon.MissionTemplate{
				TmpDir: missionsTmpDir,
				Logger: logger,
			}
			logger.Info("worker spawning enabled", "source", apiSource)
		} else if secretErr == nil || errors.Is(secretErr, secret.ErrNotFound) {
			logger.Warn("worker spawning disabled: no API key found (checked: secret backends, ANTHROPIC_API_KEY env)")
		}

		// gpgBinary is the gpg binary used to verify command-file
		// signatures. It is not identity-scoped: command verification
		// runs once at startup, before any identity's mailbox is
		// polled, so there is no per-message email.Config to read
		// gpg_binary from yet. "gpg" matches email.Config's own
		// default (internal/email/config.go).
		const gpgBinary = "gpg"

		ownerKeyID, loadCommandsEnabled := resolveDaemonOwnerKeyID(filepath.Join(dataDir, "daemon.json"), resolver, logger)

		// Load command definitions.
		cmdDir := filepath.Join(dataDir, "commands")
		commands := loadDaemonCommands(cmdDir, gpgBinary, ownerKeyID, loadCommandsEnabled, logger)
		if loadCommandsEnabled {
			logger.Info("commands loaded", "count", len(commands), "dir", logging.Escape(cmdDir), "signature_enforcement", true)
		} else {
			logger.Info("commands loaded", "count", len(commands), "dir", logging.Escape(cmdDir), "command_loading", "disabled")
		}

		// Configure planner. Use RulePlanner with a "summarize" rule.
		// Reply is auto-appended by the executor after the last stage. The
		// summarize command takes no args -- the triggering email's body
		// reaches the worker through the per-spawn system prompt file
		// (StagePayload, BuildSystemPromptForTools in internal/daemon's
		// templates.go), never the mission contract; see
		// docs/email-payload-handoff.md (DES-038) and beadle-ivtd. An
		// earlier version of this rule passed a literal placeholder string
		// here ("see email body") instead of the body itself, which a
		// worker with no other way to get the real content had every
		// reason to go fetch on its own.
		var planner daemon.Planner
		if len(commands) > 0 {
			rules := []daemon.RuleEntry{
				{
					Pattern: "(?i)summarize|summary",
					Commands: []daemon.CommandCall{
						{Command: "summarize"},
					},
				},
			}
			rp, rpErr := daemon.NewRulePlanner(rules)
			if rpErr != nil {
				logger.Error("create rule planner", "error", logging.Escape(rpErr.Error()))
			} else {
				planner = rp
			}
		}

		handler := daemon.NewMailHandler(cmd.Context(), resolver, email.DefaultDialer{}, missions, spawner, templates, logger, 0, planner, commands, store, daemon.WithUsage(appUsage))
		defer handler.Stop()

		// The daemon acts on owner commands — untagged and repo-agnostic,
		// gated by sender-permission and transport-trust — so its poller must
		// count the whole mailbox, matching handler.go's unscoped fetch. Repo
		// scoping applies only to the interactive serve/MCP poller (DES-033).
		poller := email.NewPoller(handler.OnNewMail, resolver, logger.With("component", "beadle.email"), email.DefaultDialer{},
			email.WithRepoScope(func() string { return "" }), email.WithPollGate(canPoll))
		if err := poller.Start(); err != nil {
			return fmt.Errorf("start poller: %w", err)
		}
		defer poller.Stop()

		logger.Info("daemon started", "version", version)

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		defer signal.Stop(sigCh)
		sig := <-sigCh
		logger.Info("shutting down", "signal", sig.String())
		return nil
	},
}

func init() {
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Debug logging")
	rootCmd.AddCommand(runCmd)
}

func main() {
	err := rootCmd.Execute()
	appUsage.Shutdown()
	if logHandler != nil {
		appLogger.Info("Command completed", "success", err == nil)
		if closeErr := logHandler.Close(); closeErr != nil {
			fmt.Fprintln(os.Stderr, "close logging:", closeErr)
		}
	}
	if err != nil {
		os.Exit(1)
	}
}

// sweepStalePipelines marks every pipeline store.LoadRunning finds
// "running" as failed, recording that the daemon stopped while it was in
// flight. Per PipelineStore.LoadRunning's TRUST BOUNDARY contract, a
// pipeline read back from disk is for inspection only -- this is the only
// thing ever done with the loaded state: relabel it and save it back.
// Execution is never resumed from it.
func sweepStalePipelines(store *daemon.PipelineStore, logger *slog.Logger) {
	stale, err := store.LoadRunning()
	if err != nil {
		logger.Warn("load stale pipelines", "error", logging.Escape(err.Error()))
	}
	for _, p := range stale {
		logger.Warn("pipeline was running when daemon stopped",
			"pipeline", p.ID)
		p.Status = "failed"
		p.Error = "daemon stopped while pipeline was running"
		if saveErr := store.Save(p); saveErr != nil {
			logger.Error("mark stale pipeline failed", "pipeline", p.ID, "error", logging.Escape(saveErr.Error()))
		}
	}
}

// resolveDaemonOwnerKeyID resolves the daemon's signing-enforcement policy
// from configPath. Per the "zero agent authority" invariant
// (docs/ARCHITECTURE.md), nothing is authorized to run unless the operator
// has explicitly configured who may authorize it -- so both shapes of
// failure below disable command loading, and only their logging differs:
//
//   - "not configured" -- no daemon.json at all. This is the common,
//     expected case for a daemon whose operator has not yet set up signing
//     enforcement, not a misconfiguration, so it stays silent: no Error log.
//     Returns ("", false).
//   - "configured but unresolvable" -- daemon.json exists but its content
//     could not be turned into a usable fingerprint: unreadable file,
//     malformed JSON, both owner fields set, an unresolvable owner_handle,
//     or a malformed owner_gpg_key_id. This means the operator tried to
//     configure enforcement and it did not take effect, so it logs at
//     Error. Returns ("", false).
//
// Either failure disables command loading only, never the daemon process:
// mail polling and the MCP server (a separate binary) have no dependency on
// the commands map. errors.Is (not os.IsNotExist, which does not unwrap %w
// chains) is required here because LoadConfig wraps the underlying
// os.ReadFile error.
func resolveDaemonOwnerKeyID(configPath string, resolver *identity.Resolver, logger *slog.Logger) (ownerKeyID string, loadCommandsEnabled bool) {
	cfg, err := daemon.LoadConfig(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false
		}
		logger.Error("daemon config unreadable, command loading disabled", "error", logging.Escape(err.Error()))
		return "", false
	}
	ownerKeyID, err = cfg.ResolveOwnerKeyID(resolver)
	if err != nil {
		logger.Error("signature policy unavailable, command loading disabled", "error", logging.Escape(err.Error()))
		return "", false // explicit: falls back to disabled, never to "trust anyway"
	}
	return ownerKeyID, true
}

// loadDaemonCommands builds the daemon's command map from
// resolveDaemonOwnerKeyID's outcome. When loadCommandsEnabled is false --
// daemon.json is absent, or present but its owner config could not be
// resolved -- daemon.LoadCommands is never invoked at all, and commands is
// an empty map: falling through with ownerKeyID == "" would silently
// disable verification while still loading every command file, exactly the
// backdoor the "zero agent authority" invariant closes. resolveDaemonOwnerKeyID
// already logged whatever the disabled case warrants -- Error for a genuine
// misconfiguration, nothing for the ordinary absent-config case -- so this
// function logs nothing more here; it doesn't need to know why loading is
// disabled, only that it is. When enabled, a LoadCommands error (e.g. an
// unreadable commands directory) is logged and treated the same as an empty
// directory, matching the daemon's existing partial-fail-open posture.
func loadDaemonCommands(cmdDir, gpgBinary, ownerKeyID string, loadCommandsEnabled bool, logger *slog.Logger) map[string]*daemon.Command {
	if !loadCommandsEnabled {
		return make(map[string]*daemon.Command)
	}
	commands, err := daemon.LoadCommands(cmdDir, gpgBinary, ownerKeyID, logger)
	if err != nil {
		logger.Warn("load commands", "dir", logging.Escape(cmdDir), "error", logging.Escape(err.Error()))
		return make(map[string]*daemon.Command)
	}
	return commands
}

// newResolver creates an identity resolver using standard paths.
func newResolver() (*identity.Resolver, error) {
	ethosDir, err := paths.EthosDir()
	if err != nil {
		return nil, err
	}
	beadleDir, err := paths.DataDir()
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("resolve cwd: %w", err)
	}
	return identity.NewResolver(ethosDir, beadleDir, cwd), nil
}
