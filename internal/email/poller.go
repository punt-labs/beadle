package email

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/punt-labs/punt-observe-go/logging"

	"github.com/punt-labs/beadle/internal/identity"
	"github.com/punt-labs/beadle/internal/paths"
)

// NewMailFunc is called when the poller detects new messages.
// newCount is the number of new unseen messages since the last poll.
type NewMailFunc func(newCount uint32)

// PollIntervals returns the keys of validPollIntervals
// (internal/email/config.go), sorted ascending by duration rather than by
// map iteration order, which Go leaves undefined. Exported so other
// packages — internal/mcp's set_poll_interval tool, in particular — can
// build their own interval-set text from the same source instead of
// hand-maintaining a parallel copy, which is exactly how this set drifted
// before.
func PollIntervals() []string {
	type entry struct {
		name string
		d    time.Duration
	}
	entries := make([]entry, 0, len(validPollIntervals))
	for name, d := range validPollIntervals {
		entries = append(entries, entry{name, d})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].d < entries[j].d })
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	return names
}

// PollIntervalList renders PollIntervals as a single comma-separated
// string. Both config-validation error paths in this file build their
// "valid: ..." text from this one function, so adding a value to
// validPollIntervals can never leave either string stale.
func PollIntervalList() string {
	return strings.Join(PollIntervals(), ", ")
}

