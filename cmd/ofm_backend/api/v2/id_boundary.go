package v2

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"ofm_backend/internal/persistence"
)

var uuidInPath = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// NumericIDBoundary converts external UUID identifiers at the HTTP boundary.
// It collects all request UUIDs first and performs one batch lookup before the
// handler runs, so nested JSON payloads cannot create an N+1 query pattern.
func (h *Handler) NumericIDBoundary() fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		if h.ids == nil {
			return ctx.Next()
		}
		normalized, _ := ctx.Locals("numeric_id_boundary_normalized").(bool)
		if !normalized {
			body := append([]byte(nil), ctx.Body()...)
			path := ctx.Path()
			refs := collectRequestUUIDs(ctx, path, body)
			// FallbackCapture opens the request transaction before this middleware.
			// Resolve mappings through UserContext so boundary reads participate in
			// that same transaction instead of waiting on its own uncommitted rows.
			typedMapping, err := h.ids.ResolveBatchTyped(ctx.UserContext(), refs)
			if err != nil {
				return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "identifier mapping unavailable"})
			}
			mapping := make(map[string]int64, len(refs))
			for _, ref := range refs {
				if id, ok := typedMapping[identityRefKey(ref)]; ok {
					mapping[strings.ToLower(ref.Value)] = id
				}
			}
			// A recovery write may arrive before Debezium has projected the canonical
			// aggregate into the monolith. Establish the identity mapping at the
			// compatibility boundary so the fallback command itself is not rejected as
			// an unknown UUID. The write remains idempotent through the unique mapping
			// key and the fallback transaction owns the subsequent legacy mutation.
			if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" && isRecoveryWrite(ctx.Method()) {
				for _, ref := range refs {
					key := identityRefKey(ref)
					if _, ok := typedMapping[key]; ok || ref.EntityType == "" {
						continue
					}
					id, resolveErr := h.ids.ResolveOrCreate(ctx.UserContext(), ref.EntityType, ref.Value)
					if resolveErr != nil {
						return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "identifier mapping unavailable"})
					}
					mapping[strings.ToLower(ref.Value)] = id
				}
			}
			if err := ensureAllMapped(refs, mapping); err != nil {
				return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "unknown identifier"})
			}
			ctx.Locals("numeric_id_request_mapping", mapping)
			pathChanged := false
			if normalizedPath := replaceUUIDs(path, mapping); normalizedPath != path {
				ctx.Path(normalizedPath)
				ctx.Request().URI().SetPath(normalizedPath)
				pathChanged = true
			}
			normalizeQuery(ctx, mapping)
			if len(body) > 0 && strings.Contains(strings.ToLower(string(ctx.Request().Header.ContentType())), "json") {
				normalizedBody, normalizeErr := replaceJSONUUIDs(body, mapping)
				if normalizeErr != nil {
					return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
				}
				ctx.Request().SetBody(normalizedBody)
				// Fasthttp keeps the request length header separately from the body
				// buffer. Keep them consistent so downstream Fiber BodyParser sees
				// the normalized numeric payload rather than the original UUID size.
				ctx.Request().Header.SetContentLength(len(normalizedBody))
			}
			if pathChanged {
				ctx.Locals("numeric_id_boundary_normalized", true)
				return ctx.RestartRouting()
			}
		}
		// A fallback order transition can arrive after the gateway owner has
		// committed the order but before Debezium has projected it here. Return a
		// stable retryable response before a dependent write hits a foreign key or
		// turns an absent projection into a generic 4xx/5xx error.
		if strings.EqualFold(strings.TrimSpace(ctx.Get("X-Recovery-Replay")), "true") && isOrderTransitionPath(ctx.Method(), ctx.Path()) {
			segments := strings.Split(strings.Trim(ctx.Path(), "/"), "/")
			orderID := segments[3]
			var exists bool
			if err := h.db.GetContext(ctx.UserContext(), &exists, `SELECT EXISTS (SELECT 1 FROM orders WHERE order_id=$1)`, orderID); err != nil || !exists {
				return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "order projection not ready"})
			}
		}
		if err := ctx.Next(); err != nil {
			return err
		}
		responseBody := ctx.Response().Body()
		trimmedResponse := strings.TrimSpace(string(responseBody))
		// Legacy handlers do not consistently set application/json (some use
		// Fiber's default response type). The public migration contract still
		// requires UUID identities, so response externalization must be based on
		// the JSON payload itself, not only on the Content-Type header.
		if trimmedResponse == "" || (trimmedResponse[0] != '{' && trimmedResponse[0] != '[') {
			return nil
		}
		body, responseErr := h.externalizeJSONBody(ctx.Context(), responseBody)
		if responseErr == nil {
			ctx.Response().SetBody(body)
			ctx.Response().Header.SetContentType(fiber.MIMEApplicationJSON)
		}
		return nil
	}
}

