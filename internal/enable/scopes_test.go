package enable

import (
	"os"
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
