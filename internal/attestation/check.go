package attestation

import (
	"crypto/sha256"
	"fmt"
)

const CheckName = "DevLoop Gate 3 evidence"

// The neutral check binds an observation. Only the writer decides advancement.
type CheckRun struct {
	ID                       int64
	App                      struct{ ID int64 }
	Head                     string `json:"head_sha"`
	Scope                    string `json:"external_id"`
	Name, Status, Conclusion string
}

func (s Scope) CheckID() string { return fmt.Sprintf("%x", sha256.Sum256(s.Message())) }

func (r CheckRun) Matches(app int64, name, head, scope string) bool {
	return app > 0 && r.App.ID == app && r.ID > 0 && r.Name == name && r.Head == head && r.Scope == scope && r.Status == "completed" && r.Conclusion == "neutral"
}
