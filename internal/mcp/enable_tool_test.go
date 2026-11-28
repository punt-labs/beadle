package mcp

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/punt-labs/beadle/internal/email"
	"github.com/punt-labs/beadle/internal/testenv"
)

func enableReq(action string) mcplib.CallToolRequest {
	return mcplib.CallToolRequest{
		Params: mcplib.CallToolParams{
			Name:      "enable",
			Arguments: map[string]any{"action": action, "scope": "project"},
		},
	}
}

func hostExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	require.True(t, os.IsNotExist(err), "unexpected stat error: %v", err)
	return false
}

// TestEnableToolDualSurface drives the MCP enable tool through both verbs and
// asserts the same marker + import the CLI writes appear then disappear — the
// §2.14 requirement that both surfaces are one door to one source of truth.
func TestEnableToolDualSurface(t *testing.T) {
	root := t.TempDir()
	h := &handler{repoRoot: func() (string, error) { return root, nil }}
	marker := filepath.Join(root, ".punt-labs", "beadle", "enabled")
	host := filepath.Join(root, "CLAUDE.md")

	res, err := h.enable(context.Background(), enableReq("enable"))
	require.NoError(t, err)
	require.False(t, res.IsError, "enable must not error")
	assert.True(t, hostExists(t, marker), "enable writes the marker")
	data, readErr := os.ReadFile(host)
	require.NoError(t, readErr)
	assert.Equal(t, "@.punt-labs/beadle/CLAUDE.md\n", string(data), "enable adds the import")

	res, err = h.enable(context.Background(), enableReq("disable"))
	require.NoError(t, err)
	require.False(t, res.IsError, "disable must not error")
	assert.False(t, hostExists(t, marker), "disable removes the marker")
	assert.False(t, hostExists(t, host), "disable prunes the import, emptying the created file")
}

func TestEnableToolRejectsBadAction(t *testing.T) {
	root := t.TempDir()
	h := &handler{repoRoot: func() (string, error) { return root, nil }}

	tests := []string{"", "enabled", "on", "true"}
	for _, action := range tests {
		t.Run("action="+action, func(t *testing.T) {
			res, err := h.enable(context.Background(), enableReq(action))
			require.NoError(t, err)
			assert.True(t, res.IsError, "a non-enum action is rejected")
			assert.False(t, hostExists(t, filepath.Join(root, ".punt-labs", "beadle", "enabled")),
				"a rejected action writes nothing")
		})
	}
}

func TestEnableToolReportsSavedInboxIntervalWithoutRunningPoller(t *testing.T) {
	env := testenv.New(t, "agent@example.com")
	config := filepath.Join(env.IdentityDir(), "email.json")
	require.NoError(t, os.WriteFile(config, []byte(`{"imap_user":"agent@example.com","poll_interval":"3m"}`), 0o600))
	h := &handler{
		resolver: env.Resolver,
		repoRoot: func() (string, error) { return env.RepoDir, nil },
		poller:   email.NewPoller(nil, env.Resolver, slog.Default(), nil),
	}
	res, err := h.enable(t.Context(), enableReq("enable"))
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Len(t, res.Content, 1)
	assert.Contains(t, res.Content[0].(mcplib.TextContent).Text, "Saved inbox polling interval: 3m")
	assert.Empty(t, h.poller.Status().Interval, "the result must not depend on live poller state")

	res, err = h.enable(t.Context(), enableReq("disable"))
	require.NoError(t, err)
	require.False(t, res.IsError)
	assert.NotContains(t, res.Content[0].(mcplib.TextContent).Text, "Saved inbox polling interval:")
}

func TestEnableToolReportsRepoRootError(t *testing.T) {
	h := &handler{repoRoot: func() (string, error) { return "", assert.AnError }}
	res, err := h.enable(context.Background(), enableReq("enable"))
	require.NoError(t, err)
	assert.True(t, res.IsError, "an unresolved repo root surfaces as a tool error, not a panic")
}

func TestEnableToolNilRepoRootDoesNotPanic(t *testing.T) {
	// A handler built outside RegisterTools has a nil repoRoot. The guard turns
	// that into a tool error, not a nil-func panic.
	h := &handler{}
	res, err := h.enable(context.Background(), enableReq("enable"))
	require.NoError(t, err)
	assert.True(t, res.IsError, "a nil repo-root resolver is reported, not dereferenced")
}

func TestGateToolsReadsCurrentMarker(t *testing.T) {
	root := t.TempDir()
	var dispatched int
	gate := GateTools(root)(func(_ context.Context, _ mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
		dispatched++
		return mcplib.NewToolResultText("ok"), nil
	})
	ctx := context.Background()
	req := mcplib.CallToolRequest{Params: mcplib.CallToolParams{Name: "list_messages"}}
	res, err := gate(ctx, req)
	require.NoError(t, err)
	assert.True(t, res.IsError)
	assert.Zero(t, dispatched)

	stop := mcplib.CallToolRequest{Params: mcplib.CallToolParams{
		Name: "set_poll_interval", Arguments: map[string]any{"interval": "n"},
	}}
	res, err = gate(ctx, stop)
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Contains(t, res.Content[0].(mcplib.TextContent).Text, "saved interval was not changed")
	assert.Zero(t, dispatched, "the shared-config handler must not run while off")
	start := mcplib.CallToolRequest{Params: mcplib.CallToolParams{
		Name: "set_poll_interval", Arguments: map[string]any{"interval": "3m"},
	}}
	res, err = gate(ctx, start)
	require.NoError(t, err)
	assert.True(t, res.IsError)

	for _, name := range []string{"enable", "status"} {
		res, err := gate(ctx, mcplib.CallToolRequest{Params: mcplib.CallToolParams{Name: name}})
		require.NoError(t, err)
		assert.False(t, res.IsError)
	}
	dir := filepath.Join(root, ".punt-labs", "beadle")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "enabled"), nil, 0o600))
	res, err = gate(ctx, req)
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, 3, dispatched)
	res, err = gate(ctx, stop)
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, 4, dispatched, "stopping in an enabled checkout still updates the interval")

	headless := GateTools("")(func(_ context.Context, _ mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
		return mcplib.NewToolResultText("ok"), nil
	})
	res, err = headless(ctx, req)
	require.NoError(t, err)
	assert.False(t, res.IsError)
}
