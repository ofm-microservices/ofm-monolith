package v2

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestV2HandlersDoNotOwnSQLWrites keeps the HTTP boundary dependent on the
// shared persistence repositories used by inbound projections as well.
func TestV2HandlersDoNotOwnSQLWrites(t *testing.T) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate v2 source directory")
	}
	dir := filepath.Dir(sourceFile)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		source := string(data)
		for _, forbidden := range []string{"ExecContext(", "NamedExecContext("} {
			if strings.Contains(source, forbidden) {
				t.Fatalf("v2 handler source %s contains direct SQL write executor %q; use persistence repositories", entry.Name(), forbidden)
			}
		}
	}
}
