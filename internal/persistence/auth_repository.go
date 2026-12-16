package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// AuthRepository owns PostgreSQL auth state used by v2 HTTP and migration
// projection paths.
type AuthRepository struct{ exec SQLExecutor }

var errAuthRepositoryRequiresRows = errors.New("auth repository requires a row-capable SQL executor")

type authRowExecutor interface {
	SQLExecutor
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// SignupRecord contains the durable registration-session fields.
type SignupRecord struct {
	SessionID, ClientID, UserID                                         string
	Email, Username, FirstName, Surname, PasswordHash, VerificationCode string
	RecoveryCommandID                                                   string
	ExpiresAt                                                           time.Time
}

// UserRecord contains identity fields written when registration completes.
type UserRecord struct {
	UserID, ClientID                                  string
	Email, Username, FirstName, Surname, PasswordHash string
	CreatedAt                                         time.Time
}

// ProfileRecord contains profile fields carried by canonical user events.
type ProfileRecord struct {
	UserID, Email, Username, FirstName, Surname, AvatarID, AvatarURL, About, Status string
	IsActive                                                                        bool
	IsActiveSet                                                                     bool
}

// ServiceCredentialRecord contains the auth-service fields retained in the
// service-shaped projection table alongside the legacy users row.
type ServiceCredentialRecord struct {
	UserID, Email, Username, PasswordHash, Status string
	EmailVerified                                 bool
}

// VerificationCodeRecord is the service-shaped email verification projection.
type VerificationCodeRecord struct {
	ID, UserID, TokenHash string
	ExpiresAt             time.Time
	UsedAt                *time.Time
}

// RefreshTokenRecord is the service-shaped refresh-token projection.
type RefreshTokenRecord struct {
	ID, UserID, TokenHash string
	ExpiresAt             time.Time
	RevokedAt             *time.Time
}

// UserRoleRecord is the service-owned role assignment projection.
type UserRoleRecord struct {
	UserID, Role string
}

// UpsertProfile projects a user profile event through the auth-owned
// compatibility repository without replacing an existing password hash.
func (r *AuthRepository) UpsertProfile(ctx context.Context, rec ProfileRecord) error {
	projectedEmail := rec.Email
	if strings.TrimSpace(projectedEmail) == "" {
		projectedEmail = "pending+" + rec.UserID + "@invalid.local"
	}
	_, err := r.exec.ExecContext(ctx, `INSERT INTO users (user_id,email,username,first_name,surname,password_hash,role,avatar_url,about,is_active,status,avatar_id,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,'','user',$6,$7,$8,COALESCE(NULLIF($9,''),'pending_registration'),CAST(NULLIF(CAST($10 AS TEXT),'') AS BIGINT),now(),now()) ON CONFLICT (user_id) DO UPDATE SET email=CASE WHEN NULLIF($12,'') IS NOT NULL THEN EXCLUDED.email ELSE users.email END,username=COALESCE(NULLIF(EXCLUDED.username,''),users.username),first_name=COALESCE(NULLIF(EXCLUDED.first_name,''),users.first_name),surname=COALESCE(NULLIF(EXCLUDED.surname,''),users.surname),avatar_url=COALESCE(NULLIF(EXCLUDED.avatar_url,''),users.avatar_url),about=COALESCE(NULLIF(EXCLUDED.about,''),users.about),is_active=CASE WHEN $11 THEN EXCLUDED.is_active ELSE users.is_active END,status=COALESCE(NULLIF(EXCLUDED.status,''),users.status),avatar_id=COALESCE(EXCLUDED.avatar_id,users.avatar_id),updated_at=now()`, rec.UserID, projectedEmail, rec.Username, rec.FirstName, rec.Surname, rec.AvatarURL, rec.About, rec.IsActive, rec.Status, rec.AvatarID, rec.IsActiveSet, rec.Email)
	return err
}

// NewAuthRepository constructs an auth repository over the shared store.
func NewAuthRepository(exec SQLExecutor) *AuthRepository {
	if exec == nil {
		return nil
	}
	return &AuthRepository{exec: exec}
}

// BlacklistTokens invalidates access/refresh tokens atomically from the
// caller's perspective using PostgreSQL conflict-safe writes.
func (r *AuthRepository) BlacklistTokens(ctx context.Context, tokens ...string) error {
	for _, token := range tokens {
		if token == "" {
			continue
		}
		if _, err := r.exec.ExecContext(ctx, `INSERT INTO blacklisted_tokens (token) VALUES ($1) ON CONFLICT (token) DO NOTHING`, token); err != nil {
			return err
		}
	}
	return nil
}

// UpsertCredentials projects auth-owned identity fields into the monolith
// compatibility users table.
func (r *AuthRepository) UpsertCredentials(ctx context.Context, userID, email, username string) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO users (user_id,email,username,first_name,surname,password_hash,role,avatar_url,about,created_at,updated_at) VALUES ($1,$2,$3,'','','','user','','',now(),now()) ON CONFLICT (user_id) DO UPDATE SET email=COALESCE(NULLIF(EXCLUDED.email,''),users.email),username=COALESCE(NULLIF(EXCLUDED.username,''),users.username),updated_at=now()`, userID, email, username)
	return err
}

// UpsertServiceCredentials projects canonical auth credentials without
// overwriting a password hash when an update event carries only identity data.
func (r *AuthRepository) UpsertServiceCredentials(ctx context.Context, rec ServiceCredentialRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO auth_credentials (user_id,email,username,password_hash,email_verified,status,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,COALESCE(NULLIF($6,''),'pending_registration'),now(),now()) ON CONFLICT (user_id) DO UPDATE SET email=COALESCE(NULLIF(EXCLUDED.email,''),auth_credentials.email),username=COALESCE(NULLIF(EXCLUDED.username,''),auth_credentials.username),password_hash=COALESCE(NULLIF(EXCLUDED.password_hash,''),auth_credentials.password_hash),email_verified=EXCLUDED.email_verified,status=COALESCE(NULLIF(EXCLUDED.status,''),auth_credentials.status),updated_at=now()`, rec.UserID, rec.Email, rec.Username, rec.PasswordHash, rec.EmailVerified, rec.Status)
	return err
}

