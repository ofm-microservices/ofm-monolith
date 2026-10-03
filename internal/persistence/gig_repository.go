package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/jmoiron/sqlx"
)

// SQLExecutor is the minimal write contract implemented by Store and
// sqlx transactions, allowing HTTP and Kafka paths to share gig persistence.
type SQLExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// GigRepository owns PostgreSQL writes for the legacy-compatible gig tables.
type GigRepository struct{ exec SQLExecutor }

// GigProjectionRecord contains the canonical gig fields projected into the
// monolith's legacy-compatible services table.
type GigProjectionRecord struct {
	GigID, SellerUserID, SellerUsername, Slug, Status, Title, ShortInfo, Description, Currency, PictureFileID, PublishedAt string
	CategoryID                                                                                                             int
	BasicInfoComplete, PackagesComplete, RequirementsComplete, MediaComplete                                               bool
	CategoryIDSet, BasicInfoCompleteSet, PackagesCompleteSet, RequirementsCompleteSet, MediaCompleteSet                    bool
	// CreateOnly makes the projection insert-only. A late/replayed create event
	// must not overwrite a row that was already advanced by update events.
	CreateOnly bool
}

// UpsertProjection stores a complete canonical gig event through the shared
// gig repository used by HTTP writes.
func (r *GigRepository) UpsertProjection(ctx context.Context, rec GigProjectionRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,seller_username,slug,status,title,short_info,description,category_id,currency,picture_file_id,published_at,basic_info_completed,packages_completed,requirements_completed,media_completed,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,CASE WHEN $11 = '' THEN NULL ELSE $11::BIGINT END,CASE WHEN $12 = '' THEN NULL ELSE $12::timestamptz END,$13,$14,$15,$16,now(),now()) ON CONFLICT (gig_id) DO UPDATE SET seller_user_id=COALESCE(NULLIF(EXCLUDED.seller_user_id,''),services.seller_user_id),seller_username=COALESCE(NULLIF(EXCLUDED.seller_username,''),services.seller_username),slug=COALESCE(NULLIF(EXCLUDED.slug,''),services.slug),status=CASE WHEN services.status='published' OR EXCLUDED.status='published' THEN 'published' ELSE COALESCE(NULLIF(EXCLUDED.status,''),services.status) END,title=COALESCE(NULLIF(EXCLUDED.title,''),services.title),short_info=COALESCE(NULLIF(EXCLUDED.short_info,''),services.short_info),description=COALESCE(NULLIF(EXCLUDED.description,''),services.description),category_id=CASE WHEN $17::boolean THEN EXCLUDED.category_id ELSE services.category_id END,currency=COALESCE(NULLIF(EXCLUDED.currency,''),services.currency),picture_file_id=COALESCE(EXCLUDED.picture_file_id,services.picture_file_id),published_at=COALESCE(EXCLUDED.published_at,services.published_at),basic_info_completed=CASE WHEN $18::boolean THEN (services.basic_info_completed OR EXCLUDED.basic_info_completed) ELSE services.basic_info_completed END,packages_completed=CASE WHEN $19::boolean THEN (services.packages_completed OR EXCLUDED.packages_completed) ELSE services.packages_completed END,requirements_completed=CASE WHEN $20::boolean THEN (services.requirements_completed OR EXCLUDED.requirements_completed) ELSE services.requirements_completed END,media_completed=CASE WHEN $21::boolean THEN (services.media_completed OR EXCLUDED.media_completed) ELSE services.media_completed END,updated_at=now()`, rec.GigID, rec.SellerUserID, rec.SellerUsername, rec.Slug, rec.Status, rec.Title, rec.ShortInfo, rec.Description, rec.CategoryID, rec.Currency, rec.PictureFileID, rec.PublishedAt, rec.BasicInfoComplete, rec.PackagesComplete, rec.MediaComplete, rec.CategoryIDSet, rec.BasicInfoCompleteSet, rec.PackagesCompleteSet, rec.RequirementsCompleteSet, rec.MediaCompleteSet)
	return err
}

// UpsertNumericProjection persists a Kafka gig projection whose entity IDs
// have already been resolved to the monolith's numeric schema.
func (r *GigRepository) UpsertNumericProjection(ctx context.Context, rec GigProjectionRecord) error {
	_, err := r.exec.ExecContext(ctx, `
