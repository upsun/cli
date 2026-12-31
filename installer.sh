#!/bin/sh
# Upsun CLI installer

set -eu

# Vendor defaults: a vendor's installer build may replace these lines.
# The URL of an alternative CLI configuration, installed with "config:install" after the CLI.
: "${CONFIG_URL:=}"
# The name shown in messages.
vendor_name="Upsun"

# Location of install log
: "${INSTALL_LOG:=/tmp/upsun-install-$(date '+%Y%m%d-%H%M%S').log}"

# Define this to force install method
: "${INSTALL_METHOD:=}"

# The GitHub releases page, and the releases API endpoint (overridden in tests).
: "${RELEASES_URL:=https://github.com/upsun/cli/releases}"
: "${RELEASES_API_URL:=https://api.github.com/repos/upsun/cli/releases}"

: "${URL:=${RELEASES_URL}/download}"

# The downloads of the nightly build (VERSION=nightly), from a separate repository.
: "${NIGHTLY_URL:=https://github.com/upsun/cli-nightly/releases/download}"

# Force Upsun CLI installation in this directory instead of system directory
: "${INSTALL_DIR:=}"

# Upsun CLI version to install
: "${VERSION:=}"

# macOS specifics
: "${BREW_TAP:=upsun/tap}"
: "${BREW_FORMULA:=upsun/tap/upsun-cli}"

# A GitHub token, for the download, and for the API (only used if the latest release page does not redirect)
: "${GITHUB_TOKEN:=}"

# CI specifics
: "${CI:=}"
: "${BUILD_NUMBER:=}"
: "${RUN_ID:=}"

# global variables
binary="upsun"
# How to run the binary: the full path if its directory is not in $PATH.
run_cmd="$binary"
cmd_shasum=""
cmd_sudo=""
dir_bin="/usr/bin"
footer_notes=""
completion_note=""
has_sudo=""
kernel=""
machine=""
tag=""
version=""
package="upsun-cli"
docs_url="https://docs.upsun.com"
support_url="https://upsun.com/contact"

# create a log file where every output will be pipe to
pipe=/tmp/$binary-install-$$.tmp
mkfifo $pipe
tee < $pipe $INSTALL_LOG &
exec 1>&-
exec 1>$pipe 2>&1
trap 'rm -f $pipe' EXIT

output() {
    style_start=""
    style_end=""
    if [ "${2:-}" != "" ]; then
    case $2 in
        "success")
            style_start="\033[0;32m"
            style_end="\033[0m"
            ;;
        "error")
            style_start="\033[31;31m"
            style_end="\033[0m"
            ;;
        "info"|"warning")
            style_start="\033[33m"
            style_end="\033[39m"
            ;;
        "heading")
            style_start="\033[1;33m"
            style_end="\033[22;39m"
            ;;
        "comment")
            style_start="\033[2m"
            style_end="\033[22;39m"
            ;;
    esac
    fi

    printf "%b%b%b\n" "${style_start}" "${1}" "${style_end}"
}

