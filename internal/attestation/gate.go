// Package attestation defines the review scope and signed workflow history.
package attestation

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

type Scope struct {
	Repository                       string
	Issue, Revision, Generation, PR  int
	Base, Head, Gate2, Gate3, Result string
	Implementer, Verifier, Turn      string
}

// Digest correlates a review with an exact candidate. GitHub authenticates
// the actor. Anyone with the same report can reproduce this value.
func (s Scope) Digest() string {
	b, _ := json.Marshal(s)
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte("devloop/gate3/v1\x00"), b...)))
}
