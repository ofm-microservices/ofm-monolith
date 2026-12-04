package v2

import "testing"

func TestShouldUseInternalMigrationUploadURL(t *testing.T) {
	tests := []struct {
		name                    string
		recoveryLoopGuard       string
		skipExternalSideEffects string
		want                    bool
	}{
		{name: "live gateway replay still uploads to storage", recoveryLoopGuard: "", skipExternalSideEffects: "true", want: false},
		{name: "replay marker alone still uploads to storage", recoveryLoopGuard: "", skipExternalSideEffects: "true", want: false},
		{name: "internal recovery uses local upload route", recoveryLoopGuard: "true", skipExternalSideEffects: "true", want: true},
		{name: "internal recovery can keep external upload enabled", recoveryLoopGuard: "true", skipExternalSideEffects: "false", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldUseInternalMigrationUploadURL(tt.recoveryLoopGuard, tt.skipExternalSideEffects); got != tt.want {
				t.Fatalf("shouldUseInternalMigrationUploadURL() = %v, want %v", got, tt.want)
			}
		})
	}
}
