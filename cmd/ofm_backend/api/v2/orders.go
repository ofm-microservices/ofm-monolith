package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	paymentservice "ofm_backend/cmd/ofm_backend/api/payment/service"

	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"ofm_backend/internal/persistence"
)

type orderRequirementAnswer struct {
	QuestionID string `json:"question_id"`
	Value      string `json:"value"`
}

type submitRequirementsRequest struct {
	OrderID string                   `json:"order_id"`
	Answers []orderRequirementAnswer `json:"answers"`
}

type submitMessageRequest struct {
	OrderID string `json:"order_id"`
	Message string `json:"message"`
}

type deliveryFileRequest struct {
	FileID string `json:"file_id"`
}

type fakeStripePaymentWebhookRequest struct {
	EventID         string `json:"event_id"`
	OrderID         string `json:"order_id"`
	PaymentIntentID string `json:"payment_intent_id"`
}

// HandleFakeStripePaymentWebhook applies a local fake Stripe success callback
// to a legacy payment intent during controlled full-system experiments.
func (h *Handler) HandleFakeStripePaymentWebhook(ctx *fiber.Ctx) error {
	var req fakeStripePaymentWebhookRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid fake Stripe event"})
	}
	if h.payment == nil {
		return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "payment settlement is unavailable"})
	}
	err := h.payment.SettleFakePayment(ctx.Context(), paymentservice.SettleFakePaymentCommand{
		EventID: req.EventID, OrderID: req.OrderID, PaymentIntentID: req.PaymentIntentID,
	})
	if err != nil {
		return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "fake Stripe event could not be applied"})
	}
	return ctx.SendStatus(fiber.StatusAccepted)
}

type deliverRequest struct {
	OrderID         string   `json:"order_id"`
	SellerID        string   `json:"seller_id"`
	DeliveryMessage string   `json:"delivery_message"`
	AttachmentIDs   []string `json:"attachment_ids"`
	RequestedAt     string   `json:"requested_at"`
}

func (h *Handler) CreateOrder(ctx *fiber.Ctx) error {
	var req CreateOrderRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	// The global boundary normally rewrites the body before this handler. Keep
	// the typed batch result available as a command-boundary safeguard because
	// Fiber can restart routing while retaining the original parsed payload.
	if mapping, ok := ctx.Locals("numeric_id_request_mapping").(map[string]int64); ok {
		if id, found := mapping[strings.ToLower(req.GigID)]; found {
			req.GigID = strconv.FormatInt(id, 10)
		}
		if id, found := mapping[strings.ToLower(req.PackageID)]; found {
			req.PackageID = strconv.FormatInt(id, 10)
		}
	}
	if strings.TrimSpace(req.GigID) == "" || strings.TrimSpace(req.PackageID) == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "gig_id and package_id are required"})
	}
	buyerID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if req.IdempotencyKey != "" {
		var existing string
		if err := h.db.GetContext(ctx.Context(), &existing, `SELECT order_id FROM orders WHERE idempotency_key=$1`, req.IdempotencyKey); err == nil {
			result, err := h.loadCreateOrderResult(ctx.Context(), existing)
			if err != nil {
				return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load order"})
			}
			if err := h.ensureOrderChat(ctx.Context(), existing, buyerID, result.Snapshot.SellerUserID); err != nil {
				return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create order chat"})
			}
			return ctx.Status(fiber.StatusOK).JSON(result)
		}
	}

	gig, err := h.loadGigForOrder(ctx.Context(), req.GigID, "")
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "gig not found"})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to load gig"})
	}
	if len(gig.Packages) == 0 {
		// Gig package changes reach the monolith asynchronously through CDC.
		// An empty package projection is therefore transient during fallback,
		// and must remain retryable instead of being reported as bad input.
		return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "gig packages are not projected yet"})
	}
	pkg := gig.Packages[0]
	if req.PackageID != "" {
		found := false
		for _, candidate := range gig.Packages {
			if candidate.ID == req.PackageID {
				pkg = candidate
				found = true
				break
			}
		}
		if !found {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid order package"})
		}
	}
	if h.ids == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "numeric identity store unavailable"})
	}
	orderNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "order")
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate order ID"})
	}
	sagaNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "saga")
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate saga ID"})
	}
	orderID := strconv.FormatInt(orderNumericID, 10)
	sagaID := strconv.FormatInt(sagaNumericID, 10)
	now := time.Now().UTC()
	checkoutURL := ""
	if req.RealtimeConnectionID == "" {
		req.RealtimeConnectionID = "realtime"
	}
	questions := make([]OrderQuestion, 0, len(gig.Questions))
	snapshotQuestions := make([]persistence.OrderQuestionSnapshotRecord, 0, len(gig.Questions))
	for _, q := range gig.Questions {
		questions = append(questions, OrderQuestion{
			ID:        q.ID,
			Text:      q.Content,
			Type:      "text",
			Required:  true,
			SortOrder: q.SortOrder,
		})
		snapshotQuestions = append(snapshotQuestions, persistence.OrderQuestionSnapshotRecord{
			QuestionID: q.ID, Text: q.Content, Type: "text", Required: true, OptionsJSON: "[]", SortOrder: q.SortOrder,
		})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create order"})
	}
	defer func() { _ = tx.Rollback() }()
	err = h.orders.Create(ctx.Context(), tx, persistence.OrderRecord{OrderID: orderID, SagaID: sagaID, BuyerID: buyerID, SellerUserID: gig.FreelancerID, GigID: gig.GigID, PackageID: pkg.ID, IdempotencyKey: req.IdempotencyKey}, now)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create order"})
	}
	if err := h.orders.CreateSnapshot(ctx.Context(), tx, persistence.OrderSnapshotRecord{
		OrderID: orderID, GigID: gig.GigID, GigTitle: gig.Title, PackageID: pkg.ID,
		PackageTier: pkg.Tier, PackageDescription: pkg.Description, PackageDeliveryDays: pkg.DeliveryDays,
		PriceCents: pkg.PriceCents, Currency: gig.Currency, SellerUsername: gig.SellerUsername,
		PictureFileID: gig.PictureFileID, Questions: snapshotQuestions,
	}, now); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create order"})
	}
	if err := h.ensureOrderChatTx(ctx.Context(), tx, orderID, buyerID, gig.FreelancerID); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create order chat"})
	}
	if strings.TrimSpace(ctx.Get("X-Command-ID")) != "" {
		if err := h.enqueueRealtimeChatCreated(ctx.Context(), tx, orderID, buyerID, gig.FreelancerID, ctx.Get("X-Test-Run-ID")); err != nil {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to notify order chat creation"})
		}
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create order"})
	}
	return ctx.Status(fiber.StatusCreated).JSON(CreateOrderResult{
		SagaID:      sagaID,
		OrderID:     orderID,
		Status:      "requirements_pending",
		CheckoutURL: checkoutURL,
		Snapshot: &OrderSnapshot{
			GigID:              gig.GigID,
			PackageID:          pkg.ID,
			SellerUserID:       gig.FreelancerID,
			GigTitle:           gig.Title,
			PackageTitle:       pkg.Tier,
			PackageDescription: pkg.Description,
			PriceCents:         pkg.PriceCents,
			Currency:           gig.Currency,
			DeliveryDays:       pkg.DeliveryDays,
			RevisionCount:      revisionCountForPackage(pkg),
			Questions:          nil,
		},
		Questions: questions,
	})
}

