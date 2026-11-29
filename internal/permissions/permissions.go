// Package permissions adds and removes beadle's Claude Code permission rules in one
// repo's .claude/settings.json or settings.local.json. beadle-email enable is the operator's explicit
// opt-in, so it — not plugin startup — grants the rules, and disable removes
// exactly the set that enable added. Nothing here touches the user-global
// ~/.claude/settings.json (punt-kit permissions.md §6). The beadle-dev plugin's
// rules are never granted: maintainers add them by hand.
//
// Every access to the repo's .claude directory — the lock file included — goes
// through one *os.Root opened on that directory, so the kernel refuses any path
// that would lead outside it, even a symlink swapped in while the flock is being
// waited on. A symlink that resolves inside .claude is followed.
//
// Rules are owned by exact value, with no auxiliary grant record.
//
// Edits keep settings.json's key order and every value's bytes (number text and
// string escaping included) outside the permissions tiers it edits. The file as a whole is
// normalized to two-space indentation, and object keys are re-encoded, so an
// exotic key escape may be rewritten.
package permissions

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"unicode/utf8"
)

// Allow and Ask are the rule set enable grants: a broad allow per surface with
// exact ask carve-outs (permissions.md § 6). Claude Code evaluates ask before
// allow, so the carve-outs still prompt while new safe commands, MCP tools and
// skills work without a rule update. They cover what installs or uninstalls
// beadle, or changes who may direct the agent (identity and contacts). A flag
// before the verb (beadle-email identity --json set) runs
// under the broad allow: the ask tier is a safety net, not a security boundary
// (punt-kit DES-039). The MCP grant is the plugin namespace:
// beadle-email install registers a native server only with --standalone.
var (
	Allow = []string{"Bash(beadle-email:*)", "mcp__plugin_beadle_email__*", "Skill(beadle:*)"}
	Ask   = []string{
		"Bash(beadle-email install:*)",
		"Bash(beadle-email uninstall:*)",
		"Bash(beadle-email identity set:*)",
		"Bash(beadle-email contact add:*)",
		"Bash(beadle-email contact remove:*)",
		"mcp__plugin_beadle_email__switch_identity",
		"mcp__plugin_beadle_email__add_contact",
		"mcp__plugin_beadle_email__remove_contact",
	}
)

// Legacy lists ask rules an earlier beadle granted and this one does not: the
// -* catch-alls made beadle-email --version prompt (punt-kit DES-039).
var Legacy = []string{
	"Bash(beadle-email serve:*)",
	"Bash(beadle-email enable:*)",
	"Bash(beadle-email disable:*)",
	"mcp__plugin_beadle_email__enable",
	"Bash(beadle-email -*)",
	"Bash(beadle-email identity -*)",
	"Bash(beadle-email contact -*)",
}

// Rules is every value enable owns. Grant adds each missing member to its tier;
// Revoke removes these values and legacy rules originally owned by beadle.
var Rules = slices.Concat(Allow, Ask)

// tiers lists the permissions keys beadle edits, in file order.
var tiers = []string{"allow", "ask"}

// tierOf names the permissions key a rule lives in.
func tierOf(rule string) string {
	if slices.Contains(Ask, rule) || slices.Contains(Legacy, rule) {
		return "ask"
	}
	return "allow"
}

// ErrRefused marks a settings file left untouched because editing it would be
// unsafe or would overwrite data beadle does not own.
var ErrRefused = errors.New("refusing to edit .claude/settings.json")

const (
	claudeDir    = ".claude"
	settingsName = "settings.json"
	lockName     = ".settings.json.punt-import.lock"
	grantedName  = ".beadle-granted.json"
	newFileMode  = 0o644
)

// request describes one edit. When rules is nil on removal, all owned rules are removed.
type request struct {
	add   bool
	dry   bool
	rules []string
	local bool
}

// SettingsName returns the settings filename for the given scope.
func SettingsName(local bool) string {
	if local {
		return "settings.local.json"
	}
	return settingsName
}

func (q request) lockName() string {
	if q.local {
		return ".settings.local.json.punt-import.lock"
	}
	return lockName
}

