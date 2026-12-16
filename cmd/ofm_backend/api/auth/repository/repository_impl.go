package repository

import (
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"ofm_backend/cmd/ofm_backend/api/auth/body"
	"ofm_backend/cmd/ofm_backend/api/auth/model"
	"ofm_backend/cmd/ofm_backend/api/auth/queries"
	"ofm_backend/cmd/ofm_backend/utils"
)

type authRepository struct {
	posgresqlDb *sqlx.DB
}

func (ar *authRepository) AllocateIdentity(entityType string) (int64, error) {
	var id int64
	err := ar.posgresqlDb.Get(&id, `INSERT INTO migration_id_mapping (entity_type, uuid_id) VALUES ($1,$2) RETURNING legacy_id`, entityType, uuid.New())
	return id, err
}

func NewAuthRepository(posgresqlDb *sqlx.DB) AuthRepository {
	return &authRepository{
		posgresqlDb: posgresqlDb,
	}
}

func (ar *authRepository) AddUser(user *body.SignUpBody) error {
	_, err := ar.posgresqlDb.NamedExec(queries.AddUserQuery, user)
	return err
}

func (ar *authRepository) GetUserTempData(uuid string) (*body.SignUpBody, error) {
	var data body.SignUpBody
	err := ar.posgresqlDb.Get(&data, `
		SELECT email, first_name, surname, username, password_hash AS password,
		       private_key, private_key_iv, private_key_salt, public_key
		FROM signup_sessions WHERE session_id = $1 AND expires_at > now() AND status = 'pending'
	`, uuid)
	if err == sql.ErrNoRows {
		return nil, utils.ErrTempTokenExpired
	}
	if err != nil {
		return nil, err
	}
	return &data, nil
}

func (ar *authRepository) ClearTempData(uuid string) error {
	_, err := ar.posgresqlDb.Exec(`DELETE FROM signup_sessions WHERE session_id = $1`, uuid)
	return err
}

func (ar *authRepository) GetEmailByUsernameIfExists(username string) (string, bool, error) {
	var email string
	err := ar.posgresqlDb.Get(&email, queries.GetEmailByUsernameIfExistsQuery, username)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", false, utils.ErrUsernameDoesNotExist
		}
		return "", false, err
	}

	return email, true, nil
}

func (ar *authRepository) CheckIfUsernameIsAvailable(username string) (bool, error) {
	var available bool
	err := ar.posgresqlDb.Get(&available, queries.CheckIfUsernameIsAvailableQuery, username)
	if err != nil {
		return false, err
	}

	return !available, nil
}

func (ar *authRepository) CheckIfEmailIsAvailable(email string) (bool, error) {
	var available bool
	err := ar.posgresqlDb.Get(&available, queries.CheckIfEmailIsAvailableQuery, email)
	if err != nil {
		return false, err
	}

	return !available, nil
}

func (ar *authRepository) AddTempUserData(user *body.SignUpBody, userUUID string) error {
	_, err := ar.posgresqlDb.Exec(`
		INSERT INTO signup_sessions
		(session_id, email, username, first_name, surname, password_hash, private_key,
		 private_key_iv, private_key_salt, public_key, status, created_at, updated_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',now(),now(),now()+interval '15 minutes')
	`, userUUID, user.Email, user.Username, user.FirstName, user.Surname, user.Password,
		user.PrivateKey, user.PrivateKeyIV, user.PrivateKeySalt, user.PublicKey)
	return err
}

func (ar *authRepository) GetUserPassword(usernameOrEmail string) (*model.UsernamePassword, error) {
	var usernamePassword model.UsernamePassword

	var err error
	err = ar.posgresqlDb.Get(&usernamePassword, queries.GetUserPasswordQuery, usernameOrEmail)
	if err != nil {
		return nil, err
	}

	return &usernamePassword, nil
}

