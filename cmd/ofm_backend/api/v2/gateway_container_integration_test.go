//go:build integration

package v2

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// TestGatewayDockerImageSmokeIntegration verifies that the published gateway
// image starts and exposes the v2 HTTP surface. Downstream gRPC behavior is
// tested separately because this test intentionally omits the service fleet.
func TestGatewayDockerImageSmokeIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	gatewayImage := os.Getenv("GATEWAY_IMAGE")
	if gatewayImage == "" {
		gatewayImage = "kawaiinex/ofm-api-gateway:latest"
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        gatewayImage,
			ExposedPorts: []string{"8080/tcp"},
			Env: map[string]string{
				"APP_ENV":                   "test",
				"LOG_LEVEL":                 "error",
				"HTTP_HOST":                 "0.0.0.0",
				"HTTP_PORT":                 "8080",
				"ORDER_SERVICE_ADDRESS":     "127.0.0.1:1",
				"CHAT_SERVICE_ADDRESS":      "127.0.0.1:1",
				"MIGRATION_REDIS_HOST":      "127.0.0.1",
				"MIGRATION_REDIS_PORT":      "6379",
				"JWT_ACCESS_SECRET":         "integration-test-secret",
				"MIGRATION_SEARCH_MODE":     "monolith",
				"MIGRATION_USER_MODE":       "monolith",
				"MIGRATION_GIG_MODE":        "monolith",
				"MIGRATION_ORDER_MODE":      "monolith",
				"MIGRATION_PAYMENT_MODE":    "monolith",
				"MIGRATION_REVIEW_MODE":     "monolith",
				"MIGRATION_ONBOARDING_MODE": "monolith",
			},
			WaitingFor: wait.ForListeningPort("8080/tcp"),
		},
		Started: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	port, err := container.MappedPort(ctx, "8080/tcp")
	require.NoError(t, err)
	host, err := container.Host(ctx)
	require.NoError(t, err)
	url := "http://" + host + ":" + port.Port() + "/v2/search"
	response, err := http.Get(url)
	require.NoError(t, err)
	defer response.Body.Close()

	// A 404 would mean the image started without registering the v2 route.
	require.NotEqual(t, http.StatusNotFound, response.StatusCode)
}
