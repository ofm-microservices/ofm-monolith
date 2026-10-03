package persistence

import (
	"context"
	"time"
)

// FileRepository owns file metadata writes shared by HTTP and projections.
type FileRepository struct{ exec SQLExecutor }

// NewFileRepository constructs a file repository over the shared executor.
func NewFileRepository(exec SQLExecutor) *FileRepository {
	if exec == nil {
		return nil
	}
	return &FileRepository{exec: exec}
}

// Create records metadata for an upload before the object is written.
func (r *FileRepository) Create(ctx context.Context, fileID, ownerID, filename, extension, contentType, bucket, storagePath string, size int64, now time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO files (file_id,owner_id,filename,extension,content_type,bucket,storage_path,size_bytes,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, fileID, ownerID, filename, extension, contentType, bucket, storagePath, size, now, now)
	return err
}

// UpsertProjection stores a complete canonical file event during Kafka
// projection while reusing the same metadata boundary as HTTP writes.
func (r *FileRepository) UpsertProjection(ctx context.Context, fileID, ownerID, filename, extension, contentType, bucket, storagePath string, size int64) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO files (file_id,owner_id,filename,extension,content_type,bucket,storage_path,size_bytes,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,now(),now()) ON CONFLICT (file_id) DO UPDATE SET owner_id=EXCLUDED.owner_id,filename=EXCLUDED.filename,extension=EXCLUDED.extension,content_type=EXCLUDED.content_type,bucket=EXCLUDED.bucket,storage_path=EXCLUDED.storage_path,size_bytes=EXCLUDED.size_bytes,updated_at=now()`, fileID, ownerID, filename, extension, contentType, bucket, storagePath, size)
	return err
}

// DeleteProjection removes file metadata for a deactivated file event.
func (r *FileRepository) DeleteProjection(ctx context.Context, fileID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM files WHERE file_id=$1`, fileID)
	return err
}