// PollStatus is the current state of the background poller.
type PollStatus struct {
	Interval    string    `json:"interval"`
	Active      bool      `json:"active"`
	LastCheck   time.Time `json:"last_check,omitempty"`
	Unseen      uint32    `json:"unseen"`
	ConsecFails uint32    `json:"consecutive_failures,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
}

// Poller checks INBOX for new messages and calls onNewMail
// when the unread count increases.
type Poller struct {
	onNewMail NewMailFunc
	onCount   func(uint32)
	resolver  *identity.Resolver
	logger    *slog.Logger
	dialer    Dialer

	repoSlug func() string
	canPoll  func() bool

	mu          sync.Mutex
	wg          sync.WaitGroup
	interval    time.Duration
	raw         string // original interval string for Status()
	lastSeen    uint32
	lastCheck   time.Time
	stopCh      chan struct{}
	consecFails uint32
	lastError   string
}

// PollerOption configures a Poller at construction.
type PollerOption func(*Poller)

// WithPollGate suppresses config and network access while the checkout is off.
func WithPollGate(canPoll func() bool) PollerOption {
	return func(p *Poller) { p.canPoll = canPoll }
}

func (p *Poller) enabled() bool { return p.canPoll == nil || p.canPoll() }

// WithRepoScope sets how the poller resolves the repo slug it scopes the unread
// count to. The default resolves the current git remote; a headless deployment
// or a test can supply a fixed slug, where "" counts every repo. A nil resolver
// is ignored, leaving the default in place, so poll() never calls a nil func.
func WithRepoScope(resolve func() string) PollerOption {
	return func(p *Poller) {
		if resolve != nil {
			p.repoSlug = resolve
		}
	}
}

// WithCountObserver registers a hook called with the current unread count each
// time the count changes, including a decrease and a return to zero. The mcp
// layer wires it to the unread marker so the marker tracks any change; the
// poller stays ignorant of the marker type. A nil hook is ignored.
func WithCountObserver(observe func(uint32)) PollerOption {
	return func(p *Poller) {
		if observe != nil {
			p.onCount = observe
		}
	}
}

// NewPoller creates a poller that is initially stopped.
// onNewMail is called each time new unseen messages are detected.
// Pass nil to suppress notifications.
func NewPoller(onNewMail NewMailFunc, resolver *identity.Resolver, logger *slog.Logger, dialer Dialer, opts ...PollerOption) *Poller {
	logger = logger.With("component", "beadle.email")
	p := &Poller{
		onNewMail: onNewMail,
		resolver:  resolver,
		logger:    logger,
		dialer:    dialer,
		repoSlug:  func() string { return ResolveRepoTag(context.Background(), logger, "").Slug },
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

// Start reads the identity config and begins polling if poll_interval is set.
func (p *Poller) Start() error {
	if !p.enabled() {
		p.startLoop()
		return nil
	}
	d, err := p.loadInterval()
	if err != nil {
		return err
	}
	if d != 0 || p.canPoll != nil {
		p.startLoop()
	}
	return nil
}

func (p *Poller) loadInterval() (time.Duration, error) {
	cfg, err := p.loadConfig()
	if err != nil {
		return 0, fmt.Errorf("poller: load config: %w", err)
	}
	d, ok := cfg.PollDuration()
	if !ok {
		if cfg.PollInterval != "" && cfg.PollInterval != "n" {
			return 0, fmt.Errorf("invalid poll_interval %q in config (valid: %s, n=disable)", cfg.PollInterval, PollIntervalList())
		}
	}
	p.mu.Lock()
	p.interval = d
	p.raw = cfg.PollInterval
	p.mu.Unlock()
	return d, nil
}

// Stop signals the polling goroutine to exit and waits for it to finish.
func (p *Poller) Stop() {
	if p.signalStop() {
		p.wg.Wait()
	}
}

// StopWithin is Stop for a process about to exit: it waits at most limit, then
// leaves a check still in progress to end with the process. It reports whether
// polling had finished. Use it only where the callbacks are safe to cut off,
// and do not restart the poller after it returns false.
func (p *Poller) StopWithin(limit time.Duration) bool {
	if !p.signalStop() {
		return true
	}
	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}

// signalStop tells the polling goroutine to exit. It reports whether there was
// one to tell.
func (p *Poller) signalStop() bool {
	p.mu.Lock()
	ch := p.stopCh
	p.stopCh = nil
	p.mu.Unlock()
	if ch == nil {
		return false
	}
	close(ch)
	return true
}

// SetInterval validates and applies a new polling interval.
// Restarts the goroutine if already running.
func (p *Poller) SetInterval(interval string) error {
	if !ValidPollInterval(interval) {
		return &InvalidIntervalError{Value: interval}
	}

	p.Stop()

	if interval == "" || interval == "n" {
		p.mu.Lock()
		p.interval = 0
		p.raw = interval
		p.mu.Unlock()
		if p.canPoll != nil {
			p.startLoop()
		}
		return nil
	}

	d := validPollIntervals[interval]
	p.mu.Lock()
	p.interval = d
	p.raw = interval
	p.mu.Unlock()
	p.startLoop()
	return nil
}

// Status returns the current poller state.
func (p *Poller) Status() PollStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PollStatus{
		Interval:    p.raw,
		Active:      p.stopCh != nil && p.interval > 0 && p.enabled(),
		LastCheck:   p.lastCheck,
		Unseen:      p.lastSeen,
		ConsecFails: p.consecFails,
		LastError:   p.lastError,
	}
}

// startLoop spawns the background goroutine. Caller must call Stop first
// if a loop is already running. Caller must not hold p.mu.
func (p *Poller) startLoop() {
	p.mu.Lock()
	ch := make(chan struct{})
	p.stopCh = ch
	interval := p.interval
	p.wg.Add(1) // must precede Unlock; Stop calls wg.Wait after closing stopCh
	p.mu.Unlock()

	go func() {
		defer p.wg.Done()
		p.loop(ch, interval)
	}()
}

func (p *Poller) loop(stop chan struct{}, interval time.Duration) {
	if interval == 0 {
		interval = p.awaitInterval(stop)
		if interval == 0 {
			return
		}
	}
	p.poll() // immediate first check
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if p.canPoll != nil {
				var next time.Duration
				if p.enabled() {
					var err error
					next, err = p.loadInterval()
					if err != nil {
						p.recordIntervalError(err)
						continue
					}
				}
				if next == 0 {
					ticker.Stop()
					next = p.awaitInterval(stop)
					if next == 0 {
						return
					}
					ticker.Reset(next)
				} else if next != interval {
					ticker.Reset(next)
				}
				interval = next
			}
			p.poll()
		}
	}
}

func (p *Poller) awaitInterval(stop chan struct{}) time.Duration {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var lastError string
	for {
		if p.enabled() {
			interval, err := p.loadInterval()
			if err == nil {
				if interval != 0 {
					return interval
				}
				lastError = ""
			} else if err.Error() != lastError {
				lastError = err.Error()
				p.recordIntervalError(err)
			}
		}
		select {
		case <-stop:
			return 0
		case <-ticker.C:
		}
	}
}

func (p *Poller) recordIntervalError(err error) {
	p.recordFailure(err.Error())
	p.logger.Warn("poller: reload interval", "error", logging.Escape(err.Error()))
}

func (p *Poller) poll() {
	if !p.enabled() {
		return
	}
	cfg, err := p.loadConfig()
	if err != nil {
		p.recordFailure(fmt.Sprintf("load config: %v", err))
		p.logger.Warn("poller: load config", "error", logging.Escape(err.Error()))
		return
	}

	client, err := p.dialer.Dial(cfg, p.logger)
	if err != nil {
		p.recordFailure(fmt.Sprintf("dial: %v", err))
		p.logger.Warn("poller: dial", "error", logging.Escape(err.Error()))
		return
	}
	defer func() {
		if err := client.Close(); err != nil {
			p.logger.Debug("poller: close", "error", logging.Escape(err.Error()))
		}
	}()

	// Scope the unread count to the current repo so the "new mail" signal means
	// this repo's mail, not the whole shared mailbox. An empty slug (no git
	// remote, e.g. a headless daemon) counts all unseen.
	unseen, err := client.UnreadCount("INBOX", p.repoSlug())
	if err != nil {
		p.recordFailure(fmt.Sprintf("unread count: %v", err))
		p.logger.Warn("poller: unread count", "error", logging.Escape(err.Error()))
		return
	}

	if !p.enabled() {
		return
	}
	p.mu.Lock()
	first := p.lastCheck.IsZero()
	prev := p.lastSeen
	p.lastSeen = unseen
	p.consecFails = 0
	p.lastError = ""
	p.mu.Unlock()

	p.logger.Debug("poller: tick", "unseen", unseen, "previous", prev, "first", first)
	p.notify(first, prev, unseen)

	// Publish lastCheck only after the callbacks have run (or been skipped), so
	// LastCheck marks completion of the whole poll cycle. A waiter that sees
	// LastCheck advance is therefore guaranteed the cycle has finished and any
	// notification for it has already been attempted — so when a callback was
	// due, it has run. (No new-mail callback runs on the first poll, when the
	// unseen count did not increase, or when onNewMail is nil.)
	p.mu.Lock()
	p.lastCheck = time.Now()
	p.mu.Unlock()
}

// notify dispatches poll results to the callbacks. The count observer fires on
// any change — including a decrease and a return to zero — so the unread marker
// tracks the count down as the inbox is read, not just up. The new-mail
// callback fires only on an increase after the first poll, so a drop never
// prompts the agent and startup does not prompt for mail already waiting. It is
// split out so these dispatch rules are unit-testable without a live mailbox.
func (p *Poller) notify(first bool, prev, unseen uint32) {
	if unseen != prev && p.onCount != nil {
		p.onCount(unseen)
	}
	if !first && unseen > prev {
		p.logger.Debug("poller: new mail", "unseen", unseen, "previous", prev)
		if p.onNewMail != nil {
			p.onNewMail(unseen - prev)
		}
	}
}

func (p *Poller) recordFailure(msg string) {
	p.mu.Lock()
	p.consecFails++
	p.lastError = msg
	p.lastCheck = time.Now()
	p.mu.Unlock()
}

// loadConfig resolves the poll identity's config, preferring the
// identity-scoped file over ~/.punt-labs/beadle/email.json. It builds the
// fallback path via the non-panicking paths.DataDir() rather than calling
// DefaultConfigPath() — DefaultConfigPath panics via paths.MustDataDir() on a
// HOME-resolution failure, and this runs on every poll tick from a
// long-running background goroutine, which must error, never crash the
// process, on an environment failure. A fallback-file load failure is
// distinguished from any other failure ("default config: %w") so poller
// failure logs stay debuggable.
func (p *Poller) loadConfig() (*Config, error) {
	if p.resolver == nil {
		return nil, fmt.Errorf("no identity resolver configured")
	}
	id, err := p.resolver.Resolve()
	if err != nil {
		return nil, err
	}
	dataDir, err := paths.DataDir()
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	fallbackPath := filepath.Join(dataDir, "email.json")
	cfg, usedPath, err := LoadIdentityConfig(id, fallbackPath)
	if err != nil {
		if usedPath == fallbackPath {
			return nil, fmt.Errorf("default config: %w", err)
		}
		return nil, err
	}
	return cfg, nil
}

// InvalidIntervalError is returned when SetInterval receives a value
// outside the allowed set.
type InvalidIntervalError struct {
	Value string
}

func (e *InvalidIntervalError) Error() string {
	return "invalid poll interval " + e.Value + ": must be " + PollIntervalList() + ", or n"
}
