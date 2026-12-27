package whatsapp

import (
	"strconv"
	"testing"
)

// The ids sent are kept by number, the oldest let go once sentMemory are.
func TestSentIDsLetGoOfTheOldest(t *testing.T) {
	t.Parallel()
	var s sentIDs
	for i := range sentMemory + 1 {
		s.add("919000000001", strconv.Itoa(i))
	}
	if s.has("919000000001", "0") {
		t.Error("the oldest id is still kept past sentMemory")
	}
	if !s.has("919000000001", "1") || !s.has("919000000001", strconv.Itoa(sentMemory)) {
		t.Error("an id within sentMemory was let go")
	}
	if s.has("919000000002", "1") {
		t.Error("an id sent on one number is known on another")
	}
	s.add("919000000001", "1")
	if len(s.fif) != sentMemory {
		t.Errorf("an id added again is kept %d times over, want once", len(s.fif)-sentMemory+1)
	}
}
