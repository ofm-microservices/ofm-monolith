package v2

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"ofm_backend/internal/persistence"
)

var errInvalidReviewCursor = errors.New("invalid review cursor")
var errInvalidSearchCursor = errors.New("invalid search cursor")

const reviewPageSize = 10
const searchPageSize = 10

func (h *Handler) Search(ctx *fiber.Ctx) error {
	req, err := parseSearchRequest(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	items, hasMore, nextCursor, err := h.searchServices(ctx.Context(), req)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to search"})
	}
	return ctx.Status(fiber.StatusOK).JSON(SearchResponse{
		Items:   items,
		Cursor:  nextCursor,
		HasMore: hasMore,
	})
}

type searchRequest struct {
	Query  string
	Sort   int32
	Order  int32
	Cursor string
}

func parseSearchRequest(ctx *fiber.Ctx) (searchRequest, error) {
	req := searchRequest{
		Query:  strings.TrimSpace(ctx.Query("query")),
		Cursor: strings.TrimSpace(ctx.Query("cursor", "")),
		Sort:   parseInt32Query(ctx.Query("sort", "0")),
		Order:  parseInt32Query(ctx.Query("order", "0")),
	}
	if err := persistence.ValidateSearchCursor(req.Cursor); err != nil {
		return searchRequest{}, errInvalidSearchCursor
	}
	return req, nil
}

func (h *Handler) searchServices(ctx context.Context, req searchRequest) ([]SearchResult, bool, string, error) {
	rows, err := h.db.SearchGigs(ctx, persistence.SearchQuery{Query: req.Query, Sort: req.Sort, Order: req.Order, Cursor: req.Cursor, Limit: searchPageSize + 1})
	if err != nil {
		return nil, false, "", err
	}

	items := make([]SearchResult, 0, searchPageSize)
	for _, row := range rows {
		item := SearchResult{ID: row.ID, Title: row.Title, Description: row.Description, Picture: row.Picture, ReviewsCount: row.ReviewsCount, Rating: row.Rating, MinPrice: row.MinPrice, Slug: row.Slug, FreelancerID: row.FreelancerID, SellerUsername: row.SellerUsername, PublishedAt: row.PublishedAt.UTC().Format(time.RFC3339Nano)}
		items = append(items, item)
	}
	hasMore := len(items) > searchPageSize
	if hasMore {
		items = items[:searchPageSize]
	}
	cursor := ""
	if hasMore {
		cursor = persistence.EncodeSearchCursor(rows[searchPageSize-1], req.Sort, req.Query)
	}
	return items, hasMore, cursor, nil
}

func parseInt32Query(value string) int32 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	n, _ := strconv.ParseInt(value, 10, 32)
	return int32(n)
}

func (h *Handler) GetGigReviews(ctx *fiber.Ctx) error {
	gigID := ctx.Params("gig_id")
	reviews, err := h.listReviewsByGigID(ctx.Context(), gigID, ctx.Query("cursor", ""))
	if err != nil {
		if errors.Is(err, errInvalidReviewCursor) {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid cursor"})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load reviews"})
	}
	return ctx.Status(fiber.StatusOK).JSON(GetGigReviewsResult{Reviews: reviews})
}

func (h *Handler) GetGigReviewsSummary(ctx *fiber.Ctx) error {
	gigID := ctx.Params("gig_id")
	summary, err := h.loadReviewSummaryByGigID(ctx.Context(), gigID)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load reviews"})
	}
	return ctx.Status(fiber.StatusOK).JSON(summary)
}

func (h *Handler) GetReviewsBySellerUsername(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	var userID string
	if err := h.db.GetContext(ctx.Context(), &userID, `SELECT user_id FROM users WHERE username=$1`, username); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	reviews, err := h.listReviewsBySellerID(ctx.Context(), userID, ctx.Query("cursor", ""))
	if err != nil {
		if errors.Is(err, errInvalidReviewCursor) {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid cursor"})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load reviews"})
	}
	return ctx.Status(fiber.StatusOK).JSON(GetReviewsBySellerUsernameResult{Reviews: reviews})
}

