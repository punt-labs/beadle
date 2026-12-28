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
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/server"
	"github.com/punt-labs/punt-observe-go/logging"
)

const (
	wsReadLimit = 16 * 1024 * 1024 // 16 MB
	tokenBytes  = 32               // 256-bit bearer token

	// shutdownTimeout bounds how long shutdown waits for open HTTP requests.
	shutdownTimeout = 2 * time.Second
)

// WSServer serves MCP sessions over WebSocket at /mcp and a health
// endpoint at /health. A WebSocket connection is bridged to an MCP session
// via io.Pipe. One client is served at a time: mcp-go gives every such
// session the same ID, so a second concurrent client is disconnected.
type WSServer struct {
	mcp      *server.MCPServer
	version  string
	logger   *slog.Logger
	upgrader websocket.Upgrader
	token    string

	writeTimeout time.Duration // limit on sending one reply to a client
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

		writeTimeout: 10 * time.Second,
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
// shutdownTimeout for open HTTP requests. It does not wait for WebSocket
// sessions, which end with the process. Binding to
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

// shutdown gives open HTTP requests shutdownTimeout to finish, then closes
// their connections. net/http does not track WebSocket sessions, so neither
// step covers them. ctx is already canceled, so only its values carry over:
// passing it to Shutdown directly would abandon open requests at once.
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
	defer ws.close("websocket", conn)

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

	requestsDone, repliesDone := make(chan struct{}), make(chan struct{})

	// Goroutine 1: read WebSocket messages, write to clientWriter (MCP stdin).
	go func() {
		defer close(requestsDone)
		defer ws.close("request writer", clientWriter)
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
	go func() {
		defer close(repliesDone)
		// Closing the read end fails the MCP server's pending writes, so an
		// early return here cannot leave Listen blocked on a full pipe.
		defer ws.close("reply reader", serverReader)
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
			if err := conn.SetWriteDeadline(time.Now().Add(ws.writeTimeout)); err != nil {
				cancel()
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, line); err != nil {
				ws.logger.Warn("mcp reply not delivered; ending session", "bytes", len(line), "error", logging.Escape(err.Error()))
				cancel()
				return
			}
		}
		cancel()
	}()

	// Run the MCP session. Listen blocks until EOF or context cancel.
	if err := stdio.Listen(ctx, clientReader, serverWriter); err != nil && !errors.Is(err, context.Canceled) {
		ws.logger.Warn("mcp session failed", "error", logging.Escape(err.Error()))
	}

	// Close the server writer so goroutine 2 sees EOF, and let it send the
	// last reply. Then close what goroutine 1 can be blocked on: the pipe it
	// writes to, which nothing reads now, and the socket it reads from.
	ws.close("reply writer", serverWriter)
	cancel()
	<-repliesDone
	ws.close("request reader", clientReader)
	ws.close("websocket", conn)
	<-requestsDone

	ws.logger.Debug("websocket session ended", "remote", logging.Escape(conn.RemoteAddr().String()))
}

// close closes one end of a session. A failure changes nothing for the
// session, which is over, so it is only logged.
func (ws *WSServer) close(name string, c io.Closer) {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		ws.logger.Debug("close failed", "closing", name, "error", logging.Escape(err.Error()))
	}
}
