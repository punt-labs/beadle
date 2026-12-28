package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/server"
	"github.com/punt-labs/punt-observe-go/logging"
)

const (
	wsReadLimit = 16 * 1024 * 1024 // 16 MB
	tokenBytes  = 32               // 256-bit bearer token

	// shutdownTimeout bounds how long shutdown waits for open requests.
	shutdownTimeout = 2 * time.Second
)

// WSServer serves MCP sessions over WebSocket at /mcp and a health
// endpoint at /health. Each WebSocket connection gets its own MCP
// session bridged via io.Pipe.
type WSServer struct {
	mcp      *server.MCPServer
	version  string
	logger   *slog.Logger
	upgrader websocket.Upgrader
	token    string
}

// NewWSServer creates a WebSocket server that bridges connections to
// the given MCP server. It generates a random bearer token that a
// client must present to reach /mcp -- retrieve it via Token() and
// hand it to legitimate clients out of band. CheckOrigin is left at
// the gorilla/websocket default, which rejects a request whose Origin
// header names a different host than the request's own Host header
// and allows requests with no Origin header at all (the case for
// non-browser MCP/CLI clients).
func NewWSServer(s *server.MCPServer, version string, logger *slog.Logger) *WSServer {
	return &WSServer{
		mcp:     s,
		version: version,
		logger:  logger.With("component", "beadle.mcp"),
		token:   generateToken(),
	}
}

// generateToken returns a random hex-encoded bearer token. A failure to
// read from crypto/rand means the platform's entropy source is broken --
// not a condition this server can recover from or usefully report per
// connection, so it panics once at startup rather than silently minting a
// predictable token.
func generateToken() string {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("generate ws auth token: %v", err))
	}
	return hex.EncodeToString(b)
}

// Token returns the bearer token clients must present to connect.
func (ws *WSServer) Token() string {
	return ws.token
}

// ListenAndServe starts the HTTP server on 127.0.0.1:port. It blocks
// until the context is canceled, then shuts down, waiting at most
// shutdownTimeout for open requests. Binding to
// loopback only, not 0.0.0.0, is the default for Punt Labs daemons --
// network exposure requires explicit opt-in this server does not offer
// today.
func (ws *WSServer) ListenAndServe(ctx context.Context, port int) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", ws.HandleMCP)
	mux.HandleFunc("/health", ws.HandleHealth)

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	ws.logger.Info("websocket transport listening", "addr", logging.Escape(addr))

	select {
	case err := <-errCh:
		return fmt.Errorf("ws server: %w", err)
	case <-ctx.Done():
		return ws.shutdown(ctx, srv)
	}
}

// shutdown gives open requests shutdownTimeout to finish, then closes their
// connections. ctx is already canceled, so only its values carry over: passing
// it to Shutdown directly would abandon open requests at once.
func (ws *WSServer) shutdown(ctx context.Context, srv *http.Server) error {
	graceCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	err := srv.Shutdown(graceCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	ws.logger.Warn("open requests did not finish before the shutdown limit; closing them", "limit", shutdownTimeout)
	return srv.Close()
}

// HandleHealth responds with a JSON status object.
func (ws *WSServer) HandleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"version": ws.version,
	}); err != nil {
		ws.logger.Warn("health response write failed", "error", logging.Escape(err.Error()))
	}
}

// authorized reports whether r carries the server's bearer token, either
// as "Authorization: Bearer <token>" or a "token" query parameter. It uses
// a constant-time comparison so response timing does not leak how much of
// a guessed token matched.
func (ws *WSServer) authorized(r *http.Request) bool {
	presented := r.URL.Query().Get("token")
	fromQuery := presented != ""
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		presented = strings.TrimPrefix(auth, "Bearer ")
		fromQuery = false
	}
	if presented == "" {
		return false
	}
	ok := subtle.ConstantTimeCompare([]byte(presented), []byte(ws.token)) == 1
	if ok && fromQuery {
		ws.logger.Warn("token presented via query parameter; prefer Authorization header to avoid log exposure", "remote", logging.Escape(r.RemoteAddr))
	}
	return ok
}

// HandleMCP authenticates the request, then upgrades the connection to
// WebSocket and bridges it to an MCP stdio session via a pair of pipes.
// The bearer token is accepted from an "Authorization: Bearer <token>"
// header or a "token" query parameter, so both a header-capable client
// and a bare WebSocket dialer can authenticate.
func (ws *WSServer) HandleMCP(w http.ResponseWriter, r *http.Request) {
	if !ws.authorized(r) {
		ws.logger.Warn("unauthorized mcp connection attempt", "remote", logging.Escape(r.RemoteAddr))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	conn, err := ws.upgrader.Upgrade(w, r, nil)
	if err != nil {
		ws.logger.Error("websocket upgrade failed", "error", logging.Escape(err.Error()))
		return
	}
	conn.SetReadLimit(wsReadLimit)
	defer func() { _ = conn.Close() }()

	ws.logger.Debug("websocket session started", "remote", logging.Escape(conn.RemoteAddr().String()))

	// Create pipes to bridge WebSocket <-> StdioServer.
	// clientReader/clientWriter: MCP server reads requests from here.
	// serverReader/serverWriter: MCP server writes responses here.
	clientReader, clientWriter := io.Pipe()
	serverReader, serverWriter := io.Pipe()

	stdio := server.NewStdioServer(ws.mcp)
	stdio.SetErrorLogger(log.New(io.Discard, "", 0))

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var wg sync.WaitGroup

	// Goroutine 1: read WebSocket messages, write to clientWriter (MCP stdin).
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { _ = clientWriter.Close() }()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				cancel()
				return
			}
			// StdioServer expects newline-delimited JSON.
			msg = bytes.TrimRight(msg, "\r\n")
			msg = append(msg, '\n')
			if _, err := clientWriter.Write(msg); err != nil {
				cancel()
				return
			}
		}
	}()

	// Goroutine 2: read NDJSON lines from serverReader, write to WebSocket.
	// StdioServer writes newline-delimited JSON; each line is one message.
	wg.Add(1)
	go func() {
		defer wg.Done()
		// Closing the read end fails the MCP server's pending writes, so an
		// early return here cannot leave Listen blocked on a full pipe.
		defer func() { _ = serverReader.Close() }()
		// A Reader, not a Scanner: a Scanner caps the line length, and a
		// reply can be as long as the email it carries.
		replies := bufio.NewReader(serverReader)
		for {
			line, err := replies.ReadBytes('\n')
			if err != nil {
				break // the session ended and closed the pipe
			}
			line = bytes.TrimRight(line, "\r\n")
			if len(line) == 0 {
				continue
			}
			if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				cancel()
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, line); err != nil {
				cancel()
				return
			}
		}
		cancel()
	}()

	// Run the MCP session. Listen blocks until EOF or context cancel.
	if err := stdio.Listen(ctx, clientReader, serverWriter); err != nil {
		ws.logger.Debug("mcp session ended", "error", logging.Escape(err.Error()))
	}

	// Close the server writer so goroutine 2 sees EOF.
	_ = serverWriter.Close()
	cancel()
	wg.Wait()

	ws.logger.Debug("websocket session ended", "remote", logging.Escape(conn.RemoteAddr().String()))
}
