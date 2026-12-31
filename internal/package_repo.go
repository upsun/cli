package internal

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// repoStatus says whether the package manager can upgrade an installed package.
type repoStatus int

const (
	repoNone    repoStatus = iota // no enabled repository has the package, or this is not known
	repoRetired                   // only a retired repository has it, which gets no new releases
	repoActive
)

// The CLI's packages used to be on Cloudsmith, in these repositories.
const (
	retiredRepoURL = "https://dl.cloudsmith.io/public/platformsh/"
	// newRPMRepoID is the ID of the repository that replaced them, in installer.sh and docs/install.md.
	newRPMRepoID = "upsun"
)

var retiredRPMRepoIDs = []string{"platformsh-cli", "platformsh-upsun-cli"}

// packageRepoStatus asks the package manager whether the installed package
// comes from an enabled repository, so that the package manager can upgrade
// it: for apt and apk, a repository provides it; for dnf and yum, it was
// installed from a repository that is still enabled.
func packageRepoStatus(m InstallMethod, pkg string) repoStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return queryRepoStatus(m, pkg, func(name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		return string(out), err
	})
}

// queryRepoStatus runs the package manager's queries with output, which returns a command's standard output.
func queryRepoStatus(
	m InstallMethod, pkg string, output func(name string, args ...string) (string, error),
) repoStatus {
	switch m {
	case InstallApt:
		if out, err := output("apt-cache", "policy", pkg); err == nil {
			return aptRepoStatus(out)
		}
	case InstallApk:
		if out, err := output("apk", "--no-network", "policy", pkg); err == nil {
			return apkRepoStatus(out)
		}
	case InstallDnf:
		repo, err := output("dnf", "-C", "-q", "repoquery", "--installed", "--qf", "%{from_repo}\n", pkg)
		if err != nil {
			return repoNone
		}
		if repos, err := output("dnf", "-C", "-q", "repolist", "--enabled"); err == nil {
			return rpmRepoStatus(strings.TrimSpace(repo), repos)
		}
	case InstallYum:
		info, err := output("yum", "-C", "-q", "info", "installed", pkg)
		if err != nil {
			return repoNone
		}
		if repos, err := output("yum", "-C", "-q", "repolist", "enabled"); err == nil {
			return rpmRepoStatus(yumFromRepo(info), repos)
		}
	}
	return repoNone
}

// sourceStatus returns the status of a repository, from its URL.
func sourceStatus(url string) repoStatus {
	if strings.HasPrefix(url, retiredRepoURL) {
		return repoRetired
	}
	return repoActive
}

// rpmRepoStatus returns the status of a package installed from the repository
// with the given ID, from the output of "dnf repolist" or "yum repolist".
func rpmRepoStatus(id, repolist string) repoStatus {
	if slices.Contains(retiredRPMRepoIDs, id) {
		// The package keeps the old ID until its next upgrade, after the new repository is added.
		if repoEnabled(newRPMRepoID, repolist) {
			return repoActive
		}
		if repoEnabled(id, repolist) {
			return repoRetired
		}
		return repoNone
	}
	if repoEnabled(id, repolist) {
		return repoActive
	}
	return repoNone
}

// aptSource matches a line of the version table of "apt-cache policy" that
// names a source of the version, after its priority.
var aptSource = regexp.MustCompile(`^\s+-?\d+\s+(\S+)`)

// aptRepoStatus reads the output of "apt-cache policy": whether it shows the
// package as installed (from the dpkg status file), and lists other sources,
// i.e. repositories.
func aptRepoStatus(out string) repoStatus {
	table, installed, repo := false, false, repoNone
	for line := range strings.Lines(out) {
		if strings.TrimSpace(line) == "Version table:" {
			table = true
			continue
		}
		if !table {
			continue
		}
		m := aptSource.FindStringSubmatch(line)
		switch {
		case len(m) != 2 || isNumber(m[1]):
		case m[1] == "/var/lib/dpkg/status":
			installed = true
		default:
			repo = max(repo, sourceStatus(m[1]))
		}
	}
	if !installed {
		return repoNone
	}
	return repo
}

func isNumber(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}

// apkRepoStatus reads the output of "apk policy": whether it shows the package
// as installed (from the installed database), and lists other sources, i.e.
// repositories.
func apkRepoStatus(out string) repoStatus {
	installed, repo := false, repoNone
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasSuffix(line, ":"):
		case line == "lib/apk/db/installed":
			installed = true
		default:
			repo = max(repo, sourceStatus(line))
		}
	}
	if !installed {
		return repoNone
	}
	return repo
}

// yumFromRepo returns the "From repo" field of "yum info installed".
func yumFromRepo(info string) string {
	for line := range strings.Lines(info) {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == "From repo" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// repoEnabled reports whether the repository ID is in the output of "dnf
// repolist" or "yum repolist". yum may prefix an ID with "!" or "*" and
// suffix it with the release and architecture, e.g. "upsun/x86_64".
func repoEnabled(id, repolist string) bool {
	if id == "" {
		return false
	}
	for line := range strings.Lines(repolist) {
		// The header ("repo id  repo name") has no ID.
		if strings.HasPrefix(line, "repo id") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(fields[0], "!*"), "/")
		if name == id {
			return true
		}
	}
	return false
}