func (h *Handler) ConfirmOrder(ctx *fiber.Ctx) error {
	var req ConfirmOrderRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = ctx.Params("order_id")
	buyerID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if h.payment == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "payment service is unavailable"})
	}
	var orderExists bool
	if err := h.db.GetContext(ctx.Context(), &orderExists, `SELECT EXISTS (SELECT 1 FROM orders WHERE order_id=$1)`, req.OrderID); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to confirm order"})
	}
	if !orderExists {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	res, err := h.payment.CreateCheckoutSession(ctx.Context(), paymentservice.CreateCheckoutSessionCommand{
		OrderID: req.OrderID,
		BuyerID: buyerID,
	})
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to confirm order"})
	}
	if err := persistence.NewPaymentRepository(h.db).UpsertCheckoutSession(ctx.Context(), req.OrderID, res.CheckoutURL); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to confirm order"})
	}
	return ctx.Status(fiber.StatusOK).JSON(ConfirmOrderResult{
		OrderID:     req.OrderID,
		Status:      "payment_pending",
		CheckoutURL: res.CheckoutURL,
		PaymentID:   res.PaymentIntentID,
	})
}

func (h *Handler) SubmitRequirements(ctx *fiber.Ctx) error {
	var req submitRequirementsRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = ctx.Params("order_id")
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit requirements"})
	}
	defer func() { _ = tx.Rollback() }()
	var buyerID, sellerID string
	if err := tx.QueryRowContext(ctx.Context(), `SELECT buyer_id,seller_user_id FROM orders WHERE order_id=$1`, req.OrderID).Scan(&buyerID, &sellerID); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	answers := make([]struct{ QuestionID, Value string }, 0, len(req.Answers))
	for _, ans := range req.Answers {
		answers = append(answers, struct{ QuestionID, Value string }{QuestionID: ans.QuestionID, Value: ans.Value})
	}
	if err := h.orders.SubmitRequirements(ctx.Context(), tx, req.OrderID, answers); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit requirements"})
	}
	if err := h.enqueueRealtimeOrderEvent(ctx.Context(), tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.requirements_completed", OrderID: req.OrderID, Status: "requirements_completed", CurrentStep: "message_pending", ActorID: userID}, ctx.Get("X-Test-Run-ID")); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit requirements"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit requirements"})
	}
	h.publishOrderEvent([]string{buyerID, sellerID}, backendOrderEvent{Event: "order.requirements_completed", OrderID: req.OrderID, Status: "requirements_completed", CurrentStep: "message_pending", ActorID: userID})
	return ctx.Status(fiber.StatusOK).JSON(fiber.Map{"order_id": req.OrderID, "status": "requirements_completed", "current_step": "message_pending"})
}

