package permissions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func settingsFile(root string) string { return filepath.Join(root, ".claude", "settings.json") }

func writeSettings(t *testing.T, root, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".claude"), 0o750))
	require.NoError(t, os.WriteFile(settingsFile(root), []byte(content), 0o600))
}

func readSettings(t *testing.T, root string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(settingsFile(root))
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

func allowList(t *testing.T, root string) []any {
	t.Helper()
	return tierList(t, root, "allow")
}

func tierList(t *testing.T, root, tier string) []any {
	t.Helper()
	perms, ok := readSettings(t, root)["permissions"].(map[string]any)
	require.True(t, ok)
	list, ok := perms[tier].([]any)
	require.True(t, ok)
	return list
}

func asAny(rules ...string) []any {
	out := make([]any, len(rules))
	for i, r := range rules {
		out[i] = r
	}
	return out
}

func TestGrantCreatesSettingsWithEveryRule(t *testing.T) {
	root := t.TempDir()
	added, err := Grant(root)
	require.NoError(t, err)
	assert.Equal(t, Rules, added)
	assert.Equal(t, asAny(slices.Sorted(slices.Values(Allow))...), allowList(t, root))
	assert.Equal(t, asAny(slices.Sorted(slices.Values(Ask))...), tierList(t, root, "ask"))
}

func TestGrantKeepsOtherSettingsAndAddsOnlyMissing(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"env":{"A":"1"},"permissions":{"allow":["Read","`+Rules[0]+`"]}}`)
	added, err := Grant(root)
	require.NoError(t, err)
	assert.Equal(t, Rules[1:], added)
	assert.Equal(t, map[string]any{"A": "1"}, readSettings(t, root)["env"])
	assert.Equal(t, asAny(append([]string{"Read"}, slices.Sorted(slices.Values(Allow))...)...), allowList(t, root))
}

func TestGrantIsIdempotent(t *testing.T) {
	root := t.TempDir()
	_, err := Grant(root)
	require.NoError(t, err)
	added, err := Grant(root)
	require.NoError(t, err)
	assert.Empty(t, added)
}

func TestGrantNeverAddsDevRules(t *testing.T) {
	for _, rule := range Rules {
		assert.NotContains(t, rule, "beadle-dev")
	}
}

func TestEachSurfaceIsAllowedBroadly(t *testing.T) {
	assert.Equal(t, []string{"Bash(beadle-email:*)", "mcp__plugin_beadle_email__*", "Skill(beadle:*)"}, Allow)
	assert.NotContains(t, Rules, "mcp__beadle-email__*")
}

func TestUnsafeOperationsAsk(t *testing.T) {
	for _, rule := range Legacy {
		assert.NotContains(t, Ask, rule, "no -* catch-all: --version must not prompt")
		assert.Equal(t, "ask", tierOf(rule))
	}
	for _, verb := range []string{"install", "uninstall", "identity set", "contact add", "contact remove"} {
		assert.Contains(t, Ask, "Bash(beadle-email "+verb+":*)")
	}
	for _, tool := range []string{"switch_identity", "add_contact", "remove_contact"} {
		assert.Contains(t, Ask, "mcp__plugin_beadle_email__"+tool)
	}
	for _, rule := range Ask {
		assert.Equal(t, "ask", tierOf(rule))
	}
}

func TestGrantRefusesMalformedSettings(t *testing.T) {
	for _, content := range []string{`{not json`, `[]`, `{"permissions":[]}`, `{"permissions":{"allow":"x"}}`, `{"permissions":{"ask":"x"}}`, "{\"a\":\"\xff\"}"} {
		root := t.TempDir()
		writeSettings(t, root, content)
		_, err := Grant(root)
		require.ErrorIs(t, err, ErrRefused, content)
		data, readErr := os.ReadFile(settingsFile(root))
		require.NoError(t, readErr)
		assert.Equal(t, content, string(data))
	}
}

func TestGrantRefusesSymlinkedSettingsFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "elsewhere.json")
	require.NoError(t, os.WriteFile(target, []byte("{}"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".claude"), 0o750))
	require.NoError(t, os.Symlink(target, settingsFile(root)))
	_, err := Grant(root)
	require.ErrorIs(t, err, ErrRefused)
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "{}", string(data))
}

func TestGrantRefusesSymlinkedClaudeDir(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	repo := filepath.Join(base, "repo")
	require.NoError(t, os.MkdirAll(outside, 0o750))
	require.NoError(t, os.MkdirAll(repo, 0o750))
	require.NoError(t, os.Symlink(outside, filepath.Join(repo, ".claude")))
	_, err := Grant(repo)
	require.ErrorIs(t, err, ErrRefused)
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestGrantRefusesHomeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	_, err := Grant(home)
	require.ErrorIs(t, err, ErrRefused)
	_, statErr := os.Stat(filepath.Join(home, ".claude"))
	assert.True(t, os.IsNotExist(statErr))
}

func TestRevokeRemovesExactlyBeadleRules(t *testing.T) {
	root := t.TempDir()
	_, err := Grant(root)
	require.NoError(t, err)
	data, err := json.Marshal(map[string]any{"permissions": map[string]any{"allow": append(asAny("Read"), append(asAny(Allow...), "Bash(x)")...), "ask": asAny(Ask...)}})
	require.NoError(t, err)
	writeSettings(t, root, string(data))
	removed, _, err := Revoke(root)
	require.NoError(t, err)
	assert.Equal(t, Rules, removed)
	assert.Equal(t, asAny("Read", "Bash(x)"), allowList(t, root))
	assert.Empty(t, tierList(t, root, "ask"))
}

func TestRevokeNeverCreatesAnAbsentTier(t *testing.T) {
	root := t.TempDir()
	_, err := Grant(root)
	require.NoError(t, err)
	data, err := json.Marshal(map[string]any{"permissions": map[string]any{"allow": append(asAny("Read"), asAny(Allow...)...)}})
	require.NoError(t, err)
	writeSettings(t, root, string(data))
	_, _, err = Revoke(root)
	require.NoError(t, err)
	perms, ok := readSettings(t, root)["permissions"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, perms, "ask")
	assert.Equal(t, asAny("Read"), allowList(t, root))
}

func TestRevokeWithoutSettingsCreatesNothing(t *testing.T) {
	root := t.TempDir()
	removed, _, err := Revoke(root)
	require.NoError(t, err)
	assert.Empty(t, removed)
	_, statErr := os.Stat(filepath.Join(root, ".claude"))
	assert.True(t, os.IsNotExist(statErr))
}

func TestGrantSurvivesClaudeSwappedForSymlinkDuringLockWait(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	outside := filepath.Join(base, "outside")
	moved := filepath.Join(base, "moved")
	require.NoError(t, os.MkdirAll(outside, 0o750))
	writeSettings(t, repo, `{"env":{"A":"1"}}`)

	// Hold the lock so Grant passes its preflight and then blocks on the flock.
	c, err := os.OpenRoot(filepath.Join(repo, ".claude"))
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	release := make(chan struct{})
	held := make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- withLock(c, lockName, func() error { close(held); <-release; return nil })
	}()
	select {
	case err := <-lockDone:
		t.Fatalf("test could not hold the settings lock: %v", err)
	case <-held:
	}
	t.Cleanup(func() {
		close(release)
		assert.NoError(t, <-lockDone)
	})

	done := make(chan error, 1)
	go func() { _, err := Grant(repo); done <- err }()
	// Blocking on the flock is not observable; give Grant time to reach it. The
	// swap below is safe whether or not it has.
	select {
	case err := <-done:
		t.Fatalf("Grant returned while the lock was held: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	// Swap .claude for a symlink to a directory holding its own settings.
	require.NoError(t, os.WriteFile(filepath.Join(outside, "settings.json"), []byte(`{"victim":true}`), 0o600))
	require.NoError(t, os.Rename(filepath.Join(repo, ".claude"), moved))
	require.NoError(t, os.Symlink(outside, filepath.Join(repo, ".claude")))
	release <- struct{}{}
	require.NoError(t, <-done, "Grant holds the original directory and succeeds there")

	data, err := os.ReadFile(filepath.Join(outside, "settings.json"))
	require.NoError(t, err)
	assert.Equal(t, `{"victim":true}`, string(data), "the symlink target is never written")
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "nothing is created in the symlink target")

	data, err = os.ReadFile(filepath.Join(moved, "settings.json"))
	require.NoError(t, err)
	var got struct {
		Env         map[string]string `json:"env"`
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, map[string]string{"A": "1"}, got.Env, "pre-existing content is kept")
	assert.Equal(t, slices.Sorted(slices.Values(Allow)), got.Permissions.Allow, "the rules landed in the moved original")
}

func TestGrantRefusesSymlinkedLockFile(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	outsideLock := filepath.Join(base, "outside.lock")
	writeSettings(t, repo, `{}`)
	require.NoError(t, os.Symlink(outsideLock, filepath.Join(repo, ".claude", lockName)))

	_, err := Grant(repo)
	require.Error(t, err)
	_, statErr := os.Stat(outsideLock)
	assert.True(t, os.IsNotExist(statErr), "O_CREATE must not follow the lock symlink out of the repo")
	data, err := os.ReadFile(settingsFile(repo))
	require.NoError(t, err)
	assert.Equal(t, `{}`, string(data))
}

func TestEditsPreserveUnrelatedBytes(t *testing.T) {
	const big = "9007199254740993"
	content := "{\n  \"zeta\": " + big + ",\n  \"alpha\": 1.0e2,\n  \"permissions\": {\"deny\": [\"Bash(rm:*)\"], \"allow\": [\"Bash(make && test)\", \"<&>\"]},\n  \"a\": \"x\\u0026y\"\n}\n"
	root := t.TempDir()
	writeSettings(t, root, content)

	_, err := Grant(root)
	require.NoError(t, err)
	data, err := os.ReadFile(settingsFile(root))
	require.NoError(t, err)
	got := string(data)
	assert.Contains(t, got, big, "large integer survives byte-for-byte")
	assert.Contains(t, got, "1.0e2")
	assert.Contains(t, got, `"Bash(make && test)"`, "HTML characters are not re-escaped")
	assert.Contains(t, got, `"<&>"`)
	assert.Contains(t, got, `x\u0026y`, "an unrelated string's escaping is kept as written")
	assert.Less(t, strings.Index(got, `"zeta"`), strings.Index(got, `"alpha"`), "key order kept")
	assert.Less(t, strings.Index(got, `"alpha"`), strings.Index(got, `"permissions"`))
	assert.Less(t, strings.Index(got, `"deny"`), strings.Index(got, `"allow"`))

	_, _, err = Revoke(root)
	require.NoError(t, err)
	data, err = os.ReadFile(settingsFile(root))
	require.NoError(t, err)
	got = string(data)
	assert.Contains(t, got, big)
	assert.Contains(t, got, `"Bash(make && test)"`)
	assert.NotContains(t, got, Rules[0])
}

func TestRevokeKeepsRulesPresentBeforeGrant(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"allow":["Skill(beadle:mail)"]}}`)
	added, err := Grant(root)
	require.NoError(t, err)
	assert.NotContains(t, added, "Skill(beadle:mail)")

	removed, _, err := Revoke(root)
	require.NoError(t, err)
	assert.NotContains(t, removed, "Skill(beadle:mail)")
	assert.Equal(t, asAny("Skill(beadle:mail)"), allowList(t, root), "the pre-existing rule survives disable")
	_, statErr := os.Stat(filepath.Join(root, ".claude", grantedName))
	assert.True(t, os.IsNotExist(statErr), "record removed once nothing remains granted")
}

