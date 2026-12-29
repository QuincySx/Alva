package product

import (
	"reflect"
	"testing"
)

func TestImageContextFilterKeepLatestAndRestore(t *testing.T) {
	f := NewImageContextFilter()
	ids := []string{"img-1", "img-2", "img-3", "img-4", "img-5"}

	f.KeepLatest("s1", ids, 2)
	got := f.FilterIDs("s1", ids)
	want := []string{"img-4", "img-5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("KeepLatest(2) got %v, want %v", got, want)
	}
	if !f.IsExcluded("s1", "img-1") || f.IsExcluded("s1", "img-5") {
		t.Fatal("IsExcluded mismatch")
	}

	f.Include("s1", "img-2")
	got = f.FilterIDs("s1", ids)
	want = []string{"img-2", "img-4", "img-5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after Include got %v, want %v", got, want)
	}

	f.RestoreAll("s1")
	if got := f.FilterIDs("s1", ids); !reflect.DeepEqual(got, ids) {
		t.Fatalf("after RestoreAll got %v, want %v", got, ids)
	}
}