create_table_line() {
    local text="${1:-}"
    local width="${2:-}"
    local text_length
    local i
    local padding
    local right_padding

    if [ -z "$width" ]; then
        # Calculate width based on text length, minimum 50
        text_length=${#text}
        if [ $text_length -lt 50 ]; then
            width=50
        else
            width=$((text_length + 4))
        fi
    fi

    if [ "$text" = "border" ] || [ -z "$text" ]; then
        # Border line
        printf "+"
        i=0
        while [ $i -lt $((width - 2)) ]; do
            printf "-"
            i=$((i + 1))
        done
        printf "+"
    elif [ "$text" = "empty" ]; then
        # Empty line
        printf "|"
        i=0
        while [ $i -lt $((width - 2)) ]; do
            printf " "
            i=$((i + 1))
        done
        printf "|"
    else
        # Text line
        text_length=${#text}
        padding=$(((width - 2 - text_length) / 2))
        right_padding=$((width - 2 - text_length - padding))
        printf "|"
        i=0
        while [ $i -lt $padding ]; do
            printf " "
            i=$((i + 1))
        done
        printf "%s" "$text"
        i=0
        while [ $i -lt $right_padding ]; do
            printf " "
            i=$((i + 1))
        done
        printf "|"
    fi
    printf "\n"
}

create_table() {
    local text="$1"
    local min_width="${2:-50}"
    local text_length=${#text}
    local table_width
    if [ $text_length -lt $min_width ]; then
        table_width=$min_width
    else
        table_width=$((text_length + 4))
    fi

    create_table_line "border" "$table_width"
    create_table_line "empty" "$table_width"
    create_table_line "$text" "$table_width"
    create_table_line "empty" "$table_width"
    create_table_line "border" "$table_width"
}

exit_with_error() {
    title="Installation failed"

    output "$(create_table "$title")" "error"

    print_footer_notes

    output "\nGet help with your $vendor_name CLI installation:" "heading"
    output "  Inspect the logs: ${INSTALL_LOG}"
    output "  Read the docs: $docs_url/anchors/cli/"
    output "  Get help: $support_url"

    exit 1
}

intro() {
    title="$vendor_name CLI Installer"

    output "$(create_table "$title")" "heading"

    output "\nChecking environment" "heading"
}

outro() {
    title="$vendor_name CLI has been installed successfully."

    output ""
    output "$(create_table "$title")" "success"

    output "\nWhat's next?" "heading"

    output "  To use the CLI, run: $run_cmd" "output"
    if [ ! -z "$completion_note" ]; then
        output "$completion_note"
    fi

    output "\nUseful links:" "heading"
    output "  CLI introduction: $docs_url/anchors/cli/"

    print_footer_notes

    output "\nThank you for using $vendor_name!"
}

print_footer_notes() {
    if [ ! -z "$footer_notes" ]; then
        output "\nWarning during installation:" "heading"
        output "$footer_notes" "warning"
    fi
}

add_footer_note() {
    for var in "$@"; do
        if [ ! -z "$footer_notes" ]; then
            footer_notes="${footer_notes}\n${var}"
        else
            footer_notes="${footer_notes}${var}"
        fi
    done
}

indent() {
    OLDIFS=$IFS
    IFS='
'
    while read -r data; do
        line=$(printf "   | %s" "$data" | sed 's/\r/\r   | /g' | sed 's/\x1B\[[0-9;]*[A-Za-z]//g')
        output "$line" "comment"
    done
    IFS=$OLDIFS
}

# Check that cURL is installed
check_curl() {
    if command -v curl >/dev/null 2>&1; then
        output "  [*] cURL is installed" "success"
    else
        output "  [ ] ERROR: cURL is required for installation" "error"
        exit_with_error
    fi
}

# Print the github.com token from Composer auth JSON (read from stdin), if any.
# See https://getcomposer.org/doc/articles/authentication-for-private-packages.md#github-oauth
# This needs jq, which Upsun containers have.
github_token_from_composer_auth() {
    jq -r '."github-oauth"."github.com" | strings' 2>/dev/null || true
}

# Get the latest release tag from the redirect of the latest release page,
# into $tag. This is not subject to the API's rate limits, and needs no token.
latest_tag_from_redirect() {
    location=$(curl -fsS -o /dev/null -w '%{redirect_url}' "${RELEASES_URL}/latest" 2>&1 || true)
    case "$location" in
        */releases/tag/*)
            tag="${location##*/releases/tag/}"
            ;;
        *)
            output "  [ ] Could not get the latest release from github.com: ${location:-no redirect}" "warning"
            return 1
            ;;
    esac
}

# Get the latest release tag from the GitHub API, into $tag.
# Arguments: [token]
# Returns 0 on success, 1 if GitHub rejected the token, or 2 on another error,
# described by $api_error.
latest_tag_from_api() {
    body_file=$(mktemp)
    error_file=$(mktemp)
    if [ -n "${1:-}" ]; then
        status=$(curl -sS -o "$body_file" -w '%{http_code}' -H "Accept: application/vnd.github+json" \
            -H "Authorization: Bearer $1" "${RELEASES_API_URL}/latest" 2>"$error_file" || true)
    else
        status=$(curl -sS -o "$body_file" -w '%{http_code}' -H "Accept: application/vnd.github+json" \
            "${RELEASES_API_URL}/latest" 2>"$error_file" || true)
    fi
    api_error=$(head -n 1 "$error_file")
    tag=""
    case "$status" in
        2*) tag=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$body_file" | head -n 1) ;;
    esac
    rm -f "$body_file" "$error_file"
    if [ -n "$tag" ]; then
        return 0
    fi
    if [ "$status" = "401" ]; then
        return 1
    fi
    api_error="${api_error:-HTTP ${status}}"
    return 2
}

