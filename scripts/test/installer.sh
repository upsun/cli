#!/bin/sh
# Test installer.sh across Linux distros using Docker.
# Requires Docker to be installed and running.
# macOS methods (homebrew, raw) are only tested in CI (GitHub Actions).

set -eu

cd "$(dirname "$0")/../.."

: "${VERSION:=}"

pass=0
fail=0
errors=""

# Run a test in a Docker container.
# Arguments: label, image, prereqs, [extra docker args...]
run_test() {
    label="$1"
    image="$2"
    prereqs="$3"
    shift 3

    echo ""
    echo "=== ${label} ==="

    if docker run --rm \
        -v "$(pwd)/installer.sh:/installer.sh:ro" \
        "$@" \
        "$image" \
        sh -c "${prereqs}sh /installer.sh && ${check:-upsun --version}"; then
        echo "--- PASS: ${label} ---"
        pass=$((pass + 1))
    else
        echo "--- FAIL: ${label} ---"
        fail=$((fail + 1))
        errors="${errors}  ${label}\n"
    fi
}

echo "installer.sh test suite"
echo "======================="

# Default flow tests: let the installer auto-detect the install method.

run_test "debian:bookworm (default)" "debian:bookworm" \
    "apt-get update -qq && apt-get install -y -qq curl ca-certificates && "

run_test "ubuntu:24.04 (default)" "ubuntu:24.04" \
    "apt-get update -qq && apt-get install -y -qq curl ca-certificates && "

run_test "fedora:41 (default)" "fedora:41" \
    "yum install -y -q curl && "

run_test "alpine:3.21 (default)" "alpine:3.21" \
    "apk add -q --no-cache curl ca-certificates && "

# Upgrade tests: install an older release's package first, then check that the installer upgrades it.
old_version="5.16.0"
old_url="https://github.com/upsun/cli/releases/download/v${old_version}/upsun-cli_${old_version}_linux_amd64"
old_check="test \"\$(upsun --version)\" = 'Upsun CLI ${old_version}'"
check="upsun --version && test \"\$(upsun --version)\" != 'Upsun CLI ${old_version}'"

run_test "debian:bookworm (upgrade)" "debian:bookworm" \
    "apt-get update -qq && apt-get install -y -qq curl ca-certificates && curl -fsSL -o /tmp/old.deb ${old_url}.deb && apt-get install -y -qq /tmp/old.deb && ${old_check} && " \
    --platform linux/amd64

run_test "fedora:41 (upgrade)" "fedora:41" \
    "yum install -y -q curl && curl -fsSL -o /tmp/old.rpm ${old_url}.rpm && yum install -y -q /tmp/old.rpm && ${old_check} && " \
    --platform linux/amd64

run_test "alpine:3.21 (upgrade)" "alpine:3.21" \
    "apk add -q --no-cache curl ca-certificates && curl -fsSL -o /tmp/old.apk ${old_url}.apk && apk add -q --allow-untrusted /tmp/old.apk && ${old_check} && " \
    --platform linux/amd64

# Cloudsmith tests: install 5.9.0 from the old repositories first, then check that the installer upgrades the CLI,
# and that the command it prints removes those repositories.
cloudsmith_check="test \"\$(upsun --version)\" = 'Upsun CLI 5.9.0'"
cloudsmith_url="https://dl.cloudsmith.io/public/platformsh/upsun-cli"
remove_old="sleep 1 && cmd=\$(sed -n 's/^ *Remove them by running (as root): \([^[:cntrl:]]*\).*/\1/p' /tmp/install.log) \
    && echo \"\$cmd\" && test -n \"\$cmd\" && sh -c \"\$cmd\" \
    && test -z \"\$(grep -rs cloudsmith /etc/apt/sources.list.d /etc/yum.repos.d /etc/apk/repositories)\""
check="upsun --version && test \"\$(upsun --version)\" != 'Upsun CLI 5.9.0' && ${remove_old}"

run_test "debian:bookworm (Cloudsmith)" "debian:bookworm" \
    "apt-get update -qq && apt-get install -y -qq curl ca-certificates && echo 'deb [trusted=yes] ${cloudsmith_url}/deb/debian bookworm main' > /etc/apt/sources.list.d/platformsh-upsun-cli.list && apt-get update -qq && apt-get install -y -qq upsun-cli=5.9.0 && ${cloudsmith_check} && " \
    -e INSTALL_LOG=/tmp/install.log

run_test "fedora:41 (Cloudsmith)" "fedora:41" \
    "yum install -y -q curl && printf '[platformsh-upsun-cli]\nname=platformsh-upsun-cli\nbaseurl=${cloudsmith_url}/rpm/fedora/41/\$basearch\nenabled=1\ngpgcheck=0\n' > /etc/yum.repos.d/platformsh-upsun-cli.repo && yum install -y -q upsun-cli-5.9.0 && ${cloudsmith_check} && " \
    -e INSTALL_LOG=/tmp/install.log

run_test "alpine:3.21 (Cloudsmith)" "alpine:3.21" \
    "apk add -q --no-cache curl ca-certificates && echo '${cloudsmith_url}/alpine/v3.21/main' >> /etc/apk/repositories && apk add -q --allow-untrusted --update-cache upsun-cli=5.9.0 && ${cloudsmith_check} && curl -fsSL -o /etc/apk/keys/upsun-cli@platformsh-279E88FFE778A0E5.rsa.pub ${cloudsmith_url}/rsa.279E88FFE778A0E5.key && " \
    -e INSTALL_LOG=/tmp/install.log

# If an old repository is unavailable, the installer fails, but must still print the command.
check="${remove_old} && sh /installer.sh && upsun --version"

run_test "debian:bookworm (Cloudsmith, unavailable)" "debian:bookworm" \
    "apt-get update -qq && apt-get install -y -qq curl ca-certificates && echo 'deb ${cloudsmith_url}/deb/debian nonexistent main' > /etc/apt/sources.list.d/platformsh-upsun-cli.list && ! " \
    -e INSTALL_LOG=/tmp/install.log

check=""

# Raw install test: setting VERSION triggers the raw method on Linux.
if [ -n "$VERSION" ]; then
    run_test "debian:bookworm (raw, VERSION=$VERSION)" "debian:bookworm" \
        "apt-get update -qq && apt-get install -y -qq curl ca-certificates gzip && " \
        -e "VERSION=${VERSION}"
else
    echo ""
    echo "Skipping raw install test (set VERSION to enable)"
fi

echo ""
echo "======================="
echo "Results: ${pass} passed, ${fail} failed"

if [ "$fail" -gt 0 ]; then
    printf "\nFailed:\n%b" "$errors"
    exit 1
fi
