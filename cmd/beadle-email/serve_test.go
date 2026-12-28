package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestServeWS_StopsDuringMailCheck signals the built server while its poller
// waits on a mail server that accepts connections and never answers. The
// check would otherwise hold the process open until the mail client's own
// timeout, about 30 seconds.
func TestServeWS_StopsDuringMailCheck(t *testing.T) {
	mail, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer mail.Close()
	connected := make(chan net.Conn, 1)
	go func() {
		if conn, err := mail.Accept(); err == nil {
			connected <- conn
		}
	}()

	home, repo := t.TempDir(), t.TempDir()
	data := filepath.Join(home, ".punt-labs", "beadle")
	require.NoError(t, os.MkdirAll(data, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(data, "default-identity"), []byte("test@example.com\n"), 0o600))
	cfg, err := json.Marshal(map[string]any{
		"imap_host": "127.0.0.1", "imap_port": mail.Addr().(*net.TCPAddr).Port, "imap_user": "test",
		"smtp_host": "127.0.0.1", "smtp_port": 1, "smtp_user": "test",
		"from_address": "test@example.com", "poll_interval": "1m",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(data, "email.json"), cfg, 0o600))

	// Its own repo, with beadle on, so no enclosing checkout decides either.
	out, err := exec.Command("git", "init", "-q", repo).CombinedOutput()
	require.NoError(t, err, "%s", out)
	marker := filepath.Join(repo, ".punt-labs", "beadle", "enabled")
	require.NoError(t, os.MkdirAll(filepath.Dir(marker), 0o700))
	require.NoError(t, os.WriteFile(marker, nil, 0o600))

	free, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := free.Addr().(*net.TCPAddr).Port
	require.NoError(t, free.Close())

	bin := filepath.Join(t.TempDir(), "beadle-email")
	out, err = exec.Command("go", "build", "-race", "-o", bin, ".").CombinedOutput()
	require.NoError(t, err, "%s", out)

	t.Setenv("HOME", home)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "serve", "--transport", "ws", "--port", strconv.Itoa(port))
	cmd.Dir = repo
	require.NoError(t, cmd.Start())
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	select {
	case conn := <-connected:
		defer conn.Close()
	case err := <-exited:
		t.Fatalf("the server exited before checking mail: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the poller never connected to the mail server")
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			return false
		}
		return conn.Close() == nil
	}, 5*time.Second, 50*time.Millisecond, "the server never listened")

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	select {
	case err := <-exited:
		require.NoError(t, err)
	case <-time.After(8 * time.Second):
		t.Fatal("the server was still running 8s after SIGTERM")
	}
}

// TestServeStdio_SignalExitsCleanly: a stop signal is a requested stop, so the
// default transport must exit 0 without printing an error, as ws does.
func TestServeStdio_SignalExitsCleanly(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "beadle-email")
	out, err := exec.Command("go", "build", "-race", "-o", bin, ".").CombinedOutput()
	require.NoError(t, err, "%s", out)

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "serve")
			cmd.Dir = t.TempDir()
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdin, err := cmd.StdinPipe()
			require.NoError(t, err)
			defer stdin.Close()
			stdout, err := cmd.StdoutPipe()
			require.NoError(t, err)
			require.NoError(t, cmd.Start())

			// A reply proves the server is up and handling signals.
			_, err = stdin.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"))
			require.NoError(t, err)
			_, err = bufio.NewReader(stdout).ReadString('\n')
			require.NoError(t, err)

			require.NoError(t, cmd.Process.Signal(sig))
			require.NoError(t, cmd.Wait(), "stderr: %s", &stderr)
			require.Empty(t, stderr.String())
		})
	}
}
