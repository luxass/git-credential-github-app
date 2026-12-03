package gitcredential_test

import (
	"strings"
	"testing"
	"time"

	"github.com/luxass/git-credential-github-app/internal/gitcredential"
)

func TestReadRequestPathPresence(t *testing.T) {
	const header = "protocol=https\nhost=GITHUB.COM\n"
	cases := []struct {
		name     string
		fields   string
		wantPath string
		hasPath  bool
	}{
		{name: "omitted"},
		{name: "present but empty", fields: "path=\n", hasPath: true},
		{name: "present at end of input", fields: "path=owner/repo.git", wantPath: "owner/repo.git", hasPath: true},
		{name: "after blank line", fields: "\npath=owner/repo.git\n"},
		{name: "unknown attribute", fields: "unknown=value=with=equals\npath=owner/repo\n\n", wantPath: "owner/repo", hasPath: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := gitcredential.ReadRequest(strings.NewReader(header + tc.fields))
			if err != nil {
				t.Fatal(err)
			}
			if request.Path != tc.wantPath || request.HasPath != tc.hasPath {
				t.Fatalf("got path %q (present: %t), want %q (present: %t)", request.Path, request.HasPath, tc.wantPath, tc.hasPath)
			}
			if !request.MatchesHost("github.com") {
				t.Fatal("an uppercase HTTPS request host should match github.com")
			}
		})
	}
}

func TestReadRequestRejectsLineWithoutSeparator(t *testing.T) {
	_, err := gitcredential.ReadRequest(strings.NewReader("protocol=https\nhost=github.com\npath\n"))
	if err == nil {
		t.Fatal("expected an error for a credential field without an equals sign")
	}
}

func TestRequestMatchesOnlyHTTPSAndConfiguredHost(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		host     string
		want     bool
	}{
		{name: "configured host", protocol: "https", host: "git.example.com:8443", want: true},
		{name: "different port", protocol: "https", host: "git.example.com:443"},
		{name: "different host", protocol: "https", host: "github.com"},
		{name: "HTTP", protocol: "http", host: "git.example.com:8443"},
		{name: "SSH", protocol: "ssh", host: "git.example.com:8443"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := "protocol=" + tc.protocol + "\nhost=" + tc.host + "\n"
			request, err := gitcredential.ReadRequest(strings.NewReader(input))
			if err != nil {
				t.Fatal(err)
			}
			if got := request.MatchesHost("git.example.com:8443"); got != tc.want {
				t.Errorf("host match = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestWriteResponseIncludesExpiry(t *testing.T) {
	var output strings.Builder
	err := gitcredential.WriteResponse(&output, "ghs_test", time.Unix(1764500000, 0))
	if err != nil {
		t.Fatal(err)
	}
	const want = "username=x-access-token\npassword=ghs_test\npassword_expiry_utc=1764500000\n"
	if got := output.String(); got != want {
		t.Errorf("response = %q, want %q", got, want)
	}
}

func TestWriteResponseRejectsInvalidTokenWithoutWriting(t *testing.T) {
	cases := map[string]string{
		"empty":           "",
		"line feed":       "ghs_test\nsecond-line",
		"carriage return": "ghs_test\rsecond-line",
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			if err := gitcredential.WriteResponse(&output, token, time.Unix(1764500000, 0)); err == nil {
				t.Error("expected an error for an invalid token")
			}
			if output.Len() != 0 {
				t.Errorf("invalid token produced a response: %q", output.String())
			}
		})
	}
}
