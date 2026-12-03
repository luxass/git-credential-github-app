package tokencache

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luxass/git-credential-github-app/internal/githubapp"
)

func TestCacheCreatesPrivateDirectoryAndTokenFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	cache := New(dir)
	now := time.Now()
	token := githubapp.InstallationToken{Value: "ghs_test", ExpiresAt: now.Add(time.Hour)}
	if err := cache.Save("repo", token); err != nil {
		t.Fatal(err)
	}
	assertMode(t, dir, 0o700)
	assertMode(t, cache.pathFor("repo"), 0o600)
	if got, ok := cache.Load("repo", now); !ok || got.Value != token.Value || !got.ExpiresAt.Equal(token.ExpiresAt) {
		t.Fatalf("load = (%+v, %t), want the saved token", got, ok)
	}
}

func TestCacheLeavesSharedDirectoryAndItsEntriesAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	cache := New(dir)
	now := time.Now()
	token := githubapp.InstallationToken{Value: "ghs_test", ExpiresAt: now.Add(time.Hour)}
	if err := cache.Save("existing", token); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	if _, ok := cache.Load("existing", now); ok {
		t.Error("loaded a token from a shared directory")
	}
	if err := cache.Save("new", token); err == nil {
		t.Error("saved a token in a shared directory")
	}
	if err := cache.Remove("existing"); err != nil {
		t.Fatal(err)
	}
	assertMode(t, dir, 0o750)
	assertMode(t, cache.pathFor("existing"), 0o600)
	if _, err := os.Lstat(cache.pathFor("new")); !os.IsNotExist(err) {
		t.Fatalf("new entry should not exist, got %v", err)
	}
}

func TestCacheDoesNotFollowSymlinks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	now := time.Now()
	token := githubapp.InstallationToken{Value: "ghs_test", ExpiresAt: now.Add(time.Hour)}
	cache := New(dir)
	if err := cache.Save("existing", token); err != nil {
		t.Fatal(err)
	}

	linkedDir := filepath.Join(t.TempDir(), "linked-cache")
	if err := os.Symlink(dir, linkedDir); err != nil {
		t.Fatal(err)
	}
	linkedCache := New(linkedDir + string(os.PathSeparator))
	if _, ok := linkedCache.Load("existing", now); ok {
		t.Error("loaded a token through a symlinked cache directory")
	}
	if err := linkedCache.Save("new", token); err == nil {
		t.Error("saved a token through a symlinked cache directory")
	}
	if err := linkedCache.Remove("existing"); err != nil {
		t.Fatal(err)
	}
	assertMode(t, cache.pathFor("existing"), 0o600)

	if err := os.Symlink(cache.pathFor("existing"), cache.pathFor("alias")); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Load("alias", now); ok {
		t.Error("loaded a token from a symlinked cache file")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("permissions on %s = %04o, want %04o", path, got, want)
	}
}
