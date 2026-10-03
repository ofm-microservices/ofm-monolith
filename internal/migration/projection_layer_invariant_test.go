package migration

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConsumerKeepsCanonicalDomainWritesBehindRepositories(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate migration package")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "consumer.go"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(raw)
	for _, table := range []string{
		"users", "files", "services", "packages", "service_questions", "services_files",
		"orders", "reviews", "connect_accounts", "payment_intents", "payment_webhook_events",
		"payment_releases", "registration_saga_projection", "order_saga_projection",
	} {
		if strings.Contains(source, "INSERT INTO "+table) || strings.Contains(source, "UPDATE "+table) || strings.Contains(source, "DELETE FROM "+table) {
			t.Errorf("consumer contains direct domain write for %s; use persistence repository", table)
		}
	}
	if strings.Contains(source, "tx.Exec(") || strings.Contains(source, "INSERT INTO ") || strings.Contains(source, "UPDATE ") || strings.Contains(source, "DELETE FROM ") {
		t.Fatal("consumer contains direct SQL write; use persistence repository")
	}
}
