package domain

import "testing"

func TestIndexStatusTransitions(t *testing.T) {
	tests := []struct {
		from, to IndexStatus
		want     bool
	}{
		{IndexPending, IndexParsing, true},
		{IndexParsing, IndexIndexing, true},
		{IndexIndexing, IndexReady, true},
		{IndexReady, IndexDeleted, true},
		{IndexReady, IndexDeleting, true},
		{IndexDeleting, IndexDeleted, true},
		{IndexDeleted, IndexPending, true},
		{IndexReady, IndexParsing, false},
		{IndexUnsupported, IndexReady, false},
	}
	for _, tc := range tests {
		if got := tc.from.CanTransitionTo(tc.to); got != tc.want {
			t.Errorf("%s -> %s = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestEveryDeclaredStatusIsValid(t *testing.T) {
	for _, status := range []IndexStatus{IndexPending, IndexParsing, IndexIndexing, IndexReady, IndexFailed, IndexUnsupported, IndexDeleting, IndexDeleted} {
		if !status.Valid() {
			t.Fatalf("status %q is not valid", status)
		}
	}
	if IndexStatus("unknown").Valid() {
		t.Fatal("unknown status accepted")
	}
}
