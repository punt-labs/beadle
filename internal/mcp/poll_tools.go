package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/punt-labs/beadle/internal/email"
	"github.com/punt-labs/beadle/internal/paths"
)

// ServerInstructions primes the connecting agent on the inbox/poll protocol.
// This mailbox is the agent's own: a change in the unread count fires
// tools/list_changed and an approximate, bucketed count rides on
// get_poll_status's description. The MCP spec bounds the instructions length,
// so keep this short.
const ServerInstructions = "This mailbox is your own agent inbox. " +
	"When the unread count changes the server fires a tools/list_changed notification, " +
	"and get_poll_status's description shows an approximate count, bucketed " +
	"(exact 1-9, then 10+/50+/100+); it clears once the inbox is read down. " +
	"Process new mail with the /inbox command, or with list_messages then read_message, " +
	"replying with reply_message where a response is warranted. " +
	"Set a recurring check with set_poll_interval (e.g. 5m)."

func setPollIntervalTool() mcplib.Tool {
	intervals := email.PollIntervalList()
	return mcplib.NewTool("set_poll_interval",
		mcplib.WithDescription(
			"Set the background inbox polling interval. "+
				"The server checks INBOX periodically and sends a notification when new mail arrives. "+
				"Valid intervals: "+intervals+". Use 'n' to disable.",
		),
		mcplib.WithString("interval",
			mcplib.Required(),
			mcplib.Description("Polling interval: "+intervals+", or n (disable)"),
		),
	)
}

// getPollStatusTool builds the get_poll_status tool. The marker suffix carries
// the repo's unread count so a tools/list_changed notification is meaningful;
// it is empty when there is no unread mail.
func getPollStatusTool(marker string) mcplib.Tool {
	return mcplib.NewTool("get_poll_status",
		mcplib.WithDescription("Show background inbox poller state: interval, active, last check time, unread count."+marker),
		mcplib.WithBoolean("saved_interval", mcplib.Description("Read the current interval from the shared identity config instead of the session poller.")),
	)
}

// unreadBucket renders an unread count into the marker appended to
// get_poll_status's description. Bucketing bounds prompt-cache churn: only a
// change of bucket re-registers the tool, so a steady count causes none. Counts
// 1-9 render the exact number — at that scale each new message is worth a
// distinct signal — and coarsen to thresholds above. The empty string means no
// unread mail and no marker.
func unreadBucket(n uint32) string {
	switch {
	case n == 0:
		return ""
	case n < 10:
		return fmt.Sprintf(" (%d unread)", n)
	case n < 50:
		return " (10+ unread)"
	case n < 100:
		return " (50+ unread)"
	default:
		return " (100+ unread)"
	}
}

// UnreadMarker keeps get_poll_status's description carrying the repo's unread
// count. Re-registering the tool with AddTool overwrites its entry and, under
// WithToolCapabilities(true), fires tools/list_changed — so a connected client
// both sees the new count and is woken to check it. Bucketing plus change
// detection bound the cost: an unchanged bucket re-registers nothing, and a
// zero count clears the marker.
type UnreadMarker struct {
	srv *server.MCPServer
	fn  server.ToolHandlerFunc

	mu  sync.Mutex
	cur string // last rendered marker; "" means no unread
}

// newUnreadMarker registers get_poll_status carrying the marker for n and
// returns a marker that keeps it current.
func newUnreadMarker(srv *server.MCPServer, fn server.ToolHandlerFunc, n uint32) *UnreadMarker {
	m := &UnreadMarker{srv: srv, fn: fn, cur: unreadBucket(n)}
	srv.AddTool(getPollStatusTool(m.cur), fn)
	return m
}

// Update re-registers get_poll_status when n falls in a different bucket than
// the current marker. Calls that leave the bucket unchanged do nothing, so a
// steady inbox produces no churn; a zero count clears the marker.
//
// The whole check-set-register runs under m.mu: onNewMail and the
// get_poll_status handler call Update from different goroutines, so committing
// m.cur and registering the matching description must be atomic. Splitting them
// would let two bucket changes commit m.cur in one order and AddTool in the
// opposite one, leaving the registered description diverged from m.cur — and,
// because change detection keys off m.cur, stuck there until the next change.
// The lock order is m.mu → mcp-go's internal tool locks; SendNotificationToAllClients
// never re-enters Update, so there is no cycle.
func (m *UnreadMarker) Update(n uint32) {
	marker := unreadBucket(n)
	m.mu.Lock()
	defer m.mu.Unlock()
	if marker == m.cur {
		return
	}
	m.cur = marker
	m.srv.AddTool(getPollStatusTool(marker), m.fn)
}

func (h *handler) setPollInterval(_ context.Context, req mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
	interval, err := req.RequireString("interval")
	if err != nil {
		return mcplib.NewToolResultError("interval is required"), nil
	}

	if !email.ValidPollInterval(interval) {
		return mcplib.NewToolResultError(
			fmt.Sprintf("invalid interval %q: must be %s, or n", interval, email.PollIntervalList()),
		), nil
	}

	cfg, configPath, err := h.pollConfig()
	if err != nil {
		return mcplib.NewToolResultError(err.Error()), nil
	}
	cfg.PollInterval = interval
	if saveErr := email.SaveConfig(configPath, cfg); saveErr != nil {
		return mcplib.NewToolResultError(fmt.Sprintf("save config: %v", saveErr)), nil
	}

	if err := h.poller.SetInterval(interval); err != nil {
		return mcplib.NewToolResultError(fmt.Sprintf("set interval: %v", err)), nil
	}

	if interval == "n" || interval == "" {
		return textResult("polling disabled")
	}
	return textResult(fmt.Sprintf("polling set to %s", interval))
}

func (h *handler) pollConfig() (*email.Config, string, error) {
	// The poller runs as the default identity, not the session override.
	id, err := h.resolver.Resolve()
	if err != nil {
		return nil, "", fmt.Errorf("resolve identity: %w", err)
	}
	dataDir, err := paths.DataDir()
	if err != nil {
		return nil, "", fmt.Errorf("resolve data dir: %w", err)
	}
	cfg, configPath, err := email.LoadIdentityConfig(id, filepath.Join(dataDir, "email.json"))
	if err != nil {
		return nil, "", fmt.Errorf("load config: %w", err)
	}
	return cfg, configPath, nil
}

func (h *handler) getPollStatus(_ context.Context, req mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
	st := h.poller.Status()
	if req.GetBool("saved_interval", false) {
		cfg, _, err := h.pollConfig()
		if err != nil {
			return mcplib.NewToolResultError(err.Error()), nil
		}
		if !email.ValidPollInterval(cfg.PollInterval) {
			return mcplib.NewToolResultError(fmt.Sprintf("invalid saved poll interval %q", cfg.PollInterval)), nil
		}
		st.Interval = cfg.PollInterval
		if _, enabled := cfg.PollDuration(); !enabled {
			st.Interval = ""
			st.Active = false
		}
	}
	return textResult(formatPollStatus(st))
}