func (h *Handler) SubmitMessage(ctx *fiber.Ctx) error {
	var req submitMessageRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = ctx.Params("order_id")
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit message"})
	}
	defer func() { _ = tx.Rollback() }()
	var buyerID, sellerID string
	if err := tx.QueryRowContext(ctx.Context(), `SELECT buyer_id,seller_user_id FROM orders WHERE order_id=$1`, req.OrderID).Scan(&buyerID, &sellerID); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if err := persistence.NewOrderRepository(tx).SubmitMessage(ctx.Context(), req.OrderID, req.Message); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit message"})
	}
	if err := h.enqueueRealtimeOrderEvent(ctx.Context(), tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.message_completed", OrderID: req.OrderID, Status: "message_completed", CurrentStep: "attachments_pending", ActorID: userID}, ctx.Get("X-Test-Run-ID")); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit message"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to submit message"})
	}
	h.publishOrderEvent([]string{buyerID, sellerID}, backendOrderEvent{Event: "order.message_completed", OrderID: req.OrderID, Status: "message_completed", CurrentStep: "attachments_pending", ActorID: userID})
	return ctx.Status(fiber.StatusOK).JSON(fiber.Map{"order_id": req.OrderID, "status": "message_completed", "current_step": "attachments_pending"})
}

// CompleteOrderAttachmentUpload persists an uploaded file reference on the
// monolith's order projection so fallback writes preserve the order's files.
func (h *Handler) CompleteOrderAttachmentUpload(ctx *fiber.Ctx) error {
	var req struct {
		AttachmentID string `json:"attachment_id"`
		FileKey      string `json:"file_key"`
	}
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	orderID := ctx.Params("order_id")
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete order attachment"})
	}
	defer func() { _ = tx.Rollback() }()
	var buyerID string
	if err := tx.QueryRowContext(ctx.Context(), `SELECT buyer_id FROM orders WHERE order_id=$1`, orderID).Scan(&buyerID); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if buyerID != userID {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	attachmentID, err := strconv.ParseInt(req.AttachmentID, 10, 64)
	if err != nil && h.ids != nil {
		attachmentID, err = h.ids.Resolve(ctx.Context(), "file", req.AttachmentID)
	}
	if err != nil || attachmentID < 1 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid attachment"})
	}
	fileID, err := strconv.ParseInt(req.FileKey, 10, 64)
	if err != nil && h.ids != nil {
		fileID, err = h.ids.Resolve(ctx.Context(), "file", req.FileKey)
	}
	if err != nil || fileID < 1 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid file key"})
	}
	if err := persistence.NewOrderRepository(tx).UpsertAttachment(ctx.Context(), orderID, strconv.FormatInt(attachmentID, 10), strconv.FormatInt(fileID, 10), 0, time.Now().UTC()); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete order attachment"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to complete order attachment"})
	}
	return ctx.Status(fiber.StatusOK).JSON(fiber.Map{"order_id": orderID, "attachment_id": strconv.FormatInt(attachmentID, 10), "status": "attachments_completed"})
}

func (h *Handler) DeliverOrder(ctx *fiber.Ctx) error {
	var req deliverRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = ctx.Params("order_id")
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to deliver order"})
	}
	defer func() { _ = tx.Rollback() }()
	var buyerID, sellerID, status string
	if err := tx.QueryRowContext(ctx.Context(), `SELECT buyer_id, seller_user_id, status FROM orders WHERE order_id=$1`, req.OrderID).Scan(&buyerID, &sellerID, &status); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if status == "delivered" {
		return ctx.Status(fiber.StatusOK).JSON(DeliverOrderResult{OrderID: req.OrderID, Status: "delivered", CurrentStep: "accept_pending"})
	}
	if sellerID != userID || (req.SellerID != "" && req.SellerID != userID) {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	if err := h.orders.Deliver(ctx.Context(), tx, persistence.DeliveryRecord{OrderID: req.OrderID, SellerID: userID, Message: req.DeliveryMessage, AttachmentIDs: req.AttachmentIDs}); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to deliver order"})
	}
	if err := h.enqueueRealtimeOrderEvent(ctx.Context(), tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.delivered", OrderID: req.OrderID, Status: "delivered", CurrentStep: "accept_pending", ActorID: userID, Message: req.DeliveryMessage}, ctx.Get("X-Test-Run-ID")); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to deliver order"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to deliver order"})
	}
	h.publishOrderEvent([]string{buyerID, sellerID}, backendOrderEvent{
		Event:       "order.delivered",
		OrderID:     req.OrderID,
		Status:      "delivered",
		CurrentStep: "accept_pending",
		ActorID:     userID,
		Message:     req.DeliveryMessage,
	})
	if row, err := h.loadOrderEmailContext(ctx.Context(), req.OrderID); err == nil {
		h.sendLifecycleEmails(ctx.Context(), row, "delivery", "order_delivered", "Your delivery has been submitted.", "delivered")
	}
	return ctx.Status(fiber.StatusOK).JSON(DeliverOrderResult{OrderID: req.OrderID, Status: "delivered", CurrentStep: "accept_pending"})
}