func isOrderTransitionPath(method, path string) bool {
	if method != fiber.MethodPost && method != fiber.MethodPut && method != fiber.MethodPatch && method != fiber.MethodDelete {
		return false
	}
	segments := strings.Split(strings.Trim(path, "/"), "/")
	return len(segments) >= 5 && segments[0] == "api" && segments[1] == "v2" && segments[2] == "orders" && segments[3] != "start"
}

func isRecoveryWrite(method string) bool {
	return method == "POST" || method == "PUT" || method == "PATCH" || method == "DELETE"
}

func collectRequestUUIDs(ctx *fiber.Ctx, path string, body []byte) []persistence.IdentityRef {
	seen := make(map[string]struct{})
	refs := make(map[string]persistence.IdentityRef)
	add := func(value, field string) {
		value = strings.ToLower(value)
		if _, err := uuid.Parse(value); err == nil {
			key := identityRefKey(persistence.IdentityRef{Value: value, EntityType: entityTypeForField(field)})
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				refs[key] = persistence.IdentityRef{Value: value, EntityType: entityTypeForField(field)}
			}
		}
	}
	for _, location := range uuidInPath.FindAllStringIndex(path, -1) {
		add(path[location[0]:location[1]], pathEntityType(path, location[0]))
	}
	defaultEntity := pathEntityType(path, len(path))
	ctx.Context().QueryArgs().VisitAll(func(key, value []byte) {
		if isRequestEntityID(string(key)) {
			field := string(key)
			if field == "id" {
				field = defaultEntity
			}
			add(string(value), field)
		}
	})
	if len(body) > 0 && strings.Contains(strings.ToLower(string(ctx.Request().Header.ContentType())), "json") {
		var value any
		if json.Unmarshal(body, &value) == nil {
			collectJSONUUIDs(value, defaultEntity, add)
		}
	}
	values := make([]persistence.IdentityRef, 0, len(refs))
	for _, ref := range refs {
		values = append(values, ref)
	}
	return values
}

// pathEntityType identifies the resource owning a UUID path parameter. A
// path can contain several UUIDs (for example users/{user}/orders/{order}/
// chat/messages/{message}), so the nearest resource segment is authoritative.
func pathEntityType(path string, offset int) string {
	prefix := strings.Trim(path[:offset], "/")
	segments := strings.Split(prefix, "/")
	for index := len(segments) - 1; index >= 0; index-- {
		switch strings.ToLower(segments[index]) {
		case "users":
			return "user"
		case "gigs", "gig":
			return "gig"
		case "orders", "order":
			return "order"
		case "reviews", "review":
			return "review"
		case "chats", "chat":
			return "chat"
		case "messages", "message":
			// The legacy monolith stores chat-message identity mappings under
			// "message". Keep this HTTP boundary aligned with the projection's
			// mapping key so fallback mutations address the projected row.
			return "message"
		case "files", "attachments", "file":
			return "file"
		case "onboarding", "payments", "payment":
			return "payment"
		case "packages", "package":
			return "package"
		case "questions", "question":
			return "question"
		case "registrations", "registration", "sessions":
			return "registration"
		}
	}
	return ""
}

func collectJSONUUIDs(value any, defaultEntity string, add func(string, string)) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if isRequestEntityID(key) {
				if text, ok := child.(string); ok {
					field := key
					if field == "id" {
						field = defaultEntity
					}
					add(text, field)
				} else if values, ok := child.([]any); ok {
					for _, value := range values {
						if text, ok := value.(string); ok {
							add(text, key)
						}
					}
				}
			}
			collectJSONUUIDs(child, defaultEntity, add)
		}
	case []any:
		for _, child := range node {
			collectJSONUUIDs(child, defaultEntity, add)
		}
	}
}

func ensureAllMapped(values []persistence.IdentityRef, mapping map[string]int64) error {
	for _, value := range values {
		if _, ok := mapping[strings.ToLower(value.Value)]; !ok {
			return fmt.Errorf("UUID %s is not mapped", value.Value)
		}
	}
	return nil
}

func identityRefKey(ref persistence.IdentityRef) string {
	return ref.EntityType + "\x00" + strings.ToLower(ref.Value)
}

