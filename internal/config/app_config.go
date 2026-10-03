package config

import (
	"crypto/subtle"
	"ofm_backend/cmd/ofm_backend/utils"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/limiter"
)

func ConfigCors() func(*fiber.Ctx) error {
	return cors.New(cors.Config{
		AllowOrigins:     "http://localhost:3000, https://online-freelance-marketplace.xyz, https://www.online-freelance-marketplace.xyz",
		AllowMethods:     "GET,POST,HEAD,PUT,DELETE,PATCH,OPTIONS",
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization",
		AllowCredentials: true,
	})
}

func ConfigRateLimiter() func(ctx *fiber.Ctx) error {
	maxConnections, _ := strconv.Atoi(os.Getenv("MAX_CONNECTIONS"))
	bypassToken := strings.TrimSpace(os.Getenv("MONOLITH_RATE_LIMIT_BYPASS_TOKEN"))

	rateLimit := limiter.New(limiter.Config{
		Max:        maxConnections,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(ctx *fiber.Ctx) string {
			return ctx.IP()
		},
		LimitReached: func(ctx *fiber.Ctx) error {
			return ctx.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": utils.ErrTooManyRequests.Error(),
			})
		},
	})
	return func(ctx *fiber.Ctx) error {
		provided := strings.TrimSpace(ctx.Get("X-Monolith-Rate-Limit-Bypass"))
		if bypassToken != "" && len(provided) == len(bypassToken) && subtle.ConstantTimeCompare([]byte(provided), []byte(bypassToken)) == 1 {
			return ctx.Next()
		}
		return rateLimit(ctx)
	}
}
