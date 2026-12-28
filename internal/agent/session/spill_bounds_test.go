package session

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// B01: an entry larger than the smallest budget must be clamped before insert,
// otherwise eviction cannot free enough space and the store exceeds its cap.
func TestSpillStoreEntryClampedToSmallestBudget(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		name string
		cfg  SpillConfig
		max  int
	}{
		{"run budget is smallest", SpillConfig{MaxEntryBytes: 1024, MaxRunBytes: 8, MaxGlobalBytes: 16, TTL: time.Minute}, 8},
		{"global budget is smallest", SpillConfig{MaxEntryBytes: 1024, MaxRunBytes: 4096, MaxGlobalBytes: 12, TTL: time.Minute}, 12},
		{"single-entry run and global", SpillConfig{MaxEntryBytes: 1024, MaxRunBytes: 8, MaxGlobalBytes: 8, TTL: time.Minute}, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := NewSpillStore(tc.cfg)
			st.nowFn = func() time.Time { return now }
			ref, truncated := st.Put("p", "r", "ag", strings.Repeat("x", 24))
			if !truncated {
				t.Fatal("expected truncation to the smallest budget")
			}
			if got := st.GlobalBytes(); got > tc.max {
				t.Fatalf("GlobalBytes = %d, exceeds bound %d", got, tc.max)
			}
			if got := st.runBytes["r"]; got > tc.max {
				t.Fatalf("runBytes = %d, exceeds bound %d", got, tc.max)
			}
			chunk, total, hasMore, err := st.Recall("p", "r", ref, 0, 100)
			if err != nil {
				t.Fatalf("Recall failed: %v", err)
			}
			if len(chunk) > tc.max || total > tc.max || hasMore {
				t.Fatalf("stored content len=%d total=%d hasMore=%v, exceeds %d", len(chunk), total, hasMore, tc.max)
			}
		})
	}
}

func TestSpillStoreClampKeepsUTF8AndRedaction(t *testing.T) {
	st := NewSpillStore(SpillConfig{MaxEntryBytes: 1024, MaxRunBytes: 3, MaxGlobalBytes: 32, TTL: time.Minute})
	// Cap is smaller than some runes: recall must stay valid and bounded.
	ref, _ := st.Put("p", "r", "ag", "ếếế")
	chunk, _, _, err := st.Recall("p", "r", ref, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(chunk) || len(chunk) > 3 {
		t.Fatalf("invalid bounded chunk %q (len %d)", chunk, len(chunk))
	}
	if st.GlobalBytes() > 32 {
		t.Fatalf("GlobalBytes = %d, exceeds 32", st.GlobalBytes())
	}

	st2 := NewSpillStore(SpillConfig{MaxEntryBytes: 1024, MaxRunBytes: 9, MaxGlobalBytes: 9, TTL: time.Minute})
	ref2, _ := st2.Put("p", "r", "ag", "secret-123456789 tail", "secret-12345")
	got, _, _, err := st2.Recall("p", "r", ref2, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "secret-12345") {
		t.Fatalf("secret leaked after clamp: %q", got)
	}
}

// B02: the store must bound entry counts even when content is empty or free.
func TestSpillStoreBoundsEmptyEntryCounts(t *testing.T) {
	now := time.Unix(100, 0)
	st := NewSpillStore(SpillConfig{MaxEntryBytes: 1024, MaxRunBytes: 1024, MaxGlobalBytes: 1024, MaxRunEntries: 3, MaxEntries: 5, TTL: time.Minute})
	st.nowFn = func() time.Time { return now }

	runRefs := map[string][]string{}
	for i := 0; i < 10; i++ {
		runID := "run-1"
		if i%2 == 1 {
			runID = "run-2"
		}
		ref, _ := st.Put("p", runID, "ag", "") // empty content
		runRefs[runID] = append(runRefs[runID], ref)
	}
	if len(st.entries) > 5 {
		t.Fatalf("global entry count = %d, exceeds 5", len(st.entries))
	}
	for _, runID := range []string{"run-1", "run-2"} {
		if st.runCount[runID] > 3 {
			t.Fatalf("run %s entry count = %d, exceeds 3", runID, st.runCount[runID])
		}
	}
	if st.GlobalBytes() != 0 {
		t.Fatalf("GlobalBytes = %d, want 0", st.GlobalBytes())
	}

	// Every ref that is still stored must be recallable; evicted ones must report not found.
	for runID, refs := range runRefs {
		for _, ref := range refs {
			_, _, _, err := st.Recall("p", runID, ref, 0, 10)
			if err != nil && !errors.Is(err, ErrSpillNotFound) {
				t.Fatalf("unexpected Recall error: %v", err)
			}
		}
	}

	st.ClearRun("run-1")
	if st.runCount["run-1"] != 0 || st.globalCount != len(st.entries) {
		t.Fatalf("accounting mismatch after ClearRun: runCount=%d globalCount=%d entries=%d", st.runCount["run-1"], st.globalCount, len(st.entries))
	}
}

func TestSpillStoreAccountingNeverExceedsBoundsUnderChurn(t *testing.T) {
	now := time.Unix(100, 0)
	st := NewSpillStore(SpillConfig{MaxEntryBytes: 16, MaxRunBytes: 24, MaxGlobalBytes: 30, MaxRunEntries: 4, MaxEntries: 6, TTL: time.Minute})
	st.nowFn = func() time.Time { return now }
	var refs []string
	for i := 0; i < 200; i++ {
		ref, _ := st.Put("p", "r", "ag", strings.Repeat("a", i%40))
		refs = append(refs, ref)
		if st.globalBytes > 30 || st.runBytes["r"] > 24 || st.globalCount > 6 || st.runCount["r"] > 4 {
			t.Fatalf("bounds exceeded at i=%d: global=%d run=%d entries=%d runEntries=%d", i, st.globalBytes, st.runBytes["r"], st.globalCount, st.runCount["r"])
		}
	}
	for _, ref := range refs {
		_, _, _, _ = st.Recall("p", "r", ref, 0, 10)
	}
	st.ClearRun("r")
	if st.globalBytes != 0 || st.globalCount != 0 || len(st.entries) != 0 {
		t.Fatalf("store not empty after ClearRun: bytes=%d count=%d entries=%d", st.globalBytes, st.globalCount, len(st.entries))
	}
}
