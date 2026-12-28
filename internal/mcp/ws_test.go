package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcptools "github.com/punt-labs/beadle/internal/mcp"
)

func TestWSServer_Health(t *testing.T) {
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "1.2.3", logger)

	mux := http.NewServeMux()
	mux.HandleFunc("/health", ws.HandleHealth)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/health")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var body map[string]string
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "ok", body["status"])
	assert.Equal(t, "1.2.3", body["version"])
}

func TestWSServer_MCPInitialize(t *testing.T) {
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "test", logger)

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", ws.HandleMCP)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/mcp"
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ws.Token())
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if wsResp != nil {
		defer func() { _ = wsResp.Body.Close() }()
	}
	require.NoError(t, err)
	defer conn.Close()

	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1.0"},
		},
	}
	require.NoError(t, conn.WriteJSON(initReq))

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var resp map[string]any
	require.NoError(t, json.Unmarshal(msg, &resp))
	assert.Equal(t, "2.0", resp["jsonrpc"])
	assert.NotNil(t, resp["result"], "initialize should return a result")

	result, ok := resp["result"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "beadle-email", result["serverInfo"].(map[string]any)["name"])
}

// TestWSServer_RejectsNoToken guards beadle-nimy: the WebSocket transport
// has no authentication of its own, so any client that can reach the port
// can open a full MCP session. A client that dials with no auth token at
// all must be rejected -- today it is accepted, because ws.go has no
// authentication mechanism whatsoever.
func TestWSServer_RejectsNoToken(t *testing.T) {
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "test", logger)

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", ws.HandleMCP)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/mcp"
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if conn != nil {
		defer conn.Close()
	}
	if wsResp != nil {
		defer func() { _ = wsResp.Body.Close() }()
	}

	rejected := err != nil || (wsResp != nil && wsResp.StatusCode != http.StatusSwitchingProtocols)
	assert.True(t, rejected, "a WebSocket dial with no auth token must be rejected, not upgraded")
}

// TestWSServer_RejectsOriginHeader guards beadle-nimy: ws.go's upgrader sets
// CheckOrigin to unconditionally return true, so any cross-origin request
// is accepted -- the classic CSRF-over-WebSocket exposure for a server with
// no other origin check. A dial carrying an explicit foreign Origin header
// must be rejected.
func TestWSServer_RejectsOriginHeader(t *testing.T) {
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "test", logger)

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", ws.HandleMCP)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/mcp"
	headers := http.Header{}
	headers.Set("Origin", "http://evil.example.com")
	headers.Set("Authorization", "Bearer "+ws.Token())
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if conn != nil {
		defer conn.Close()
	}
	if wsResp != nil {
		defer func() { _ = wsResp.Body.Close() }()
	}

	rejected := conn == nil || err != nil
	assert.True(t, rejected, "a WebSocket dial with a foreign Origin header must be rejected")
}

// TestWSServer_LargeReply sends a reply longer than 64 KiB, as reading a long
// email does. It must arrive whole, and the session must survive it.
func TestWSServer_LargeReply(t *testing.T) {
	want := strings.Repeat("x", 200*1024)
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	s.AddTool(mcp.NewTool("large"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText(want), nil
	})
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "test", logger)

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", ws.HandleMCP)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ws.Token())
	conn, wsResp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/mcp", headers)
	if wsResp != nil {
		defer func() { _ = wsResp.Body.Close() }()
	}
	require.NoError(t, err)
	defer conn.Close()

	for id := 1; id <= 2; id++ {
		require.NoError(t, conn.WriteJSON(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "tools/call",
			"params": map[string]any{"name": "large"},
		}))
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
		var resp struct {
			ID     int `json:"id"`
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		require.NoError(t, conn.ReadJSON(&resp), "call %d", id)
		assert.Equal(t, id, resp.ID)
		require.Len(t, resp.Result.Content, 1)
		assert.Len(t, resp.Result.Content[0].Text, len(want))
	}
}

// TestWSServer_ShutdownIsBounded holds a request open across shutdown: the
// client declares a body and never sends it, so the request never finishes.
// ListenAndServe must still return once its context is canceled.
func TestWSServer_ShutdownIsBounded(t *testing.T) {
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "test", logger)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ws.ListenAndServe(ctx, port) }()

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	var conn net.Conn
	require.Eventually(t, func() bool {
		c, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr != nil {
			return false
		}
		conn = c
		return true
	}, 2*time.Second, 50*time.Millisecond, "server did not start")
	defer conn.Close()

	_, err = fmt.Fprintf(conn, "POST /health HTTP/1.1\r\nHost: %s\r\nContent-Length: 10\r\n\r\n", addr)
	require.NoError(t, err)

	// No response within this window proves the request is in flight and stuck.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(300*time.Millisecond)))
	_, err = conn.Read(make([]byte, 1))
	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	require.True(t, netErr.Timeout(), "the request must still be open when shutdown starts")

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err, "a forced close on a requested shutdown is not a failure")
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not return within 5s of cancellation")
	}
}

func TestWSServer_ListenAndServe(t *testing.T) {
	s := server.NewMCPServer("beadle-email", "test", server.WithToolCapabilities(false))
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := mcptools.NewWSServer(s, "test", logger)

	// Find a free port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		ws.ListenAndServe(ctx, port)
	}()

	// Wait for the server to be ready.
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	require.Eventually(t, func() bool {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
		return true
	}, 2*time.Second, 50*time.Millisecond, "server did not start")

	// Health endpoint.
	resp, err := http.Get(fmt.Sprintf("http://%s/health", addr))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// WebSocket initialize.
	wsURL := fmt.Sprintf("ws://%s/mcp", addr)
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ws.Token())
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if wsResp != nil {
		defer func() { _ = wsResp.Body.Close() }()
	}
	require.NoError(t, err)
	defer conn.Close()

	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1.0"},
		},
	}
	require.NoError(t, conn.WriteJSON(initReq))

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var respJSON map[string]any
	require.NoError(t, json.Unmarshal(msg, &respJSON))
	assert.NotNil(t, respJSON["result"])

	cancel()
}
