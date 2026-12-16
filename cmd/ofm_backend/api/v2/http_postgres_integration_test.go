//go:build integration

package v2

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/gofiber/fiber/v2"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	commonjwt "github.com/ofm-microservices/ofm-common/pkg/jwt"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	paymentservice "ofm_backend/cmd/ofm_backend/api/payment/service"
	"ofm_backend/internal/persistence"
)

type integrationPaymentService struct{}

func (integrationPaymentService) CreateCheckoutSession(context.Context, paymentservice.CreateCheckoutSessionCommand) (*paymentservice.CreateCheckoutSessionResult, error) {
	return &paymentservice.CreateCheckoutSessionResult{PaymentIntentID: "pi_integration", CheckoutURL: "https://checkout.integration.test/session", Status: "pending"}, nil
}

func (integrationPaymentService) StartFreelancerOnboarding(ctx context.Context, cmd paymentservice.StartFreelancerOnboardingCommand) (*paymentservice.StartFreelancerOnboardingResult, error) {
	return &paymentservice.StartFreelancerOnboardingResult{UserID: cmd.UserID, StripeAccountID: "acct_integration", OnboardingURL: "https://connect.integration.test/onboarding", Status: "pending", OccurredAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}

func (integrationPaymentService) HandlePaymentWebhook(context.Context, []byte, string) error {
	return nil
}
func (integrationPaymentService) SettleFakePayment(context.Context, paymentservice.SettleFakePaymentCommand) error {
	return nil
}
func (integrationPaymentService) HandleConnectWebhook(context.Context, []byte, string) error {
	return nil
}
func (integrationPaymentService) GetConnectStatus(context.Context, string) (*paymentservice.GetConnectStatusResult, error) {
	return &paymentservice.GetConnectStatusResult{Status: "completed"}, nil
}

func TestMonolithV2SearchHTTPWithPostgresContainer(t *testing.T) {
	testcontainers.SkipIfProviderIsNotHealthy(t)
	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "postgres:16-alpine", ExposedPorts: []string{"5432/tcp"},
			Env:        map[string]string{"POSTGRES_USER": "test", "POSTGRES_PASSWORD": "test", "POSTGRES_DB": "test"},
			WaitingFor: wait.ForListeningPort("5432/tcp"),
		}, Started: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer container.Terminate(ctx)
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlx.ConnectContext(ctx, "pgx", fmt.Sprintf("postgres://test:test@%s:%s/test?sslmode=disable", host, port.Port()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	minio, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: testcontainers.ContainerRequest{
		Image: "minio/minio:latest", ExposedPorts: []string{"9000/tcp"},
		Env: map[string]string{"MINIO_ROOT_USER": "integration", "MINIO_ROOT_PASSWORD": "integration-secret"},
		Cmd: []string{"server", "/data"}, WaitingFor: wait.ForListeningPort("9000/tcp"),
	}, Started: true})
	if err != nil {
		t.Fatal(err)
	}
	defer minio.Terminate(ctx)
	minioHost, err := minio.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	minioPort, err := minio.MappedPort(ctx, "9000")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + minioHost + ":" + minioPort.Port()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion("us-east-1"), awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("integration", "integration-secret", "")))
	if err != nil {
		t.Fatal(err)
	}
	s3Client := awss3.NewFromConfig(awsCfg, func(options *awss3.Options) { options.BaseEndpoint = &endpoint; options.UsePathStyle = true })
	if _, err := s3Client.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String("ofm-s3-bucket")}); err != nil {
		t.Fatal(err)
	}
	applyV2IntegrationMigrations(t, db)
	assertProjectedServiceSchema(t, db)
	if _, err := db.ExecContext(ctx, `INSERT INTO users (user_id,username,email) VALUES ('00000000-0000-0000-0000-000000000002','fixture-seller','seller@example.test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO categories (category_id,name) VALUES (1,'Fixture category')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency) VALUES ('00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000002','fixture-00000000-0000-0000-0000-000000000001','published','Fixture gig','search fixture','USD')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency) VALUES ('019e706c-616e-7473-9c1a-838c33b75013','00000000-0000-0000-0000-000000000002','fixture-v7-019e706c-616e-7473-9c1a-838c33b75013','published','Fixture v7 gig','search fixture','USD')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO packages (package_id,gig_id,tier,description,delivery_days,price_cents) VALUES ('00000000-0000-0000-0000-000000000003','00000000-0000-0000-0000-000000000001','basic','basic package',3,1200)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO orders (order_id,saga_id,buyer_id,seller_user_id,gig_id,package_id,status) VALUES ('00000000-0000-0000-0000-000000000004','00000000-0000-0000-0000-000000000014','00000000-0000-0000-0000-000000000002','00000000-0000-0000-0000-000000000002','00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000003','requirements_pending')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO service_questions (question_id,gig_id,content,sort_order) VALUES ('00000000-0000-0000-0000-000000000005','00000000-0000-0000-0000-000000000001','What do you need?',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO order_deliveries (order_id,seller_id,delivery_message) VALUES ('00000000-0000-0000-0000-000000000004','00000000-0000-0000-0000-000000000002','Here is your delivery')`); err != nil {
		t.Fatal(err)
	}

	handler := NewHandlerWithStore(persistence.New(db), integrationPaymentService{}, nil, s3Client)
	if _, err := handler.GetOrderPreviewByID(ctx, GetOrderPreviewByIDRequest{OrderID: "00000000-0000-0000-0000-000000000004", UserID: "00000000-0000-0000-0000-000000000002"}); err != nil {
		t.Fatalf("order preview query: %v", err)
	}
	if _, err := handler.GetOrderRequirementsByID(ctx, GetOrderRequirementsByIDRequest{OrderID: "00000000-0000-0000-0000-000000000004", UserID: "00000000-0000-0000-0000-000000000002"}); err != nil {
		t.Fatalf("order requirements query: %v", err)
	}
	if _, err := handler.GetOrderDeliveryByID(ctx, GetOrderDeliveryByIDRequest{OrderID: "00000000-0000-0000-0000-000000000004", UserID: "00000000-0000-0000-0000-000000000002"}); err != nil {
		t.Fatalf("order delivery query: %v", err)
	}
	if _, _, _, err := handler.searchServices(ctx, searchRequest{Query: "fixture", Sort: 0, Order: 0}); err != nil {
		t.Fatalf("handler search service: %v", err)
	}
	app := fiber.New()
	RegisterRoutes(app.Group("/api/v2"), handler)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(listener) }()
	defer app.Shutdown()
	t.Setenv("JWT_SECRET", "integration-jwt-secret")
	signer, err := commonjwt.NewSigner(commonjwt.Config{Secret: "integration-jwt-secret"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(commonjwt.Claims{Subject: "00000000-0000-0000-0000-000000000002", Username: "fixture-seller", Roles: []string{"user"}, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	onboardingReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/freelancer/onboarding/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	onboardingReq.Header.Set("Authorization", "Bearer "+token)
	onboardingResp, err := http.DefaultClient.Do(onboardingReq)
	if err != nil {
		t.Fatal(err)
	}
	onboardingBody, err := io.ReadAll(onboardingResp.Body)
	onboardingResp.Body.Close()
	if onboardingResp.StatusCode != http.StatusOK {
		t.Fatalf("onboarding status = %d body=%s", onboardingResp.StatusCode, onboardingBody)
	}
	var onboardingResult map[string]any
	if err := json.Unmarshal(onboardingBody, &onboardingResult); err != nil || onboardingResult["user_id"] == nil || onboardingResult["onboarding_url"] == nil {
		t.Fatalf("unexpected onboarding response: %s", onboardingBody)
	}
	if _, exists := onboardingResult["occurred_at"]; exists {
		t.Fatalf("onboarding response contains non-gateway field occurred_at: %s", onboardingBody)
	}
	draftReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/gigs/drafts", nil)
	if err != nil {
		t.Fatal(err)
	}
	draftReq.Header.Set("Authorization", "Bearer "+token)
	draftResp, err := http.DefaultClient.Do(draftReq)
	if err != nil {
		t.Fatal(err)
	}
	draftBody, err := io.ReadAll(draftResp.Body)
	draftResp.Body.Close()
	if draftResp.StatusCode != http.StatusAccepted {
		t.Fatalf("create draft status = %d body=%s", draftResp.StatusCode, draftBody)
	}
	var draft Gig
	if err := json.Unmarshal(draftBody, &draft); err != nil {
		t.Fatal(err)
	}
	if draft.GigID == "" {
		var createdID string
		if err := db.GetContext(ctx, &createdID, `SELECT gig_id::text FROM services WHERE seller_user_id=$1 ORDER BY created_at DESC LIMIT 1`, "00000000-0000-0000-0000-000000000002"); err != nil {
			t.Fatal(err)
		}
		if _, err := handler.loadGig(ctx, createdID, "", true); err != nil {
			t.Fatalf("load created gig %s: %v", createdID, err)
		}
	}
	orderBeforePackagesBody := []byte(`{"gig_id":"` + draft.GigID + `","package_id":"00000000-0000-0000-0000-000000000099"}`)
	orderBeforePackagesReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/start", bytes.NewReader(orderBeforePackagesBody))
	if err != nil {
		t.Fatal(err)
	}
	orderBeforePackagesReq.Header.Set("Authorization", "Bearer "+token)
	orderBeforePackagesReq.Header.Set("Content-Type", "application/json")
	orderBeforePackagesResp, err := http.DefaultClient.Do(orderBeforePackagesReq)
	if err != nil {
		t.Fatal(err)
	}
	orderBeforePackagesBodyResult, _ := io.ReadAll(orderBeforePackagesResp.Body)
	orderBeforePackagesResp.Body.Close()
	if orderBeforePackagesResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("order start before the package projection is ready returned %d, want %d: %s", orderBeforePackagesResp.StatusCode, http.StatusServiceUnavailable, orderBeforePackagesBodyResult)
	}
	draftReadReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v2/gigs/"+draft.GigID+"/draft", nil)
	if err != nil {
		t.Fatal(err)
	}
	draftReadReq.Header.Set("Authorization", "Bearer "+token)
	draftReadResp, err := http.DefaultClient.Do(draftReadReq)
	if err != nil {
		t.Fatal(err)
	}
	draftReadResp.Body.Close()
	if draftReadResp.StatusCode != http.StatusOK {
		t.Fatalf("get gig draft status = %d", draftReadResp.StatusCode)
	}
	updateBody := []byte(`{"gig_id":"` + draft.GigID + `","title":"Updated fixture title","short_info":"Updated short info","description":"Updated description","currency":"USD","category_id":1}`)
	updateReq, err := http.NewRequest(http.MethodPatch, "http://"+listener.Addr().String()+"/api/v2/gigs/"+draft.GigID+"/basic-info", bytes.NewReader(updateBody))
	if err != nil {
		t.Fatal(err)
	}
	updateReq.Header.Set("Authorization", "Bearer "+token)
	updateReq.Header.Set("Content-Type", "application/json")
	updateResp, err := http.DefaultClient.Do(updateReq)
	if err != nil {
		t.Fatal(err)
	}
	updateResp.Body.Close()
	if updateResp.StatusCode != http.StatusOK {
		t.Fatalf("update gig status = %d gig_id=%q", updateResp.StatusCode, draft.GigID)
	}
	var draftCount int
	if err := db.GetContext(ctx, &draftCount, `SELECT COUNT(*) FROM services WHERE seller_user_id=$1 AND status='draft'`, "00000000-0000-0000-0000-000000000002"); err != nil {
		t.Fatal(err)
	}
	if draftCount != 1 {
		t.Fatalf("expected one projected draft, got %d", draftCount)
	}
	var title string
	if err := db.GetContext(ctx, &title, `SELECT title FROM services WHERE gig_id=$1`, draft.GigID); err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(title, "Updated fixture title") {
		t.Fatalf("unexpected updated title %q", title)
	}
	packagesBody := []byte(`{"gig_id":"` + draft.GigID + `","packages":[{"id":"00000000-0000-0000-0000-000000000006","tier":"standard","description":"standard package","delivery_days":5,"price_cents":2500,"sort_order":1}]}`)
	packagesReq, err := http.NewRequest(http.MethodPut, "http://"+listener.Addr().String()+"/api/v2/gigs/"+draft.GigID+"/packages", bytes.NewReader(packagesBody))
	if err != nil {
		t.Fatal(err)
	}
	packagesReq.Header.Set("Authorization", "Bearer "+token)
	packagesReq.Header.Set("Content-Type", "application/json")
	packagesResp, err := http.DefaultClient.Do(packagesReq)
	if err != nil {
		t.Fatal(err)
	}
	packagesResp.Body.Close()
	if packagesResp.StatusCode != http.StatusOK {
		t.Fatalf("replace packages status = %d", packagesResp.StatusCode)
	}
	var packageCount int
	if err := db.GetContext(ctx, &packageCount, `SELECT COUNT(*) FROM packages WHERE gig_id=$1`, draft.GigID); err != nil {
		t.Fatal(err)
	}
	if packageCount != 1 {
		t.Fatalf("expected one replaced package, got %d", packageCount)
	}
	questionsBody := []byte(`{"gig_id":"` + draft.GigID + `","questions":[{"id":"00000000-0000-0000-0000-000000000007","content":"What is your preferred format?","sort_order":1}]}`)
	questionsReq, err := http.NewRequest(http.MethodPut, "http://"+listener.Addr().String()+"/api/v2/gigs/"+draft.GigID+"/requirements", bytes.NewReader(questionsBody))
	if err != nil {
		t.Fatal(err)
	}
	questionsReq.Header.Set("Authorization", "Bearer "+token)
	questionsReq.Header.Set("Content-Type", "application/json")
	questionsResp, err := http.DefaultClient.Do(questionsReq)
	if err != nil {
		t.Fatal(err)
	}
	questionsResp.Body.Close()
	if questionsResp.StatusCode != http.StatusOK {
		t.Fatalf("replace questions status = %d", questionsResp.StatusCode)
	}
	var questionCount int
	if err := db.GetContext(ctx, &questionCount, `SELECT COUNT(*) FROM service_questions WHERE gig_id=$1`, draft.GigID); err != nil {
		t.Fatal(err)
	}
	if questionCount != 1 {
		t.Fatalf("expected one replaced question, got %d", questionCount)
	}
	mediaBody := []byte(`{"gig_id":"` + draft.GigID + `","files":[{"filename":"fixture-image.png","content_type":"image/png","data":"ZmlsZQ=="}]}`)
	mediaReq, err := http.NewRequest(http.MethodPut, "http://"+listener.Addr().String()+"/api/v2/gigs/"+draft.GigID+"/media", bytes.NewReader(mediaBody))
	if err != nil {
		t.Fatal(err)
	}
	mediaReq.Header.Set("Authorization", "Bearer "+token)
	mediaReq.Header.Set("Content-Type", "application/json")
	mediaResp, err := http.DefaultClient.Do(mediaReq)
	if err != nil {
		t.Fatal(err)
	}
	mediaResp.Body.Close()
	if mediaResp.StatusCode != http.StatusOK {
		t.Fatalf("replace gig media status = %d", mediaResp.StatusCode)
	}
	var mediaCount int
	if err := db.GetContext(ctx, &mediaCount, `SELECT COUNT(*) FROM services_files WHERE gig_id=$1`, draft.GigID); err != nil {
		t.Fatal(err)
	}
	if mediaCount != 1 {
		t.Fatalf("expected one gig media row, got %d", mediaCount)
	}
	publishReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/gigs/"+draft.GigID+"/publish", bytes.NewReader([]byte(`{"slug":"fixture-draft"}`)))
	if err != nil {
		t.Fatal(err)
	}
	publishReq.Header.Set("Authorization", "Bearer "+token)
	publishReq.Header.Set("Content-Type", "application/json")
	publishResp, err := http.DefaultClient.Do(publishReq)
	if err != nil {
		t.Fatal(err)
	}
	publishResp.Body.Close()
	if publishResp.StatusCode != http.StatusAccepted {
		t.Fatalf("publish gig status = %d", publishResp.StatusCode)
	}
	var gigStatus string
	if err := db.GetContext(ctx, &gigStatus, `SELECT status FROM services WHERE gig_id=$1`, draft.GigID); err != nil {
		t.Fatal(err)
	}
	if gigStatus != "published" {
		t.Fatalf("expected published gig, got %q", gigStatus)
	}
	if _, err := handler.listGigPreviews(ctx, "00000000-0000-0000-0000-000000000002", "", "created_at", "desc", 1, 10); err != nil {
		t.Fatalf("list gig previews query: %v", err)
	}
	myGigsReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/gigs", nil)
	if err != nil {
		t.Fatal(err)
	}
	myGigsReq.Header.Set("Authorization", "Bearer "+token)
	myGigsResp, err := http.DefaultClient.Do(myGigsReq)
	if err != nil {
		t.Fatal(err)
	}
	myGigsBody, _ := io.ReadAll(myGigsResp.Body)
	myGigsResp.Body.Close()
	if myGigsResp.StatusCode != http.StatusOK {
		t.Fatalf("my gigs status = %d body=%s", myGigsResp.StatusCode, myGigsBody)
	}
	var myGigs GigPreviewPage
	if err := json.Unmarshal(myGigsBody, &myGigs); err != nil || myGigs.Items == nil {
		t.Fatalf("unexpected my gigs response: %s", myGigsBody)
	}
	publicGigResp, err := http.Get("http://" + listener.Addr().String() + "/api/v2/users/fixture-seller/gigs/fixture-v7-019e706c-616e-7473-9c1a-838c33b75013")
	if err != nil {
		t.Fatal(err)
	}
	publicGigBody, _ := io.ReadAll(publicGigResp.Body)
	publicGigResp.Body.Close()
	if publicGigResp.StatusCode != http.StatusOK {
		t.Fatalf("public gig status = %d body=%s", publicGigResp.StatusCode, publicGigBody)
	}
	var publicGig Gig
	if err := json.Unmarshal(publicGigBody, &publicGig); err != nil || publicGig.GigID == "" || publicGig.Packages == nil || publicGig.Questions == nil || publicGig.Media == nil {
		t.Fatalf("unexpected public gig response: %s", publicGigBody)
	}
	profileResp, err := http.Get("http://" + listener.Addr().String() + "/api/v2/users/fixture-seller")
	if err != nil {
		t.Fatal(err)
	}
	profileResp.Body.Close()
	if profileResp.StatusCode != http.StatusOK {
		t.Fatalf("public profile status = %d", profileResp.StatusCode)
	}
	meReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v2/auth/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	meReq.Header.Set("Authorization", "Bearer "+token)
	meResp, err := http.DefaultClient.Do(meReq)
	if err != nil {
		t.Fatal(err)
	}
	meResp.Body.Close()
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated me status = %d", meResp.StatusCode)
	}
	orderBody := []byte(`{"gig_id":"00000000-0000-0000-0000-000000000001","package_id":"00000000-0000-0000-0000-000000000003","buyer_email":"seller@example.test","idempotency_key":"integration-order-1","realtime_connection_id":"integration"}`)
	orderReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/start", bytes.NewReader(orderBody))
	if err != nil {
		t.Fatal(err)
	}
	orderReq.Header.Set("Authorization", "Bearer "+token)
	orderReq.Header.Set("Content-Type", "application/json")
	orderReq.Header.Set("X-Command-ID", "integration-order-start")
	orderReq.Header.Set("X-Test-Run-ID", "integration-run")
	orderResp, err := http.DefaultClient.Do(orderReq)
	if err != nil {
		t.Fatal(err)
	}
	orderResponseBody, _ := io.ReadAll(orderResp.Body)
	orderResp.Body.Close()
	if orderResp.StatusCode != http.StatusCreated {
		t.Fatalf("create order status = %d body=%s", orderResp.StatusCode, orderResponseBody)
	}
	var createdOrder CreateOrderResult
	if err := json.Unmarshal(orderResponseBody, &createdOrder); err != nil {
		t.Fatal(err)
	}
	var orderCount int
	if err := db.GetContext(ctx, &orderCount, `SELECT COUNT(*) FROM orders WHERE idempotency_key=$1`, "integration-order-1"); err != nil {
		t.Fatal(err)
	}
	if orderCount != 1 || createdOrder.SagaID == "" || createdOrder.OrderID == "" || createdOrder.Status == "" || createdOrder.Snapshot == nil || createdOrder.Questions == nil {
		t.Fatalf("unexpected created order: count=%d response=%#v", orderCount, createdOrder)
	}
	var snapshotCount, questionSnapshotCount int
	if err := db.GetContext(ctx, &snapshotCount, `SELECT COUNT(*) FROM order_gig_snapshot WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if err := db.GetContext(ctx, &questionSnapshotCount, `SELECT COUNT(*) FROM order_question_snapshots WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if snapshotCount != 1 || questionSnapshotCount != 1 {
		t.Fatalf("order snapshots were not persisted: gig=%d questions=%d", snapshotCount, questionSnapshotCount)
	}
	var chatNotifications int
	if err := db.GetContext(ctx, &chatNotifications, `SELECT COUNT(*) FROM migration_realtime_outbox WHERE aggregate_type='chat' AND aggregate_id=$1 AND payload->>'test_run_id'='integration-run' AND payload->>'type'='chat.created'`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if chatNotifications != 2 {
		t.Fatalf("fallback order chat should notify both participants in the committed transaction, got %d notifications", chatNotifications)
	}
	confirmReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/confirm", bytes.NewReader([]byte(`{"order_id":"`+createdOrder.OrderID+`"}`)))
	if err != nil {
		t.Fatal(err)
	}
	confirmReq.Header.Set("Authorization", "Bearer "+token)
	confirmReq.Header.Set("Content-Type", "application/json")
	confirmResp, err := http.DefaultClient.Do(confirmReq)
	if err != nil {
		t.Fatal(err)
	}
	confirmResponseBody, _ := io.ReadAll(confirmResp.Body)
	confirmResp.Body.Close()
	if confirmResp.StatusCode != http.StatusOK {
		t.Fatalf("confirm order status = %d body=%s", confirmResp.StatusCode, confirmResponseBody)
	}
	var confirmed ConfirmOrderResult
	if err := json.Unmarshal(confirmResponseBody, &confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed.PaymentID != "pi_integration" || confirmed.CheckoutURL == "" || confirmed.Status != "payment_pending" {
		t.Fatalf("unexpected confirm result: %#v", confirmed)
	}
	var checkoutURL string
	if err := db.GetContext(ctx, &checkoutURL, `SELECT checkout_url FROM order_checkout_sessions WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if checkoutURL != confirmed.CheckoutURL {
		t.Fatalf("checkout projection mismatch: db=%q response=%q", checkoutURL, confirmed.CheckoutURL)
	}
	retryReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/start", bytes.NewReader(orderBody))
	if err != nil {
		t.Fatal(err)
	}
	retryReq.Header.Set("Authorization", "Bearer "+token)
	retryReq.Header.Set("Content-Type", "application/json")
	retryResp, err := http.DefaultClient.Do(retryReq)
	if err != nil {
		t.Fatal(err)
	}
	retryResp.Body.Close()
	if retryResp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent retry status = %d", retryResp.StatusCode)
	}
	if err := db.GetContext(ctx, &orderCount, `SELECT COUNT(*) FROM orders WHERE idempotency_key=$1`, "integration-order-1"); err != nil {
		t.Fatal(err)
	}
	if orderCount != 1 {
		t.Fatalf("idempotent retry duplicated order: %d", orderCount)
	}
	for _, path := range []string{
		"/api/v2/users/fixture-seller/orders/" + createdOrder.OrderID,
		"/api/v2/users/fixture-seller/orders/" + createdOrder.OrderID + "/requirements",
	} {
		readReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		readReq.Header.Set("Authorization", "Bearer "+token)
		readResp, err := http.DefaultClient.Do(readReq)
		if err != nil {
			t.Fatal(err)
		}
		readBody, err := io.ReadAll(readResp.Body)
		readResp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if readResp.StatusCode != http.StatusOK {
			t.Fatalf("authenticated read %s status = %d body=%s", path, readResp.StatusCode, readBody)
		}
		if strings.HasSuffix(path, "/requirements") {
			var requirements GetOrderRequirementsByIDResult
			if err := json.Unmarshal(readBody, &requirements); err != nil || requirements.QuestionsAnswers == nil {
				t.Fatalf("unexpected requirements response: %s", readBody)
			}
		} else {
			var preview GetOrderPreviewByIDResult
			if err := json.Unmarshal(readBody, &preview); err != nil || preview.Order == nil || preview.Gig == nil {
				t.Fatalf("unexpected order preview response: %s", readBody)
			}
		}
	}
	answersBody := []byte(`{"order_id":"` + createdOrder.OrderID + `","answers":[{"question_id":"00000000-0000-0000-0000-000000000007","value":"PDF"}]}`)
	answersReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/requirements", bytes.NewReader(answersBody))
	if err != nil {
		t.Fatal(err)
	}
	answersReq.Header.Set("Authorization", "Bearer "+token)
	answersReq.Header.Set("Content-Type", "application/json")
	answersResp, err := http.DefaultClient.Do(answersReq)
	if err != nil {
		t.Fatal(err)
	}
	answersResp.Body.Close()
	if answersResp.StatusCode != http.StatusOK {
		t.Fatalf("submit requirements status = %d", answersResp.StatusCode)
	}
	var answerCount int
	if err := db.GetContext(ctx, &answerCount, `SELECT COUNT(*) FROM order_requirement_answers WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if answerCount != 1 {
		t.Fatalf("expected one order requirement answer, got %d", answerCount)
	}
	messageBody := []byte(`{"order_id":"` + createdOrder.OrderID + `","message":"Please review the requirements"}`)
	messageReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/message", bytes.NewReader(messageBody))
	if err != nil {
		t.Fatal(err)
	}
	messageReq.Header.Set("Authorization", "Bearer "+token)
	messageReq.Header.Set("Content-Type", "application/json")
	messageResp, err := http.DefaultClient.Do(messageReq)
	if err != nil {
		t.Fatal(err)
	}
	messageResp.Body.Close()
	if messageResp.StatusCode != http.StatusOK {
		t.Fatalf("submit message status = %d", messageResp.StatusCode)
	}
	var messageCount int
	if err := db.GetContext(ctx, &messageCount, `SELECT COUNT(*) FROM order_buyer_messages WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if messageCount != 1 {
		t.Fatalf("expected one order buyer message, got %d", messageCount)
	}
	postMessageRequirementsReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/requirements", nil)
	if err != nil {
		t.Fatal(err)
	}
	postMessageRequirementsReq.Header.Set("Authorization", "Bearer "+token)
	postMessageRequirementsResp, err := http.DefaultClient.Do(postMessageRequirementsReq)
	if err != nil {
		t.Fatal(err)
	}
	postMessageRequirementsBody, _ := io.ReadAll(postMessageRequirementsResp.Body)
	postMessageRequirementsResp.Body.Close()
	var postMessageRequirements GetOrderRequirementsByIDResult
	if postMessageRequirementsResp.StatusCode != http.StatusOK || json.Unmarshal(postMessageRequirementsBody, &postMessageRequirements) != nil || postMessageRequirements.CustomerMessage == nil || postMessageRequirements.CustomerMessage.Message == "" {
		t.Fatalf("requirements customer_message mismatch: status=%d body=%s", postMessageRequirementsResp.StatusCode, postMessageRequirementsBody)
	}
	// Payment confirmation is an external Stripe boundary; seed its canonical
	// confirmed state here so this test isolates the delivery transaction.
	if _, err := db.ExecContext(ctx, `UPDATE orders SET status='confirmed' WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	deliverBody := []byte(`{"order_id":"` + createdOrder.OrderID + `","seller_id":"00000000-0000-0000-0000-000000000002","delivery_message":"Final delivery","attachment_ids":[]}`)
	deliverReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/deliver", bytes.NewReader(deliverBody))
	if err != nil {
		t.Fatal(err)
	}
	deliverReq.Header.Set("Authorization", "Bearer "+token)
	deliverReq.Header.Set("Content-Type", "application/json")
	deliverResp, err := http.DefaultClient.Do(deliverReq)
	if err != nil {
		t.Fatal(err)
	}
	deliverBodyResponse, _ := io.ReadAll(deliverResp.Body)
	deliverResp.Body.Close()
	if deliverResp.StatusCode != http.StatusOK {
		t.Fatalf("deliver order status = %d body=%s", deliverResp.StatusCode, deliverBodyResponse)
	}
	var delivered DeliverOrderResult
	if err := json.Unmarshal(deliverBodyResponse, &delivered); err != nil {
		t.Fatal(err)
	}
	if delivered.OrderID != createdOrder.OrderID || delivered.Status == "" || delivered.CurrentStep == "" {
		t.Fatalf("unexpected delivery result: %#v", delivered)
	}
	var deliveryCount int
	if err := db.GetContext(ctx, &deliveryCount, `SELECT COUNT(*) FROM order_deliveries WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if deliveryCount != 1 {
		t.Fatalf("expected one order delivery, got %d", deliveryCount)
	}
	deliveryReadReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/delivery", nil)
	if err != nil {
		t.Fatal(err)
	}
	deliveryReadReq.Header.Set("Authorization", "Bearer "+token)
	deliveryReadResp, err := http.DefaultClient.Do(deliveryReadReq)
	if err != nil {
		t.Fatal(err)
	}
	deliveryReadBody, err := io.ReadAll(deliveryReadResp.Body)
	deliveryReadResp.Body.Close()
	if deliveryReadResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated delivery read status = %d body=%s", deliveryReadResp.StatusCode, deliveryReadBody)
	}
	var deliveryResult GetOrderDeliveryByIDResult
	if err := json.Unmarshal(deliveryReadBody, &deliveryResult); err != nil || deliveryResult.OrderDelivery == nil || deliveryResult.OrderDeliveryFiles == nil {
		t.Fatalf("unexpected delivery response: %s", deliveryReadBody)
	}
	chatBody := []byte(`{"order_id":"` + createdOrder.OrderID + `","text":"Delivery received","attachment_ids":[]}`)
	chatReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/chat/messages", bytes.NewReader(chatBody))
	if err != nil {
		t.Fatal(err)
	}
	chatReq.Header.Set("Authorization", "Bearer "+token)
	chatReq.Header.Set("Content-Type", "application/json")
	chatResp, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatal(err)
	}
	chatResponseBody, _ := io.ReadAll(chatResp.Body)
	chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusCreated {
		t.Fatalf("create chat message status = %d body=%s", chatResp.StatusCode, chatResponseBody)
	}
	var chatMessageCount int
	if err := db.GetContext(ctx, &chatMessageCount, `SELECT COUNT(*) FROM chat_messages_by_order WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if chatMessageCount != 1 {
		t.Fatalf("expected one chat message, got %d", chatMessageCount)
	}
	chatReadReq, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/chat?limit=50", nil)
	if err != nil {
		t.Fatal(err)
	}
	chatReadReq.Header.Set("Authorization", "Bearer "+token)
	chatReadResp, err := http.DefaultClient.Do(chatReadReq)
	if err != nil {
		t.Fatal(err)
	}
	chatReadBody, err := io.ReadAll(chatReadResp.Body)
	chatReadResp.Body.Close()
	if chatReadResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated chat read status = %d body=%s", chatReadResp.StatusCode, chatReadBody)
	}
	var chatResult GetOrderChatResult
	if err := json.Unmarshal(chatReadBody, &chatResult); err != nil || chatResult.OrderID != createdOrder.OrderID || chatResult.Messages == nil {
		t.Fatalf("unexpected chat response: %s", chatReadBody)
	}
	attachmentReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/chat/attachments/upload-url", bytes.NewReader([]byte(`{"filename":"fixture.txt","content_type":"text/plain","size_bytes":12}`)))
	if err != nil {
		t.Fatal(err)
	}
	attachmentReq.Header.Set("Authorization", "Bearer "+token)
	attachmentReq.Header.Set("Content-Type", "application/json")
	attachmentResp, err := http.DefaultClient.Do(attachmentReq)
	if err != nil {
		t.Fatal(err)
	}
	attachmentResponseBody, _ := io.ReadAll(attachmentResp.Body)
	attachmentResp.Body.Close()
	if attachmentResp.StatusCode != http.StatusCreated {
		t.Fatalf("attachment upload-url status = %d body=%s", attachmentResp.StatusCode, attachmentResponseBody)
	}
	var attachmentUpload CreateChatAttachmentUploadURLResult
	if err := json.Unmarshal(attachmentResponseBody, &attachmentUpload); err != nil {
		t.Fatal(err)
	}
	putReq, err := http.NewRequest(http.MethodPut, attachmentUpload.UploadURL, bytes.NewReader([]byte("hello world!")))
	if err != nil {
		t.Fatal(err)
	}
	putReq.Header.Set("Content-Type", "text/plain")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatal(err)
	}
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("attachment object upload status = %d", putResp.StatusCode)
	}
	completeReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/chat/attachments/complete", bytes.NewReader([]byte(`{"file_id":"`+attachmentUpload.FileID+`"}`)))
	if err != nil {
		t.Fatal(err)
	}
	completeReq.Header.Set("Authorization", "Bearer "+token)
	completeReq.Header.Set("Content-Type", "application/json")
	completeResp, err := http.DefaultClient.Do(completeReq)
	if err != nil {
		t.Fatal(err)
	}
	completeResponseBody, _ := io.ReadAll(completeResp.Body)
	completeResp.Body.Close()
	if completeResp.StatusCode != http.StatusOK {
		t.Fatalf("attachment complete status = %d body=%s", completeResp.StatusCode, completeResponseBody)
	}
	var chatMessageID string
	if err := db.GetContext(ctx, &chatMessageID, `SELECT message_id FROM chat_messages_by_order WHERE order_id=$1 LIMIT 1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	editChatBody := []byte(`{"order_id":"` + createdOrder.OrderID + `","message_id":"` + chatMessageID + `","text":"Updated delivery received"}`)
	editChatReq, err := http.NewRequest(http.MethodPatch, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/chat/messages/"+chatMessageID, bytes.NewReader(editChatBody))
	if err != nil {
		t.Fatal(err)
	}
	editChatReq.Header.Set("Authorization", "Bearer "+token)
	editChatReq.Header.Set("Content-Type", "application/json")
	editChatResp, err := http.DefaultClient.Do(editChatReq)
	if err != nil {
		t.Fatal(err)
	}
	editChatResp.Body.Close()
	if editChatResp.StatusCode != http.StatusOK {
		t.Fatalf("edit chat message status = %d", editChatResp.StatusCode)
	}
	var edited bool
	if err := db.GetContext(ctx, &edited, `SELECT edited FROM chat_messages_by_order WHERE order_id=$1 AND message_id=$2`, createdOrder.OrderID, chatMessageID); err != nil {
		t.Fatal(err)
	}
	if !edited {
		t.Fatal("expected chat message to be marked edited")
	}
	deleteChatReq, err := http.NewRequest(http.MethodDelete, "http://"+listener.Addr().String()+"/api/v2/users/fixture-seller/orders/"+createdOrder.OrderID+"/chat/messages/"+chatMessageID, nil)
	if err != nil {
		t.Fatal(err)
	}
	deleteChatReq.Header.Set("Authorization", "Bearer "+token)
	deleteChatResp, err := http.DefaultClient.Do(deleteChatReq)
	if err != nil {
		t.Fatal(err)
	}
	deleteChatResp.Body.Close()
	if deleteChatResp.StatusCode != http.StatusOK {
		t.Fatalf("delete chat message status = %d", deleteChatResp.StatusCode)
	}
	var deleted bool
	if err := db.GetContext(ctx, &deleted, `SELECT deleted FROM chat_messages_by_order WHERE order_id=$1 AND message_id=$2`, createdOrder.OrderID, chatMessageID); err != nil {
		t.Fatal(err)
	}
	if !deleted {
		t.Fatal("expected chat message to be marked deleted")
	}
	var orderStatus string
	revisionReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/request-revision", bytes.NewReader([]byte(`{"reason":"Please update the final file"}`)))
	if err != nil {
		t.Fatal(err)
	}
	revisionReq.Header.Set("Authorization", "Bearer "+token)
	revisionReq.Header.Set("Content-Type", "application/json")
	revisionResp, err := http.DefaultClient.Do(revisionReq)
	if err != nil {
		t.Fatal(err)
	}
	revisionResp.Body.Close()
	if revisionResp.StatusCode != http.StatusOK {
		t.Fatalf("request revision status = %d", revisionResp.StatusCode)
	}
	var revisionCount int
	if err := db.GetContext(ctx, &revisionCount, `SELECT COUNT(*) FROM order_revision_requests WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if revisionCount != 1 {
		t.Fatalf("expected persisted revision request, got %d", revisionCount)
	}
	if _, err := db.ExecContext(ctx, `UPDATE orders SET status='delivered' WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	disputeReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/dispute", bytes.NewReader([]byte(`{"reason":"The delivered result is not usable"}`)))
	if err != nil {
		t.Fatal(err)
	}
	disputeReq.Header.Set("Authorization", "Bearer "+token)
	disputeReq.Header.Set("Content-Type", "application/json")
	disputeResp, err := http.DefaultClient.Do(disputeReq)
	if err != nil {
		t.Fatal(err)
	}
	disputeResp.Body.Close()
	if disputeResp.StatusCode != http.StatusOK {
		t.Fatalf("open dispute status = %d", disputeResp.StatusCode)
	}
	var initiator string
	if err := db.GetContext(ctx, &initiator, `SELECT initiator_role FROM order_disputes WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if initiator != "buyer" {
		t.Fatalf("expected buyer dispute initiator, got %q", initiator)
	}
	adminToken, err := signer.Sign(commonjwt.Claims{Subject: "00000000-0000-0000-0000-000000000009", Username: "integration-admin", Roles: []string{"admin"}, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	resolveReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/dispute/resolve", bytes.NewReader([]byte(`{"freelancer_percentage":70,"customer_percentage":30,"reason":"Partial resolution"}`)))
	if err != nil {
		t.Fatal(err)
	}
	resolveReq.Header.Set("Authorization", "Bearer "+adminToken)
	resolveReq.Header.Set("Content-Type", "application/json")
	resolveResp, err := http.DefaultClient.Do(resolveReq)
	if err != nil {
		t.Fatal(err)
	}
	resolveResp.Body.Close()
	if resolveResp.StatusCode != http.StatusOK {
		t.Fatalf("resolve dispute status = %d", resolveResp.StatusCode)
	}
	if err := db.GetContext(ctx, &orderStatus, `SELECT status FROM orders WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if orderStatus != "dispute_resolved" {
		t.Fatalf("expected dispute_resolved order, got %q", orderStatus)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO users (user_id,username,email) VALUES ('00000000-0000-0000-0000-000000000008','fixture-buyer','buyer@example.test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE orders SET buyer_id=$1 WHERE order_id=$2`, "00000000-0000-0000-0000-000000000008", createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE orders SET status='delivered' WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	buyerToken, err := signer.Sign(commonjwt.Claims{Subject: "00000000-0000-0000-0000-000000000008", Username: "fixture-buyer", Roles: []string{"user"}, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	acceptReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/accept", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	acceptReq.Header.Set("Authorization", "Bearer "+buyerToken)
	acceptReq.Header.Set("Content-Type", "application/json")
	acceptResp, err := http.DefaultClient.Do(acceptReq)
	if err != nil {
		t.Fatal(err)
	}
	acceptResp.Body.Close()
	if acceptResp.StatusCode != http.StatusOK {
		t.Fatalf("accept order status = %d", acceptResp.StatusCode)
	}
	if err := db.GetContext(ctx, &orderStatus, `SELECT status FROM orders WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if orderStatus != "completed" {
		t.Fatalf("expected completed order, got %q", orderStatus)
	}
	if _, err := handler.reviews.LoadOrderOwnership(ctx, createdOrder.OrderID); err != nil {
		t.Fatalf("load review order ownership: %v", err)
	}
	reviewBody := []byte(`{"order_id":"` + createdOrder.OrderID + `","content":"Excellent work","rating":5}`)
	reviewReq, err := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/orders/"+createdOrder.OrderID+"/reviews", bytes.NewReader(reviewBody))
	if err != nil {
		t.Fatal(err)
	}
	reviewReq.Header.Set("Authorization", "Bearer "+buyerToken)
	reviewReq.Header.Set("Content-Type", "application/json")
	reviewResp, err := http.DefaultClient.Do(reviewReq)
	if err != nil {
		t.Fatal(err)
	}
	reviewResponseBody, _ := io.ReadAll(reviewResp.Body)
	reviewResp.Body.Close()
	if reviewResp.StatusCode != http.StatusCreated {
		t.Fatalf("create review status = %d body=%s", reviewResp.StatusCode, reviewResponseBody)
	}
	var reviewCount int
	if err := db.GetContext(ctx, &reviewCount, `SELECT COUNT(*) FROM reviews WHERE order_id=$1`, createdOrder.OrderID); err != nil {
		t.Fatal(err)
	}
	if reviewCount != 1 {
		t.Fatalf("expected one review, got %d", reviewCount)
	}
	resp, err := http.Get("http://" + listener.Addr().String() + "/api/v2/search?query=fixture&sort=0&order=0")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("search status = %d body=%s", resp.StatusCode, body)
	}
	var body SearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	foundFixture := false
	for _, item := range body.Items {
		if item.ID == "00000000-0000-0000-0000-000000000001" {
			foundFixture = true
			break
		}
	}
	if !foundFixture {
		t.Fatalf("unexpected search response: %#v", body)
	}
	for _, path := range []string{
		"/api/v2/auth/me",
		"/api/v2/users/fixture-seller/gigs",
		"/api/v2/users/missing-user",
		"/api/v2/users/missing-user/gigs",
		"/api/v2/users/missing-user/orders/00000000-0000-0000-0000-000000000000",
		"/api/v2/users/missing-user/orders/00000000-0000-0000-0000-000000000000/requirements",
		"/api/v2/users/missing-user/orders/00000000-0000-0000-0000-000000000000/delivery",
		"/api/v2/users/missing-user/orders/00000000-0000-0000-0000-000000000000/chat",
	} {
		readResp, err := http.Get("http://" + listener.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		if readResp.StatusCode != http.StatusUnauthorized && readResp.StatusCode != http.StatusNotFound {
			t.Errorf("%s status = %d, want unauthorized/not-found contract", path, readResp.StatusCode)
		}
		readResp.Body.Close()
	}
}

func applyV2IntegrationMigrations(t *testing.T, db *sqlx.DB) {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", "migration", "postgres")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".sql" && len(entry.Name()) > 7 && entry.Name()[len(entry.Name())-7:] == ".up.sql" {
			paths = append(paths, filepath.Join(root, entry.Name()))
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(contents)); err != nil {
			t.Fatalf("apply %s: %v", path, err)
		}
	}
}

func assertProjectedServiceSchema(t *testing.T, db *sqlx.DB) {
	t.Helper()
	want := map[string][]string{
		"users":                      {"user_id", "username", "email", "first_name", "surname", "password_hash", "role", "avatar_url", "about", "is_active", "status", "avatar_id", "created_at", "updated_at"},
		"services":                   {"gig_id", "seller_user_id", "seller_username", "slug", "title", "short_info", "description", "category_id", "currency", "status", "published_at", "picture_file_id", "basic_info_completed", "packages_completed", "requirements_completed", "media_completed", "created_at", "updated_at"},
		"packages":                   {"package_id", "gig_id", "tier", "description", "delivery_days", "price_cents", "sort_order", "created_at", "updated_at"},
		"service_questions":          {"question_id", "gig_id", "content", "sort_order", "created_at", "updated_at"},
		"services_files":             {"media_id", "gig_id", "file_id", "url", "sort_order", "created_at", "updated_at"},
		"orders":                     {"order_id", "saga_id", "buyer_id", "seller_user_id", "seller_username", "gig_id", "package_id", "status", "idempotency_key", "payment_intent_id", "payment_release_id", "failure_reason", "delivered_at", "completed_at", "disputed_at", "revision_count_used", "buyer_response_deadline", "created_at", "updated_at"},
		"order_gig_snapshot":         {"order_id", "gig_id", "gig_title", "package_id", "package_tier", "package_description", "package_delivery_days", "price_cents", "currency", "seller_username", "picture_file_id", "created_at"},
		"order_question_snapshots":   {"order_id", "question_id", "text", "type", "required", "options_json", "sort_order", "created_at"},
		"order_attachments":          {"order_id", "attachment_id", "file_id", "sort_order"},
		"order_requirement_answers":  {"order_id", "question_id", "answer_value"},
		"order_buyer_messages":       {"order_id", "message", "updated_at"},
		"order_deliveries":           {"order_id", "seller_id", "delivery_message", "created_at"},
		"order_disputes":             {"order_id", "buyer_id", "reason", "initiator_user_id", "initiator_role", "dispute_type"},
		"order_checkout_sessions":    {"order_id", "checkout_url"},
		"order_revision_requests":    {"order_id", "buyer_id", "reason"},
		"payment_intents":            {"payment_intent_id", "order_id", "provider", "provider_intent_id", "checkout_url", "amount_cents", "currency", "status"},
		"payment_webhook_events":     {"event_id", "provider", "order_id", "payment_intent_id", "status", "payload_json"},
		"connect_accounts":           {"user_id", "stripe_account_id", "status", "details_submitted", "charges_enabled", "payouts_enabled", "disabled_reason", "onboarding_url"},
		"payment_releases":           {"payment_release_id", "order_id", "payment_intent_id", "seller_user_id", "amount_cents", "currency", "freelancer_percentage", "customer_percentage", "freelancer_amount_cents", "customer_amount_cents", "idempotency_key", "stripe_transfer_id", "stripe_refund_id", "status", "failure_reason"},
		"reviews":                    {"review_id", "order_id", "gig_id", "buyer_id", "seller_id", "seller_username", "buyer_username", "rating", "content", "created_at", "updated_at"},
		"chats_by_order":             {"order_id", "buyer_id", "seller_id", "status", "close_reason", "last_message_at", "created_at", "updated_at"},
		"chat_messages_by_order":     {"order_id", "message_id", "sender_user_id", "message_type", "ciphertext", "has_text", "edited", "deleted", "attachments_json", "created_at", "updated_at"},
		"chat_messages_by_id":        {"order_id", "message_id", "sender_user_id", "message_type", "ciphertext", "has_text", "edited", "deleted", "attachments_json", "created_at", "updated_at"},
		"files":                      {"file_id", "owner_id", "filename", "extension", "content_type", "bucket", "storage_path", "size_bytes", "created_at", "updated_at"},
		"auth_credentials":           {"user_id", "email", "username", "password_hash", "email_verified", "status", "created_at", "updated_at"},
		"email_verification_codes":   {"email_verification_code_id", "user_id", "token_hash", "expires_at", "used_at", "created_at"},
		"refresh_tokens":             {"refresh_token_id", "user_id", "token_hash", "expires_at", "revoked_at", "created_at"},
		"auth_user_roles":            {"user_id", "role", "created_at"},
		"order_saga_sessions":        {"saga_id", "order_id", "seller_username", "buyer_email", "realtime_connection_id", "picture_file_id", "status", "updated_at"},
		"order_saga_steps":           {"saga_id", "step_key", "attempt", "max_attempts", "next_attempt_at", "locked_until", "last_error", "idempotency_key"},
		"registration_saga_sessions": {"session_id", "client_id", "user_id", "email", "username", "status", "created_at", "updated_at"},
		"registration_saga_steps":    {"session_id", "step_key", "status", "created_at", "updated_at"},
	}
	for table, columns := range want {
		for _, column := range columns {
			var exists bool
			err := db.Get(&exists, `SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema='public' AND table_name=$1 AND column_name=$2
			)`, table, column)
			if err != nil {
				t.Fatalf("inspect projected schema %s.%s: %v", table, column, err)
			}
			if !exists {
				t.Errorf("projected schema missing %s.%s", table, column)
			}
		}
	}
	types := map[string]string{
		"services.picture_file_id": "text",
		"packages.price_cents":     "bigint",
		"services_files.file_id":   "text",
	}
	for key, expected := range types {
		parts := strings.SplitN(key, ".", 2)
		var actual string
		if err := db.Get(&actual, `SELECT data_type FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name=$2`, parts[0], parts[1]); err != nil {
			t.Fatalf("inspect projected type %s: %v", key, err)
		}
		if actual != expected {
			t.Errorf("projected type %s = %q, want %q", key, actual, expected)
		}
	}
	nullability := map[string]string{
		"orders.saga_id":                     "NO",
		"orders.gig_id":                      "NO",
		"orders.package_id":                  "NO",
		"orders.seller_username":             "YES",
		"order_gig_snapshot.seller_username": "YES",
		"order_gig_snapshot.picture_file_id": "YES",
		"reviews.seller_username":            "YES",
		"reviews.buyer_username":             "YES",
	}
	for key, expected := range nullability {
		parts := strings.SplitN(key, ".", 2)
		var actual string
		if err := db.Get(&actual, `SELECT is_nullable FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name=$2`, parts[0], parts[1]); err != nil {
			t.Fatalf("inspect projected nullability %s: %v", key, err)
		}
		if actual != expected {
			t.Errorf("projected nullability %s = %q, want %q", key, actual, expected)
		}
	}
}
