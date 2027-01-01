package understand

import (
	"context"
	"time"
)

// Try is how long a model takes for a decision, and whether that is late: what they say
// waits only so long for one. It is asked of a window made up here, so nothing of theirs
// goes anywhere.
func Try(ctx context.Context, m Model) (took time.Duration, late bool, err error) {
	began := time.Now()
	_, err = m.Ask(ctx, Facts{
		{"heard", "Make it a little shorter"}, {"window in front", "Mail: Friday"}, {"in it", []string{"Priya Nair", "Friday, 10:12", "Reply", "Archive"}},
	}, aboutWindow)
	took = time.Since(began)
	return took, took > guessIn, err
}