func (h *Handler) GetUserRatingSummaryByUsername(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	var userID string
	if err := h.db.GetContext(ctx.Context(), &userID, `SELECT user_id FROM users WHERE username=$1`, username); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	summary, err := h.loadReviewSummaryBySellerID(ctx.Context(), userID)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load reviews"})
	}
	return ctx.Status(fiber.StatusOK).JSON(summary)
}

func (h *Handler) listReviewsByGigID(ctx context.Context, gigID, cursor string) (*ReviewList, error) {
	return h.listReviewsByOwner(ctx, cursor, reviewPageSize, `
		SELECT r.review_id, r.order_id, r.gig_id, r.buyer_id, r.content, r.rating, r.created_at, r.seller_username,
		       COALESCE(u.user_id::text, '') AS author_user_id,
		       COALESCE(u.username, '') AS author_username,
		       COALESCE(u.first_name, '') AS author_first_name,
		       COALESCE(u.surname, '') AS author_surname,
		       COALESCE(u.avatar_url, '') AS author_avatar_url
		FROM reviews r
		LEFT JOIN users u ON u.user_id = r.buyer_id
		WHERE r.gig_id=$1
		ORDER BY r.created_at DESC, r.review_id DESC
		LIMIT $2
	`, `
		SELECT r.review_id, r.order_id, r.gig_id, r.buyer_id, r.content, r.rating, r.created_at, r.seller_username,
		       COALESCE(u.user_id::text, '') AS author_user_id,
		       COALESCE(u.username, '') AS author_username,
		       COALESCE(u.first_name, '') AS author_first_name,
		       COALESCE(u.surname, '') AS author_surname,
		       COALESCE(u.avatar_url, '') AS author_avatar_url
		FROM reviews r
		LEFT JOIN users u ON u.user_id = r.buyer_id
		WHERE r.gig_id=$1
		  AND (r.created_at, r.review_id) < ($2, $3)
		ORDER BY r.created_at DESC, r.review_id DESC
		LIMIT $4
	`, gigID)
}

func (h *Handler) listReviewsBySellerID(ctx context.Context, sellerID, cursor string) (*ReviewList, error) {
	return h.listReviewsByOwner(ctx, cursor, reviewPageSize, `
		SELECT r.review_id, r.order_id, r.gig_id, r.buyer_id, r.content, r.rating, r.created_at, r.seller_username,
		       COALESCE(u.user_id::text, '') AS author_user_id,
		       COALESCE(u.username, '') AS author_username,
		       COALESCE(u.first_name, '') AS author_first_name,
		       COALESCE(u.surname, '') AS author_surname,
		       COALESCE(u.avatar_url, '') AS author_avatar_url
		FROM reviews r
		LEFT JOIN users u ON u.user_id = r.buyer_id
		WHERE r.seller_user_id=$1
		ORDER BY r.created_at DESC, r.review_id DESC
		LIMIT $2
	`, `
		SELECT r.review_id, r.order_id, r.gig_id, r.buyer_id, r.content, r.rating, r.created_at, r.seller_username,
		       COALESCE(u.user_id::text, '') AS author_user_id,
		       COALESCE(u.username, '') AS author_username,
		       COALESCE(u.first_name, '') AS author_first_name,
		       COALESCE(u.surname, '') AS author_surname,
		       COALESCE(u.avatar_url, '') AS author_avatar_url
		FROM reviews r
		LEFT JOIN users u ON u.user_id = r.buyer_id
		WHERE r.seller_user_id=$1
		  AND (r.created_at, r.review_id) < ($2, $3)
		ORDER BY r.created_at DESC, r.review_id DESC
		LIMIT $4
	`, sellerID)
}

func (h *Handler) listReviewsByOwner(ctx context.Context, cursor string, limit int, firstQuery, cursorQuery string, ownerID string) (*ReviewList, error) {
	cursor = strings.TrimSpace(cursor)
	if cursor == "" {
		var items []reviewRow
		if err := h.db.SelectContext(ctx, &items, firstQuery, ownerID, limit+1); err != nil {
			return nil, err
		}
		return buildReviewList(items, limit), nil
	}
	createdAt, reviewID, err := decodeReviewCursor(cursor)
	if err != nil {
		return nil, errInvalidReviewCursor
	}
	var items []reviewRow
	if err := h.db.SelectContext(ctx, &items, cursorQuery, ownerID, createdAt, reviewID, limit+1); err != nil {
		return nil, err
	}
	return buildReviewList(items, limit), nil
}

