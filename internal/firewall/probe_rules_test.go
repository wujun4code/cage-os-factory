package firewall

import (
	"strings"
	"testing"
)

func TestBuildRuleset_ProbeRulesAreMarkedRootOnlyAndPrecedeDrops(t *testing.T) {
	for _, state := range []State{StateClosed, StateLocal, StateUpstream} {
		opts := Options{State: state, GatewayIP: "192.168.77.1", MgmtBlockPorts: []int{7777, 22, 80}}
		if rules := BuildRuleset(opts); strings.Contains(rules, "meta mark") {
			t.Errorf("%s: probe rules must be absent unless requested:\n%s", state, rules)
		}

		opts.AllowProbe = true
		rules := BuildRuleset(opts)
		probe := "meta skuid 0 meta mark 0x1c0 ip daddr 192.168.77.1 tcp dport { 7777, 22, 80 } accept"
		if !strings.Contains(rules, probe) {
			t.Errorf("%s: missing %q:\n%s", state, probe, rules)
		}
		for _, line := range strings.Split(rules, "\n") {
			if strings.Contains(line, "meta mark") && !strings.Contains(line, "meta skuid 0 ") {
				t.Errorf("%s: probe rule not limited to root: %s", state, line)
			}
		}
		drop := strings.Index(rules, "    ip daddr 192.168.77.1 tcp dport { 7777, 22, 80 } drop")
		if state != StateClosed && (drop < 0 || drop < strings.Index(rules, probe)) {
			t.Errorf("%s: unmarked management traffic must still be dropped after the probe rule:\n%s", state, rules)
		}
	}
}

func TestBuildRuleset_LocalAcceptsTrafficRedirectedToMihomo(t *testing.T) {
	rules := BuildRuleset(Options{State: StateLocal})
	if !strings.Contains(rules, "    ip daddr 127.0.0.0/8 accept\n") {
		t.Errorf("connections redirected to 127.0.0.1 would hit policy drop:\n%s", rules)
	}
}

func TestBuildRuleset_LocalCutsConnectionsOpenedInUpstreamMode(t *testing.T) {
	rules := BuildRuleset(Options{State: StateLocal, AllowSSH: true})
	output := rules[strings.Index(rules, "chain output"):strings.Index(rules, "chain nat_output")]
	if strings.Contains(output, "    ct state established,related accept") {
		t.Errorf("old agent connections would bypass Mihomo and use the router directly:\n%s", output)
	}
	if !strings.Contains(output, "    ct state established,related ct mark 0x1c2 accept\n") {
		t.Errorf("Mihomo's closing connections need their mark rule:\n%s", output)
	}
}
