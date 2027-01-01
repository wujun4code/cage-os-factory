package config

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestValidateFallbackData_ValidAndLoopbackRejected(t *testing.T) {
	validYAML := `
proxies:
  - name: jp-anytls
    type: anytls
    server: 203.0.113.10
    port: 443
    password: secret
`
	nodes, err := ValidateFallbackData([]byte(validYAML))
	if err != nil {
		t.Fatalf("expected valid fallback, got error: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}

	// Loopback addresses must be strictly rejected
	badHosts := []string{"127.0.0.1", "localhost", "::1", "0.0.0.0", "127.0.0.2"}
	for _, h := range badHosts {
		raw := "proxies:\n  - name: bad\n    type: socks5\n    server: " + h + "\n    port: 7890\n"
		if _, err := ValidateFallbackData([]byte(raw)); err == nil {
			t.Errorf("expected loopback host %q to be rejected", h)
		}
	}

	// DIRECT proxy type must be rejected
	directYAML := "proxies:\n  - name: bypass\n    type: direct\n    server: 1.2.3.4\n    port: 443\n"
	if _, err := ValidateFallbackData([]byte(directYAML)); err == nil {
		t.Errorf("expected direct proxy type to be rejected")
	}

	// Empty config must be rejected
	if _, err := ValidateFallbackData([]byte("proxies: []\n")); err == nil {
		t.Errorf("expected empty proxies to be rejected")
	}
}

func TestRenderMihomoConfig_ZeroDirectFallback(t *testing.T) {
	cfg := DefaultConfig()
	nodes, err := ValidateFallbackData([]byte(`
proxies:
  - name: sg-vless
    type: vless
    server: edge.example.net
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
`))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	rendered, err := RenderMihomoConfig(cfg, nodes)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	text := string(rendered)
	if strings.Contains(strings.ToUpper(text), ",DIRECT") {
		t.Fatalf("rendered mihomo config must NEVER contain DIRECT rule:\n%s", text)
	}
	if !strings.Contains(text, "MATCH,CAGE-PROXY") {
		t.Fatalf("expected MATCH,CAGE-PROXY rule in rendered config:\n%s", text)
	}
	if !strings.Contains(text, "ipv6: false") {
		t.Fatalf("expected ipv6: false in rendered config:\n%s", text)
	}
}

func TestDefaultConfig_DynamicMgmtProbeTarget(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.MgmtProbeTarget != "auto" {
		t.Fatalf("expected default MgmtProbeTarget=\"auto\", got %q", cfg.MgmtProbeTarget)
	}
	if strings.Contains(cfg.MgmtProbeTarget, "192.168.10.1") {
		t.Fatalf("default MgmtProbeTarget must not hardcode 192.168.10.1")
	}
	ports := cfg.EffectiveMgmtProbePorts()
	if len(ports) != 3 || ports[0] != 7777 || ports[1] != 22 || ports[2] != 80 {
		t.Fatalf("expected default management ports [7777 22 80], got %v", ports)
	}
}

func TestRenderMihomoConfig_BootstrapsProxyHostnamesWithoutSystemDNS(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DoHEndpoints = []string{"https://dns.example/dns-query", "https://1.1.1.1/dns-query"}
	rendered, err := RenderMihomoConfig(cfg, []map[string]any{{"name": "n", "type": "ss", "server": "edge.example.net", "port": 443}})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		DNS   map[string]any `yaml:"dns"`
		Rules []string       `yaml:"rules"`
	}
	if err := yaml.Unmarshal(rendered, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.DNS["enable"] != true || doc.DNS["listen"] != nil {
		t.Fatalf("expected an internal-only resolver, got %v", doc.DNS)
	}
	if got := fmt.Sprint(doc.DNS["proxy-server-nameserver"]); got != fmt.Sprint(cfg.DoHEndpoints) {
		t.Errorf("proxy-server-nameserver = %s", got)
	}
	if got := fmt.Sprint(doc.DNS["default-nameserver"]); got != "[https://1.1.1.1/dns-query]" {
		t.Errorf("default-nameserver must be IP-literal DoH only, got %s", got)
	}
	// Offline start: no rule may need GeoIP.dat or GeoSite.dat.
	for _, r := range doc.Rules {
		if strings.HasPrefix(r, "GEO") || strings.HasPrefix(r, "RULE-SET") {
			t.Errorf("rule %q needs external data", r)
		}
	}
}