// Grant inserts each missing rule in the scope's settings, creating the file
// when absent. It returns the rules it added and removes obsolete ask rules.
func Grant(root string, local ...bool) ([]string, error) {
	changed, _, err := run(root, request{add: true, local: len(local) > 0 && local[0]})
	return changed, err
}

// Revoke removes the owned rules from the scope's settings by exact value.
func Revoke(root string, local ...bool) (removed, unrecorded []string, err error) {
	return run(root, request{local: len(local) > 0 && local[0]})
}

// Remove withdraws the given rules. Enable uses it to roll back what it just added.
func Remove(root string, rules []string, local ...bool) ([]string, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	changed, _, err := run(root, request{rules: rules, local: len(local) > 0 && local[0]})
	return changed, err
}

// Preflight reports, without writing anything, whether Grant would be refused.
func Preflight(root string, local ...bool) error {
	_, _, err := run(root, request{add: true, dry: true, local: len(local) > 0 && local[0]})
	return err
}

// ValidateRepoRoot refuses to operate on the home directory as a checkout.
func ValidateRepoRoot(root string) error {
	// Fail closed: a home directory that cannot be found cannot be ruled out.
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("%w: cannot determine the home directory, so cannot prove the repo is not it: %w", ErrRefused, err)
	}
	if sameDir(root, home) {
		return fmt.Errorf("%w: the repo is the home directory, whose .claude/settings.json is user-global", ErrRefused)
	}
	return nil
}

func run(root string, q request) (changed, unrecorded []string, err error) {
	if err := ValidateRepoRoot(root); err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(root, claudeDir)
	// A fast preflight; the confined handle below is what holds the line.
	present, err := settingsPresent(dir, filepath.Join(dir, SettingsName(q.local)))
	if err != nil {
		return nil, nil, err
	}
	if !present && (!q.add || q.dry) {
		return nil, nil, nil
	}

	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, fmt.Errorf("opening %s: %w", root, err)
	}
	defer func() { _ = r.Close() }()
	if q.add {
		if err := r.Mkdir(claudeDir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, nil, fmt.Errorf("creating %s: %w", dir, err)
		}
	}
	c, err := r.OpenRoot(claudeDir)
	if err != nil {
		return nil, nil, openError(dir, err)
	}
	defer func() { _ = c.Close() }()

	if q.dry {
		_, _, err := transact(c, q)
		return nil, nil, err
	}
	err = withLock(c, q.lockName(), func() error {
		var txErr error
		changed, unrecorded, txErr = transact(c, q)
		return txErr
	})
	return changed, unrecorded, err
}

// openError explains a failure to open .claude, naming a symlink as a refusal.
func openError(dir string, err error) error {
	if info, statErr := os.Lstat(dir); statErr == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink", ErrRefused, filepath.Base(dir))
	}
	return fmt.Errorf("opening %s: %w", dir, err)
}

// settingsPresent reports whether settings.json exists and refuses a symlinked
// .claude or settings.json. It is an early, cheap check on the plain path; the
// os.Root handle enforces the same boundary during the locked edit.
func settingsPresent(dir, file string) (bool, error) {
	for _, path := range []string{dir, file} {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("inspecting %s: %w", path, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return false, fmt.Errorf("%w: %s is a symlink", ErrRefused, filepath.Base(path))
		}
	}
	return true, nil
}

// transact performs one edit inside the confined directory.
func transact(c *os.Root, q request) (changed, unrecorded []string, err error) {
	settingsFile := SettingsName(q.local)
	data, err := readConfined(c, settingsFile)
	if err != nil {
		return nil, nil, err
	}
	var legacy, recorded []string
	if !q.local && q.rules == nil {
		record, err := readConfined(c, grantedName)
		if err != nil {
			return nil, nil, err
		}
		var granted []string
		if len(record) > 0 && json.Unmarshal(record, &granted) == nil {
			recorded = granted
			for _, rule := range Legacy {
				if slices.Contains(granted, rule) {
					legacy = append(legacy, rule)
				}
			}
		}
	}
	rules := q.rules
	switch {
	case q.add:
		rules = Rules
	case rules == nil:
		rules = Rules
	}

	var retired []string
	if q.add && len(legacy) > 0 {
		var stripped []byte
		if retired, stripped, err = plan(data, false, legacy, nil); err != nil {
			return nil, nil, handEdit(err)
		}
		if len(retired) > 0 {
			data = stripped
		}
	}
	if q.add {
		recorded = nil
	}
	changed, out, err := plan(data, q.add, rules, recorded)
	if err != nil {
		return nil, nil, handEdit(err)
	}
	if q.dry {
		return nil, nil, nil
	}
	if len(retired) > 0 && out == nil {
		out = data
	}
	if out != nil {
		if err := writeAtomic(c, settingsFile, out); err != nil {
			return nil, nil, err
		}
	}
	if !q.local && !q.add && q.rules == nil {
		if err := c.Remove(grantedName); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("removing obsolete %s: %w", grantedName, err)
		}
	}
	return changed, unrecorded, nil
}

