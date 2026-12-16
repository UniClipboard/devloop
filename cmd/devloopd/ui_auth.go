package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// AuthMode controls how the Web UI authenticates operators.
//   - "cf-access": verifies Cloudflare Access RS256 JWT (Cf-Access-Jwt-Assertion) against team JWKS + AUD + email allowlist.
//   - "dev-otp":   loopback-only synthetic 6-digit email OTP flow for local development and E2E automation.
type UIAuthConfig struct {
	Mode      string   `json:"mode"` // "cf-access" | "dev-otp"
	TeamURL   string   `json:"team_url,omitempty"`
	Aud       string   `json:"aud,omitempty"`
	Allowlist []string `json:"allowlist"`
	DevPIN    string   `json:"dev_pin,omitempty"` // loopback dev-otp PIN (defaults to "482910")
}

type jwkKey struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwksDoc struct {
	Keys []jwkKey `json:"keys"`
}

type uiAuthenticator struct {
	cfg        UIAuthConfig
	httpClient *http.Client
	now        func() time.Time

	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	keysExp   time.Time
	sessions  map[string]devSession // cookie token -> devSession (dev-otp only)
	pendingIP map[string]string     // email -> expected PIN (dev-otp only)
}

type devSession struct {
	Email   string
	Expires time.Time
}

func newUIAuthenticator(cfg UIAuthConfig, hc *http.Client) *uiAuthenticator {
	if cfg.Mode == "" {
		cfg.Mode = "dev-otp"
	}
	if cfg.DevPIN == "" {
		cfg.DevPIN = "482910"
	}
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &uiAuthenticator{
		cfg:        cfg,
		httpClient: hc,
		now:        time.Now,
		keys:       map[string]*rsa.PublicKey{},
		sessions:   map[string]devSession{},
		pendingIP:  map[string]string{},
	}
}

func (a *uiAuthenticator) allowedEmail(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	if e == "" {
		return false
	}
	for _, item := range a.cfg.Allowlist {
		if strings.ToLower(strings.TrimSpace(item)) == e {
			return true
		}
	}
	return false
}

// authenticate validates the incoming request and returns the verified operator email.
func (a *uiAuthenticator) authenticate(r *http.Request) (string, error) {
	if a.cfg.Mode == "cf-access" {
		tok := r.Header.Get("Cf-Access-Jwt-Assertion")
		if tok == "" {
			if c, err := r.Cookie("CF_Authorization"); err == nil {
				tok = c.Value
			}
		}
		if tok == "" {
			return "", errors.New("missing Cf-Access-Jwt-Assertion")
		}
		email, err := a.verifyCFAccessJWT(tok)
		if err != nil {
			return "", err
		}
		if !a.allowedEmail(email) {
			return "", errors.New("email not allowlisted")
		}
		return email, nil
	}

	// dev-otp loopback session cookie
	c, err := r.Cookie("devloop_session")
	if err != nil || c.Value == "" {
		return "", errors.New("not signed in")
	}
	a.mu.RLock()
	sess, ok := a.sessions[c.Value]
	a.mu.RUnlock()
	if !ok || a.now().After(sess.Expires) {
		return "", errors.New("session expired")
	}
	return sess.Email, nil
}

func (a *uiAuthenticator) requestDevOTP(email string) error {
	if a.cfg.Mode != "dev-otp" {
		return errors.New("otp request handled by Cloudflare Access")
	}
	cleaned := strings.ToLower(strings.TrimSpace(email))
	if !a.allowedEmail(cleaned) {
		return errors.New("email not allowlisted")
	}
	a.mu.Lock()
	a.pendingIP[cleaned] = a.cfg.DevPIN
	a.mu.Unlock()
	return nil
}

