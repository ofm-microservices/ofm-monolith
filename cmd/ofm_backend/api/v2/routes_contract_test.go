package v2

import (
	"fmt"
	"sort"
	"testing"

	"github.com/gofiber/fiber/v2"
)

// TestV2RouteContract locks the monolith surface to the gateway v2 route
// inventory. Handler behavior is tested separately; this catches drift in
// methods, parameter names, and externally visible paths.
func TestV2RouteContract(t *testing.T) {
	app := fiber.New()
	RegisterRoutes(app, &Handler{})
	gotSet := map[string]struct{}{}
	groupPaths := map[string]struct{}{"/auth": {}, "/freelancer": {}, "/freelancer/onboarding": {}, "/gigs": {}, "/orders": {}, "/users/:username/orders/:order_id/chat": {}}
	for _, routes := range app.Stack() {
		for _, route := range routes {
			if _, isGroup := groupPaths[route.Path]; isGroup {
				if !(route.Path == "/users/:username/orders/:order_id/chat" && route.Method == "GET") {
					continue
				}
			}
			if route.Method == "HEAD" || route.Method == "OPTIONS" || route.Method == "CONNECT" || route.Method == "TRACE" {
				continue
			}
			gotSet[fmt.Sprintf("%s %s", route.Method, route.Path)] = struct{}{}
		}
	}
	got := make([]string, 0, len(gotSet))
	for route := range gotSet {
		got = append(got, route)
	}
	sort.Strings(got)
	want := []string{
		"DELETE /users/:username/orders/:order_id/chat/messages/:message_id", "GET /search", "GET /users/:username", "GET /users/:username/gigs", "GET /users/:username/gigs/*", "GET /users/:username/orders/:order_id", "GET /users/:username/orders/:order_id/delivery", "GET /users/:username/orders/:order_id/requirements", "GET /users/:username/orders/:order_id/chat", "GET /gigs/:gig_id/draft", "GET /auth/me",
		"PATCH /gigs/:gig_id/basic-info", "PATCH /users/:username/orders/:order_id/chat/messages/:message_id", "POST /auth/refresh", "POST /auth/sign-in", "POST /auth/sign-out", "POST /auth/sign-up", "POST /auth/sign-up/complete", "POST /auth/sign-up/verify-email", "POST /freelancer/onboarding/start", "POST /gigs/:gig_id/publish", "POST /gigs/drafts", "POST /orders/:order_id/accept", "POST /orders/:order_id/attachments/complete", "POST /orders/:order_id/confirm", "POST /orders/:order_id/deliver", "POST /orders/:order_id/dispute", "POST /orders/:order_id/dispute/resolve", "POST /orders/:order_id/message", "POST /orders/:order_id/request-revision", "POST /orders/:order_id/reviews", "POST /orders/:order_id/requirements", "POST /orders/start", "POST /users/:username/orders/:order_id/chat/attachments/complete", "POST /users/:username/orders/:order_id/chat/attachments/upload-url", "POST /users/:username/orders/:order_id/chat/messages", "PUT /gigs/:gig_id/media", "PUT /gigs/:gig_id/packages", "PUT /gigs/:gig_id/requirements",
	}
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("v2 route contract drift\n got: %v\nwant: %v", got, want)
	}
}
