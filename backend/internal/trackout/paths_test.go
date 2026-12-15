package trackout

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func setupTree(t *testing.T) (string, *PathGuard) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "movie.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "song.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, NewPathGuard([]string{root})
}

func TestResolveRejectsTraversalAndOutside(t *testing.T) {
	root, guard := setupTree(t)
	if _, err := guard.Resolve(filepath.Join(root, "..", "outside")); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
	other := t.TempDir()
	if _, err := guard.Resolve(filepath.Join(other, "movie.mp4")); err == nil {
		t.Fatal("expected outside path to be rejected")
	}
	if _, err := guard.Resolve(filepath.Join(root, "movie.mp4")); err != nil {
		t.Fatalf("authorized path rejected: %v", err)
	}
}

func TestListDirFiltersVideosAndDirectories(t *testing.T) {
	root, guard := setupTree(t)
	entries, err := guard.ListDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(entries), entries)
	}
	if !entries[0].IsDir || filepath.Base(entries[0].Path) != "sub" {
		t.Fatalf("first entry should be sub directory: %+v", entries[0])
	}
	if filepath.Base(entries[1].Path) != "movie.mp4" || entries[1].Title != "movie" {
		t.Fatalf("second entry should be the video with a title: %+v", entries[1])
	}
}

func TestScanRecursive(t *testing.T) {
	root, guard := setupTree(t)
	shallow, err := guard.Scan(context.Background(), []string{root}, false, nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(shallow) != 1 {
		t.Fatalf("shallow scan = %d files, want 1", len(shallow))
	}
	deep, err := guard.Scan(context.Background(), []string{root}, true, nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(deep) != 2 {
		t.Fatalf("recursive scan = %d files, want 2", len(deep))
	}
}

func TestScanExcludeKeywords(t *testing.T) {
	root, guard := setupTree(t)
	files, err := guard.Scan(context.Background(), []string{root}, true, nil, 0, 0, []string{"movie"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(files[0].Path) != "song.mkv" {
		t.Fatalf("exclude filter failed: %+v", files)
	}
}

func TestValidateOutputDir(t *testing.T) {
	root, guard := setupTree(t)
	if _, err := guard.ValidateOutputDir(root); err != nil {
		t.Fatalf("writable directory rejected: %v", err)
	}
	if _, err := guard.ValidateOutputDir(filepath.Join(root, "missing")); err == nil {
		t.Fatal("missing output directory should be rejected")
	}
}

func TestValidateOutputDirForOwnerAcceptsGrant(t *testing.T) {
	_, guard := setupTree(t)
	grantedDir := t.TempDir()

	if _, err := guard.ValidateOutputDir(grantedDir); err == nil {
		t.Fatal("global guard should not accept a per-user output grant")
	}
	if _, err := guard.ValidateOutputDirForOwner("ownerA", grantedDir); err == nil {
		t.Fatal("ungranted owner should not use the output directory")
	}

	guard.GrantPaths("ownerA", []string{grantedDir})
	if _, err := guard.ValidateOutputDirForOwner("ownerA", grantedDir); err != nil {
		t.Fatalf("granted output directory rejected: %v", err)
	}
	if _, err := guard.ValidateOutputDirForOwner("ownerB", grantedDir); err == nil {
		t.Fatal("other owner should not use the granted output directory")
	}
}

func TestGrantsAreOwnerScoped(t *testing.T) {
	_, guard := setupTree(t)
	grantedDir := t.TempDir()
	grantedFile := filepath.Join(grantedDir, "曲目A.mkv")
	if err := os.WriteFile(grantedFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if paths := guard.GrantPaths("ownerA", []string{grantedDir}); len(paths) != 1 {
		t.Fatalf("grant result = %+v, want one path", paths)
	}
	if _, err := guard.ResolveForOwner("ownerA", grantedFile); err != nil {
		t.Fatalf("owner grant rejected: %v", err)
	}
	if _, err := guard.ResolveForOwner("ownerB", grantedFile); err == nil {
		t.Fatal("other owner should not see the grant")
	}
	if _, err := guard.Resolve(grantedFile); err == nil {
		t.Fatal("global guard should not see a per-user grant")
	}
	found := false
	for _, root := range guard.RootsForOwner("ownerA") {
		if root == grantedDir {
			found = true
		}
	}
	if !found {
		t.Fatalf("granted directory missing from owner roots: %+v", guard.RootsForOwner("ownerA"))
	}
	for _, root := range guard.RootsForOwner("ownerB") {
		if root == grantedDir {
			t.Fatal("granted directory leaked to another owner")
		}
	}

	guard.GrantPaths("ownerC", []string{grantedFile})
	if _, err := guard.ResolveForOwner("ownerC", grantedFile); err != nil {
		t.Fatalf("granted file rejected: %v", err)
	}
	if _, err := guard.ResolveForOwner("ownerC", filepath.Join(grantedDir, "other.mkv")); err == nil {
		t.Fatal("a file grant must not authorize its parent directory")
	}
}
