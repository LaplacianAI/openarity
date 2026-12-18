package store

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

// Every key dbkeys answers for is one the schema has, of the kind it answers
// for: a foreign key, or a unique index or constraint (whose name a
// violation of it carries). A key renamed or remade in a migration would
// otherwise stop matching, and its refusal turn into a 500. A foreign key is
// never ON DELETE RESTRICT, which refuses with 23001, not the 23503 dbkeys
// reads.
func TestEveryKeyAnsweredForExists(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for _, k := range dbkeys.Keys() {
		name := k.Name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			query, want := `SELECT count(*) FROM pg_constraint WHERE conname = $1 AND contype = 'f' AND confdeltype <> 'r'`,
				"foreign key, not ON DELETE RESTRICT,"
			if k.Unique {
				query = `SELECT (SELECT count(*) FROM pg_constraint WHERE conname = $1 AND contype = 'u')
					+ (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
					   WHERE c.relname = $1 AND i.indisunique)`
				want = "unique constraint or index"
			}
			if n := scalar[int](t, s, query, name); n == 0 {
				t.Errorf("%s is answered for but no %s has that name", name, want)
			}
		})
	}
}
