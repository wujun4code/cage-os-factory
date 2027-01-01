package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/config"
)

// GeoInfo describes the resolved exit IP and geolocation metadata.
type GeoInfo struct {
	IP          string `json:"ip"`
	CountryCode string `json:"country_code"`
	CountryName string `json:"country_name,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
	Timezone    string `json:"timezone"`
	Org         string `json:"org,omitempty"`
	Source      string `json:"source"`
}

// Profile is the computed OS identity (timezone + regional locale habits).
type Profile struct {
	Policy        config.IdentityPolicy `json:"policy"`
	CountryCode   string                `json:"country_code"`
	Timezone      string                `json:"timezone"`
	Lang          string                `json:"lang"`
	LCMessages    string                `json:"lc_messages"`
	LCTime        string                `json:"lc_time"`
	LCMonetary    string                `json:"lc_monetary"`
	LCMeasurement string                `json:"lc_measurement"`
	LCPaper       string                `json:"lc_paper"`
	LCNumeric     string                `json:"lc_numeric"`
}

type countryPreset struct {
	Timezone string
	Locale   string
}

var countryPresets = map[string]countryPreset{
	"US": {Timezone: "America/Los_Angeles", Locale: "en_US.UTF-8"},
	"JP": {Timezone: "Asia/Tokyo", Locale: "ja_JP.UTF-8"},
	"SG": {Timezone: "Asia/Singapore", Locale: "en_SG.UTF-8"},
	"GB": {Timezone: "Europe/London", Locale: "en_GB.UTF-8"},
	"UK": {Timezone: "Europe/London", Locale: "en_GB.UTF-8"},
	"DE": {Timezone: "Europe/Berlin", Locale: "de_DE.UTF-8"},
	"FR": {Timezone: "Europe/Paris", Locale: "fr_FR.UTF-8"},
	"HK": {Timezone: "Asia/Hong_Kong", Locale: "zh_HK.UTF-8"},
	"TW": {Timezone: "Asia/Taipei", Locale: "zh_TW.UTF-8"},
	"KR": {Timezone: "Asia/Seoul", Locale: "ko_KR.UTF-8"},
	"CA": {Timezone: "America/Toronto", Locale: "en_CA.UTF-8"},
	"AU": {Timezone: "Australia/Sydney", Locale: "en_AU.UTF-8"},
	"NZ": {Timezone: "Pacific/Auckland", Locale: "en_NZ.UTF-8"},
	"NL": {Timezone: "Europe/Amsterdam", Locale: "nl_NL.UTF-8"},
	"SE": {Timezone: "Europe/Stockholm", Locale: "sv_SE.UTF-8"},
	"CH": {Timezone: "Europe/Zurich", Locale: "de_CH.UTF-8"},
	"IE": {Timezone: "Europe/Dublin", Locale: "en_IE.UTF-8"},
	"FI": {Timezone: "Europe/Helsinki", Locale: "fi_FI.UTF-8"},
	"ES": {Timezone: "Europe/Madrid", Locale: "es_ES.UTF-8"},
	"IT": {Timezone: "Europe/Rome", Locale: "it_IT.UTF-8"},
	"PL": {Timezone: "Europe/Warsaw", Locale: "pl_PL.UTF-8"},
	"IN": {Timezone: "Asia/Kolkata", Locale: "en_IN.UTF-8"},
	"BR": {Timezone: "America/Sao_Paulo", Locale: "pt_BR.UTF-8"},
}

// ComputeProfile derives the exact timezone and LC_* settings for the resolved exit GeoInfo and policy.
func ComputeProfile(geo GeoInfo, policy config.IdentityPolicy) Profile {
	cc := strings.ToUpper(strings.TrimSpace(geo.CountryCode))
	preset, ok := countryPresets[cc]
	if !ok {
		preset = countryPreset{
			Timezone: "UTC",
			Locale:   "en_US.UTF-8",
		}
	}

	tz := strings.TrimSpace(geo.Timezone)
	if tz == "" {
		tz = preset.Timezone
	}
	regionalLocale := preset.Locale

	if policy == config.PolicyFollowExitFull {
		return Profile{
			Policy:        policy,
			CountryCode:   cc,
			Timezone:      tz,
			Lang:          regionalLocale,
			LCMessages:    regionalLocale,
			LCTime:        regionalLocale,
			LCMonetary:    regionalLocale,
			LCMeasurement: regionalLocale,
			LCPaper:       regionalLocale,
			LCNumeric:     regionalLocale,
		}
	}

	// Default: PolicyEnUSExitLocale — keep UI/messages in English while aligning timezone & regional habits to exit country.
	return Profile{
		Policy:        config.PolicyEnUSExitLocale,
		CountryCode:   cc,
		Timezone:      tz,
		Lang:          "en_US.UTF-8",
		LCMessages:    "en_US.UTF-8",
		LCTime:        regionalLocale,
		LCMonetary:    regionalLocale,
		LCMeasurement: regionalLocale,
		LCPaper:       regionalLocale,
		LCNumeric:     regionalLocale,
	}
}

func RenderDefaultLocale(p Profile) string {
	return fmt.Sprintf(
		"# Managed by cage-netd (exit=%s policy=%s)\nLANG=%s\nLC_MESSAGES=%s\nLC_TIME=%s\nLC_MONETARY=%s\nLC_MEASUREMENT=%s\nLC_PAPER=%s\nLC_NUMERIC=%s\n",
		p.CountryCode, p.Policy,
		p.Lang, p.LCMessages, p.LCTime, p.LCMonetary, p.LCMeasurement, p.LCPaper, p.LCNumeric,
	)
}

func RenderProfileScript(p Profile) string {
	return fmt.Sprintf(
		"# Managed by cage-netd (exit=%s policy=%s)\nexport TZ=%q\nexport LANG=%q\nexport LC_MESSAGES=%q\nexport LC_TIME=%q\nexport LC_MONETARY=%q\nexport LC_MEASUREMENT=%q\nexport LC_PAPER=%q\nexport LC_NUMERIC=%q\n",
		p.CountryCode, p.Policy,
		p.Timezone, p.Lang, p.LCMessages, p.LCTime, p.LCMonetary, p.LCMeasurement, p.LCPaper, p.LCNumeric,
	)
}

// GeoSource describes a single JSON GeoIP endpoint.
type GeoSource struct {
	Name  string
	URL   string
	Parse func(body []byte) (GeoInfo, error)
}

func DefaultGeoSources() []GeoSource {
	return []GeoSource{
		{
			Name: "ipinfo.io",
			URL:  "https://ipinfo.io/json",
			Parse: func(body []byte) (GeoInfo, error) {
				var r struct {
					IP       string `json:"ip"`
					Country  string `json:"country"`
					Region   string `json:"region"`
					City     string `json:"city"`
					Timezone string `json:"timezone"`
					Org      string `json:"org"`
				}
				if err := json.Unmarshal(body, &r); err != nil {
					return GeoInfo{}, err
				}
				if r.IP == "" || r.Country == "" {
					return GeoInfo{}, errors.New("incomplete ipinfo response")
				}
				return GeoInfo{
					IP:          r.IP,
					CountryCode: strings.ToUpper(r.Country),
					Region:      r.Region,
					City:        r.City,
					Timezone:    r.Timezone,
					Org:         r.Org,
					Source:      "ipinfo.io",
				}, nil
			},
		},
		{
			Name: "ipapi.co",
			URL:  "https://ipapi.co/json/",
			Parse: func(body []byte) (GeoInfo, error) {
				var r struct {
					IP          string `json:"ip"`
					CountryCode string `json:"country_code"`
					CountryName string `json:"country_name"`
					Region      string `json:"region"`
					City        string `json:"city"`
					Timezone    string `json:"timezone"`
					Org         string `json:"org"`
					Error       bool   `json:"error"`
				}
				if err := json.Unmarshal(body, &r); err != nil {
					return GeoInfo{}, err
				}
				if r.Error || r.IP == "" || r.CountryCode == "" {
					return GeoInfo{}, errors.New("incomplete ipapi.co response")
				}
				return GeoInfo{
					IP:          r.IP,
					CountryCode: strings.ToUpper(r.CountryCode),
					CountryName: r.CountryName,
					Region:      r.Region,
					City:        r.City,
					Timezone:    r.Timezone,
					Org:         r.Org,
					Source:      "ipapi.co",
				}, nil
			},
		},
		{
			Name: "ip-api.com",
			URL:  "http://ip-api.com/json/?fields=status,country,countryCode,regionName,city,timezone,org,query",
			Parse: func(body []byte) (GeoInfo, error) {
				var r struct {
					Status      string `json:"status"`
					Country     string `json:"country"`
					CountryCode string `json:"countryCode"`
					RegionName  string `json:"regionName"`
					City        string `json:"city"`
					Timezone    string `json:"timezone"`
					Org         string `json:"org"`
					Query       string `json:"query"`
				}
				if err := json.Unmarshal(body, &r); err != nil {
					return GeoInfo{}, err
				}
				if r.Status != "success" || r.Query == "" || r.CountryCode == "" {
					return GeoInfo{}, errors.New("incomplete ip-api.com response")
				}
				return GeoInfo{
					IP:          r.Query,
					CountryCode: strings.ToUpper(r.CountryCode),
					CountryName: r.Country,
					Region:      r.RegionName,
					City:        r.City,
					Timezone:    r.Timezone,
					Org:         r.Org,
					Source:      "ip-api.com",
				}, nil
			},
		},
	}
}

// LookupIP geolocates a specific address rather than the caller's own exit.
func LookupIP(ctx context.Context, client *http.Client, ip string) (GeoInfo, error) {
	urls := map[string]string{
		"ipinfo.io": "https://ipinfo.io/" + url.PathEscape(ip) + "/json",
		"ipapi.co":  "https://ipapi.co/" + url.PathEscape(ip) + "/json/",
	}
	var sources []GeoSource
	for _, src := range DefaultGeoSources() {
		if u, ok := urls[src.Name]; ok {
			src.URL = u
			sources = append(sources, src)
		}
	}
	geo, err := (&Resolver{Sources: sources}).ResolveWithClient(ctx, client)
	if err != nil {
		return GeoInfo{}, err
	}
	if geo.IP != ip {
		return GeoInfo{}, fmt.Errorf("geoip answered for %s instead of %s", geo.IP, ip)
	}
	return geo, nil
}

// Resolver queries GeoIP endpoints over the active egress path.
type Resolver struct {
	Sources []GeoSource
}

func NewResolver() *Resolver {
	return &Resolver{Sources: DefaultGeoSources()}
}

func (r *Resolver) Resolve(ctx context.Context, proxyURL string) (GeoInfo, error) {
	tr := &http.Transport{
		TLSHandshakeTimeout: 8 * time.Second,
	}
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return GeoInfo{}, fmt.Errorf("parse proxy url: %w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
	}
	return r.ResolveWithClient(ctx, client)
}

func (r *Resolver) ResolveWithClient(ctx context.Context, client *http.Client) (GeoInfo, error) {
	sources := r.Sources
	if len(sources) == 0 {
		sources = DefaultGeoSources()
	}
	var errs []string
	for _, src := range sources {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", src.Name, err))
			continue
		}
		req.Header.Set("User-Agent", "cage-netd/1.0")
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", src.Name, err))
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		_ = resp.Body.Close()
		if readErr != nil {
			errs = append(errs, fmt.Sprintf("%s: read: %v", src.Name, readErr))
			continue
		}
		if resp.StatusCode != http.StatusOK {
			errs = append(errs, fmt.Sprintf("%s: status %d", src.Name, resp.StatusCode))
			continue
		}
		geo, parseErr := src.Parse(body)
		if parseErr != nil {
			errs = append(errs, fmt.Sprintf("%s: parse: %v", src.Name, parseErr))
			continue
		}
		return geo, nil
	}
	return GeoInfo{}, fmt.Errorf("all geoip sources failed: %s", strings.Join(errs, "; "))
}

// Applier applies a computed identity Profile to the host OS.
type Applier interface {
	Apply(ctx context.Context, profile Profile) error
}

type SystemApplier struct {
	DefaultLocalePath string
	ProfileScriptPath string
	SetTimezone       func(ctx context.Context, tz string) error
	SkipLocaleGen     bool
}

func NewSystemApplier() *SystemApplier {
	return &SystemApplier{
		DefaultLocalePath: "/etc/default/locale",
		ProfileScriptPath: "/etc/profile.d/cage-locale.sh",
	}
}

func (a *SystemApplier) Apply(ctx context.Context, profile Profile) error {
	if profile.Timezone != "" {
		if a.SetTimezone != nil {
			if err := a.SetTimezone(ctx, profile.Timezone); err != nil {
				return err
			}
		} else if _, err := exec.LookPath("timedatectl"); err == nil {
			cmd := exec.CommandContext(ctx, "timedatectl", "set-timezone", profile.Timezone)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("timedatectl set-timezone %s failed: %w: %s", profile.Timezone, err, strings.TrimSpace(string(out)))
			}
		}
	}

	// Best-effort ensure target locale is generated when locale-gen exists.
	if !a.SkipLocaleGen {
		if _, err := exec.LookPath("locale-gen"); err == nil && profile.LCTime != "" && profile.LCTime != "en_US.UTF-8" {
			_ = exec.CommandContext(ctx, "locale-gen", profile.LCTime).Run()
		}
	}

	if a.DefaultLocalePath != "" {
		if err := os.MkdirAll(filepath.Dir(a.DefaultLocalePath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(a.DefaultLocalePath, []byte(RenderDefaultLocale(profile)), 0644); err != nil {
			return fmt.Errorf("write %s: %w", a.DefaultLocalePath, err)
		}
	}

	if a.ProfileScriptPath != "" {
		if err := os.MkdirAll(filepath.Dir(a.ProfileScriptPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(a.ProfileScriptPath, []byte(RenderProfileScript(profile)), 0644); err != nil {
			return fmt.Errorf("write %s: %w", a.ProfileScriptPath, err)
		}
	}

	return nil
}
