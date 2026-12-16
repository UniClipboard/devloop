package main

import (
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
	gateKey  ed25519.PrivateKey
	Verifier string `json:",omitempty"`
	EventID  int64  `json:",omitempty"`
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
	flag.Parse()
	fail := func(reason string) { fmt.Fprintln(os.Stderr, reason); os.Exit(2) }
	mode := flag.Arg(0)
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
	replay := mode == "replay"
	dispatch := mode == "dispatch" || mode == "dispatch-fixture"
	var c Config
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Repository <= 0 || (!dispatch && (c.Issue <= 0 || c.Operator != 0)) || c.Label == "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`).MatchString(c.Name) || strings.HasSuffix(c.Name, "/.") || strings.HasSuffix(c.Name, "/..") || *state == "" || flag.NArg() != 1 {
		fail("invalid scope, state, mode or consumer credential")
	}
	if dispatch && (c.HookID <= 0 || c.Operator <= 0 || c.Issue != 0 || c.Label != "devloop" || (mode == "dispatch" && !strings.HasPrefix(c.Relay, "https://"))) {
		fail("invalid dispatch scope")
	}
	if gates || c.Verifier != "" {
		if (!gates && mode != "dispatch") || c.Verifier == "" || c.Verifier == c.Agent || c.FixtureAPI != "" || os.Getenv("DEVLOOP_GATE_KEY") == "" {
			fail("select a distinct read-only verifier and signing key")
		}
		if err := c.loadKey(); err != nil {
			fail(err.Error())
		}
	}
	if gates {
		if c.EventID != 0 || c.Installation != 0 || c.HookID != 0 || c.Relay != "" {
			fail("gates requires one local issue profile")
		}
	} else if replay {
		if c.EventID <= 0 || c.HookID != 0 || c.Installation != 0 || c.Relay != "" || c.FixtureAPI != "" || os.Getenv("DEVLOOP_GITHUB") != "" {
			fail("replay requires one public event and no relay or GitHub credential")
		}
	} else {
		app := c.Installation > 0 && c.HookID == 0
		hook := c.HookID > 0 && c.Installation == 0
		if c.EventID != 0 || (!app && !hook) || len(os.Getenv("DEVLOOP_CONSUMER")) < 32 {
			fail("select one installation or repository hook and a consumer credential")
		}
	}
	path, err := filepath.Abs(*state)
	if err != nil {
		fail("invalid state path")
	}
	if mode != "relay" {
		reportPath, reportErr := filepath.Abs(*report)
		configPath, configErr := filepath.Abs(*config)
		if reportErr != nil || configErr != nil || reportPath == path || reportPath == configPath || filepath.Ext(reportPath) != ".json" {
			fail("use a distinct JSON report path")
		}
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
	identity, _ := json.Marshal([]any{mode, c})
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
		host, _, e := net.SplitHostPort(*listen)
		if e != nil || !local(host) || os.Getenv("DEVLOOP_WEBHOOK") == "" || len(c.CLI) > 0 || c.FixtureAPI != "" {
			fail("invalid relay profile")
		}
		if serve(db, c.Scope, *listen) != nil {
			fail("relay stopped")
		}
		return
	}
	fixture := mode == "fixture" || mode == "dispatch-fixture"
	if (!gates && !replay && ((!fixture && !dispatch && mode != "live") || !validEndpoint(c.Relay, fixture))) || c.Workspace == "" || c.Agent == "" || c.Machine == "" || len(c.CLI) == 0 || !filepath.IsAbs(c.CLI[0]) || *report == "" || *budget <= 0 || *poll <= 0 {
		fail("invalid worker profile")
	}
	if fixture {
		if !validEndpoint(c.FixtureAPI, true) || os.Getenv("DEVLOOP_GITHUB") != "" || filepath.Base(c.CLI[0]) != "fake-lody" {
			fail("fixture requires isolated loopback services and fake-lody")
		}
	} else if c.FixtureAPI != "" || (c.Installation > 0 && os.Getenv("DEVLOOP_GITHUB") == "") || os.Getenv("LODY_SESSION_ID") != "" {
		fail("live requires GitHub read access and a standalone environment")
	}
	var code int
	if gates {
		code = gateLoop(db, c, *report, *budget, *poll)
	} else if dispatch {
		if *parallel < 1 {
			fail("max-parallel must be positive")
		}
		code = dispatchLoop(db, c, *report, *budget, *poll, *parallel)
	} else {
		code = run(db, c, mode, *report, *budget, *poll)
	}
	db.Close()
	os.Exit(code)
}
