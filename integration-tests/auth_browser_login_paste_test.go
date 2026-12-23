package tests

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upsun/cli/pkg/mockapi"
)

const (
	pasteHelp    = "copy the full URL of that page from the address bar, and paste it here."
	invalidPaste = "This URL is not valid for this login."
)

// useTerminal gives commands a terminal as their input, and returns a file to type into it.
func (f *cmdFactory) useTerminal() *os.File {
	f.t.Helper()
	if runtime.GOOS == "windows" {
		f.t.Skip("the PTY library does not support Windows")
	}
	terminal, tty, err := pty.Open()
	require.NoError(f.t, err)
	f.t.Cleanup(func() {
		_ = tty.Close()
		_ = terminal.Close()
	})
	// The terminal echoes the input, which must be read so that writes do not block.
	go func() { _, _ = io.Copy(io.Discard, terminal) }()
	f.stdin = tty
	return terminal
}

// waitForAuthorizeURL waits for a login to show the auth server's URL, and sets the URL of its local server from it.
func (l *runningLogin) waitForAuthorizeURL(t *testing.T) string {
	t.Helper()
	authURL := strings.TrimSpace(l.waitForOutput(t, regexp.MustCompile(`http://\S+/oauth2/authorize\?\S+\n`)))
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	l.localURL = u.Query().Get("redirect_uri")
	require.NotEmpty(t, l.localURL)
	return authURL
}

// authorize logs in on the auth server, as a browser would, and returns the URL that it redirects to.
func authorize(t *testing.T, authURL string) string {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(authURL) //nolint:noctx // a test request
	require.NoError(t, err)
	defer resp.Body.Close()
	location := resp.Header.Get("Location")
	require.NotEmpty(t, location)
	return location
}

func typeLine(t *testing.T, terminal *os.File, line string) {
	t.Helper()
	_, err := terminal.WriteString(line + "\n")
	require.NoError(t, err)
}

// TestAuthBrowserLogin_Paste checks that a user can log in by pasting the redirect URL, and that an invalid URL does
// not end the login.
func TestAuthBrowserLogin_Paste(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiServer := newMyUserAPI(t)
	defer apiServer.Close()

	f := newInteractiveGoAuthFactory(t, apiServer.URL, authServer.URL)
	terminal := f.useTerminal()
	// No display is available, as on a remote machine.
	l := startLogin(t, f)
	redirectURL := authorize(t, l.waitForAuthorizeURL(t))
	l.waitForOutput(t, regexp.MustCompile(regexp.QuoteMeta(pasteHelp)))

	status, header, body := l.get(t, "/", "")
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, header.Get("Location"))
	assert.Contains(t, body, "Open the URL shown in the terminal")

	typeLine(t, terminal, l.localURL+"/?code=wrong-code&state=wrong-state")
	l.waitForOutput(t, regexp.MustCompile(regexp.QuoteMeta(invalidPaste)))
	assert.True(t, l.running(), "the login must not end")

	typeLine(t, terminal, redirectURL)
	_, stderr, err := l.wait(t)
	require.NoError(t, err)
	assert.Contains(t, stderr, "You are logged in.")
	assert.NotContains(t, stderr, "Press Enter")
	assert.NotContains(t, stderr, "The browser command failed")
	assert.NotContains(t, stderr, "wrong-code")
	assert.NotContains(t, stderr, redirectURL)
	assert.Equal(t, "access-token-1", f.Run("auth:token", "--no-warn"))
}

// TestAuthBrowserLogin_PasteCallback checks that the local server still completes the login while the command waits for
// a pasted URL (e.g. through an SSH tunnel), and that the legacy CLI gets the answer to its question.
func TestAuthBrowserLogin_PasteCallback(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiServer := newMyUserAPI(t)
	defer apiServer.Close()

	f := newInteractiveGoAuthFactory(t, apiServer.URL, authServer.URL)
	// Make the legacy CLI ask whether to write ~/.ssh/config.
	// A display is available (e.g. with X11 forwarding), but --browser=0 disables the browser.
	f.extraEnv = append(f.extraEnv, EnvPrefix+"API_WRITE_USER_SSH_CONFIG=", "DISPLAY=:0")
	terminal := f.useTerminal()
	l := startLogin(t, f, "--browser=0")
	redirectURL := authorize(t, l.waitForAuthorizeURL(t))

	resp, err := http.Get(redirectURL) //nolint:noctx // a test request
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	l.waitForOutput(t, regexp.MustCompile(`Press Enter to continue\.`))
	typeLine(t, terminal, "")
	l.waitForOutput(t, regexp.MustCompile(`Do you want to create an SSH configuration file automatically\?`))
	typeLine(t, terminal, "n")

	_, stderr, err := l.wait(t)
	require.NoError(t, err)
	assert.Contains(t, stderr, "You are logged in.")
	assert.NotContains(t, stderr, "The browser command failed")
	assert.NoFileExists(t, filepath.Join(f.home, ".ssh", "config"))
}