// UpsertUserRole projects an auth-service role assignment idempotently.
func (r *AuthRepository) UpsertUserRole(ctx context.Context, rec UserRoleRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO auth_user_roles (user_id,role,created_at) VALUES ($1,$2,now()) ON CONFLICT (user_id,role) DO NOTHING`, rec.UserID, rec.Role)
	return err
}

// DeleteUserRole removes a deactivated auth-service role assignment.
func (r *AuthRepository) DeleteUserRole(ctx context.Context, rec UserRoleRecord) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM auth_user_roles WHERE user_id=$1 AND role=$2`, rec.UserID, rec.Role)
	return err
}

// DeactivateServiceCredentials preserves the auth-service credential row while
// preventing it from being treated as verified after a canonical deactivation.
func (r *AuthRepository) DeactivateServiceCredentials(ctx context.Context, userID string) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE auth_credentials SET email_verified=false,updated_at=now() WHERE user_id=$1`, userID)
	return err
}

// UpsertVerificationCode projects an auth-service verification-code event.
func (r *AuthRepository) UpsertVerificationCode(ctx context.Context, rec VerificationCodeRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO email_verification_codes (email_verification_code_id,user_id,token_hash,expires_at,used_at,created_at) VALUES ($1,$2,$3,$4,$5,now()) ON CONFLICT (email_verification_code_id) DO UPDATE SET user_id=EXCLUDED.user_id,token_hash=EXCLUDED.token_hash,expires_at=EXCLUDED.expires_at,used_at=EXCLUDED.used_at`, rec.ID, rec.UserID, rec.TokenHash, rec.ExpiresAt, rec.UsedAt)
	return err
}

// DeleteVerificationCode removes a deactivated verification-code projection.
func (r *AuthRepository) DeleteVerificationCode(ctx context.Context, id string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM email_verification_codes WHERE email_verification_code_id=$1`, id)
	return err
}

// UpsertRefreshToken projects an auth-service refresh-token event.
func (r *AuthRepository) UpsertRefreshToken(ctx context.Context, rec RefreshTokenRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO refresh_tokens (refresh_token_id,user_id,token_hash,expires_at,revoked_at,created_at) VALUES ($1,$2,$3,$4,$5,now()) ON CONFLICT (refresh_token_id) DO UPDATE SET user_id=EXCLUDED.user_id,token_hash=EXCLUDED.token_hash,expires_at=EXCLUDED.expires_at,revoked_at=EXCLUDED.revoked_at`, rec.ID, rec.UserID, rec.TokenHash, rec.ExpiresAt, rec.RevokedAt)
	return err
}

