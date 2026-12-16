package v2

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"ofm_backend/internal/persistence"
)

func TestSearchCursorRejectsInvalidAndAcceptsOffset(t *testing.T) {
	app := fiber.New()
	app.Get("/search", func(ctx *fiber.Ctx) error {
		req, err := parseSearchRequest(ctx)
		if err != nil {
			return ctx.SendStatus(fiber.StatusBadRequest)
		}
		return ctx.SendString(req.Cursor)
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/search?cursor=not-base64", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("invalid cursor status = %d", resp.StatusCode)
	}
	valid := persistence.EncodeSearchCursor(persistence.SearchRow{ID: "gig-1", PublishedAt: time.Unix(20, 0)}, 0, "")
	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/search?cursor="+url.QueryEscape(valid), nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("valid cursor status = %d", resp.StatusCode)
	}
}

func TestPublicGigSlugRequiresUUIDv7Suffix(t *testing.T) {
	if !hasValidGigIDSuffix("fixture-v7-019e706c-616e-7473-9c1a-838c33b75013") {
		t.Fatal("expected UUIDv7 gig slug suffix to be accepted")
	}
	if hasValidGigIDSuffix("fixture-00000000-0000-0000-0000-000000000001") {
		t.Fatal("expected UUIDv4/zero gig slug suffix to be rejected")
	}
}

func TestOrderChatRequiresAuthenticationBeforeLoadingChat(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, &Handler{})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/users/fixture/orders/order-1/chat", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("unauthenticated chat status = %d, want %d", resp.StatusCode, fiber.StatusUnauthorized)
	}
}

func TestSearchResponseUsesGatewayJSONContract(t *testing.T) {
	data, err := json.Marshal(SearchResponse{Items: []SearchResult{{
		ID: "gig-1", Title: "Design", Description: "desc", Picture: "pic",
		ReviewsCount: 2, Rating: 4.5, MinPrice: 100, Slug: "design",
		FreelancerID: "user-1", SellerUsername: "seller", PublishedAt: "2026-01-01T00:00:00Z",
	}}, Cursor: "next", HasMore: true})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	items, ok := got["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unexpected items: %#v", got["items"])
	}
	item := items[0].(map[string]any)
	if item["seller_username"] != "seller" || item["freelancer_id"] != "user-1" || got["has_more"] != true {
		t.Fatalf("gateway search contract mismatch: %#v", item)
	}
}

func TestLegacyGigWriteGuard(t *testing.T) {
	t.Setenv("MIGRATION_LEGACY_GIG_WRITES_DISABLED", "true")
	app := fiber.New()
	app.Use(legacyGigWriteGuard)
	app.Post("/gigs/drafts", func(ctx *fiber.Ctx) error { return ctx.SendStatus(fiber.StatusAccepted) })
	app.Get("/gigs/1/draft", func(ctx *fiber.Ctx) error { return ctx.SendStatus(fiber.StatusOK) })

	writeResp, err := app.Test(httptest.NewRequest("POST", "/gigs/drafts", nil))
	if err != nil {
		t.Fatal(err)
	}
	if writeResp.StatusCode != fiber.StatusGone {
		t.Fatalf("expected legacy write rejection, got %d", writeResp.StatusCode)
	}
	readResp, err := app.Test(httptest.NewRequest("GET", "/gigs/1/draft", nil))
	if err != nil {
		t.Fatal(err)
	}
	if readResp.StatusCode != fiber.StatusOK {
		t.Fatalf("expected legacy read to remain available, got %d", readResp.StatusCode)
	}
}

func TestLegacyOnboardingWriteGuard(t *testing.T) {
	t.Setenv("MIGRATION_LEGACY_ONBOARDING_WRITES_DISABLED", "true")
	app := fiber.New()
	app.Use(legacyOnboardingWriteGuard)
	app.Post("/freelancer/onboarding/start", func(ctx *fiber.Ctx) error { return ctx.SendStatus(fiber.StatusOK) })

	resp, err := app.Test(httptest.NewRequest("POST", "/freelancer/onboarding/start", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusGone {
		t.Fatalf("expected legacy onboarding rejection, got %d", resp.StatusCode)
	}
}

func TestLegacyOrderWriteGuard(t *testing.T) {
	t.Setenv("MIGRATION_LEGACY_ORDER_WRITES_DISABLED", "true")
	app := fiber.New()
	app.Use(legacyOrderWriteGuard)
	app.Post("/orders/start", func(ctx *fiber.Ctx) error { return ctx.SendStatus(fiber.StatusCreated) })
	app.Get("/users/test/orders/order/requirements", func(ctx *fiber.Ctx) error { return ctx.SendStatus(fiber.StatusOK) })

	writeResp, err := app.Test(httptest.NewRequest(http.MethodPost, "/orders/start", nil))
	if err != nil {
		t.Fatal(err)
	}
	if writeResp.StatusCode != fiber.StatusGone {
		t.Fatalf("expected legacy order rejection, got %d", writeResp.StatusCode)
	}
	readResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/users/test/orders/order/requirements", nil))
	if err != nil {
		t.Fatal(err)
	}
	if readResp.StatusCode != fiber.StatusOK {
		t.Fatalf("expected legacy order read to remain available, got %d", readResp.StatusCode)
	}
}

func TestAuthSessionRoutesRejectMalformedBodiesLikeGateway(t *testing.T) {
	app := fiber.New()
	h := &Handler{}
	app.Post("/auth/refresh", h.Refresh)
	app.Post("/auth/sign-out", h.SignOut)
	for _, path := range []string{"/auth/refresh", "/auth/sign-out"} {
		resp, err := app.Test(httptest.NewRequest(http.MethodPost, path, strings.NewReader("{")))
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s malformed body status = %d, want %d", path, resp.StatusCode, http.StatusBadRequest)
		}
	}
}
