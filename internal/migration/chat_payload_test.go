package migration

import (
	"encoding/json"
	"testing"
)

func TestChatAttachmentsAcceptsCDCArray(t *testing.T) {
	var payload struct {
		Attachments chatAttachments `json:"attachments_json"`
	}
	if err := json.Unmarshal([]byte(`{"attachments_json":[{"file_id":"f1"}]}`), &payload); err != nil {
		t.Fatalf("unmarshal CDC array: %v", err)
	}
	if got, want := string(payload.Attachments), `[{"file_id":"f1"}]`; got != want {
		t.Fatalf("attachments = %q, want %q", got, want)
	}
}

func TestChatAttachmentsAcceptsLegacyString(t *testing.T) {
	var payload struct {
		Attachments chatAttachments `json:"attachments_json"`
	}
	if err := json.Unmarshal([]byte(`{"attachments_json":"[]"}`), &payload); err != nil {
		t.Fatalf("unmarshal legacy string: %v", err)
	}
	if got, want := string(payload.Attachments), "[]"; got != want {
		t.Fatalf("attachments = %q, want %q", got, want)
	}
}
