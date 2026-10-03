package migration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"golang.org/x/crypto/bcrypt"
)

type fallbackNestedIdentity struct {
	Entity string
	UUID   string
}

func enrichFallbackNestedIDs(path string, payload []byte) ([]byte, []fallbackNestedIdentity, error) {
	path = strings.ToLower(path)
	if !strings.HasSuffix(path, "/packages") && !strings.HasSuffix(path, "/requirements") {
		return payload, nil, nil
	}
	var document map[string]any
	if err := json.Unmarshal(payload, &document); err != nil {
		return nil, nil, fmt.Errorf("decode nested fallback payload: %w", err)
	}
	field, entity := "packages", "package"
	if strings.HasSuffix(path, "/requirements") {
		field, entity = "questions", "question"
	}
	items, ok := document[field].([]any)
	if !ok {
		return payload, nil, nil
	}
	identities := make([]fallbackNestedIdentity, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if entity == "package" {
			tier, _ := item["tier"].(string)
			if strings.TrimSpace(tier) == "" {
				return nil, nil, fmt.Errorf("fallback package payload contains an empty tier")
			}
		}
		if existing, exists := item["id"].(string); exists && strings.TrimSpace(existing) != "" {
			if _, err := uuid.Parse(strings.TrimSpace(existing)); err != nil {
				return nil, nil, fmt.Errorf("fallback %s payload contains invalid external ID: %w", entity, err)
			}
			continue
		}
		id, err := uuid.NewV7()
		if err != nil {
			return nil, nil, fmt.Errorf("allocate %s UUID: %w", entity, err)
		}
		item["id"] = id.String()
		identities = append(identities, fallbackNestedIdentity{Entity: entity, UUID: id.String()})
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return nil, nil, fmt.Errorf("encode nested fallback payload: %w", err)
	}
	return encoded, identities, nil
}

func persistFallbackNestedIDs(ctx context.Context, tx *sqlx.Tx, identities []fallbackNestedIdentity) error {
	for _, identity := range identities {
		if _, err := tx.ExecContext(ctx, `INSERT INTO migration_id_mapping (entity_type,uuid_id) VALUES ($1,$2::uuid) ON CONFLICT (entity_type,uuid_id) DO NOTHING`, identity.Entity, identity.UUID); err != nil {
			return fmt.Errorf("persist %s mapping: %w", identity.Entity, err)
		}
	}
	return nil
}

