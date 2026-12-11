// Command release-tag-check fails unless a tag is a CLI version that may be released.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/Masterminds/semver/v3"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "Usage: release-tag-check <tag> <latest-release-tag>")
		os.Exit(2)
	}
	if err := check(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// check returns an error unless tag is a vMAJOR.MINOR.PATCH version (with an optional prerelease suffix)
// that is not older than the latest release. A tag equal to the latest release is allowed, to re-run a release.
func check(tag, latest string) error {
	v, err := parse(tag)
	if err != nil {
		return fmt.Errorf("invalid tag %q: %w", tag, err)
	}
	l, err := parse(latest)
	if err != nil {
		return fmt.Errorf("invalid latest release tag %q: %w", latest, err)
	}
	if v.LessThan(l) {
		return fmt.Errorf("tag %s is older than the latest release %s", tag, latest)
	}
	return nil
}

func parse(tag string) (*semver.Version, error) {
	s, ok := strings.CutPrefix(tag, "v")
	if !ok {
		return nil, fmt.Errorf("missing \"v\" prefix")
	}
	return semver.StrictNewVersion(s)
}
