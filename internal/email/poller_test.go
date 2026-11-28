package email

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/punt-labs/beadle/internal/identity"
)

// discardLogger returns a logger that writes nowhere.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// testPoller returns a Poller with a discard logger for unit tests
// that exercise interval/stop mechanics without real I/O.
func testPoller() *Poller {
	return &Poller{logger: discardLogger()}
}

func TestNewPoller_NilRepoScopeIgnored(t *testing.T) {
	// A nil resolver must not clobber the default, so poll() never calls a
	// nil func.
	p := NewPoller(nil, nil, discardLogger(), nil, WithRepoScope(nil))
	require.NotNil(t, p.repoSlug)
	assert.NotPanics(t, func() { _ = p.repoSlug() })
}

func TestPoller_SetInterval_Valid(t *testing.T) {
	p := testPoller()
	require.NoError(t, p.SetInterval("5m"))
	st := p.Status()
	assert.Equal(t, "5m", st.Interval)
	assert.True(t, st.Active)
	p.Stop()
}

func TestPoller_SetInterval_Disable(t *testing.T) {
	p := testPoller()
	require.NoError(t, p.SetInterval("5m"))
	require.NoError(t, p.SetInterval("n"))
	st := p.Status()
	assert.Equal(t, "n", st.Interval)
	assert.False(t, st.Active)
}

func TestPoller_SetInterval_Invalid(t *testing.T) {
	p := testPoller()
	err := p.SetInterval("4m")
	require.Error(t, err)
	var ie *InvalidIntervalError
	assert.ErrorAs(t, err, &ie)

	_, rest, found := strings.Cut(err.Error(), ": must be ")
	require.True(t, found, "expected %q to contain the %q separator", err.Error(), ": must be ")
	rest, found = strings.CutSuffix(rest, ", or n")
	require.True(t, found, "expected %q to end with %q", err.Error(), ", or n")
	assert.ElementsMatch(t, PollIntervals(), strings.Split(rest, ", "))
}

func TestPoller_SetInterval_RunningRestart(t *testing.T) {
	// SetInterval on a running poller must stop the old goroutine
	// before starting a new one. No concurrent goroutines.
	p := testPoller()
	require.NoError(t, p.SetInterval("5m"))
	require.NoError(t, p.SetInterval("10m"))
	st := p.Status()
	assert.Equal(t, "10m", st.Interval)
	assert.True(t, st.Active)
	p.Stop()
	st = p.Status()
	assert.False(t, st.Active)
}

func TestPoller_Status_Initial(t *testing.T) {
	p := testPoller()
	st := p.Status()
	assert.Equal(t, "", st.Interval)
	assert.False(t, st.Active)
	assert.True(t, st.LastCheck.IsZero())
	assert.Equal(t, uint32(0), st.Unseen)
	assert.Equal(t, uint32(0), st.ConsecFails)
	assert.Equal(t, "", st.LastError)
}

func TestPoller_StopIdempotent(_ *testing.T) {
	p := testPoller()
	p.Stop() // should not panic
	p.Stop()
}

func TestPoller_StopWaitsForGoroutine(t *testing.T) {
	p := testPoller()
	require.NoError(t, p.SetInterval("5m"))
	assert.True(t, p.Status().Active)
	p.Stop()
	assert.False(t, p.Status().Active)
}

func TestPoller_FirstPollNoNotification(t *testing.T) {
	// Verify that lastCheck starts as zero (the "first poll" signal).
	// The actual notification suppression is in poll(), which requires
	// a full Dialer mock. Here we verify the precondition.
	p := testPoller()
	assert.True(t, p.lastCheck.IsZero(), "lastCheck must start as zero for first-poll detection")
}

