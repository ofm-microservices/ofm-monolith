package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// NormalizeFallbackOrderPayload converts legacy order references into the
// canonical UUID contract consumed by order-service recovery. Missing package
// mappings are created in the caller's fallback transaction, so the command
// can never be published with a numeric package ID.
func (s *Store) NormalizeFallbackOrderPayload(ctx context.Context, tx *sqlx.Tx, payload []byte, orderID, buyerID string) ([]byte, error) {
	if tx == nil {
		return nil, fmt.Errorf("fallback order transaction is nil")
	}
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, fmt.Errorf("decode fallback order payload: %w", err)
	}
	if strings.TrimSpace(orderID) != "" {
		fields["order_id"] = strings.TrimSpace(orderID)
	}
	if strings.TrimSpace(buyerID) != "" {
		fields["buyer_id"] = strings.TrimSpace(buyerID)
	}

	legacySeller, err := numericField(fields, "seller_id")
	if err != nil {
		return nil, err
	}
	if legacySeller > 0 {
		fields["seller_id"], err = s.ensureFallbackMapping(ctx, tx, "user", legacySeller)
		if err != nil {
			return nil, err
		}
	}
	// The legacy order schema stores gig_id as BIGINT, but recovery commands
	// use the public UUID contract. Convert it in the same transaction as the
	// order fallback write; otherwise order-service/order-saga-service receive
	// values such as "30326241" and try to parse them as UUIDs.
	legacyGig, err := numericField(fields, "gig_id")
	if err != nil {
		return nil, err
	}
	if legacyGig > 0 {
		fields["gig_id"], err = s.ensureFallbackMapping(ctx, tx, "gig", legacyGig)
		if err != nil {
			return nil, err
		}
	}
	legacyPackage, err := numericField(fields, "package_id")
	if err != nil {
		return nil, err
	}
	if legacyPackage > 0 {
		fields["package_id"], err = s.ensureFallbackMapping(ctx, tx, "package", legacyPackage)
		if err != nil {
			return nil, err
		}
	}
	gigID := strings.TrimSpace(fmt.Sprint(fields["gig_id"]))
	packageID := strings.TrimSpace(fmt.Sprint(fields["package_id"]))
	snapshot, err := s.ResolveFallbackOrderSnapshot(ctx, tx, gigID, packageID)
	if err != nil {
		return nil, err
	}
	if !snapshot.GigPublished || !snapshot.PackageAvailable {
		return nil, ErrFallbackGigNotPublished
	}
	fields["seller_id"] = snapshot.SellerID
	fields["seller_username"] = snapshot.SellerUsername
	fields["gig_title"] = snapshot.GigTitle
	fields["picture_file_id"] = snapshot.PictureFileID
	fields["package_tier"] = snapshot.PackageTitle
	fields["package_description"] = snapshot.PackageDescription
	fields["package_delivery_days"] = snapshot.DeliveryDays
	fields["price_cents"] = snapshot.PriceCents
	fields["currency"] = snapshot.Currency
	fields["snapshot"] = snapshot
	encoded, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode fallback order payload: %w", err)
	}
	return encoded, nil
}

func numericField(fields map[string]any, name string) (int64, error) {
	value := strings.TrimSpace(fmt.Sprint(fields[name]))
	if value == "" || value == "<nil>" {
		return 0, nil
	}
	if strings.Contains(value, "-") || strings.Contains(value, " ") {
		return 0, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, nil
	}
	return id, nil
}

func (s *Store) ensureFallbackMapping(ctx context.Context, tx *sqlx.Tx, entity string, legacyID int64) (string, error) {
	var uuidID string
	if err := tx.GetContext(ctx, &uuidID, `SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2`, entity, legacyID); err == nil {
		return uuidID, nil
	}
	newID, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate %s fallback UUID: %w", entity, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migration_id_mapping (entity_type,uuid_id,legacy_id) OVERRIDING SYSTEM VALUE VALUES ($1,$2::uuid,$3) ON CONFLICT (entity_type,legacy_id) DO UPDATE SET uuid_id=EXCLUDED.uuid_id`, entity, newID, legacyID); err != nil {
		return "", fmt.Errorf("store %s fallback mapping: %w", entity, err)
	}
	return newID.String(), nil
}

// ResolveFallbackOrderSellerID resolves the seller from the monolith's
// canonical gig projection before an order recovery command is persisted.
// The order service requires seller_id, while the public order-start request
// only carries gig_id and package_id.
func (s *Store) ResolveFallbackOrderSellerID(ctx context.Context, payload []byte) (string, error) {
	var request struct {
		GigID string `json:"gig_id"`
	}
	if err := json.Unmarshal(payload, &request); err != nil {
		return "", err
	}
	gigID := strings.TrimSpace(request.GigID)
	if gigID == "" {
		return "", nil
	}
	resolver, err := NewNumericIDResolver(s.db)
	if err != nil {
		return "", err
	}
	legacyGigID, err := resolver.Resolve(ctx, "gig", gigID)
	if err != nil {
		return "", err
	}
	var sellerID string
	if err := s.GetContext(ctx, &sellerID, `SELECT COALESCE(seller_user_id::text, '') FROM services WHERE gig_id=$1 LIMIT 1`, legacyGigID); err != nil {
		return "", err
	}
	return strings.TrimSpace(sellerID), nil
}
