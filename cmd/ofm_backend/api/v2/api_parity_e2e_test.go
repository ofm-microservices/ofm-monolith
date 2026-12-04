package v2

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestGatewayAndMonolithV2SearchParity is an environment-gated E2E contract
// check. Set GATEWAY_V2_BASE_URL and MONOLITH_V2_BASE_URL to run the same
// public request against both deployed surfaces.
func TestGatewayAndMonolithV2SearchParity(t *testing.T) {
	gateway := strings.TrimRight(os.Getenv("GATEWAY_V2_BASE_URL"), "/")
	monolith := strings.TrimRight(os.Getenv("MONOLITH_V2_BASE_URL"), "/")
	if gateway == "" || monolith == "" {
		if os.Getenv("MIGRATION_REQUIRE_LIVE_E2E") == "true" {
			t.Fatal("MIGRATION_REQUIRE_LIVE_E2E=true requires GATEWAY_V2_BASE_URL and MONOLITH_V2_BASE_URL")
		}
		t.Skip("set GATEWAY_V2_BASE_URL and MONOLITH_V2_BASE_URL for live API parity")
	}
	paths := []struct{ gateway, monolith string }{
		{gateway: "/v2/search?query=&sort=0&order=0", monolith: "/api/v2/search?query=&sort=0&order=0"},
		{gateway: "/v2/search?query=fixture&sort=1&order=0", monolith: "/api/v2/search?query=fixture&sort=1&order=0"},
	}
	for _, path := range paths {
		leftStatus, leftBody := fetchParityResponse(t, gateway+path.gateway)
		rightStatus, rightBody := fetchParityResponse(t, monolith+path.monolith)
		if leftStatus != rightStatus {
			t.Errorf("gateway %s / monolith %s status mismatch: gateway=%d monolith=%d", path.gateway, path.monolith, leftStatus, rightStatus)
		}
		assertSearchContract(t, path.gateway, leftBody)
		assertSearchContract(t, path.monolith, rightBody)
	}
}

// TestGatewayAndMonolithV2ReadStatusParity compares unauthenticated read
// behavior across the shared v2 route surface. It intentionally compares
// status codes only because response bodies depend on deployment fixtures.
func TestGatewayAndMonolithV2ReadStatusParity(t *testing.T) {
	gateway := strings.TrimRight(os.Getenv("GATEWAY_V2_BASE_URL"), "/")
	monolith := strings.TrimRight(os.Getenv("MONOLITH_V2_BASE_URL"), "/")
	if gateway == "" || monolith == "" {
		if os.Getenv("MIGRATION_REQUIRE_LIVE_E2E") == "true" {
			t.Fatal("MIGRATION_REQUIRE_LIVE_E2E=true requires GATEWAY_V2_BASE_URL and MONOLITH_V2_BASE_URL")
		}
		t.Skip("set GATEWAY_V2_BASE_URL and MONOLITH_V2_BASE_URL for live API parity")
	}
	paths := []struct{ gateway, monolith string }{
		{gateway: "/v2/auth/me", monolith: "/api/v2/auth/me"},
		{gateway: "/v2/users/fixture", monolith: "/api/v2/users/fixture"},
		{gateway: "/v2/users/fixture/gigs", monolith: "/api/v2/users/fixture/gigs"},
		{gateway: "/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000", monolith: "/api/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000"},
		{gateway: "/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000/requirements", monolith: "/api/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000/requirements"},
		{gateway: "/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000/delivery", monolith: "/api/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000/delivery"},
		{gateway: "/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000/chat", monolith: "/api/v2/users/fixture/orders/00000000-0000-0000-0000-000000000000/chat"},
	}
	for _, path := range paths {
		leftStatus, _ := fetchParityResponse(t, gateway+path.gateway)
		rightStatus, _ := fetchParityResponse(t, monolith+path.monolith)
		if leftStatus != rightStatus {
			t.Errorf("gateway %s / monolith %s status mismatch: gateway=%d monolith=%d", path.gateway, path.monolith, leftStatus, rightStatus)
		}
	}
}