func TestPoller_Notify(t *testing.T) {
	tests := []struct {
		name       string
		first      bool
		prev       uint32
		unseen     uint32
		wantCount  bool   // count observer fired
		wantCountN uint32 // value it fired with
		wantMail   bool   // new-mail callback fired
		wantMailN  uint32 // delta it fired with
	}{
		{name: "increase after first: both fire", prev: 3, unseen: 5, wantCount: true, wantCountN: 5, wantMail: true, wantMailN: 2},
		{name: "decrease: only count observer", prev: 40, unseen: 3, wantCount: true, wantCountN: 3},
		{name: "read down to zero: count observer clears", prev: 5, unseen: 0, wantCount: true, wantCountN: 0},
		{name: "no change: neither fires", prev: 5, unseen: 5},
		{name: "first poll with mail: count observer only", first: true, prev: 0, unseen: 5, wantCount: true, wantCountN: 5},
		{name: "first poll empty: neither fires", first: true, prev: 0, unseen: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotCount, gotMail bool
			var countN, mailN uint32
			p := &Poller{
				logger:    discardLogger(),
				onCount:   func(n uint32) { gotCount = true; countN = n },
				onNewMail: func(n uint32) { gotMail = true; mailN = n },
			}
			p.notify(tt.first, tt.prev, tt.unseen)

			assert.Equal(t, tt.wantCount, gotCount, "count observer fired")
			if tt.wantCount {
				assert.Equal(t, tt.wantCountN, countN)
			}
			assert.Equal(t, tt.wantMail, gotMail, "new-mail callback fired")
			if tt.wantMail {
				assert.Equal(t, tt.wantMailN, mailN)
			}
		})
	}
}

// TestPoller_LoadConfig_DataDirFailureErrorsNotPanics proves loadConfig
// returns a clean error, rather than panicking, when the fallback path's
// underlying paths.DataDir() call fails — a real robustness requirement for
// a background goroutine that must not crash the process on every poll tick.
// Regression guard for eagerly evaluating the panicking DefaultConfigPath()
// as a call argument.
func TestPoller_LoadConfig_DataDirFailureErrorsNotPanics(t *testing.T) {
	beadleDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(beadleDir, "default-identity"), []byte("agent@test.com\n"), 0o600))
	resolver := identity.NewResolver(t.TempDir(), beadleDir, t.TempDir())

	t.Setenv("HOME", "")

	p := &Poller{logger: discardLogger(), resolver: resolver}
	var err error
	assert.NotPanics(t, func() {
		_, err = p.loadConfig()
	})
	require.Error(t, err)
}

// TestPoller_LoadConfig_FallbackLoadFailureWrapped proves a fallback-file
// load failure is distinguished from any other loadConfig failure, so
// poller failure logs stay debuggable.
func TestPoller_LoadConfig_FallbackLoadFailureWrapped(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	beadleDir := filepath.Join(home, ".punt-labs", "beadle")
	require.NoError(t, os.MkdirAll(beadleDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(beadleDir, "default-identity"), []byte("agent@test.com\n"), 0o600))
	resolver := identity.NewResolver(t.TempDir(), beadleDir, t.TempDir())

	p := &Poller{logger: discardLogger(), resolver: resolver}
	_, err := p.loadConfig()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "default config:")
}

