#!/usr/bin/env bash
# Upload a release's Linux packages to the old Cloudsmith repositories, from the dist directory.
# This is run by the cloudsmith.yml workflow, not for each release.
# It stops at a package that is already there: to run it again after a partial upload, first delete the uploaded packages
# from Cloudsmith, or remove their uploads below.
set -euo pipefail

if [[ -z "${VERSION:-}" ]]; then
  echo "Error: VERSION environment variable is not set. Please set VERSION (e.g., '1.2.3') before running cloudsmith.sh." >&2
  exit 1
fi

case "$(uname -m)" in
  x86_64) host_arch=amd64 ;;
  aarch64 | arm64) host_arch=arm64 ;;
  *) echo "Error: unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

# Our RPMs are signed with a key that these repositories' users do not have. Remove the signatures from copies of the
# packages, so that Cloudsmith signs them with its own key.
if ! command -v rpmsign >/dev/null; then
  echo "Error: rpmsign is not installed. It is in the rpm package on Debian and Ubuntu, or rpm-sign on Fedora." >&2
  exit 1
fi
rpm_dir=$(mktemp -d)
trap 'rm -rf "$rpm_dir"' EXIT
cp dist/{platformsh,upsun}-cli_"${VERSION}"_linux_{amd64,arm64}.rpm "$rpm_dir"
rpmsign --delsign "$rpm_dir"/*.rpm

# Upload one RPM, and check that dnf accepts it with the configuration that Cloudsmith gives to users, before the rest.
first_rpm="$rpm_dir/upsun-cli_${VERSION}_linux_${host_arch}.rpm"
cloudsmith push rpm platformsh/upsun-cli/any-distro/any-version "$first_rpm"
docker run --rm -e VERSION="$VERSION" fedora:41 bash -euc '
  curl -fsSL "https://dl.cloudsmith.io/public/platformsh/upsun-cli/config.rpm.txt?distro=fedora&codename=41" \
    > /etc/yum.repos.d/platformsh-upsun-cli.repo
  # The repository index may take a few minutes to update.
  for i in {1..10}; do
    if dnf install -y --refresh "upsun-cli-$VERSION"; then
      upsun --version | grep -F "$VERSION"
      exit
    fi
    sleep 30
  done
  echo "Error: dnf could not install upsun-cli $VERSION from Cloudsmith" >&2
  exit 1
'

# upload <repository> <package> <binary>
upload() {
  local repo=$1 package=$2 binary=$3 arch rpm
  for arch in amd64 arm64; do
    cloudsmith push deb "platformsh/$repo/any-distro/any-version" "dist/${package}_${VERSION}_linux_${arch}.deb"
    cloudsmith push alpine "platformsh/$repo/alpine/any-version" "dist/${package}_${VERSION}_linux_${arch}.apk"
    rpm="$rpm_dir/${package}_${VERSION}_linux_${arch}.rpm"
    if [[ "$rpm" != "$first_rpm" ]]; then
      cloudsmith push rpm "platformsh/$repo/any-distro/any-version" "$rpm"
    fi
    cloudsmith push raw "platformsh/$repo" "dist/${binary}_${VERSION}_linux_${arch}.tar.gz" --version "$VERSION"
  done
}

upload cli platformsh-cli platform
upload upsun-cli upsun-cli upsun
