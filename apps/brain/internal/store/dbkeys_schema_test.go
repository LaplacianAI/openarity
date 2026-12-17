package store

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

// Every key dbkeys answers for is one the schema has, a constraint or a
// unique index (whose name a violation of it carries): a key renamed in a
// migration would otherwise stop matching, and its refusal turn into a 500.
func TestEveryKeyAnsweredForExists(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for _, name := range dbkeys.Names() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if n := scalar[int](t, s, `SELECT (SELECT count(*) FROM pg_constraint WHERE conname = $1)
				+ (SELECT count(*) FROM pg_class WHERE relname = $1 AND relkind = 'i')`, name); n == 0 {
				t.Errorf("%s is answered for but no constraint or unique index has that name", name)
			}
		})
	}
}
