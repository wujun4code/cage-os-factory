package gate

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/firewall"
)

// stateFWExec records what state.json said at the moment each ruleset took effect.
type stateFWExec struct {
	mockFWExec
	statePath string
	atApply   []Status
}

func (m *stateFWExec) ApplyRuleset(ctx context.Context, ruleset string) error {
	var st Status
	raw, _ := os.ReadFile(m.statePath)
	_ = json.Unmarshal(raw, &st)
	m.atApply = append(m.atApply, st)
	return m.mockFWExec.ApplyRuleset(ctx, ruleset)
}

func TestGuardUpstream_ClosesAsSoonAsRouterStopsCaging(t *testing.T) {
	for name, change := range map[string]func(*mockProbeEnv){
		"management port answers": func(e *mockProbeEnv) { e.exposedAddrs = map[string]bool{"192.168.77.1:80": true} },
		"different gateway": func(e *mockProbeEnv) {
			e.gw, e.exposedAddrs = "192.168.1.1", map[string]bool{"192.168.1.1:80": true}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := &mockProbeEnv{gw: "192.168.77.1", upstreamOK: true}
			eng, fw, _, _ := newLabEngine(t, env)
			if _, err := eng.Reconcile(context.Background()); err != nil {
				t.Fatal(err)
			}
			if eng.GuardUpstream(context.Background()) || eng.Status().GateState != GateOpen {
				t.Fatal("a healthy Cage router must keep its gate open")
			}

			change(env)
			fw.history = nil
			if !eng.GuardUpstream(context.Background()) {
				t.Fatal("guard missed the change")
			}
			if st := eng.Status(); st.GateState != GateClosed || strings.Contains(fw.lastRules, agentDirectRule) {
				t.Fatalf("gate must be closed at once, got %+v", st)
			}

			st, err := eng.Reconcile(context.Background())
			if err != nil || st.ActiveBackend != BackendLocal {
				t.Fatalf("expected local fallback, got %+v (%v)", st, err)
			}
			for i, rules := range fw.history {
				if strings.Contains(rules, agentDirectRule) {
					t.Fatalf("ruleset %d let agent traffic out through the un-caged router:\n%s", i, rules)
				}
			}
			if eng.GuardUpstream(context.Background()) {
				t.Fatal("guard must not touch a local gate")
			}
		})
	}
}

func TestStatusFile_NeverSaysClosedWhileTrafficIsAllowed(t *testing.T) {
	env := &mockProbeEnv{gw: "192.168.77.1", upstreamOK: true}
	eng, _, _, _ := newLabEngine(t, env)
	fw := &stateFWExec{statePath: eng.cfg.StatePath}
	eng.deps.Firewall = firewall.NewManager(fw)

	for _, exposed := range []map[string]bool{nil, {"192.168.77.1:7777": true}, nil} {
		env.exposedAddrs = exposed
		if _, err := eng.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sawLocal, sawUpstream := false, false
	for i, rules := range fw.history {
		local, upstream := strings.Contains(rules, "chain nat_output"), strings.Contains(rules, agentDirectRule)
		sawLocal, sawUpstream = sawLocal || local, sawUpstream || upstream
		if st := fw.atApply[i]; (local || upstream) && (st.GateState == GateClosed || st.ActiveBackend == BackendNone) {
			t.Fatalf("ruleset %d allows traffic while state.json says %s/%s", i, st.ActiveBackend, st.GateState)
		}
	}
	if !sawLocal || !sawUpstream {
		t.Fatal("test did not exercise both backends")
	}
}

func TestStatusFile_ReportsLocalServices(t *testing.T) {
	env := &mockProbeEnv{gw: "192.168.77.1", upstreamOK: true, exposedAddrs: map[string]bool{"192.168.77.1:7777": true}}
	eng, _, _, _ := newLabEngine(t, env)
	for _, want := range []bool{true, false} {
		if _, err := eng.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		var st Status
		raw, err := os.ReadFile(eng.cfg.StatePath)
		if err != nil || json.Unmarshal(raw, &st) != nil {
			t.Fatalf("read state: %v", err)
		}
		if st.MihomoRunning != want || st.DoHRunning != want {
			t.Fatalf("backend %s: mihomo=%v doh=%v, want %v", st.ActiveBackend, st.MihomoRunning, st.DoHRunning, want)
		}
		env.exposedAddrs = nil // router enters Cage mode
	}
}