// TestGatewayAndMonolithV2AuthenticatedReadBodyParity compares response
// bodies for migration-backed authenticated reads when a shared fixture is
// available. The gateway and monolith must receive the same bearer token and
// point at the same projected PostgreSQL fixture for this to be meaningful.
func TestGatewayAndMonolithV2AuthenticatedReadBodyParity(t *testing.T) {
	gateway := strings.TrimRight(os.Getenv("GATEWAY_V2_BASE_URL"), "/")
	monolith := strings.TrimRight(os.Getenv("MONOLITH_V2_BASE_URL"), "/")
	token := strings.TrimSpace(os.Getenv("MIGRATION_PARITY_TOKEN"))
	username := strings.TrimSpace(os.Getenv("MIGRATION_PARITY_USERNAME"))
	if gateway == "" || monolith == "" || token == "" || username == "" {
		if os.Getenv("MIGRATION_REQUIRE_LIVE_E2E") == "true" {
			t.Fatal("MIGRATION_REQUIRE_LIVE_E2E=true requires parity base URLs, MIGRATION_PARITY_TOKEN, and MIGRATION_PARITY_USERNAME")
		}
		t.Skip("set parity base URLs, MIGRATION_PARITY_TOKEN, and MIGRATION_PARITY_USERNAME for authenticated live parity")
	}
	paths := []struct{ gateway, monolith string }{
		{gateway: "/v2/users/" + url.PathEscape(username), monolith: "/api/v2/users/" + url.PathEscape(username)},
		{gateway: "/v2/users/" + url.PathEscape(username) + "/gigs", monolith: "/api/v2/users/" + url.PathEscape(username) + "/gigs"},
		{gateway: "/v2/users/" + url.PathEscape(username) + "/gigs/parity-gig-019e706c-616e-7473-9c1a-838c33b75014", monolith: "/api/v2/users/" + url.PathEscape(username) + "/gigs/parity-gig-019e706c-616e-7473-9c1a-838c33b75014"},
		{gateway: "/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000", monolith: "/api/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000"},
		{gateway: "/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000/requirements", monolith: "/api/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000/requirements"},
		{gateway: "/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000/delivery", monolith: "/api/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000/delivery"},
		{gateway: "/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000/chat", monolith: "/api/v2/users/" + url.PathEscape(username) + "/orders/00000000-0000-0000-0000-000000000000/chat"},
	}
	for _, path := range paths {
		leftStatus, leftBody := fetchAuthenticatedParityResponse(t, gateway+path.gateway, token)
		rightStatus, rightBody := fetchAuthenticatedParityResponse(t, monolith+path.monolith, token)
		if leftStatus != rightStatus {
			t.Errorf("gateway %s / monolith %s status mismatch: gateway=%d monolith=%d", path.gateway, path.monolith, leftStatus, rightStatus)
			continue
		}
		if leftStatus >= http.StatusOK && leftStatus < http.StatusMultipleChoices {
			var leftJSON, rightJSON any
			if err := json.Unmarshal(leftBody, &leftJSON); err != nil {
				t.Errorf("decode gateway %s: %v", path.gateway, err)
				continue
			}
			if err := json.Unmarshal(rightBody, &rightJSON); err != nil {
				t.Errorf("decode monolith %s: %v", path.monolith, err)
				continue
			}
			if !reflect.DeepEqual(leftJSON, rightJSON) {
				t.Errorf("gateway %s / monolith %s body mismatch\ngateway=%s\nmonolith=%s", path.gateway, path.monolith, leftBody, rightBody)
			}
		}
	}
}

func fetchParityResponse(t *testing.T, url string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp.StatusCode, body
}

func fetchAuthenticatedParityResponse(t *testing.T, endpoint, token string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatalf("build %s: %v", endpoint, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", endpoint, err)
	}
	return resp.StatusCode, body
}

func assertSearchContract(t *testing.T, path string, body []byte) {
	t.Helper()
	var response struct {
		Items   []map[string]any `json:"items"`
		Cursor  string           `json:"cursor"`
		HasMore bool             `json:"has_more"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("%s returned non-search JSON: %v; body=%s", path, err, body)
	}
	for index, item := range response.Items {
		for _, key := range []string{"id", "title", "description", "picture", "reviews_count", "rating", "min_price", "slug", "freelancer_id", "seller_username", "published_at"} {
			if _, ok := item[key]; !ok {
				t.Errorf("%s item %d missing gateway field %q", path, index, key)
			}
		}
	}
}
