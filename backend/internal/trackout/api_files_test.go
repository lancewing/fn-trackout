package trackout

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResultFileDownloadIsOwnerScoped(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "曲目A.mp3")
	if err := os.WriteFile(output, []byte("audio bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	guard := NewPathGuard([]string{dir})
	mgr := NewManager(Config{Concurrency: 1}, guard, nil, nil)
	defer func() { close(mgr.queue) }()
	task := &Task{ID: "task-1", Owner: "ownerA", Status: "done", Output: output}
	mgr.tasks[task.ID] = task
	mgr.order = append(mgr.order, task.ID)

	request := httptest.NewRequest(http.MethodGet, "/api/files?path="+url.QueryEscape(output), nil)
	request.Header.Set("X-Trim-Userid", "ownerA")
	recorder := httptest.NewRecorder()
	handleResultFile(recorder, request, mgr, guard)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "audio bytes") {
		t.Fatalf("owner download = %d %q", recorder.Code, recorder.Body.String())
	}

	other := httptest.NewRequest(http.MethodGet, "/api/files?path="+url.QueryEscape(output), nil)
	other.Header.Set("X-Trim-Userid", "ownerB")
	recorder = httptest.NewRecorder()
	handleResultFile(recorder, other, mgr, guard)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("other owner download = %d, want 403", recorder.Code)
	}
}