func (ar *authRepository) ChangeUserPasswordPrivateKeyByEmail(
	encryptedPassword string, encryptedPrivateKey string, email string,
) error {
	_, err := ar.posgresqlDb.Exec(
		queries.ChangeUserPasswordPrivateKeyByEmailQuery, encryptedPassword, encryptedPrivateKey, email,
	)

	return err
}

func (ar *authRepository) GetUsernameByEmailIfExists(email string) (string, bool, error) {
	var username string

	err := ar.posgresqlDb.Get(&username, queries.GetUsernameByEmailIfExistsQuery, email)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		return "", false, err
	}
	return username, true, nil
}

func (ar *authRepository) AddUserWithGoogleAuth(
	googleUserInfo *model.GoogleUserInfo, avatarID int, signUpBody *body.GoogleSignUpBody,
) (int64, error) {
	var userId int64
	params := map[string]any{
		"email":            googleUserInfo.Email,
		"username":         googleUserInfo.Email,
		"password":         "",
		"first_name":       googleUserInfo.GivenName,
		"surname":          googleUserInfo.FamilyName,
		"avatar_id":        avatarID,
		"private_key":      signUpBody.PrivateKey,
		"public_key":       signUpBody.PublicKey,
		"private_key_iv":   signUpBody.PrivateKeyIV,
		"private_key_salt": signUpBody.PrivateKeySalt,
		"master_key":       signUpBody.MasterKey,
	}

	rows, err := ar.posgresqlDb.NamedQuery(queries.AddUserWithGoogleAuthQuery, params)
	if err != nil {
		return userId, err
	}

	if rows.Next() {
		if err := rows.Scan(&userId); err != nil {
			return userId, err
		}
	}

	return userId, err
}

func (ar *authRepository) AddJWTToBlacklist(token string) error {
	_, err := ar.posgresqlDb.Exec(queries.AddJWTToBlackListQuery, token)
	return err
}

func (ar *authRepository) AddMultipleJWTToBlacklist(tokens []model.Token) error {
	_, err := ar.posgresqlDb.NamedExec(queries.AddMultipleJWTToBlackListQuery, tokens)
	return err
}

func (ar *authRepository) GetUserPasswordPrivateKeyByEmail(email string) (string, string, error) {
	var password string
	var privateKey string

	row := ar.posgresqlDb.QueryRowx(queries.GetUserPasswordPrivateKeyByEmailQuery, email)
	if err := row.Scan(&password, &privateKey); err != nil {
		return "", "", err
	}

	return password, privateKey, nil
}

func (ar *authRepository) GetUserSignInData(usernameOrEmail string) (*model.SignInData, error) {
	var signInData model.SignInData

	var userDataJson []byte
	var chatPartnersJson []byte
	if err := ar.posgresqlDb.QueryRowx(queries.GetUserSignInDataQuery, usernameOrEmail).
		Scan(&userDataJson, &chatPartnersJson); err != nil {
		return nil, err
	}

	if err := json.Unmarshal(userDataJson, &signInData.UserData); err != nil {
		return nil, err
	}

	if err := json.Unmarshal(chatPartnersJson, &signInData.ChatPartners); err != nil {
		return nil, err
	}

	return &signInData, nil
}

func (ar *authRepository) GetUserSessionDataFromPostgres(userId int64) (*model.UserSessionData, error) {
	var userSessionData model.UserSessionData
	var jsonData []byte
	if err := ar.posgresqlDb.QueryRowx(queries.GetUserSessionDataQuery, userId).
		Scan(&jsonData, &userSessionData.MasterKey); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(jsonData, &userSessionData.ChatPartners); err != nil {
		return nil, err
	}

	return &userSessionData, nil
}

func (ar *authRepository) CreateTransaction() (*sqlx.Tx, error) {
	return ar.posgresqlDb.Beginx()
}

func (ar *authRepository) CommitTransaction(tx *sqlx.Tx) error {
	return tx.Commit()
}

func (ar *authRepository) RollbackTransaction(tx *sqlx.Tx) error {
	return tx.Rollback()
}
