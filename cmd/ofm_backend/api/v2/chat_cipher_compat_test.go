package v2

import "testing"

func TestMonolithChatCipherReadsChatServiceSecretAndLegacyJWTMessages(t *testing.T) {
	t.Setenv("CHAT_MESSAGE_SECRET", "")
	t.Setenv("MESSAGE_SECRET", "")
	t.Setenv("ENCRYPTION_KEY", "")
	t.Setenv("CRYPTO_SECRET", "shared-chat-service-secret")
	t.Setenv("JWT_SECRET", "legacy-monolith-secret")

	chatServiceCipher := newMessageCipher("shared-chat-service-secret")
	chatCiphertext, err := chatServiceCipher.Encrypt("message from chat-service")
	if err != nil {
		t.Fatalf("encrypt chat-service message: %v", err)
	}
	legacyCipher := newMessageCipher("legacy-monolith-secret")
	legacyCiphertext, err := legacyCipher.Encrypt("message stored by the old monolith")
	if err != nil {
		t.Fatalf("encrypt legacy monolith message: %v", err)
	}

	monolithCipher := newMessageCipher(chatCipherSecret(), "legacy-monolith-secret")
	if got, err := monolithCipher.Decrypt(chatCiphertext); err != nil || got != "message from chat-service" {
		t.Fatalf("decrypt chat-service message = %q, %v", got, err)
	}
	if got, err := monolithCipher.Decrypt(legacyCiphertext); err != nil || got != "message stored by the old monolith" {
		t.Fatalf("decrypt legacy monolith message = %q, %v", got, err)
	}
	if got, err := monolithCipher.Encrypt("new fallback message"); err != nil {
		t.Fatalf("encrypt new fallback message: %v", err)
	} else if plain, decryptErr := chatServiceCipher.Decrypt(got); decryptErr != nil || plain != "new fallback message" {
		t.Fatalf("chat-service cannot decrypt new fallback message = %q, %v", plain, decryptErr)
	}
}
