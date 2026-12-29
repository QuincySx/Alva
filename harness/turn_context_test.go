package harness

import "testing"

func TestTurnContextCachePreservesOriginalFrozenBytes(t *testing.T) {
	cache := NewTurnContextCache()
	first := cache.FreezeOnce("sess-1", "turn-1", "mem-v1", "dyn-v1")
	second := cache.FreezeOnce("sess-1", "turn-1", "mem-v2-mutated", "dyn-v2-mutated")

	if first.Digest == "" || first.Digest != second.Digest {
		t.Fatalf("expected frozen digest to remain identical: %+v vs %+v", first, second)
	}
	if second.Memory != "mem-v1" || second.Dynamic != "dyn-v1" {
		t.Fatalf("FreezeOnce must never overwrite already-frozen turn context: %+v", second)
	}
	got, ok := cache.Get("sess-1", "turn-1")
	if !ok || got != first {
		t.Fatalf("Get mismatch: ok=%v got=%+v", ok, got)
	}
	cache.ClearSession("sess-1")
	if _, ok := cache.Get("sess-1", "turn-1"); ok {
		t.Fatal("expected ClearSession to remove entries")
	}
}
