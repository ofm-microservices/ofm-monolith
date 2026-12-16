package v2

import (
	"encoding/json"
	"testing"
)

func TestGatewayResponseEnvelopeKeys(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  map[string]bool
	}{
		{name: "requirements", value: GetOrderRequirementsByIDResult{}, want: map[string]bool{"questions_answers": true, "customer_message": true}},
		{name: "delivery", value: GetOrderDeliveryByIDResult{}, want: map[string]bool{"order_delivery": true, "order_delivery_files": true}},
		{name: "sign up", value: SignUpResult{}, want: map[string]bool{"session_id": true, "client_id": true, "user_id": true, "status": true, "conflict_state": true, "username_taken": true, "email_taken": true}},
		{name: "verify email", value: VerifyEmailResult{}, want: map[string]bool{"session_id": true, "client_id": true, "status": true}},
		{name: "auth tokens", value: AuthTokensResult{}, want: map[string]bool{"user_id": true, "access_token": true, "refresh_token": true, "token_type": true, "expires_in": true}},
		{name: "onboarding", value: startFreelancerOnboardingResult{}, want: map[string]bool{"user_id": true, "stripe_account_id": true, "onboarding_url": true, "status": true, "details_submitted": true, "charges_enabled": true, "payouts_enabled": true, "disabled_reason": true}},
		{name: "search", value: SearchResponse{}, want: map[string]bool{"items": true, "cursor": true, "has_more": true}},
		{name: "profile", value: UserProfile{}, want: map[string]bool{"user": true, "gigs": true, "reviews": true}},
		{name: "gig", value: Gig{}, want: map[string]bool{"gig_id": true, "freelancer": true, "seller_username": true, "slug": true, "title": true, "description": true, "short_info": true, "category_id": true, "currency": true, "status": true, "basic_info_completed": true, "packages_completed": true, "requirements_completed": true, "media_completed": true, "picture_file_id": true, "picture_url": true, "published_at": true, "created_at": true, "updated_at": true, "packages": true, "questions": true, "media": true, "reviews": true, "reviews_summary": true}},
		{name: "order start", value: CreateOrderResult{}, want: map[string]bool{"saga_id": true, "order_id": true, "status": true, "checkout_url": true, "snapshot": true, "questions": true}},
		{name: "chat", value: GetOrderChatResult{}, want: map[string]bool{"order_id": true, "buyer_id": true, "seller_id": true, "status": true, "close_reason": true, "messages": true, "next_cursor": true}},
		{name: "gig preview page", value: GigPreviewPage{}, want: map[string]bool{"items": true, "page": true, "limit": true, "total_pages": true}},
		{name: "review list", value: ReviewList{}, want: map[string]bool{"items": true, "cursor": true, "has_more": true}},
		{name: "confirm", value: ConfirmOrderResult{}, want: map[string]bool{"saga_id": true, "order_id": true, "status": true, "checkout_url": true, "payment_id": true}},
		{name: "deliver", value: DeliverOrderResult{}, want: map[string]bool{"order_id": true, "status": true, "current_step": true}},
		{name: "accept", value: AcceptDeliveryResult{}, want: map[string]bool{"order_id": true, "status": true, "current_step": true}},
		{name: "revision", value: RequestRevisionResult{}, want: map[string]bool{"order_id": true, "status": true, "current_step": true}},
		{name: "dispute open", value: OpenDisputeResult{}, want: map[string]bool{"order_id": true, "status": true, "current_step": true}},
		{name: "review create", value: CreateReviewResult{}, want: map[string]bool{"review_id": true, "order_id": true, "gig_id": true, "buyer_id": true, "content": true, "rating": true, "created_at": true}},
		{name: "dispute resolve", value: ResolveDisputeResult{}, want: map[string]bool{"order_id": true, "status": true, "current_step": true, "payment_release_id": true, "stripe_transfer_id": true, "stripe_refund_id": true}},
		{name: "chat upload url", value: CreateChatAttachmentUploadURLResult{}, want: map[string]bool{"file_id": true, "upload_url": true, "method": true, "headers": true, "expires_at": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("response keys = %v, want exactly %v", got, tt.want)
			}
			for key := range tt.want {
				if _, ok := got[key]; !ok {
					t.Errorf("missing gateway response key %q in %s", key, body)
				}
			}
		})
	}
}
