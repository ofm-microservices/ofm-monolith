package migration

// OrderStatusMapper translates order-service states into the legacy order
// vocabulary consumed by monolith business operations.
type OrderStatusMapper struct{}

// ToMonolith maps a source status to the equivalent state accepted by the
// monolith. The order service calls a paid order "funded" while the legacy
// delivery workflow calls the same state "confirmed".
func (OrderStatusMapper) ToMonolith(status string) string {
	if status == "funded" {
		return "confirmed"
	}
	return status
}