// DeleteProjectedRefreshToken removes a revoked service refresh-token projection.
func (r *AuthRepository) DeleteProjectedRefreshToken(ctx context.Context, id string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM refresh_tokens WHERE refresh_token_id=$1`, id)
	return err
}

// DeactivateCredentials records the deactivation timestamp for a user.
func (r *AuthRepository) DeactivateCredentials(ctx context.Context, userID string) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE users SET is_active=false,status='deactivated',updated_at=now() WHERE user_id=$1`, userID)
	return err
}

// DeactivateProfile marks a projected user profile inactive without deleting history.
func (r *AuthRepository) DeactivateProfile(ctx context.Context, userID string) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE users SET is_active=false,status='deactivated',updated_at=now() WHERE user_id=$1`, userID)
	return err
}

// CreateSignupSession persists a pending registration session.
func (r *AuthRepository) CreateSignupSession(ctx context.Context, rec SignupRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO signup_sessions (session_id,client_id,user_id,email,username,first_name,surname,password_hash,verification_code,status,recovery_command_id,created_at,updated_at,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11,$11,$12)`, rec.SessionID, rec.ClientID, rec.UserID, rec.Email, rec.Username, rec.FirstName, rec.Surname, rec.PasswordHash, rec.VerificationCode, rec.RecoveryCommandID, time.Now().UTC(), rec.ExpiresAt)
	return err
}

// SignupSessionByRecoveryCommand returns the pending session previously
// created for a recovery command, allowing duplicate fallback delivery to
// return the original public identity instead of creating a second session.
func (r *AuthRepository) SignupSessionByRecoveryCommand(ctx context.Context, commandID string) (SignupRecord, error) {
	exec, ok := r.exec.(authRowExecutor)
	if !ok {
		return SignupRecord{}, errAuthRepositoryRequiresRows
	}
	var rec SignupRecord
	err := exec.QueryRowContext(ctx, `SELECT session_id,client_id,user_id,email,username,first_name,surname,password_hash,verification_code,expires_at FROM signup_sessions WHERE recovery_command_id=$1 AND status='pending' AND expires_at > now()`, commandID).Scan(&rec.SessionID, &rec.ClientID, &rec.UserID, &rec.Email, &rec.Username, &rec.FirstName, &rec.Surname, &rec.PasswordHash, &rec.VerificationCode, &rec.ExpiresAt)
	return rec, err
}

// PendingSignupByIdentity returns an active pending session for a recovery
// retry whose command identifier was regenerated by an upstream transport.
func (r *AuthRepository) PendingSignupByIdentity(ctx context.Context, email, username string) (SignupRecord, error) {
	exec, ok := r.exec.(authRowExecutor)
	if !ok {
		return SignupRecord{}, errAuthRepositoryRequiresRows
	}
	var rec SignupRecord
	err := exec.QueryRowContext(ctx, `SELECT session_id,client_id,user_id,email,username,first_name,surname,password_hash,verification_code,expires_at FROM signup_sessions WHERE status='pending' AND expires_at > now() AND (LOWER(email)=LOWER($1) OR LOWER(username)=LOWER($2)) ORDER BY created_at DESC LIMIT 1`, email, username).Scan(&rec.SessionID, &rec.ClientID, &rec.UserID, &rec.Email, &rec.Username, &rec.FirstName, &rec.Surname, &rec.PasswordHash, &rec.VerificationCode, &rec.ExpiresAt)
	return rec, err
}

