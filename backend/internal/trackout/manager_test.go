package trackout

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClampConcurrency(t *testing.T) {
	cases := map[int]int{
		-3: 1,
		0:  1,
		1:  1,
		4:  4,
		8:  8,
		9:  8,
		50: 8,
	}
	for input, want := range cases {
		if got := clampConcurrency(input); got != want {
			t.Fatalf("clampConcurrency(%d) = %d, want %d", input, got, want)
		}
	}
}

func TestConcurrencyPersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "concurrency")
	if got := LoadConcurrency(path); got != 0 {
		t.Fatalf("missing file should load 0, got %d", got)
	}
	if err := persistConcurrency(path, 4); err != nil {
		t.Fatalf("persistConcurrency: %v", err)
	}
	if got := LoadConcurrency(path); got != 4 {
		t.Fatalf("round trip = %d, want 4", got)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file should be removed after rename: %v", err)
	}
}

func TestLoadConcurrencyInvalidContent(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"text":  "abc",
		"empty": "",
		"low":   "0",
		"high":  "99",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if got := LoadConcurrency(path); got != 0 {
			t.Fatalf("%s should load 0, got %d", name, got)
		}
	}
}

func TestManagerSetConcurrencyValidation(t *testing.T) {
	mgr := NewManager(Config{Concurrency: 2}, nil, nil, nil)
	defer func() { close(mgr.queue) }()

	if got := mgr.Concurrency(); got != 2 {
		t.Fatalf("initial concurrency = %d, want 2", got)
	}
	for _, invalid := range []int{0, -1, 9} {
		if _, err := mgr.SetConcurrency(invalid); err == nil {
			t.Fatalf("SetConcurrency(%d) should fail", invalid)
		}
	}
	if got := mgr.Concurrency(); got != 2 {
		t.Fatalf("invalid input changed concurrency to %d", got)
	}
}

func TestManagerDownscaleStopsRetiredWorkersOnly(t *testing.T) {
	mgr := NewManager(Config{Concurrency: 4}, nil, nil, nil)
	defer func() { close(mgr.queue) }()

	original := make([]chan struct{}, len(mgr.workerStops))
	copy(original, mgr.workerStops)

	if _, err := mgr.SetConcurrency(2); err != nil {
		t.Fatal(err)
	}
	for i, stop := range original {
		select {
		case <-stop:
			closed := i >= 2
			if !closed {
				t.Fatalf("retained worker %d was stopped", i)
			}
		default:
			closed := i >= 2
			if closed {
				t.Fatalf("retired worker %d was not stopped", i)
			}
		}
	}
	if len(mgr.workerStops) != 2 {
		t.Fatalf("worker count = %d, want 2", len(mgr.workerStops))
	}
	for i, stop := range mgr.workerStops {
		if stop != original[i] {
			t.Fatalf("retained worker %d was replaced", i)
		}
	}
}

func TestManagerSetConcurrencyResizes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "concurrency")
	mgr := NewManager(Config{Concurrency: 1, ConcurrencyFile: file}, nil, nil, nil)
	defer func() { close(mgr.queue) }()

	for _, target := range []int{8, 3, 1, 5} {
		got, err := mgr.SetConcurrency(target)
		if err != nil {
			t.Fatalf("SetConcurrency(%d): %v", target, err)
		}
		if got != target {
			t.Fatalf("SetConcurrency(%d) = %d", target, got)
		}
		if current := mgr.Concurrency(); current != target {
			t.Fatalf("Concurrency() = %d, want %d", current, target)
		}
		if loaded := LoadConcurrency(file); loaded != target {
			t.Fatalf("persisted concurrency = %d, want %d", loaded, target)
		}
		if len(mgr.workerStops) != target {
			t.Fatalf("worker count = %d, want %d", len(mgr.workerStops), target)
		}
	}
}
