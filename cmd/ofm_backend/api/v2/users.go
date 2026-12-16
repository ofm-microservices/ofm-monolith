package v2

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
)

func (h *Handler) GetUserProfile(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	var user struct {
		UserID    string `db:"user_id"`
		Username  string `db:"username"`
		FirstName string `db:"first_name"`
		Surname   string `db:"surname"`
		AvatarURL string `db:"avatar_url"`
		About     string `db:"about"`
	}
	if err := h.db.GetContext(ctx.Context(), &user, `
		SELECT user_id, username, first_name, surname, avatar_url, about
		FROM users
		WHERE username=$1
	`, username); err != nil {
		if err == sql.ErrNoRows {
			return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load user"})
	}

	gigsPage := 1
	if raw := strings.TrimSpace(ctx.Query("gigs_cursor", "")); raw != "" {
		page, err := strconv.Atoi(raw)
		if err != nil || page <= 0 {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid gigs cursor"})
		}
		gigsPage = page
	}
	gigs, err := h.listGigPreviews(ctx.Context(), user.UserID, "", "created_at", "desc", gigsPage, 10)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load user"})
	}
	summary, err := h.loadReviewSummaryBySellerID(ctx.Context(), user.UserID)
	if err != nil || summary.TotalReviews == 0 {
		summary = nil
	}
	reviews, err := h.listReviewsBySellerID(ctx.Context(), user.UserID, ctx.Query("reviews_cursor", ""))
	if err != nil {
		reviews = &ReviewList{}
	} else if reviews != nil && len(reviews.Items) == 0 {
		reviews.Items = nil
	}

	gigList := GigPreviewList{
		Items:      gigs.Items,
		Page:       gigs.Page,
		Limit:      gigs.Limit,
		TotalPages: gigs.TotalPages,
	}

	return ctx.Status(fiber.StatusOK).JSON(UserProfile{
		User: &User{
			UserID:         user.UserID,
			Username:       user.Username,
			DisplayName:    fmt.Sprintf("%s %s", user.FirstName, user.Surname),
			AvatarURL:      user.AvatarURL,
			About:          user.About,
			ReviewsSummary: summary,
		},
		Gigs:    &gigList,
		Reviews: reviews,
	})
}
