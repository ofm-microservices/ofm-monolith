package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"ofm_backend/internal/persistence"
)

var (
	errInvalidGigListStatus = errors.New("invalid gig list status")
	errInvalidGigListSort   = errors.New("invalid gig list sort")
	errInvalidGigListOrder  = errors.New("invalid gig list order")
	errInvalidGigListPage   = errors.New("invalid gig list page")
	errInvalidGigListLimit  = errors.New("invalid gig list limit")
)

func (h *Handler) CreateGigDraft(ctx *fiber.Ctx) error {
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var userExists bool
	if err := h.db.GetContext(ctx.UserContext(), &userExists, `SELECT EXISTS (SELECT 1 FROM users WHERE user_id=$1)`, userID); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create gig draft"})
	}
	if !userExists {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}

	if h.ids == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "numeric identity store unavailable"})
	}
	gigNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "gig")
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate gig ID"})
	}
	gigID := strconv.FormatInt(gigNumericID, 10)
	now := time.Now().UTC()
	slug := fmt.Sprintf("draft-%s", gigID)
	err = h.gigs.CreateDraft(ctx.UserContext(), gigID, userID, slug, now)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create gig draft"})
	}

	return h.gigMutationResponse(ctx, gigID, fiber.StatusAccepted)
}

func (h *Handler) UpdateGigBasicInfo(ctx *fiber.Ctx) error {
	var req UpdateGigBasicInfoRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	req.GigID = ctx.Params("gig_id")
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		ensureErr := error(nil)
		if state, ok := persistence.TransactionFromContext(ctx.UserContext()); ok {
			ensureErr = h.gigs.EnsureFallbackGigTx(ctx.UserContext(), state.Tx, req.GigID, userID)
		} else {
			ensureErr = h.gigs.EnsureFallbackGig(ctx.UserContext(), req.GigID, userID)
		}
		if ensureErr != nil {
			return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "failed to prepare fallback gig"})
		}
	}

	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		err = h.gigs.UpsertFallbackBasicInfo(ctx.UserContext(), req.GigID, userID, req.Title, req.ShortInfo, req.Description, req.CategoryID, req.Currency)
	} else {
		err = h.gigs.UpdateBasicInfo(ctx.UserContext(), req.GigID, userID, req.Title, req.ShortInfo, req.Description, req.CategoryID, req.Currency)
	}
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "gig not found"})
	}
	return h.gigMutationResponse(ctx, req.GigID, fiber.StatusOK)
}

func (h *Handler) ReplaceGigPackages(ctx *fiber.Ctx) error {
	var req ReplaceGigPackagesRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	req.GigID = ctx.Params("gig_id")
	var sqlTx *sqlx.Tx
	ownsTransaction := false
	if state, ok := persistence.TransactionFromContext(ctx.UserContext()); ok {
		sqlTx = state.Tx
	} else {
		sqlTx, err = h.db.BeginTxx(ctx.UserContext(), nil)
		ownsTransaction = true
	}
	if err != nil {
		h.log.Error("begin fallback packages transaction failed", logging.Err(err), logging.String("gig_id", req.GigID))
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update packages"})
	}
	if ownsTransaction {
		defer func() { _ = sqlTx.Rollback() }()
	}
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		if err := h.gigs.EnsureFallbackGigTx(ctx.UserContext(), sqlTx, req.GigID, userID); err != nil {
			h.log.Error("prepare fallback gig in packages transaction failed", logging.Err(err), logging.String("gig_id", req.GigID))
			return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "failed to prepare fallback gig"})
		}
	}

	packages := make([]persistence.GigPackage, 0, len(req.Packages))
	for _, pkg := range req.Packages {
		packageID := strings.TrimSpace(pkg.ID)
		if packageID == "" {
			if h.ids == nil {
				return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "numeric identity store unavailable"})
			}
			_, packageUUID, identityErr := h.ids.CreateIdentity(ctx.UserContext(), "package")
			if identityErr != nil {
				return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate package ID"})
			}
			packageID = packageUUID
		}
		packages = append(packages, persistence.GigPackage{ID: packageID, Tier: pkg.Tier, Description: pkg.Description, DeliveryDays: int(pkg.DeliveryDays), PriceCents: int(pkg.PriceCents), SortOrder: int(pkg.SortOrder)})
	}
	if err := h.gigs.ReplacePackages(ctx.UserContext(), sqlTx, req.GigID, userID, packages); err != nil {
		h.log.Error("fallback packages mutation failed", logging.Err(err), logging.String("gig_id", req.GigID), logging.String("seller_id", userID))
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update packages"})
	}
	if ownsTransaction {
		if err := persistence.CommitContext(ctx.UserContext(), sqlTx); err != nil {
			h.log.Error("commit fallback packages transaction failed", logging.Err(err), logging.String("gig_id", req.GigID))
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update packages"})
		}
	}
	return h.gigMutationResponse(ctx, req.GigID, fiber.StatusOK)
}

