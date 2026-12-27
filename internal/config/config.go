package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type NetworkMode string

const (
	ModeAuto     NetworkMode = "auto"
	ModeLocal    NetworkMode = "local"
	ModeUpstream NetworkMode = "upstream"
)

type IdentityPolicy string

const (
	PolicyEnUSExitLocale IdentityPolicy = "en_US_exit_locale"
	PolicyFollowExitFull IdentityPolicy = "follow_exit_full"
)

const (
	DefaultConfigPath        = "/etc/cage-net/config.yaml"
	DefaultFallbackPath      = "/etc/cage-net/fallback.yaml"
	DefaultRuntimeMihomoPath = "/run/cage-net/mihomo.yaml"
	DefaultStatePath         = "/run/cage-net/state.json"
	DefaultSocketPath        = "/run/cage-net/cage-netd.sock"
	DefaultMihomoBinary      = "/usr/local/bin/mihomo"
	DefaultLeaseDuration     = 90 * time.Second
	DefaultMixedPort         = 7890
	DefaultRedirPort         = 7892
	DefaultDoHListenAddr     = "127.0.0.1:53"
	DefaultMgmtProbeTarget   = "auto"
)

// DefaultDomesticProbeURLs returns mainland-China "what is my IP" pages. An ordinary split-routing
// router sends these DIRECT, so their view of our exit IP exposes a router without Cage mode.
func DefaultDomesticProbeURLs() []string {
	return []string{"https://myip.ipip.net", "https://www.cip.cc"}
}

// DefaultMgmtProbePorts returns the default router management ports that must be unreachable from the Cage VM.
func DefaultMgmtProbePorts() []int {
	return []int{7777, 22, 80}
}

type Config struct {
	Mode               NetworkMode    `yaml:"mode" json:"mode"`
	IdentityPolicy     IdentityPolicy `yaml:"identity_policy" json:"identity_policy"`
	FallbackPath       string         `yaml:"fallback_path" json:"fallback_path"`
	RuntimeMihomoPath  string         `yaml:"runtime_mihomo_path" json:"runtime_mihomo_path"`
	StatePath          string         `yaml:"state_path" json:"state_path"`
	SocketPath         string         `yaml:"socket_path" json:"socket_path"`
	MihomoBinary       string         `yaml:"mihomo_binary" json:"mihomo_binary"`
	ProxyUser          string         `yaml:"proxy_user" json:"proxy_user"`
	MixedPort          int            `yaml:"mixed_port" json:"mixed_port"`
	RedirPort          int            `yaml:"redir_port" json:"redir_port"`
	DoHListenAddr      string         `yaml:"doh_listen_addr" json:"doh_listen_addr"`
	DoHEndpoints       []string       `yaml:"doh_endpoints" json:"doh_endpoints"`
	LeaseSeconds       int            `yaml:"lease_seconds" json:"lease_seconds"`
	MgmtProbeTarget    string         `yaml:"mgmt_probe_target" json:"mgmt_probe_target"`
	MgmtProbePorts     []int          `yaml:"mgmt_probe_ports,omitempty" json:"mgmt_probe_ports,omitempty"`
	DomesticProbeURLs  []string       `yaml:"domestic_probe_urls,omitempty" json:"domestic_probe_urls,omitempty"`
	DisallowedExitCCs  []string       `yaml:"disallowed_exit_countries" json:"disallowed_exit_countries"`
	AllowSSHInbound    bool           `yaml:"allow_ssh_inbound" json:"allow_ssh_inbound"`
	SSHPort            int            `yaml:"ssh_port" json:"ssh_port"`
}

