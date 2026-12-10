package store

import (
	"strings"
	"testing"
)

// beforeSettledIndex is the migration before the settled requests' index,
// 20261226090100_index_message_choice: rolling back to it undoes that index
// alone.
const beforeSettledIndex = 20261226090100

// The index the memory sweep's purge reads is built on the purge's column
// and rows, valid, and goes with a roll back; migrating again builds it
// again.
func TestTheSettledRequestsIndexComesAndGoes(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	built := func() string {
		t.Helper()
		return scalar[string](t, s, `SELECT coalesce((SELECT pg_get_indexdef(i.indexrelid) FROM pg_index i
			JOIN pg_class c ON c.oid = i.indexrelid
			WHERE c.relname = 'memory_requests_settled_idx' AND i.indisvalid), '')`)
	}
	check := func(when string) {
		t.Helper()
		def := built()
		for _, want := range []string{"ON public.memory_requests", "(finished_at)", "'refused'", "'duplicate'"} {
			if !strings.Contains(def, want) {
				t.Errorf("%s, the index is %q, want it to hold %s", when, def, want)
			}
		}
	}
	check("migrated")
	downTo(t, s, beforeSettledIndex)
	if scalar[bool](t, s, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'memory_requests_settled_idx')`) {
		t.Error("rolled back, the index survived")
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("up again: %v", err)
	}
	check("migrated again")
}