func (h *Handler) AcceptDelivery(ctx *fiber.Ctx) error {
	tracer := otel.Tracer("ofm-monolith")
	requestCtx := ctx.UserContext()
	var req AcceptDeliveryRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	orderID := ctx.Params("order_id")
	beginCtx, beginSpan := tracer.Start(requestCtx, "db.transaction.begin", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("db.system", "postgresql"),
	))
	tx, err := h.db.BeginTxx(beginCtx, nil)
	beginSpan.End()
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to accept order"})
	}
	defer func() { _ = tx.Rollback() }()
	var buyerID, sellerID, status string
	loadCtx, loadSpan := tracer.Start(requestCtx, "db.order.accept.load", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("db.system", "postgresql"), attribute.String("db.operation", "select"), attribute.String("db.table", "orders"),
	))
	err = tx.QueryRowContext(loadCtx, `SELECT buyer_id, seller_user_id, status FROM orders WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID, &status)
	if err != nil {
		loadSpan.RecordError(err)
		loadSpan.SetStatus(codes.Error, "load order for acceptance failed")
	}
	loadSpan.End()
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if sellerID == userID {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	if status == "completed" {
		return ctx.Status(fiber.StatusOK).JSON(AcceptDeliveryResult{OrderID: orderID, Status: "completed", CurrentStep: "completed"})
	}
	if status != "delivered" {
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": "order is not ready for acceptance"})
	}
	acceptCtx, acceptSpan := tracer.Start(requestCtx, "db.order.accept.transition", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("db.system", "postgresql"), attribute.String("db.table", "orders"),
	))
	err = h.orders.Accept(acceptCtx, tx, orderID, userID)
	if err != nil {
		acceptSpan.RecordError(err)
		acceptSpan.SetStatus(codes.Error, "order acceptance transition failed")
	}
	acceptSpan.End()
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to accept order"})
	}
	chatCtx, chatSpan := tracer.Start(requestCtx, "db.order.accept.close_chat", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("db.system", "postgresql"), attribute.String("db.table", "chats"),
	))
	err = h.closeOrderChatTx(chatCtx, tx, orderID, chatCloseReasonOrderCompleted)
	if err != nil {
		chatSpan.RecordError(err)
		chatSpan.SetStatus(codes.Error, "close completed order chat failed")
	}
	chatSpan.End()
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to accept order"})
	}
	outboxCtx, outboxSpan := tracer.Start(requestCtx, "db.order.accept.enqueue_realtime", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("db.system", "postgresql"), attribute.String("db.operation", "insert"), attribute.String("db.table", "realtime_outbox"),
	))
	err = h.enqueueRealtimeOrderEvent(outboxCtx, tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.completed", OrderID: orderID, Status: "completed", CurrentStep: "completed", ActorID: userID}, ctx.Get("X-Test-Run-ID"))
	if err != nil {
		outboxSpan.RecordError(err)
		outboxSpan.SetStatus(codes.Error, "enqueue order completion notification failed")
	}
	outboxSpan.End()
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to accept order"})
	}
	if err := persistence.CommitContext(requestCtx, tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to accept order"})
	}
	h.publishOrderEventContext(requestCtx, []string{buyerID, sellerID}, backendOrderEvent{
		Event:       "order.accepted",
		OrderID:     orderID,
		Status:      "completed",
		CurrentStep: "completed",
		ActorID:     userID,
	})
	if row, err := h.loadOrderEmailContext(requestCtx, orderID); err == nil {
		h.sendLifecycleEmails(requestCtx, row, "completion", "order_completed", "The buyer accepted the delivery and funds were released.", "completed")
	}
	return ctx.Status(fiber.StatusOK).JSON(AcceptDeliveryResult{OrderID: orderID, Status: "completed", CurrentStep: "completed"})
}

func (h *Handler) RequestRevision(ctx *fiber.Ctx) error {
	orderID := ctx.Params("order_id")
	var req RequestRevisionRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var buyerID, sellerID, status string
	if err := h.db.QueryRowContext(ctx.Context(), `SELECT buyer_id, seller_user_id, status FROM orders WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID, &status); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if buyerID != userID {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	if status != "delivered" {
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": "order is not ready for revision"})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to request revision"})
	}
	defer func() { _ = tx.Rollback() }()
	if err := h.orders.RequestRevision(ctx.Context(), tx, orderID, userID, strings.TrimSpace(req.Reason)); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to request revision"})
	}
	if err := h.enqueueRealtimeOrderEvent(ctx.Context(), tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.revision_requested", OrderID: orderID, Status: "revision_requested", CurrentStep: "revision_pending", ActorID: userID, Reason: req.Reason}, ctx.Get("X-Test-Run-ID")); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to request revision"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to request revision"})
	}
	h.publishOrderEvent([]string{buyerID, sellerID}, backendOrderEvent{
		Event:       "order.revision_requested",
		OrderID:     orderID,
		Status:      "revision_requested",
		CurrentStep: "revision_pending",
		ActorID:     userID,
		Reason:      req.Reason,
	})
	if row, err := h.loadOrderEmailContext(ctx.Context(), orderID); err == nil {
		h.sendLifecycleEmails(ctx.Context(), row, "revision", "order_revision_requested", "The buyer requested a revision.", "revision_requested")
	}
	return ctx.Status(fiber.StatusOK).JSON(RequestRevisionResult{OrderID: orderID, Status: "revision_requested", CurrentStep: "revision_pending"})
}

