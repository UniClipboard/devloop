// Package attestation defines the signed boundary between the service and App.
package attestation

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
)

type Scope struct {
	Repository                       string
	Issue, Revision, Generation, PR  int
	Base, Head, Gate2, Gate3, Result string
	Implementer, Verifier, Turn      string
}

func (s Scope) Message() []byte {
	b, _ := json.Marshal(s)
	return append([]byte("devloop/gate3/v1\x00"), b...)
}

func Private(data []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block != nil {
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if key, ok := k.(ed25519.PrivateKey); ok && err == nil {
			return key, nil
		}
	}
	return nil, errors.New("expected Ed25519 PKCS8 key")
}

func (s Scope) Valid(public string, signature []byte) bool {
	block, _ := pem.Decode([]byte(public))
	if block == nil {
		return false
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := k.(ed25519.PublicKey)
	return err == nil && ok && ed25519.Verify(key, s.Message(), signature)
}