INSERT INTO services (
  gig_id, seller_user_id, seller_username, slug, status, title, short_info,
  description, category_id, currency, picture_file_id, published_at,
  basic_info_completed, packages_completed, requirements_completed,
  media_completed, created_at, updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, CASE WHEN $17::boolean AND EXISTS (SELECT 1 FROM categories WHERE category_id=$9) THEN $9 ELSE NULL END, $10,
  CASE WHEN $11::TEXT = '' THEN NULL ELSE $11::TEXT::BIGINT END,
  CASE WHEN $12::TEXT = '' THEN NULL ELSE $12::TEXT::TIMESTAMPTZ END,
  $13, $14, $15, $16, now(), now()
)
ON CONFLICT (gig_id) DO UPDATE SET
  seller_user_id = COALESCE(EXCLUDED.seller_user_id, services.seller_user_id),
  seller_username = COALESCE(NULLIF(EXCLUDED.seller_username, ''), services.seller_username),
  slug = COALESCE(NULLIF(EXCLUDED.slug, ''), services.slug),
  status = CASE WHEN services.status = 'published' OR EXCLUDED.status = 'published' THEN 'published' ELSE COALESCE(NULLIF(EXCLUDED.status, ''), services.status) END,
  title = COALESCE(NULLIF(EXCLUDED.title, ''), services.title),
  short_info = COALESCE(NULLIF(EXCLUDED.short_info, ''), services.short_info),
  description = COALESCE(NULLIF(EXCLUDED.description, ''), services.description),
  category_id = CASE WHEN $17::boolean AND EXCLUDED.category_id IS NOT NULL THEN EXCLUDED.category_id ELSE services.category_id END,
  currency = COALESCE(NULLIF(EXCLUDED.currency, ''), services.currency),
  picture_file_id = COALESCE(EXCLUDED.picture_file_id, services.picture_file_id),
  published_at = COALESCE(EXCLUDED.published_at, services.published_at),
  basic_info_completed = CASE WHEN $18::boolean THEN (services.basic_info_completed OR EXCLUDED.basic_info_completed) ELSE services.basic_info_completed END,
  packages_completed = CASE WHEN $19::boolean THEN (services.packages_completed OR EXCLUDED.packages_completed) ELSE services.packages_completed END,
  requirements_completed = CASE WHEN $20::boolean THEN (services.requirements_completed OR EXCLUDED.requirements_completed) ELSE services.requirements_completed END,
  media_completed = CASE WHEN $21::boolean THEN (services.media_completed OR EXCLUDED.media_completed) ELSE services.media_completed END,
  updated_at = now()