// handEdit tells the operator how to get past a settings refusal.
func handEdit(err error) error {
	if !errors.Is(err, ErrRefused) {
		return err
	}
	return fmt.Errorf("%w; fix the Claude Code settings file by hand, then retry", err)
}

// member is one key of a JSON object with its value kept as written.
type member struct {
	key string
	val json.RawMessage
}

// plan computes the allow-list edit. It returns the rules changed and the new
// file contents; with nothing to change it returns no contents. Only
// permissions.allow is rebuilt: every other key and value passes through as the
// raw bytes read, so ordering, number precision and escaping are preserved.
func plan(data []byte, add bool, rules, recorded []string) ([]string, []byte, error) {
	top := []member{}
	if data != nil {
		if !utf8.Valid(data) {
			return nil, nil, fmt.Errorf("%w: not valid UTF-8", ErrRefused)
		}
		var err error
		if top, err = parseObject(data); err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrRefused, err)
		}
	}
	permsAt, err := find(top, "permissions")
	if err != nil {
		return nil, nil, err
	}
	perms := []member{}
	if permsAt >= 0 {
		if perms, err = parseObject(top[permsAt].val); err != nil {
			return nil, nil, fmt.Errorf("%w: 'permissions' is not an object", ErrRefused)
		}
	}
	var changed []string
	for _, tier := range tiers {
		owned := slices.DeleteFunc(slices.Clone(rules), func(r string) bool { return tierOf(r) != tier })
		owned = append(owned, recorded...)
		var tierChanged []string
		if perms, tierChanged, err = editTier(perms, tier, add, owned); err != nil {
			return nil, nil, err
		}
		changed = append(changed, tierChanged...)
	}
	if len(changed) == 0 {
		return nil, nil, nil
	}

	permsRaw, err := encodeObject(perms)
	if err != nil {
		return nil, nil, err
	}
	top = set(top, "permissions", permsRaw)
	compact, err := encodeObject(top)
	if err != nil {
		return nil, nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, nil, fmt.Errorf("formatting settings: %w", err)
	}
	out.WriteByte('\n')
	return changed, out.Bytes(), nil
}

// editTier adds or removes rules in permissions.<tier> and returns the members
// with the list rebuilt. A tier with nothing to change is left as written, so a
// removal never creates an absent tier.
func editTier(perms []member, tier string, add bool, rules []string) ([]member, []string, error) {
	at, err := find(perms, tier)
	if err != nil {
		return nil, nil, err
	}
	var list []json.RawMessage
	if at >= 0 {
		val := bytes.TrimSpace(perms[at].val)
		if val[0] != '[' || json.Unmarshal(val, &list) != nil {
			return nil, nil, fmt.Errorf("%w: 'permissions.%s' is not a list", ErrRefused, tier)
		}
	}
	var changed []string
	if add {
		for _, rule := range rules {
			if !hasRule(list, rule) {
				enc, err := encodeString(rule)
				if err != nil {
					return nil, nil, err
				}
				at := slices.IndexFunc(list, func(raw json.RawMessage) bool {
					s, ok := ruleString(raw)
					return ok && s > rule
				})
				if at < 0 {
					at = len(list)
				}
				list = slices.Insert(list, at, enc)
				changed = append(changed, rule)
			}
		}
	} else {
		kept := list[:0:0]
		for _, raw := range list {
			if s, ok := ruleString(raw); ok && slices.Contains(rules, s) {
				if !slices.Contains(changed, s) {
					changed = append(changed, s)
				}
				continue
			}
			kept = append(kept, raw)
		}
		list = kept
	}
	if len(changed) == 0 {
		return perms, nil, nil
	}
	raw := json.RawMessage("[" + string(bytes.Join(rawBytes(list), []byte(","))) + "]")
	return set(perms, tier, raw), changed, nil
}

