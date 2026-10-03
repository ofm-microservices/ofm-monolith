package migration

import (
	"errors"
	"testing"
)

func TestDependencyFailureClassification(t *testing.T) {
	if !isDependencyFailure(errors.New("insert or update violates foreign key constraint")) {
		t.Fatal("foreign-key failure must be deferred")
	}
	if isDependencyFailure(errors.New("invalid input syntax for type uuid")) {
		t.Fatal("malformed identifiers must remain terminal projection errors")
	}
}
