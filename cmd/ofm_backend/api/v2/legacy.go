package v2

import (
	"strings"
	"time"

	"ofm_backend/cmd/ofm_backend/enum"
)

func legacyOrderStatusID(status string) enum.Status {
	switch strings.TrimSpace(status) {
	case "requirements_pending", "payment_pending":
		return enum.Pending
	case "requirements_completed", "message_completed", "attachments_pending", "revision_requested", "disputed":
		return enum.InProgress
	case "delivered", "completed", "dispute_resolved":
		return enum.Completed
	case "failed":
		return enum.Failed
	default:
		return enum.Pending
	}
}

func legacyOrderStatusString(statusID enum.Status, order *legacyOrderRow) string {
	switch statusID {
	case enum.Completed:
		if order != nil && order.CompletedAt != nil {
			return "completed"
		}
		if order != nil && order.DisputedAt != nil {
			return "dispute_resolved"
		}
		return "completed"
	case enum.AwaitingAcceptance:
		return "delivered"
	case enum.InProgress:
		if order != nil && len(order.CustomerMessage) > 0 {
			return "message_completed"
		}
		if order != nil && order.HasAnswers {
			return "requirements_completed"
		}
		return "requirements_pending"
	case enum.Cancelled:
		if order != nil && order.DisputedAt != nil {
			return "disputed"
		}
		return "cancelled"
	case enum.Failed:
		return "failed"
	case enum.Pending:
		fallthrough
	default:
		if order != nil && order.PaymentID != "" {
			return "payment_pending"
		}
		return "requirements_pending"
	}
}

type legacyOrderRow struct {
	OrderID         string
	SagaID          string
	BuyerID         string
	SellerID        string
	GigID           string
	PackageID       string
	StatusID        enum.Status
	PaymentID       string
	ReviewID        string
	CustomerMessage string
	HasAnswers      bool
	DeliveredAt     *time.Time
	CompletedAt     *time.Time
	DisputedAt      *time.Time
}
