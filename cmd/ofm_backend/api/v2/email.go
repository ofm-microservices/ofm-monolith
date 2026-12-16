package v2

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"ofm_backend/internal/mailer"
)

type orderEmailContext struct {
	OrderID             string    `db:"order_id"`
	BuyerID             string    `db:"buyer_id"`
	SellerID            string    `db:"seller_user_id"`
	BuyerEmail          string    `db:"buyer_email"`
	GigTitle            string    `db:"gig_title"`
	PackageTier         string    `db:"package_tier"`
	PackageDescription  string    `db:"package_description"`
	PackageDeliveryDays int32     `db:"package_delivery_days"`
	PriceCents          int64     `db:"price_cents"`
	Currency            string    `db:"currency"`
	Status              string    `db:"status"`
	CreatedAt           time.Time `db:"created_at"`
}

func (h *Handler) loadOrderEmailContext(ctx context.Context, orderID string) (*orderEmailContext, error) {
	var row orderEmailContext
	if err := h.db.GetContext(ctx, &row, `
		SELECT
			o.order_id,
			o.buyer_id,
			o.seller_user_id,
			COALESCE(b.email, '') AS buyer_email,
			g.title AS gig_title,
			p.tier AS package_tier,
			p.description AS package_description,
			p.delivery_days AS package_delivery_days,
			p.price_cents AS price_cents,
			g.currency,
			o.status,
			o.created_at
		FROM orders o
		JOIN services g ON g.gig_id = o.gig_id
		JOIN packages p ON p.package_id = o.package_id
		LEFT JOIN users b ON b.user_id = o.buyer_id
		WHERE o.order_id = $1
	`, orderID); err != nil {
		return nil, err
	}
	return &row, nil
}

func (h *Handler) lookupUserEmail(ctx context.Context, userID string) (string, error) {
	var email string
	if err := h.db.GetContext(ctx, &email, `SELECT email FROM users WHERE user_id = $1`, userID); err != nil {
		return "", err
	}
	return strings.TrimSpace(email), nil
}

func (h *Handler) sendTemplateEmail(ctx context.Context, userID, subject, templateFile string, data map[string]any) error {
	email, err := h.lookupUserEmail(ctx, userID)
	if err != nil {
		return err
	}
	payload := make(map[string]any, len(data)+1)
	for key, value := range data {
		payload[key] = value
	}
	payload["recipient_email"] = email
	html, err := mailer.RenderTemplate(templateFile, payload)
	if err != nil {
		return err
	}
	return mailer.SendEmail(email, subject, html, "text/html")
}

func (h *Handler) sendRegistrationVerificationEmail(email, username, code string) error {
	if os.Getenv("MIGRATION_FALLBACK_SKIP_EXTERNAL_SIDE_EFFECTS") == "true" {
		return nil
	}
	html, err := mailer.RenderTemplate("email_code.html", map[string]any{
		"username":   username,
		"code":       code,
		"expires_in": "15 minutes",
	})
	if err != nil {
		return err
	}
	return mailer.SendEmail(email, "Verify your OFM email address", html, "text/html")
}

func (h *Handler) sendOrderReceiptEmail(ctx context.Context, orderID string) error {
	row, err := h.loadOrderEmailContext(ctx, orderID)
	if err != nil {
		return err
	}
	priceDisplay := fmt.Sprintf("%s %d.%02d", row.Currency, row.PriceCents/100, row.PriceCents%100)
	html, err := mailer.RenderTemplate("order_receipt.html", map[string]any{
		"buyer_email":           row.BuyerEmail,
		"order_id":              row.OrderID,
		"gig_title":             row.GigTitle,
		"package_tier":          row.PackageTier,
		"package_description":   row.PackageDescription,
		"package_delivery_days": row.PackageDeliveryDays,
		"price_display":         priceDisplay,
		"status":                row.Status,
	})
	if err != nil {
		return err
	}
	return mailer.SendEmail(row.BuyerEmail, "Your OFM order receipt for "+row.GigTitle, html, "text/html")
}

func (h *Handler) sendLifecycleEmails(ctx context.Context, row *orderEmailContext, subjectKind, eventKind, message, status string) {
	if row == nil || os.Getenv("MIGRATION_FALLBACK_SKIP_EXTERNAL_SIDE_EFFECTS") == "true" {
		return
	}
	subjectByRecipient := map[string]string{}
	switch subjectKind {
	case "delivery":
		subjectByRecipient["buyer"] = "A delivery was submitted for your order " + row.OrderID
		subjectByRecipient["seller"] = "Your order delivery was submitted for " + row.GigTitle
	case "revision":
		subjectByRecipient["buyer"] = "Your revision request for order " + row.OrderID + " was received"
		subjectByRecipient["seller"] = "Revision requested for " + row.GigTitle
	case "dispute":
		subjectByRecipient["buyer"] = "A dispute was opened for your order " + row.OrderID
		subjectByRecipient["seller"] = "A dispute was opened for order " + row.OrderID
	case "completion":
		subjectByRecipient["buyer"] = "Your order " + row.OrderID + " is complete"
		subjectByRecipient["seller"] = "Your order " + row.OrderID + " has been completed"
	default:
		subjectByRecipient["buyer"] = "Your order " + row.OrderID + " was updated"
		subjectByRecipient["seller"] = "Your order " + row.OrderID + " was updated"
	}
	priceDisplay := fmt.Sprintf("%s %d.%02d", row.Currency, row.PriceCents/100, row.PriceCents%100)
	payload := map[string]any{
		"order_id":            row.OrderID,
		"order_status":        status,
		"event_kind":          eventKind,
		"message":             message,
		"gig_title":           row.GigTitle,
		"package_tier":        row.PackageTier,
		"package_description": row.PackageDescription,
		"price_display":       priceDisplay,
	}
	_ = h.sendTemplateEmail(ctx, row.BuyerID, subjectByRecipient["buyer"], "order_lifecycle.html", payload)
	if row.SellerID != row.BuyerID {
		_ = h.sendTemplateEmail(ctx, row.SellerID, subjectByRecipient["seller"], "order_lifecycle.html", payload)
	}
}
