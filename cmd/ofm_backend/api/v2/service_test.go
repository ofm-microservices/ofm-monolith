package v2

import "testing"

func TestRandomCodeUsesConfiguredLocalVerificationCode(t *testing.T) {
	t.Setenv("APP_ENV", "k3d")
	t.Setenv("AUTH_FIXED_VERIFICATION_CODE", "123456")

	if got := (&Handler{}).randomCode(); got != "123456" {
		t.Fatalf("randomCode() = %q, want configured local code", got)
	}
}

func TestRandomCodeIgnoresInvalidConfiguredCode(t *testing.T) {
	t.Setenv("APP_ENV", "k3d")
	t.Setenv("AUTH_FIXED_VERIFICATION_CODE", "12x456")

	got := (&Handler{}).randomCode()
	if len(got) != 6 || got == "12x456" {
		t.Fatalf("randomCode() = %q, want generated six-character code", got)
	}
}
