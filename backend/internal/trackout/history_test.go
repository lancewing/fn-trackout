package trackout

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryPersistsTerminalTasksOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "history.json")
	mgr := NewManager(Config{Concurrency: 1, HistoryFile: path}, nil, nil, nil)
	defer func() { close(mgr.queue) }()

	done := &Task{ID: "done-1", Source: "/in/曲目A.mp4", Output: "/out/曲目A.mp3", Title: "曲目A", Status: "done", Progress: 1, CreatedAt: "2026-12-14T00:00:00Z", Owner: "local"}
	running := &Task{ID: "running-1", Source: "/in/曲目B.mp4", Status: "running", CreatedAt: "2026-12-14T00:01:00Z", Owner: "local"}
	for _, task := range []*Task{done, running} {
		mgr.tasks[task.ID] = task
		mgr.order = append(mgr.order, task.ID)
	}
	mgr.persistHistory()

	reloaded := NewManager(Config{Concurrency: 1, HistoryFile: path}, nil, nil, nil)
	defer func() { close(reloaded.queue) }()
	tasks := reloaded.List("local")
	if len(tasks) != 1 || tasks[0].ID != done.ID {
		t.Fatalf("reloaded tasks = %+v, want only %s", tasks, done.ID)
	}
	if tasks[0].Output != done.Output || tasks[0].Title != done.Title {
		t.Fatalf("history fields lost: %+v", tasks[0])
	}
	if len(reloaded.List("other")) != 0 {
		t.Fatal("history must stay scoped to its owner")
	}
}

func TestHistoryLimitsAndPrunesOldEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	mgr := NewManager(Config{Concurrency: 1, HistoryFile: path}, nil, nil, nil)
	defer func() { close(mgr.queue) }()
	for i := 0; i < historyLimit+10; i++ {
		name := fmt.Sprintf("%03d", i)
		task := &Task{ID: "task-" + name, Status: "done", CreatedAt: "2026-12-14T00:00:00Z", Owner: "local", plannedOutput: "/out/" + name + ".mp3"}
		mgr.tasks[task.ID] = task
		mgr.order = append(mgr.order, task.ID)
	}
	mgr.persistHistory()
	if len(mgr.List("local")) != historyLimit {
		t.Fatalf("in-memory history = %d, want %d", len(mgr.List("local")), historyLimit)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	entries := loadHistory(path)
	if len(entries) != historyLimit {
		t.Fatalf("persisted history = %d, want %d (%s)", len(entries), historyLimit, string(data[:64]))
	}
}

func TestClearHistoryIsOwnerScopedAndKeepsActive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	mgr := NewManager(Config{Concurrency: 1, HistoryFile: path}, nil, nil, nil)
	defer func() { close(mgr.queue) }()

	ownerADone := &Task{ID: "done-a", Status: "done", Owner: "ownerA", plannedOutput: "/out/a.mp3", CreatedAt: "2026-12-14T00:00:00Z"}
	ownerARunning := &Task{ID: "running-a", Status: "running", Owner: "ownerA", plannedOutput: "/out/running.mp3", CreatedAt: "2026-12-14T00:01:00Z"}
	ownerBDone := &Task{ID: "done-b", Status: "done", Owner: "ownerB", plannedOutput: "/out/b.mp3", CreatedAt: "2026-12-14T00:02:00Z"}
	for _, task := range []*Task{ownerADone, ownerARunning, ownerBDone} {
		mgr.tasks[task.ID] = task
		mgr.order = append(mgr.order, task.ID)
		mgr.reserved[task.plannedOutput] = true
	}

	if cleared := mgr.ClearHistory("ownerA"); cleared != 1 {
		t.Fatalf("cleared = %d, want 1", cleared)
	}
	if _, ok := mgr.reserved[ownerADone.plannedOutput]; ok {
		t.Fatal("cleared task should release its reserved output name")
	}
	if _, ok := mgr.reserved[ownerARunning.plannedOutput]; !ok {
		t.Fatal("active task must keep its reserved output name")
	}
	ownerATasks := mgr.List("ownerA")
	if len(ownerATasks) != 1 || ownerATasks[0].ID != ownerARunning.ID {
		t.Fatalf("ownerA tasks = %+v, want active task only", ownerATasks)
	}
	ownerBTasks := mgr.List("ownerB")
	if len(ownerBTasks) != 1 || ownerBTasks[0].ID != ownerBDone.ID {
		t.Fatalf("ownerB history was modified: %+v", ownerBTasks)
	}
	entries := loadHistory(path)
	if len(entries) != 1 || entries[0].ID != ownerBDone.ID {
		t.Fatalf("persisted history = %+v, want ownerB only", entries)
	}
}

func TestManagerIsResultPath(t *testing.T) {
	mgr := NewManager(Config{Concurrency: 1}, nil, nil, nil)
	defer func() { close(mgr.queue) }()
	task := &Task{ID: "task-1", Owner: "ownerA", Status: "done", Output: "/out/曲目A.mp3", Lyrics: "/out/曲目A.lrc"}
	mgr.tasks[task.ID] = task
	mgr.order = append(mgr.order, task.ID)

	for _, path := range []string{task.Output, task.Lyrics} {
		if !mgr.isResultPath("ownerA", path) {
			t.Fatalf("%s should be downloadable by its owner", path)
		}
		if mgr.isResultPath("ownerB", path) {
			t.Fatalf("%s must not be downloadable by another owner", path)
		}
	}
	if mgr.isResultPath("ownerA", "/etc/passwd") {
		t.Fatal("unrelated paths must be rejected")
	}
}