func (h *Handler) OpenDispute(ctx *fiber.Ctx) error {
	orderID := ctx.Params("order_id")
	var req OpenDisputeRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var buyerID, sellerID, status string
	if err := h.db.QueryRowContext(ctx.Context(), `SELECT buyer_id, seller_user_id, status FROM orders WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID, &status); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if buyerID != userID {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	if status != "delivered" {
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": "order is not ready for dispute"})
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid order reason"})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to open dispute"})
	}
	defer func() { _ = tx.Rollback() }()
	if err := h.orders.OpenDispute(ctx.Context(), tx, orderID, userID, "buyer_dispute_after_delivery", reason); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to open dispute"})
	}
	if err := h.enqueueRealtimeOrderEvent(ctx.Context(), tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.disputed", OrderID: orderID, Status: "disputed", CurrentStep: "dispute_pending", ActorID: userID, Reason: reason}, ctx.Get("X-Test-Run-ID")); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to open dispute"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to open dispute"})
	}
	h.publishOrderEvent([]string{buyerID, sellerID}, backendOrderEvent{
		Event:       "order.disputed",
		OrderID:     orderID,
		Status:      "disputed",
		CurrentStep: "dispute_pending",
		ActorID:     userID,
		Reason:      reason,
	})
	if row, err := h.loadOrderEmailContext(ctx.Context(), orderID); err == nil {
		h.sendLifecycleEmails(ctx.Context(), row, "dispute", "order_disputed", "Your dispute was received.", "disputed")
	}
	return ctx.Status(fiber.StatusOK).JSON(OpenDisputeResult{OrderID: orderID, Status: "disputed", CurrentStep: "dispute_pending"})
}

func (h *Handler) ResolveDispute(ctx *fiber.Ctx) error {
	orderID := ctx.Params("order_id")
	var req ResolveDisputeRequest
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	userID, _, role, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if role != RoleAdmin {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	if req.FreelancerPercentage < 0 || req.CustomerPercentage < 0 || req.FreelancerPercentage+req.CustomerPercentage != 100 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid dispute split"})
	}
	tx, err := h.db.BeginTxx(ctx.Context(), nil)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to resolve dispute"})
	}
	defer func() { _ = tx.Rollback() }()
	var buyerID, sellerID, status string
	if err := tx.QueryRowContext(ctx.Context(), `SELECT buyer_id, seller_user_id, status FROM orders WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID, &status); err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if status != "disputed" {
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": "order is not ready for dispute resolution"})
	}
	if h.ids == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "numeric identity store unavailable"})
	}
	releaseNumericID, _, identityErr := h.ids.CreateIdentity(ctx.UserContext(), "payment_release")
	if identityErr != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate payment release ID"})
	}
	paymentReleaseID := strconv.FormatInt(releaseNumericID, 10)
	if err := h.orders.ResolveDispute(ctx.Context(), tx, orderID, paymentReleaseID); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to resolve dispute"})
	}
	if err := h.closeOrderChatTx(ctx.Context(), tx, orderID, chatCloseReasonDisputeResolved); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to resolve dispute"})
	}
	if err := h.enqueueRealtimeOrderEvent(ctx.Context(), tx, []string{buyerID, sellerID}, backendOrderEvent{Event: "order.dispute_resolved", OrderID: orderID, Status: "dispute_resolved", CurrentStep: "completed", ActorID: userID, FreelancerPercentage: req.FreelancerPercentage, CustomerPercentage: req.CustomerPercentage, PaymentReleaseID: paymentReleaseID, Reason: req.Reason}, ctx.Get("X-Test-Run-ID")); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to resolve dispute"})
	}
	if err := persistence.CommitContext(ctx.Context(), tx); err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to resolve dispute"})
	}
	h.publishOrderEvent([]string{buyerID, sellerID}, backendOrderEvent{
		Event:                "order.dispute_resolved",
		OrderID:              orderID,
		Status:               "dispute_resolved",
		CurrentStep:          "completed",
		ActorID:              userID,
		FreelancerPercentage: req.FreelancerPercentage,
		CustomerPercentage:   req.CustomerPercentage,
		PaymentReleaseID:     paymentReleaseID,
		Reason:               req.Reason,
	})
	if row, err := h.loadOrderEmailContext(ctx.Context(), orderID); err == nil {
		h.sendLifecycleEmails(ctx.Context(), row, "completion", "order_dispute_resolved", "The dispute was resolved.", "dispute_resolved")
	}
	return ctx.Status(fiber.StatusOK).JSON(ResolveDisputeResult{
		OrderID:          orderID,
		Status:           "dispute_resolved",
		CurrentStep:      "completed",
		PaymentReleaseID: paymentReleaseID,
	})
}