# Get the latest release tag from the GitHub API with a token, into $tag.
# Arguments: token, source (for messages)
# Returns 0 on success, 1 if there is no token or GitHub rejected it, or 2 on another error.
latest_tag_with_token() {
    if [ -z "$1" ]; then
        return 1
    fi
    token_rc=0
    latest_tag_from_api "$1" || token_rc=$?
    case "$token_rc" in
        0)
            output "  [*] Using GitHub auth from $2" "success"
            # The token is also used for the download.
            GITHUB_TOKEN="$1"
            ;;
        1)
            output "  [ ] Ignoring the GitHub token from $2, as GitHub rejected it" "warning"
            ;;
        *)
            output "  [ ] Could not get the latest release from the GitHub API: ${api_error}" "warning"
            ;;
    esac
    return "$token_rc"
}

# Get the latest release tag from the GitHub API, into $tag, using the first
# token that GitHub accepts, or none. Unauthenticated API requests are limited
# per IP address, which build environments often share.
latest_tag_from_api_with_auth() {
    rc=0
    # The env variable comes first, as with the gh CLI itself.
    latest_tag_with_token "${GITHUB_TOKEN}" "the GITHUB_TOKEN env variable" || rc=$?
    if [ "$rc" = 1 ]; then
        # Not sent with the download, if GitHub rejected it.
        GITHUB_TOKEN=""
    fi
    if [ "$rc" = 1 ] && command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; then
        rc=0
        latest_tag_with_token "$(gh auth token 2>/dev/null || true)" "the gh CLI" || rc=$?
    fi
    auth_file="${HOME:-}/.global/auth.json"
    if [ "$rc" = 1 ] && ! command -v jq >/dev/null 2>&1; then
        if [ -n "${COMPOSER_AUTH:-}" ] || { [ -n "${HOME:-}" ] && [ -r "${auth_file}" ]; }; then
            output "  [ ] Composer auth was found, but jq is not installed to read a GitHub token from it" "warning"
        fi
    elif [ "$rc" = 1 ]; then
        if [ -n "${COMPOSER_AUTH:-}" ]; then
            rc=0
            latest_tag_with_token "$(printf '%s' "${COMPOSER_AUTH}" | github_token_from_composer_auth)" \
                "the COMPOSER_AUTH env variable" || rc=$?
        fi
        # The token that Upsun provides in project containers. It allows for
        # higher rate limits but is otherwise unprivileged.
        if [ "$rc" = 1 ] && [ -n "${HOME:-}" ] && [ -r "${auth_file}" ]; then
            rc=0
            latest_tag_with_token "$(github_token_from_composer_auth < "${auth_file}")" "${auth_file}" || rc=$?
        fi
    fi
    case "$rc" in
        0) return 0 ;;
        2) return 1 ;; # Another token would not help.
    esac

    if latest_tag_from_api; then
        return 0
    fi
    output "  [ ] Could not get the latest release from the GitHub API: ${api_error}" "warning"
    case "$api_error" in
        *"HTTP 403"*|*"HTTP 429"*)
            output "      Unauthenticated requests are rate limited: set GITHUB_TOKEN to use a token" "comment"
            ;;
    esac
    return 1
}

# Check that Gzip is installed
check_gzip() {
    if command -v gzip >/dev/null 2>&1; then
        output "  [*] Gzip is installed" "success"
    else
        output "  [ ] ERROR: Gzip is required for installation" "error"
        exit_with_error
    fi
}

# Check that ca-certificates is installed (Alpine)
check_ca_certificates() {
    if apk info -e ca-certificates >/dev/null 2>&1; then
        output "  [*] ca-certificates is installed" "success"
    else
        output "  [ ] ERROR: ca-certificates is required for installation" "error"
        exit_with_error
    fi
}

check_version() {
    if [ "${VERSION}" = "nightly" ]; then
        tag="nightly"
        version="nightly"
        URL="${NIGHTLY_URL}"
        output "  [*] Using the nightly build, of unreleased code" "warning"
        return
    fi

    if [ -z "${VERSION}" ]; then
        tag=""
        latest_tag_from_redirect || latest_tag_from_api_with_auth || true
    else
        tag=${VERSION}
    fi

    # Ensure the tag has the v prefix (for GitHub release URLs).
    case "$tag" in
        v*) ;;
        *) tag="v${tag}" ;;
    esac

    # The version without the v prefix (for asset filenames).
    version=${tag#v}

    if [ -z "$version" ]; then
        output "  [ ] ERROR: Could not determine CLI version" "error"
        exit_with_error
    fi

    if [ -z "${VERSION}" ]; then
        output "  [*] No version specified, using latest ($version)" "success"
    else
        output "  [*] Version ${version} specified" "success"
    fi
}

