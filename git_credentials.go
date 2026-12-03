package main

import (
	"context"
	"fmt"
	"io"

	"github.com/luxass/git-credential-github-app/internal/config"
	"github.com/luxass/git-credential-github-app/internal/gitcredential"
	"github.com/luxass/git-credential-github-app/internal/githubapp"
	"github.com/luxass/git-credential-github-app/internal/installation"
)

func handleGitCredential(ctx context.Context, action string, settings config.Settings, tokens installation.Tokens, stdin io.Reader, stdout, stderr io.Writer) error {
	request, err := gitcredential.ReadRequest(stdin)
	if err != nil {
		return err
	}
	if !request.MatchesHost(settings.Host) {
		return nil
	}

	scope := githubapp.Scope{Owner: settings.Owner}
	if request.HasPath {
		var ok bool
		scope, ok = githubapp.ParseRepositoryScope(request.Path)
		if !ok {
			if action == "get" {
				fmt.Fprintf(stderr, "%s: Git sent an invalid repository path; expected owner/repository\n", helperName)
			}
			return nil
		}
	} else if settings.Owner == "" {
		if action == "get" {
			fmt.Fprintf(stderr, "%s: Git sent no repository path; set credential.useHttpPath=true or pass --owner\n", helperName)
		}
		return nil
	}
	if action == "erase" {
		return tokens.Forget(scope)
	}

	token, err := tokens.Get(ctx, scope)
	if err != nil {
		return err
	}
	return gitcredential.WriteResponse(stdout, token.Value, token.ExpiresAt)
}
