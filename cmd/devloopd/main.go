package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Scope struct {
	Operator     int64 `json:",omitempty"`
	HookID       int64 `json:",omitempty"`
	Installation int64
	Repository   int64
	Name         string
	Issue        int
	Label        string
}

type Config struct {
	AutoAdvance  *bool                `json:",omitempty"`
	Roles        *rolePolicy          `json:",omitempty"`
	OrcaVerifier *orcaVerifierProfile `json:",omitempty"`
	checkoutHead string
	Backend      string `json:",omitempty"`
	checkpoint   func(string) bool
	resourceHome string
	gateKey      ed25519.PrivateKey
	Verifier     string                 `json:",omitempty"`
	Agents       map[string]string      `json:",omitempty"`
	Provides     []string               `json:",omitempty"`
	Probes       map[string]ProbeConfig `json:",omitempty"`
	EventID      int64                  `json:",omitempty"`
	Scope
	Relay, Workspace, Machine, Agent string
	CLI                              []string
	FixtureAPI                       string
}

var client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func local(host string) bool { return net.ParseIP(host).IsLoopback() }

func validEndpoint(raw string, fixture bool) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Hostname() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && ((local(u.Hostname()) && u.Scheme == "http") || (!fixture && u.Scheme == "https"))
}

func validateConfig(mode string, c Config, state, report string, budget, poll time.Duration, parallel int, listen string) string {
	gates := mode == "gates"
	replay := mode == "replay"
	relayMode := mode == "relay"
	dispatch := mode == "dispatch" || mode == "dispatch-fixture"
	dispatchRelay := relayMode && c.Operator > 0
	if c.Repository <= 0 || c.Label == "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`).MatchString(c.Name) || strings.HasSuffix(c.Name, "/.") || strings.HasSuffix(c.Name, "/..") || state == "" {
		return "invalid scope, state, mode or consumer credential"
	}
	if !dispatch && !dispatchRelay && (c.Issue <= 0 || c.Operator != 0) {
		return "invalid scope, state, mode or consumer credential"
	}
	if c.AutoAdvance != nil && *c.AutoAdvance && (!dispatch || c.Backend != "orca") {
		return "AutoAdvance requires direct Orca dispatch"
	}
	if c.Backend != "" && c.Backend != "orca" {
		return "unknown execution backend"
	}
	liveFixture := mode == "dispatch-fixture" && c.Backend == "orca" && os.Getenv("DEVLOOP_ORCA_CANCEL_SMOKE") == "1" && c.Relay == "" && validEndpoint(c.FixtureAPI, true)
	if c.Roles != nil && (!gates || c.Backend != "orca" || c.OrcaVerifier == nil || !c.Roles.configured()) {
		return "invalid role policy"
	}
	if c.OrcaVerifier != nil {
		v := c.OrcaVerifier
		if !gates || !filepath.IsAbs(v.CLI) || v.Workspace == "" || v.Workspace == c.Workspace || c.Verifier == "" || c.Verifier == c.Agent || c.agentForTier("verifier") != c.Verifier || os.Getenv("DEVLOOP_LEGACY_SESSION") != "" || os.Getenv("DEVLOOP_LEGACY_TURN") != "" {
			return "invalid isolated Orca verifier"
		}
	}
	if c.Backend == "orca" {
		managed := gates && c.OrcaVerifier != nil
		if (!managed && !liveFixture && mode != "dispatch" && mode != "orca-smoke") || (!managed && c.Verifier != "") || c.Relay != "" || (!liveFixture && c.FixtureAPI != "") || c.Machine != "local" || c.Workspace == "" || c.Agent == "" || len(c.CLI) != 1 || !filepath.IsAbs(c.CLI[0]) || report == "" || budget <= 0 || poll <= 0 {
			return "invalid local Orca profile"
		}
	}
	if mode == "orca-smoke" {
		if c.Backend != "orca" || c.EventID != 0 || c.Installation != 0 || c.HookID != 0 {
			return "invalid Orca smoke profile"
		}
		return ""
	}
	if dispatch {
		if c.Operator <= 0 || c.Issue < 0 || (c.Issue > 0 && c.Backend != "orca") || c.Label != "devloop" || c.Installation != 0 || c.EventID != 0 {
			return "invalid dispatch scope"
		}
		hasRelay := c.Relay != ""
		hasHook := c.HookID > 0
		if hasRelay != hasHook {
			return "invalid dispatch scope"
		}
		if hasRelay && mode == "dispatch" && !strings.HasPrefix(c.Relay, "https://") {
			return "invalid dispatch scope"
		}
		if hasRelay && len(os.Getenv("DEVLOOP_CONSUMER")) < 32 {
			return "select one installation or repository hook and a consumer credential"
		}
	}
	if dispatchRelay {
		if c.HookID <= 0 || c.Installation != 0 || c.Issue != 0 || c.Label != "devloop" || c.EventID != 0 {
			return "invalid dispatch scope"
		}
	}
	if gates || c.Verifier != "" {
		verifier := c.agentForTier("verifier")
		if (!gates && mode != "dispatch") || verifier == "" || verifier == c.Agent || c.FixtureAPI != "" || os.Getenv("DEVLOOP_GATE_KEY") == "" {
			return "select a distinct read-only verifier and signing key"
		}
		for tier, id := range c.Agents {
			if tier != "verifier" && id == verifier {
				return "select a distinct read-only verifier and signing key"
			}
		}
	}
	for name, probe := range c.Probes {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(probe.Check) == "" || probe.TimeoutSec < 0 {
			return "invalid capability probe"
		}
	}
	if gates {
		if c.EventID != 0 || c.Installation != 0 || c.HookID != 0 || c.Relay != "" {
			return "gates requires one local issue profile"
		}
	} else if replay {
		if c.EventID <= 0 || c.HookID != 0 || c.Installation != 0 || c.Relay != "" || c.FixtureAPI != "" || os.Getenv("DEVLOOP_GITHUB") != "" {
			return "replay requires one public event and no relay or GitHub credential"
		}
	} else if !dispatch {
		app := c.Installation > 0 && c.HookID == 0
		hook := c.HookID > 0 && c.Installation == 0
		if c.EventID != 0 || (!app && !hook) || len(os.Getenv("DEVLOOP_CONSUMER")) < 32 {
			return "select one installation or repository hook and a consumer credential"
		}
	}
	if relayMode {
		host, _, e := net.SplitHostPort(listen)
		if e != nil || !local(host) || os.Getenv("DEVLOOP_WEBHOOK") == "" || c.Relay != "" || len(c.CLI) > 0 || c.FixtureAPI != "" {
			return "invalid relay profile"
		}
		return ""
	}
	fixture := mode == "fixture" || mode == "dispatch-fixture"
	if !gates && !replay && !fixture && !dispatch && mode != "live" {
		return "invalid worker profile"
	}
	needRelay := !gates && !replay && (!dispatch || c.Relay != "")
	if (needRelay && !validEndpoint(c.Relay, fixture)) || c.Workspace == "" || c.Agent == "" || c.Machine == "" || len(c.CLI) == 0 || !filepath.IsAbs(c.CLI[0]) || report == "" || budget <= 0 || poll <= 0 {
		return "invalid worker profile"
	}
	if fixture {
		if !validEndpoint(c.FixtureAPI, true) || os.Getenv("DEVLOOP_GITHUB") != "" || (!liveFixture && filepath.Base(c.CLI[0]) != "fake-lody") {
			return "fixture requires isolated loopback services and fake-lody"
		}
	} else if c.FixtureAPI != "" || (c.Installation > 0 && os.Getenv("DEVLOOP_GITHUB") == "") || os.Getenv("LODY_SESSION_ID") != "" {
		return "live requires GitHub read access and a standalone environment"
	}
	if dispatch && parallel < 1 {
		return "max-parallel must be positive"
	}
	return ""
}

