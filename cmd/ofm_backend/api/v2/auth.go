package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"ofm_backend/internal/persistence"
)

type v2SignupSession struct {
	SessionID        string     `db:"session_id"`
	ClientID         string     `db:"client_id"`
	Email            string     `db:"email"`
	Username         string     `db:"username"`
	FirstName        string     `db:"first_name"`
	Surname          string     `db:"surname"`
	PasswordHash     string     `db:"password_hash"`
	VerificationCode string     `db:"verification_code"`
	Status           string     `db:"status"`
	UserID           *string    `db:"user_id"`
	VerifiedAt       *time.Time `db:"verified_at"`
	ExpiresAt        time.Time  `db:"expires_at"`
}

type v2User struct {
	UserID       string    `db:"user_id"`
	ClientID     string    `db:"client_id"`
	Email        string    `db:"email"`
	Username     string    `db:"username"`
	FirstName    string    `db:"first_name"`
	Surname      string    `db:"surname"`
	PasswordHash string    `db:"password_hash"`
	Role         string    `db:"role"`
	AvatarURL    string    `db:"avatar_url"`
	About        string    `db:"about"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
}

type v2AuthUser struct {
	UserID       string `db:"user_id"`
	ClientID     string `db:"client_id"`
	Email        string `db:"email"`
	Username     string `db:"username"`
	PasswordHash string `db:"password_hash"`
	Role         string `db:"role"`
}

func numericRequestID(value string) (string, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return "", fmt.Errorf("invalid numeric ID")
	}
	return strconv.FormatInt(id, 10), nil
}

func (h *Handler) registrationConflict(ctx context.Context, email, username string) (string, bool, bool, bool, error) {
	var emailTaken bool
	if err := h.db.GetContext(ctx, &emailTaken, `
		SELECT EXISTS (
			SELECT 1
			FROM users
			WHERE LOWER(email) = LOWER($1)
		)
	`, email); err != nil {
		return "", false, false, false, err
	}
	var usernameTaken bool
	if err := h.db.GetContext(ctx, &usernameTaken, `
		SELECT EXISTS (
			SELECT 1
			FROM users
			WHERE LOWER(username) = LOWER($1)
		)
	`, username); err != nil {
		return "", false, false, false, err
	}
	if emailTaken || usernameTaken {
		return "found_completed", usernameTaken, emailTaken, true, nil
	}

	if err := h.db.GetContext(ctx, &emailTaken, `
		SELECT EXISTS (
			SELECT 1
			FROM signup_sessions
			WHERE expires_at > now()
			  AND LOWER(email) = LOWER($1)
		)
	`, email); err != nil {
		return "", false, false, false, err
	}
	if err := h.db.GetContext(ctx, &usernameTaken, `
		SELECT EXISTS (
			SELECT 1
			FROM signup_sessions
			WHERE expires_at > now()
			  AND LOWER(username) = LOWER($1)
		)
	`, username); err != nil {
		return "", false, false, false, err
	}
	if emailTaken || usernameTaken {
		return "found_pending", usernameTaken, emailTaken, true, nil
	}
	return "", false, false, false, nil
}

func (h *Handler) SignUp(ctx *fiber.Ctx) error {
	var req SignUpRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	username := strings.TrimSpace(req.Username)
	firstName := strings.TrimSpace(req.FirstName)
	surname := strings.TrimSpace(req.Surname)
	password := req.Password
	if _, err := mail.ParseAddress(email); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid email"})
	}
	if strings.TrimSpace(username) == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid username"})
	}
	if len(password) < 8 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid password"})
	}
	commandID := strings.TrimSpace(ctx.Get("X-Command-ID"))
	if commandID != "" {
		if existing, lookupErr := h.authRepo.SignupSessionByRecoveryCommand(ctx.Context(), commandID); lookupErr == nil {
			return ctx.Status(fiber.StatusAccepted).JSON(SignUpResult{
				SessionID: existing.SessionID, ClientID: existing.ClientID, UserID: existing.UserID,
				Status: "pending",
			})
		} else if !errors.Is(lookupErr, sql.ErrNoRows) {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load recovery registration"})
		}
	}

	if h.ids == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "numeric identity store unavailable"})
	}
	sessionNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "signup_session")
	if err != nil {
		if h.log != nil {
			h.log.Warn("auth me identity resolution failed", logging.Err(err), logging.String("principal", ctx.Get("X-Recovery-Principal-ID")), logging.String("username", ctx.Get("X-Recovery-Username")))
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate session ID"})
	}
	clientNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "client")
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate client ID"})
	}
	userNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "user")
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate user ID"})
	}
	sessionID := strconv.FormatInt(sessionNumericID, 10)
	clientID := strconv.FormatInt(clientNumericID, 10)
	userID := strconv.FormatInt(userNumericID, 10)
	if strings.TrimSpace(req.ClientID) != "" {
		if parsedID, parseErr := strconv.ParseInt(strings.TrimSpace(req.ClientID), 10, 64); parseErr == nil && parsedID > 0 {
			clientID = strconv.FormatInt(parsedID, 10)
		} else {
			mappedID, mapErr := h.ids.ResolveOrCreate(ctx.Context(), "client", strings.TrimSpace(req.ClientID))
			if mapErr != nil {
				return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid client_id"})
			}
			clientID = strconv.FormatInt(mappedID, 10)
		}
	}
	code := h.randomCode()
	hash, err := h.hashPassword(password)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create session"})
	}

	state, usernameTaken, emailTaken, found, err := h.registrationConflict(ctx.Context(), email, username)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create session"})
	}
	if found {
		if commandID != "" && state == "found_pending" {
			if existing, lookupErr := h.authRepo.PendingSignupByIdentity(ctx.Context(), email, username); lookupErr == nil {
				return ctx.Status(fiber.StatusAccepted).JSON(SignUpResult{
					SessionID: existing.SessionID, ClientID: existing.ClientID, UserID: existing.UserID,
					Status: "pending", ConflictState: "", UsernameTaken: false, EmailTaken: false,
				})
			} else if !errors.Is(lookupErr, sql.ErrNoRows) {
				return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load pending recovery registration"})
			}
		}
		return ctx.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error":          "registration conflict",
			"state":          state,
			"username_taken": usernameTaken,
			"email_taken":    emailTaken,
		})
	}

	now := time.Now().UTC()
	tx, err := h.db.BeginTxx(ctx.UserContext(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create session"})
	}
	defer func() { _ = tx.Rollback() }()
	authRepo := persistence.NewAuthRepository(tx)
	err = authRepo.CreateSignupSession(ctx.UserContext(), persistence.SignupRecord{SessionID: sessionID, ClientID: clientID, UserID: userID, Email: email, Username: username, FirstName: firstName, Surname: surname, PasswordHash: hash, VerificationCode: code, RecoveryCommandID: commandID, ExpiresAt: now.Add(15 * time.Minute)})
	if err != nil {
		return ctx.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "account already exists"})
	}
	if err := h.sendRegistrationVerificationEmail(email, username, code); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to send verification email"})
	}
	if err := h.enqueueRealtimeRegistrationEvent(ctx.UserContext(), tx, sessionID, "registration.code_sent", "accepted"); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to publish registration notification"})
	}
	if err := persistence.CommitContext(ctx.UserContext(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create session"})
	}

	return ctx.Status(fiber.StatusAccepted).JSON(SignUpResult{
		SessionID:     sessionID,
		ClientID:      clientID,
		UserID:        userID,
		Status:        "pending",
		ConflictState: "",
		UsernameTaken: false,
		EmailTaken:    false,
	})
}

func (h *Handler) VerifyEmail(ctx *fiber.Ctx) error {
	var req VerifyEmailRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}

	sid, err := numericRequestID(req.SessionID)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid session_id"})
	}
	cid, err := numericRequestID(req.ClientID)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid client_id"})
	}

	tx, err := h.db.BeginTxx(ctx.UserContext(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to verify email"})
	}
	defer func() { _ = tx.Rollback() }()
	status, err := persistence.NewAuthRepository(tx).VerifySignupSession(ctx.UserContext(), sid, cid, strings.TrimSpace(req.Code))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid verification code"})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to verify email"})
	}
	if err := h.enqueueRealtimeRegistrationEvent(ctx.UserContext(), tx, req.SessionID, "registration.completed", "completed"); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to publish registration notification"})
	}
	if err := persistence.CommitContext(ctx.UserContext(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to verify email"})
	}

	return ctx.Status(fiber.StatusAccepted).JSON(VerifyEmailResult{
		SessionID: req.SessionID,
		ClientID:  req.ClientID,
		Status:    status,
	})
}

func (h *Handler) CompleteRegistration(ctx *fiber.Ctx) error {
	var req CompleteRegistrationRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	sid, err := numericRequestID(req.SessionID)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid session_id"})
	}
	cid, err := numericRequestID(req.ClientID)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid client_id"})
	}

	var s v2SignupSession
	if err := h.db.GetContext(ctx.Context(), &s, `
		SELECT session_id, client_id, email, username, first_name, surname, password_hash, verification_code, status, user_id, verified_at, expires_at
		FROM signup_sessions
		WHERE session_id=$1 AND client_id=$2
	`, sid, cid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "registration session not found"})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete registration"})
	}
	if s.Status != "verified" {
		if s.Status == "completed" {
			return ctx.Status(fiber.StatusGone).JSON(fiber.Map{"error": "registration tokens already claimed"})
		}
		return ctx.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "registration is not completed"})
	}

	if s.UserID == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete registration"})
	}
	userID := *s.UserID
	now := time.Now().UTC()
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete registration"})
	}
	defer func() { _ = tx.Rollback() }()

	err = h.authRepo.CreateUser(ctx.Context(), tx, persistence.UserRecord{UserID: userID, ClientID: cid, Email: s.Email, Username: s.Username, FirstName: s.FirstName, Surname: s.Surname, PasswordHash: s.PasswordHash, CreatedAt: now})
	if err != nil {
		return ctx.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "account already exists"})
	}

	roles := userRoles("user")
	accessToken, err := h.signToken(userID, s.Username, s.Email, roles, h.accessTTL())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	refreshToken, err := h.signToken(userID, s.Username, s.Email, roles, h.refreshTTL())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	refreshNumericID, _, identityErr := h.ids.CreateIdentity(ctx.UserContext(), "refresh_token")
	if identityErr != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate refresh token ID"})
	}
	if err = h.authRepo.CreateRefreshTokenTx(ctx.Context(), tx, strconv.FormatInt(refreshNumericID, 10), userID, refreshToken, now, now.Add(h.refreshTTL())); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	err = h.authRepo.CompleteSignup(ctx.Context(), tx, sid, cid)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete registration"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete registration"})
	}
	h.setAuthCookies(ctx, accessToken, refreshToken)

	return ctx.Status(fiber.StatusOK).JSON(AuthTokensResult{
		UserID:       userID,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(h.accessTTL() / time.Second),
	})
}

func (h *Handler) SignIn(ctx *fiber.Ctx) error {
	var req SignInRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if strings.TrimSpace(req.Identifier) == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid identifier"})
	}
	if strings.TrimSpace(req.Password) == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid password"})
	}

	var user v2AuthUser
	if err := h.db.GetContext(ctx.Context(), &user, `
		SELECT c.user_id, u.client_id, c.email, c.username, c.password_hash, COALESCE(u.role,'user')
		FROM auth_credentials c
		LEFT JOIN users u ON u.user_id=c.user_id
		WHERE (c.username=$1 OR c.email=$1)
		  AND c.email_verified=true
		  AND c.status='email_verified'
		LIMIT 1
	`, req.Identifier); err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid credentials"})
	}
	if !h.checkPassword(user.PasswordHash, req.Password) {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid credentials"})
	}

	roles := userRoles(user.Role)
	accessToken, err := h.signToken(user.UserID, user.Username, user.Email, roles, h.accessTTL())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	refreshToken, err := h.signToken(user.UserID, user.Username, user.Email, roles, h.refreshTTL())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	now := time.Now().UTC()
	if h.ids != nil {
		if refreshNumericID, _, identityErr := h.ids.CreateIdentity(ctx.UserContext(), "refresh_token"); identityErr == nil {
			_ = h.authRepo.CreateRefreshToken(ctx.Context(), strconv.FormatInt(refreshNumericID, 10), user.UserID, refreshToken, now, now.Add(h.refreshTTL()))
		}
	}
	h.setAuthCookies(ctx, accessToken, refreshToken)

	return ctx.Status(fiber.StatusOK).JSON(AuthTokensResult{
		UserID:       user.UserID,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(h.accessTTL() / time.Second),
	})
}

func (h *Handler) Refresh(ctx *fiber.Ctx) error {
	var req RefreshTokensRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if req.RefreshToken == "" {
		req.RefreshToken = ctx.Cookies("refreshToken", "")
	}
	claims, err := h.parseToken(req.RefreshToken)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid token"})
	}
	userID := strings.TrimSpace(claims.Subject)

	var user v2User
	if err := h.db.GetContext(ctx.Context(), &user, `
		SELECT user_id, COALESCE(client_id::text, '') AS client_id, email, username, first_name, surname, password_hash, role, avatar_url, about, created_at, updated_at
		FROM users WHERE user_id=$1::bigint
	`, userID); err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid token"})
	}
	var credentialStatus string
	if err := h.db.GetContext(ctx.Context(), &credentialStatus, `SELECT status FROM auth_credentials WHERE user_id=$1 AND email_verified=true`, user.UserID); err != nil || credentialStatus != "email_verified" {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid token"})
	}
	var existing string
	if err := h.db.GetContext(ctx.Context(), &existing, `
		SELECT refresh_token FROM auth_refresh_tokens WHERE refresh_token=$1 AND user_id=$2 AND expires_at > now()
	`, req.RefreshToken, user.UserID); err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid token"})
	}

	roles := userRoles(user.Role)
	accessToken, err := h.signToken(user.UserID, user.Username, user.Email, roles, h.accessTTL())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	newRefresh, err := h.signToken(user.UserID, user.Username, user.Email, roles, h.refreshTTL())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to issue tokens"})
	}
	_ = h.authRepo.RotateRefreshToken(ctx.Context(), existing, user.UserID, newRefresh, time.Now().UTC().Add(h.refreshTTL()))
	h.setAuthCookies(ctx, accessToken, newRefresh)

	return ctx.Status(fiber.StatusOK).JSON(AuthTokensResult{
		UserID:       user.UserID,
		AccessToken:  accessToken,
		RefreshToken: newRefresh,
		TokenType:    "Bearer",
		ExpiresIn:    int64(h.accessTTL() / time.Second),
	})
}

func (h *Handler) SignOut(ctx *fiber.Ctx) error {
	var req SignOutRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	_ = h.authRepo.DeleteRefreshToken(ctx.Context(), req.RefreshToken)
	if accessToken := ctx.Cookies("accessToken", ""); accessToken != "" {
		_ = h.authRepo.BlacklistTokens(ctx.Context(), accessToken)
	}
	if req.RefreshToken != "" {
		_ = h.authRepo.BlacklistTokens(ctx.Context(), req.RefreshToken)
	}
	h.clearAuthCookies(ctx)
	return ctx.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) Me(ctx *fiber.Ctx) error {
	userID, username, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var user v2User
	if err := h.db.GetContext(ctx.Context(), &user, `
		SELECT user_id, COALESCE(client_id::text, '') AS client_id, email, username, first_name, surname, password_hash, role, avatar_url, about, created_at, updated_at
		FROM users WHERE user_id=$1::bigint OR ($2::text <> '' AND username=$2::text)
	`, userID, username); err != nil {
		if h.log != nil {
			h.log.Warn("auth me user lookup failed", logging.Err(err), logging.String("resolved_user_id", userID), logging.String("resolved_username", username))
		}
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	return ctx.Status(fiber.StatusOK).JSON(User{
		UserID:         user.UserID,
		Username:       user.Username,
		DisplayName:    fmt.Sprintf("%s %s", user.FirstName, user.Surname),
		AvatarID:       "",
		AvatarURL:      user.AvatarURL,
		About:          user.About,
		ReviewsSummary: nil,
	})
}
