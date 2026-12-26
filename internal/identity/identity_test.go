package identity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/config"
)

func TestComputeProfile_BothPolicies(t *testing.T) {
	geoJP := GeoInfo{
		IP:          "198.51.100.22",
		CountryCode: "JP",
		Timezone:    "Asia/Tokyo",
		Source:      "ipinfo.io",
	}

	pEn := ComputeProfile(geoJP, config.PolicyEnUSExitLocale)
	if pEn.Lang != "en_US.UTF-8" || pEn.LCMessages != "en_US.UTF-8" {
		t.Fatalf("expected en_US UI for en_US_exit_locale, got %+v", pEn)
	}
	if pEn.Timezone != "Asia/Tokyo" || pEn.LCTime != "ja_JP.UTF-8" || pEn.LCMonetary != "ja_JP.UTF-8" {
		t.Fatalf("expected JP regional habits & Asia/Tokyo, got %+v", pEn)
	}

	pFull := ComputeProfile(geoJP, config.PolicyFollowExitFull)
	if pFull.Lang != "ja_JP.UTF-8" || pFull.LCMessages != "ja_JP.UTF-8" || pFull.LCPaper != "ja_JP.UTF-8" {
		t.Fatalf("expected full ja_JP locale, got %+v", pFull)
	}
}

func TestResolver_MultiSourceFailover(t *testing.T) {
	s1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer s1.Close()

	s2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.55","country_code":"SG","timezone":"Asia/Singapore","city":"Singapore"}`))
	}))
	defer s2.Close()

	defaults := DefaultGeoSources()
	defaults[0].URL = s1.URL
	defaults[1].URL = s2.URL
	res := &Resolver{Sources: defaults[:2]}

	geo, err := res.ResolveWithClient(context.Background(), http.DefaultClient)
	if err != nil {
		t.Fatalf("expected failover to s2, got err: %v", err)
	}
	if geo.IP != "203.0.113.55" || geo.CountryCode != "SG" || geo.Timezone != "Asia/Singapore" {
		t.Fatalf("unexpected geo: %+v", geo)
	}
}

func TestSystemApplier_WritesLocaleFiles(t *testing.T) {
	tmp := t.TempDir()
	var appliedTZ string
	applier := &SystemApplier{
		DefaultLocalePath: filepath.Join(tmp, "locale"),
		ProfileScriptPath: filepath.Join(tmp, "cage-locale.sh"),
		SkipLocaleGen:     true,
		SetTimezone: func(_ context.Context, tz string) error {
			appliedTZ = tz
			return nil
		},
	}
	prof := ComputeProfile(GeoInfo{IP: "203.0.113.1", CountryCode: "DE", Timezone: "Europe/Berlin"}, config.PolicyEnUSExitLocale)
	if err := applier.Apply(context.Background(), prof); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if appliedTZ != "Europe/Berlin" {
		t.Fatalf("expected timezone Europe/Berlin, got %q", appliedTZ)
	}
	defBytes, err := os.ReadFile(applier.DefaultLocalePath)
	if err != nil {
		t.Fatalf("read locale file: %v", err)
	}
	if !strings.Contains(string(defBytes), "LC_TIME=de_DE.UTF-8") || !strings.Contains(string(defBytes), "LANG=en_US.UTF-8") {
		t.Fatalf("unexpected /etc/default/locale:\n%s", string(defBytes))
	}
	shBytes, err := os.ReadFile(applier.ProfileScriptPath)
	if err != nil {
		t.Fatalf("read profile script: %v", err)
	}
	if !strings.Contains(string(shBytes), `export TZ="Europe/Berlin"`) {
		t.Fatalf("unexpected profile script:\n%s", string(shBytes))
	}
}
