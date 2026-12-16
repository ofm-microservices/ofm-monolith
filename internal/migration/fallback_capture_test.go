package migration

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"golang.org/x/crypto/bcrypt"
)

func TestAggregateTypeFromPathPrefersNestedOwner(t *testing.T) {
	tests := map[string]string{
		"/api/v2/users/alex1/orders/order-1/chat/messages":               "chat",
		"/api/v2/users/alex1/orders/order-1/chat/attachments/upload-url": "chat",
		"/api/v2/users/alex1/orders/order-1":                             "order",
		"/api/v2/gigs/gig-1/packages":                                    "gig",
	}
	for path, want := range tests {
		if got := aggregateTypeFromPath(path); got != want {
			t.Errorf("aggregateTypeFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestFallbackPayloadHashesSignUpPassword(t *testing.T) {
	app := fiber.New()
	app.Post("/api/v2/auth/sign-up", func(ctx *fiber.Ctx) error {
		payload, err := FallbackPayload(ctx)
		if err != nil {
			return err
		}
		return ctx.Send(payload)
	})

	resp, err := app.Test(httptest.NewRequest("POST", "/api/v2/auth/sign-up", strings.NewReader(`{"email":"a@b.test","password":"secret-pass"}`)))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["password"]; ok {
		t.Fatal("fallback payload contains plaintext password")
	}
	hash, ok := payload["password_hash"].(string)
	if !ok || bcrypt.CompareHashAndPassword([]byte(hash), []byte("secret-pass")) != nil {
		t.Fatal("fallback payload does not contain a valid password hash")
	}
}

func TestEnrichFallbackNestedIDsUsesStableUUIDs(t *testing.T) {
	payload, identities, err := enrichFallbackNestedIDs("/api/v2/gigs/gig-1/packages", []byte(`{"packages":[{"tier":"basic"},{"id":"01a0aa12-713f-7513-9dc9-93fe31c0e72b","tier":"standard"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(identities) != 1 || identities[0].Entity != "package" {
		t.Fatalf("unexpected identities: %#v", identities)
	}
	var document struct {
		Packages []struct {
			ID string `json:"id"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatal(err)
	}
	if document.Packages[0].ID != identities[0].UUID {
		t.Fatalf("payload ID %q does not match mapping ID %q", document.Packages[0].ID, identities[0].UUID)
	}
	if document.Packages[1].ID != "01a0aa12-713f-7513-9dc9-93fe31c0e72b" {
		t.Fatalf("existing package ID was changed: %q", document.Packages[1].ID)
	}
}

func TestEnrichFallbackNestedIDsRejectsIncompletePackage(t *testing.T) {
	if _, _, err := enrichFallbackNestedIDs("/api/v2/gigs/gig-1/packages", []byte(`{"packages":[{"description":"missing tier"}]}`)); err == nil {
		t.Fatal("expected an empty package tier to be rejected before enqueue")
	}
}

func TestFallbackIdentityTypesCoverCompositeFlows(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{path: "/api/v2/auth/sign-up", want: []string{"signup_session", "client", "user"}},
		{path: "/api/v2/gigs/drafts", want: []string{"gig"}},
		{path: "/api/v2/orders/start", want: []string{"order", "saga"}},
	}
	for _, tc := range cases {
		got := fallbackIdentityTypes(tc.path, "POST")
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.path, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v, want %v", tc.path, got, tc.want)
			}
		}
	}
}

func TestFallbackEnvelopeUsesResolvedRecoveryPrincipal(t *testing.T) {
	app := fiber.New()
	app.Post("/api/v2/gigs/drafts", func(ctx *fiber.Ctx) error {
		ctx.Request().Header.Set("X-Recovery-Principal-ID", "96785126")
		ctx.Locals(fallbackRecoveryPrincipalLocalKey, "01900000-0000-7000-8000-000000000026")
		envelope := fallbackEnvelope(ctx, "command", "correlation", "idempotency", "gig", []byte(`{}`))
		if envelope.RecoveryPrincipalID != "01900000-0000-7000-8000-000000000026" {
			t.Fatalf("recovery principal = %q, want mapped UUID", envelope.RecoveryPrincipalID)
		}
		return ctx.SendStatus(fiber.StatusNoContent)
	})
	if _, err := app.Test(httptest.NewRequest("POST", "/api/v2/gigs/drafts", nil)); err != nil {
		t.Fatal(err)
	}
}

func TestEnrichFallbackIdentityPayload(t *testing.T) {
	metadata := &events.FallbackMetadata{ReservedUUIDs: map[string]string{
		"user":   "01900000-0000-7000-8000-000000000001",
		"client": "01900000-0000-7000-8000-000000000002",
		"order":  "01900000-0000-7000-8000-000000000003",
	}}
	payload, err := enrichFallbackIdentityPayload([]byte(`{"email":"a@example.test"}`), metadata)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if got["user_id"] != metadata.ReservedUUIDs["user"] || got["client_id"] != metadata.ReservedUUIDs["client"] || got["order_id"] != metadata.ReservedUUIDs["order"] {
		t.Fatalf("identity payload did not preserve reserved IDs: %#v", got)
	}
}

func TestEnrichFallbackIdentityPayloadOverwritesLegacyNumericIDs(t *testing.T) {
	metadata := &events.FallbackMetadata{ReservedUUIDs: map[string]string{
		"gig":   "01900000-0000-7000-8000-000000000010",
		"order": "01900000-0000-7000-8000-000000000011",
	}}
	payload, err := enrichFallbackIdentityPayload([]byte(`{"gig_id":229357,"order_id":42}`), metadata)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if got["gig_id"] != metadata.ReservedUUIDs["gig"] || got["order_id"] != metadata.ReservedUUIDs["order"] {
		t.Fatalf("legacy IDs survived fallback payload enrichment: %#v", got)
	}
}
