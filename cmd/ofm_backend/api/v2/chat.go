package v2

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/gofiber/fiber/v2"
	"github.com/jmoiron/sqlx"
	"ofm_backend/cmd/ofm_backend/api/chat/model"
	"ofm_backend/cmd/ofm_backend/enum"
	"ofm_backend/internal/persistence"
)

const (
	chatStatusOpen   = "open"
	chatStatusClosed = "closed"

	chatMessageTypeText  = "text"
	chatMessageTypeFile  = "file"
	chatMessageTypeMixed = "mixed"

	chatCloseReasonOrderCompleted        = "order_completed"
	chatCloseReasonDisputeResolved       = "dispute_resolved"
	chatCloseReasonOrderFailed           = "order_failed"
	chatAttachmentPrefix                 = "chat-attachments"
	defaultChatAttachmentLimit     int32 = 50
)

type chatRow struct {
	OrderID       string    `db:"order_id"`
	BuyerID       string    `db:"buyer_id"`
	SellerID      string    `db:"seller_id"`
	Status        string    `db:"status"`
	CloseReason   string    `db:"close_reason"`
	LastMessageAt time.Time `db:"last_message_at"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

type chatMessageRow struct {
	OrderID         string    `db:"order_id"`
	MessageID       string    `db:"message_id"`
	SenderUserID    string    `db:"sender_user_id"`
	MessageType     string    `db:"message_type"`
	Ciphertext      string    `db:"ciphertext"`
	HasText         bool      `db:"has_text"`
	Deleted         bool      `db:"deleted"`
	Edited          bool      `db:"edited"`
	AttachmentsJSON string    `db:"attachments_json"`
	CreatedAt       time.Time `db:"created_at"`
	UpdatedAt       time.Time `db:"updated_at"`
}

type fileRow struct {
	FileID      string    `db:"file_id"`
	OwnerID     string    `db:"owner_id"`
	Filename    string    `db:"filename"`
	Extension   string    `db:"extension"`
	ContentType string    `db:"content_type"`
	Bucket      string    `db:"bucket"`
	StoragePath string    `db:"storage_path"`
	SizeBytes   int64     `db:"size_bytes"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

type storedChatAttachment struct {
	FileID      string `json:"file_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	SortOrder   int32  `json:"sort_order"`
}

// UnmarshalJSON accepts both the snake-case contract and the field-name JSON
// written by older monolith and service versions.
func (attachment *storedChatAttachment) UnmarshalJSON(data []byte) error {
	var fields struct {
		FileID            string `json:"file_id"`
		LegacyFileID      string `json:"FileID"`
		Filename          string `json:"filename"`
		LegacyFilename    string `json:"Filename"`
		ContentType       string `json:"content_type"`
		LegacyContentType string `json:"ContentType"`
		SizeBytes         int64  `json:"size_bytes"`
		LegacySizeBytes   int64  `json:"SizeBytes"`
		SortOrder         int32  `json:"sort_order"`
		LegacySortOrder   int32  `json:"SortOrder"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	attachment.FileID = fields.FileID
	if attachment.FileID == "" {
		attachment.FileID = fields.LegacyFileID
	}
	attachment.Filename = fields.Filename
	if attachment.Filename == "" {
		attachment.Filename = fields.LegacyFilename
	}
	attachment.ContentType = fields.ContentType
	if attachment.ContentType == "" {
		attachment.ContentType = fields.LegacyContentType
	}
	attachment.SizeBytes = fields.SizeBytes
	if attachment.SizeBytes == 0 {
		attachment.SizeBytes = fields.LegacySizeBytes
	}
	attachment.SortOrder = fields.SortOrder
	if attachment.SortOrder == 0 {
		attachment.SortOrder = fields.LegacySortOrder
	}
	return nil
}

type chatEvent struct {
	Event   string      `json:"event"`
	Message ChatMessage `json:"message"`
}

func (h *Handler) GetOrderChat(ctx *fiber.Ctx) error {
	orderID := strings.TrimSpace(ctx.Params("order_id"))
	req := ChatMessageRequest{
		OrderID: orderID,
		Cursor:  strings.TrimSpace(ctx.Query("cursor", "")),
		Limit:   defaultChatAttachmentLimit,
	}
	if raw := strings.TrimSpace(ctx.Query("limit", "")); raw != "" {
		parsed, err := strconvParseInt32(raw)
		if err != nil || parsed < 0 {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid chat limit"})
		}
		req.Limit = parsed
	}
	userID, username, err := h.requireChatPrincipal(ctx)
	if err != nil {
		if errors.Is(err, errChatPrincipalResponseWritten) {
			return nil
		}
		return err
	}
	req.UserID = userID

	result, err := h.getOrderChat(ctx.UserContext(), req)
	if err != nil {
		return h.mapChatError(ctx, err)
	}
	_ = username
	return ctx.Status(fiber.StatusOK).JSON(result)
}

func (h *Handler) CreateChatMessage(ctx *fiber.Ctx) error {
	req, err := parseCreateChatMessageRequest(ctx)
	if err != nil {
		return err
	}
	req.UserID, _, err = h.requireChatPrincipal(ctx)
	if err != nil {
		if errors.Is(err, errChatPrincipalResponseWritten) {
			return nil
		}
		return err
	}
	result, err := h.createChatMessage(ctx.UserContext(), req)
	if err != nil {
		return h.mapChatError(ctx, err)
	}
	return ctx.Status(fiber.StatusCreated).JSON(result)
}

func (h *Handler) EditChatMessage(ctx *fiber.Ctx) error {
	req, err := parseEditChatMessageRequest(ctx)
	if err != nil {
		return err
	}
	req.UserID, _, err = h.requireChatPrincipal(ctx)
	if err != nil {
		if errors.Is(err, errChatPrincipalResponseWritten) {
			return nil
		}
		return err
	}
	result, err := h.editChatMessage(ctx.UserContext(), req)
	if err != nil {
		return h.mapChatError(ctx, err)
	}
	return ctx.Status(fiber.StatusOK).JSON(result)
}

func (h *Handler) DeleteChatMessage(ctx *fiber.Ctx) error {
	req, err := parseDeleteChatMessageRequest(ctx)
	if err != nil {
		return err
	}
	req.UserID, _, err = h.requireChatPrincipal(ctx)
	if err != nil {
		if errors.Is(err, errChatPrincipalResponseWritten) {
			return nil
		}
		return err
	}
	result, err := h.deleteChatMessage(ctx.UserContext(), req)
	if err != nil {
		return h.mapChatError(ctx, err)
	}
	return ctx.Status(fiber.StatusOK).JSON(result)
}

func (h *Handler) CreateChatAttachmentUploadURL(ctx *fiber.Ctx) error {
	req, err := parseCreateChatAttachmentUploadURLRequest(ctx)
	if err != nil {
		return err
	}
	req.UserID, _, err = h.requireChatPrincipal(ctx)
	if err != nil {
		if errors.Is(err, errChatPrincipalResponseWritten) {
			return nil
		}
		return err
	}
	// A gateway fallback request carries X-Command-ID before the Kafka replay;
	// both phases must avoid external storage side effects. The durable file
	// reservation is the monolith write, while the service owns the real upload.
	req.Recovery = shouldUseInternalMigrationUploadURL(
		ctx.Get("X-Recovery-Loop-Guard"),
		os.Getenv("MIGRATION_FALLBACK_SKIP_EXTERNAL_SIDE_EFFECTS"),
	)
	result, err := h.createAttachmentUploadURL(ctx.UserContext(), req)
	if err != nil {
		return h.mapChatError(ctx, err)
	}
	return ctx.Status(fiber.StatusCreated).JSON(result)
}

func (h *Handler) CompleteChatAttachmentUpload(ctx *fiber.Ctx) error {
	req, err := parseCompleteChatAttachmentUploadRequest(ctx)
	if err != nil {
		return err
	}
	req.UserID, _, err = h.requireChatPrincipal(ctx)
	if err != nil {
		if errors.Is(err, errChatPrincipalResponseWritten) {
			return nil
		}
		return err
	}
	result, err := h.completeAttachmentUpload(ctx.UserContext(), req)
	if err != nil {
		return h.mapChatError(ctx, err)
	}
	return ctx.Status(fiber.StatusOK).JSON(result)
}

func (h *Handler) requireChatPrincipal(ctx *fiber.Ctx) (string, string, error) {
	username, err := url.PathUnescape(strings.TrimSpace(ctx.Params("username")))
	if err != nil {
		_ = ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid username"})
		return "", "", errChatPrincipalResponseWritten
	}
	username = strings.TrimSpace(username)
	if username == "" {
		_ = ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid username"})
		return "", "", errChatPrincipalResponseWritten
	}
	userID, currentUsername, _, err := h.currentUser(ctx)
	if err != nil {
		_ = ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		return "", "", errChatPrincipalResponseWritten
	}
	if currentUsername != username {
		_ = ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
		return "", "", errChatPrincipalResponseWritten
	}
	if strings.TrimSpace(userID) == "" {
		_ = ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		return "", "", errChatPrincipalResponseWritten
	}
	return userID, username, nil
}

func (h *Handler) getOrderChat(ctx context.Context, req ChatMessageRequest) (*GetOrderChatResult, error) {
	chat, err := h.loadChat(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if err := ensureChatParticipant(chat, req.UserID); err != nil {
		return nil, err
	}

	limit := req.Limit
	if limit <= 0 || limit > defaultChatAttachmentLimit {
		limit = 20
	}

	msgs, nextCursor, err := h.listMessages(ctx, req.OrderID, req.Cursor, limit)
	if err != nil {
		return nil, err
	}
	return &GetOrderChatResult{
		OrderID:     chat.OrderID,
		BuyerID:     chat.BuyerID,
		SellerID:    chat.SellerID,
		Status:      chat.Status,
		CloseReason: chat.CloseReason,
		Messages:    msgs,
		NextCursor:  nextCursor,
	}, nil
}

func (h *Handler) createChatMessage(ctx context.Context, req CreateChatMessageRequest) (*ChatMessage, error) {
	chat, err := h.loadChat(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if err := ensureWritableChatParticipant(chat, req.UserID); err != nil {
		return nil, err
	}

	text := strings.TrimSpace(req.Text)
	attachments, err := h.loadStoredAttachments(ctx, req.UserID, req.AttachmentIDs)
	if err != nil {
		return nil, err
	}
	if text == "" && len(attachments) == 0 {
		return nil, errInvalidChatMessage
	}

	messageType := chatMessageTypeText
	switch {
	case text != "" && len(attachments) > 0:
		messageType = chatMessageTypeMixed
	case text == "" && len(attachments) > 0:
		messageType = chatMessageTypeFile
	}

	ciphertext := ""
	if text != "" {
		ciphertext, err = h.cipher.Encrypt(text)
		if err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	if h.ids == nil {
		return nil, fmt.Errorf("numeric identity store unavailable")
	}
	messageNumericID, _, err := h.ids.CreateIdentity(ctx, "chat_message")
	if err != nil {
		return nil, err
	}
	messageID := strconv.FormatInt(messageNumericID, 10)
	attachmentsJSON, err := json.Marshal(attachments)
	if err != nil {
		return nil, err
	}
	if err := h.chatRepo.CreateMessage(ctx, persistence.ChatMessageRecord{OrderID: req.OrderID, MessageID: messageID, SenderUserID: req.UserID, MessageType: messageType, Ciphertext: ciphertext, AttachmentsJSON: string(attachmentsJSON), CreatedAt: now, UpdatedAt: now, HasText: text != ""}); err != nil {
		return nil, err
	}

	view, err := h.loadMessageView(ctx, req.OrderID, messageID)
	if err != nil {
		return nil, err
	}
	h.publishChatMessage(ctx, chat, "chat_message_created", *view)
	return view, nil
}

func (h *Handler) editChatMessage(ctx context.Context, req EditChatMessageRequest) (*ChatMessage, error) {
	chat, err := h.loadChat(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if err := ensureWritableChatParticipant(chat, req.UserID); err != nil {
		return nil, err
	}
	msg, err := h.loadMessage(ctx, req.OrderID, req.MessageID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(msg.SenderUserID) != strings.TrimSpace(req.UserID) {
		return nil, errChatAccessDenied
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errInvalidChatMessage
	}
	ciphertext, err := h.cipher.Encrypt(text)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := h.chatRepo.EditMessage(ctx, persistence.ChatMessageRecord{OrderID: req.OrderID, MessageID: req.MessageID, Ciphertext: ciphertext, CreatedAt: msg.CreatedAt, UpdatedAt: now}); err != nil {
		return nil, err
	}
	view, err := h.loadMessageView(ctx, req.OrderID, req.MessageID)
	if err != nil {
		return nil, err
	}
	h.publishChatMessage(ctx, chat, "chat_message_edited", *view)
	return view, nil
}

func (h *Handler) deleteChatMessage(ctx context.Context, req DeleteChatMessageRequest) (*ChatMessage, error) {
	chat, err := h.loadChat(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if err := ensureWritableChatParticipant(chat, req.UserID); err != nil {
		return nil, err
	}
	msg, err := h.loadMessage(ctx, req.OrderID, req.MessageID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(msg.SenderUserID) != strings.TrimSpace(req.UserID) {
		return nil, errChatAccessDenied
	}
	now := time.Now().UTC()
	if err := h.chatRepo.DeleteMessage(ctx, persistence.ChatMessageRecord{OrderID: req.OrderID, MessageID: req.MessageID, CreatedAt: msg.CreatedAt, UpdatedAt: now}); err != nil {
		return nil, err
	}
	view, err := h.loadMessageView(ctx, req.OrderID, req.MessageID)
	if err != nil {
		return nil, err
	}
	h.publishChatMessage(ctx, chat, "chat_message_deleted", *view)
	return view, nil
}

func (h *Handler) createAttachmentUploadURL(ctx context.Context, req CreateChatAttachmentUploadURLRequest) (*CreateChatAttachmentUploadURLResult, error) {
	chat, err := h.loadChat(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if err := ensureWritableChatParticipant(chat, req.UserID); err != nil {
		return nil, err
	}
	filename := strings.TrimSpace(filepath.Base(req.Filename))
	contentType := strings.TrimSpace(req.ContentType)
	if filename == "" || contentType == "" || req.SizeBytes <= 0 {
		return nil, errInvalidChatAttachment
	}

	if h.ids == nil {
		return nil, fmt.Errorf("numeric identity store unavailable")
	}
	fileNumericID, _, err := h.ids.CreateIdentity(ctx, "file")
	if err != nil {
		return nil, err
	}
	fileID := strconv.FormatInt(fileNumericID, 10)
	extension := fileExtension(filename, contentType)
	if extension == "" {
		extension = "bin"
	}
	storagePath := buildChatStoragePath(req.UserID, fileID, extension)
	now := time.Now().UTC()
	if err := h.files.Create(ctx, fileID, req.UserID, filename, extension, contentType, h.bucketName(), storagePath, req.SizeBytes, now); err != nil {
		return nil, err
	}

	var uploadURL string
	if req.Recovery {
		uploadURL = "/api/v2/migration/uploads/" + strings.TrimLeft(storagePath, "/")
	} else {
		uploadURL, err = h.presignPutObject(ctx, storagePath, contentType)
	}
	if err != nil {
		return nil, err
	}
	return &CreateChatAttachmentUploadURLResult{
		FileID:    fileID,
		UploadURL: uploadURL,
		Method:    httpMethodPut,
		Headers: map[string]string{
			"Content-Type": contentType,
		},
		ExpiresAt: now.Add(15 * time.Minute).UTC().Format(time.RFC3339Nano),
	}, nil
}

func (h *Handler) completeAttachmentUpload(ctx context.Context, req CompleteChatAttachmentUploadRequest) (*ChatAttachment, error) {
	chat, err := h.loadChat(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if err := ensureWritableChatParticipant(chat, req.UserID); err != nil {
		return nil, err
	}
	file, err := h.loadFile(ctx, req.FileID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(file.OwnerID) != strings.TrimSpace(req.UserID) {
		return nil, errChatAccessDenied
	}
	exists, err := h.headObjectExists(ctx, file.StoragePath)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errChatAttachmentNotReady
	}
	return h.toAttachmentView(file), nil
}

func (h *Handler) loadChat(ctx context.Context, orderID string) (*chatRow, error) {
	var row chatRow
	if err := h.db.GetContext(ctx, &row, `
		SELECT order_id, buyer_id, seller_id, status, close_reason, last_message_at, created_at, updated_at
		FROM chats_by_order
		WHERE order_id=$1
	`, orderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errChatNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (h *Handler) ensureChatExists(ctx context.Context, orderID, buyerID, sellerID string) error {
	return h.chatRepo.EnsureChat(ctx, orderID, buyerID, sellerID, chatStatusOpen)
}

func (h *Handler) closeChat(ctx context.Context, orderID, reason string) error {
	return h.chatRepo.CloseChat(ctx, orderID, chatStatusClosed, reason)
}

func (h *Handler) touchChatLastMessage(ctx context.Context, orderID string, lastMessageAt time.Time) error {
	return h.chatRepo.TouchChat(ctx, orderID, lastMessageAt)
}

func (h *Handler) loadMessage(ctx context.Context, orderID, messageID string) (*chatMessageRow, error) {
	var row chatMessageRow
	if err := h.db.GetContext(ctx, &row, `
		SELECT order_id, message_id, sender_user_id, message_type, ciphertext, has_text, deleted, edited, attachments_json, created_at, updated_at
		FROM chat_messages_by_id
		WHERE order_id=$1 AND message_id=$2
	`, orderID, messageID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errChatMessageNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (h *Handler) loadMessageView(ctx context.Context, orderID, messageID string) (*ChatMessage, error) {
	msg, err := h.loadMessage(ctx, orderID, messageID)
	if err != nil {
		return nil, err
	}
	return h.toMessageView(ctx, msg)
}

func (h *Handler) loadStoredAttachments(ctx context.Context, ownerID string, fileIDs []string) ([]storedChatAttachment, error) {
	if len(fileIDs) == 0 {
		return nil, nil
	}
	attachments := make([]storedChatAttachment, 0, len(fileIDs))
	for idx, rawID := range fileIDs {
		fileID := strings.TrimSpace(rawID)
		if fileID == "" {
			return nil, errInvalidChatAttachment
		}
		file, err := h.loadFile(ctx, fileID)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(file.OwnerID) != strings.TrimSpace(ownerID) {
			return nil, errChatAccessDenied
		}
		attachments = append(attachments, storedChatAttachment{
			FileID:      file.FileID,
			Filename:    file.Filename,
			ContentType: file.ContentType,
			SizeBytes:   file.SizeBytes,
			SortOrder:   int32(idx + 1),
		})
	}
	return attachments, nil
}

func (h *Handler) loadFile(ctx context.Context, fileID string) (*fileRow, error) {
	if h.ids != nil {
		numericID, err := h.ids.Resolve(ctx, "file", fileID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errChatFileNotFound
			}
			return nil, err
		}
		fileID = strconv.FormatInt(numericID, 10)
	}
	var row fileRow
	if err := h.db.GetContext(ctx, &row, `
		SELECT file_id, owner_id, filename, extension, content_type, bucket, storage_path, size_bytes, created_at, updated_at
		FROM files
		WHERE file_id=$1
	`, fileID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errChatFileNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (h *Handler) listMessages(ctx context.Context, orderID, cursorToken string, limit int32) ([]ChatMessage, string, error) {
	query := `
		SELECT order_id, message_id, sender_user_id, message_type, ciphertext, has_text, deleted, edited, attachments_json, created_at, updated_at
		FROM chat_messages_by_order
		WHERE order_id=$1
	`
	args := []any{orderID}
	if strings.TrimSpace(cursorToken) != "" {
		var cur chatCursor
		if err := h.cursor.Decode(cursorToken, &cur); err != nil {
			return nil, "", errInvalidChatCursor
		}
		before, err := time.Parse(time.RFC3339Nano, cur.CreatedAt)
		if err != nil {
			return nil, "", errInvalidChatCursor
		}
		query += ` AND (created_at < $2 OR (created_at = $2 AND message_id < $3))`
		args = append(args, before.UTC(), cur.MessageID)
	}
	query += ` ORDER BY created_at DESC, message_id DESC LIMIT $` + fmt.Sprintf("%d", len(args)+1)
	args = append(args, limit+1)

	rows, err := h.db.QueryxContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	messages := make([]ChatMessage, 0, int(limit))
	var rawRows []chatMessageRow
	for rows.Next() {
		var row chatMessageRow
		if err := rows.StructScan(&row); err != nil {
			return nil, "", err
		}
		rawRows = append(rawRows, row)
	}
	hasMore := len(rawRows) > int(limit)
	if hasMore {
		rawRows = rawRows[:limit]
	}
	for _, row := range rawRows {
		view, err := h.toMessageView(ctx, &row)
		if err != nil {
			return nil, "", err
		}
		messages = append(messages, *view)
	}
	if hasMore {
		last := rawRows[len(rawRows)-1]
		nextCursor, err := h.cursor.Encode(chatCursor{
			CreatedAt: last.CreatedAt.UTC().Format(time.RFC3339Nano),
			MessageID: last.MessageID,
		})
		if err != nil {
			return nil, "", err
		}
		return messages, nextCursor, nil
	}
	return messages, "", nil
}

func (h *Handler) toMessageView(ctx context.Context, row *chatMessageRow) (*ChatMessage, error) {
	if row == nil {
		return nil, errInvalidChatMessage
	}
	text := ""
	if row.HasText && !row.Deleted && strings.TrimSpace(row.Ciphertext) != "" {
		plain, err := h.cipher.Decrypt(row.Ciphertext)
		if err != nil {
			return nil, err
		}
		text = plain
	}
	views := make([]ChatAttachment, 0)
	if !row.Deleted {
		attachments := make([]storedChatAttachment, 0)
		if strings.TrimSpace(row.AttachmentsJSON) != "" {
			if err := json.Unmarshal([]byte(row.AttachmentsJSON), &attachments); err != nil {
				return nil, err
			}
		}
		views = make([]ChatAttachment, 0, len(attachments))
		for _, attachment := range attachments {
			file, err := h.loadFile(ctx, attachment.FileID)
			if err != nil {
				if !errors.Is(err, errChatFileNotFound) {
					return nil, err
				}
				// Chat CDC can reach the monolith before the independent file
				// projection. The message already owns this attachment metadata,
				// so mutation responses need not fail while that projection catches up.
				views = append(views, ChatAttachment{
					FileID: attachment.FileID, Filename: attachment.Filename,
					ContentType: attachment.ContentType, SizeBytes: attachment.SizeBytes,
				})
				continue
			}
			views = append(views, ChatAttachment{
				FileID:      file.FileID,
				Filename:    file.Filename,
				ContentType: file.ContentType,
				SizeBytes:   file.SizeBytes,
				URL:         h.publicFileURL(file.StoragePath),
			})
		}
	}
	return &ChatMessage{
		MessageID:    row.MessageID,
		OrderID:      row.OrderID,
		SenderUserID: row.SenderUserID,
		MessageType:  row.MessageType,
		Text:         text,
		Deleted:      row.Deleted,
		Edited:       row.Edited,
		Attachments:  views,
		CreatedAt:    row.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:    row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, nil
}

func (h *Handler) toAttachmentView(file *fileRow) *ChatAttachment {
	if file == nil {
		return nil
	}
	return &ChatAttachment{
		FileID:      file.FileID,
		Filename:    file.Filename,
		ContentType: file.ContentType,
		SizeBytes:   file.SizeBytes,
		URL:         h.publicFileURL(file.StoragePath),
	}
}

func (h *Handler) publicFileURL(storagePath string) string {
	host := strings.TrimSpace(os.Getenv("FILE_SERVER_HOST"))
	if host == "" {
		return strings.TrimLeft(storagePath, "/")
	}
	return strings.TrimRight(host, "/") + "/" + strings.TrimLeft(storagePath, "/")
}

func (h *Handler) bucketName() string {
	if bucket := strings.TrimSpace(os.Getenv("AWS_BUCKET")); bucket != "" {
		return bucket
	}
	return "ofm-s3-bucket"
}

func (h *Handler) presignPutObject(ctx context.Context, storagePath, contentType string) (string, error) {
	if h.s3 == nil {
		return "", errChatStorageUnavailable
	}
	client := s3.NewPresignClient(h.s3)
	res, err := client.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(h.bucketName()),
		Key:         aws.String(storagePath),
		ContentType: aws.String(contentType),
	}, func(options *s3.PresignOptions) {
		options.Expires = 15 * time.Minute
	})
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

func (h *Handler) headObjectExists(ctx context.Context, storagePath string) (bool, error) {
	if h.s3 == nil {
		return false, errChatStorageUnavailable
	}
	_, err := h.s3.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(h.bucketName()),
		Key:    aws.String(storagePath),
	})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) {
			switch apiErr.ErrorCode() {
			case "NotFound", "NoSuchKey", "404":
				return false, nil
			}
		}
		return false, err
	}
	return true, nil
}

func (h *Handler) publishChatMessage(ctx context.Context, chat *chatRow, eventType string, message ChatMessage) {
	if h.ws == nil || chat == nil {
		return
	}
	payload, err := json.Marshal(chatEvent{
		Event:   eventType,
		Message: message,
	})
	if err != nil {
		return
	}
	request := model.WebSocketRequest{
		Type: enum.BackendEvent,
		Data: json.RawMessage(payload),
	}
	for _, recipient := range []string{chat.BuyerID, chat.SellerID} {
		if strings.TrimSpace(recipient) == "" {
			continue
		}
		_ = h.ws.SendJSONContext(ctx, recipient, request)
	}
}

func (h *Handler) mapChatError(ctx *fiber.Ctx, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errInvalidChatCursor),
		errors.Is(err, errInvalidChatMessage),
		errors.Is(err, errInvalidChatAttachment):
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, errChatNotFound), errors.Is(err, errChatMessageNotFound), errors.Is(err, errChatFileNotFound):
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, errChatAccessDenied):
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, errChatClosed), errors.Is(err, errChatAttachmentNotReady):
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, errChatStorageUnavailable):
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "internal server error"})
	default:
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "internal server error"})
	}
}

func ensureChatParticipant(chat *chatRow, userID string) error {
	if chat == nil {
		return errChatNotFound
	}
	if strings.TrimSpace(userID) == "" {
		return errChatAccessDenied
	}
	if strings.TrimSpace(chat.BuyerID) != strings.TrimSpace(userID) && strings.TrimSpace(chat.SellerID) != strings.TrimSpace(userID) {
		return errChatAccessDenied
	}
	return nil
}

func ensureWritableChatParticipant(chat *chatRow, userID string) error {
	if err := ensureChatParticipant(chat, userID); err != nil {
		return err
	}
	if strings.TrimSpace(chat.Status) == chatStatusClosed {
		return errChatClosed
	}
	return nil
}

func parseCreateChatMessageRequest(ctx *fiber.Ctx) (CreateChatMessageRequest, error) {
	var req CreateChatMessageRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return CreateChatMessageRequest{}, ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = strings.TrimSpace(ctx.Params("order_id"))
	req.Text = strings.TrimSpace(req.Text)
	return req, nil
}

func parseEditChatMessageRequest(ctx *fiber.Ctx) (EditChatMessageRequest, error) {
	var req EditChatMessageRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return EditChatMessageRequest{}, ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = strings.TrimSpace(ctx.Params("order_id"))
	req.MessageID = strings.TrimSpace(ctx.Params("message_id"))
	req.Text = strings.TrimSpace(req.Text)
	return req, nil
}

func parseDeleteChatMessageRequest(ctx *fiber.Ctx) (DeleteChatMessageRequest, error) {
	return DeleteChatMessageRequest{
		OrderID:   strings.TrimSpace(ctx.Params("order_id")),
		MessageID: strings.TrimSpace(ctx.Params("message_id")),
	}, nil
}

func parseCreateChatAttachmentUploadURLRequest(ctx *fiber.Ctx) (CreateChatAttachmentUploadURLRequest, error) {
	var req CreateChatAttachmentUploadURLRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return CreateChatAttachmentUploadURLRequest{}, ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = strings.TrimSpace(ctx.Params("order_id"))
	req.Filename = strings.TrimSpace(req.Filename)
	req.ContentType = strings.TrimSpace(req.ContentType)
	return req, nil
}

func parseCompleteChatAttachmentUploadRequest(ctx *fiber.Ctx) (CompleteChatAttachmentUploadRequest, error) {
	var req CompleteChatAttachmentUploadRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return CompleteChatAttachmentUploadRequest{}, ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = strings.TrimSpace(ctx.Params("order_id"))
	req.FileID = strings.TrimSpace(req.FileID)
	return req, nil
}

func fileExtension(filename, contentType string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	if ext != "" {
		return ext
	}
	exts, _ := mime.ExtensionsByType(contentType)
	if len(exts) == 0 {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(exts[0]), ".")
}

func buildChatStoragePath(ownerID, fileID, ext string) string {
	var suffix string
	if strings.TrimSpace(ext) != "" {
		suffix = "." + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	}
	return chatAttachmentPrefix + "/" + strings.TrimSpace(ownerID) + "/" + strings.TrimSpace(fileID) + suffix
}

func strconvParseInt32(value string) (int32, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, err
	}
	return int32(n), nil
}

