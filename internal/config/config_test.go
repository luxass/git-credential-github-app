package config

import (
	"strings"
	"testing"
)

func TestOnlyExecAcceptsACommand(t *testing.T) {
	invocation, err := Parse("git-credential-github-app", []string{"--cache-dir", t.TempDir(), "exec", "--owner", "luxass", "--", "gh", "pr", "list"})
	if err != nil || invocation.Action != "exec" || strings.Join(invocation.Command, " ") != "gh pr list" {
		t.Fatalf("exec parse: action=%q command=%q err=%v", invocation.Action, invocation.Command, err)
	}
	if _, err := Parse("git-credential-github-app", []string{"--cache-dir", t.TempDir(), "token", "--owner", "luxass", "--", "gh"}); err == nil {
		t.Fatal("token must reject a command after --")
	}
}
