package mihomo

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// Replaced in unit tests, which do not run as root.
var (
	geteuid    = os.Geteuid
	lookupUser = user.Lookup
	chown      = os.Chown
)

// ownership is the identity Mihomo runs as and that owns its runtime files.
type ownership struct {
	uid, gid int
	apply    bool
}

// resolveOwnership looks up the proxy user. A root daemon must never fall back to running Mihomo as
// root: the firewall only lets the proxy user out, and the files would stay unreadable to it.
func resolveOwnership(username string) (ownership, error) {
	if username == "" || geteuid() != 0 {
		return ownership{}, nil
	}
	u, err := lookupUser(username)
	if err != nil {
		return ownership{}, fmt.Errorf("lookup proxy user %q: %w", username, err)
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 31)
	if err != nil {
		return ownership{}, fmt.Errorf("parse uid of %q: %w", username, err)
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 31)
	if err != nil {
		return ownership{}, fmt.Errorf("parse gid of %q: %w", username, err)
	}
	return ownership{uid: int(uid), gid: int(gid), apply: true}, nil
}

func (o ownership) own(path string) error {
	if !o.apply {
		return nil
	}
	return chown(path, o.uid, o.gid)
}

// WriteRuntimeConfig atomically writes the rendered Mihomo config as 0600 owned by the proxy user, so
// Mihomo can read the node credentials but the agent user cannot. The parent directory stays root-owned.
func WriteRuntimeConfig(path string, data []byte, username string) error {
	own, err := resolveOwnership(username)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	// 0755: the proxy user must traverse it, and state.json inside is world-readable by design.
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mihomo-*.yaml") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := own.own(tmp.Name()); err != nil {
		return fmt.Errorf("chown runtime config: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

func prepareHomeDir(dir string, own ownership) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create mihomo home: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return fmt.Errorf("chmod mihomo home: %w", err)
	}
	if err := own.own(dir); err != nil {
		return fmt.Errorf("chown mihomo home: %w", err)
	}
	return nil
}

const outputTailBytes = 4096

// tailBuffer keeps the last bytes of Mihomo's combined output for error reporting.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > outputTailBytes {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-outputTailBytes:]...)
		// Drop the partial first line: it could hold the tail of a secret that redaction would miss.
		if i := strings.IndexByte(string(t.buf), '\n'); i >= 0 {
			t.buf = t.buf[i+1:]
		} else {
			t.buf = nil
		}
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// Proxy fields that are safe and useful to show in diagnostics.
var publicProxyFields = map[string]bool{
	"name": true, "type": true, "port": true, "network": true, "cipher": true,
	"flow": true, "client-fingerprint": true, "alterId": true, "alpn": true,
}

// collectSecrets returns every node value that must not reach state.json, which the agent can read.
func collectSecrets(configYAML []byte) []string {
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if yaml.Unmarshal(configYAML, &doc) != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, child := range t {
				if !publicProxyFields[k] {
					walk(child)
				}
			}
		case []any:
			for _, child := range t {
				walk(child)
			}
		case nil, bool:
		default:
			if s := fmt.Sprint(t); s != "" {
				seen[s] = struct{}{}
			}
		}
	}
	for _, p := range doc.Proxies {
		walk(p)
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	// Longest first, so a secret containing a shorter one is masked whole.
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func redact(text string, secrets []string) string {
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, "***")
	}
	return text
}