# Detect the kernel type
check_kernel() {
    kernel=$(uname -s 2>$pipe || /usr/bin/uname -s)
    case ${kernel} in
        "Linux"|"linux")
            kernel="linux"
            ;;
        "Darwin"|"darwin")
            kernel="darwin"
            dir_bin="/usr/local/bin"
            ;;
        "FreeBSD"|"freebsd")
            kernel="freebsd"
            ;;
        *)
            output "  [ ] Your OS (${kernel}) is currently not supported" "error"
            exit_with_error
            ;;
    esac

    output "  [*] Your kernel (${kernel}) is supported" "success"
}

check_architecture() {
    # Detect architecture
    machine=$(uname -m 2>$pipe || /usr/bin/uname -m)
    case ${machine} in
        aarch64*|armv8*|arm64*)
            machine="arm64"
            ;;
        i[36]86|x86)
            machine="386"
            ;;
        x86_64|amd64)
            machine="amd64"
            ;;
        *)
            output "  [ ] Your architecture (${machine}) is currently not supported" "error"
            exit_with_error
            ;;
    esac

    output "  [*] Your architecture (${machine}) is supported" "success"
}

check_install_method() {
    if [ "brew" = "${INSTALL_METHOD}" ]; then
        INSTALL_METHOD="homebrew"
    fi
    # The nightly build is only a download.
    if [ "${VERSION}" = "nightly" ] && [ -z "${INSTALL_METHOD}" ]; then
        INSTALL_METHOD="raw"
    fi

    if [ "linux" = "$kernel" ]; then
        if [ -z "${INSTALL_METHOD}" ]; then
            if is_ci; then
                INSTALL_METHOD="raw"
            elif [ ! -z $VERSION ]; then
                INSTALL_METHOD="raw"
            elif command -v apt-get > /dev/null 2>&1; then
                INSTALL_METHOD="apt"
            elif command -v yum > /dev/null 2>&1; then
                INSTALL_METHOD="yum"
            elif command -v apk > /dev/null 2>&1; then
                INSTALL_METHOD="apk"
            else
                INSTALL_METHOD="raw"
            fi
        fi
    elif [ "darwin" = $kernel ]; then
        if [ -z "${INSTALL_METHOD}" ]; then
            if command -v brew > /dev/null 2>&1
            then
                INSTALL_METHOD="homebrew"
            else
                INSTALL_METHOD="raw"
            fi
        fi
        if [ "${INSTALL_METHOD}" = "raw" ]; then
            machine="all"
        fi
    elif [ "freebsd" = $kernel ]; then
        INSTALL_METHOD="raw"
    fi

    case "${INSTALL_METHOD}" in
        apt|yum|apk|homebrew|raw) ;;
        *)
            output "  [ ] Unknown install method: ${INSTALL_METHOD} (use apt, yum, apk, homebrew or raw)" "error"
            exit_with_error
            ;;
    esac

    output "  [*] Using ${INSTALL_METHOD} install method" "success"
}

init_sudo() {
    if [ ! -z "${has_sudo}" ]; then
        return
    fi

    has_sudo=false
    # Are we running the installer as root?
    if [ "$(id -u)" = "0" ]; then
        has_sudo=true
        cmd_sudo=''

        return
    fi

    if command -v sudo > /dev/null 2>&1; then
        has_sudo=true
        cmd_sudo='sudo -E'
    fi
}

call_root() {
    init_sudo

    if ! ${has_sudo}; then
        output "  sudo is required to perform this operation" "error"
        exit_with_error
    fi

    local output_file
    output_file=$(mktemp)
    if $cmd_sudo sh -c "$1" >"$output_file" 2>&1; then
        cat "$output_file" | indent
        rm -f "$output_file"
        return 0
    else
        local exit_code=$?
        cat "$output_file" | indent
        rm -f "$output_file"
        return $exit_code
    fi
}

call_try_user() {
    if ! call_user "$1"; then
        output "  command failed, re-trying with sudo" "warning"
        if ! call_root "$1"; then
            output "  ${2:-command failed}" "error"
            exit_with_error
        fi
    fi
}

