package migration

import "testing"

func TestOrderStatusMapperTranslatesFundedToLegacyConfirmed(t *testing.T) {
	mapper := OrderStatusMapper{}
	if got := mapper.ToMonolith("funded"); got != "confirmed" {
		t.Fatalf("funded status mapped to %q, want confirmed", got)
	}
}

func TestOrderStatusMapperPreservesOtherStatuses(t *testing.T) {
	mapper := OrderStatusMapper{}
	for _, status := range []string{"requirements_pending", "delivered", "revision_requested", "disputed", "completed"} {
		if got := mapper.ToMonolith(status); got != status {
			t.Errorf("status %q mapped to %q", status, got)
		}
	}
}