func (h *Handler) ensureOrderChat(ctx context.Context, orderID, buyerID, sellerID string) error {
	return h.ensureChatExists(ctx, orderID, buyerID, sellerID)
}

func (h *Handler) closeOrderChat(ctx context.Context, orderID, reason string) error {
	return h.closeChat(ctx, orderID, reason)
}

func (h *Handler) ensureOrderChatTx(ctx context.Context, tx *sqlx.Tx, orderID, buyerID, sellerID string) error {
	return persistence.EnsureChatWithExecutor(ctx, tx, orderID, buyerID, sellerID, chatStatusOpen)
}

func (h *Handler) closeOrderChatTx(ctx context.Context, tx *sqlx.Tx, orderID, reason string) error {
	return persistence.CloseChatWithExecutor(ctx, tx, orderID, chatStatusClosed, reason)
}

func (h *Handler) loadChatParticipantIDs(ctx context.Context, orderID string) (string, string, error) {
	chat, err := h.loadChat(ctx, orderID)
	if err != nil {
		return "", "", err
	}
	return chat.BuyerID, chat.SellerID, nil
}

var (
	errChatPrincipalResponseWritten = errors.New("chat principal response written")
	errChatNotFound                 = errors.New("chat not found")
	errChatMessageNotFound          = errors.New("chat message not found")
	errChatAccessDenied             = errors.New("chat access denied")
	errChatClosed                   = errors.New("chat is closed")
	errInvalidChatCursor            = errors.New("invalid chat cursor")
	errInvalidChatMessage           = errors.New("invalid chat message")
	errInvalidChatAttachment        = errors.New("invalid chat attachment")
	errChatFileNotFound             = errors.New("chat file not found")
	errChatAttachmentNotReady       = errors.New("chat attachment is not ready")
	errChatStorageUnavailable       = errors.New("chat storage is unavailable")
)

const httpMethodPut = "PUT"

type chatCursor struct {
	CreatedAt string `json:"created_at"`
	MessageID string `json:"message_id"`
}