call_user() {
    # The status is written to a file, as a pipeline returns the status of its last command.
    call_user_status=$(mktemp)
    { sh -c "$1" 2>&1; echo $? > "$call_user_status"; } | indent
    call_user_code=$(cat "$call_user_status")
    rm -f "$call_user_status"
    return "$call_user_code"
}

# Find a SHA-256 tool, to verify the download against the release's checksums.txt.
check_shasum() {
    if command -v sha256sum > /dev/null 2>&1; then
        cmd_shasum="sha256sum"
        output "  [*] sha256sum is installed" "success"
    elif command -v shasum > /dev/null 2>&1; then
        cmd_shasum="shasum -a 256"
        output "  [*] shasum is installed" "success"
    else
        output "  [ ] ERROR: sha256sum or shasum is required to verify the download" "error"
        exit_with_error
    fi
}

check_directories() {
    if [ ! -z "${INSTALL_DIR}" ]; then
        dir_bin="${INSTALL_DIR}"
        INSTALL_METHOD="raw"
    elif echo $PATH | grep "$HOME/.global/bin" > /dev/null; then
        dir_bin="$HOME/.global/bin"
    elif echo $PATH | grep "$HOME/.local/bin" > /dev/null; then
        dir_bin="$HOME/.local/bin"
    fi

    # Without sudo, install in a user directory if the system one is not writable.
    case "${dir_bin}" in
        "${HOME:-}"/*) ;;
        *)
            if [ -z "${INSTALL_DIR}" ] && [ ! -w "${dir_bin}" ] && [ -n "${HOME:-}" ]; then
                init_sudo
                if ! ${has_sudo}; then
                    dir_bin="$HOME/.local/bin"
                fi
            fi
            ;;
    esac

    if ! echo $PATH | grep ${dir_bin} > /dev/null; then
        run_cmd="${dir_bin}/$binary"

        output "  [ ] ${dir_bin} is not in \$PATH.\n" "warning"
        add_footer_note "  ⚠ The directory \"${dir_bin}\" is not in \$PATH"
        if echo $SHELL | grep '/bin/zsh' > /dev/null
        then
            add_footer_note \
                "    Run this command to add the directory to your PATH" \
                "    echo 'export PATH=\"${dir_bin}:\$PATH\"' >> \$HOME/.zshrc"
        elif echo $SHELL | grep '/bin/bash' > /dev/null
        then
            add_footer_note \
                "    Run this command to add the directory to your PATH" \
                "    echo 'export PATH=\"${dir_bin}:\$PATH\"' >> \$HOME/.bashrc"
        else
            add_footer_note \
                "    You can add it to your PATH by adding this line at the end of your shell configuration file" \
                "    export PATH=\"${dir_bin}:\$PATH\""
        fi
    else
        output "  [*] ${dir_bin} is in \$PATH" "success"
    fi

    output "\nTarget directories" "heading"
    output "  Binary will be installed in ${dir_bin}"
}

install_homebrew() {
    output "\nInstalling the $vendor_name brew tap" "heading"
    if ! call_user "brew tap ${BREW_TAP}"; then
        output "  could not add tap to brew" "error"
        exit_with_error
    fi

    output "\nInstalling the $vendor_name CLI formula" "heading"

    # running on Rosetta2?
    arch=''
    if [ "$(uname -m)" = "x86_64" ]; then
        if [ "$(sysctl -in sysctl.proc_translated)" = "1" ]; then
            arch="arch -arm64"
        fi
    fi

    if ! call_user "$arch brew install ${BREW_FORMULA}"; then
        output "  could not install Formula" "error"
        exit_with_error
    fi
}

install_yum() {
    output "\nSetting up the $vendor_name CLI yum repository" "heading"

    repo_file="/etc/yum.repos.d/upsun.repo"
    repo_content="[upsun]
name=Upsun CLI
baseurl=https://repositories.upsun.com/rpm/\\\$basearch
enabled=1
gpgcheck=1
gpgkey=https://repositories.upsun.com/gpg.key"

    cmd="printf '${repo_content}' > '${repo_file}'"

    if ! call_root "${cmd}"; then
        output "  could not setup the RPM repository the CLI" "error"
        exit_with_error
    fi

    output "\nInstalling the $vendor_name CLI" "heading"

    # Refresh this repository's metadata only, and upgrade an installed package (dnf's install may not).
    opts="-y --setopt=upsun.metadata_expire=0"
    if ! call_root "yum install $opts $package" || ! call_root "yum upgrade $opts $package"; then
        output "  could not install the CLI" "error"
        exit_with_error
    fi
}

install_apt() {
    output "\nSetting up the $vendor_name CLI apt repository" "heading"

    # Install the GPG key
    if ! call_root "mkdir -p /etc/apt/keyrings"; then
        output "  could not create keyrings directory" "error"
        exit_with_error
    fi

    if ! call_root "curl -fsSL https://repositories.upsun.com/gpg.key -o /etc/apt/keyrings/upsun.asc"; then
        output "  could not download GPG key" "error"
        exit_with_error
    fi

    list_file="/etc/apt/sources.list.d/upsun.list"
    list_content="deb [signed-by=/etc/apt/keyrings/upsun.asc] https://repositories.upsun.com/debian stable main"

    cmd="printf '${list_content}' > '${list_file}'"

    if ! call_root "${cmd}"; then
        output "  could not setup the APT repository the CLI" "error"
        exit_with_error
    fi

    if ! call_root "apt-get update"; then
        output "  could not update apt cache" "error"
        exit_with_error
    fi

    output "\nInstalling the $vendor_name CLI" "heading"

    if ! call_root "apt-get install -y $package"; then
        output "  could not install the CLI" "error"
        exit_with_error
    fi
}

install_apk() {
    output "\nSetting up the $vendor_name CLI apk repository" "heading"

    # Repository configuration
    local repo_url="https://repositories.upsun.com"
    local rsa_key_name="repositories-upsun-com.rsa.pub"

    # Download and install the repository signing key
    output "  Installing repository signing key..."
    if ! call_root "mkdir -p /etc/apk/keys && curl -fsSL -o /etc/apk/keys/${rsa_key_name} ${repo_url}/alpine/${rsa_key_name}"; then
        output "  could not install the signing key" "error"
        exit_with_error
    fi

    # Add the repository (Alpine automatically appends /$arch to the URL)
    output "  Adding repository..."
    if ! call_root "grep -qF '${repo_url}/alpine' /etc/apk/repositories 2>/dev/null || echo '${repo_url}/alpine' >> /etc/apk/repositories"; then
        output "  could not add the repository" "error"
        exit_with_error
    fi

    output "\nInstalling the $vendor_name CLI" "heading"

    if ! call_root "apk add --upgrade --update-cache $package"; then
        output "  could not install the CLI" "error"
        exit_with_error
    fi
}

github_curl() {
    if [ -z "${GITHUB_TOKEN}" ]; then
        curl -fsSL -H "Accept: application/vnd.github+json" "$1"
        return $?
    else
        curl -fsSL -H "Accept: application/vnd.github+json" -H "Authorization: Bearer ${GITHUB_TOKEN}" "$1"
        return $?
    fi
}

is_ci() {
    if [ ! -z "${CI}" ]; then # GitHub Actions, Travis CI, CircleCI, Cirrus CI, GitLab CI, AppVeyor, CodeShip, dsari
        return 0
    elif [ ! -z "${BUILD_NUMBER}" ]; then # Jenkins, TeamCity
        return 0
    elif [ ! -z "${RUN_ID}" ]; then # TaskCluster, dsari
        return 0
    else
        return 1
    fi
}

# Verify a downloaded file against the release's checksums.txt.
# Arguments: file path, file name in checksums.txt
# Returns 1 after printing an error if it cannot be verified.
verify_checksum() {
    checksums_url="${URL}/${tag}/checksums.txt"
    output "  Downloading ${checksums_url}"
    checksums_file=$(mktemp)
    if ! github_curl "$checksums_url" > "$checksums_file"; then
        rm -f "$checksums_file"
        output "  could not download the checksums file" "error"
        return 1
    fi

    expected=""
    # The last line is read even without a trailing newline.
    while read -r sum name || [ -n "$sum" ]; do
        if [ "$name" = "$2" ]; then
            expected="$sum"
            break
        fi
    done < "$checksums_file"
    rm -f "$checksums_file"
    if [ -z "$expected" ]; then
        output "  ${2} is not listed in ${checksums_url}" "error"
        return 1
    fi

    if ! actual=$($cmd_shasum "$1"); then
        output "  could not compute the checksum with ${cmd_shasum}" "error"
        return 1
    fi
    actual="${actual%% *}"
    if [ "$actual" != "$expected" ]; then
        output "  checksum mismatch for ${2}: expected ${expected}, got ${actual}" "error"
        return 1
    fi
    output "  Verified the SHA-256 checksum"
}

install_raw() {
    # Start downloading the right version
    output "\nDownloading the $vendor_name CLI" "heading"

    archive="${binary}_${version}_${kernel}_${machine}.tar.gz"
    url="${URL}/${tag}/${archive}"
    output "  Downloading ${url}";
    tmp_dir=$(mktemp -d)
    tmp_name="$binary-"$(date +"%s")
    if ! github_curl "$url" > "${tmp_dir}/${tmp_name}.tgz"; then
        rm -rf "$tmp_dir"
        output "  the download failed" "error"
        exit_with_error
    fi

    if ! verify_checksum "${tmp_dir}/${tmp_name}.tgz" "$archive"; then
        rm -rf "$tmp_dir"
        exit_with_error
    fi

    output "  Uncompressing archive"
    tar -C "${tmp_dir}" -xzf "${tmp_dir}/${tmp_name}.tgz"

    output "  Making the binary executable"
    chmod 0755 "${tmp_dir}/$binary"

    if [ ! -d "$dir_bin" ]; then
        output "  Creating ${dir_bin} directory"
        call_try_user "mkdir -p ${dir_bin}" "Failed to create the ${dir_bin} directory"
    fi

    output "  Installing the binary under ${dir_bin}"
    call_try_user "mv '${tmp_dir}/$binary' '${dir_bin}/${binary}'" "Failed to move the binary ${binary}"

    install_completion "${tmp_dir}/completion"
}

# Copy a completion file, if its shell is available.
# Arguments: shell, source file, destination directory, destination file name, [message suffix]
copy_completion() {
    if [ ! -f "$2" ] || ! command -v "$1" >/dev/null 2>&1; then
        return 1
    fi
    if mkdir -p "$3" && cp "$2" "$3/$4"; then
        output "  Installed $1 completion in $3/$4${5:-}"
    else
        output "  Could not install $1 completion in $3" "warning"
        return 1
    fi
}

# Set up shell completion for the current user, without editing shell config files.
install_completion() {
    if is_ci || [ -z "${HOME:-}" ] || [ ! -d "$1" ]; then
        return
    fi

    output "\nSetting up shell completion" "heading"

    data_dir="${XDG_DATA_HOME:-$HOME/.local/share}"
    copy_completion bash "$1/bash/${binary}.bash" \
        "${data_dir}/bash-completion/completions" "${binary}" " (loaded by bash-completion 2)" || true
    copy_completion fish "$1/fish/${binary}.fish" \
        "${XDG_CONFIG_HOME:-$HOME/.config}/fish/completions" "${binary}.fish" || true

    # zsh has no user directory in fpath by default, and Symfony's zsh script
    # misses the first Tab when autoloaded from fpath, so it is sourced instead.
    # The file does nothing until sourced, so it is only installed for zsh users.
    if echo "${SHELL:-}" | grep '/zsh' > /dev/null \
        && copy_completion zsh "$1/zsh/_${binary}" "${data_dir}/${binary}" "completion.zsh"; then
        completion_note='  To enable shell completion, add this line to ~/.zshrc (after compinit):\n    source "'"${data_dir}/${binary}/completion.zsh"'"'
    fi
}

# Install the alternative CLI configuration from CONFIG_URL, if set.
install_config() {
    if [ -z "${CONFIG_URL}" ]; then
        return
    fi

    output "\nInstalling the $vendor_name CLI configuration" "heading"

    cmd="$binary"
    if [ "raw" = "${INSTALL_METHOD}" ]; then
        cmd="${dir_bin}/${binary}"
    else
        cmd=$(command -v "$binary" || echo "$binary")
    fi

    # The installer is explicitly installing this config, so it replaces executables with the same name.
    set -- -y --force
    # Put the new executable next to the CLI, which is on the PATH (or a warning says so).
    # Homebrew's directory is left to Homebrew.
    # Symlinks are resolved, as --bin-dir only accepts a directory.
    cmd_dir=$(cd "$(dirname "$cmd")" && pwd -P)
    if [ "homebrew" != "${INSTALL_METHOD}" ] && [ -w "$cmd_dir" ]; then
        set -- "$@" --bin-dir "$cmd_dir"
        # Share a root install with other users, as root's home is usually private.
        case "$cmd_dir" in
            "${HOME:-/root}"/*) ;;
            *)
                if [ "$(id -u)" = "0" ] && mkdir -p /etc/upsun/platform-alt \
                    && chmod 755 /etc/upsun /etc/upsun/platform-alt; then
                    set -- "$@" --config-dir /etc/upsun/platform-alt
                    umask 022
                fi
                ;;
        esac
    fi

    output_file=$(mktemp)
    if "$cmd" config:install "$@" "${CONFIG_URL}" </dev/null >"$output_file" 2>&1; then
        indent < "$output_file"
    else
        indent < "$output_file"
        rm -f "$output_file"
        output "  could not install the configuration from ${CONFIG_URL}" "error"
        exit_with_error
    fi

    # Read the new executable's path from the output, expanding "~".
    exe_path=$(sed -n 's/^  Executable: //p' "$output_file" | head -n 1)
    rm -f "$output_file"
    case "$exe_path" in
        "~"/*) exe_path="${HOME}${exe_path#"~"}" ;;
    esac
    if [ -z "$exe_path" ]; then
        return
    fi

    exe_name=$(basename "$exe_path")
    exe_found=$(command -v "$exe_name" || true)
    if [ -n "$exe_found" ] && [ "$exe_found" -ef "$exe_path" ]; then
        run_cmd="$exe_name"
        return
    fi
    run_cmd="$exe_path"
    if [ -n "$exe_found" ]; then
        add_footer_note "  ⚠ Another \"${exe_name}\" command comes first in \$PATH: ${exe_found}"
    elif [ ! "$(dirname "$exe_path")" -ef "${dir_bin}" ]; then
        add_footer_note "  ⚠ The directory \"$(dirname "$exe_path")\" is not in \$PATH"
    fi
}

# Warn about the old Cloudsmith repositories, which do not get new releases.
check_old_repositories() {
    # This is also used in a sed command, where a "/" must be in brackets.
    old_url="dl.cloudsmith.io[/]public[/]platformsh[/](cli|upsun-cli)[/]"
    remove_cmd=""
    case "${INSTALL_METHOD}" in
        apt) old_files="/etc/apt/sources.list.d/platformsh-cli.list /etc/apt/sources.list.d/platformsh-upsun-cli.list" ;;
        yum) old_files="/etc/yum.repos.d/platformsh-cli.repo /etc/yum.repos.d/platformsh-upsun-cli.repo" ;;
        apk) old_files="/etc/apk/repositories" ;;
        *) return 0 ;;
    esac
    for old_file in $old_files; do
        if ! grep -v '^[[:space:]]*#' "$old_file" 2>/dev/null | grep -qE "$old_url"; then
            continue
        fi
        if [ "apk" = "${INSTALL_METHOD}" ]; then
            remove_cmd="sed -i -E '/${old_url}/d' $old_file"
        else
            remove_cmd="${remove_cmd:-rm} $old_file"
        fi
    done
    if [ -n "$remove_cmd" ]; then
        add_footer_note \
            "  ⚠ The old Cloudsmith package repositories are still configured, and do not get new releases" \
            "    Remove them by running (as root): $remove_cmd"
    fi
}

install() {
    if [ "homebrew" = "${INSTALL_METHOD}" ]; then
       install_homebrew
    elif [ "yum" = "${INSTALL_METHOD}" ]; then
       install_yum
    elif [ "apt" = "${INSTALL_METHOD}" ]; then
       install_apt
    elif [ "apk" = "${INSTALL_METHOD}" ]; then
       install_apk
    elif [ "raw" = "${INSTALL_METHOD}" ]; then
       install_raw
    fi
}

intro
check_kernel
check_architecture
check_install_method
if [ "raw" = "${INSTALL_METHOD}" ]; then
    check_curl
    check_version
    check_gzip
    check_shasum
    check_directories
elif [ "apt" = "${INSTALL_METHOD}" ] || [ "yum" = "${INSTALL_METHOD}" ] || [ "apk" = "${INSTALL_METHOD}" ]; then
    check_curl
    if [ "apk" = "${INSTALL_METHOD}" ]; then
        check_ca_certificates
    fi
fi
# This is before the install, which fails if an old repository is unavailable.
check_old_repositories
install
install_config
outro
