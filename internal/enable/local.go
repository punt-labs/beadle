package enable

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var personalIgnores = []string{
	".punt-labs/**/*.local.*",
	".punt-labs/local/",
	"CLAUDE.local.md",
	".claude/settings.local.json",
	".*.punt-import.lock",
}

func git(root string, args ...string) (string, error) {
	cmd := exec.Command("git")
	cmd.Args = append(cmd.Args, args...)
	cmd.Dir = root
	out, err := cmd.Output()
	return string(out), err
}

func ignored(root, target string) (bool, error) {
	_, err := git(root, "check-ignore", "-q", "--", target)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func checkPersonal(root string, targets []string) error {
	var missing []string
	for _, target := range targets {
		for _, dir := range []string{".punt-labs", ".punt-labs/local", localDir, ".claude", target} {
			info, err := os.Lstat(filepath.Join(root, dir))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("personal enablement cannot write symlink %s", dir)
			}
		}
		tracked, err := git(root, "ls-files", "--", target)
		if err != nil {
			return fmt.Errorf("checking whether %s is tracked: %w", target, err)
		}
		if tracked != "" {
			return fmt.Errorf("personal enablement cannot change tracked path %s", target)
		}
		ok, err := ignored(root, target)
		if err != nil {
			return fmt.Errorf("checking ignores for %s: %w", target, err)
		}
		if !ok {
			missing = append(missing, target)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if err := addPersonalIgnores(root); err != nil {
		return err
	}
	for _, target := range missing {
		ok, err := ignored(root, target)
		if err != nil {
			return fmt.Errorf("checking ignores for %s: %w", target, err)
		}
		if !ok {
			return fmt.Errorf("personal enablement requires an ignore rule for %s", target)
		}
	}
	return nil
}

func addPersonalIgnores(root string) (resultErr error) {
	out, err := git(root, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return fmt.Errorf("locating local Git excludes: %w", err)
	}
	dir, name := filepath.Split(strings.TrimRight(out, "\r\n"))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	info, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, info.Close()) }()
	data, err := info.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var rules strings.Builder
	for _, rule := range personalIgnores {
		if !strings.Contains("\n"+strings.ReplaceAll(string(data), "\r\n", "\n")+"\n", "\n"+rule+"\n") {
			rules.WriteString(rule + "\n")
		}
	}
	if rules.Len() == 0 {
		return nil
	}
	sep := ""
	if len(data) > 0 && data[len(data)-1] != '\n' {
		sep = "\n"
	}
	f, err := info.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(sep + rules.String())
	return errors.Join(err, f.Close())
}
