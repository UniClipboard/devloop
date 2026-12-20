package main

import "context"

// executionBackend owns session operations. Admission, App state and durable
// transitions stay with the caller. Construct after selecting the role's agent.
type executionBackend interface {
	matches(context.Context, Receipt) (int, bool)
	launch(context.Context, *Receipt, string, bool) bool
	resumeImplementation(context.Context, Receipt, *Receipt, string) bool
	completed(context.Context, *Receipt, string, *string) (result, reason string)
	planningFinished(context.Context, Receipt) (finished, known bool)
	idleSession(context.Context, Receipt) bool
}

func (c Config) executor() executionBackend {
	if c.Backend == "orca" {
		return orcaBackend{c}
	}
	return lodyBackend{c}
}