func (h *Handler) ReplaceGigQuestions(ctx *fiber.Ctx) error {
	var req ReplaceGigQuestionsRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	req.GigID = ctx.Params("gig_id")
	var sqlTx *sqlx.Tx
	ownsTransaction := false
	if state, ok := persistence.TransactionFromContext(ctx.UserContext()); ok {
		sqlTx = state.Tx
	} else {
		sqlTx, err = h.db.BeginTxx(ctx.UserContext(), nil)
		ownsTransaction = true
	}
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update questions"})
	}
	if ownsTransaction {
		defer func() { _ = sqlTx.Rollback() }()
	}
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		if err := h.gigs.EnsureFallbackGigTx(ctx.UserContext(), sqlTx, req.GigID, userID); err != nil {
			return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "failed to prepare fallback gig"})
		}
	}

	questions := make([]persistence.GigQuestion, 0, len(req.Questions))
	for _, q := range req.Questions {
		questions = append(questions, persistence.GigQuestion{ID: q.ID, Content: q.Content, SortOrder: int(q.SortOrder)})
	}
	if err := h.gigs.ReplaceQuestions(ctx.UserContext(), sqlTx, req.GigID, userID, questions); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update questions"})
	}
	if ownsTransaction {
		if err := persistence.CommitContext(ctx.UserContext(), sqlTx); err != nil {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update questions"})
		}
	}
	return h.gigMutationResponse(ctx, req.GigID, fiber.StatusOK)
}

func (h *Handler) ReplaceGigMedia(ctx *fiber.Ctx) error {
	var req ReplaceGigMediaRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	req.GigID = ctx.Params("gig_id")
	var sqlTx *sqlx.Tx
	ownsTransaction := false
	if state, ok := persistence.TransactionFromContext(ctx.UserContext()); ok {
		sqlTx = state.Tx
	} else {
		sqlTx, err = h.db.BeginTxx(ctx.UserContext(), nil)
		ownsTransaction = true
	}
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update media"})
	}
	if ownsTransaction {
		defer func() { _ = sqlTx.Rollback() }()
	}
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		if err := h.gigs.EnsureFallbackGigTx(ctx.UserContext(), sqlTx, req.GigID, userID); err != nil {
			return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "failed to prepare fallback gig"})
		}
	}

	media := make([]persistence.GigMedia, 0, len(req.Files))
	fileRepo := persistence.NewFileRepository(sqlTx)
	for i, file := range req.Files {
		_, fileUUID, identityErr := h.ids.CreateIdentity(ctx.UserContext(), "file")
		if identityErr != nil {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate file ID"})
		}
		fileID := fileUUID
		extension := strings.TrimPrefix(filepath.Ext(file.Filename), ".")
		if err := fileRepo.Create(ctx.UserContext(), fileID, userID, file.Filename, extension, file.ContentType, "monolith", file.Filename, int64(len(file.Data)), time.Now().UTC()); err != nil {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update media"})
		}
		media = append(media, persistence.GigMedia{FileID: fileID, SortOrder: i})
	}
	if err := h.gigs.ReplaceMedia(ctx.UserContext(), sqlTx, req.GigID, userID, media); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update media"})
	}
	if ownsTransaction {
		if err := persistence.CommitContext(ctx.UserContext(), sqlTx); err != nil {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to update media"})
		}
	}
	return h.gigMutationResponse(ctx, req.GigID, fiber.StatusOK)
}