type reviewRow struct {
	ReviewID       string    `db:"review_id"`
	OrderID        string    `db:"order_id"`
	GigID          string    `db:"gig_id"`
	BuyerID        string    `db:"buyer_id"`
	Content        string    `db:"content"`
	Rating         int32     `db:"rating"`
	CreatedAt      time.Time `db:"created_at"`
	SellerUsername string    `db:"seller_username"`
	AuthorUserID   string    `db:"author_user_id"`
	AuthorUsername string    `db:"author_username"`
	AuthorFirst    string    `db:"author_first_name"`
	AuthorSurname  string    `db:"author_surname"`
	AuthorAvatar   string    `db:"author_avatar_url"`
}

func buildReviewList(rows []reviewRow, limit int) *ReviewList {
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	items := make([]Review, 0, len(rows))
	cursor := ""
	for _, row := range rows {
		review := Review{
			ReviewID:       row.ReviewID,
			OrderID:        row.OrderID,
			GigID:          row.GigID,
			BuyerUserID:    row.BuyerID,
			Content:        row.Content,
			Rating:         row.Rating,
			CreatedAt:      row.CreatedAt.UTC().Format(time.RFC3339Nano),
			SellerUsername: row.SellerUsername,
		}
		review.Author = &ReviewAuthor{
			UserID:      row.AuthorUserID,
			Username:    row.AuthorUsername,
			DisplayName: strings.TrimSpace(fmt.Sprintf("%s %s", row.AuthorFirst, row.AuthorSurname)),
			AvatarURL:   row.AuthorAvatar,
		}
		items = append(items, review)
		cursor = encodeReviewCursor(row.CreatedAt.UTC().UnixMicro(), row.ReviewID)
	}
	if !hasMore {
		cursor = ""
	}
	return &ReviewList{Items: items, Cursor: cursor, HasMore: hasMore}
}

func encodeReviewCursor(createdAtMicros int64, reviewID string) string {
	raw := strconv.FormatInt(createdAtMicros, 10) + ":" + reviewID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeReviewCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return time.Time{}, "", errInvalidReviewCursor
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 {
		return time.Time{}, "", errInvalidReviewCursor
	}
	micros, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, "", errInvalidReviewCursor
	}
	return time.UnixMicro(micros).UTC(), parts[1], nil
}

func (h *Handler) loadReviewSummaryByGigID(ctx context.Context, gigID string) (*ReviewSummary, error) {
	var summary ReviewSummary
	if err := h.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(AVG(rating), 0) AS rating_avg,
			COUNT(*) AS total_reviews,
			COUNT(*) FILTER (WHERE rating = 5) AS stars_5,
			COUNT(*) FILTER (WHERE rating = 4) AS stars_4,
			COUNT(*) FILTER (WHERE rating = 3) AS stars_3,
			COUNT(*) FILTER (WHERE rating = 2) AS stars_2,
			COUNT(*) FILTER (WHERE rating = 1) AS stars_1
		FROM reviews
		WHERE gig_id=$1
	`, gigID).Scan(&summary.RatingAvg, &summary.TotalReviews, &summary.Stars5, &summary.Stars4, &summary.Stars3, &summary.Stars2, &summary.Stars1); err != nil {
		return nil, err
	}
	return &summary, nil
}

func (h *Handler) loadReviewSummaryBySellerID(ctx context.Context, sellerID string) (*ReviewSummary, error) {
	var summary ReviewSummary
	if err := h.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(AVG(rating), 0) AS rating_avg,
			COUNT(*) AS total_reviews,
			COUNT(*) FILTER (WHERE rating = 5) AS stars_5,
			COUNT(*) FILTER (WHERE rating = 4) AS stars_4,
			COUNT(*) FILTER (WHERE rating = 3) AS stars_3,
			COUNT(*) FILTER (WHERE rating = 2) AS stars_2,
			COUNT(*) FILTER (WHERE rating = 1) AS stars_1
		FROM reviews
		WHERE seller_user_id=$1
	`, sellerID).Scan(&summary.RatingAvg, &summary.TotalReviews, &summary.Stars5, &summary.Stars4, &summary.Stars3, &summary.Stars2, &summary.Stars1); err != nil {
		return nil, err
	}
	return &summary, nil
}
