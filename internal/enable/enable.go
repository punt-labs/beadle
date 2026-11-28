// Package enable turns beadle's CLAUDE.md guidance composition on and off in a
// repo. It is the single implementation both surfaces call — the beadle-email
// CLI (enable/disable) and the MCP enable tool — so a marker written by one is
// byte-identical to a marker written by the other (§2.14). Project changes are
// working-tree changes the user commits through a PR.
package enable

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/punt-labs/beadle/internal/claudemd"
	"github.com/punt-labs/beadle/internal/permissions"
)

// ImportLine is the canonical @-import a repo CLAUDE.md carries when beadle is
// enabled. It must be byte-identical across every tool the standard governs.
const ImportLine = "@.punt-labs/beadle/CLAUDE.md"

// Options select the checkout scope and an explicit enablement change.
type Options struct {
	Scope       string
	Refresh     bool
	OptOut      bool
	ClearOptOut bool
}

type scopePaths struct {
	dir, host, importLine string
	local                 bool
}

func scopeFor(scope string) (scopePaths, error) {
	switch scope {
	case "", "local":
		return scopePaths{localDir, "CLAUDE.local.md", "@.punt-labs/local/beadle/CLAUDE.md", true}, nil
	case "project":
		return scopePaths{projectDir, "CLAUDE.md", ImportLine, false}, nil
	default:
		return scopePaths{}, fmt.Errorf("invalid scope %q: expected local or project", scope)
	}
}

// Apply changes one checkout's enablement through any client surface.
func Apply(root, action string, options Options, progress Progressf) error {
	scope, err := scopeFor(options.Scope)
	if err != nil {
		return err
	}
	if action != "enable" && action != "disable" {
		return fmt.Errorf("invalid action %q: expected enable or disable", action)
	}
	if options.OptOut && (scope.local || action != "disable") ||
		options.ClearOptOut && (scope.local || action != "enable") ||
		options.Refresh && action != "enable" {
		return errors.New("invalid flags for this action and scope")
	}
	root, err = canonicalRoot(root)
	if err != nil {
		return err
	}
	enableScope := func() bool {
		return !scope.local || !regular(root, projectMarker) || options.Refresh && regular(root, localMarker)
	}
	return claudemd.WithPreflightLock(root, func() error {
		if action == "enable" && regular(root, projectOptOut) && !options.ClearOptOut {
			return fmt.Errorf("beadle is opted out by %s; use enable --scope project --clear-opt-out to lift it", projectOptOut)
		}
		if scope.local {
			targets := []string{localDisabled, localDir + "/.gitignore", localDir + "/enable-disable.lock"}
			if action != "enable" || enableScope() {
				targets = append(targets, localMarker, localDir+"/CLAUDE.md", localDir+"/.vendored-manifest",
					scope.host, "."+scope.host+".punt-import.lock", ".claude/settings.local.json",
					".claude/.settings.local.json.punt-import.lock")
			}
			if err := checkPersonal(root, targets); err != nil {
				return err
			}
		}
		if !scope.local {
			for _, dir := range []string{".punt-labs", projectDir} {
				path := filepath.Join(root, dir)
				if info, err := os.Lstat(path); err == nil && !info.IsDir() {
					return fmt.Errorf("%s is not a directory", path)
				} else if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
		return nil
	}, func() error {
		if action == "disable" {
			return disableLocked(root, scope, options.OptOut, progress)
		}
		if enableScope() {
			if err := enableLocked(root, scope, options.Refresh, progress); err != nil {
				return err
			}
		}
		if scope.local {
			if err := removeFile(filepath.Join(root, localDisabled)); err != nil {
				return err
			}
		}
		if options.ClearOptOut {
			if err := removeFile(filepath.Join(root, projectOptOut)); err != nil {
				return err
			}
		}
		if err := CleanupLegacyImport(); err != nil {
			progress.printf("warning: removing legacy user import: %v\n", err)
		}
		return nil
	})
}

// CleanupLegacyImport removes the obsolete global guide import, if present.
func CleanupLegacyImport() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".claude", "CLAUDE.md")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	_, err = claudemd.Prune(path, "@~/.punt-labs/beadle/CLAUDE.md")
	return err
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", path, err)
	}
	return nil
}