// DeleteSignupSession removes an un-sendable registration session.
func (r *AuthRepository) DeleteSignupSession(ctx context.Context, id string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM signup_sessions WHERE session_id=$1`, id)
	return err
}

// VerifySignupSession atomically verifies a valid registration code.
func (r *AuthRepository) VerifySignupSession(ctx context.Context, sessionID, clientID string, code string) (string, error) {
	exec, ok := r.exec.(authRowExecutor)
	if !ok {
		return "", errAuthRepositoryRequiresRows
	}
	var status string
	err := exec.QueryRowContext(ctx, `UPDATE signup_sessions SET status='verified',verified_at=now(),updated_at=now() WHERE session_id=$1 AND client_id=$2 AND verification_code=$3 AND expires_at > now() RETURNING status`, sessionID, clientID, code).Scan(&status)
	return status, err
}

// CreateUser completes registration's user write in the supplied transaction.
func (r *AuthRepository) CreateUser(ctx context.Context, tx *sqlx.Tx, user UserRecord) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO users (user_id,client_id,email,username,first_name,surname,password_hash,role,avatar_url,about,is_active,status,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,'user','','',true,'active',$8,$8) ON CONFLICT (user_id) DO UPDATE SET client_id=EXCLUDED.client_id,email=EXCLUDED.email,username=EXCLUDED.username,first_name=EXCLUDED.first_name,surname=EXCLUDED.surname,password_hash=EXCLUDED.password_hash,is_active=true,status='active',updated_at=EXCLUDED.updated_at WHERE users.status='pending_registration' AND users.email=EXCLUDED.email AND users.username=EXCLUDED.username`, user.UserID, user.ClientID, user.Email, user.Username, user.FirstName, user.Surname, user.PasswordHash, user.CreatedAt)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errRegistrationIdentityNotPromotable
	}

	result, err = tx.ExecContext(ctx, `INSERT INTO auth_credentials (user_id,email,username,password_hash,email_verified,status,created_at,updated_at) VALUES ($1,$2,$3,$4,true,'email_verified',$5,$5) ON CONFLICT (user_id) DO UPDATE SET email=EXCLUDED.email,username=EXCLUDED.username,password_hash=EXCLUDED.password_hash,email_verified=true,status='email_verified',updated_at=EXCLUDED.updated_at WHERE auth_credentials.status='pending_registration' AND auth_credentials.email=EXCLUDED.email AND auth_credentials.username=EXCLUDED.username`, user.UserID, user.Email, user.Username, user.PasswordHash, user.CreatedAt)
	if err != nil {
		return err
	}
	rows, err = result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errRegistrationIdentityNotPromotable
	}
	return nil
}

// CreateRefreshTokenTx stores a refresh token within the registration transaction.
func (r *AuthRepository) CreateRefreshTokenTx(ctx context.Context, tx *sqlx.Tx, tokenID, userID string, token string, created, expires time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO auth_refresh_tokens (token_id,user_id,refresh_token,created_at,expires_at) VALUES ($1,$2,$3,$4,$5)`, tokenID, userID, token, created, expires)
	return err
}

// CompleteSignup marks a verified session as completed.
func (r *AuthRepository) CompleteSignup(ctx context.Context, tx *sqlx.Tx, sessionID, clientID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE signup_sessions SET status='completed',updated_at=now() WHERE session_id=$1 AND client_id=$2`, sessionID, clientID)
	return err
}

// CreateRefreshToken stores a newly issued refresh token.
func (r *AuthRepository) CreateRefreshToken(ctx context.Context, tokenID, userID string, token string, created, expires time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO auth_refresh_tokens (token_id,user_id,refresh_token,created_at,expires_at) VALUES ($1,$2,$3,$4,$5)`, tokenID, userID, token, created, expires)
	return err
}

// RotateRefreshToken replaces a refresh token for its owner.
func (r *AuthRepository) RotateRefreshToken(ctx context.Context, oldToken string, userID string, newToken string, expires time.Time) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE auth_refresh_tokens SET refresh_token=$1,created_at=now(),expires_at=$2 WHERE refresh_token=$3 AND user_id=$4`, newToken, expires, oldToken, userID)
	return err
}

// DeleteRefreshToken revokes a refresh token.
func (r *AuthRepository) DeleteRefreshToken(ctx context.Context, token string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM auth_refresh_tokens WHERE refresh_token=$1`, token)
	return err
}

var _ SQLExecutor = (*sqlx.Tx)(nil)
