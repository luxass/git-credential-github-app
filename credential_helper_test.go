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

// fakeGitHubAPI answers the two endpoints the helper calls and counts minted tokens.
type fakeGitHubAPI struct {
	server       *httptest.Server
	tokensMinted atomic.Int32
	lastBody     atomic.Value
}

func newFakeGitHubAPI(t *testing.T) *fakeGitHubAPI {
	t.Helper()
	api := &fakeGitHubAPI{}
	api.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasPrefix(request.Header.Get("Authorization"), "Bearer ") {
			http.Error(writer, `{"message":"no JWT"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/repos/luxass/infra/installation":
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

func writeTestPrivateKey(t *testing.T) (string, *rsa.PrivateKey) {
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
	return path, key
}

func runHelperForTest(t *testing.T, args []string, input string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runCredentialHelper(args, strings.NewReader(input), &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func TestGetMintsRepositoryTokenAndReusesTheCache(t *testing.T) {
	api := newFakeGitHubAPI(t)
	keyPath, _ := writeTestPrivateKey(t)
	args := []string{"--app-id", "123", "--private-key", keyPath, "--api-url", api.server.URL, "--cache-dir", t.TempDir()}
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

func TestGetIgnoresOtherHosts(t *testing.T) {
	stdout, stderr, code := runHelperForTest(t, []string{"--cache-dir", t.TempDir(), "get"}, "protocol=https\nhost=gitlab.com\npath=a/b.git\n")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("other hosts must get no answer: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestGetReportsMissingInstallation(t *testing.T) {
	api := newFakeGitHubAPI(t)
	keyPath, _ := writeTestPrivateKey(t)
	args := []string{"--app-id", "123", "--private-key", keyPath, "--api-url", api.server.URL, "--cache-dir", t.TempDir(), "get"}
	_, stderr, code := runHelperForTest(t, args, "protocol=https\nhost=github.com\npath=luxass/missing\n")
	if code != 1 || !strings.Contains(stderr, "GitHub App is not installed for luxass/missing") {
		t.Fatalf("expected a missing installation error, got code=%d stderr=%q", code, stderr)
	}
}

func TestSignAppJWTVerifiesWithThePublicKey(t *testing.T) {
	_, key := writeTestPrivateKey(t)
	jwt, err := signAppJWT("123", key, time.Unix(1_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	if err := verifyTestJWTSignature(parts, &key.PublicKey); err != nil {
		t.Fatal(err)
	}
}

func TestCommandEnvironmentReplacesEveryTokenVariable(t *testing.T) {
	environment := commandEnvironmentWithToken(
		[]string{"PATH=/usr/bin", "GITHUB_TOKEN=old", "GH_TOKEN=old", execDepthEnv + "=1"},
		installationToken{Value: "ghs_new"},
		2,
	)
	got := strings.Join(environment, " ")
	want := "PATH=/usr/bin GH_TOKEN=ghs_new " + execDepthEnv + "=2"
	if got != want {
		t.Fatalf("environment = %q, want %q", got, want)
	}
}

func TestOnlyExecAcceptsACommand(t *testing.T) {
	_, action, command, err := parseHelperArgs([]string{"--cache-dir", t.TempDir(), "exec", "--owner", "luxass", "--", "gh", "pr", "list"})
	if err != nil || action != "exec" || strings.Join(command, " ") != "gh pr list" {
		t.Fatalf("exec parse: action=%q command=%q err=%v", action, command, err)
	}
	if _, _, _, err := parseHelperArgs([]string{"--cache-dir", t.TempDir(), "token", "--owner", "luxass", "--", "gh"}); err == nil {
		t.Fatal("token must reject a command after --")
	}
}

func TestParseRepositoryPath(t *testing.T) {
	cases := map[string]string{
		"luxass/infra.git":   "luxass/infra",
		"/luxass/infra/":     "luxass/infra",
		"luxass/my.repo.git": "luxass/my.repo",
		"luxass":             "",
		"luxass/infra/extra": "",
		"luxass/..":          "",
		"-bad/infra":         "",
	}
	for input, want := range cases {
		owner, repository, ok := parseRepositoryPath(input)
		got := ""
		if ok {
			got = owner + "/" + repository
		}
		if got != want {
			t.Errorf("parseRepositoryPath(%q) = %q, want %q", input, got, want)
		}
	}
}