func rawBytes(raws []json.RawMessage) [][]byte {
	out := make([][]byte, len(raws))
	for i, r := range raws {
		out[i] = r
	}
	return out
}

func hasRule(allow []json.RawMessage, rule string) bool {
	return slices.ContainsFunc(allow, func(raw json.RawMessage) bool {
		s, ok := ruleString(raw)
		return ok && s == rule
	})
}

func ruleString(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// find returns the index of key in ms, -1 when absent. A duplicated key is
// ambiguous about which value a reader sees, so it is refused.
func find(ms []member, key string) (int, error) {
	at := -1
	for i, m := range ms {
		if m.key != key {
			continue
		}
		if at >= 0 {
			return 0, fmt.Errorf("%w: duplicate %q key", ErrRefused, key)
		}
		at = i
	}
	return at, nil
}

func set(ms []member, key string, val json.RawMessage) []member {
	for i := range ms {
		if ms[i].key == key {
			ms[i].val = val
			return ms
		}
	}
	return append(ms, member{key: key, val: val})
}

// parseObject splits data, exactly one JSON object, into its members in source
// order, leaving each value as the bytes written.
func parseObject(data []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	ms := []member{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("not valid JSON: %w", err)
		}
		key, ok := kt.(string)
		if !ok {
			return nil, errors.New("not valid JSON: object key is not a string")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, fmt.Errorf("not valid JSON: %w", err)
		}
		ms = append(ms, member{key: key, val: val})
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not valid JSON: trailing data after the object")
	}
	return ms, nil
}

func encodeObject(ms []member) (json.RawMessage, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := encodeString(m.key)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(m.val)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// encodeString quotes s without HTML escaping, so & < > survive an edit.
func encodeString(s string) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("encoding %q: %w", s, err)
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// readConfined reads name from c, nil when absent, refusing a symlink.
func readConfined(c *os.Root, name string) ([]byte, error) {
	info, err := c.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspecting %s: %w", name, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s is a symlink", ErrRefused, name)
	}
	data, err := c.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return data, nil
}

// writeAtomic replaces name in c with data through a temp file and rename, all
// confined to c.
func writeAtomic(c *os.Root, name string, data []byte) (err error) {
	mode := fs.FileMode(newFileMode)
	if info, statErr := c.Stat(name); statErr == nil {
		mode = info.Mode().Perm()
	}
	tmpName, tmp, err := createTemp(c)
	if err != nil {
		return fmt.Errorf("creating temp file for %s: %w", name, err)
	}
	defer func() { _ = c.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("syncing %s: %w", tmpName, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", tmpName, err)
	}
	if err := c.Rename(tmpName, name); err != nil {
		return fmt.Errorf("replacing %s: %w", name, err)
	}
	return nil
}

// createTemp makes an exclusive, randomly named file in c; os.Root has no
// CreateTemp.
func createTemp(c *os.Root) (string, *os.File, error) {
	var lastErr error
	for range 10 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", nil, fmt.Errorf("choosing temp name: %w", err)
		}
		name := ".beadle." + hex.EncodeToString(b[:]) + ".tmp"
		f, err := c.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return name, f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, err
		}
		lastErr = err
	}
	return "", nil, lastErr
}

// withLock holds an exclusive flock on the tool-agnostic sibling lock file that
// every punt tool takes before editing settings.json. The lock is opened through
// c, so a symlinked lock cannot lead outside .claude.
func withLock(c *os.Root, lockName string, fn func() error) error {
	lock, err := c.OpenFile(lockName, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("opening lock %s: %w", lockName, err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil { // #nosec G115 -- fd fits in int
		return fmt.Errorf("locking %s: %w", lockName, err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }() // #nosec G115 -- fd fits in int
	return fn()
}

func sameDir(a, b string) bool {
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}
