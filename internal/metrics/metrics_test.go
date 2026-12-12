package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecordLoadAndSummarize(t *testing.T) {
	dir := t.TempDir()

	store, err := Load(dir)
	if err != nil || len(store.Hooks) != 0 {
		t.Fatalf("expected empty store, got %v, %+v", err, store)
	}
	if sum := Summarize(store); sum != nil {
		t.Errorf("expected nil summary for empty store, got %+v", sum)
	}

	if recErr := Record(dir, nil); recErr != nil {
		t.Fatalf("Record(nil) failed: %v", recErr)
	}

	for i := 0; i < 55; i++ {
		if recErr := Record(dir, map[string]HookSample{
			"lint": {DurationMs: int64(10 + i), Success: true, Timestamp: time.Now()},
		}); recErr != nil {
			t.Fatalf("Record failed: %v", recErr)
		}
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(loaded.Hooks["lint"]) != maxSamplesPerHook {
		t.Errorf("expected capped %d samples, got %d", maxSamplesPerHook, len(loaded.Hooks["lint"]))
	}

	summaries := Summarize(loaded)
	if len(summaries) != 1 || summaries[0].Name != "lint" || summaries[0].Runs != maxSamplesPerHook {
		t.Errorf("unexpected summaries: %+v", summaries)
	}

	// Corrupt metrics.json falls back cleanly to empty store
	if writeErr := os.WriteFile(filepath.Join(dir, ".hookrunner", "metrics.json"), []byte("{corrupt"), 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if corruptStore, loadErr := Load(dir); loadErr != nil || len(corruptStore.Hooks) != 0 {
		t.Errorf("expected empty store on corrupt JSON, got %v, %+v", loadErr, corruptStore)
	}
}
