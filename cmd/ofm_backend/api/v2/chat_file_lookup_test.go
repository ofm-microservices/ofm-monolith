package v2

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"ofm_backend/internal/persistence"
)

func TestLoadChatAttachmentResolvesExternalUUIDBeforeNumericFileLookup(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(`SELECT legacy_id FROM migration_id_mapping WHERE entity_type=\$1 AND uuid_id=\$2::uuid`).
		WithArgs("file", "01a23db2-6a02-71d6-a4ea-d6c7eabc2abf").
		WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(int64(60321198)))
	mock.ExpectQuery(`SELECT file_id, owner_id, filename, extension, content_type, bucket, storage_path, size_bytes, created_at, updated_at\s+FROM files\s+WHERE file_id=\$1`).
		WithArgs("60321198").
		WillReturnRows(sqlmock.NewRows([]string{"file_id", "owner_id", "filename", "extension", "content_type", "bucket", "storage_path", "size_bytes", "created_at", "updated_at"}).
			AddRow("60321198", "60299471", "attachment.txt", ".txt", "text/plain", "chat", "chat/attachment.txt", int64(7), time.Now(), time.Now()))

	store := persistence.New(sqlx.NewDb(db, "sqlmock"))
	h := NewHandlerWithStore(store, nil, nil, nil)
	file, err := h.loadFile(context.Background(), "01a23db2-6a02-71d6-a4ea-d6c7eabc2abf")
	if err != nil {
		t.Fatalf("load mapped chat attachment: %v", err)
	}
	if file.FileID != "60321198" {
		t.Fatalf("loaded file ID = %q, want numeric ID 60321198", file.FileID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDeletedChatMessageDoesNotRequireAttachmentProjection(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := persistence.New(sqlx.NewDb(db, "sqlmock"))
	h := NewHandlerWithStore(store, nil, nil, nil)
	message, err := h.toMessageView(context.Background(), &chatMessageRow{
		OrderID: "61263000", MessageID: "61266071", Deleted: true,
		AttachmentsJSON: `[{"FileID":"01a23ddd-5986-7018-8a93-a828e075acd6","Filename":"k6-attachment.txt"}]`,
	})
	if err != nil {
		t.Fatalf("build deleted message view while attachment projection is missing: %v", err)
	}
	if len(message.Attachments) != 0 {
		t.Fatalf("deleted message exposes %d attachments, want none", len(message.Attachments))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStoredChatAttachmentUnmarshalsLegacyAndCanonicalFields(t *testing.T) {
	for _, input := range []string{
		`{"FileID":"01a23ddd-5986-7018-8a93-a828e075acd6","Filename":"legacy.txt","ContentType":"text/plain","SizeBytes":7}`,
		`{"file_id":"01a23ddd-5986-7018-8a93-a828e075acd6","filename":"legacy.txt","content_type":"text/plain","size_bytes":7}`,
	} {
		var attachment storedChatAttachment
		if err := json.Unmarshal([]byte(input), &attachment); err != nil {
			t.Fatalf("unmarshal attachment %s: %v", input, err)
		}
		if attachment.FileID != "01a23ddd-5986-7018-8a93-a828e075acd6" || attachment.Filename != "legacy.txt" || attachment.ContentType != "text/plain" || attachment.SizeBytes != 7 {
			t.Fatalf("unmarshaled attachment = %+v", attachment)
		}
	}
}

func TestChatMessageViewUsesStoredAttachmentWhenFileProjectionIsMissing(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery(`SELECT legacy_id FROM migration_id_mapping WHERE entity_type=\$1 AND uuid_id=\$2::uuid`).
		WithArgs("file", "01a23ddd-5986-7018-8a93-a828e075acd6").
		WillReturnError(sql.ErrNoRows)

	h := NewHandlerWithStore(persistence.New(sqlx.NewDb(db, "sqlmock")), nil, nil, nil)
	message, err := h.toMessageView(context.Background(), &chatMessageRow{
		OrderID: "61263000", MessageID: "61266071", SenderUserID: "61252828",
		AttachmentsJSON: `[{"FileID":"01a23ddd-5986-7018-8a93-a828e075acd6","Filename":"k6-attachment.txt","ContentType":"text/plain","SizeBytes":7}]`,
	})
	if err != nil {
		t.Fatalf("build message view without file projection: %v", err)
	}
	if len(message.Attachments) != 1 {
		t.Fatalf("message attachments = %d, want 1", len(message.Attachments))
	}
	got := message.Attachments[0]
	if got.FileID != "01a23ddd-5986-7018-8a93-a828e075acd6" || got.Filename != "k6-attachment.txt" || got.ContentType != "text/plain" || got.SizeBytes != 7 || got.URL != "" {
		t.Fatalf("attachment view = %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