func TestRevokeWithoutRecordRemovesOwnedRules(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"allow":["Skill(beadle:*)"]}}`)
	removed, unrecorded, err := Revoke(root)
	require.NoError(t, err)
	assert.Equal(t, []string{"Skill(beadle:*)"}, removed)
	assert.Empty(t, unrecorded)
	assert.Empty(t, allowList(t, root))
}

func TestRevokeWithRecordStaysQuietAboutOtherRules(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"allow":["Read","Skill(beadle:mail)"]}}`)
	_, err := Grant(root)
	require.NoError(t, err)
	_, unrecorded, err := Revoke(root)
	require.NoError(t, err)
	assert.Empty(t, unrecorded)
}

func TestGrantRefusesWhenHomeUnknown(t *testing.T) {
	t.Setenv("HOME", "")
	_, err := Grant(t.TempDir())
	require.ErrorIs(t, err, ErrRefused)
}

func TestRefusalToRevokeTellsOperatorToEditByHand(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{not json`)
	_, _, err := Revoke(root)
	require.ErrorIs(t, err, ErrRefused)
	assert.Contains(t, err.Error(), "by hand")
}

func TestRemoveRollsBackOnlyTheGivenRules(t *testing.T) {
	root := t.TempDir()
	added, err := Grant(root)
	require.NoError(t, err)
	removed, err := Remove(root, added[:2])
	require.NoError(t, err)
	assert.Equal(t, added[:2], removed)
	assert.Equal(t, asAny(Allow[2:]...), allowList(t, root))
	again, _, err := Revoke(root)
	require.NoError(t, err)
	assert.ElementsMatch(t, added[2:], again, "the rest stayed in settings")
}

func TestPreflightWritesNothing(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, Preflight(root))
	_, statErr := os.Stat(filepath.Join(root, ".claude"))
	assert.True(t, os.IsNotExist(statErr))

	bad := t.TempDir()
	writeSettings(t, bad, `{not json`)
	require.ErrorIs(t, Preflight(bad), ErrRefused)
}

func TestFreshCloneRevokeDoesNotNeedARecord(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"allow":["Skill(beadle:mail)","Read"]}}`)
	added, err := Grant(root)
	require.NoError(t, err)

	assert.NoFileExists(t, filepath.Join(root, ".claude", grantedName))

	// A collaborator's clone carries only the committed settings.
	clone := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(clone, ".claude"), 0o750))
	for _, name := range []string{settingsName} {
		data, readErr := os.ReadFile(filepath.Join(root, ".claude", name))
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(clone, ".claude", name), data, 0o600))
	}
	removed, _, err := Revoke(clone)
	require.NoError(t, err)
	assert.ElementsMatch(t, added, removed, "exactly the granted set, no more and no fewer")
	assert.Equal(t, asAny("Skill(beadle:mail)", "Read"), allowList(t, clone))
}