func (a *uiAuthenticator) verifyDevOTP(email, code string) (string, error) {
	if a.cfg.Mode != "dev-otp" {
		return "", errors.New("otp verify handled by Cloudflare Access")
	}
	cleaned := strings.ToLower(strings.TrimSpace(email))
	if !a.allowedEmail(cleaned) {
		return "", errors.New("email not allowlisted")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	expected := a.pendingIP[cleaned]
	if expected == "" {
		expected = a.cfg.DevPIN
	}
	if strings.TrimSpace(code) != expected {
		return "", errors.New("invalid otp")
	}
	delete(a.pendingIP, cleaned)
	token := rand.Text()
	a.sessions[token] = devSession{Email: cleaned, Expires: a.now().Add(12 * time.Hour)}
	return token, nil
}

func (a *uiAuthenticator) revokeDevSession(token string) {
	a.mu.Lock()
	delete(a.sessions, token)
	a.mu.Unlock()
}

// verifyCFAccessJWT verifies RS256 signature, exp, iss, aud, and returns email claim.
func (a *uiAuthenticator) verifyCFAccessJWT(raw string) (string, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return "", errors.New("malformed jwt")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", errors.New("invalid jwt header")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(hdrBytes, &hdr) != nil || hdr.Alg != "RS256" || hdr.Kid == "" {
		return "", errors.New("unsupported jwt header")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errors.New("invalid jwt payload")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", errors.New("invalid jwt signature")
	}

	pub, err := a.publicKey(hdr.Kid)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sigBytes); err != nil {
		return "", errors.New("invalid jwt signature")
	}

	var claims struct {
		Aud   any    `json:"aud"`
		Iss   string `json:"iss"`
		Email string `json:"email"`
		Exp   int64  `json:"exp"`
		Nbf   int64  `json:"nbf"`
	}
	if json.Unmarshal(payloadBytes, &claims) != nil {
		return "", errors.New("invalid jwt claims")
	}
	nowUnix := a.now().Unix()
	if claims.Exp <= nowUnix {
		return "", errors.New("jwt expired")
	}
	if claims.Nbf > 0 && nowUnix < claims.Nbf-30 {
		return "", errors.New("jwt not yet valid")
	}
	if a.cfg.TeamURL != "" && strings.TrimRight(claims.Iss, "/") != strings.TrimRight(a.cfg.TeamURL, "/") {
		return "", errors.New("jwt issuer mismatch")
	}
	if a.cfg.Aud != "" && !audMatches(claims.Aud, a.cfg.Aud) {
		return "", errors.New("jwt audience mismatch")
	}
	if claims.Email == "" {
		return "", errors.New("jwt missing email claim")
	}
	return strings.ToLower(strings.TrimSpace(claims.Email)), nil
}

func audMatches(claim any, expected string) bool {
	switch v := claim.(type) {
	case string:
		return v == expected
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == expected {
				return true
			}
		}
	}
	return false
}

func (a *uiAuthenticator) publicKey(kid string) (*rsa.PublicKey, error) {
	a.mu.RLock()
	if pub, ok := a.keys[kid]; ok && a.now().Before(a.keysExp) {
		a.mu.RUnlock()
		return pub, nil
	}
	a.mu.RUnlock()

	if a.cfg.TeamURL == "" {
		return nil, errors.New("team_url required for cf-access jwks")
	}
	certsURL := strings.TrimRight(a.cfg.TeamURL, "/") + "/cdn-cgi/access/certs"
	resp, err := a.httpClient.Get(certsURL)
	if err != nil {
		return nil, fmt.Errorf("jwks fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("jwks http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var doc jwksDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	parsed := map[string]*rsa.PublicKey{}
	for _, k := range doc.Keys {
		if k.Kty != "RSA" || k.Kid == "" || k.N == "" || k.E == "" {
			continue
		}
		pub, err := parseRSAPublicKey(k.N, k.E)
		if err == nil {
			parsed[k.Kid] = pub
		}
	}
	a.mu.Lock()
	a.keys = parsed
	a.keysExp = a.now().Add(15 * time.Minute)
	pub, ok := a.keys[kid]
	a.mu.Unlock()
	if !ok {
		return nil, errors.New("unknown jwk kid")
	}
	return pub, nil
}

func parseRSAPublicKey(nB64, eB64 string) (*rsa.PublicKey, error) {
	nb, err := base64.RawURLEncoding.DecodeString(nB64)
	if err != nil {
		return nil, err
	}
	eb, err := base64.RawURLEncoding.DecodeString(eB64)
	if err != nil {
		return nil, err
	}
	e := 0
	for _, b := range eb {
		e = (e << 8) | int(b)
	}
	if e <= 0 {
		return nil, errors.New("invalid rsa exponent")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}, nil
}
