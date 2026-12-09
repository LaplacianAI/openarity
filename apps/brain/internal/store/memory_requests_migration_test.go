package store

import "testing"

// validateUIEvent is the migration before the settled requests' index.
const validateUIEvent = 20261224090100

// The index the memory sweep's purge reads is built, valid, and goes with a
// roll back; migrating again builds it again.
func TestTheSettledRequestsIndexComesAndGoes(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	valid := `SELECT EXISTS (SELECT 1 FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = 'memory_requests_settled_idx' AND i.indisvalid)`
	if !scalar[bool](t, s, valid) {
		t.Fatal("the settled requests' index is missing or invalid")
	}
	downTo(t, s, validateUIEvent)
	if scalar[bool](t, s, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'memory_requests_settled_idx')`) {
		t.Error("rolled back, the index survived")
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if !scalar[bool](t, s, valid) {
		t.Error("migrated again, the index is missing or invalid")
	}
}
