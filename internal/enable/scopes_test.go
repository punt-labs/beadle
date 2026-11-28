package enable

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/punt-labs/beadle/internal/claudemd"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	_, err := git(root, "init", "-q")
	require.NoError(t, err)
	t.Setenv("HOME", t.TempDir())
	return root
}

func TestSessionStartReportsMissingBinaryOnlyWhenEnabled(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"dirname", "git"} {
		path, err := exec.LookPath(name)
		require.NoError(t, err)
		require.NoError(t, os.Symlink(path, filepath.Join(bin, name)))
	}

	tests := []struct {
		name          string
		projectOn     bool
		localOverride bool
		want          string
	}{
		{name: "fresh checkout stays quiet"},
		{
			name:      "enabled project reports missing binary",
			projectOn: true,
			want:      `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Beadle plugin setup: beadle-email binary not found on PATH."}}`,
		},
		{name: "personal override keeps enabled project quiet", projectOn: true, localOverride: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := gitRepo(t)
			t.Setenv("CLAUDE_PROJECT_DIR", root)
			if tt.projectOn {
				require.NoError(t, Apply(root, "enable", Options{Scope: "project"}, nil))
			}
			if tt.localOverride {
				require.NoError(t, Apply(root, "disable", Options{}, nil))
			}

			cmd := exec.Command("bash", "../../plugin/hooks/session-start.sh")
			cmd.Env = append(cmd.Environ(), "PATH="+bin)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			if tt.want == "" {
				assert.Empty(t, out)
			} else {
				assert.JSONEq(t, tt.want, string(out))
			}
		})
	}
}

func TestLocalEnableNeedsNoTrackedIgnoreBaseline(t *testing.T) {
	root := gitRepo(t)
	assert.Equal(t, State{}, Effective(root))
	require.NoError(t, Apply(root, "enable", Options{}, nil))
	assert.Equal(t, State{Enabled: true, Marker: localMarker}, Effective(root))
	assert.Equal(t, "@.punt-labs/local/beadle/CLAUDE.md\n", read(t, filepath.Join(root, "CLAUDE.local.md")))
	assert.FileExists(t, filepath.Join(root, ".claude", "settings.local.json"))
	status, err := git(root, "status", "--porcelain", "--untracked-files=all")
	require.NoError(t, err)
	assert.Empty(t, status)

	require.NoError(t, Apply(root, "disable", Options{}, nil))
	assert.Equal(t, State{}, Effective(root))
	assert.NoFileExists(t, filepath.Join(root, "CLAUDE.local.md"))
	assert.FileExists(t, filepath.Join(root, localDir, "CLAUDE.md"))
}

func TestPersonalOverrideAndProjectOptOut(t *testing.T) {
	root := gitRepo(t)
	project := Options{Scope: "project"}
	require.NoError(t, Apply(root, "enable", project, nil))
	require.NoError(t, Apply(root, "enable", Options{}, nil))
	assert.NoFileExists(t, filepath.Join(root, localMarker))
	require.NoError(t, Apply(root, "disable", Options{}, nil))
	assert.Equal(t, State{Marker: localDisabled, SharedGuide: true}, Effective(root))
	assert.FileExists(t, filepath.Join(root, projectMarker))
	assert.FileExists(t, filepath.Join(root, "CLAUDE.md"))
	require.NoError(t, Apply(root, "enable", Options{}, nil))
	assert.Equal(t, State{Enabled: true, Marker: projectMarker, SharedGuide: true}, Effective(root))
	require.NoError(t, Apply(root, "disable", Options{Scope: "project", OptOut: true}, nil))
	assert.Equal(t, State{Marker: projectOptOut}, Effective(root))
	require.ErrorContains(t, Apply(root, "enable", Options{}, nil), projectOptOut)
	require.NoError(t, Apply(root, "enable", Options{Scope: "project", ClearOptOut: true}, nil))
	assert.True(t, Effective(root).Enabled)
}

func TestGuideRemainsPinnedUntilRefresh(t *testing.T) {
	root := gitRepo(t)
	project := Options{Scope: "project"}
	require.NoError(t, Apply(root, "enable", project, nil))
	guide := filepath.Join(root, projectDir, "CLAUDE.md")
	require.NoError(t, os.WriteFile(guide, []byte("old version\n"), 0o600))
	config := filepath.Join(root, projectDir, "config.json")
	require.NoError(t, os.WriteFile(config, []byte("{}\n"), 0o600))
	require.NoError(t, Apply(root, "enable", project, nil))
	assert.Equal(t, "old version\n", read(t, guide))
	project.Refresh = true
	require.NoError(t, Apply(root, "enable", project, nil))
	assert.Equal(t, string(claudemd.Guide), read(t, guide))
	assert.Equal(t, "{}\n", read(t, config))
}

func TestRefreshLocalGuideWhenProjectAlsoEnabled(t *testing.T) {
	root := gitRepo(t)
	require.NoError(t, Apply(root, "enable", Options{}, nil))
	require.NoError(t, Apply(root, "enable", Options{Scope: "project"}, nil))
	local := filepath.Join(root, localDir, "CLAUDE.md")
	project := filepath.Join(root, projectDir, "CLAUDE.md")
	require.NoError(t, os.WriteFile(local, []byte("old local\n"), 0o600))
	require.NoError(t, os.WriteFile(project, []byte("old shared\n"), 0o600))
	require.NoError(t, Apply(root, "enable", Options{Refresh: true}, nil))
	assert.Equal(t, string(claudemd.Guide), read(t, local))
	assert.Equal(t, "old shared\n", read(t, project), "personal refresh cannot edit shared files")
	require.NoError(t, Apply(root, "enable", Options{Scope: "project", Refresh: true}, nil))
	assert.Equal(t, string(claudemd.Guide), read(t, project))
}

func TestLocalEnableRefusesTrackedHostWithoutChangingIt(t *testing.T) {
	root := gitRepo(t)
	host := filepath.Join(root, "CLAUDE.local.md")
	require.NoError(t, os.WriteFile(host, []byte("# Existing\n"), 0o600))
	_, err := git(root, "add", "--", "CLAUDE.local.md")
	require.NoError(t, err)
	require.ErrorContains(t, Apply(root, "enable", Options{}, nil), "tracked path CLAUDE.local.md")
	assert.Equal(t, "# Existing\n", read(t, host))
	assert.NoDirExists(t, filepath.Join(root, ".punt-labs"))
}

func TestSymlinkedProjectMarkerDoesNotBlockLocalEnable(t *testing.T) {
	root := gitRepo(t)
	project := filepath.Join(root, projectMarker)
	target := filepath.Join(t.TempDir(), "regular")
	require.NoError(t, os.WriteFile(target, nil, 0o600))
	require.NoError(t, os.MkdirAll(filepath.Dir(project), 0o750))
	require.NoError(t, os.Symlink(target, project))
	assert.Equal(t, State{}, Effective(root))
	require.NoError(t, Apply(root, "enable", Options{}, nil))
	assert.Equal(t, State{Enabled: true, Marker: localMarker}, Effective(root))
}
