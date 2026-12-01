package githubapp

import "testing"

func TestParseRepositoryScope(t *testing.T) {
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
		scope, ok := ParseRepositoryScope(input)
		got := ""
		if ok {
			got = scope.String()
		}
		if got != want {
			t.Errorf("ParseRepositoryScope(%q) = %q, want %q", input, got, want)
		}
	}
}
