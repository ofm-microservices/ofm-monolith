package v2

// SignUpRequest starts the registration flow.
type SignUpRequest struct {
	ClientID  string `json:"client_id"`
	Email     string `json:"email"`
	Password  string `json:"password"`
	Username  string `json:"username"`
	FirstName string `json:"firstName"`
	Surname   string `json:"surname"`
}

// SignUpResult reports that the registration session was created.
type SignUpResult struct {
	SessionID     string `json:"session_id"`
	ClientID      string `json:"client_id"`
	UserID        string `json:"user_id"`
	Status        string `json:"status"`
	ConflictState string `json:"conflict_state"`
	UsernameTaken bool   `json:"username_taken"`
	EmailTaken    bool   `json:"email_taken"`
}

// VerifyEmailRequest submits the registration verification code.
type VerifyEmailRequest struct {
	SessionID string `json:"session_id"`
	ClientID  string `json:"client_id"`
	Code      string `json:"code"`
}

// VerifyEmailResult reports the verification outcome.
type VerifyEmailResult struct {
	SessionID string `json:"session_id"`
	ClientID  string `json:"client_id"`
	Status    string `json:"status"`
}

// CompleteRegistrationRequest exchanges a completed session for tokens.
type CompleteRegistrationRequest struct {
	SessionID string `json:"session_id"`
	ClientID  string `json:"client_id"`
}

