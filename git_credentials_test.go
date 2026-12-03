package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGitHubAPI answers installation lookups and counts minted tokens.
type fakeGitHubAPI struct {
	server       *httptest.Server
	requests     atomic.Int32
	tokensMinted atomic.Int32
	lastBody     atomic.Value
}

func newFakeGitHubAPI(t *testing.T) *fakeGitHubAPI {
	t.Helper()
	api := &fakeGitHubAPI{}
	api.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		api.requests.Add(1)
		if !strings.HasPrefix(request.Header.Get("Authorization"), "Bearer ") {
			http.Error(writer, `{"message":"no JWT"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/repos/luxass/infra/installation":
			writer.Write([]byte(`{"id": 42}`))
		case request.Method == http.MethodGet && request.URL.Path == "/users/luxass/installation":
			writer.Write([]byte(`{"id": 42}`))
		case request.Method == http.MethodGet && request.URL.Path == "/repos/luxass/missing/installation":
			http.Error(writer, `{"message":"Not Found"}`, http.StatusNotFound)
		case request.Method == http.MethodPost && request.URL.Path == "/app/installations/42/access_tokens":
			var body map[string]any
			json.NewDecoder(request.Body).Decode(&body)
			api.lastBody.Store(body)
			number := api.tokensMinted.Add(1)
			json.NewEncoder(writer).Encode(map[string]any{
				"token":      "ghs_test" + string(rune('0'+number)),
				"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			})
		default:
			http.Error(writer, `{"message":"unexpected"}`, http.StatusTeapot)
		}
	}))
	t.Cleanup(api.server.Close)
	return api
}

func writeTestPrivateKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runHelperForTest(t *testing.T, args []string, input string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader(input), &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func TestGetUsesRepositoryScopeEvenWithOwnerFallback(t *testing.T) {
	api := newFakeGitHubAPI(t)
	keyPath := writeTestPrivateKey(t)
	args := []string{"--app-id", "123", "--private-key", keyPath, "--api-url", api.server.URL, "--cache-dir", filepath.Join(t.TempDir(), "cache"), "--owner", "other-owner"}
	input := "protocol=https\nhost=github.com\npath=luxass/infra.git\n\n"

	stdout, stderr, code := runHelperForTest(t, append(args, "get"), input)
	if code != 0 {
		t.Fatalf("get exited %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "username=x-access-token\npassword=ghs_test1\n") || !strings.Contains(stdout, "password_expiry_utc=") {
		t.Fatalf("unexpected credential response: %q", stdout)
	}
	body := api.lastBody.Load().(map[string]any)
	if repositories, _ := json.Marshal(body["repositories"]); string(repositories) != `["infra"]` {
		t.Fatalf("token was not scoped to the repository: %s", repositories)
	}

	stdout, _, _ = runHelperForTest(t, append(args, "get"), input)
	if !strings.Contains(stdout, "password=ghs_test1\n") || api.tokensMinted.Load() != 1 {
		t.Fatalf("second get should reuse the cached token, minted %d", api.tokensMinted.Load())
	}

	if _, stderr, code := runHelperForTest(t, append(args, "erase"), input); code != 0 {
		t.Fatalf("erase exited %d: %s", code, stderr)
	}
	stdout, _, _ = runHelperForTest(t, append(args, "get"), input)
	if !strings.Contains(stdout, "password=ghs_test2\n") {
		t.Fatalf("get after erase should mint a new token: %q", stdout)
	}
}

func TestGetUsesMintedTokenWhenCacheCannotBeWritten(t *testing.T) {
	api := newFakeGitHubAPI(t)
	keyPath := writeTestPrivateKey(t)
	cacheDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(cacheDir, []byte("leave me alone"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--app-id", "123", "--private-key", keyPath, "--api-url", api.server.URL, "--cache-dir", cacheDir, "get"}
	const request = "protocol=https\nhost=github.com\npath=luxass/infra.git\n\n"

	for _, want := range []string{"password=ghs_test1\n", "password=ghs_test2\n"} {
		stdout, stderr, code := runHelperForTest(t, args, request)
		if code != 0 || stderr != "" || !strings.Contains(stdout, want) {
			t.Fatalf("get should return a new token without a cache: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	}
	data, err := os.ReadFile(cacheDir)
	if err != nil || string(data) != "leave me alone" {
		t.Fatalf("file at the cache path changed: data=%q, err=%v", data, err)
	}
}

func TestGitCredentialOwnerFallbackRequiresMissingPath(t *testing.T) {
	api := newFakeGitHubAPI(t)
	keyPath := writeTestPrivateKey(t)
	args := []string{"--app-id", "123", "--private-key", keyPath, "--api-url", api.server.URL, "--cache-dir", filepath.Join(t.TempDir(), "cache"), "--owner", "luxass"}
	const request = "protocol=https\nhost=github.com\n"

	invalidPaths := []string{"path=\n", "path=infra\n", "path=luxass/infra/extra\n", "path=luxass/..\n"}
	for _, path := range invalidPaths {
		stdout, stderr, code := runHelperForTest(t, append(args, "get"), request+path+"\n")
		if code != 0 || stdout != "" || !strings.Contains(stderr, "invalid repository path") {
			t.Errorf("get with %q must decline: code=%d stdout=%q stderr=%q", path, code, stdout, stderr)
		}
	}
	if count := api.requests.Load(); count != 0 {
		t.Fatalf("invalid paths must not contact GitHub, got %d requests", count)
	}

	stdout, stderr, code := runHelperForTest(t, append(args, "get"), request+"\n")
	if code != 0 || !strings.Contains(stdout, "password=ghs_test1\n") {
		t.Fatalf("get without a path should use --owner: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	body := api.lastBody.Load().(map[string]any)
	if _, ok := body["repositories"]; ok {
		t.Fatalf("owner fallback should not request a repository filter: %v", body)
	}

	for _, path := range invalidPaths {
		if _, stderr, code := runHelperForTest(t, append(args, "erase"), request+path+"\n"); code != 0 {
			t.Errorf("erase with %q exited %d: %s", path, code, stderr)
		}
	}
	stdout, stderr, code = runHelperForTest(t, append(args, "get"), request+"\n")
	if code != 0 || !strings.Contains(stdout, "password=ghs_test1\n") || api.tokensMinted.Load() != 1 {
		t.Fatalf("erase with an invalid path must preserve the owner token: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	if _, stderr, code := runHelperForTest(t, append(args, "erase"), request+"\n"); code != 0 {
		t.Fatalf("erase without a path exited %d: %s", code, stderr)
	}
	stdout, stderr, code = runHelperForTest(t, append(args, "get"), request+"\n")
	if code != 0 || !strings.Contains(stdout, "password=ghs_test2\n") || api.tokensMinted.Load() != 2 {
		t.Fatalf("erase without a path must clear the owner token: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestGetWithoutPathOrOwnerDeclines(t *testing.T) {
	args := []string{"--cache-dir", t.TempDir(), "get"}
	stdout, stderr, code := runHelperForTest(t, args, "protocol=https\nhost=github.com\n\n")
	if code != 0 || stdout != "" || !strings.Contains(stderr, "Git sent no repository path") {
		t.Fatalf("get without a path or --owner must decline: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestGetIgnoresOtherHosts(t *testing.T) {
	stdout, stderr, code := runHelperForTest(t, []string{"--cache-dir", t.TempDir(), "get"}, "protocol=https\nhost=gitlab.com\npath=a/b.git\n")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("other hosts must get no answer: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestGetDoesNotFallBackWhenRepositoryInstallationIsMissing(t *testing.T) {
	api := newFakeGitHubAPI(t)
	keyPath := writeTestPrivateKey(t)
	args := []string{"--app-id", "123", "--private-key", keyPath, "--api-url", api.server.URL, "--cache-dir", t.TempDir(), "--owner", "luxass", "get"}
	stdout, stderr, code := runHelperForTest(t, args, "protocol=https\nhost=github.com\npath=luxass/missing\n")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "GitHub App is not installed for luxass/missing") {
		t.Fatalf("expected a missing installation error, got code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if count := api.requests.Load(); count != 1 {
		t.Fatalf("only the repository lookup should run, got %d requests", count)
	}
}
