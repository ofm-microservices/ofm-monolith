package persistence

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
)

// FallbackOrderSnapshot carries the projected gig and package data needed to
// replay an accepted order while the gig-service is unavailable.
type FallbackOrderSnapshot struct {
	GigID              string                  `db:"gig_id" json:"gig_id"`
	PackageID          string                  `db:"package_id" json:"package_id"`
	SellerID           string                  `db:"seller_id" json:"seller_id"`
	SellerUsername     string                  `db:"seller_username" json:"seller_username"`
	GigTitle           string                  `db:"gig_title" json:"gig_title"`
	PictureFileID      string                  `db:"picture_file_id" json:"picture_file_id"`
	PackageTitle       string                  `db:"package_title" json:"package_title"`
	PackageDescription string                  `db:"package_description" json:"package_description"`
	PriceCents         int64                   `db:"price_cents" json:"price_cents"`
	Currency           string                  `db:"currency" json:"currency"`
	DeliveryDays       int32                   `db:"delivery_days" json:"delivery_days"`
	RevisionCount      int32                   `db:"-" json:"revision_count"`
	GigPublished       bool                    `db:"-" json:"gig_published"`
	PackageAvailable   bool                    `db:"-" json:"package_available"`
	Status             string                  `db:"status" json:"-"`
	Questions          []FallbackOrderQuestion `db:"-" json:"questions"`
}

// FallbackOrderQuestion preserves the requirement identifiers and display
// order copied from the monolith projection for order recovery.
type FallbackOrderQuestion struct {
	ID        string `db:"id" json:"id"`
	Text      string `db:"text" json:"text"`
	SortOrder int32  `db:"sort_order" json:"sort_order"`
}

// ResolveFallbackOrderSnapshot reads the committed monolith projection needed
// to replay a fallback order without querying an unavailable gig-service.
func (s *Store) ResolveFallbackOrderSnapshot(ctx context.Context, tx *sqlx.Tx, gigID, packageID string) (*FallbackOrderSnapshot, error) {
	if tx == nil {
		return nil, fmt.Errorf("fallback order snapshot transaction is nil")
	}
	gigID = strings.TrimSpace(gigID)
	packageID = strings.TrimSpace(packageID)
	if gigID == "" || packageID == "" {
		return nil, fmt.Errorf("fallback order snapshot requires gig and package IDs")
	}
	var legacyGigID, legacyPackageID int64
	if err := tx.GetContext(ctx, &legacyGigID, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type='gig' AND uuid_id=$1::uuid`, gigID); err != nil {
		return nil, fmt.Errorf("resolve fallback gig identity: %w", err)
	}
	if err := tx.GetContext(ctx, &legacyPackageID, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type='package' AND uuid_id=$1::uuid`, packageID); err != nil {
		return nil, fmt.Errorf("resolve fallback package identity: %w", err)
	}
	var snapshot FallbackOrderSnapshot
	if err := tx.GetContext(ctx, &snapshot, `SELECT s.gig_id::text AS gig_id, s.seller_user_id::text AS seller_id, s.seller_username, s.title AS gig_title, COALESCE(s.picture_file_id::text, '') AS picture_file_id, s.currency, s.status, p.package_id::text AS package_id, p.tier AS package_title, p.description AS package_description, p.delivery_days, p.price_cents FROM services s JOIN packages p ON p.gig_id=s.gig_id WHERE s.gig_id=$1 AND p.package_id=$2`, legacyGigID, legacyPackageID); err != nil {
		return nil, fmt.Errorf("read fallback gig/package snapshot: %w", err)
	}
	legacySellerID, err := parseOptionalLegacyID(snapshot.SellerID)
	if err != nil {
		return nil, fmt.Errorf("parse fallback gig seller identity: %w", err)
	}
	resolver, err := NewNumericIDResolver(s.db)
	if err != nil {
		return nil, err
	}
	resolverContext := WithTransaction(ctx, &TransactionState{Tx: tx})
	snapshot.GigID = gigID
	snapshot.PackageID = packageID
	snapshot.SellerID, err = resolver.External(resolverContext, "user", legacySellerID)
	if err != nil {
		return nil, fmt.Errorf("resolve fallback gig seller UUID: %w", err)
	}
	if snapshot.PictureFileID != "" {
		legacyFileID, parseErr := parseOptionalLegacyID(snapshot.PictureFileID)
		if parseErr != nil {
			return nil, fmt.Errorf("parse fallback gig picture identity: %w", parseErr)
		}
		if legacyFileID > 0 {
			snapshot.PictureFileID, err = resolver.External(resolverContext, "file", legacyFileID)
			if err != nil {
				return nil, fmt.Errorf("resolve fallback gig picture UUID: %w", err)
			}
		}
	}
	snapshot.GigPublished = strings.EqualFold(snapshot.Status, "published")
	snapshot.PackageAvailable = true
	var questions []FallbackOrderQuestion
	if err := tx.SelectContext(ctx, &questions, `SELECT m.uuid_id::text AS id, q.content AS text, q.sort_order FROM service_questions q JOIN migration_id_mapping m ON m.entity_type='question' AND m.legacy_id=q.question_id WHERE q.gig_id=$1 ORDER BY q.sort_order, q.question_id`, legacyGigID); err != nil {
		return nil, fmt.Errorf("read fallback order questions: %w", err)
	}
	snapshot.Questions = questions
	snapshot.RevisionCount = int32(len(questions))
	return &snapshot, nil
}

func parseOptionalLegacyID(value string) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid numeric identity %q", value)
	}
	return id, nil
}