func TestRevokeRemovesRecordedRuleRetiredFromRules(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"allow":["Read","Bash(beadle-email:*)"]}}`)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".claude", grantedName), []byte(`["Bash(beadle-email:*)"]`), 0o600))
	removed, _, err := Revoke(root)
	require.NoError(t, err)
	assert.Equal(t, []string{"Bash(beadle-email:*)"}, removed)
	assert.Equal(t, asAny("Read"), allowList(t, root))
}

func TestGrantKeepsRecordUntilRevokeRemovesRetiredRules(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"allow":["Skill(inbox)","mcp__beadle-email__*","Skill(mail)"],"ask":["mcp__beadle-email__send_email","Read"]}}`)
	record := filepath.Join(root, ".claude", grantedName)
	require.NoError(t, os.WriteFile(record, []byte(`["Skill(inbox)","mcp__beadle-email__*","mcp__beadle-email__send_email"]`), 0o600))
	_, err := Grant(root)
	require.NoError(t, err)
	assert.FileExists(t, record)
	removed, _, err := Revoke(root)
	require.NoError(t, err)
	assert.Subset(t, removed, []string{"Skill(inbox)", "mcp__beadle-email__*", "mcp__beadle-email__send_email"})
	assert.Equal(t, asAny("Skill(mail)"), allowList(t, root))
	assert.Equal(t, asAny("Read"), tierList(t, root, "ask"))
	assert.NoFileExists(t, record)
}