// GetOrderPreview returns the public preview payload for one order.
func (h *Handler) GetOrderPreview(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	orderID := ctx.Params("order_id")
	userID, currentUsername, role, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if _, err := numericRequestID(orderID); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid order id"})
	}
	if role != RoleAdmin && username != "" && username != currentUsername {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	result, err := h.GetOrderPreviewByID(ctx.Context(), GetOrderPreviewByIDRequest{
		OrderID: orderID,
		UserID:  userID,
		Role:    ParticipantRole(role),
	})
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	return ctx.Status(fiber.StatusOK).JSON(result)
}

// GetOrderRequirements returns the saved order requirement answers.
func (h *Handler) GetOrderRequirements(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	orderID := ctx.Params("order_id")
	userID, currentUsername, role, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if _, err := numericRequestID(orderID); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid order id"})
	}
	if role != RoleAdmin && username != "" && username != currentUsername {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	result, err := h.GetOrderRequirementsByID(ctx.Context(), GetOrderRequirementsByIDRequest{
		OrderID: orderID,
		UserID:  userID,
	})
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	return ctx.Status(fiber.StatusOK).JSON(result)
}

// GetOrderDelivery returns the latest order delivery payload.
func (h *Handler) GetOrderDelivery(ctx *fiber.Ctx) error {
	username := ctx.Params("username")
	orderID := ctx.Params("order_id")
	userID, currentUsername, role, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if _, err := numericRequestID(orderID); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid order id"})
	}
	if role != RoleAdmin && username != "" && username != currentUsername {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	result, err := h.GetOrderDeliveryByID(ctx.Context(), GetOrderDeliveryByIDRequest{
		OrderID: orderID,
		UserID:  userID,
	})
	if err != nil {
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	return ctx.Status(fiber.StatusOK).JSON(result)
}

func (h *Handler) GetOrderPreviewByID(ctx context.Context, req GetOrderPreviewByIDRequest) (*GetOrderPreviewByIDResult, error) {
	var row struct {
		OrderID         string    `db:"order_id"`
		CreatedAt       time.Time `db:"created_at"`
		Status          string    `db:"status"`
		PaymentID       string    `db:"payment_id"`
		BuyerID         string    `db:"buyer_id"`
		BuyerUsername   string    `db:"buyer_username"`
		BuyerFirstName  string    `db:"buyer_first_name"`
		BuyerSurname    string    `db:"buyer_surname"`
		BuyerAvatarURL  string    `db:"buyer_avatar_url"`
		SellerID        string    `db:"seller_user_id"`
		SellerUsername  string    `db:"seller_username"`
		SellerFirstName string    `db:"seller_first_name"`
		SellerSurname   string    `db:"seller_surname"`
		SellerAvatarURL string    `db:"seller_avatar_url"`
		GigID           string    `db:"gig_id"`
		GigTitle        string    `db:"gig_title"`
		PictureURL      string    `db:"picture_url"`
		PackageID       string    `db:"package_id"`
		PackageTitle    string    `db:"package_title"`
		PriceCents      int64     `db:"price_cents"`
		Currency        string    `db:"currency"`
		Description     string    `db:"description"`
		DeliveryDays    int32     `db:"delivery_days"`
	}
	if err := h.db.GetContext(ctx, &row, `
		SELECT
			o.order_id,
			o.created_at,
			o.status,
			COALESCE(o.payment_intent_id::text, '') AS payment_id,
			COALESCE(b.user_id::text, '') AS buyer_id,
			COALESCE(b.username, '') AS buyer_username,
			COALESCE(b.first_name, '') AS buyer_first_name,
			COALESCE(b.surname, '') AS buyer_surname,
			COALESCE(b.avatar_url, '') AS buyer_avatar_url,
			COALESCE(s.user_id::text, '') AS seller_user_id,
			COALESCE(s.username, '') AS seller_username,
			COALESCE(s.first_name, '') AS seller_first_name,
			COALESCE(s.surname, '') AS seller_surname,
			COALESCE(s.avatar_url, '') AS seller_avatar_url,
			g.gig_id,
			g.title AS gig_title,
			COALESCE(g.picture_url, '') AS picture_url,
			p.package_id,
			p.tier AS package_title,
			p.price_cents,
			g.currency,
			p.description,
			p.delivery_days
		FROM orders o
		JOIN services g ON g.gig_id = o.gig_id
		JOIN packages p ON p.package_id = o.package_id
		LEFT JOIN users b ON b.user_id = o.buyer_id
		LEFT JOIN users s ON s.user_id = o.seller_user_id
		WHERE o.order_id=$1
	`, req.OrderID); err != nil {
		return nil, err
	}
	return &GetOrderPreviewByIDResult{
		Order: &OrderPreview{
			OrderID:   row.OrderID,
			CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano),
			Status:    row.Status,
		},
		Gig: &OrderPreviewGig{
			GigID:               row.GigID,
			Title:               row.GigTitle,
			PictureURL:          row.PictureURL,
			PackageID:           row.PackageID,
			PackageTitle:        row.PackageTitle,
			PriceCents:          row.PriceCents,
			Currency:            row.Currency,
			Description:         row.Description,
			PackageDeliveryDays: row.DeliveryDays,
		},
		Payment: &OrderPreviewPayment{
			PaymentID:   row.PaymentID,
			AmountCents: row.PriceCents,
			Currency:    row.Currency,
			CreatedAt:   row.CreatedAt.UTC().Format(time.RFC3339Nano),
			UpdatedAt:   row.CreatedAt.UTC().Format(time.RFC3339Nano),
		},
		Customer: &OrderPreviewUser{
			UserID:      row.BuyerID,
			Username:    row.BuyerUsername,
			DisplayName: strings.TrimSpace(fmt.Sprintf("%s %s", row.BuyerFirstName, row.BuyerSurname)),
			AvatarURL:   row.BuyerAvatarURL,
		},
		Freelancer: &OrderPreviewUser{
			UserID:      row.SellerID,
			Username:    row.SellerUsername,
			DisplayName: strings.TrimSpace(fmt.Sprintf("%s %s", row.SellerFirstName, row.SellerSurname)),
			AvatarURL:   row.SellerAvatarURL,
		},
	}, nil
}