// FallbackPayload translates an HTTP fallback request into the JSON command
// payload consumed by the owning service's recovery adapter. Multipart media
// uploads are encoded as base64 so the durable outbox never receives an HTTP
// boundary body that cannot be unmarshaled as JSON.
func FallbackPayload(ctx *fiber.Ctx) ([]byte, error) {
	if !strings.HasPrefix(strings.ToLower(string(ctx.Request().Header.ContentType())), "multipart/form-data") {
		payload := append([]byte(nil), ctx.Body()...)
		if len(payload) == 0 {
			payload = []byte(`{}`)
		}
		if strings.HasSuffix(strings.ToLower(ctx.Path()), "/gigs/drafts") {
			var fields map[string]any
			if err := json.Unmarshal(payload, &fields); err != nil {
				return nil, fmt.Errorf("decode gig draft fallback payload: %w", err)
			}
			if aggregateID, ok := ctx.Locals("migration.fallback.aggregate_id").(string); ok && aggregateID != "" {
				fields["gig_id"] = aggregateID
			}
			encoded, err := json.Marshal(fields)
			if err != nil {
				return nil, fmt.Errorf("encode gig draft fallback payload: %w", err)
			}
			payload = encoded
		}
		// Nested review routes need recovery identity that is not part of the
		// public review body. Preserve the UUID from the original route; the
		// numeric-ID boundary may already have rewritten ctx.Params by now.
		if strings.HasSuffix(strings.ToLower(ctx.Path()), "/reviews") {
			var fields map[string]any
			if err := json.Unmarshal(payload, &fields); err != nil {
				return nil, fmt.Errorf("decode review fallback payload: %w", err)
			}
			fields["order_id"] = recoveryOrderID(ctx)
			fields["buyer_id"] = strings.TrimSpace(ctx.Get("X-Recovery-Principal-ID"))
			fields["buyer_username"] = strings.TrimSpace(ctx.Get("X-Recovery-Username"))
			fields["idempotency_key"] = strings.TrimSpace(ctx.Get("Idempotency-Key"))
			encoded, err := json.Marshal(fields)
			if err != nil {
				return nil, fmt.Errorf("encode review fallback payload: %w", err)
			}
			payload = encoded
		}
		// Chat handlers receive order/user identity from the authenticated URL
		// context and do not repeat it in the public message body. Recovery must
		// preserve that identity for the chat application use case.
		if strings.Contains(strings.ToLower(ctx.Path()), "/chat/") {
			var fields map[string]any
			if err := json.Unmarshal(payload, &fields); err != nil {
				return nil, fmt.Errorf("decode chat fallback payload: %w", err)
			}
			fields["order_id"] = recoveryOrderID(ctx)
			fields["user_id"] = strings.TrimSpace(ctx.Get("X-Recovery-Principal-ID"))
			if sellerID, ok := ctx.Locals("migration.fallback.seller_id").(string); ok {
				fields["seller_id"] = sellerID
			}
			fields["idempotency_key"] = strings.TrimSpace(ctx.Get("Idempotency-Key"))
			encoded, err := json.Marshal(fields)
			if err != nil {
				return nil, fmt.Errorf("encode chat fallback payload: %w", err)
			}
			payload = encoded
		}
		if strings.HasSuffix(strings.ToLower(ctx.Path()), "/orders/start") {
			var fields map[string]any
			if err := json.Unmarshal(payload, &fields); err != nil {
				return nil, fmt.Errorf("decode order fallback payload: %w", err)
			}
			if sellerID, ok := ctx.Locals("migration.fallback.seller_id").(string); ok && strings.TrimSpace(sellerID) != "" {
				fields["seller_id"] = sellerID
			}
			encoded, err := json.Marshal(fields)
			if err != nil {
				return nil, fmt.Errorf("encode order fallback payload: %w", err)
			}
			payload = encoded
		}
		// Sign-up requests carry the plaintext password because the legacy
		// handler hashes it later. Recovery commands must contain the
		// service-owned credential representation and must never persist or
		// publish plaintext credentials in the outbox/Kafka.
		if strings.HasSuffix(strings.ToLower(ctx.Path()), "/auth/sign-up") {
			var fields map[string]any
			if err := json.Unmarshal(payload, &fields); err != nil {
				return nil, fmt.Errorf("decode auth fallback payload: %w", err)
			}
			if raw, ok := fields["password"].(string); ok && raw != "" {
				hash, err := bcrypt.GenerateFromPassword([]byte(raw), bcrypt.DefaultCost)
				if err != nil {
					return nil, fmt.Errorf("hash auth fallback password: %w", err)
				}
				fields["password_hash"] = string(hash)
				delete(fields, "password")
				payload, err = json.Marshal(fields)
				if err != nil {
					return nil, fmt.Errorf("encode auth fallback payload: %w", err)
				}
			}
		}
		return payload, nil
	}

	form, err := ctx.MultipartForm()
	if err != nil {
		return nil, fmt.Errorf("parse fallback multipart form: %w", err)
	}
	type filePayload struct {
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Data        string `json:"data"`
	}
	files := make([]filePayload, 0)
	for _, headers := range form.File {
		for _, header := range headers {
			file, openErr := header.Open()
			if openErr != nil {
				return nil, fmt.Errorf("open fallback file: %w", openErr)
			}
			data, readErr := io.ReadAll(file)
			_ = file.Close()
			if readErr != nil {
				return nil, fmt.Errorf("read fallback file: %w", readErr)
			}
			files = append(files, filePayload{Filename: header.Filename, ContentType: header.Header.Get("Content-Type"), Data: base64.StdEncoding.EncodeToString(data)})
		}
	}
	payload := struct {
		GigID        string        `json:"gig_id,omitempty"`
		FreelancerID string        `json:"freelancer_id,omitempty"`
		Files        []filePayload `json:"files"`
	}{GigID: ctx.Params("gig_id"), FreelancerID: ctx.Get("X-Recovery-Principal-ID"), Files: files}
	return json.Marshal(payload)
}

func recoveryOrderID(ctx *fiber.Ctx) string {
	path := ctx.OriginalURL()
	const marker = "/orders/"
	start := strings.Index(strings.ToLower(path), marker)
	if start < 0 {
		return strings.TrimSpace(ctx.Params("order_id"))
	}
	value := path[start+len(marker):]
	if end := strings.IndexByte(value, '/'); end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}
