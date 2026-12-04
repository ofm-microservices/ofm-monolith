package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProductionSourceHasNoRedisOrElasticsearchDependency prevents the
// migration-only monolith runtime from regressing to the removed read/cache
// infrastructure dependencies.
func TestProductionSourceHasNoRedisOrElasticsearchDependency(t *testing.T) {
	// Tests in this package execute with cmd/ofm_backend as cwd; walk the
	// monolith module root so internal production packages are covered too.
	root := filepath.Join("..", "..")
	forbidden := []string{"redis", "elasticsearch"}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(info.Name(), ".go") || strings.HasSuffix(info.Name(), "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		source := strings.ToLower(string(data))
		for _, term := range forbidden {
			if strings.Contains(source, term) {
				t.Fatalf("production source %s contains forbidden dependency %q", path, term)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
