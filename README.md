# Upsun CLI

The command-line interface for [Upsun](https://upsun.com).

Use it to manage Upsun projects from the terminal: generate and validate project configuration, create and branch environments, deploy with Git, SSH into apps, view logs, open tunnels to services, and manage backups, variables, domains and users.

## Install

### Installer script

On Linux, macOS, or the Windows Subsystem for Linux (WSL), run:

```console
curl -fsSL https://raw.githubusercontent.com/upsun/cli/main/installer.sh | bash
```

The script uses apt, yum, or apk on Linux, or Homebrew on macOS, if available, or else downloads the binary. For its options, and to add the package repositories yourself, see [docs/install.md](docs/install.md).

### Windows

On Windows, install the CLI in WSL with the installer script above.

To install it on Windows itself, use [winget](https://learn.microsoft.com/windows/package-manager/winget/):

```console
winget install Upsun.CLI
```

Or use [Scoop](https://scoop.sh/), which needs Git to add a bucket:

```console
scoop install git
scoop bucket add upsun https://github.com/upsun/homebrew-tap.git
scoop install upsun
```

### Homebrew

```console
brew install upsun/tap/upsun-cli
```

### npm

```console
npm install -g upsun
```

npm installs don't set up shell completion. For the package's requirements, see [docs/install.md](docs/install.md#npm).

### Nix

```console
nix profile install nixpkgs#upsun
```

### Docker

```console
docker run --rm -it ghcr.io/upsun/cli
```

### GitHub Actions

Install the CLI in a workflow with [upsun/setup-cli](https://github.com/upsun/setup-cli), and pass an API token to the steps that need it. For example, to push to a staging environment:

```yaml
- uses: actions/checkout@v7
  with:
    fetch-depth: 0 # Pushing a shallow clone may be rejected.
- uses: upsun/setup-cli@v1
- env:
    UPSUN_CLI_TOKEN: ${{ secrets.UPSUN_CLI_TOKEN }}
    PROJECT_ID: ${{ vars.UPSUN_PROJECT_ID }}
  run: upsun push --project "$PROJECT_ID" --target staging
```

### Manual installation

For manual installation, you can also [download the latest binaries](https://github.com/upsun/cli/releases/latest).

To try unreleased changes, install the [nightly build](docs/development.md#nightly-builds) with `VERSION=nightly` (see [docs/install.md](docs/install.md#examples)).

## Getting started

```console
upsun login            # Log in, in a browser
upsun projects         # List your projects
upsun get <project>    # Clone a project's repository
upsun list             # List all commands
```

On a remote machine, `upsun login` shows a URL to open in a browser on your own machine. If the browser then fails to load a page on `127.0.0.1`, paste the full URL of that page into the terminal.

For more, see the [CLI documentation](https://developer.upsun.com/cli).

## Upgrade

Upgrade with the tool you installed the CLI with:

| Method | Command |
|---|---|
| Installer script | `curl -fsSL https://raw.githubusercontent.com/upsun/cli/main/installer.sh \| bash` |
| winget | `winget upgrade Upsun.CLI` |
| Scoop | `scoop update upsun` |
| Homebrew | `brew update && brew upgrade upsun/tap/upsun-cli` |
| npm | `npm install -g upsun@latest` |
| apt, dnf/yum, apk | Your system's package manager: see [docs/install.md](docs/install.md#package-repositories) |

Regular system package updates (e.g. `sudo apt update && sudo apt upgrade`) also upgrade the CLI.

### Update notifications

When a newer release is available, the CLI prints the upgrade command for your
install method, in an interactive terminal. A release is announced once, then
at most once a week.

- `UPSUN_CLI_UPDATES_CHECK=0` disables update checks.
- `UPSUN_CLI_INSTALL_METHOD=<method>` overrides the detected install method:
  `homebrew`, `scoop`, `npm`, `winget`, `apt`, `dnf`, `yum`, `apk`, `package`
  (a system package, with an unknown package manager), or `script`.

## Configuration

You can override configuration in the user config file,
`~/.upsun-cli/config.yaml`. The available keys are in
[legacy/config-defaults.yaml](legacy/config-defaults.yaml). For environment
variables, see [docs/configuration.md](docs/configuration.md).

## Development

To build or release the CLI, see [docs/development.md](docs/development.md).

## Licenses

This product includes PHP software, freely available from [the PHP website](https://www.php.net/software). The CLI redistributes PHP in binary form, under the [PHP License](https://www.php.net/license/3_01.txt).
