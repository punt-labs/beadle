package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/punt-labs/beadle/internal/enable"
)

// importLine is the canonical @-import the repo CLAUDE.md carries when beadle
// is enabled. It aliases the shared source of truth so the CLI, the MCP tool,
// and every tool the standard governs write byte-identical lines.
const importLine = enable.ImportLine

var enableOptions, disableOptions enable.Options

func init() {
	enableCmd.Flags().StringVar(&enableOptions.Scope, "scope", "local", "Scope: local or project")
	enableCmd.Flags().BoolVar(&enableOptions.Refresh, "refresh", false, "Refresh the deposited guide")
	enableCmd.Flags().BoolVar(&enableOptions.ClearOptOut, "clear-opt-out", false, "Lift the project opt-out")
	disableCmd.Flags().StringVar(&disableOptions.Scope, "scope", "local", "Scope: local or project")
	disableCmd.Flags().BoolVar(&disableOptions.OptOut, "opt-out", false, "Record a project-wide opt-out")
}

// progressf writes an enable/disable progress line to stderr unless --quiet is
// set. It carries only progress, never errors: errors are returned to the
// caller and surface regardless of --quiet.
func progressf(format string, a ...any) {
	if g.Quiet {
		return
	}
	fmt.Fprintf(os.Stderr, format, a...)
}

// enableRepo and disableRepo adapt the shared internal/enable operations to the
// CLI: they bind the --quiet-aware progress writer, and the CLI tests drive
// them. The MCP enable tool calls the same internal/enable code with a nil
// progress sink, so both surfaces write the identical marker (§2.14).
func enableRepo(root string) error          { return enable.Enable(root, progressf) }
func disableRepo(root string, p bool) error { return enable.Disable(root, p, progressf) }

var enableCmd = &cobra.Command{
	Use:   "enable",
	Short: "Enable beadle in this checkout (or for the project)",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		root, err := enable.RepoRoot()
		if err != nil {
			return err
		}
		return enable.Apply(root, "enable", enableOptions, progressf)
	},
}

var disableCmd = &cobra.Command{
	Use:   "disable",
	Short: "Disable beadle without deleting guidance or data",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		root, err := enable.RepoRoot()
		if err != nil {
			return err
		}
		return enable.Apply(root, "disable", disableOptions, progressf)
	},
}
