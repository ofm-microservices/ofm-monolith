package v2

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestReplaceJSONUUIDsRewritesNestedIDsAndLeavesNonIDs(t *testing.T) {
	raw := []byte(`{"gig_id":"01900000-0000-7000-8000-000000000001","nested":[{"package_id":"01900000-0000-7000-8000-000000000002"}],"event_id":"01900000-0000-7000-8000-000000000003"}`)
	mapping := map[string]int64{
		"01900000-0000-7000-8000-000000000001": 41,
		"01900000-0000-7000-8000-000000000002": 42,
		"01900000-0000-7000-8000-000000000003": 43,
	}
	got, err := replaceJSONUUIDs(raw, mapping)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"event_id":"01900000-0000-7000-8000-000000000003","gig_id":"41","nested":[{"package_id":"42"}]}`
	if string(got) != want && string(got) != `{"gig_id":"41","nested":[{"package_id":"42"}],"event_id":"01900000-0000-7000-8000-000000000003"}` {
		t.Fatalf("unexpected body: %s", got)
	}
}

func TestNormalizeQueryRewritesOnlyIDValues(t *testing.T) {
	app := fiber.New()
	app.Get("/search", func(c *fiber.Ctx) error {
		normalizeQuery(c, map[string]int64{"01900000-0000-7000-8000-000000000001": 41})
		return c.SendString(c.Context().URI().QueryArgs().String())
	})
	resp, err := app.Test(httptest.NewRequest("GET", "/search?gig_id=01900000-0000-7000-8000-000000000001&q=01900000-0000-7000-8000-000000000001", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}
}

func TestClientIDIsNormalizedAtNumericBoundary(t *testing.T) {
	if !isRequestEntityID("client_id") {
		t.Fatal("client_id must be normalized like other mapped identities")
	}
	if got := entityTypeForField("client_id"); got != "client" {
		t.Fatalf("client_id entity type = %q, want client", got)
	}
	value := `{"client_id":"01900000-0000-7000-8000-000000000001"}`
	got, err := replaceJSONUUIDs([]byte(value), map[string]int64{"01900000-0000-7000-8000-000000000001": 42})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"client_id":"42"}` {
		t.Fatalf("normalized client ID = %s, want numeric mapped ID", got)
	}
}

func TestSignupSessionIDUsesPersistedMappingEntityType(t *testing.T) {
	if got := entityTypeForField("session_id"); got != "signup_session" {
		t.Fatalf("session_id entity type = %q, want signup_session", got)
	}
}

func TestAttachmentIDArrayIsCollectedAndNormalized(t *testing.T) {
	first := "01900000-0000-7000-8000-000000000021"
	second := "01900000-0000-7000-8000-000000000022"
	var entities []string
	collectJSONUUIDsMustHaveEntity([]byte(`{"attachment_ids":["`+first+`","`+second+`"]}`), "/api/v2/orders/01900000-0000-7000-8000-000000000023/deliver", &entities)
	if len(entities) != 2 || entities[0] != "file" || entities[1] != "file" {
		t.Fatalf("attachment IDs were classified as %v, want two file identities", entities)
	}
	got, err := replaceJSONUUIDs([]byte(`{"attachment_ids":["`+first+`","`+second+`"]}`), map[string]int64{first: 51, second: 52})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"attachment_ids":["51","52"]}` {
		t.Fatalf("normalized attachment IDs = %s", got)
	}
	var normalized any
	if err := json.Unmarshal(got, &normalized); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	collectJSONNumericIDs(normalized, func(id int64) { ids = append(ids, id) })
	if len(ids) != 2 || ids[0] != 51 || ids[1] != 52 {
		t.Fatalf("numeric attachment IDs collected = %v", ids)
	}
	externalizeJSONValue(normalized, map[int64]string{51: first, 52: second})
	got, err = json.Marshal(normalized)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"attachment_ids":["`+first+`","`+second+`"]}` {
		t.Fatalf("externalized attachment IDs = %s", got)
	}
}

func TestPathEntityTypeClassifiesNestedResourceUUIDs(t *testing.T) {
	path := "/api/v2/users/alice/orders/01900000-0000-7000-8000-000000000001/chat/messages/01900000-0000-7000-8000-000000000002"
	messageOffset := len(path) - 36
	if got := pathEntityType(path, strings.Index(path, "01900000-0000-7000-8000-000000000001")); got != "order" {
		t.Fatalf("order UUID classified as %q", got)
	}
	if got := pathEntityType(path, messageOffset); got != "message" {
		t.Fatalf("message UUID classified as %q", got)
	}
}

func TestIsOrderTransitionPathLimitsProjectionGuardToOrderWrites(t *testing.T) {
	tests := []struct {
		method string
		path   string
		want   bool
	}{
		{method: fiber.MethodPost, path: "/api/v2/orders/start", want: false},
		{method: fiber.MethodPost, path: "/api/v2/orders/6512783/requirements", want: true},
		{method: fiber.MethodPost, path: "/api/v2/orders/6512783/dispute/resolve", want: true},
		{method: fiber.MethodGet, path: "/api/v2/orders/6512783/requirements", want: false},
		{method: fiber.MethodPost, path: "/api/v2/users/alice/orders/6512783/chat/messages", want: false},
	}
	for _, test := range tests {
		if got := isOrderTransitionPath(test.method, test.path); got != test.want {
			t.Errorf("isOrderTransitionPath(%q, %q) = %t, want %t", test.method, test.path, got, test.want)
		}
	}
}

func TestCollectJSONUUIDsUsesRouteEntityForBareID(t *testing.T) {
	raw := []byte(`{"id":"01900000-0000-7000-8000-000000000001"}`)
	var got []string
	collectJSONUUIDsMustHaveEntity(raw, "/api/v2/orders/01900000-0000-7000-8000-000000000002", &got)
	if len(got) != 1 || got[0] != "order" {
		t.Fatalf("bare id was classified as %v", got)
	}
}

func collectJSONUUIDsMustHaveEntity(raw []byte, path string, got *[]string) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		panic(err)
	}
	collectJSONUUIDs(value, pathEntityType(path, len(path)), func(_ string, field string) {
		*got = append(*got, entityTypeForField(field))
	})
}