func DefaultConfig() Config {
	return Config{
		Mode:              ModeAuto,
		IdentityPolicy:    PolicyEnUSExitLocale,
		FallbackPath:      DefaultFallbackPath,
		RuntimeMihomoPath: DefaultRuntimeMihomoPath,
		StatePath:         DefaultStatePath,
		SocketPath:        DefaultSocketPath,
		MihomoBinary:      DefaultMihomoBinary,
		ProxyUser:         "cage-proxy",
		MixedPort:         DefaultMixedPort,
		RedirPort:         DefaultRedirPort,
		DoHListenAddr:     DefaultDoHListenAddr,
		DoHEndpoints: []string{
			"https://1.1.1.1/dns-query",
			"https://8.8.8.8/dns-query",
		},
		LeaseSeconds:      int(DefaultLeaseDuration.Seconds()),
		MgmtProbeTarget:   DefaultMgmtProbeTarget,
		MgmtProbePorts:    DefaultMgmtProbePorts(),
		DomesticProbeURLs: DefaultDomesticProbeURLs(),
		DisallowedExitCCs: []string{"CN"},
		AllowSSHInbound:   true,
		SSHPort:           22,
	}
}

func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	if path == "" {
		path = DefaultConfigPath
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c *Config) ApplyDefaults() {
	def := DefaultConfig()
	if c.Mode == "" {
		c.Mode = def.Mode
	}
	if c.IdentityPolicy == "" {
		c.IdentityPolicy = def.IdentityPolicy
	}
	if c.FallbackPath == "" {
		c.FallbackPath = def.FallbackPath
	}
	if c.RuntimeMihomoPath == "" {
		c.RuntimeMihomoPath = def.RuntimeMihomoPath
	}
	if c.StatePath == "" {
		c.StatePath = def.StatePath
	}
	if c.SocketPath == "" {
		c.SocketPath = def.SocketPath
	}
	if c.MihomoBinary == "" {
		c.MihomoBinary = def.MihomoBinary
	}
	if c.ProxyUser == "" {
		c.ProxyUser = def.ProxyUser
	}
	if c.MixedPort == 0 {
		c.MixedPort = def.MixedPort
	}
	if c.RedirPort == 0 {
		c.RedirPort = def.RedirPort
	}
	if c.DoHListenAddr == "" {
		c.DoHListenAddr = def.DoHListenAddr
	}
	if len(c.DoHEndpoints) == 0 {
		c.DoHEndpoints = def.DoHEndpoints
	}
	if c.LeaseSeconds <= 0 {
		c.LeaseSeconds = def.LeaseSeconds
	}
	if c.MgmtProbeTarget == "" {
		c.MgmtProbeTarget = def.MgmtProbeTarget
	}
	if len(c.MgmtProbePorts) == 0 {
		c.MgmtProbePorts = DefaultMgmtProbePorts()
	}
	if len(c.DomesticProbeURLs) == 0 {
		c.DomesticProbeURLs = DefaultDomesticProbeURLs()
	}
	if c.SSHPort == 0 {
		c.SSHPort = def.SSHPort
	}
}

func (c Config) Validate() error {
	switch c.Mode {
	case ModeAuto, ModeLocal, ModeUpstream:
	default:
		return fmt.Errorf("invalid network mode %q (must be auto, local, or upstream)", c.Mode)
	}
	switch c.IdentityPolicy {
	case PolicyEnUSExitLocale, PolicyFollowExitFull:
	default:
		return fmt.Errorf("invalid identity policy %q", c.IdentityPolicy)
	}
	if c.MixedPort < 1 || c.MixedPort > 65535 {
		return fmt.Errorf("invalid mixed_port: %d", c.MixedPort)
	}
	if c.RedirPort < 1 || c.RedirPort > 65535 {
		return fmt.Errorf("invalid redir_port: %d", c.RedirPort)
	}
	for _, p := range c.MgmtProbePorts {
		if p < 1 || p > 65535 {
			return fmt.Errorf("invalid mgmt_probe_ports entry: %d", p)
		}
	}
	return nil
}