// TestAuthBrowserLogin_PipeInTerminal checks that --pipe prints the local URL, which starts the login, even if the
// command could ask for a pasted URL.
func TestAuthBrowserLogin_PipeInTerminal(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiServer := newMyUserAPI(t)
	defer apiServer.Close()

	f := newInteractiveGoAuthFactory(t, apiServer.URL, authServer.URL)
	f.useTerminal()
	l := startBrowserLogin(t, f, "--pipe")
	assert.Equal(t, authServer.URL+"/oauth2/authorize", strings.Split(l.authorizeURL(t).String(), "?")[0])

	l.logIn(t)
	stdout, stderr, err := l.wait(t)
	require.NoError(t, err)
	assert.Equal(t, l.localURL+"\n", stdout)
	assert.NotContains(t, stderr, pasteHelp)
	assert.NotContains(t, stderr, "Press Enter")
}

// TestAuthBrowserLogin_PasteEndsLogin checks the pasted URLs that end the login without success.
func TestAuthBrowserLogin_PasteEndsLogin(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	t.Cleanup(authServer.Close)

	cases := []struct {
		name       string
		query      url.Values
		wantStderr string
	}{
		{
			name:       "OAuth error",
			query:      url.Values{"error": {"access_denied"}, "error_description": {"Denied\x1b[2J"}},
			wantStderr: "  OAuth 2.0 error: access_denied\n  Description: Denied[2J\n",
		},
		{
			name:       "code that the auth server refuses",
			query:      url.Values{"code": {"unknown-code"}},
			wantStderr: "The authorization code is invalid.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newInteractiveGoAuthFactory(t, "", authServer.URL)
			terminal := f.useTerminal()
			l := startLogin(t, f, "--browser=0")
			u, err := url.Parse(l.waitForAuthorizeURL(t))
			require.NoError(t, err)
			c.query.Set("state", u.Query().Get("state"))

			typeLine(t, terminal, l.localURL+"/?"+c.query.Encode())
			_, stderr, err := l.wait(t)
			assertExitCode(t, 1, err)
			assert.Contains(t, stderr, c.wantStderr)
		})
	}
}

// TestAuthBrowserLogin_BrowserFails checks what happens when the browser command exits with an error.
func TestAuthBrowserLogin_BrowserFails(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	t.Cleanup(authServer.Close)
	apiServer := newMyUserAPI(t)
	t.Cleanup(apiServer.Close)

	writeBrowser := func(t *testing.T, script string) string {
		browser := filepath.Join(t.TempDir(), "browser")
		require.NoError(t, os.WriteFile(browser, []byte("#!/bin/sh\n"+script+"\nexit 1\n"), 0o755))
		return browser
	}

	t.Run("before the login", func(t *testing.T) {
		t.Parallel()
		f := newInteractiveGoAuthFactory(t, apiServer.URL, authServer.URL)
		f.extraEnv = append(f.extraEnv, "DISPLAY=:0")
		terminal := f.useTerminal()
		firstURLFile := filepath.Join(t.TempDir(), "url")
		l := startLogin(t, f, "--browser",
			writeBrowser(t, `curl -fsS -o /dev/null -w '%{redirect_url}' "$1" > '`+firstURLFile+`'`))
		authURL := l.waitForAuthorizeURL(t)
		l.waitForOutput(t, regexp.MustCompile(regexp.QuoteMeta(pasteHelp)))
		assert.Contains(t, l.stderr.String(), "The browser command failed. If it opened a page, close that page")

		// The browser may have opened the first URL, which is no longer valid.
		firstURL, err := os.ReadFile(firstURLFile)
		require.NoError(t, err)
		firstRedirectURL := authorize(t, string(firstURL))
		require.True(t, strings.HasPrefix(firstRedirectURL, l.localURL), "the local server must not change")
		status, _, body := l.get(t, strings.TrimPrefix(firstRedirectURL, l.localURL), "")
		assert.Equal(t, http.StatusUnauthorized, status)
		assert.Contains(t, body, "Invalid state parameter")
		typeLine(t, terminal, firstRedirectURL)
		l.waitForOutput(t, regexp.MustCompile(regexp.QuoteMeta(invalidPaste)))
		assert.True(t, l.running(), "the login must not end")

		typeLine(t, terminal, authorize(t, authURL))
		_, stderr, err := l.wait(t)
		require.NoError(t, err)
		assert.Contains(t, stderr, "You are logged in.")
	})

	t.Run("after the login", func(t *testing.T) {
		t.Parallel()
		f := newInteractiveGoAuthFactory(t, apiServer.URL, authServer.URL)
		f.extraEnv = append(f.extraEnv, "DISPLAY=:0")
		f.useTerminal()
		l := startLogin(t, f, "--browser", writeBrowser(t, `curl -fsSL -o /dev/null "$1"`))
		_, stderr, err := l.wait(t)
		require.NoError(t, err)
		assert.Contains(t, stderr, "You are logged in.")
		assert.NotContains(t, stderr, pasteHelp)
		assert.NotContains(t, stderr, "Please open the following URL")
	})
}
