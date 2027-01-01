package reel

import (
	"slices"
	"testing"
	"time"
)

// An agent asks for how a window looked by the times that it was told, or for a while between two. It gets what
// was there then, once each, the oldest first, and nothing of another app or of a time that nobody looked.
func TestHowItLookedThen(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	shows := func(app string, stays time.Duration) {
		t.Helper()
		if err := r.Add(Shot{App: app, Title: "Plans"}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(stays)
		r.still(r.next)
	}
	passes(450 * time.Millisecond)
	shows("Board", 2*time.Second)        // 1, at 17:00:00.45, which is told as 00.4
	shows("Mail", 10*time.Second)        // 2, at 02.45
	shows("Board", 200*time.Millisecond) // 3, at 12.45
	for range 9 {
		shows("Board", 200*time.Millisecond) // 4 to 12, up to 14.25
	}
	for name, c := range map[string]struct {
		at       []string
		from, to string
		want     []int
	}{
		"as it was told":             {[]string{"17:00:00.4"}, "", "", []int{1}},
		"while it stayed":            {[]string{"17:00:01.9"}, "", "", []int{1}},
		"to a second":                {[]string{"17:00:01"}, "", "", []int{1}},
		"before anything":            {[]string{"16:59:59"}, "", "", nil},
		"right after it was there":   {[]string{"17:00:04"}, "", "", []int{1}},
		"long after it was there":    {[]string{"17:00:09"}, "", "", nil},
		"two, the later first":       {[]string{"17:00:12.4", "17:00:00.4"}, "", "", []int{1, 3}},
		"one twice":                  {[]string{"17:00:00.4", "17:00:01"}, "", "", []int{1}},
		"more than go with one look": {[]string{"17:00:00.4", "17:00:12.4", "17:00:12.6", "17:00:12.8", "17:00:13.0", "17:00:13.2", "17:00:13.4"}, "", "", []int{1, 3, 4, 5, 6, 7}},
		"no time":                    {[]string{"then", ""}, "", "", nil},
		"now":                        {[]string{"17:00:14.4"}, "", "", []int{12}},
		"a while":                    {nil, "17:00:12.4", "17:00:13.0", []int{3, 4, 5, 6}},
		"one that is long":           {nil, "17:00:12.4", "17:00:14.4", []int{3, 4, 6, 8, 10, 12}},
		"what it began with":         {nil, "17:00:01", "17:00:12.4", []int{1, 3}},
		"backwards":                  {nil, "17:00:13", "17:00:12", nil},
		"with no end":                {nil, "17:00:12", "", nil},
		"to a time to come":          {nil, "17:00:13.8", "17:00:30", []int{10, 11, 12}},
		"over an hour ahead":         {nil, "17:00:12", "19:00:00", nil},
		"a time and a while":         {[]string{"17:00:00.4"}, "17:00:12.4", "17:00:14.4", []int{1, 3, 5, 7, 9, 12}},
		"a time in that while":       {[]string{"17:00:12.8"}, "17:00:12.4", "17:00:14.4", []int{3, 5, 6, 8, 10, 12}},
	} {
		var got []int
		for _, s := range r.Then("Board", time.Time{}, c.at, c.from, c.to, 6) {
			got = append(got, s.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	began := time.Date(2026, 12, 29, 17, 0, 1, 0, time.UTC)
	if got := r.Then("Board", began, nil, "17:00:00", "17:00:12.4", 6); len(got) != 2 || got[0].ID != 1 {
		t.Errorf("what was still there as it began is not shown: %v", got)
	}
	if got := r.Then("Board", began.Add(3*time.Second), []string{"17:00:00.4"}, "17:00:00", "17:00:12.4", 6); len(got) != 1 || got[0].ID != 3 {
		t.Errorf("it is shown what was gone before it began: %v", got)
	}
	if got := r.Then("Board", time.Time{}, []string{"17:00:00.4"}, "", "", 6)[0].Clock(); got != "17:00:00.4" {
		t.Errorf("it is told as %s", got)
	}
}

// A clock says the same each day: what is meant is the last time that it did.
func TestATimeOfYesterday(t *testing.T) {
	t.Parallel()
	now := time.Date(2027, 1, 1, 0, 0, 2, 0, time.UTC)
	for said, want := range map[string]time.Time{
		"23:59:58.5": time.Date(2026, 12, 31, 23, 59, 58, 599999999, time.UTC),
		"00:00:01":   time.Date(2027, 1, 1, 0, 0, 1, 99999999, time.UTC),
	} {
		if got, ok := clocked(said, now); !ok || !got.Equal(want) {
			t.Errorf("%s is %v, want %v", said, got, want)
		}
	}
	if _, ok := clocked("25:00:00", now); ok {
		t.Error("there is no such hour")
	}
	first, _ := clocked("23:59:58.5", now)
	if got, ok := ends("00:00:01", first, now); !ok || !got.Equal(time.Date(2027, 1, 1, 0, 0, 1, 99999999, time.UTC)) {
		t.Errorf("a while over midnight ends at %v", got)
	}
	if got, ok := ends("00:00:09", first, now); !ok || !got.Equal(now) {
		t.Errorf("a while that goes on ends at %v, want now", got)
	}
}
