package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"
)

type Event struct {
	Version int
	Scope
	Delivery string
	Received int64
}

type Lease struct {
	ID    string
	Event Event
}

func newRelayHandler(db *sql.DB, s Scope) (http.Handler, error) {
	dispatch := s.Operator > 0
	if dispatch {
		_, err := db.Exec(`CREATE TABLE IF NOT EXISTS slot(
			issue INTEGER PRIMARY KEY,
			delivery TEXT NOT NULL,
			received INTEGER NOT NULL,
			lease TEXT UNIQUE,
			expires INTEGER DEFAULT 0,
			ack INTEGER DEFAULT 0
		);
		CREATE INDEX IF NOT EXISTS slot_pending ON slot(received, issue, expires) WHERE ack=0;`)
		if err != nil {
			return nil, err
		}
	} else {
		_, err := db.Exec("CREATE TABLE IF NOT EXISTS inbox(delivery TEXT PRIMARY KEY, received INTEGER, lease TEXT UNIQUE, expires INTEGER DEFAULT 0, ack INTEGER DEFAULT 0)")
		if err != nil {
			return nil, err
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /github/webhook", func(w http.ResponseWriter, r *http.Request) {
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if e != nil {
			w.WriteHeader(413)
			return
		}
		mac := hmac.New(sha256.New, []byte(os.Getenv("DEVLOOP_WEBHOOK")))
		mac.Write(body)
		if !hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(r.Header.Get("X-Hub-Signature-256"))) {
			w.WriteHeader(401)
			return
		}
		if s.HookID > 0 && r.Header.Get("X-GitHub-Hook-ID") != strconv.FormatInt(s.HookID, 10) {
			w.WriteHeader(403)
			return
		}
		if r.Header.Get("X-GitHub-Event") != "issues" {
			w.WriteHeader(204)
			return
		}
		var p struct {
			Installation struct{ ID int64 }
			Repository   struct {
				ID   int64
				Name string `json:"full_name"`
			}
			Issue struct {
				Number int
				State  string
				PR     json.RawMessage `json:"pull_request"`
			}
			Sender struct {
				ID int64
			}
			Label  struct{ Name string }
			Action string
		}
		id := r.Header.Get("X-GitHub-Delivery")
		if json.Unmarshal(body, &p) != nil || !regexp.MustCompile(`^[a-zA-Z0-9-]{1,80}$`).MatchString(id) || p.Repository.ID == 0 || p.Issue.Number <= 0 || p.Action == "" {
			w.WriteHeader(400)
			return
		}
		if p.Installation.ID != s.Installation || p.Repository.ID != s.Repository || p.Repository.Name != s.Name {
			w.WriteHeader(403)
			return
		}
		if dispatch {
			if p.Action != "labeled" || p.Issue.PR != nil || p.Label.Name != s.Label || p.Sender.ID != s.Operator || p.Issue.State != "open" {
				w.WriteHeader(204)
				return
			}
			res, e := db.Exec("INSERT OR IGNORE INTO slot(issue,delivery,received) VALUES(?,?,?)", p.Issue.Number, id, time.Now().Unix())
			if e != nil {
				w.WriteHeader(503)
				return
			}
			if n, _ := res.RowsAffected(); n == 1 {
				w.WriteHeader(202)
			} else {
				w.WriteHeader(204)
			}
			return
		}
		if p.Action != "labeled" || p.Issue.Number != s.Issue || p.Issue.PR != nil || p.Label.Name != s.Label {
			w.WriteHeader(204)
			return
		}
		if _, e = db.Exec("INSERT OR IGNORE INTO inbox(delivery,received) VALUES(?,?)", id, time.Now().Unix()); e != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(202)
	})
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+os.Getenv("DEVLOOP_CONSUMER"))) {
				w.WriteHeader(401)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("POST /v1/leases", auth(func(w http.ResponseWriter, r *http.Request) {
		l := Lease{ID: rand.Text(), Event: Event{Version: 1, Scope: s}}
		var e error
		if dispatch {
			e = db.QueryRow("UPDATE slot SET lease=?, expires=unixepoch()+60 WHERE issue=(SELECT issue FROM slot WHERE ack=0 AND expires<=unixepoch() ORDER BY received, issue LIMIT 1) RETURNING issue,delivery,received", l.ID).Scan(&l.Event.Issue, &l.Event.Delivery, &l.Event.Received)
		} else {
			e = db.QueryRow("UPDATE inbox SET lease=?, expires=unixepoch()+60 WHERE delivery=(SELECT delivery FROM inbox WHERE ack=0 AND expires<=unixepoch() ORDER BY rowid LIMIT 1) RETURNING delivery,received", l.ID).Scan(&l.Event.Delivery, &l.Event.Received)
		}
		if e == sql.ErrNoRows {
			w.WriteHeader(204)
			return
		}
		if e != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(l)
	}))
	mux.HandleFunc("POST /v1/leases/{id}/ack", auth(func(w http.ResponseWriter, r *http.Request) {
		query := "UPDATE inbox SET ack=1 WHERE lease=? AND (ack=1 OR expires>unixepoch())"
		if dispatch {
			query = "UPDATE slot SET ack=1 WHERE lease=? AND (ack=1 OR expires>unixepoch())"
		}
		res, e := db.Exec(query, r.PathValue("id"))
		if e != nil {
			w.WriteHeader(503)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			w.WriteHeader(409)
			return
		}
		w.WriteHeader(204)
	}))
	return mux, nil
}

func serve(db *sql.DB, s Scope, addr string) error {
	mux, err := newRelayHandler(db, s)
	if err != nil {
		return err
	}
	srv := http.Server{Addr: addr, Handler: mux, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	return srv.ListenAndServe()
}
