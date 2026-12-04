# git-credential-github-app

A Git credential helper that authenticates as a GitHub App. Each time Git needs
credentials for GitHub, it mints a short-lived installation token, scoped to the
one repository Git is talking to.

No personal access token, no SSH key, no bot account. The machine holds the app's
private key. Tokens expire after an hour. If the cache is available, the helper
reuses them until shortly before they expire.

## How it works

1. Git asks the helper for credentials and passes the repository path,
   such as `luxass/infra.git`.
2. The helper signs a JWT with the app's private key, finds the app's installation
   for that repository, and requests an installation token limited to that repository.
3. It answers Git with `x-access-token` and the token, and caches the token in a
   private file. Later Git commands reuse it until five minutes before it expires.
4. When GitHub rejects a credential, Git calls `erase` and the cached token is dropped.

## Install

Download the archive for your platform from the
[latest release](https://github.com/luxass/git-credential-github-app/releases/latest),
check it against `SHA256SUMS`, and put `git-credential-github-app` on `PATH`.
Releases cover Linux and macOS on amd64 and arm64. Each archive has a build attestation:

```sh
gh attestation verify git-credential-github-app_v0.1.0_linux_amd64.tar.gz --repo luxass/git-credential-github-app
```

With Go installed, `go install github.com/luxass/git-credential-github-app@latest` also works.

The binary must be named `git-credential-github-app`, so Git finds it as the helper `github-app`.

## Set up

1. Create a GitHub App with the permissions your job needs. For the check below,
   give it Contents: read and install it on one private test repository.
2. Save the app's private key on the machine with mode `0600`.
3. For a dedicated automation user, add this to that user's Git configuration:

```ini
[credential "https://github.com"]
	helper =
	helper = github-app --app-id 123456 --private-key ~/.config/github-app/key.pem
	useHttpPath = true
```

The empty `helper =` clears helpers Git read before this entry. Without that reset,
an earlier helper can supply a different credential. Git can also send the App
token to other configured helpers for storage after a successful operation.
On a shared user account, do not add this block to your global configuration.
Use the per-command configuration below for the automation job instead. It leaves
your regular helpers unchanged.

`useHttpPath` makes Git send the repository path so the helper can request a token
for that repository. If Git sends no path and you set `--owner`, the helper requests
a token for every repository the installation reaches. The helper declines an
invalid path even if you set `--owner`.

Remotes must use HTTPS. If an `url."git@github.com:".insteadOf` rule rewrites the URL,
Git bypasses the helper.

### Generate the Git configuration

`setup` prints the block for `github.com` with your App ID and an absolute key path.
It does not read the key, contact GitHub, or change any files:

```sh
git-credential-github-app setup --app-id 123456 --private-key ~/.config/github-app/key.pem
```

To apply it, run the same command with `--write --local` from an existing checkout.
This adds a configuration include to that repository, not to your global configuration.
If the repository already configures credential helpers or `useHttpPath`, `setup`
leaves it alone. Run `setup` without `--write` and review the block instead.
A local setup applies to the checkout after clone, not to the initial clone.

## Check the setup

Replace the App ID, key path, and URL with your own values. Use a private test
repository so the command cannot succeed with anonymous access:

```sh
env GIT_TERMINAL_PROMPT=0 GIT_ASKPASS=false git \
  -c credential.helper= \
  -c 'credential.https://github.com.helper=github-app --app-id 123456 --private-key ~/.config/github-app/key.pem' \
  -c credential.https://github.com.useHttpPath=true \
  ls-remote https://github.com/OWNER/PRIVATE-REPO.git
```

This command uses only the App helper and does not prompt for credentials. On
success, Git lists the repository's branches and tags without printing the token
or changing the repository. The configuration applies only to this command.

## How Git talks to the helper

Git runs `git-credential-github-app <options> get` and writes the request to its standard input,
one `key=value` per line:

```text
protocol=https
host=github.com
path=luxass/infra.git
```

The helper answers on standard output:

```text
username=x-access-token
password=ghs_...
password_expiry_utc=1764500000
```

For any other host it answers nothing, and Git tries its next helper. When GitHub rejects the
token, Git runs `erase` with the same request. Read more:

- [gitcredentials](https://git-scm.com/docs/gitcredentials): helper configuration and writing your own helper
- [git-credential](https://git-scm.com/docs/git-credential): the request and response format
- [Generating an installation access token](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app)

## Use with gh

`gh` has no credential-helper hook. It reads a token from `GH_TOKEN`, and installation
tokens expire after an hour. `exec` mints a token, clears every other GitHub token variable,
sets `GH_TOKEN`, and runs the command:

```sh
git-credential-github-app --app-id 123456 --private-key ~/.config/github-app/key.pem \
  exec --owner luxass -- gh pr list --repo luxass/infra
```

To give every `gh` call a fresh token, install a wrapper ahead of the real `gh` on `PATH`,
such as `/usr/local/bin/gh`. Call the real `gh` by its absolute path, or the wrapper calls itself:

```sh
#!/bin/sh
exec git-credential-github-app --app-id 123456 --private-key /home/me/.config/github-app/key.pem \
  exec --owner luxass -- /usr/bin/gh "$@"
```

`--owner` mints a token for every repository the installation reaches; `--repo owner/name`
limits it to one. `token` prints the same token instead of running a command.

## Options

| Option | Environment | Meaning |
| --- | --- | --- |
| `--app-id` | `GITHUB_APP_ID` | App ID or client ID |
| `--private-key` | `GITHUB_APP_PRIVATE_KEY_PATH` | Path to the app's PEM private key |
| `--permission name=level` | | Narrow the token, such as `contents=read`. Repeatable. Default: all of the app's permissions |
| `--host` | | Git host to answer for. Default `github.com` |
| `--api-url` | | API base URL. Default `https://api.github.com` |
| `--cache-dir` | | Token cache. Default: the user cache directory |
| `--owner` | | Fallback scope for `get`; scope for `token` and `exec` |
| `--repo owner/name` | | Scope for `token` and `exec` |

## Commits

Tokens authenticate pushes; they do not sign commits. To have commits shown as the app,
set the author to the app's bot user:

```ini
[user]
	name = your-app[bot]
	email = <bot user ID>+your-app[bot]@users.noreply.github.com
```

The bot user ID comes from `https://api.github.com/users/your-app%5Bbot%5D`.

## Security

- The private key is the long-lived secret. Anyone who can read it can mint tokens for
  every repository the app is installed on. Keep it at mode `0600` and rotate it in the
  app's settings if it leaks.
- The helper creates cache files with mode `0600` and cache directories with mode `0700`.
  If you set `--cache-dir`, use a dedicated directory under a path you control.
  The helper leaves existing permissions unchanged and skips a cache directory
  that is a symlink or grants access to other users. If it cannot write to the
  cache, it still uses the token it got from GitHub.
- The helper never prints tokens or keys in errors.

## Release

Releases come from [Release Please](https://github.com/googleapis/release-please) and need
[Conventional Commits](https://www.conventionalcommits.org) on `main`:

1. Every push to `main` opens or updates a release PR with the next version and changelog.
2. Merging the release PR creates the `v*` tag and a draft release.
3. The publish job waits for a maintainer to approve the `release-approval` environment. It then
   runs the tests, builds the four archives, writes `SHA256SUMS`, attests the archives, uploads them
   to the draft, and publishes it. A published release cannot change its assets.

## License

MIT
