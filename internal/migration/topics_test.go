package migration

import (
	"strings"
	"testing"
)

func TestSplitBrokersTrimsAndDropsEmptyEntries(t *testing.T) {
	got := splitBrokers(" kafka-a:9092, ,kafka-b:9092 ")
	want := []string{"kafka-a:9092", "kafka-b:9092"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestRequiredTopicsAreSelfConsistent(t *testing.T) {
	configured := strings.Join(RequiredTopics, ",")
	if err := ValidateTopics(configured); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTopics(strings.Join(RequiredTopics[:len(RequiredTopics)-1], ",")); err == nil {
		t.Fatal("expected missing canonical topic error")
	}
}
