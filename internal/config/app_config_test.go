package config

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"
)

func TestConfigRateLimiterBypassToken(t *testing.T) {
	t.Setenv("MAX_CONNECTIONS", "1")
	t.Setenv("MONOLITH_RATE_LIMIT_BYPASS_TOKEN", "test-bypass-token")

	app := fiber.New()
	app.Use(ConfigRateLimiter())
	app.Get("/health", func(ctx *fiber.Ctx) error { return ctx.SendStatus(fiber.StatusNoContent) })

	first, err := app.Test(httptest.NewRequest("GET", "/health", nil))
	require.NoError(t, err)
	require.Equal(t, fiber.StatusNoContent, first.StatusCode)

	limited, err := app.Test(httptest.NewRequest("GET", "/health", nil))
	require.NoError(t, err)
	require.Equal(t, fiber.StatusTooManyRequests, limited.StatusCode)

	bypassed := httptest.NewRequest("GET", "/health", nil)
	bypassed.Header.Set("X-Monolith-Rate-Limit-Bypass", os.Getenv("MONOLITH_RATE_LIMIT_BYPASS_TOKEN"))
	response, err := app.Test(bypassed)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusNoContent, response.StatusCode)
}