// EffectiveMgmtProbePorts returns a copy of configured management probe ports (defaulting to 7777, 22, 80).
func (c Config) EffectiveMgmtProbePorts() []int {
	if len(c.MgmtProbePorts) == 0 {
		return DefaultMgmtProbePorts()
	}
	out := make([]int, len(c.MgmtProbePorts))
	copy(out, c.MgmtProbePorts)
	return out
}

func (c Config) LeaseDuration() time.Duration {
	if c.LeaseSeconds <= 0 {
		return DefaultLeaseDuration
	}
	return time.Duration(c.LeaseSeconds) * time.Second
}

func Save(path string, cfg Config) error {
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0644)
}

// FallbackFile represents the sensitive proxy configuration at /etc/cage-net/fallback.yaml.
type FallbackFile struct {
	Proxies []map[string]any `yaml:"proxies"`
}

// ValidateFallbackData parses and strictly validates fallback proxy nodes.
// At least 1 valid node is required and loopback/unspecified targets are strictly rejected.
func ValidateFallbackData(data []byte) ([]map[string]any, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, errors.New("fallback proxy config is empty")
	}

	var ff FallbackFile
	if err := yaml.Unmarshal(data, &ff); err != nil {
		return nil, fmt.Errorf("parse fallback yaml: %w", err)
	}

	// Also allow a bare YAML list of proxy objects
	if len(ff.Proxies) == 0 {
		var list []map[string]any
		if err := yaml.Unmarshal(data, &list); err == nil && len(list) > 0 {
			ff.Proxies = list
		}
	}

	// Or a single proxy object
	if len(ff.Proxies) == 0 {
		var single map[string]any
		if err := yaml.Unmarshal(data, &single); err == nil && single["server"] != nil && single["type"] != nil {
			ff.Proxies = []map[string]any{single}
		}
	}

	if len(ff.Proxies) == 0 {
		return nil, errors.New("fallback config must contain at least 1 valid proxy node")
	}

	valid := make([]map[string]any, 0, len(ff.Proxies))
	for i, p := range ff.Proxies {
		name := strings.TrimSpace(fmt.Sprint(p["name"]))
		if name == "" || name == "<nil>" {
			name = fmt.Sprintf("fallback-%d", i+1)
			p["name"] = name
		}
		ptype := strings.ToLower(strings.TrimSpace(fmt.Sprint(p["type"])))
		if ptype == "" || ptype == "<nil>" {
			return nil, fmt.Errorf("proxy[%d] (%s): missing type", i, name)
		}
		if ptype == "direct" || ptype == "reject" {
			return nil, fmt.Errorf("proxy[%d] (%s): type %q is forbidden in cage fallback", i, name, ptype)
		}

		server := strings.TrimSpace(fmt.Sprint(p["server"]))
		if server == "" || server == "<nil>" {
			return nil, fmt.Errorf("proxy[%d] (%s): missing server", i, name)
		}
		if IsForbiddenProxyHost(server) {
			return nil, fmt.Errorf("proxy[%d] (%s): server %q is a forbidden loopback/local address", i, name, server)
		}

		port, ok := extractPort(p["port"])
		if !ok || port < 1 || port > 65535 {
			return nil, fmt.Errorf("proxy[%d] (%s): invalid port %v", i, name, p["port"])
		}
		p["port"] = port
		valid = append(valid, p)
	}

	return valid, nil
}

func IsForbiddenProxyHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.Trim(h, "[]")
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "0.0.0.0" || h == "::" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return true
		}
	}
	return false
}

func extractPort(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case uint64:
		return int(t), true
	case float64:
		return int(t), true
	case string:
		var p int
		if _, err := fmt.Sscanf(strings.TrimSpace(t), "%d", &p); err == nil {
			return p, true
		}
	}
	return 0, false
}