WHERE NOT $22::boolean
`, rec.GigID, rec.SellerUserID, rec.SellerUsername, rec.Slug, rec.Status,
		rec.Title, rec.ShortInfo, rec.Description, rec.CategoryID, rec.Currency,
		rec.PictureFileID, rec.PublishedAt, rec.BasicInfoComplete,
		rec.PackagesComplete, rec.RequirementsComplete, rec.MediaComplete,
		rec.CategoryIDSet, rec.BasicInfoCompleteSet, rec.PackagesCompleteSet,
		rec.RequirementsCompleteSet, rec.MediaCompleteSet, rec.CreateOnly)
	return err
}

// GigPackage is the storage-neutral input for replacing gig packages.
type GigPackage struct {
	ID, Tier, Description               string
	DeliveryDays, PriceCents, SortOrder int
}

// GigQuestion is the storage-neutral input for replacing gig questions.
type GigQuestion struct {
	ID, Content string
	SortOrder   int
}

// GigMedia is the storage-neutral input for replacing gig media.
type GigMedia struct {
	ID, FileID, URL string
	SortOrder       int
}

// NewGigRepository constructs a gig repository over a store or transaction.
func NewGigRepository(exec SQLExecutor) *GigRepository {
	if exec == nil {
		return nil
	}
	return &GigRepository{exec: exec}
}

// CreateDraft creates an unpublished gig owned by sellerID.
func (r *GigRepository) CreateDraft(ctx context.Context, gigID, sellerID, slug string, now time.Time) error {
	_, err := r.exec.ExecContext(ctx, `
		INSERT INTO services (gig_id,seller_user_id,slug,status,created_at,updated_at)
		VALUES ($1,$2,$3,'draft',$4,$4)
	`, gigID, sellerID, slug, now)
	return err
}

// UpdateBasicInfo updates the owner-controlled public gig metadata.
func (r *GigRepository) UpdateBasicInfo(ctx context.Context, gigID, sellerID, title, shortInfo, description string, categoryID int64, currency string) error {
	_, err := r.exec.ExecContext(ctx, `
		UPDATE services
		SET title=$1, short_info=$2, description=$3, category_id=$4, currency=$5,
		    basic_info_completed=true, updated_at=now()
		WHERE gig_id=$6 AND seller_user_id=$7
	`, title, shortInfo, description, categoryID, currency, gigID, sellerID)
	return err
}

// EnsureFallbackGig creates the minimum owner row required for a recovery
// mutation when canonical projection has not reached the monolith yet.
func (r *GigRepository) EnsureFallbackGig(ctx context.Context, gigID, sellerID string) error {
	_, err := r.exec.ExecContext(ctx, `
		INSERT INTO services (gig_id,seller_user_id,slug,status,created_at,updated_at)
		VALUES ($1::BIGINT,$2::BIGINT,'recovery-' || $1::TEXT,'draft',now(),now())
		ON CONFLICT (gig_id) DO NOTHING
	`, gigID, sellerID)
	return err
}

// EnsureFallbackGigTx creates the recovery owner row using the caller's
// transaction so prerequisite and mutation share one atomic write.
func (r *GigRepository) EnsureFallbackGigTx(ctx context.Context, tx *sqlx.Tx, gigID, sellerID string) error {
	if tx == nil {
		return fmt.Errorf("fallback gig transaction is unavailable")
	}
	return NewGigRepository(tx).EnsureFallbackGig(ctx, gigID, sellerID)
}

// UpsertFallbackBasicInfo materializes the minimum legacy gig row needed by a
// gateway fallback update when canonical projection has not arrived yet. The
// later microservice replay remains the source of the complete gig state.
func (r *GigRepository) UpsertFallbackBasicInfo(ctx context.Context, gigID, sellerID, title, shortInfo, description string, categoryID int64, currency string) error {
	_, err := r.exec.ExecContext(ctx, `
		INSERT INTO services (gig_id,seller_user_id,seller_username,slug,status,title,short_info,description,category_id,currency,basic_info_completed,packages_completed,requirements_completed,media_completed,created_at,updated_at)
		VALUES ($1::BIGINT,$2::BIGINT,'','recovery-' || $1::TEXT,'draft',$3,$4,$5,CASE WHEN EXISTS (SELECT 1 FROM categories WHERE category_id=$6::BIGINT) THEN $6::BIGINT ELSE NULL END,$7,true,false,false,false,now(),now())
		ON CONFLICT (gig_id) DO UPDATE SET seller_user_id=EXCLUDED.seller_user_id,title=EXCLUDED.title,short_info=EXCLUDED.short_info,description=EXCLUDED.description,category_id=EXCLUDED.category_id,currency=EXCLUDED.currency,basic_info_completed=true,updated_at=now()
	`, gigID, sellerID, title, shortInfo, description, categoryID, currency)
	return err
}

// Publish changes a seller-owned gig to the published state.
func (r *GigRepository) Publish(ctx context.Context, gigID, sellerID, slug string) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE services SET status='published', slug=$1, published_at=COALESCE(published_at, now()), updated_at=now() WHERE gig_id=$2 AND seller_user_id=$3`, slug, gigID, sellerID)
	return err
}

// UpsertPackage projects one canonical gig package into the monolith schema.
func (r *GigRepository) UpsertPackage(ctx context.Context, packageID, gigID, tier, description string, deliveryDays, priceCents, sortOrder int) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO packages (package_id,gig_id,tier,description,delivery_days,price_cents,sort_order,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,now(),now()) ON CONFLICT (package_id) DO UPDATE SET tier=EXCLUDED.tier,description=EXCLUDED.description,delivery_days=EXCLUDED.delivery_days,price_cents=EXCLUDED.price_cents,sort_order=EXCLUDED.sort_order,updated_at=now()`, packageID, gigID, tier, description, deliveryDays, priceCents, sortOrder)
	return err
}

// UpsertQuestion projects one canonical gig question.
func (r *GigRepository) UpsertQuestion(ctx context.Context, questionID, gigID, content string, sortOrder int) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO service_questions (question_id,gig_id,content,sort_order,created_at,updated_at) VALUES ($1,$2,$3,$4,now(),now()) ON CONFLICT (question_id) DO UPDATE SET content=EXCLUDED.content,sort_order=EXCLUDED.sort_order,updated_at=now()`, questionID, gigID, content, sortOrder)
	return err
}