// TestPoller_Start_InvalidPollIntervalNamesFullSet proves the config-
// validation error Start returns for an invalid poll_interval names the
// full accepted set, so this string cannot drift from validPollIntervals.
func TestPoller_Start_InvalidPollIntervalNamesFullSet(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	beadleDir := filepath.Join(home, ".punt-labs", "beadle")
	require.NoError(t, os.MkdirAll(beadleDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(beadleDir, "default-identity"), []byte("agent@test.com\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(beadleDir, "email.json"), []byte(`{"imap_user":"agent@test.com","poll_interval":"4m"}`), 0o600))
	resolver := identity.NewResolver(t.TempDir(), beadleDir, t.TempDir())

	p := &Poller{logger: discardLogger(), resolver: resolver}
	err := p.Start()
	require.Error(t, err)

	_, rest, found := strings.Cut(err.Error(), "(valid: ")
	require.True(t, found, "expected %q to contain the %q separator", err.Error(), "(valid: ")
	rest, found = strings.CutSuffix(rest, ", n=disable)")
	require.True(t, found, "expected %q to end with %q", err.Error(), ", n=disable)")
	assert.ElementsMatch(t, PollIntervals(), strings.Split(rest, ", "))
}

type countingPollDialer struct{ calls atomic.Int32 }

func (d *countingPollDialer) Dial(*Config, *slog.Logger) (*Client, error) {
	d.calls.Add(1)
	return nil, errors.New("test dial stopped before network access")
}

func TestPollerFollowsEnablementBetweenTicks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	beadleDir := filepath.Join(home, ".punt-labs", "beadle")
	require.NoError(t, os.MkdirAll(beadleDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(beadleDir, "default-identity"), []byte("agent@test.com\n"), 0o600))
	configPath := filepath.Join(beadleDir, "email.json")
	require.NoError(t, os.WriteFile(configPath, []byte(`{"imap_user":"agent@test.com","poll_interval":"1m"}`), 0o600))
	resolver := identity.NewResolver(t.TempDir(), beadleDir, t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		var enabled atomic.Bool
		dialer := &countingPollDialer{}
		p := NewPoller(nil, resolver, discardLogger(), dialer, WithPollGate(enabled.Load))
		require.NoError(t, p.Start())
		defer p.Stop()
		synctest.Wait()
		assert.Zero(t, dialer.calls.Load())

		enabled.Store(true)
		time.Sleep(time.Second)
		synctest.Wait()
		assert.EqualValues(t, 1, dialer.calls.Load(), "enabling starts the configured poller")

		enabled.Store(false)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.EqualValues(t, 1, dialer.calls.Load(), "a disabled checkout must not dial on a scheduled tick")

		require.NoError(t, os.WriteFile(configPath, []byte(`{"imap_user":"agent@test.com","poll_interval":"2m"}`), 0o600))
		enabled.Store(true)
		time.Sleep(time.Second)
		synctest.Wait()
		assert.EqualValues(t, 2, dialer.calls.Load(), "re-enabling resumes the existing poller")
		assert.Equal(t, "2m", p.Status().Interval)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.EqualValues(t, 2, dialer.calls.Load(), "the old one-minute cadence is no longer used")

		enabled.Store(false)
		require.NoError(t, os.WriteFile(configPath, []byte(`{"imap_user":"agent@test.com","poll_interval":"n"}`), 0o600))
		enabled.Store(true)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.EqualValues(t, 2, dialer.calls.Load(), "a config changed to n must not dial, even between ticks")
		assert.Equal(t, "n", p.Status().Interval)
		assert.False(t, p.Status().Active)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.EqualValues(t, 2, dialer.calls.Load(), "an idle poller does not dial")

		require.NoError(t, os.WriteFile(configPath, []byte(`{"imap_user":"agent@test.com","poll_interval":"1m"}`), 0o600))
		time.Sleep(2 * time.Second)
		synctest.Wait()
		assert.EqualValues(t, 3, dialer.calls.Load(), "a config change in another session wakes the idle poller")
		assert.Equal(t, "1m", p.Status().Interval)
	})
}

// TestPollIntervals_SortedAscending proves PollIntervals returns the
// validPollIntervals keys in ascending duration order, not map iteration
// order, which Go leaves undefined.
func TestPollIntervals_SortedAscending(t *testing.T) {
	want := []string{"1m", "2m", "3m", "5m", "10m", "15m", "30m", "1h", "2h"}
	assert.Equal(t, want, PollIntervals())
}

func TestPoller_RecordFailure(t *testing.T) {
	p := testPoller()
	before := time.Now()
	p.recordFailure("dial: connection refused")
	st := p.Status()
	assert.Equal(t, uint32(1), st.ConsecFails)
	assert.Equal(t, "dial: connection refused", st.LastError)
	assert.False(t, st.LastCheck.IsZero(), "lastCheck must be set on failure")
	assert.False(t, st.LastCheck.Before(before), "lastCheck must be >= call time")

	p.recordFailure("status: timeout")
	st = p.Status()
	assert.Equal(t, uint32(2), st.ConsecFails)
	assert.Equal(t, "status: timeout", st.LastError)

	// Simulate success clearing failures.
	p.mu.Lock()
	p.consecFails = 0
	p.lastError = ""
	p.lastCheck = time.Now()
	p.mu.Unlock()
	st = p.Status()
	assert.Equal(t, uint32(0), st.ConsecFails)
	assert.Equal(t, "", st.LastError)
}