// CheckFallbackPermissions verifies that fallback.yaml exists, is readable, and on Unix has mode 0600 (no group/other access).
func CheckFallbackPermissions(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat fallback config %s: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("fallback path %s is a directory", path)
	}
	if runtime.GOOS != "windows" {
		perm := info.Mode().Perm()
		if perm&0077 != 0 {
			return fmt.Errorf("fallback config %s has overly permissive mode %04o (must be 0600)", path, perm)
		}
	}
	return nil
}

// RenderMihomoConfig builds a strict Fail-Closed Mihomo runtime YAML with zero DIRECT fallback.
func RenderMihomoConfig(cfg Config, proxies []map[string]any) ([]byte, error) {
	if len(proxies) == 0 {
		return nil, errors.New("cannot render mihomo config without proxies")
	}
	names := make([]string, 0, len(proxies))
	for _, p := range proxies {
		names = append(names, fmt.Sprint(p["name"]))
	}

	dohEndpoints := cfg.DoHEndpoints
	if len(dohEndpoints) == 0 {
		dohEndpoints = DefaultConfig().DoHEndpoints
	}

	doc := map[string]any{
		"mixed-port":          cfg.MixedPort,
		"redir-port":          cfg.RedirPort,
		"allow-lan":           false,
		"bind-address":        "127.0.0.1",
		"mode":                "rule",
		"log-level":           "warning",
		"ipv6":                false,
		"external-controller": "",
		// Internal resolver only (no "listen"): it bootstraps proxy server hostnames. The system resolver
		// is cage-netd's DoH forwarder, which itself needs this proxy, so using it would deadlock.
		"dns": map[string]any{
			"enable":                  true,
			"ipv6":                    false,
			"use-hosts":               false,
			"use-system-hosts":        false,
			"default-nameserver":      bootstrapNameservers(dohEndpoints),
			"nameserver":              dohEndpoints,
			"proxy-server-nameserver": dohEndpoints,
		},
		"proxies": proxies,
		"proxy-groups": []map[string]any{
			{
				"name":      "CAGE-PROXY",
				"type":      "url-test",
				"proxies":   names,
				"url":       "https://www.gstatic.com/generate_204",
				"interval":  120,
				"tolerance": 100,
			},
		},
		// ZERO DIRECT rules: every single request must go through CAGE-PROXY or be rejected.
		"rules": []string{
			"IP-CIDR,127.0.0.0/8,REJECT,no-resolve",
			"IP-CIDR,10.0.0.0/8,REJECT,no-resolve",
			"IP-CIDR,172.16.0.0/12,REJECT,no-resolve",
			"IP-CIDR,192.168.0.0/16,REJECT,no-resolve",
			"IP-CIDR,169.254.0.0/16,REJECT,no-resolve",
			"MATCH,CAGE-PROXY",
		},
	}

	return yaml.Marshal(doc)
}

// bootstrapNameservers keeps only IP-literal DoH endpoints, which need no lookup of their own. Without an
// explicit list Mihomo falls back to its built-in plaintext resolvers.
func bootstrapNameservers(endpoints []string) []string {
	var out []string
	for _, ep := range endpoints {
		if u, err := url.Parse(ep); err == nil && net.ParseIP(u.Hostname()) != nil {
			out = append(out, ep)
		}
	}
	if len(out) == 0 {
		return DefaultConfig().DoHEndpoints
	}
	return out
}

// ExtractProxyServers returns unique server hosts and ports from parsed fallback proxies.
type ProxyEndpoint struct {
	Host string
	Port int
}

func ExtractProxyEndpoints(proxies []map[string]any) []ProxyEndpoint {
	seen := make(map[string]struct{})
	out := make([]ProxyEndpoint, 0, len(proxies))
	for _, p := range proxies {
		host := strings.TrimSpace(fmt.Sprint(p["server"]))
		port, ok := extractPort(p["port"])
		if host == "" || !ok {
			continue
		}
		key := fmt.Sprintf("%s:%d", host, port)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ProxyEndpoint{Host: host, Port: port})
	}
	return out
}
