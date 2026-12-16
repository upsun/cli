package internal

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/symfony-cli/terminal"

	"github.com/upsun/cli/internal/config"
	"github.com/upsun/cli/internal/state"
	"github.com/upsun/cli/internal/version"
)

// ReleaseInfo stores information about a release
type ReleaseInfo struct {
	Version     string    `json:"tag_name"`
	URL         string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
}

// updateRequestTimeout limits the request to GitHub for the latest release.
const updateRequestTimeout = 5 * time.Second

// UpdateCheck is a background check for a newer release.
type UpdateCheck struct {
	done chan struct{}
}

// StartUpdateCheck starts a background check for a newer release on GitHub,
// if one is due. The result is cached in the state, for PendingNotification
// to read once the check has finished, or in a later invocation. It returns
// nil if no check was started.
func StartUpdateCheck(cnf *config.Config) *UpdateCheck {
	if !shouldCheckForUpdate(cnf) {
		return nil
	}
	s, err := state.Load(cnf)
	if err == nil && time.Now().Unix()-s.Updates.LastChecked < int64(cnf.Updates.CheckInterval) {
		// Updates were already checked recently.
		return nil
	}
	// Record the attempt first, so a request that outlives the process is not retried on every run.
	// If the state cannot be saved, the result could not be cached either.
	if err := state.Update(cnf, func(s *state.State) {
		s.Updates.LastChecked = time.Now().Unix()
	}); err != nil {
		return nil
	}
	c := &UpdateCheck{done: make(chan struct{})}
	go func() {
		defer close(c.done)
		latest, err := latestVersion(cnf)
		if err != nil || latest == "" {
			return
		}
		//nolint:errcheck // not being able to set the state should have no impact on the rest of the program
		state.Update(cnf, func(s *state.State) {
			s.Updates.KnownLatestVersion = latest
		})
		// Detect the install method while the command runs, so that a message at exit does not wait for it.
		if PendingNotification(cnf, config.Version) != nil {
			DetectInstallMethod(cnf)
		}
	}()
	return c
}