func (h *Handler) GetGigDraft(ctx *fiber.Ctx) error {
	gigID := ctx.Params("gig_id")
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	gig, err := h.loadGig(ctx.Context(), gigID, userID, false)
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "gig not found"})
	}
	// Draft reads must expose incomplete state: follow-up writes such as package
	// creation are what make a draft complete. Requiring packages here prevents
	// clients from reading a newly created draft before they can add them.
	return ctx.Status(fiber.StatusOK).JSON(gig)
}

func (h *Handler) PublishGig(ctx *fiber.Ctx) error {
	gigID := ctx.Params("gig_id")
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	connectStatus, err := h.payment.GetConnectStatus(ctx.UserContext(), userID)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to check connect onboarding status"})
	}
	if connectStatus == nil || connectStatus.Status != "completed" {
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": "connect onboarding incomplete"})
	}
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		var ensureErr error
		if state, ok := persistence.TransactionFromContext(ctx.UserContext()); ok {
			ensureErr = h.gigs.EnsureFallbackGigTx(ctx.UserContext(), state.Tx, gigID, userID)
		} else {
			ensureErr = h.gigs.EnsureFallbackGig(ctx.UserContext(), gigID, userID)
		}
		if ensureErr != nil {
			return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "failed to prepare fallback gig"})
		}
	}
	slug := ctx.FormValue("slug", "")
	if slug == "" {
		var title string
		if err := h.db.GetContext(ctx.UserContext(), &title, `SELECT title FROM services WHERE gig_id=$1 AND seller_user_id=$2`, gigID, userID); err != nil {
			return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "gig not found"})
		}
		slug = strings.ToLower(strings.ReplaceAll(title, " ", "-")) + "-" + strings.ReplaceAll(gigID, "-", "")
	}
	if err := h.gigs.Publish(ctx.UserContext(), gigID, userID, slug); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to publish gig"})
	}
	return h.gigMutationResponse(ctx, gigID, fiber.StatusAccepted)
}

func (h *Handler) ListMyGigs(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	page := int32(1)
	limit := int32(10)
	if v := ctx.Query("page", ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = int32(n)
		}
	}
	if v := ctx.Query("limit", ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = int32(n)
		}
	}
	var userID string
	if err := h.db.GetContext(ctx.Context(), &userID, `SELECT user_id FROM users WHERE username=$1`, username); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	list, err := h.listGigPreviews(ctx.Context(), userID, "", "created_at", "desc", int(page), int(limit))
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to list gigs"})
	}
	return ctx.Status(fiber.StatusOK).JSON(list)
}

