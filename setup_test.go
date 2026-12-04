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
	for _, tc := range []struct {
		name       string
		additional string
		include    string
		worktree   bool
	}{
		{name: "generic helper", additional: "[credential]\n\thelper = existing-helper\n"},
		{name: "quoted helper with mixed-case keys", additional: "[CrEdEnTiAl \"https://github.com\"]\n\tHeLpEr = \"existing-helper\" # keep\n"},
		{name: "repository-specific useHttpPath", additional: "[credential \"https://github.com/owner/repo.git\"]\n\tuseHttpPath = false\n"},
		{name: "include", additional: "[include]\n\tpath = existing.inc\n", include: "[credential]\n\thelper = existing-helper\n"},
		{name: "matching conditional include", additional: "[includeIf \"gitdir:**/.git\"]\n\tpath = existing.inc\n", include: "[credential]\n\thelper = existing-helper\n"},
		{name: "current worktree config", worktree: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := initSetupTestRepository(t)
			gitDir := filepath.Join(repo, ".git")
			configPath := filepath.Join(gitDir, "config")
			if tc.worktree {
				runSetupTestGit(t, "config", "--local", "extensions.worktreeConfig", "true")
				runSetupTestGit(t, "config", "--worktree", "credential.helper", "existing-helper")
			}
			before := readSetupTestFile(t, configPath) + tc.additional
			if err := os.WriteFile(configPath, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.include != "" {
				if err := os.WriteFile(filepath.Join(gitDir, "existing.inc"), []byte(tc.include), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			status, _, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local")
			if status == 0 || !strings.Contains(stderr, "repository already configures credential helpers") {
				t.Fatalf("expected a config conflict, got status %d: %s", status, stderr)
			}
			if after := readSetupTestFile(t, configPath); after != before {
				t.Fatal("setup changed Git configuration despite a conflict")
			}
			if _, err := os.Stat(filepath.Join(gitDir, "github-app-credentials.inc")); !os.IsNotExist(err) {
				t.Fatalf("expected no new include file, stat error: %v", err)
			}
		})
	}
}

func TestSetupSelectsAppHelperOnlyForGitHubHTTPS(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
	}{
		{name: "generic helper"},
		{name: "GitHub helper", config: "[credential \"https://github.com\"]\n\thelper = existing-helper\n\tuseHttpPath = false\n"},
		{name: "exact repository helper", config: "[credential \"https://github.com/owner/repo.git\"]\n\thelper = existing-helper\n\tuseHttpPath = false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initSetupTestRepository(t)
			t.Setenv("GIT_TERMINAL_PROMPT", "0")
			t.Setenv("GIT_ASKPASS", "false")
			binDir := t.TempDir()
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			for name, script := range map[string]string{
				"existing-helper": `printf 'username=existing-helper\npassword=dummy\n'`,
				"github-app": `while IFS= read -r line && [ -n "$line" ]; do
  if [ "$line" = 'path=owner/repo.git' ]; then
    printf 'username=app-with-path\npassword=dummy\n'
    exit 0
  fi
done
printf 'username=app-without-path\npassword=dummy\n'`,
			} {
				if err := os.WriteFile(filepath.Join(binDir, "git-credential-"+name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			globalConfig := "[credential]\n\thelper = existing-helper\n" + tc.config
			if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte(globalConfig), 0o600); err != nil {
				t.Fatal(err)
			}
			status, _, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local")
			if status != 0 {
				t.Fatalf("setup failed: %s", stderr)
			}

			for _, request := range []struct{ protocol, host, user string }{
				{protocol: "https", host: "github.com", user: "app-with-path"},
				{protocol: "http", host: "github.com", user: "existing-helper"},
				{protocol: "https", host: "gitlab.com", user: "existing-helper"},
			} {
				command := exec.Command("git", "credential", "fill")
				command.Stdin = strings.NewReader("protocol=" + request.protocol + "\nhost=" + request.host + "\npath=owner/repo.git\n\n")
				out, err := command.CombinedOutput()
				if err != nil || !strings.Contains(string(out), "\nusername="+request.user+"\n") {
					t.Errorf("git credential fill for %s://%s: expected user %s, got %q (%v)", request.protocol, request.host, request.user, out, err)
				}
			}
		})
	}
}

func TestSetupLeavesUnmatchedConditionalIncludeInPlace(t *testing.T) {
	repo := initSetupTestRepository(t)
	gitDir := filepath.Join(repo, ".git")
	if err := os.WriteFile(filepath.Join(gitDir, "other-checkout.inc"), []byte("[credential]\n\thelper = existing-helper\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const includeKey = "includeIf.gitdir:/not-the-current-checkout/.path"
	runSetupTestGit(t, "config", "--local", "--add", includeKey, "other-checkout.inc")

	status, _, stderr := runSetupTestCommand("setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local")
	if status != 0 {
		t.Fatalf("setup failed: %s", stderr)
	}
	if got := runSetupTestGit(t, "config", "--local", "--get-all", includeKey); got != "other-checkout.inc\n" {
		t.Fatalf("conditional include = %q, want other-checkout.inc", got)
	}
}

func TestSetupRepeatDoesNotChangeGitConfig(t *testing.T) {
	repo := initSetupTestRepository(t)
	args := []string{"setup", "--app-id", "123456", "--private-key", "key.pem", "--write", "--local"}
	if status, _, stderr := runSetupTestCommand(args...); status != 0 {
		t.Fatalf("setup failed: %s", stderr)
	}
	configPath := filepath.Join(repo, ".git", "config")
	before := readSetupTestFile(t, configPath)
	if status, _, stderr := runSetupTestCommand(args...); status == 0 {
		t.Fatalf("expected repeat setup to refuse existing settings, got status %d: %s", status, stderr)
	}
	if after := readSetupTestFile(t, configPath); after != before {
		t.Fatal("repeat setup changed Git configuration")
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