// Wait waits for the check to finish, up to the given timeout, and reports whether it did.
func (c *UpdateCheck) Wait(timeout time.Duration) bool {
	if c == nil {
		return false
	}
	select {
	case <-c.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// notifyInterval is the minimum time between update messages about the same version.
const notifyInterval = 7 * 24 * 60 * 60 // one week, in seconds

// PendingNotification returns a release to tell the user about, based on the
// version cached by a background check. It returns nil when there is nothing
// to show, when the user was told about this version (or a newer one) in the
// past week, or when the environment is not eligible. The caller should print
// the result and then call MarkNotified.
func PendingNotification(cnf *config.Config, currentVersion string) *ReleaseInfo {
	if !shouldCheckForUpdate(cnf) {
		return nil
	}
	s, err := state.Load(cnf)
	if err != nil {
		return nil
	}
	return notificationFromState(s, cnf.Embedded().Wrapper.GitHubRepo, currentVersion, time.Now().Unix())
}

// notificationFromState decides whether to notify about the cached latest
// version, given the current time. It is the pure core of PendingNotification.
func notificationFromState(s state.State, repo, currentVersion string, now int64) *ReleaseInfo {
	if s.Updates.KnownLatestVersion == "" {
		return nil
	}
	cmp, err := version.Compare(s.Updates.KnownLatestVersion, currentVersion)
	if err != nil || cmp <= 0 {
		return nil
	}
	// A LastNotified in the future (clock skew) is treated as stale.
	recent := s.Updates.LastNotified != 0 && s.Updates.LastNotified <= now && now-s.Updates.LastNotified < notifyInterval
	if recent && !newerThanNotified(s) {
		return nil
	}
	return &ReleaseInfo{
		Version: s.Updates.KnownLatestVersion,
		URL:     fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, s.Updates.KnownLatestVersion),
	}
}

// newerThanNotified reports whether the cached latest version is newer than
// the one the user was last told about. A state without that version (saved
// by an older CLI) counts as not newer.
func newerThanNotified(s state.State) bool {
	if s.Updates.NotifiedVersion == "" {
		return false
	}
	cmp, err := version.Compare(s.Updates.KnownLatestVersion, s.Updates.NotifiedVersion)
	return err == nil && cmp > 0
}

// MarkNotified records that an update message about a version was just shown,
// so it is not repeated until the next notify interval.
func MarkNotified(cnf *config.Config, notifiedVersion string) {
	//nolint:errcheck // failing to save state should not affect the rest of the program
	state.Update(cnf, func(s *state.State) {
		s.Updates.LastNotified = time.Now().Unix()
		s.Updates.NotifiedVersion = notifiedVersion
	})
}

// shouldCheckForUpdate checks updates are not disabled and the environment is a terminal.
// The release repository comes from the embedded config, as the binary is the same with CLI_CONFIG_FILE.
func shouldCheckForUpdate(cnf *config.Config) bool {
	return !isDevVersion(config.Version) &&
		cnf.Embedded().Wrapper.GitHubRepo != "" &&
		cnf.Updates.Check &&
		!updatesDisabledByEnv(cnf.Application.EnvPrefix, os.Getenv) &&
		terminal.IsTerminal(os.Stdout) && terminal.IsTerminal(os.Stderr)
}

// isDevVersion checks whether a version is from a development or pull request build (0.0.0, with any suffix).
func isDevVersion(v string) bool {
	return strings.HasPrefix(strings.TrimPrefix(v, "v"), "0.0.0")
}

// updatesDisabledByEnv reports whether the environment disables update checks and messages.
func updatesDisabledByEnv(prefix string, getenv func(string) string) bool {
	return getenv(prefix+"UPDATES_CHECK") == "0" ||
		// The CLI is run by the legacy CLI (e.g. for login): the outer process checks and shows the message.
		getenv(prefix+"WRAPPED") == "1" ||
		getenv("CI") != "" || // GitHub Actions, Travis CI, CircleCI, Cirrus CI, GitLab CI, AppVeyor, CodeShip, dsari
		getenv("BUILD_NUMBER") != "" || // Jenkins, TeamCity
		getenv("RUN_ID") != "" // TaskCluster, dsari
}

// getLatestReleaseInfo from GitHub
func getLatestReleaseInfo(repo string) (*ReleaseInfo, error) {
	req, err := http.NewRequest("GET", fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo), http.NoBody)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: updateRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var latestRelease ReleaseInfo
	if err := json.Unmarshal(body, &latestRelease); err != nil {
		return nil, err
	}

	return &latestRelease, nil
}

// latestVersion returns the newest release that the install method can upgrade to.
func latestVersion(cnf *config.Config) (string, error) {
	bin := cnf.Embedded()
	client := &http.Client{Timeout: updateRequestTimeout}
	// A release reaches winget once Microsoft merges its manifest, hours or days later.
	if pkg := bin.Wrapper.WingetPackage; pkg != "" && IsWinget(cnf) {
		return latestWingetVersion(client, wingetManifestsAPIURL, pkg)
	}
	releaseInfo, err := getLatestReleaseInfo(bin.Wrapper.GitHubRepo)
	if err != nil {
		return "", err
	}
	return releaseInfo.Version, nil
}

// wingetManifestsAPIURL is the GitHub API URL of the winget-pkgs manifests directory.
const wingetManifestsAPIURL = "https://api.github.com/repos/microsoft/winget-pkgs/contents/manifests"

// latestWingetVersion returns the newest version of a package in winget-pkgs,
// as a release tag (with a "v" prefix), or an empty string if there is none.
func latestWingetVersion(client *http.Client, base, pkg string) (string, error) {
	// For example: manifests/u/Upsun/CLI contains a directory per version.
	url := fmt.Sprintf("%s/%s/%s", base, strings.ToLower(pkg[:1]), strings.ReplaceAll(pkg, ".", "/"))
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", nil
	default:
		return "", fmt.Errorf("unexpected status: %s", resp.Status)
	}
	var entries []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return "", err
	}
	latest := ""
	for _, e := range entries {
		if e.Type != "dir" || !version.Validate(e.Name) {
			continue
		}
		if latest == "" {
			latest = e.Name
		} else if cmp, err := version.Compare(e.Name, latest); err == nil && cmp > 0 {
			latest = e.Name
		}
	}
	if latest == "" {
		return "", nil
	}
	return "v" + latest, nil
}
