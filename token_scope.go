package main

import (
	"errors"
	"fmt"
	"strings"
)

// tokenScope is what one installation token is minted for: a single repository,
// or every repository the owner's installation reaches when repository is empty.
type tokenScope struct {
	owner      string
	repository string
}

func (scope tokenScope) String() string {
	if scope.repository == "" {
		return scope.owner + "/*"
	}
	return scope.owner + "/" + scope.repository
}

// tokenScopeForCredentialRequest scopes a token to the repository in Git's request,
// or to --owner when Git sent no path.
func tokenScopeForCredentialRequest(request credentialRequest, config helperConfig) (tokenScope, bool) {
	if owner, repository, ok := parseRepositoryPath(request.path); ok {
		return tokenScope{owner: owner, repository: repository}, true
	}
	if config.owner != "" {
		return tokenScope{owner: config.owner}, true
	}
	return tokenScope{}, false
}

// tokenScopeForTokenAction reads --repo or --owner for the token action. Exactly one is required.
func tokenScopeForTokenAction(config helperConfig) (tokenScope, error) {
	switch {
	case config.repository != "" && config.owner != "":
		return tokenScope{}, errors.New("token takes --repo or --owner, not both")
	case config.repository != "":
		owner, repository, ok := parseRepositoryPath(config.repository)
		if !ok {
			return tokenScope{}, fmt.Errorf("--repo must look like owner/name, got %q", config.repository)
		}
		return tokenScope{owner: owner, repository: repository}, nil
	case config.owner != "":
		return tokenScope{owner: config.owner}, nil
	default:
		return tokenScope{}, errors.New("token needs --repo owner/name or --owner name")
	}
}

// parseRepositoryPath splits "owner/name", "owner/name.git", or "/owner/name/" into owner and name.
func parseRepositoryPath(path string) (owner string, repository string, ok bool) {
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	owner, repository, found := strings.Cut(path, "/")
	if !found || !accountNamePattern.MatchString(owner) || !repositoryNamePattern.MatchString(repository) {
		return "", "", false
	}
	if repository == "." || repository == ".." {
		return "", "", false
	}
	return owner, repository, true
}