func TestGrantStripsLegacyFlagRules(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"ask":["Bash(ls:*)","Bash(beadle-email -*)","Bash(beadle-email contact -*)"]}}`)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".claude", grantedName), []byte(`["Bash(beadle-email -*)","Bash(beadle-email contact -*)"]`), 0o600))
	_, err := Grant(root)
	require.NoError(t, err)
	ask := tierList(t, root, "ask")
	assert.Contains(t, ask, "Bash(ls:*)")
	for _, rule := range Legacy {
		assert.NotContains(t, ask, rule)
	}
}

func TestGrantKeepsAnUnrecordedLegacyRule(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"ask":["Bash(beadle-email -*)"]}}`)
	_, err := Grant(root)
	require.NoError(t, err)
	assert.Contains(t, tierList(t, root, "ask"), "Bash(beadle-email -*)")
}

func TestRevokeRemovesRecordedLegacyAskRule(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"ask":["Bash(ls:*)","Bash(beadle-email identity -*)"]}}`)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".claude", grantedName), []byte(`["Bash(beadle-email identity -*)"]`), 0o600))
	removed, _, err := Revoke(root)
	require.NoError(t, err)
	assert.Equal(t, []string{"Bash(beadle-email identity -*)"}, removed)
	assert.Equal(t, asAny("Bash(ls:*)"), tierList(t, root, "ask"))
}

func TestRevokeWithoutRecordKeepsALegacyRule(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, root, `{"permissions":{"ask":["Bash(beadle-email contact -*)"]}}`)
	removed, unrecorded, err := Revoke(root)
	require.NoError(t, err)
	assert.Empty(t, removed)
	assert.Empty(t, unrecorded)
	assert.Contains(t, tierList(t, root, "ask"), "Bash(beadle-email contact -*)")
}
