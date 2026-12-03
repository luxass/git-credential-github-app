// Package tokencache stores GitHub App installation tokens in private files.
package tokencache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/luxass/git-credential-github-app/internal/githubapp"
)

// installationTokenRefreshMargin is how long before expiry a cached token counts as stale,
// so a long push never starts with a token that runs out midway.
const installationTokenRefreshMargin = 5 * time.Minute

// Cache keeps one private file per key, so parallel Git commands can reuse tokens.
type Cache struct {
	dir string
}

// New uses dir for cached tokens. Save creates the directory if needed.
func New(dir string) Cache {
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	return Cache{dir: dir}
}

func (cache Cache) pathFor(key string) string {
	digest := sha256.Sum256([]byte(key))
	return filepath.Join(cache.dir, hex.EncodeToString(digest[:])+".json")
}

// checkPrivateDirectory rejects symlinks and directories with group or other access.
func (cache Cache) checkPrivateDirectory() error {
	info, err := os.Lstat(cache.dir)
	if err != nil {
		return fmt.Errorf("token cache directory could not be inspected: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return errors.New("token cache needs a directory with no group or other permissions")
	}
	return nil
}

// Load returns a private token only if it expires more than five minutes after now.
// A missing, unsafe, unreadable, or stale entry is a cache miss, never an error.
func (cache Cache) Load(key string, now time.Time) (githubapp.InstallationToken, bool) {
	if err := cache.checkPrivateDirectory(); err != nil {
		return githubapp.InstallationToken{}, false
	}
	path := cache.pathFor(key)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return githubapp.InstallationToken{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return githubapp.InstallationToken{}, false
	}
	var token githubapp.InstallationToken
	if err := json.Unmarshal(data, &token); err != nil || token.Value == "" {
		return githubapp.InstallationToken{}, false
	}
	if !token.ExpiresAt.After(now.Add(installationTokenRefreshMargin)) {
		return githubapp.InstallationToken{}, false
	}
	return token, true
}

// Save writes a private token file and replaces it with one rename.
// It creates missing directories with mode 0700 and leaves existing modes unchanged.
func (cache Cache) Save(key string, token githubapp.InstallationToken) error {
	if err := os.MkdirAll(cache.dir, 0o700); err != nil {
		return fmt.Errorf("token cache directory could not be created: %w", err)
	}
	if err := cache.checkPrivateDirectory(); err != nil {
		return err
	}
	data, err := json.Marshal(token)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(cache.dir, ".token-*")
	if err != nil {
		return fmt.Errorf("token cache file could not be created: %w", err)
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("token cache file could not be written: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("token cache file could not be written: %w", err)
	}
	if err := os.Rename(temporary.Name(), cache.pathFor(key)); err != nil {
		return fmt.Errorf("token cache file could not be replaced: %w", err)
	}
	return nil
}

// Remove forgets the token for the key. It leaves unused directories alone.
func (cache Cache) Remove(key string) error {
	if err := cache.checkPrivateDirectory(); err != nil {
		return nil
	}
	err := os.Remove(cache.pathFor(key))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("token cache entry could not be removed: %w", err)
	}
	return nil
}
