#!/usr/bin/env bash
# Upload a release's Linux packages to the old Cloudsmith repositories. The release workflow does not run this.
# Get the packages first, e.g.: gh release download "v$VERSION" --repo upsun/cli --dir dist --pattern '*linux*'
set -euo pipefail

if [[ -z "${VERSION:-}" ]]; then
  echo "Error: VERSION environment variable is not set. Please set VERSION (e.g., '1.2.3') before running cloudsmith.sh." >&2
  exit 1
fi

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

# Upload Platform.sh packages
cloudsmith push deb platformsh/cli/any-distro/any-version dist/platformsh-cli_${VERSION}_linux_arm64.deb
cloudsmith push deb platformsh/cli/any-distro/any-version dist/platformsh-cli_${VERSION}_linux_amd64.deb

cloudsmith push alpine platformsh/cli/alpine/any-version dist/platformsh-cli_${VERSION}_linux_amd64.apk
cloudsmith push alpine platformsh/cli/alpine/any-version dist/platformsh-cli_${VERSION}_linux_arm64.apk

cloudsmith push rpm platformsh/cli/any-distro/any-version "$rpm_dir"/platformsh-cli_${VERSION}_linux_amd64.rpm
cloudsmith push rpm platformsh/cli/any-distro/any-version "$rpm_dir"/platformsh-cli_${VERSION}_linux_arm64.rpm

cloudsmith push raw platformsh/cli dist/platform_${VERSION}_linux_amd64.tar.gz --version ${VERSION}
cloudsmith push raw platformsh/cli dist/platform_${VERSION}_linux_arm64.tar.gz --version ${VERSION}

# Upload Upsun packages
cloudsmith push deb platformsh/upsun-cli/any-distro/any-version dist/upsun-cli_${VERSION}_linux_arm64.deb
cloudsmith push deb platformsh/upsun-cli/any-distro/any-version dist/upsun-cli_${VERSION}_linux_amd64.deb

cloudsmith push alpine platformsh/upsun-cli/alpine/any-version dist/upsun-cli_${VERSION}_linux_amd64.apk
cloudsmith push alpine platformsh/upsun-cli/alpine/any-version dist/upsun-cli_${VERSION}_linux_arm64.apk

cloudsmith push rpm platformsh/upsun-cli/any-distro/any-version "$rpm_dir"/upsun-cli_${VERSION}_linux_amd64.rpm
cloudsmith push rpm platformsh/upsun-cli/any-distro/any-version "$rpm_dir"/upsun-cli_${VERSION}_linux_arm64.rpm

cloudsmith push raw platformsh/upsun-cli dist/upsun_${VERSION}_linux_amd64.tar.gz --version ${VERSION}
cloudsmith push raw platformsh/upsun-cli dist/upsun_${VERSION}_linux_arm64.tar.gz --version ${VERSION}
