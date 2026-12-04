//go:build integration

package v2

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"ofm_backend/internal/persistence"
)

// TestGatewayImageUsesMonolithUserFallback proves the published gateway can
// reach a real monolith HTTP process from inside Docker and preserve its
// successful profile contract through the fallback transport.
func TestGatewayImageUsesMonolithUserFallback(t *testing.T) {
	testcontainers.SkipIfProviderIsNotHealthy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pg, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: testcontainers.ContainerRequest{
		Image: "postgres:16-alpine", ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{"POSTGRES_USER": "test", "POSTGRES_PASSWORD": "test", "POSTGRES_DB": "test"}, WaitingFor: wait.ForListeningPort("5432/tcp"),
	}, Started: true})
	require.NoError(t, err)
	defer pg.Terminate(ctx)
	host, err := pg.Host(ctx)
	require.NoError(t, err)
	port, err := pg.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	db, err := sqlx.ConnectContext(ctx, "pgx", fmt.Sprintf("postgres://test:test@%s:%s/test?sslmode=disable", host, port.Port()))
	require.NoError(t, err)
	defer db.Close()
	applyV2IntegrationMigrations(t, db)
	_, err = db.ExecContext(ctx, `INSERT INTO users (user_id,username,email) VALUES ('00000000-0000-0000-0000-000000000002','gateway-fallback','fallback@example.test')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency,published_at) VALUES ('00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000002','fallback-gig','published','Fallback gig','fallback description','USD',now())`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency,published_at) VALUES ('00000000-0000-0000-0000-000000000003','00000000-0000-0000-0000-000000000002','fallback-gig-two','published','Fallback gig two','fallback description two','USD',now() - interval '1 second')`)
	require.NoError(t, err)
	handler := NewHandlerWithStore(persistence.New(db), nil, nil, nil)
	_, err = handler.listGigPreviews(ctx, "00000000-0000-0000-0000-000000000002", "", "created_at", "desc", 1, 10)
	require.NoError(t, err)

	app := fiber.New()
	RegisterRoutes(app.Group("/api/v2"), NewHandlerWithStore(persistence.New(db), nil, nil, nil))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = app.Listener(listener) }()
	defer app.Shutdown()
	monolithPort := listener.Addr().(*net.TCPAddr).Port

	gatewayImage := os.Getenv("GATEWAY_IMAGE")
	if gatewayImage == "" {
		gatewayImage = "kawaiinex/ofm-api-gateway:latest"
	}
	request := testcontainers.GenericContainerRequest{ContainerRequest: testcontainers.ContainerRequest{
		Image: gatewayImage, ExposedPorts: []string{"8080/tcp"},
		Env: map[string]string{
			"APP_ENV": "test", "LOG_LEVEL": "error", "HTTP_HOST": "0.0.0.0", "HTTP_PORT": "8080",
			"USER_SERVICE_ADDRESS": "127.0.0.1:1", "CHAT_SERVICE_ADDRESS": "127.0.0.1:1", "ORDER_SERVICE_ADDRESS": "127.0.0.1:1",
			"MONOLITH_BASE_URL": "http://" + testcontainers.HostInternal + ":" + strconv.Itoa(monolithPort), "MONOLITH_HTTP_TIMEOUT": "2s",
			"JWT_ACCESS_SECRET": "integration-test-secret", "MIGRATION_REDIS_HOST": "127.0.0.1", "MIGRATION_REDIS_PORT": "6379",
			"MIGRATION_SEARCH_MODE": "monolith", "MIGRATION_USER_MODE": "monolith",
		}, WaitingFor: wait.ForListeningPort("8080/tcp"),
	}, Started: true}
	require.NoError(t, testcontainers.WithHostPortAccess(monolithPort)(&request))
	gateway, err := testcontainers.GenericContainer(ctx, request)
	require.NoError(t, err)
	defer gateway.Terminate(ctx)
	gatewayHost, err := gateway.Host(ctx)
	require.NoError(t, err)
	gatewayPort, err := gateway.MappedPort(ctx, "8080/tcp")
	require.NoError(t, err)
	response, err := http.Get("http://" + gatewayHost + ":" + gatewayPort.Port() + "/v2/users/gateway-fallback")
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)
	monolithProfile, err := http.Get("http://127.0.0.1:" + strconv.Itoa(monolithPort) + "/api/v2/users/gateway-fallback")
	require.NoError(t, err)
	defer monolithProfile.Body.Close()
	require.Equal(t, http.StatusOK, monolithProfile.StatusCode)
	gatewayProfileBody, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	monolithProfileBody, err := io.ReadAll(monolithProfile.Body)
	require.NoError(t, err)
	var gatewayProfileJSON, monolithProfileJSON any
	require.NoError(t, json.Unmarshal(gatewayProfileBody, &gatewayProfileJSON))
	require.NoError(t, json.Unmarshal(monolithProfileBody, &monolithProfileJSON))
	require.Equal(t, monolithProfileJSON, gatewayProfileJSON)

	// Compare unauthenticated and missing-resource behavior across the two
	// processes. The gateway uses /v2 while the monolith mounts /api/v2.
	statusCases := []struct {
		name     string
		gateway  string
		monolith string
	}{
		{name: "unauthenticated profile", gateway: "/v2/auth/me", monolith: "/api/v2/auth/me"},
		{name: "missing user", gateway: "/v2/users/does-not-exist", monolith: "/api/v2/users/does-not-exist"},
	}
	for _, tc := range statusCases {
		t.Run(tc.name, func(t *testing.T) {
			gatewayResponse, err := http.Get("http://" + gatewayHost + ":" + gatewayPort.Port() + tc.gateway)
			require.NoError(t, err)
			defer gatewayResponse.Body.Close()
			monolithResponse, err := http.Get("http://127.0.0.1:" + strconv.Itoa(monolithPort) + tc.monolith)
			require.NoError(t, err)
			defer monolithResponse.Body.Close()
			require.Equal(t, monolithResponse.StatusCode, gatewayResponse.StatusCode)
		})
	}

	gatewaySearch, err := http.Get("http://" + gatewayHost + ":" + gatewayPort.Port() + "/v2/search?query=fallback&sort=0&order=0")
	require.NoError(t, err)
	defer gatewaySearch.Body.Close()
	monolithSearch, err := http.Get("http://127.0.0.1:" + strconv.Itoa(monolithPort) + "/api/v2/search?query=fallback&sort=0&order=0")
	require.NoError(t, err)
	defer monolithSearch.Body.Close()
	require.Equal(t, http.StatusOK, gatewaySearch.StatusCode)
	require.Equal(t, http.StatusOK, monolithSearch.StatusCode)
	var gatewayBody, monolithBody struct {
		Items   []map[string]any `json:"items"`
		Cursor  string           `json:"cursor"`
		HasMore bool             `json:"has_more"`
	}
	decodeBytes := func(response *http.Response, target any) []byte {
		body, readErr := io.ReadAll(response.Body)
		require.NoError(t, readErr)
		require.NoError(t, json.Unmarshal(body, target), string(body))
		return body
	}
	gatewaySearchBytes := decodeBytes(gatewaySearch, &gatewayBody)
	monolithSearchBytes := decodeBytes(monolithSearch, &monolithBody)
	require.Equal(t, monolithBody.Items, gatewayBody.Items)
	require.Equal(t, monolithBody.Cursor, gatewayBody.Cursor)
	require.Equal(t, monolithBody.HasMore, gatewayBody.HasMore)
	var gatewaySearchJSON, monolithSearchJSON any
	require.NoError(t, json.Unmarshal(gatewaySearchBytes, &gatewaySearchJSON))
	require.NoError(t, json.Unmarshal(monolithSearchBytes, &monolithSearchJSON))
	require.Equal(t, monolithSearchJSON, gatewaySearchJSON)

}