func main() {
	config := flag.String("config", "", "JSON profile")
	state := flag.String("state", "", "private SQLite file")
	listen := flag.String("listen", "127.0.0.1:8765", "relay loopback address")
	report := flag.String("report", "", "worker receipt path")
	budget := flag.Duration("budget", 8*time.Hour, "worker wait limit")
	parallel := flag.Int("max-parallel", 4, "maximum concurrent issue admissions")
	poll := flag.Duration("poll", 60*time.Second, "worker interval")
	source := flag.String("source", "sqlite", "ui data source: sqlite or fixture")
	fixtureFile := flag.String("fixture-file", "", "optional fixture JSON file for ui mode")
	staticDir := flag.String("static", "", "built web/dist static directory for ui mode")
	authMode := flag.String("auth", "dev-otp", "ui auth mode: dev-otp or cf-access")
	allowTestOverride := flag.Bool("allow-test-override", false, "enable loopback /api/v1/__test__/datasource override")
	deviceFile := flag.String("device", "", "device credentials JSON file for sync mode")
	syncOnce := flag.Bool("once", false, "run one sync push cycle and exit (sync mode)")
	stop := flag.Int("stop-issue", 0, "stop one withdrawn dispatch and exit")
	flag.Parse()
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "stop-issue" && (*stop <= 0 || (flag.Arg(0) != "dispatch" && flag.Arg(0) != "dispatch-fixture")) {
			fmt.Fprintln(os.Stderr, "invalid stop target")
			os.Exit(2)
		}
	})
	fail := func(reason string) { fmt.Fprintln(os.Stderr, reason); os.Exit(2) }
	mode := flag.Arg(0)
	if mode == "orca-role" {
		if flag.NArg() != 1 || serveRole(*config, *state) != nil {
			fail("role unavailable")
		}
		return
	}
	if mode == "sync" {
		if flag.NArg() != 1 {
			fail("invalid sync arguments")
		}
		syncInterval := *poll
		if syncInterval == 60*time.Second {
			syncInterval = 3 * time.Second
		}
		if err := runSyncLoop(*deviceFile, *state, *report, *config, *parallel, syncInterval, *syncOnce); err != nil {
			fail(err.Error())
		}
		return
	}
	if mode == "ui" {
		if flag.NArg() != 1 {
			fail("invalid ui arguments")
		}
		if err := runUIServer(*listen, *state, *report, *config, *source, *fixtureFile, *staticDir, *authMode, *allowTestOverride); err != nil {
			fail(err.Error())
		}
		return
	}
	raw, err := os.ReadFile(*config)
	gates := mode == "gates"
	dispatch := mode == "dispatch" || mode == "dispatch-fixture"
	var c Config
	if err != nil || json.Unmarshal(raw, &c) != nil || flag.NArg() != 1 {
		fail("invalid scope, state, mode or consumer credential")
	}
	if c.Roles != nil && !c.Roles.installed(*config, os.Geteuid()) {
		fail("unprotected role deployment")
	}
	if reason := validateConfig(mode, c, *state, *report, *budget, *poll, *parallel, *listen); reason != "" {
		fail(reason)
	}
	if gates || c.Verifier != "" {
		if err := c.loadKey(); err != nil {
			fail(err.Error())
		}
	}
	path, err := filepath.Abs(*state)
	if err != nil {
		fail("invalid state path")
	}
	if mode != "relay" {
		reportPath, reportErr := filepath.Abs(*report)
		configPath, configErr := filepath.Abs(*config)
		c.resourceHome = filepath.Dir(configPath)
		if reportErr != nil || configErr != nil || reportPath == path || reportPath == configPath || filepath.Ext(reportPath) != ".json" {
			fail("use a distinct JSON report path")
		}
	}
	if *stop > 0 {
		uri := url.URL{Scheme: "file", Path: path}
		db, err := sql.Open("sqlite", uri.String()+"?mode=rw&_pragma=busy_timeout(5000)")
		if err != nil {
			fail("storage unavailable")
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), min(*budget, 90*time.Second))
		defer cancel()
		if err := stopIssue(ctx, db, c, *report, *stop, nil); err != nil {
			fail(err.Error())
		}
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		fail("cannot open state")
	}
	f.Close()
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		fail("storage unavailable")
	}
	db.SetMaxOpenConns(1)
	profile := c
	if c.Roles != nil {
		// The candidate becomes known only after Gate 2. Bind it separately
		// once the App confirms the exact review scope.
		roles := *c.Roles
		roles.PR, roles.CheckRevision, roles.Head, roles.Base, roles.Gate2 = 0, 0, "", "", ""
		profile.Roles = &roles
	}
	identity, _ := json.Marshal([]any{mode, profile})
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS profile(id INTEGER PRIMARY KEY, identity TEXT); INSERT OR IGNORE INTO profile VALUES(1,?)", string(identity))
	var saved string
	if err != nil || db.QueryRow("SELECT identity FROM profile WHERE id=1").Scan(&saved) != nil {
		fail("state unavailable or profile changed")
	}
	if saved != string(identity) {
		migrated := false
		if dispatch && c.Label == "devloop" {
			legacy := c
			legacy.Label = "devloop-dispatch"
			legacyID, _ := json.Marshal([]any{mode, legacy})
			if saved == string(legacyID) {
				if _, err = db.Exec("UPDATE profile SET identity=? WHERE id=1", string(identity)); err == nil {
					migrated = true
				}
			}
		}
		if !migrated {
			fail("state unavailable or profile changed")
		}
	}
	if mode == "relay" {
		if serve(db, c.Scope, *listen) != nil {
			fail("relay stopped")
		}
		return
	}
	var code int
	if gates {
		code = gateLoop(db, c, *report, *budget, *poll)
	} else if dispatch {
		code = dispatchLoop(db, c, *report, *budget, *poll, *parallel)
	} else {
		code = run(db, c, mode, *report, *budget, *poll)
	}
	db.Close()
	os.Exit(code)
}
