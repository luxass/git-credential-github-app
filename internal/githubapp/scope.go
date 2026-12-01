package githubapp

import (
	"regexp"
	"strings"
)

var (
	accountNamePattern    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	repositoryNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// IsAccountName reports whether name has the form of a GitHub user or organization name.
func IsAccountName(name string) bool {
	return accountNamePattern.MatchString(name)
}

// ParseRepositoryScope accepts Git paths such as owner/name, owner/name.git, or /owner/name/.
func ParseRepositoryScope(path string) (Scope, bool) {
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	owner, repository, found := strings.Cut(path, "/")
	if !found || !IsAccountName(owner) || !repositoryNamePattern.MatchString(repository) || repository == "." || repository == ".." {
		return Scope{}, false
	}
	return Scope{Owner: owner, Repository: repository}, true
}

// Scope identifies one repository, or the owner's entire installation if Repository is empty.
type Scope struct {
	Owner      string
	Repository string
}

// String returns the scope as owner/repository or owner/*.
func (scope Scope) String() string {
	if scope.Repository == "" {
		return scope.Owner + "/*"
	}
	return scope.Owner + "/" + scope.Repository
}