func entityTypeForField(field string) string {
	field = strings.ToLower(field)
	if field == "" || field == "id" {
		return ""
	}
	field = strings.TrimSuffix(field, "_ids")
	field = strings.TrimSuffix(field, "_id")
	switch field {
	case "user", "buyer", "seller", "owner", "sender", "freelancer", "initiator":
		return "user"
	case "client":
		return "client"
	case "gig":
		return "gig"
	case "order":
		return "order"
	case "package":
		return "package"
	case "question":
		return "question"
	case "file", "files", "picture_file", "attachment", "attachments":
		return "file"
	case "payment_intent":
		return "payment_intent"
	case "payment_release":
		return "payment_release"
	case "review":
		return "review"
	case "session":
		return "signup_session"
	case "registration":
		return "registration"
	case "saga":
		return "saga"
	default:
		return field
	}
}

func replaceUUIDs(path string, mapping map[string]int64) string {
	return uuidInPath.ReplaceAllStringFunc(path, func(value string) string {
		if id, ok := mapping[strings.ToLower(value)]; ok {
			return strconv.FormatInt(id, 10)
		}
		return value
	})
}

func normalizeQuery(ctx *fiber.Ctx, mapping map[string]int64) {
	args := ctx.Context().QueryArgs()
	var updates [][2]string
	args.VisitAll(func(key, value []byte) {
		if id, ok := mapping[strings.ToLower(string(value))]; ok && isRequestEntityID(string(key)) {
			updates = append(updates, [2]string{string(key), strconv.FormatInt(id, 10)})
		}
	})
	for _, update := range updates {
		args.Set(update[0], update[1])
	}
}

func replaceJSONUUIDs(raw []byte, mapping map[string]int64) ([]byte, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	replaceJSONValue(value, mapping)
	return json.Marshal(value)
}

func replaceJSONValue(value any, mapping map[string]int64) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if isRequestEntityID(key) {
				if text, ok := child.(string); ok {
					if id, found := mapping[strings.ToLower(text)]; found {
						node[key] = strconv.FormatInt(id, 10)
					}
				} else if values, ok := child.([]any); ok {
					for index, value := range values {
						if text, ok := value.(string); ok {
							if id, found := mapping[strings.ToLower(text)]; found {
								values[index] = strconv.FormatInt(id, 10)
							}
						}
					}
				}
			}
			replaceJSONValue(child, mapping)
		}
	case []any:
		for _, child := range node {
			replaceJSONValue(child, mapping)
		}
	}
}

func (h *Handler) externalizeJSONBody(ctx context.Context, raw []byte) ([]byte, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	ids := make([]int64, 0)
	seen := make(map[int64]struct{})
	collectJSONNumericIDs(value, func(id int64) {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	})
	mapping, err := h.ids.ExternalBatch(ctx, ids)
	if err != nil {
		return nil, err
	}
	externalizeJSONValue(value, mapping)
	return json.Marshal(value)
}

func collectJSONNumericIDs(value any, add func(int64)) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if isRequestEntityID(key) {
				if text, ok := child.(string); ok {
					if id, err := strconv.ParseInt(text, 10, 64); err == nil && id > 0 {
						add(id)
					}
				}
				if number, ok := child.(float64); ok && number > 0 {
					add(int64(number))
				}
				if values, ok := child.([]any); ok {
					for _, value := range values {
						if text, ok := value.(string); ok {
							if id, err := strconv.ParseInt(text, 10, 64); err == nil && id > 0 {
								add(id)
							}
						}
						if number, ok := value.(float64); ok && number > 0 {
							add(int64(number))
						}
					}
				}
			}
			collectJSONNumericIDs(child, add)
		}
	case []any:
		for _, child := range node {
			collectJSONNumericIDs(child, add)
		}
	}
}

func externalizeJSONValue(value any, mapping map[int64]string) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if isRequestEntityID(key) {
				if text, ok := child.(string); ok {
					if id, err := strconv.ParseInt(text, 10, 64); err == nil {
						if external, found := mapping[id]; found {
							node[key] = external
						}
					}
				}
				if number, ok := child.(float64); ok {
					if external, found := mapping[int64(number)]; found {
						node[key] = external
					}
				}
				if values, ok := child.([]any); ok {
					for index, value := range values {
						var id int64
						switch typed := value.(type) {
						case string:
							id, _ = strconv.ParseInt(typed, 10, 64)
						case float64:
							id = int64(typed)
						}
						if external, found := mapping[id]; found {
							values[index] = external
						}
					}
				}
			}
			externalizeJSONValue(child, mapping)
		}
	case []any:
		for _, child := range node {
			externalizeJSONValue(child, mapping)
		}
	}
}

func isRequestEntityID(field string) bool {
	return (field == "id" || strings.HasSuffix(field, "_id") || strings.HasSuffix(field, "_ids")) && field != "event_id" && field != "event_ids"
}
