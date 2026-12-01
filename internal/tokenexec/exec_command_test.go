package tokenexec

import (
	"strings"
	"testing"
)

func TestCommandEnvironmentReplacesEveryTokenVariable(t *testing.T) {
	environment := commandEnvironmentWithToken(
		[]string{"PATH=/usr/bin", "GITHUB_TOKEN=old", "GH_TOKEN=old", execDepthEnv + "=1"},
		"ghs_new",
		2,
	)
	got := strings.Join(environment, " ")
	want := "PATH=/usr/bin GH_TOKEN=ghs_new " + execDepthEnv + "=2"
	if got != want {
		t.Fatalf("environment = %q, want %q", got, want)
	}
}