// UpsertMedia projects one canonical gig media item.
func (r *GigRepository) UpsertMedia(ctx context.Context, mediaID, gigID, fileID, url string, sortOrder int) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO services_files (media_id,gig_id,file_id,url,sort_order,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,now(),now()) ON CONFLICT (media_id) DO UPDATE SET file_id=EXCLUDED.file_id,url=EXCLUDED.url,sort_order=EXCLUDED.sort_order,updated_at=now()`, mediaID, gigID, fileID, url, sortOrder)
	return err
}

// DeleteGig removes a deactivated gig projection and its owned legacy children.
func (r *GigRepository) DeleteGig(ctx context.Context, gigID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM services WHERE gig_id=$1`, gigID)
	return err
}

// DeletePackage removes a deactivated package projection.
func (r *GigRepository) DeletePackage(ctx context.Context, packageID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM packages WHERE package_id=$1`, packageID)
	return err
}

// DeleteQuestion removes a deactivated question projection.
func (r *GigRepository) DeleteQuestion(ctx context.Context, questionID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM service_questions WHERE question_id=$1`, questionID)
	return err
}

// DeleteMedia removes a deactivated media projection.
func (r *GigRepository) DeleteMedia(ctx context.Context, mediaID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM services_files WHERE media_id=$1`, mediaID)
	return err
}

// ReplacePackages atomically replaces packages and marks the gig complete.
func (r *GigRepository) ReplacePackages(ctx context.Context, tx *sqlx.Tx, gigID, sellerID string, packages []GigPackage) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM packages WHERE gig_id=$1`, gigID); err != nil {
		return err
	}
	for _, item := range packages {
		id := item.ID
		if id == "" {
			numericID, _, err := AllocateMappedNumericID(ctx, tx, "package")
			if err != nil {
				return err
			}
			id = strconv.FormatInt(numericID, 10)
		}
		if err := NewGigRepository(tx).UpsertPackage(ctx, id, gigID, item.Tier, item.Description, item.DeliveryDays, item.PriceCents, item.SortOrder); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE services SET packages_completed=true, updated_at=now() WHERE gig_id=$1 AND seller_user_id=$2`, gigID, sellerID)
	return err
}

// ReplaceQuestions atomically replaces questions and marks the gig complete.
func (r *GigRepository) ReplaceQuestions(ctx context.Context, tx *sqlx.Tx, gigID, sellerID string, questions []GigQuestion) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM service_questions WHERE gig_id=$1`, gigID); err != nil {
		return err
	}
	for _, item := range questions {
		id := item.ID
		if id == "" {
			numericID, _, err := AllocateMappedNumericID(ctx, tx, "question")
			if err != nil {
				return err
			}
			id = strconv.FormatInt(numericID, 10)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO service_questions (question_id,gig_id,content,sort_order,created_at,updated_at) VALUES ($1,$2,$3,$4,now(),now())`, id, gigID, item.Content, item.SortOrder); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE services SET requirements_completed=true, updated_at=now() WHERE gig_id=$1 AND seller_user_id=$2`, gigID, sellerID)
	return err
}

// ReplaceMedia atomically replaces media and marks the gig complete.
func (r *GigRepository) ReplaceMedia(ctx context.Context, tx *sqlx.Tx, gigID, sellerID string, media []GigMedia) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM services_files WHERE gig_id=$1`, gigID); err != nil {
		return err
	}
	for _, item := range media {
		id := item.ID
		if id == "" {
			numericID, _, err := AllocateMappedNumericID(ctx, tx, "media")
			if err != nil {
				return err
			}
			id = strconv.FormatInt(numericID, 10)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO services_files (media_id,gig_id,file_id,url,sort_order,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,now(),now())`, id, gigID, item.FileID, item.URL, item.SortOrder); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE services SET media_completed=true, updated_at=now() WHERE gig_id=$1 AND seller_user_id=$2`, gigID, sellerID)
	return err
}