func (h *Handler) GetGigBySlug(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	path := strings.TrimSpace(ctx.Params("*"))
	if path == "" || !hasValidGigIDSuffix(path) {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "gig not found"})
	}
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
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	gig, err := h.loadGigBySlug(ctx.Context(), user.UserID, path)
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "gig not found"})
	}
	summary, err := h.loadReviewSummaryByGigID(ctx.Context(), gig.GigID)
	if err == nil && summary.TotalReviews > 0 {
		gig.ReviewsSummary = summary
	}
	reviews, err := h.listReviewsByGigID(ctx.Context(), gig.GigID, ctx.Query("cursor", ""))
	if err == nil && reviews != nil {
		if len(reviews.Items) == 0 {
			reviews.Items = nil
		}
		gig.Reviews = reviews
	}
	if gig.Freelancer == nil {
		gig.Freelancer = &User{
			UserID:      user.UserID,
			Username:    user.Username,
			DisplayName: strings.TrimSpace(fmt.Sprintf("%s %s", user.FirstName, user.Surname)),
			AvatarURL:   user.AvatarURL,
			About:       user.About,
		}
	}
	if gig.Freelancer != nil {
		sellerSummary, err := h.loadReviewSummaryBySellerID(ctx.Context(), user.UserID)
		if err == nil && sellerSummary.TotalReviews > 0 {
			gig.Freelancer.ReviewsSummary = sellerSummary
		}
	}
	return ctx.Status(fiber.StatusOK).JSON(gig)
}

func hasValidGigIDSuffix(path string) bool {
	if len(path) < 36 {
		return false
	}
	parsed, err := uuid.Parse(path[len(path)-36:])
	return err == nil && parsed.Version() == 7
}

func (h *Handler) GetPreviewGigsByFreelancerUsername(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	page, err := parsePositiveGigListIntQuery(ctx.Query("page"), 1, errInvalidGigListPage)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	limit, err := parsePositiveGigListIntQuery(ctx.Query("limit"), 10, errInvalidGigListLimit)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	var userID string
	if err := h.db.GetContext(ctx.Context(), &userID, `SELECT user_id FROM users WHERE username=$1`, username); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	list, err := h.listGigPreviews(ctx.Context(), userID, "", "created_at", "desc", page, limit)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to list gigs"})
	}
	return ctx.Status(fiber.StatusOK).JSON(list)
}

func (h *Handler) GetMyGigs(ctx *fiber.Ctx) error {
	username := strings.TrimSpace(ctx.Params("username"))
	userID, currentUsername, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if currentUsername != username {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	status, sortBy, orderBy, page, limit, err := parseGigListQuery(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	list, err := h.listGigPreviews(ctx.Context(), userID, status, sortBy, orderBy, page, limit)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to list gigs"})
	}
	return ctx.Status(fiber.StatusOK).JSON(list)
}

func (h *Handler) mustGig(ctx *fiber.Ctx, gigID string) Gig {
	gig, _ := h.loadGig(ctx.Context(), gigID, "", true)
	return gig
}

// gigMutationResponse keeps migration fallback writes cheap: the gateway
// needs acknowledgement and identity, while the full aggregate is read later
// through the normal GET/projection path.
func (h *Handler) gigMutationResponse(ctx *fiber.Ctx, gigID string, status int) error {
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		if aggregateID, ok := ctx.Locals("migration.fallback.aggregate_id").(string); ok && aggregateID != "" {
			gigID = aggregateID
		}
		// Fallback mutation handlers operate on the legacy numeric gig ID. The
		// public API must nevertheless return the canonical UUIDv7 allocated for
		// the fallback aggregate, just like the create and order boundaries do.
		if legacyID, parseErr := strconv.ParseInt(strings.TrimSpace(gigID), 10, 64); parseErr == nil {
			if externalIDs, lookupErr := h.ids.ExternalBatch(ctx.Context(), []int64{legacyID}); lookupErr == nil {
				if externalID := externalIDs[legacyID]; externalID != "" {
					gigID = externalID
				}
			}
		}
		return ctx.Status(status).JSON(fiber.Map{
			"command_id":  ctx.Get("X-Command-ID"),
			"gig_id":      gigID,
			"resource_id": gigID,
			"status":      "accepted",
		})
	}
	return ctx.Status(status).JSON(h.mustGig(ctx, gigID))
}

