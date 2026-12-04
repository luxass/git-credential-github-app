package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const githubHelperKey = "credential.https://github.com.helper"

func TestSetupPrintsGitConfigWithoutReadingKeyOrWritingConfig(t *testing.T) {
	repo := initSetupTestRepository(t)
	keyPath := filepath.Join(repo, `key with 'quotes' and "slashes\".pem`)
	before := readSetupTestFile(t, filepath.Join(repo, ".git", "config"))

	status, stdout, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", keyPath)
	if status != 0 {
		t.Fatalf("setup failed: %s", stderr)
	}
	if after := readSetupTestFile(t, filepath.Join(repo, ".git", "config")); after != before {
		t.Fatal("printing setup changed Git configuration")
	}

	configPath := filepath.Join(t.TempDir(), "credentials.ini")
	if err := os.WriteFile(configPath, []byte(stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	helpers := runSetupTestGit(t, "config", "--file", configPath, "--get-all", githubHelperKey)
	reset, helper, ok := strings.Cut(helpers, "\n")
	if !ok || reset != "" {
		t.Fatalf("expected an empty helper entry followed by the App helper, got %q", helpers)
	}
	// Use a shell to split the helper as Git does, without running the helper.
	command := exec.Command("sh", "-c", "set -- "+strings.TrimSuffix(helper, "\n")+`; printf '%s\n' "$@"`)
	args, err := command.CombinedOutput()
	if err != nil || string(args) != "github-app\n--app-id\n123456\n--private-key\n"+keyPath+"\n" {
		t.Fatalf("unexpected helper arguments: %q, err=%v", args, err)
	}
}

func TestSetupWritesOnlyLocalGitConfig(t *testing.T) {
	_ = initSetupTestRepository(t)
	globalPath := os.Getenv("GIT_CONFIG_GLOBAL")
	runSetupTestGit(t, "config", "--global", "--add", "credential.helper", "some-helper")
	globalBefore := readSetupTestFile(t, globalPath)

	status, _, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local")
	if status != 0 {
		t.Fatalf("setup failed: %s", stderr)
	}
	helpers := runSetupTestGit(t, "config", "--local", "--includes", "--get-all", githubHelperKey)
	if !strings.HasPrefix(helpers, "\ngithub-app ") {
		t.Fatalf("expected a helper reset followed by the App helper, got %q", helpers)
	}
	useHTTPPath := runSetupTestGit(t, "config", "--get-urlmatch", "credential.useHttpPath", "https://github.com/owner/repo.git")
	if useHTTPPath != "true\n" {
		t.Fatalf("credential.useHttpPath = %q, want true", useHTTPPath)
	}
	if globalAfter := readSetupTestFile(t, globalPath); globalAfter != globalBefore {
		t.Fatal("setup changed global Git configuration")
	}
}

func TestSetupRefusesExistingLocalCredentialSettings(t *testing.T) {
	repo := initSetupTestRepository(t)
	runSetupTestGit(t, "config", "--local", "--add", "credential.helper", "existing-helper")
	configPath := filepath.Join(repo, ".git", "config")
	before := readSetupTestFile(t, configPath)

	status, _, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local")
	if status == 0 || !strings.Contains(stderr, "repository already configures credential helpers") {
		t.Fatalf("expected a config conflict, got status %d: %s", status, stderr)
	}
	if after := readSetupTestFile(t, configPath); after != before {
		t.Fatal("setup changed Git configuration despite a conflict")
	}
}

func TestSetupRemovesIncludeWhenGitCannotWriteConfig(t *testing.T) {
	repo := initSetupTestRepository(t)
	gitDir := filepath.Join(repo, ".git")
	if err := os.WriteFile(filepath.Join(gitDir, "config.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	status, _, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local")
	if status == 0 || !strings.Contains(stderr, "register repository credential include") {
		t.Fatalf("expected a Git config write failure, got status %d: %s", status, stderr)
	}
	if _, err := os.Stat(filepath.Join(gitDir, "github-app-credentials.inc")); !os.IsNotExist(err) {
		t.Fatalf("expected unused include to be removed, stat error: %v", err)
	}
}

func TestOnlySetupAcceptsWriteAndLocalTogether(t *testing.T) {
	for _, args := range [][]string{{"setup", "--write"}, {"setup", "--local"}, {"get", "--write", "--local"}} {
		status, stdout, _ := runSetupTestCommand(args...)
		if status != 2 || stdout != "" {
			t.Errorf("run(%v) = status %d, stdout %q; want usage error", args, status, stdout)
		}
	}
}

func initSetupTestRepository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := t.TempDir()
	t.Chdir(repo)
	runSetupTestGit(t, "init", "--quiet")
	return repo
}

func runSetupTestGit(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func readSetupTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func runSetupTestCommand(args ...string) (status int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	status = run(args, strings.NewReader(""), &out, &errOut)
	return status, out.String(), errOut.String()
}