func (h *Handler) GetOrderRequirementsByID(ctx context.Context, req GetOrderRequirementsByIDRequest) (*GetOrderRequirementsByIDResult, error) {
	var orderExists bool
	if err := h.db.GetContext(ctx, &orderExists, `SELECT EXISTS (SELECT 1 FROM orders WHERE order_id=$1 AND (buyer_id=$2 OR seller_user_id=$2))`, req.OrderID, req.UserID); err != nil {
		return nil, err
	}
	if !orderExists {
		return nil, sql.ErrNoRows
	}
	rows, err := h.db.QueryxContext(ctx, `
		SELECT
			sq.question_id,
			sq.content,
			sq.sort_order,
			COALESCE(ora.answer_value, '') AS answer_value
		FROM service_questions sq
		LEFT JOIN order_requirement_answers ora
			ON ora.question_id = sq.question_id
			AND ora.order_id = $1
		JOIN orders o ON o.order_id = $1
		WHERE sq.gig_id = o.gig_id
		ORDER BY sq.sort_order, sq.question_id
	`, req.OrderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := GetOrderRequirementsByIDResult{QuestionsAnswers: make([]OrderRequirementsQuestionAnswer, 0)}
	for rows.Next() {
		var qid, text, value string
		var sortOrder int32
		if err := rows.Scan(&qid, &text, &sortOrder, &value); err != nil {
			return nil, err
		}
		out.QuestionsAnswers = append(out.QuestionsAnswers, OrderRequirementsQuestionAnswer{
			Question: &OrderRequirementsQuestion{QuestionID: qid, Text: text, Type: "text", Required: true, SortOrder: sortOrder},
			Answer:   &OrderRequirementsAnswer{Value: value},
		})
	}
	var message struct {
		Message   string    `db:"message"`
		CreatedAt time.Time `db:"created_at"`
		UpdatedAt time.Time `db:"updated_at"`
	}
	if err := h.db.GetContext(ctx, &message, `
		SELECT message, created_at, updated_at
		FROM order_buyer_messages
		WHERE order_id=$1
	`, req.OrderID); err == nil {
		out.CustomerMessage = &OrderRequirementsCustomerMessage{
			Message: message.Message, CreatedAt: message.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: message.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return &out, nil
}

func (h *Handler) GetOrderDeliveryByID(ctx context.Context, req GetOrderDeliveryByIDRequest) (*GetOrderDeliveryByIDResult, error) {
	var delivery struct {
		DeliveryMessage string    `db:"delivery_message"`
		CreatedAt       time.Time `db:"created_at"`
	}
	if err := h.db.GetContext(ctx, &delivery, `SELECT delivery_message, created_at FROM order_deliveries WHERE order_id=$1 ORDER BY created_at DESC LIMIT 1`, req.OrderID); err != nil {
		return nil, err
	}
	rows, err := h.db.QueryxContext(ctx, `
		SELECT f.file_id, f.sort_order, f.created_at
		FROM order_delivery_files f
		WHERE f.order_id=$1
		ORDER BY sort_order, file_id
	`, req.OrderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make([]OrderDeliveryFile, 0)
	for rows.Next() {
		var fileID string
		var sortOrder int32
		var createdAt time.Time
		if err := rows.Scan(&fileID, &sortOrder, &createdAt); err != nil {
			return nil, err
		}
		files = append(files, OrderDeliveryFile{FileID: fileID, SortOrder: sortOrder, CreatedAt: createdAt.UTC().Format(time.RFC3339Nano)})
	}
	return &GetOrderDeliveryByIDResult{
		OrderDelivery:      &OrderDelivery{DeliveryMessage: delivery.DeliveryMessage, CreatedAt: delivery.CreatedAt.UTC().Format(time.RFC3339Nano)},
		OrderDeliveryFiles: files,
	}, nil
}

func (h *Handler) loadCreateOrderResult(ctx context.Context, orderID string) (CreateOrderResult, error) {
	type orderRow struct {
		SagaID    string    `db:"saga_id"`
		GigID     string    `db:"gig_id"`
		PackageID string    `db:"package_id"`
		Status    string    `db:"status"`
		CreatedAt time.Time `db:"created_at"`
	}
	var order orderRow
	if err := h.db.GetContext(ctx, &order, `
		SELECT saga_id, gig_id, package_id, status, created_at
		FROM orders
		WHERE order_id=$1
	`, orderID); err != nil {
		return CreateOrderResult{}, err
	}
	gig, err := h.loadGig(ctx, order.GigID, "", true)
	if err != nil {
		return CreateOrderResult{}, err
	}
	var pkg GigPackage
	for _, candidate := range gig.Packages {
		if candidate.ID == order.PackageID {
			pkg = candidate
			break
		}
	}
	questions := make([]OrderQuestion, 0, len(gig.Questions))
	for _, q := range gig.Questions {
		questions = append(questions, OrderQuestion{
			ID:        q.ID,
			Text:      q.Content,
			Type:      "text",
			Required:  true,
			SortOrder: q.SortOrder,
		})
	}
	return CreateOrderResult{
		SagaID:      order.SagaID,
		OrderID:     orderID,
		Status:      order.Status,
		CheckoutURL: "",
		Snapshot: &OrderSnapshot{
			GigID:              gig.GigID,
			PackageID:          pkg.ID,
			SellerUserID:       gig.FreelancerID,
			GigTitle:           gig.Title,
			PackageTitle:       pkg.Tier,
			PackageDescription: pkg.Description,
			PriceCents:         pkg.PriceCents,
			Currency:           gig.Currency,
			DeliveryDays:       pkg.DeliveryDays,
			RevisionCount:      revisionCountForPackage(pkg),
			Questions:          nil,
		},
		Questions: questions,
	}, nil
}

func revisionCountForPackage(pkg GigPackage) int32 {
	if pkg.SortOrder > 0 {
		return pkg.SortOrder
	}
	return 1
}

func (h *Handler) CreateReview(ctx *fiber.Ctx) error {
	var req CreateReviewRequest
	if err := ctx.BodyParser(&req); err != nil && err.Error() != "EOF" {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.OrderID = ctx.Params("order_id")
	userID, _, _, err := h.currentUser(ctx)
	if err != nil {
		return ctx.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	content := strings.TrimSpace(req.Content)
	if content == "" || req.Rating < 1 || req.Rating > 5 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid review content"})
	}
	order, err := h.reviews.LoadOrderOwnership(ctx.Context(), req.OrderID)
	if err != nil {
		h.log.Error("load review order ownership failed", logging.Err(err), logging.String("order_id", req.OrderID))
		return ctx.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "order not found"})
	}
	if order.BuyerID != userID {
		return ctx.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
	}
	if order.Status != "completed" {
		return ctx.Status(fiber.StatusPreconditionFailed).JSON(fiber.Map{"error": "order is not completed"})
	}
	if h.ids == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "numeric identity store unavailable"})
	}
	reviewNumericID, _, err := h.ids.CreateIdentity(ctx.UserContext(), "review")
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to allocate review ID"})
	}
	reviewID := strconv.FormatInt(reviewNumericID, 10)
	now := time.Now().UTC()
	err = h.reviews.Create(ctx.Context(), persistence.ReviewRecord{ReviewID: reviewID, OrderID: req.OrderID, GigID: order.GigID, BuyerID: order.BuyerID, BuyerUsername: order.BuyerUsername, SellerUserID: order.SellerUserID, Content: content, Rating: int(req.Rating), SellerUsername: order.SellerUsername, CreatedAt: now})
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to create review"})
	}
	return ctx.Status(fiber.StatusCreated).JSON(CreateReviewResult{
		ReviewID:  reviewID,
		OrderID:   req.OrderID,
		GigID:     order.GigID,
		BuyerID:   order.BuyerID,
		Content:   content,
		Rating:    req.Rating,
		CreatedAt: now.UTC().Format(time.RFC3339Nano),
	})
}
