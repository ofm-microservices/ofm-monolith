package v2

import (
	"github.com/gofiber/fiber/v2"
	paymentservice "ofm_backend/cmd/ofm_backend/api/payment/service"
)

type startFreelancerOnboardingResult struct {
	UserID           string `json:"user_id"`
	StripeAccountID  string `json:"stripe_account_id"`
	OnboardingURL    string `json:"onboarding_url"`
	Status           string `json:"status"`
	DetailsSubmitted bool   `json:"details_submitted"`
	ChargesEnabled   bool   `json:"charges_enabled"`
	PayoutsEnabled   bool   `json:"payouts_enabled"`
	DisabledReason   string `json:"disabled_reason"`
}

// StartFreelancerOnboarding starts the Stripe Connect onboarding flow for the current freelancer.
func (h *Handler) StartFreelancerOnboarding(ctx *fiber.Ctx) error {
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var userExists bool
	if err := h.db.GetContext(ctx.Context(), &userExists, `SELECT EXISTS (SELECT 1 FROM users WHERE user_id=$1)`, userID); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to start onboarding"})
	}
	if !userExists {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	if h.payment == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "payment service is unavailable"})
	}

	result, err := h.payment.StartFreelancerOnboarding(ctx.Context(), paymentservice.StartFreelancerOnboardingCommand{
		UserID:  userID,
		Country: "",
	})
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to start onboarding"})
	}

	return ctx.Status(fiber.StatusOK).JSON(startFreelancerOnboardingResult{
		UserID:           result.UserID,
		StripeAccountID:  result.StripeAccountID,
		OnboardingURL:    result.OnboardingURL,
		Status:           result.Status,
		DetailsSubmitted: result.DetailsSubmitted,
		ChargesEnabled:   result.ChargesEnabled,
		PayoutsEnabled:   result.PayoutsEnabled,
		DisabledReason:   result.DisabledReason,
	})
}
