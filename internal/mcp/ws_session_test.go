package mcp

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

// startSessionServer serves /mcp with a tool whose reply is replySize bytes.
// The returned channel receives once each time a session handler returns.
func startSessionServer(t *testing.T, replySize int) (dial func() *websocket.Conn, ended <-chan struct{}) {
	t.Helper()
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	s.AddTool(mcplib.NewTool("large"), func(context.Context, mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
		return mcplib.NewToolResultText(strings.Repeat("x", replySize)), nil
	})
	ws := NewWSServer(s, "test", slog.New(slog.DiscardHandler))
	ws.writeTimeout = 200 * time.Millisecond

	done := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws.HandleMCP(w, r)
		done <- struct{}{}
	}))
	t.Cleanup(srv.Close)

	return func() *websocket.Conn {
		t.Helper()
		headers := http.Header{"Authorization": {"Bearer " + ws.Token()}}
		conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), headers)
		if resp != nil {
			t.Cleanup(func() { resp.Body.Close() })
		}
		require.NoError(t, err)
		t.Cleanup(func() { conn.Close() })
		return conn
	}, done
}

func requireSessionEnded(t *testing.T, ended <-chan struct{}) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(15 * time.Second): // generous: a loaded CI runner is slow to build a large reply
		t.Fatal("the session handler did not return")
	}
}

// TestHandleMCP_StalledClientIsDisconnected: a client asks for a reply too big
// for the socket buffers and never reads it. Once the write times out, the
// session must end without waiting for the client to hang up.
func TestHandleMCP_StalledClientIsDisconnected(t *testing.T) {
	dial, ended := startSessionServer(t, 32<<20)
	conn := dial()
	require.NoError(t, conn.WriteJSON(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "large"},
	}))
	requireSessionEnded(t, ended)
}

// TestHandleMCP_SecondClientIsDisconnected: mcp-go accepts one session at a
// time here. A second client must be disconnected, not left without replies,
// and the first must keep working.
func TestHandleMCP_SecondClientIsDisconnected(t *testing.T) {
	dial, ended := startSessionServer(t, 1)
	ping := func(conn *websocket.Conn) error {
		if err := conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); err != nil {
			return err
		}
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			return err
		}
		_, _, err := conn.ReadMessage()
		return err
	}

	first := dial()
	require.NoError(t, ping(first))

	dial()
	requireSessionEnded(t, ended)
	require.NoError(t, ping(first))
}
