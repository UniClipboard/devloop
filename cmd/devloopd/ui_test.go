package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "intake.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSQLiteWorkspaceStore_ReadsRealIntakeAndMutates(t *testing.T) {
	db := openTestDB(t)
	_, err := db.Exec(`CREATE TABLE intake(issue INTEGER PRIMARY KEY, phase TEXT NOT NULL, receipt TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}

	tok := 64000
	boundReceipt, _ := json.Marshal(Receipt{
		Mode: "dispatch", Key: "202:42:intake", Delivery: "deliv-42", Phase: "bound",
		Reason: "awaiting_repository_closure", Result: "unknown", Received: time.Now().Unix() - 120,
		Acknowledged: true, SessionID: "lody-sess-042a", UserTurnID: "turn-u-1", Tokens: &tok,
	})
	uncertainReceipt, _ := json.Marshal(Receipt{
		Mode: "dispatch", Key: "202:43:intake", Delivery: "deliv-43", Phase: "starting",
		Reason: "create_uncertain", Result: "unknown", Received: time.Now().Unix() - 60,
		Acknowledged: true,
	})
	if _, err := db.Exec(`INSERT INTO intake VALUES(42,'bound',?),(43,'starting',?)`, string(boundReceipt), string(uncertainReceipt)); err != nil {
		t.Fatal(err)
	}

	store, err := NewSQLiteWorkspaceStore(db, "", UIOrg{ID: "org-1", Name: "Acme Org", Slug: "acme-org", OwnerEmail: "operator@example.org"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	snap, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.Source != "sqlite" || len(snap.Tasks) != 2 {
		t.Fatalf("unexpected snapshot: source=%s tasks=%d", snap.Source, len(snap.Tasks))
	}
	if snap.Tasks[0].ID != 43 || snap.Tasks[0].Group != "attention" || snap.Tasks[0].Tokens != nil {
		t.Fatalf("expected #43 attention with nil unknown tokens, got %+v", snap.Tasks[0])
	}
	if snap.Tasks[1].ID != 42 || snap.Tasks[1].Group != "running" || snap.Tasks[1].Tokens == nil || *snap.Tasks[1].Tokens != 64000 {
		t.Fatalf("expected #42 running with 64000 tokens, got %+v", snap.Tasks[1])
	}

	// Missing execution identity cannot prove that creation stopped.
	if err := store.ResolveUncertain(43, "stop"); err == nil {
		t.Fatal("released an uncertain creation")
	}

	// Multi-repo management: add second repo, then remove it, then refuse deleting last repo
	projID := snap.Projects[0].ID
	added, err := store.AddRepo(projID, "acme-org/mobile-app")
	if err != nil || added.Name != "mobile-app" {
		t.Fatalf("add repo failed: %+v %v", added, err)
	}
	if err := store.RemoveRepo(projID, added.ID); err != nil {
		t.Fatalf("remove second repo failed: %v", err)
	}
	if err := store.RemoveRepo(projID, snap.Projects[0].Repos[0].ID); err == nil {
		t.Fatal("expected error when removing last repo in project")
	}

	// Pause + Dispatch
	if err := store.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	dispatched, err := store.DispatchTask(projID, snap.Projects[0].Repos[0].ID, "Synthetic task", "L3")
	if err != nil || dispatched.Level != "L3" || dispatched.Group != "queued" {
		t.Fatalf("unexpected dispatched task: %+v err=%v", dispatched, err)
	}
	dispatchedL4, err := store.DispatchTask(projID, snap.Projects[0].Repos[0].ID, "Synthetic L4 task", "L4")
	if err != nil || dispatchedL4.Level != "L4" || dispatchedL4.Group != "queued" {
		t.Fatalf("unexpected dispatched L4 task: %+v err=%v", dispatchedL4, err)
	}

	after, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !after.Daemon.Paused || len(after.Tasks) != 4 {
		t.Fatalf("unexpected after snapshot: paused=%v tasks=%d", after.Daemon.Paused, len(after.Tasks))
	}
}

func signTestJWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	pay, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(pay)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestCFAccessJWTVerification(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := jwksDoc{Keys: []jwkKey{{
		Kid: "kid-1",
		Kty: "RSA",
		N:   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.PublicKey.E)).Bytes()),
	}}}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdn-cgi/access/certs" {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(jwks)
	}))
	defer jwksSrv.Close()

	auth := newUIAuthenticator(UIAuthConfig{
		Mode:      "cf-access",
		TeamURL:   jwksSrv.URL,
		Aud:       "aud-devloop-123",
		Allowlist: []string{"operator@example.org"},
	}, jwksSrv.Client())

	handler := newUIHandler(UIServerOptions{
		Store: NewFixtureWorkspaceStore(defaultFixtureSnapshot()),
		Auth:  auth,
		Org:   UIOrg{ID: "org-acme", Name: "Acme Org", Slug: "acme-org"},
	})

	// 1. Missing JWT -> 401
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/workspace", nil))
	if rec.Code != 401 {
		t.Fatalf("expected 401 without JWT, got %d", rec.Code)
	}

	// 2. Wrong audience -> 401
	badAud := signTestJWT(t, priv, "kid-1", map[string]any{
		"aud": []string{"wrong-aud"}, "iss": jwksSrv.URL, "email": "operator@example.org", "exp": time.Now().Add(time.Hour).Unix(),
	})
	req := httptest.NewRequest("GET", "/api/v1/workspace", nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", badAud)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("expected 401 for wrong aud, got %d", rec.Code)
	}

	// 3. Expired JWT -> 401
	expired := signTestJWT(t, priv, "kid-1", map[string]any{
		"aud": []string{"aud-devloop-123"}, "iss": jwksSrv.URL, "email": "operator@example.org", "exp": time.Now().Add(-time.Minute).Unix(),
	})
	req = httptest.NewRequest("GET", "/api/v1/workspace", nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", expired)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("expected 401 for expired JWT, got %d", rec.Code)
	}

	// 4. Non-allowlisted email -> 401
	unallowed := signTestJWT(t, priv, "kid-1", map[string]any{
		"aud": []string{"aud-devloop-123"}, "iss": jwksSrv.URL, "email": "intruder@example.org", "exp": time.Now().Add(time.Hour).Unix(),
	})
	req = httptest.NewRequest("GET", "/api/v1/workspace", nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", unallowed)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("expected 401 for non-allowlisted email, got %d", rec.Code)
	}

	// 5. Valid JWT -> 200
	validTok := signTestJWT(t, priv, "kid-1", map[string]any{
		"aud": []string{"aud-devloop-123"}, "iss": jwksSrv.URL, "email": "operator@example.org", "exp": time.Now().Add(time.Hour).Unix(),
	})
	req = httptest.NewRequest("GET", "/api/v1/workspace", nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", validTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("expected 200 for valid CF Access JWT, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestDevOTPAndRuntimeDatasourceSwap(t *testing.T) {
	db := openTestDB(t)
	sqlStore, err := NewSQLiteWorkspaceStore(db, "", UIOrg{ID: "org-1", Name: "Acme Org", Slug: "acme-org"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	auth := newUIAuthenticator(UIAuthConfig{
		Mode:      "dev-otp",
		Allowlist: []string{"operator@example.org"},
		DevPIN:    "482910",
	}, nil)

	// Handler without test override refuses __test__ endpoint
	strictHandler := newUIHandler(UIServerOptions{
		Store: sqlStore, Auth: auth, AllowTestOverride: false,
	})
	rec := httptest.NewRecorder()
	strictHandler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/__test__/datasource", bytes.NewBufferString(`{"mode":"fixture"}`)))
	if rec.Code != 404 {
		t.Fatalf("expected 404 when AllowTestOverride=false, got %d", rec.Code)
	}

	// Handler with AllowTestOverride=true
	handler := newUIHandler(UIServerOptions{
		Store: sqlStore, Auth: auth, AllowTestOverride: true,
	})

	// Request OTP for unauthorized email -> 403
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/auth/otp/request", bytes.NewBufferString(`{"email":"other@example.org"}`)))
	if rec.Code != 403 {
		t.Fatalf("expected 403 for unauthorized email, got %d", rec.Code)
	}

	// Request & verify OTP -> 200 + session cookie
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/auth/otp/request", bytes.NewBufferString(`{"email":"operator@example.org"}`)))
	if rec.Code != 200 {
		t.Fatalf("expected 200 on otp request, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/auth/otp/verify", bytes.NewBufferString(`{"email":"operator@example.org","code":"482910"}`)))
	if rec.Code != 200 || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("expected 200 and session cookie, got %d", rec.Code)
	}
	cookie := rec.Result().Cookies()[0]

	// Read real sqlite workspace
	req := httptest.NewRequest("GET", "/api/v1/workspace", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var snap UIWorkspaceSnapshot
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if snap.Source != "sqlite" {
		t.Fatalf("expected source=sqlite, got %s", snap.Source)
	}

	// Swap datasource to fixture at runtime
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/__test__/datasource", bytes.NewBufferString(`{"mode":"fixture"}`)))
	if rec.Code != 200 {
		t.Fatalf("expected 200 on datasource swap, got %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/api/v1/workspace", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if snap.Source != "fixture" || len(snap.Tasks) == 0 {
		t.Fatalf("expected fixture source with tasks, got source=%s len=%d", snap.Source, len(snap.Tasks))
	}

	// Swap back to primary sqlite
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/__test__/datasource", bytes.NewBufferString(`{"mode":"primary"}`)))
	if rec.Code != 200 {
		t.Fatalf("expected 200 restoring primary, got %d", rec.Code)
	}
}
