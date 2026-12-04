package controller

import "github.com/gofiber/fiber/v2"

// PaymentController owns the HTTP payment surface.
type PaymentController interface {
	CreateCheckoutSession(ctx *fiber.Ctx) error
	StartFreelancerOnboarding(ctx *fiber.Ctx) error
	HandlePaymentWebhook(ctx *fiber.Ctx) error
	HandleConnectWebhook(ctx *fiber.Ctx) error
	GetConnectStatus(ctx *fiber.Ctx) error
}