// Progressf reports a progress line. A nil Progressf discards progress; the CLI
// passes a stderr writer that honors --quiet and the MCP tool passes a collector.
type Progressf func(format string, a ...any)

func (p Progressf) printf(format string, a ...any) {
	if p != nil {
		p(format, a...)
	}
}

// RepoRoot returns the top-level directory of the git repository containing the
// working directory. enable and disable write inside that root, so they refuse
// to run outside a repo rather than depositing files in an arbitrary directory.
// It never falls back to the working directory; it only reports which failure
// occurred — git ran and refused (not a repo) versus git could not run at all.
func RepoRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("not in a git repository (run from inside a repo): %s",
				strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("running git rev-parse (is git installed and on PATH?): %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Enable deposits the beadle user guide into <root>/.punt-labs/beadle/, writes
// the enabled marker, registers the import in <root>/CLAUDE.md, and allows
// beadle's MCP tools and commands in <root>/.claude/settings.json. It is
// idempotent, leaving existing vendored files pinned. The operation holds an
// exclusive per-repo lock so a concurrent enable and disable cannot interleave
// into the §2.11-incorrect "marker without import" state; the nested CLAUDE.md
// lock inside Register is always acquired after this one, never the reverse.
func Enable(root string, progress Progressf) error {
	return Apply(root, "enable", Options{Scope: "project"}, progress)
}

func enableLocked(root string, scope scopePaths, refresh bool, progress Progressf) error {
	dir := filepath.Join(root, scope.dir)
	// Refuse malformed or symlinked settings before touching tracked files.
	// The rules themselves are granted only after the import registers, below.
	if err := permissions.Preflight(root, scope.local); err != nil {
		return fmt.Errorf("checking %s: %w", permissions.SettingsName(scope.local), err)
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	guidePath := filepath.Join(dir, "CLAUDE.md")
	if err := depositGuide(dir, guidePath, refresh, progress); err != nil {
		return err
	}
	progress.printf("deposited %s\n", guidePath)

	// Register the import BEFORE the marker. The marker is the enabled-iff-import
	// signal (§2.7/§2.11), so it must be the last write: if Register fails, enable
	// errors out with no marker, never leaving the repo looking enabled while the
	// import never landed.
	hostPath := filepath.Join(root, scope.host)
	wrote, err := claudemd.Register(hostPath, scope.importLine)
	if err != nil {
		return fmt.Errorf("registering import in %s: %w", hostPath, err)
	}
	if wrote {
		progress.printf("added %s to %s\n", scope.importLine, hostPath)
	} else {
		progress.printf("%s already imports beadle\n", hostPath)
	}

	// Enable is the consent for the allow rules. They land after the import and
	// before the marker; a failure past this point rolls back exactly the rules
	// this run added, so a half-enabled repo never keeps grants.
	added, err := permissions.Grant(root, scope.local)
	if err != nil {
		return fmt.Errorf("granting permissions in .claude/settings.json: %w", err)
	}
	if len(added) > 0 {
		progress.printf("permission rules added to .claude/%s: %s\n", permissions.SettingsName(scope.local), strings.Join(added, ", "))
	}

	markerPath := filepath.Join(dir, "enabled")
	if err := writePinned(markerPath, nil, false); err != nil {
		if _, rbErr := permissions.Remove(root, added, scope.local); rbErr != nil {
			return errors.Join(fmt.Errorf("writing %s: %w", markerPath, err),
				fmt.Errorf("rolling back permissions: %w", rbErr))
		}
		return fmt.Errorf("writing %s: %w", markerPath, err)
	}

	progress.printf("beadle enabled\n")
	return nil
}

// Disable removes the import from <root>/CLAUDE.md, beadle's allow rules from
// <root>/.claude/settings.json, and deletes the enabled marker, leaving the
// rest of .punt-labs/beadle/ dormant.
//
// The order mirrors Enable in reverse. Enable adds the import then the marker,
// so "marker present ⟹ import present" (§2.11); Disable must therefore clear the
// marker BEFORE removing the import. A partial failure then leaves at worst an
// orphan import with no marker (audit-flaggable), never a marker whose import is
// already gone — the state that would make a repo look enabled while it is not.
//
// It holds the same exclusive per-repo lock as Enable, so the two are mutually
// exclusive and a concurrent pair reaches one consistent end state.
func Disable(root string, purge bool, progress Progressf) error {
	if purge {
		return errors.New("disable never purges data")
	}
	return Apply(root, "disable", Options{Scope: "project"}, progress)
}

func disableLocked(root string, scope scopePaths, optOut bool, progress Progressf) error {
	dir := filepath.Join(root, scope.dir)

	// Revoke first, before the marker is cleared or the import pruned: a later
	// failure then never leaves a repo that looks disabled while its allow rules
	// remain, and a refusal fails disable with the repo still enabled.
	revoked, _, err := permissions.Revoke(root, scope.local)
	if err != nil {
		return fmt.Errorf("removing permissions from .claude/%s: %w", permissions.SettingsName(scope.local), err)
	}
	if len(revoked) > 0 {
		progress.printf("removed from .claude/%s: %s\n", permissions.SettingsName(scope.local), strings.Join(revoked, ", "))
	}

	// Clear the enabled signal before pruning the import.
	if err := removeFile(filepath.Join(dir, "enabled")); err != nil {
		return err
	}
	if optOut {
		if err := setMarker(root, projectOptOut); err != nil {
			return err
		}
	} else if scope.local {
		if regular(root, projectMarker) {
			if err := setMarker(root, localDisabled); err != nil {
				return err
			}
		} else if err := removeFile(filepath.Join(root, localDisabled)); err != nil {
			return err
		}
	}

	// Prune the import and, if that empties the file, remove it — both under one
	// hold of Lock B inside claudemd. The emptiness check and the removal share
	// the flock, so a concurrent registrar cannot refill the file between the
	// prune and a separate delete.
	hostPath := filepath.Join(root, scope.host)
	pruned, removed, err := claudemd.PruneAndDiscardEmpty(hostPath, scope.importLine)
	if err != nil {
		return fmt.Errorf("removing import from %s: %w", hostPath, err)
	}
	if pruned {
		progress.printf("removed %s from %s\n", scope.importLine, hostPath)
	}
	if removed {
		progress.printf("removed empty %s\n", hostPath)
	}

	progress.printf("beadle disabled\n")
	return nil
}

func setMarker(root, marker string) error {
	path := filepath.Join(root, marker)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return writePinned(path, nil, false)
}

func depositGuide(dir, path string, refresh bool, progress Progressf) error {
	const inventory = "CLAUDE.md\n"
	manifest := filepath.Join(dir, ".vendored-manifest")
	data, err := readToolFile(manifest)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !refresh && errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(path); statErr == nil {
			return writePinned(path, claudemd.Guide, false)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
	}
	if refresh && err == nil && string(data) != inventory {
		return fmt.Errorf("cannot refresh %s: ownership not recorded in %s", path, manifest)
	}
	if refresh && errors.Is(err, os.ErrNotExist) {
		if old, readErr := readToolFile(path); readErr == nil && !bytes.Equal(old, claudemd.Guide) {
			progress.printf("warning: replacing existing guide %s while creating its inventory\n", path)
		}
	}
	if err := writePinned(path, claudemd.Guide, refresh); err != nil {
		return err
	}
	return writePinned(manifest, []byte(inventory), false)
}

func writePinned(path string, data []byte, refresh bool) error {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		if !refresh {
			return nil
		}
		old, err := readToolFile(path)
		if err != nil || bytes.Equal(old, data) {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return claudemd.ReplaceFile(path, string(data))
}

func readToolFile(path string) (_ []byte, resultErr error) {
	dir, name := filepath.Split(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
	return root.ReadFile(name)
}

// canonicalRoot resolves the repo root through EvalSymlinks so different
// spellings of the same repo (a symlinked parent) key the per-repo lock
// identically and the guide, marker, and CLAUDE.md paths are all built from one
// canonical root.
func canonicalRoot(root string) (string, error) {
	canon, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolving repo root %q: %w", root, err)
	}
	if err := permissions.ValidateRepoRoot(canon); err != nil {
		return "", err
	}
	return canon, nil
}
