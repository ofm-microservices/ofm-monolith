package v2

import (
	"github.com/gofiber/fiber/v2"
	"os"
)

// RegisterRoutes mounts the v2 compatibility surface.
func RegisterRoutes(router fiber.Router, h *Handler) {
	auth := router.Group("/auth")
	auth.Use(legacyAuthWriteGuard)
	auth.Post("/sign-up", h.SignUp)
	auth.Post("/sign-up/verify-email", h.VerifyEmail)
	auth.Post("/sign-up/complete", h.CompleteRegistration)
	auth.Post("/sign-in", h.SignIn)
	auth.Post("/refresh", h.Refresh)
	auth.Post("/sign-out", h.SignOut)
	auth.Get("/me", h.Me)

	freelancer := router.Group("/freelancer")
	onboarding := freelancer.Group("/onboarding")
	onboarding.Use(legacyOnboardingWriteGuard)
	onboarding.Post("/start", h.StartFreelancerOnboarding)

	gigs := router.Group("/gigs")
	gigs.Use(legacyGigWriteGuard)
	gigs.Post("/drafts", h.CreateGigDraft)
	gigs.Patch("/:gig_id/basic-info", h.UpdateGigBasicInfo)
	gigs.Get("/:gig_id/draft", h.GetGigDraft)
	gigs.Put("/:gig_id/media", h.ReplaceGigMedia)
	gigs.Put("/:gig_id/packages", h.ReplaceGigPackages)
	gigs.Post("/:gig_id/publish", h.PublishGig)
	gigs.Put("/:gig_id/requirements", h.ReplaceGigQuestions)

	orders := router.Group("/orders")
	orders.Use(legacyOrderWriteGuard)
	orders.Post("/start", h.CreateOrder)
	orders.Post("/:order_id/confirm", h.ConfirmOrder)
	orders.Post("/:order_id/requirements", h.SubmitRequirements)
	orders.Post("/:order_id/message", h.SubmitMessage)
	orders.Post("/:order_id/attachments/complete", h.CompleteOrderAttachmentUpload)
	orders.Post("/:order_id/deliver", h.DeliverOrder)
	orders.Post("/:order_id/accept", h.AcceptDelivery)
	orders.Post("/:order_id/request-revision", h.RequestRevision)
	orders.Post("/:order_id/dispute", h.OpenDispute)
	orders.Post("/:order_id/dispute/resolve", h.ResolveDispute)
	orders.Post("/:order_id/reviews", h.CreateReview)

	chat := router.Group("/users/:username/orders/:order_id/chat")
	chat.Use(legacyOrderWriteGuard)
	chat.Get("", h.GetOrderChat)
	chat.Post("/messages", h.CreateChatMessage)
	chat.Patch("/messages/:message_id", h.EditChatMessage)
	chat.Delete("/messages/:message_id", h.DeleteChatMessage)
	chat.Post("/attachments/upload-url", h.CreateChatAttachmentUploadURL)
	chat.Post("/attachments/complete", h.CompleteChatAttachmentUpload)

	router.Get("/search", h.Search)

	users := router.Group("/users")
	users.Get("/:username/gigs", h.GetMyGigs)
	users.Get("/:username/gigs/*", h.GetGigBySlug)
	users.Get("/:username", h.GetUserProfile)
	users.Get("/:username/orders/:order_id", h.GetOrderPreview)
	users.Get("/:username/orders/:order_id/requirements", h.GetOrderRequirements)
	users.Get("/:username/orders/:order_id/delivery", h.GetOrderDelivery)
}

// RegisterFakeStripeRoutes mounts the local-only fake payment callback. The
// executable mounts it only when STRIPE_FAKE_ENABLED is enabled.
func RegisterFakeStripeRoutes(router fiber.Router, h *Handler) {
	router.Post("/internal/fake-stripe/payment-webhook", h.HandleFakeStripePaymentWebhook)
}

func legacyAuthWriteGuard(ctx *fiber.Ctx) error {
	if os.Getenv("MIGRATION_LEGACY_AUTH_WRITES_DISABLED") != "true" || ctx.Method() == fiber.MethodGet {
		return ctx.Next()
	}
	return ctx.Status(fiber.StatusGone).JSON(fiber.Map{"error": "legacy auth writes are disabled"})
}

func legacyGigWriteGuard(ctx *fiber.Ctx) error {
	if os.Getenv("MIGRATION_LEGACY_GIG_WRITES_DISABLED") != "true" || ctx.Method() == fiber.MethodGet {
		return ctx.Next()
	}
	return ctx.Status(fiber.StatusGone).JSON(fiber.Map{"error": "legacy gig writes are disabled"})
}

func legacyOnboardingWriteGuard(ctx *fiber.Ctx) error {
	if os.Getenv("MIGRATION_LEGACY_ONBOARDING_WRITES_DISABLED") != "true" || ctx.Method() == fiber.MethodGet {
		return ctx.Next()
	}
	return ctx.Status(fiber.StatusGone).JSON(fiber.Map{"error": "legacy onboarding writes are disabled"})
}

func legacyOrderWriteGuard(ctx *fiber.Ctx) error {
	if os.Getenv("MIGRATION_LEGACY_ORDER_WRITES_DISABLED") != "true" || ctx.Method() == fiber.MethodGet {
		return ctx.Next()
	}
	return ctx.Status(fiber.StatusGone).JSON(fiber.Map{"error": "legacy order writes are disabled"})
}