func (h *Handler) loadGig(ctx context.Context, gigID, ownerID string, includePublic bool) (Gig, error) {
	type gigRow struct {
		GigID                 string     `db:"gig_id"`
		FreelancerID          string     `db:"seller_user_id"`
		SellerUsername        string     `db:"seller_username"`
		Slug                  string     `db:"slug"`
		Title                 string     `db:"title"`
		Description           string     `db:"description"`
		ShortInfo             string     `db:"short_info"`
		CategoryID            int64      `db:"category_id"`
		Currency              string     `db:"currency"`
		Status                string     `db:"status"`
		BasicInfoCompleted    bool       `db:"basic_info_completed"`
		PackagesCompleted     bool       `db:"packages_completed"`
		RequirementsCompleted bool       `db:"requirements_completed"`
		MediaCompleted        bool       `db:"media_completed"`
		PictureFileID         string     `db:"picture_file_id"`
		PictureURL            string     `db:"picture_url"`
		PublishedAt           *time.Time `db:"published_at"`
		CreatedAt             time.Time  `db:"created_at"`
		UpdatedAt             time.Time  `db:"updated_at"`
	}
	var row gigRow
	if err := h.db.GetContext(ctx, &row, `
		SELECT gig_id, seller_user_id, seller_username, slug, title, description, short_info, COALESCE(category_id, 0) AS category_id, currency,
		       status, basic_info_completed, packages_completed, requirements_completed, media_completed,
		       COALESCE(picture_file_id::text, '') AS picture_file_id, picture_url, published_at, created_at, updated_at
		FROM services
		WHERE gig_id=$1
	`, gigID); err != nil {
		return Gig{}, err
	}
	if ownerID != "" && row.FreelancerID != ownerID {
		return Gig{}, sql.ErrNoRows
	}
	g := Gig{
		GigID:                 row.GigID,
		FreelancerID:          row.FreelancerID,
		SellerUsername:        row.SellerUsername,
		Slug:                  row.Slug,
		Title:                 row.Title,
		Description:           row.Description,
		ShortInfo:             row.ShortInfo,
		CategoryID:            row.CategoryID,
		Currency:              row.Currency,
		Status:                row.Status,
		BasicInfoCompleted:    row.BasicInfoCompleted,
		PackagesCompleted:     row.PackagesCompleted,
		RequirementsCompleted: row.RequirementsCompleted,
		MediaCompleted:        row.MediaCompleted,
		PictureFileID:         row.PictureFileID,
		PictureURL:            row.PictureURL,
		PublishedAt:           "",
		CreatedAt:             row.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:             row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if row.PublishedAt != nil {
		g.PublishedAt = row.PublishedAt.UTC().Format(time.RFC3339Nano)
	}
	packages := make([]GigPackage, 0)
	rows, err := h.db.QueryxContext(ctx, `
		SELECT package_id, gig_id, tier, description, delivery_days, price_cents, sort_order
		FROM packages
		WHERE gig_id=$1
		ORDER BY sort_order, package_id
	`, gigID)
	if err != nil {
		return Gig{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var pkg GigPackage
		if err := rows.Scan(&pkg.ID, &pkg.GigID, &pkg.Tier, &pkg.Description, &pkg.DeliveryDays, &pkg.PriceCents, &pkg.SortOrder); err != nil {
			return Gig{}, err
		}
		packages = append(packages, pkg)
	}
	g.Packages = packages
	questions := make([]GigQuestion, 0)
	rows, err = h.db.QueryxContext(ctx, `
		SELECT question_id, gig_id, content, sort_order
		FROM service_questions
		WHERE gig_id=$1
		ORDER BY sort_order, question_id
	`, gigID)
	if err != nil {
		return Gig{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var q GigQuestion
		if err := rows.Scan(&q.ID, &q.GigID, &q.Content, &q.SortOrder); err != nil {
			return Gig{}, err
		}
		questions = append(questions, q)
	}
	g.Questions = questions
	media := make([]GigMedia, 0)
	rows, err = h.db.QueryxContext(ctx, `
		SELECT media_id, gig_id, file_id, url, sort_order
		FROM services_files
		WHERE gig_id=$1
		ORDER BY sort_order, media_id
	`, gigID)
	if err != nil {
		return Gig{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var m GigMedia
		if err := rows.Scan(&m.ID, &m.GigID, &m.FileID, &m.URL, &m.SortOrder); err != nil {
			return Gig{}, err
		}
		media = append(media, m)
	}
	g.Media = media
	return g, nil
}

// loadGigForOrder reads only the gig snapshot needed to start an order. The
// general gig loader also reads gallery media, which is unrelated to order
// creation and adds another database round trip to this latency-sensitive path.
func (h *Handler) loadGigForOrder(ctx context.Context, gigID, ownerID string) (Gig, error) {
	type gigRow struct {
		GigID                 string     `db:"gig_id"`
		FreelancerID          string     `db:"seller_user_id"`
		SellerUsername        string     `db:"seller_username"`
		Slug                  string     `db:"slug"`
		Title                 string     `db:"title"`
		Description           string     `db:"description"`
		ShortInfo             string     `db:"short_info"`
		CategoryID            int64      `db:"category_id"`
		Currency              string     `db:"currency"`
		Status                string     `db:"status"`
		BasicInfoCompleted    bool       `db:"basic_info_completed"`
		PackagesCompleted     bool       `db:"packages_completed"`
		RequirementsCompleted bool       `db:"requirements_completed"`
		MediaCompleted        bool       `db:"media_completed"`
		PictureFileID         string     `db:"picture_file_id"`
		PictureURL            string     `db:"picture_url"`
		PublishedAt           *time.Time `db:"published_at"`
		CreatedAt             time.Time  `db:"created_at"`
		UpdatedAt             time.Time  `db:"updated_at"`
	}
	var row gigRow
	if err := h.db.GetContext(ctx, &row, `
		SELECT gig_id, seller_user_id, seller_username, slug, title, description, short_info, COALESCE(category_id, 0) AS category_id, currency,
		       status, basic_info_completed, packages_completed, requirements_completed, media_completed,
		       COALESCE(picture_file_id::text, '') AS picture_file_id, picture_url, published_at, created_at, updated_at
		FROM services
		WHERE gig_id=$1
	`, gigID); err != nil {
		return Gig{}, err
	}
	if ownerID != "" && row.FreelancerID != ownerID {
		return Gig{}, sql.ErrNoRows
	}
	gig := Gig{
		GigID: row.GigID, FreelancerID: row.FreelancerID, SellerUsername: row.SellerUsername,
		Slug: row.Slug, Title: row.Title, Description: row.Description, ShortInfo: row.ShortInfo,
		CategoryID: row.CategoryID, Currency: row.Currency, Status: row.Status,
		BasicInfoCompleted: row.BasicInfoCompleted, PackagesCompleted: row.PackagesCompleted,
		RequirementsCompleted: row.RequirementsCompleted, MediaCompleted: row.MediaCompleted,
		PictureFileID: row.PictureFileID, PictureURL: row.PictureURL,
		CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if row.PublishedAt != nil {
		gig.PublishedAt = row.PublishedAt.UTC().Format(time.RFC3339Nano)
	}

	type packageRow struct {
		ID           string `db:"package_id"`
		GigID        string `db:"gig_id"`
		Tier         string `db:"tier"`
		Description  string `db:"description"`
		DeliveryDays int32  `db:"delivery_days"`
		PriceCents   int64  `db:"price_cents"`
		SortOrder    int32  `db:"sort_order"`
	}
	packageRows := make([]packageRow, 0, 3)
	if err := h.db.SelectContext(ctx, &packageRows, `
		SELECT package_id, gig_id, tier, description, delivery_days, price_cents, sort_order
		FROM packages
		WHERE gig_id=$1
		ORDER BY sort_order, package_id
	`, gigID); err != nil {
		return Gig{}, err
	}
	packages := make([]GigPackage, 0, len(packageRows))
	for _, pkg := range packageRows {
		packages = append(packages, GigPackage{ID: pkg.ID, GigID: pkg.GigID, Tier: pkg.Tier, Description: pkg.Description, DeliveryDays: pkg.DeliveryDays, PriceCents: pkg.PriceCents, SortOrder: pkg.SortOrder})
	}
	gig.Packages = packages

	type questionRow struct {
		ID        string `db:"question_id"`
		GigID     string `db:"gig_id"`
		Content   string `db:"content"`
		SortOrder int32  `db:"sort_order"`
	}
	questionRows := make([]questionRow, 0)
	if err := h.db.SelectContext(ctx, &questionRows, `
		SELECT question_id, gig_id, content, sort_order
		FROM service_questions
		WHERE gig_id=$1
		ORDER BY sort_order, question_id
	`, gigID); err != nil {
		return Gig{}, err
	}
	questions := make([]GigQuestion, 0, len(questionRows))
	for _, question := range questionRows {
		questions = append(questions, GigQuestion{ID: question.ID, GigID: question.GigID, Content: question.Content, SortOrder: question.SortOrder})
	}
	gig.Questions = questions
	return gig, nil
}

func (h *Handler) loadGigBySlug(ctx context.Context, ownerID, slug string) (Gig, error) {
	var gigID string
	if err := h.db.GetContext(ctx, &gigID, `SELECT gig_id FROM services WHERE slug=$1 AND seller_user_id=$2`, slug, ownerID); err != nil {
		return Gig{}, err
	}
	return h.loadGig(ctx, gigID, ownerID, true)
}

func (h *Handler) listGigPreviews(ctx context.Context, sellerID, status, sortBy, orderBy string, page, limit int) (GigPreviewPage, error) {
	offset := (page - 1) * limit
	orderClause, err := gigListOrderClause(sortBy, orderBy)
	if err != nil {
		return GigPreviewPage{}, err
	}
	statusClause := ""
	args := []any{sellerID}
	if status = strings.TrimSpace(strings.ToLower(status)); status != "" && status != "all" {
		if status != "draft" && status != "published" {
			return GigPreviewPage{}, errInvalidGigListStatus
		}
		statusClause = " AND g.status=$2"
		args = append(args, status)
	}
	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		WITH review_stats AS (
			SELECT gig_id, COUNT(*) AS total_reviews, COALESCE(AVG(rating), 0) AS rating_avg
			FROM reviews
			GROUP BY gig_id
		),
		order_stats AS (
			SELECT gig_id, COUNT(*) AS order_count
			FROM orders
			GROUP BY gig_id
		),
		min_prices AS (
			SELECT gig_id, COALESCE(MIN(price_cents), 0) AS min_price_cents
			FROM packages
			GROUP BY gig_id
		)
		SELECT
			g.gig_id,
			g.slug,
			g.title,
			COALESCE(g.short_info, '') AS short_info,
			COALESCE(mp.min_price_cents, 0) AS minimum_price_cents,
			COALESCE(g.picture_url, '') AS picture_url,
			g.created_at,
			g.status,
			COALESCE(g.published_at, g.created_at) AS published_at,
			g.updated_at,
			COALESCE(rs.rating_avg, 0) AS rating_avg,
			COALESCE(rs.total_reviews, 0) AS total_reviews,
			COALESCE(os.order_count, 0) AS order_count
		FROM services g
		LEFT JOIN review_stats rs ON rs.gig_id = g.gig_id
		LEFT JOIN order_stats os ON os.gig_id = g.gig_id
		LEFT JOIN min_prices mp ON mp.gig_id = g.gig_id
		WHERE g.seller_user_id=$1%s
		ORDER BY %s, g.gig_id DESC
		LIMIT $%d OFFSET $%d
	`, statusClause, orderClause, len(args)-1, len(args))
	rows, err := h.db.QueryxContext(ctx, query, args...)
	if err != nil {
		return GigPreviewPage{}, err
	}
	defer rows.Close()
	items := make([]GigPreview, 0)
	for rows.Next() {
		var item GigPreview
		if err := rows.Scan(&item.GigID, &item.Slug, &item.Title, &item.ShortInfo, &item.MinimumPriceCents, &item.PictureURL, &item.CreatedAt, &item.Status, &item.PublishedAt, &item.UpdatedAt, &item.RatingAvg, &item.TotalReviews, &item.OrderCount); err != nil {
			return GigPreviewPage{}, err
		}
		items = append(items, item)
	}
	var totalServices int
	countQuery := `SELECT COUNT(*) FROM services WHERE seller_user_id=$1`
	countArgs := []any{sellerID}
	status = strings.TrimSpace(strings.ToLower(status))
	if status != "" && status != "all" {
		countQuery += ` AND status=$2`
		countArgs = append(countArgs, status)
	}
	if err := h.db.GetContext(ctx, &totalServices, countQuery, countArgs...); err != nil {
		return GigPreviewPage{}, err
	}
	totalPages := int32(0)
	if totalServices > 0 {
		totalPages = int32((totalServices + limit - 1) / limit)
	}
	return GigPreviewPage{Items: items, Page: int32(page), Limit: int32(limit), TotalPages: totalPages}, nil
}

func parseGigListQuery(ctx *fiber.Ctx) (string, string, string, int, int, error) {
	status := strings.TrimSpace(strings.ToLower(ctx.Query("status", "")))
	if status != "" && status != "all" && status != "draft" && status != "published" {
		return "", "", "", 0, 0, errInvalidGigListStatus
	}
	sortBy := strings.TrimSpace(strings.ToLower(ctx.Query("sort", "")))
	if sortBy == "" {
		sortBy = "created_at"
	}
	if _, err := gigListOrderClause(sortBy, "desc"); err != nil {
		return "", "", "", 0, 0, err
	}
	orderBy := strings.TrimSpace(strings.ToLower(ctx.Query("order", "")))
	if orderBy == "" {
		orderBy = "desc"
	}
	if orderBy != "asc" && orderBy != "desc" {
		return "", "", "", 0, 0, errInvalidGigListOrder
	}
	page := 1
	limit := 10
	if v := ctx.Query("page", ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		} else {
			return "", "", "", 0, 0, errInvalidGigListPage
		}
	}
	if v := ctx.Query("limit", ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		} else {
			return "", "", "", 0, 0, errInvalidGigListLimit
		}
	}
	return status, sortBy, orderBy, page, limit, nil
}

func gigListOrderClause(sortBy, orderBy string) (string, error) {
	sortBy = strings.TrimSpace(strings.ToLower(sortBy))
	orderBy = strings.TrimSpace(strings.ToLower(orderBy))
	if orderBy != "asc" && orderBy != "desc" {
		return "", errInvalidGigListOrder
	}
	direction := "ASC"
	if orderBy == "desc" {
		direction = "DESC"
	}
	switch sortBy {
	case "", "created_at":
		return "g.created_at " + direction, nil
	case "updated_at":
		return "g.updated_at " + direction, nil
	case "rating_avg":
		return "COALESCE(rs.rating_avg, 0) " + direction, nil
	case "total_reviews":
		return "COALESCE(rs.total_reviews, 0) " + direction, nil
	case "order_count":
		return "COALESCE(os.order_count, 0) " + direction, nil
	case "minimum_price_cents":
		return "COALESCE(mp.min_price_cents, 0) " + direction, nil
	case "title":
		return "g.title " + direction, nil
	default:
		return "", errInvalidGigListSort
	}
}

func parsePositiveGigListIntQuery(value string, defaultValue int, invalidErr error) (int, error) {
	if strings.TrimSpace(value) == "" {
		return defaultValue, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n <= 0 {
		return 0, invalidErr
	}
	return n, nil
}
