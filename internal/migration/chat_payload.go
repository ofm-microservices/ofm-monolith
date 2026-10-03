package migration

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// chatAttachments accepts the JSON array emitted by CDC and the JSON string
// emitted by older chat producers, while keeping the legacy projection column
// represented as text.
type chatAttachments string

func (a *chatAttachments) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*a = "[]"
		return nil
	}
	if data[0] == '"' {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return fmt.Errorf("decode attachments string: %w", err)
		}
		if value == "" {
			value = "[]"
		}
		*a = chatAttachments(value)
		return nil
	}
	if !json.Valid(data) {
		return fmt.Errorf("attachments payload is not valid JSON")
	}
	*a = chatAttachments(string(data))
	return nil
}