// AuthTokensResult is the shared access/refresh token payload.
type AuthTokensResult struct {
	UserID       string `json:"user_id"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// SignInRequest signs a user into the app.
type SignInRequest struct {
	Identifier string `json:"identifier"`
	Password   string `json:"password"`
}

// RefreshTokensRequest rotates an existing refresh token.
type RefreshTokensRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// SignOutRequest revokes a session.
type SignOutRequest = RefreshTokensRequest

// User is the public profile payload.
type User struct {
	UserID         string         `json:"user_id"`
	Username       string         `json:"username"`
	DisplayName    string         `json:"display_name"`
	AvatarID       string         `json:"avatar_id"`
	AvatarURL      string         `json:"avatar_url"`
	About          string         `json:"about"`
	ReviewsSummary *ReviewSummary `json:"reviews_summary"`
}

// GetUserProfileRequest loads a profile page.
type GetUserProfileRequest struct {
	Username      string `json:"username"`
	GigsCursor    string `json:"gigs_cursor"`
	ReviewsCursor string `json:"reviews_cursor"`
}

// UserProfile composes the public profile page.
type UserProfile struct {
	User    *User           `json:"user"`
	Gigs    *GigPreviewList `json:"gigs"`
	Reviews *ReviewList     `json:"reviews"`
}

// Gig is the editable gig draft/public payload.
type Gig struct {
	GigID                 string         `json:"gig_id"`
	FreelancerID          string         `json:"-"`
	Freelancer            *User          `json:"freelancer"`
	SellerUsername        string         `json:"seller_username"`
	Slug                  string         `json:"slug"`
	Title                 string         `json:"title"`
	Description           string         `json:"description"`
	ShortInfo             string         `json:"short_info"`
	CategoryID            int64          `json:"category_id"`
	Currency              string         `json:"currency"`
	Status                string         `json:"status"`
	BasicInfoCompleted    bool           `json:"basic_info_completed"`
	PackagesCompleted     bool           `json:"packages_completed"`
	RequirementsCompleted bool           `json:"requirements_completed"`
	MediaCompleted        bool           `json:"media_completed"`
	PictureFileID         string         `json:"picture_file_id"`
	PictureURL            string         `json:"picture_url"`
	PublishedAt           string         `json:"published_at"`
	CreatedAt             string         `json:"created_at"`
	UpdatedAt             string         `json:"updated_at"`
	Packages              []GigPackage   `json:"packages"`
	Questions             []GigQuestion  `json:"questions"`
	Media                 []GigMedia     `json:"media"`
	Reviews               *ReviewList    `json:"reviews"`
	ReviewsSummary        *ReviewSummary `json:"reviews_summary"`
}

// GigPackage is one pricing tier.
type GigPackage struct {
	ID           string `json:"id"`
	GigID        string `json:"gig_id"`
	Tier         string `json:"tier"`
	Description  string `json:"description"`
	DeliveryDays int32  `json:"delivery_days"`
	PriceCents   int64  `json:"price_cents"`
	SortOrder    int32  `json:"sort_order"`
}

// GigQuestion is one buyer requirement question.
type GigQuestion struct {
	ID        string `json:"id"`
	GigID     string `json:"gig_id"`
	Content   string `json:"content"`
	SortOrder int32  `json:"sort_order"`
}

// GigMedia is one gig media entry.
type GigMedia struct {
	ID        string `json:"id"`
	GigID     string `json:"gig_id"`
	FileID    string `json:"file_id"`
	URL       string `json:"url"`
	SortOrder int32  `json:"sort_order"`
}

// GigMediaUpload carries a media file through the API.
type GigMediaUpload struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Data        []byte `json:"data"`
}

// CreateGigDraftRequest starts a new draft.
type CreateGigDraftRequest struct {
	FreelancerID string `json:"freelancer_id"`
}

// UpdateGigBasicInfoRequest updates the draft metadata.
type UpdateGigBasicInfoRequest struct {
	GigID        string `json:"gig_id"`
	FreelancerID string `json:"freelancer_id"`
	Title        string `json:"title"`
	ShortInfo    string `json:"short_info"`
	Description  string `json:"description"`
	CategoryID   int64  `json:"category_id"`
	Currency     string `json:"currency"`
}

// ReplaceGigPackagesRequest replaces all packages on the draft.
type ReplaceGigPackagesRequest struct {
	GigID        string       `json:"gig_id"`
	FreelancerID string       `json:"freelancer_id"`
	Packages     []GigPackage `json:"packages"`
}

// ReplaceGigQuestionsRequest replaces all buyer requirement questions.
type ReplaceGigQuestionsRequest struct {
	GigID        string        `json:"gig_id"`
	FreelancerID string        `json:"freelancer_id"`
	Questions    []GigQuestion `json:"questions"`
}

// ReplaceGigMediaRequest replaces the ordered media set.
type ReplaceGigMediaRequest struct {
	GigID        string           `json:"gig_id"`
	FreelancerID string           `json:"freelancer_id"`
	Files        []GigMediaUpload `json:"files"`
}

// GetGigDraftRequest loads the draft state.
type GetGigDraftRequest struct {
	GigID        string `json:"gig_id"`
	FreelancerID string `json:"freelancer_id"`
}

// GetGigBySlugRequest loads a public gig by slug.
type GetGigBySlugRequest struct {
	Username string `json:"username"`
	Slug     string `json:"slug"`
	Cursor   string `json:"cursor"`
}

// GetPreviewGigsByFreelancerUsernameRequest lists gigs for one username.
type GetPreviewGigsByFreelancerUsernameRequest struct {
	Username string `json:"username"`
	Page     int32  `json:"page"`
	Limit    int32  `json:"limit"`
}

// GigPreview is one gig list item.
type GigPreview struct {
	GigID             string  `json:"gig_id"`
	Slug              string  `json:"slug"`
	Title             string  `json:"title"`
	ShortInfo         string  `json:"short_info"`
	MinimumPriceCents int64   `json:"minimum_price_cents"`
	PictureURL        string  `json:"picture_url"`
	CreatedAt         string  `json:"created_at"`
	Status            string  `json:"status"`
	PublishedAt       string  `json:"published_at"`
	UpdatedAt         string  `json:"updated_at"`
	RatingAvg         float64 `json:"rating_avg"`
	TotalReviews      int64   `json:"total_reviews"`
	OrderCount        int64   `json:"order_count"`
}

// GigPreviewList wraps a page of gig previews.
type GigPreviewList struct {
	Items      []GigPreview `json:"items"`
	Page       int32        `json:"page"`
	Limit      int32        `json:"limit"`
	TotalPages int32        `json:"total_pages"`
}

// GetMyGigsRequest lists the owner gig preview page.
type GetMyGigsRequest struct {
	UserID string `json:"user_id"`
	Status string `json:"status"`
	Sort   string `json:"sort"`
	Order  string `json:"order"`
	Page   int32  `json:"page"`
	Limit  int32  `json:"limit"`
}

// GigPreviewPage wraps the owner gig list.
type GigPreviewPage struct {
	Items      []GigPreview `json:"items"`
	Page       int32        `json:"page"`
	Limit      int32        `json:"limit"`
	TotalPages int32        `json:"total_pages"`
}

// PublishGigRequest publishes a draft.
type PublishGigRequest struct {
	GigID        string `json:"gig_id"`
	FreelancerID string `json:"freelancer_id"`
	Username     string `json:"username"`
}

// SearchRequest carries search query params.
type SearchRequest struct {
	Query  string
	Sort   int32
	Order  int32
	Cursor string
}

// SearchResult is one public search result.
type SearchResult struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	Picture        string  `json:"picture"`
	ReviewsCount   int64   `json:"reviews_count"`
	Rating         float64 `json:"rating"`
	MinPrice       int64   `json:"min_price"`
	Slug           string  `json:"slug"`
	FreelancerID   string  `json:"freelancer_id"`
	SellerUsername string  `json:"seller_username"`
	PublishedAt    string  `json:"published_at"`
}

// SearchResponse wraps one page of search results.
type SearchResponse struct {
	Items   []SearchResult `json:"items"`
	Cursor  string         `json:"cursor"`
	HasMore bool           `json:"has_more"`
}

// CreateOrderRequest starts the order flow.
type CreateOrderRequest struct {
	BuyerID              string `json:"buyer_id"`
	BuyerEmail           string `json:"buyer_email"`
	GigID                string `json:"gig_id"`
	PackageID            string `json:"package_id"`
	RealtimeConnectionID string `json:"realtime_connection_id"`
	IdempotencyKey       string `json:"idempotency_key"`
	RequestedAt          string `json:"requested_at"`
}

// OrderSnapshot captures gig/package data at order time.
type OrderSnapshot struct {
	GigID              string `json:"gig_id"`
	PackageID          string `json:"package_id"`
	SellerUserID       string `json:"seller_user_id"`
	GigTitle           string `json:"gig_title"`
	PackageTitle       string `json:"package_title"`
	PackageDescription string `json:"package_description"`
	PriceCents         int64  `json:"price_cents"`
	Currency           string `json:"currency"`
	DeliveryDays       int32  `json:"delivery_days"`
	RevisionCount      int32  `json:"revision_count"`
	Questions          any    `json:"questions"`
}

// OrderQuestion is a request question.
type OrderQuestion struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Type      string `json:"type"`
	Required  bool   `json:"required"`
	Options   any    `json:"options"`
	SortOrder int32  `json:"sort_order"`
}

// CreateOrderResult reports accepted order creation.
type CreateOrderResult struct {
	SagaID      string          `json:"saga_id"`
	OrderID     string          `json:"order_id"`
	Status      string          `json:"status"`
	CheckoutURL string          `json:"checkout_url"`
	Snapshot    *OrderSnapshot  `json:"snapshot"`
	Questions   []OrderQuestion `json:"questions"`
}

// ConfirmOrderRequest finalizes checkout.
type ConfirmOrderRequest struct {
	OrderID              string `json:"order_id"`
	BuyerID              string `json:"buyer_id"`
	RealtimeConnectionID string `json:"realtime_connection_id"`
	IdempotencyKey       string `json:"idempotency_key"`
	RequestedAt          string `json:"requested_at"`
}

// ConfirmOrderResult reports the checkout readiness.
type ConfirmOrderResult struct {
	SagaID      string `json:"saga_id"`
	OrderID     string `json:"order_id"`
	Status      string `json:"status"`
	CheckoutURL string `json:"checkout_url"`
	PaymentID   string `json:"payment_id"`
}

// DeliverOrderRequest submits a delivery.
type DeliverOrderRequest struct {
	OrderID         string   `json:"order_id"`
	SellerID        string   `json:"seller_id"`
	DeliveryMessage string   `json:"delivery_message"`
	AttachmentIDs   []string `json:"attachment_ids"`
	RequestedAt     string   `json:"requested_at"`
}

// DeliverOrderResult reports the delivery outcome.
type DeliverOrderResult struct {
	OrderID     string `json:"order_id"`
	Status      string `json:"status"`
	CurrentStep string `json:"current_step"`
}

// AcceptDeliveryRequest records the freelancer-side order acceptance.
type AcceptDeliveryRequest struct {
	OrderID     string `json:"order_id"`
	SellerID    string `json:"seller_id"`
	BuyerID     string `json:"buyer_id"`
	RequestedAt string `json:"requested_at"`
}

// AcceptDeliveryResult reports the freelancer acceptance outcome.
type AcceptDeliveryResult struct {
	OrderID     string `json:"order_id"`
	Status      string `json:"status"`
	CurrentStep string `json:"current_step"`
}

// RequestRevisionRequest asks for a revision.
type RequestRevisionRequest struct {
	OrderID     string `json:"order_id"`
	BuyerID     string `json:"buyer_id"`
	Reason      string `json:"reason"`
	RequestedAt string `json:"requested_at"`
}

// RequestRevisionResult reports the revision request outcome.
type RequestRevisionResult struct {
	OrderID     string `json:"order_id"`
	Status      string `json:"status"`
	CurrentStep string `json:"current_step"`
}

// OpenDisputeRequest opens a dispute.
type OpenDisputeRequest struct {
	OrderID     string `json:"order_id"`
	BuyerID     string `json:"buyer_id"`
	Reason      string `json:"reason"`
	RequestedAt string `json:"requested_at"`
}

// OpenDisputeResult reports the dispute state.
type OpenDisputeResult struct {
	OrderID     string `json:"order_id"`
	Status      string `json:"status"`
	CurrentStep string `json:"current_step"`
}

// ResolveDisputeRequest resolves a dispute.
type ResolveDisputeRequest struct {
	OrderID              string `json:"order_id"`
	AdminUserID          string `json:"admin_user_id"`
	FreelancerPercentage int32  `json:"freelancer_percentage"`
	CustomerPercentage   int32  `json:"customer_percentage"`
	Reason               string `json:"reason"`
	RequestedAt          string `json:"requested_at"`
}

// ResolveDisputeResult reports the settlement outcome.
type ResolveDisputeResult struct {
	OrderID          string `json:"order_id"`
	Status           string `json:"status"`
	CurrentStep      string `json:"current_step"`
	PaymentReleaseID string `json:"payment_release_id"`
	StripeTransferID string `json:"stripe_transfer_id"`
	StripeRefundID   string `json:"stripe_refund_id"`
}

// GetOrderPreviewByIDRequest loads a user-scoped preview.
type GetOrderPreviewByIDRequest struct {
	OrderID string
	UserID  string
	Role    ParticipantRole
}

// ParticipantRole identifies the viewer role.
type ParticipantRole string

const (
	ParticipantRoleUnspecified ParticipantRole = ""
	ParticipantRoleCustomer    ParticipantRole = "customer"
	ParticipantRoleFreelancer  ParticipantRole = "freelancer"
	RoleAdmin                                  = "admin"
)

// GetOrderRequirementsByIDRequest loads order requirements.
type GetOrderRequirementsByIDRequest struct {
	OrderID string
	UserID  string
}

// GetOrderDeliveryByIDRequest loads order delivery.
type GetOrderDeliveryByIDRequest struct {
	OrderID string
	UserID  string
}

// OrderPreview is the compact order payload.
type OrderPreview struct {
	OrderID   string `json:"order_id"`
	CreatedAt string `json:"created_at"`
	Status    string `json:"status"`
}

// OrderPreviewGig describes the gig snapshot.
type OrderPreviewGig struct {
	GigID               string `json:"gig_id"`
	Title               string `json:"title"`
	PictureURL          string `json:"picture_url"`
	PackageID           string `json:"package_id"`
	PackageTitle        string `json:"package_title"`
	PriceCents          int64  `json:"price_cents"`
	Currency            string `json:"currency"`
	Description         string `json:"description"`
	PackageDeliveryDays int32  `json:"package_delivery_days"`
}

// OrderPreviewUser describes one participant snapshot.
type OrderPreviewUser struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
}

// OrderRequirementsQuestion describes a question snapshot.
type OrderRequirementsQuestion struct {
	QuestionID string `json:"question_id"`
	Text       string `json:"text"`
	Type       string `json:"type"`
	Required   bool   `json:"required"`
	SortOrder  int32  `json:"sort_order"`
}

// OrderRequirementsAnswer stores one answer snapshot.
type OrderRequirementsAnswer struct {
	Value string `json:"value"`
}

// OrderRequirementsQuestionAnswer pairs a question with its answer.
type OrderRequirementsQuestionAnswer struct {
	Question *OrderRequirementsQuestion `json:"question"`
	Answer   *OrderRequirementsAnswer   `json:"answer"`
}

// OrderRequirementsCustomerMessage is the buyer message snapshot.
type OrderRequirementsCustomerMessage struct {
	Message   string `json:"message"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// OrderDelivery is the seller delivery payload.
type OrderDelivery struct {
	DeliveryMessage string `json:"delivery_message"`
	CreatedAt       string `json:"created_at"`
}

// OrderDeliveryFile is one delivery attachment.
type OrderDeliveryFile struct {
	FileID    string `json:"file_id"`
	FileURL   string `json:"file_url"`
	SortOrder int32  `json:"sort_order"`
	CreatedAt string `json:"created_at"`
}

// OrderPreviewPayment is the payment snapshot.
type OrderPreviewPayment struct {
	PaymentID   string `json:"payment_id"`
	AmountCents int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// GetOrderPreviewByIDResult wraps the preview response.
type GetOrderPreviewByIDResult struct {
	Order      *OrderPreview        `json:"order"`
	Gig        *OrderPreviewGig     `json:"gig"`
	Payment    *OrderPreviewPayment `json:"payment"`
	Customer   *OrderPreviewUser    `json:"customer"`
	Freelancer *OrderPreviewUser    `json:"freelancer"`
}

// GetOrderRequirementsByIDResult wraps order requirements.
type GetOrderRequirementsByIDResult struct {
	QuestionsAnswers []OrderRequirementsQuestionAnswer `json:"questions_answers"`
	CustomerMessage  *OrderRequirementsCustomerMessage `json:"customer_message"`
}

// GetOrderDeliveryByIDResult wraps order delivery.
type GetOrderDeliveryByIDResult struct {
	OrderDelivery      *OrderDelivery      `json:"order_delivery"`
	OrderDeliveryFiles []OrderDeliveryFile `json:"order_delivery_files"`
}

// CreateReviewRequest submits a review.
type CreateReviewRequest struct {
	OrderID       string `json:"order_id"`
	Content       string `json:"content"`
	Rating        int32  `json:"rating"`
	BuyerID       string `json:"-"`
	BuyerUsername string `json:"-"`
	RequestedAt   string `json:"requested_at"`
}

// CreateReviewResult reports the created review.
type CreateReviewResult struct {
	ReviewID  string `json:"review_id"`
	OrderID   string `json:"order_id"`
	GigID     string `json:"gig_id"`
	BuyerID   string `json:"buyer_id"`
	Content   string `json:"content"`
	Rating    int32  `json:"rating"`
	CreatedAt string `json:"created_at"`
}

// GetGigReviewsRequest loads public reviews for one gig.
type GetGigReviewsRequest struct {
	GigID  string `json:"gig_id"`
	Cursor string `json:"cursor"`
}

// GetGigReviewsResult wraps the public review list.
type GetGigReviewsResult struct {
	Reviews *ReviewList `json:"reviews"`
}

// ReviewList wraps a review page.
type ReviewList struct {
	Items   []Review `json:"items"`
	Cursor  string   `json:"cursor"`
	HasMore bool     `json:"has_more"`
}

// GetGigReviewsSummaryRequest loads a gig rating summary.
type GetGigReviewsSummaryRequest struct {
	GigID string `json:"gig_id"`
}

// GetReviewsBySellerUsernameRequest loads seller reviews.
type GetReviewsBySellerUsernameRequest struct {
	Username string `json:"username"`
	Cursor   string `json:"cursor"`
}

// GetReviewsBySellerUsernameResult wraps seller reviews.
type GetReviewsBySellerUsernameResult struct {
	Reviews *ReviewList `json:"reviews"`
}

// ListSellerReviewsRequest is a compatibility alias.
type ListSellerReviewsRequest = GetReviewsBySellerUsernameRequest

// ListSellerReviewsResult is a compatibility alias.
type ListSellerReviewsResult = GetReviewsBySellerUsernameResult

// GetUserRatingSummaryByUsernameRequest loads a summary.
type GetUserRatingSummaryByUsernameRequest struct {
	Username string `json:"username"`
}

// ReviewAuthor describes the author metadata.
type ReviewAuthor struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
}

// Review is one public review.
type Review struct {
	ReviewID       string        `json:"review_id"`
	OrderID        string        `json:"order_id"`
	GigID          string        `json:"gig_id"`
	BuyerUserID    string        `json:"buyer_user_id"`
	Content        string        `json:"content"`
	Rating         int32         `json:"rating"`
	CreatedAt      string        `json:"created_at"`
	SellerUsername string        `json:"seller_username"`
	Author         *ReviewAuthor `json:"author"`
}

// ReviewSummary aggregates the rating counts.
type ReviewSummary struct {
	RatingAvg    float64 `json:"rating_avg"`
	TotalReviews int64   `json:"total_reviews"`
	Stars5       int64   `json:"stars_5"`
	Stars4       int64   `json:"stars_4"`
	Stars3       int64   `json:"stars_3"`
	Stars2       int64   `json:"stars_2"`
	Stars1       int64   `json:"stars_1"`
}
