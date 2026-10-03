package persistence

import (
	"testing"
	"time"
)

func TestSearchCursorRoundTripForPublishedSort(t *testing.T) {
	token := EncodeSearchCursor(SearchRow{
		ID:          "gig-1",
		PublishedAt: time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC),
		SearchScore: 0.87,
	}, 0, "fixture")
	if err := ValidateSearchCursor(token); err != nil {
		t.Fatalf("valid keyset cursor rejected: %v", err)
	}
	if _, err := decodeSearchCursor(token); err != nil {
		t.Fatalf("cursor decode failed: %v", err)
	}
}

func TestSearchCursorRejectsOffsetToken(t *testing.T) {
	if err := ValidateSearchCursor("MjA"); err == nil {
		t.Fatal("legacy offset cursor must not be accepted")
	}
}
