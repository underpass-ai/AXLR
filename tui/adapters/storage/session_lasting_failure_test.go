package storage

import (
	"context"
	"testing"
)

// The lasting failure survives the store, beside the snapshot (#288).
func TestSessionStoreKeepsTheLastingFailure(t *testing.T) {
	store, _ := openStore(t)
	s := fixture(t)
	must(t, s.BeginTurn("hello", nil))
	must(t, s.InterruptDraft(""))
	s.FailLasting("OpenRouter authentication (HTTP 401): User not found.")
	if err := store.Save(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	read, err := store.Load(context.Background(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	if read.LastingFailure() != "OpenRouter authentication (HTTP 401): User not found." {
		t.Fatalf("read %q", read.LastingFailure())
	}
}
