package controller

import (
	"strconv"

	"ofm_backend/cmd/ofm_backend/api/payment/service"
	main_utils "ofm_backend/cmd/ofm_backend/utils"

	"github.com/gofiber/fiber/v2"
)

type paymentController struct {
	paymentService service.PaymentService
}

func NewPaymentController(paymentService service.PaymentService) PaymentController {
	return &paymentController{paymentService: paymentService}
}

type createCheckoutSessionRequest struct {
	OrderID string `json:"order_id"`
}

type startFreelancerOnboardingRequest struct {
	Country    string `json:"country"`
	ReturnURL  string `json:"return_url"`
	RefreshURL string `json:"refresh_url"`
}

func currentUserID(ctx *fiber.Ctx) (string, bool) {
	userID, ok := ctx.Locals("userId").(float64)
	if !ok {
		return "", false
	}
	return strconv.FormatInt(int64(userID), 10), true
}

func (p *paymentController) CreateCheckoutSession(ctx *fiber.Ctx) error {
	var req createCheckoutSessionRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": main_utils.ErrInvalidRequestBody.Error()})
	}
	userID, ok := currentUserID(ctx)
	if !ok {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	res, err := p.paymentService.CreateCheckoutSession(ctx.Context(), service.CreateCheckoutSessionCommand{
		OrderID: req.OrderID,
		BuyerID: userID,
	})
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return ctx.Status(fiber.StatusCreated).JSON(res)
}

func (p *paymentController) StartFreelancerOnboarding(ctx *fiber.Ctx) error {
	var req startFreelancerOnboardingRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": main_utils.ErrInvalidRequestBody.Error()})
	}
	userID, ok := currentUserID(ctx)
	if !ok {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	res, err := p.paymentService.StartFreelancerOnboarding(ctx.Context(), service.StartFreelancerOnboardingCommand{
		UserID:     userID,
		Country:    req.Country,
		ReturnURL:  req.ReturnURL,
		RefreshURL: req.RefreshURL,
	})
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return ctx.Status(fiber.StatusCreated).JSON(res)
}

func (p *paymentController) HandlePaymentWebhook(ctx *fiber.Ctx) error {
	if err := p.paymentService.HandlePaymentWebhook(ctx.Context(), ctx.Body(), ctx.Get("Stripe-Signature")); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return ctx.SendStatus(fiber.StatusOK)
}

func (p *paymentController) HandleConnectWebhook(ctx *fiber.Ctx) error {
	if err := p.paymentService.HandleConnectWebhook(ctx.Context(), ctx.Body(), ctx.Get("Stripe-Signature")); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return ctx.SendStatus(fiber.StatusOK)
}

func (p *paymentController) GetConnectStatus(ctx *fiber.Ctx) error {
	userID, ok := currentUserID(ctx)
	if !ok {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	res, err := p.paymentService.GetConnectStatus(ctx.Context(), userID)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return ctx.Status(fiber.StatusOK).JSON(res)
}
