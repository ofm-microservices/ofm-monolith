package routes

import (
	"ofm_backend/cmd/ofm_backend/api/payment/controller"
	"ofm_backend/cmd/ofm_backend/api/payment/service"
	"ofm_backend/internal/middleware"
	middleware_repo "ofm_backend/internal/middleware/repository"

	"github.com/gofiber/fiber/v2"
	"github.com/jmoiron/sqlx"
)

func RegisterPaymentRoutes(apiGroup fiber.Router, db *sqlx.DB, paymentService service.PaymentService) {
	middlewareRepository := middleware_repo.NewMiddlewareRepository(db)
	authMiddleware := middleware.NewMiddleware(middlewareRepository)

	paymentController := controller.NewPaymentController(paymentService)
	paymentGroup := apiGroup.Group("/payment")

	paymentGroup.Post("/checkout-session", authMiddleware.ProcessRegularJWT(), paymentController.CreateCheckoutSession)
	paymentGroup.Post("/freelancer/onboarding", authMiddleware.ProcessRegularJWT(), paymentController.StartFreelancerOnboarding)
	paymentGroup.Get("/connect-status", authMiddleware.ProcessRegularJWT(), paymentController.GetConnectStatus)
	paymentGroup.Post("/webhook", paymentController.HandlePaymentWebhook)
	paymentGroup.Post("/freelancer/onboarding/webhook", paymentController.HandleConnectWebhook)
}
