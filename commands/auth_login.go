package commands

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/upsun/cli/internal/auth"
	"github.com/upsun/cli/internal/auth/store"
	"github.com/upsun/cli/internal/config"
)

const loginTimeout = 30 * time.Minute

type browserLoginOptions struct {
	force   bool
	methods []string
	maxAge  *int
	browser string
	pipe    bool
}

func newBrowserLoginCommand(cnf *config.Config) *cobra.Command {
	exe := cnf.Application.Executable
	cmd := &cobra.Command{
		Use:     "auth:browser-login",
		Aliases: []string{"login"},
		Short:   "Log in via a browser",
		Args:    cobra.NoArgs,
		Long: fmt.Sprintf("Use this command to log in to the %s using a web browser.\n\n"+
			"It launches a temporary local website which redirects you to log in if necessary, "+
			"and then captures the resulting authorization code.\n\n"+
			"Your system's default browser will be used. You can override this using the --browser option.\n\n"+
			"If no browser can be opened, e.g. on a remote machine, the command shows a URL. Open it in a browser on "+
			"any machine. If the browser then fails to load a page on 127.0.0.1, copy the full URL of that page, and "+
			"paste it into the terminal. To log in this way when a browser is available (e.g. with X11 forwarding), "+
			"use --browser 0.\n\n"+
			"Alternatively, to log in using an API token (without a browser), run: %s auth:api-token-login\n\n%s",
			cnf.Application.Name, exe, nonInteractiveAuthHelp(cnf)),
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts := &browserLoginOptions{}
			opts.force, _ = cmd.Flags().GetBool("force")
			methods, _ := cmd.Flags().GetStringSlice("method")
			opts.methods = methods
			if cmd.Flags().Changed("max-age") {
				s, _ := cmd.Flags().GetString("max-age")
				v, err := strconv.Atoi(s)
				if err != nil || v < 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), "The --max-age value must be a non-negative integer.")
					return &exitError{code: 1}
				}
				opts.maxAge = &v
			}
			opts.browser, _ = cmd.Flags().GetString("browser")
			opts.pipe, _ = cmd.Flags().GetBool("pipe")
			m, err := newAuthManager(cnf, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			return runBrowserLogin(cmd, cnf, m, opts)
		},
	}
	cmd.Flags().BoolP("force", "f", false, "Log in again, even if already logged in")
	cmd.Flags().StringSlice("method", nil, "Require specific authentication method(s)")
	cmd.Flags().String("max-age", "", "The maximum age (in seconds) of the web authentication session")
	cmd.Flags().String("browser", "", "The browser to use to open the URL. Set 0 for none.")
	cmd.Flags().Bool("pipe", false, "Output the URL to stdout.")
	return cmd
}

func runBrowserLogin(cmd *cobra.Command, cnf *config.Config, m *auth.Manager, opts *browserLoginOptions) error {
	ctx := cmd.Context()
	stderr := cmd.ErrOrStderr()
	if has, err := m.HasConfiguredToken(); err != nil {
		return err
	} else if has {
		fmt.Fprintln(stderr, "Cannot log in via the browser, because an API token is set via config.")
		return &exitError{code: 1}
	}
	if !isInteractive(cmd) {
		fmt.Fprintln(stderr, "Non-interactive use of this command is not supported.")
		fmt.Fprintln(stderr, "\n"+nonInteractiveAuthHelp(cnf))
		return &exitError{code: 1}
	}
	if advice := sessionAdvice(ctx, cnf, m, "Change this using"); advice != nil {
		fmt.Fprintln(stderr, strings.Join(advice, "\n"))
		fmt.Fprintln(stderr)
	}

	if !opts.force && len(opts.methods) == 0 && opts.maxAge == nil {
		status, err := m.Status(ctx)
		var kerr *store.KeychainError
		switch {
		case errors.As(err, &kerr):
			// The session cannot be read, but it can be replaced.
			debugLogf("Failed to check the current session. Continuing with login: %s", err)
		case err != nil:
			return err
		}
		if status != nil && status.LoggedIn {
			// Check whether the login is still valid. If so, only log in again if the user confirms.
			account, err := getMyAccount(ctx, cnf, m)
			if err == nil {
				fmt.Fprintf(stderr, "You are already logged in as %s (%s)\n",
					color.GreenString(account.Username), color.GreenString(account.Email))
				ok, err := confirm(cmd, "Log in anyway?", false)
				if err != nil {
					return err
				}
				if !ok {
					return &exitError{code: 1}
				}
				opts.force = true
			} else {
				debugLogf("Already logged in, but a test request failed. Continuing with login: %s", err)
			}
		}
	}

	// The system assigns a free port: the auth server allows any port for loopback redirects (RFC 8252).
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("failed to start a local server: %w", err)
	}
	localURL := "http://" + listener.Addr().String()

	prompt := "consent"
	if opts.force {
		prompt = "consent select_account"
	}
	ls := &loginServer{
		cnf:       cnf,
		localURL:  localURL,
		authorize: m.Settings.AuthorizeURL,
		clientID:  m.Settings.ClientID,
		state:     randomString(),
		verifier:  randomString(),
		prompt:    prompt,
		methods:   opts.methods,
		maxAge:    opts.maxAge,
		result:    make(chan loginResult, 1),
	}
	canPaste := !opts.pipe && stdinIsTerminal(cmd)
	paste := canPaste && !canOpenURLs(opts.browser)
	ls.pasteMode = paste
	srv := &http.Server{Handler: ls, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	switch {
	case opts.pipe:
		fmt.Fprintln(cmd.OutOrStdout(), localURL)
	case opts.browser != "0" && openURL(localURL, opts.browser):
		fmt.Fprintf(stderr, "Opened URL: %s\n", color.GreenString(localURL))
		fmt.Fprintln(stderr, "Please use the browser to log in.")
	case paste || canPaste && ls.switchToPaste():
		if !paste {
			fmt.Fprintln(stderr, "The browser command failed. If it opened a page, close that page: "+
				"it cannot complete the login.")
			fmt.Fprintln(stderr)
		}
		paste = true
		fmt.Fprintln(stderr, "Please open the following URL in a browser and log in:")
		fmt.Fprintln(stderr, color.GreenString(ls.authorizeURL()))
	case canPaste:
		debugLogf("The browser command failed, but the login is complete")
	default:
		fmt.Fprintln(stderr, "Please open the following URL in a browser and log in:")
		fmt.Fprintln(stderr, color.GreenString(localURL))
	}
	fmt.Fprintln(stderr)
	fmt.Fprintln(stderr, color.New(color.Bold).Sprint("Help:"))
	fmt.Fprintln(stderr, "  Leave this command running during login.")
	fmt.Fprintln(stderr, "  If you need to quit, use Ctrl+C.")
	fmt.Fprintln(stderr)

	var pasteInput io.Reader
	if paste {
		pasteInput = cmd.InOrStdin()
		fmt.Fprintln(stderr, "If the browser fails to load a page on 127.0.0.1, copy the full URL of that page from the "+
			"address bar, and paste it here.")
		fmt.Fprintln(stderr, color.YellowString("Paste this URL only into this terminal. Never send it to anyone."))
		fmt.Fprintln(stderr)
	}
	res, pending, err := waitForLogin(ctx, ls, pasteInput, stderr, loginTimeout)
	if err != nil {
		return err
	}
	// Allow a little time for the final page to be displayed in the browser.
	time.Sleep(100 * time.Millisecond)

	if res.code == "" {
		fmt.Fprintln(stderr, "Failed to get an authorization code.")
		fmt.Fprintln(stderr)
		switch {
		case res.err != "" && res.errDescription != "":
			fmt.Fprintln(stderr, "  OAuth 2.0 error: "+color.RedString(stripControl(res.err)))
			fmt.Fprintln(stderr, "  Description: "+stripControl(res.errDescription))
			if res.errHint != "" {
				fmt.Fprintln(stderr, "  Hint: "+stripControl(res.errHint))
			}
			fmt.Fprintln(stderr)
		case res.errDescription != "":
			fmt.Fprintln(stderr, stripControl(res.errDescription))
			fmt.Fprintln(stderr)
		}
		fmt.Fprintln(stderr, "Please try again.")
		return &exitError{code: 1}
	}

	fmt.Fprintln(stderr, "Login information received. Verifying...")
	entry, err := m.OAuth.ExchangeCode(ctx, res.code, res.verifier, localURL)
	if err != nil {
		return fmt.Errorf("failed to exchange the authorization code: %w", err)
	}
	// This comes after the exchange, because the code expires quickly.
	finishRead(pending, stderr)
	if err := saveLogin(cmd, cnf, m, entry, ""); err != nil {
		return err
	}

	if entry.RefreshToken == "" {
		fmt.Fprintln(stderr)
		fmt.Fprintln(stderr, color.New(color.Bold, color.FgYellow).Sprint("Warning:"))
		fmt.Fprintln(stderr, "No refresh token is available. This will cause frequent login errors.")
		fmt.Fprintln(stderr, "Please contact support.")
		fmt.Fprintf(stderr, "For internal use: the OAuth 2 client is probably misconfigured (client ID: %s).\n",
			color.YellowString(m.Settings.ClientID))
	}
	return nil
}

// inputLine is the result of reading a line of input.
type inputLine struct {
	text string
	err  error
}

// waitForLogin waits for a response from the local server or, if input is not nil, for a pasted redirect URL.
// It returns an empty result on a timeout. If pending is not nil, a read of the input has not finished: see finishRead.
func waitForLogin(ctx context.Context, ls *loginServer, input io.Reader, stderr io.Writer, timeout time.Duration) (
	res loginResult, pending <-chan inputLine, err error,
) {
	if input != nil {
		pending = startRead(input)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case res := <-ls.result:
			return res, pending, nil
		case line := <-pending:
			if line.err != nil {
				debugLogf("Failed to read the input: %s", line.err)
				fmt.Fprintln(stderr, "Cannot read a pasted URL. Still waiting for the browser.")
				pending = nil
				continue
			}
			if ls.receivePastedURL(line.text) {
				return <-ls.result, nil, nil
			}
			fmt.Fprintln(stderr, "This URL is not valid for this login. "+
				"Copy the full URL from the address bar, and paste it here.")
			pending = startRead(input)
		case <-timer.C:
			fmt.Fprintf(stderr, "Login timed out after %.0f minutes\n\n", timeout.Minutes())
			return loginResult{}, pending, nil
		case <-ctx.Done():
			return loginResult{}, pending, ctx.Err()
		}
	}
}

// startRead reads a line in the background.
func startRead(input io.Reader) <-chan inputLine {
	ch := make(chan inputLine, 1)
	go func() {
		text, err := readLine(input)
		ch <- inputLine{text: text, err: err}
	}()
	return ch
}

// finishRead waits for a pending read of the input to finish, and discards the line. A terminal read cannot be
// canceled, and it would take the answer to the next question, including one asked by the legacy CLI.
func finishRead(pending <-chan inputLine, stderr io.Writer) {
	if pending == nil {
		return
	}
	select {
	case <-pending:
		return
	default:
	}
	fmt.Fprintln(stderr, "Press Enter to continue.")
	<-pending
}

// stripControl removes control characters, so that text from a request cannot send commands to the terminal.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// saveLogin logs out of the previous session, saves the new tokens, and runs the legacy CLI's post-login steps.
// For an API token login, entry holds the tokens from exchanging apiToken.
func saveLogin(cmd *cobra.Command, cnf *config.Config, m *auth.Manager, entry *store.Entry, apiToken string) error {
	ctx := cmd.Context()
	id := m.Settings.SessionID
	if err := m.LogoutToReplace(ctx, id, apiToken); err != nil {
		return err
	}
	if apiToken != "" {
		if err := m.Save(ctx, auth.APITokenSessionID(apiToken), entry); err != nil {
			return err
		}
		entry = &store.Entry{APIToken: apiToken}
	}
	if err := clearLegacySessionFiles(cnf, id, []string{id}, false); err != nil {
		return err
	}
	if err := m.Save(ctx, id, entry); err != nil {
		return err
	}
	stderr := cmd.ErrOrStderr()
	fmt.Fprintln(stderr, "You are logged in.")
	if err := runLegacyAuthHook(cmd, cnf, "auth:post-login"); err != nil {
		return err
	}
	account, err := getMyAccount(ctx, cnf, m)
	if err != nil {
		return fmt.Errorf("failed to load account information: %w", err)
	}
	fmt.Fprintf(stderr, "\nUsername: %s\nEmail address: %s\n",
		color.GreenString(account.Username), color.GreenString(account.Email))
	return nil
}

type myAccount struct {
	Username string `json:"username"`
	Email    string `json:"email"`
}

// getMyAccount fetches the current user, without offering a login.
func getMyAccount(ctx context.Context, cnf *config.Config, m *auth.Manager) (*myAccount, error) {
	u, err := url.JoinPath(m.Settings.BaseURL, "users", "me")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := auth.NewClient(m, auth.NewHTTPClient(cnf, m.Settings).Transport).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status: %s", resp.Status)
	}
	var a myAccount
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return nil, err
	}
	return &a, nil
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// pkceChallenge applies the PKCE S256 transformation (RFC 7636).
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type loginResult struct {
	code, verifier               string
	err, errDescription, errHint string
}

// loginServer is the local web server that starts the OAuth 2.0 flow and receives the authorization code.
type loginServer struct {
	cnf       *config.Config
	localURL  string
	authorize string
	clientID  string
	prompt    string
	methods   []string
	maxAge    *int
	result    chan loginResult

	// mu guards the fields below, once the server has started. Only the command changes them.
	mu       sync.Mutex
	state    string
	verifier string
	// pasteMode means that the terminal shows the authorization URL, so the local page must not.
	pasteMode bool
}

type loginPage struct {
	status   int
	location string
	title    string
	content  string
}

func (s *loginServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	// Other hosts are rejected, against DNS rebinding.
	if r.Host != strings.TrimPrefix(s.localURL, "http://") {
		http.Error(w, "Invalid host", http.StatusMisdirectedRequest)
		return
	}
	p := s.handle(r.URL.Query())
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if p.location != "" {
		w.Header().Set("Location", p.location)
	}
	w.WriteHeader(p.status)
	_, _ = w.Write([]byte(s.render(p))) //nolint:gosec // values from the request are escaped
}

func (s *loginServer) handle(q url.Values) *loginPage {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case q.Has("state") && q.Has("code"):
		// The response after a successful OAuth 2.0 redirect.
		r, _ := s.receive(q)
		if r.code == "" {
			return errorPage(&r)
		}
		return &loginPage{
			status:   http.StatusFound,
			location: s.localURL + "/?done",
			content:  "<p>Authentication response received, please wait...</p>",
		}
	case q.Has("done"):
		return &loginPage{
			status:  http.StatusOK,
			title:   "Successfully logged in",
			content: "<p>You can return to the command line</p>",
		}
	case q.Has("error"):
		r, _ := s.receive(q)
		return errorPage(&r)
	case s.pasteMode:
		return &loginPage{
			status:  http.StatusOK,
			title:   "Log in",
			content: "<p>Open the URL shown in the terminal</p>",
		}
	}
	authURL := s.authorizeURL()
	return &loginPage{
		status:   http.StatusFound,
		location: authURL,
		content:  `<p><a href="` + html.EscapeString(authURL) + `">Log in</a>.</p>`,
	}
}

// checkResponse reads the parameters of an OAuth 2.0 redirect, and reports whether they end the login.
// Only a response with the right state does, so that other pages cannot.
func (s *loginServer) checkResponse(q url.Values) (r loginResult, ends bool) {
	validState := q.Get("state") == s.state
	switch {
	case !q.Has("code"):
		return loginResult{
			err: q.Get("error"), errDescription: q.Get("error_description"), errHint: q.Get("error_hint"),
		}, validState && q.Get("error") != ""
	case !validState:
		return loginResult{errDescription: "Invalid state parameter"}, false
	case q.Has("code_challenge") && q.Get("code_challenge") != pkceChallenge(s.verifier):
		return loginResult{errDescription: "Invalid returned code_challenge parameter"}, true
	case q.Get("code") == "":
		return loginResult{errDescription: "Missing authorization code"}, false
	}
	return loginResult{code: q.Get("code"), verifier: s.verifier}, true
}

// receivePastedURL receives a redirect URL that the user pasted, and reports whether it ends the login.
func (s *loginServer) receivePastedURL(pasted string) bool {
	u, err := url.Parse(strings.TrimSpace(pasted))
	if err != nil || u.Scheme+"://"+u.Host != s.localURL || (u.Path != "" && u.Path != "/") {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ends := s.receive(u.Query())
	return ends
}

// switchToPaste makes the login continue with a pasted URL, after a browser command failed. It starts a new
// authorization request, as the local page showed the first one. It returns false if the login already has a result.
func (s *loginServer) switchToPaste() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.result) > 0 {
		return false
	}
	s.state, s.verifier = randomString(), randomString()
	s.pasteMode = true
	return true
}

// receive checks a response, and reports it to the command if it ends the login. Only the first one counts.
func (s *loginServer) receive(q url.Values) (r loginResult, ends bool) {
	r, ends = s.checkResponse(q)
	if ends {
		select {
		case s.result <- r:
		default:
		}
	}
	return r, ends
}

func errorPage(r *loginResult) *loginPage {
	p := &loginPage{status: http.StatusUnauthorized, title: "Error"}
	if r.err != "" {
		p.content += `<p class="error"><code>` + html.EscapeString(r.err) + `</code></p>`
	}
	if r.errDescription != "" {
		p.content += `<p class="error">` + html.EscapeString(r.errDescription) + `</p>`
	}
	if r.errHint != "" {
		p.content += `<p class="error error-hint">` + html.EscapeString(r.errHint) + `</p>`
	}
	p.content += "<p>Please try again</p>"
	return p
}

func (s *loginServer) authorizeURL() string {
	params := url.Values{
		"redirect_uri":          {s.localURL},
		"state":                 {s.state},
		"client_id":             {s.clientID},
		"prompt":                {s.prompt},
		"response_type":         {"code"},
		"code_challenge":        {pkceChallenge(s.verifier)},
		"code_challenge_method": {"S256"},
		"scope":                 {"offline_access"},
	}
	if len(s.methods) > 0 {
		params.Set("amr", strings.Join(s.methods, " "))
	}
	if s.maxAge != nil {
		params.Set("max_age", strconv.Itoa(*s.maxAge))
	}
	sep := "?"
	if strings.Contains(s.authorize, "?") {
		sep = "&"
	}
	// PHP's http_build_query with RFC 3986 encoding uses %20 for spaces.
	return s.authorize + sep + strings.ReplaceAll(params.Encode(), "+", "%20")
}

var loginPlaceholder = regexp.MustCompile(`\{\{\s*(content|title)\s*}}`)

func (s *loginServer) render(p *loginPage) string {
	body := "<h1>" + p.title + "</h1>" + p.content
	if tpl := s.cnf.BrowserLogin.Body; tpl != "" {
		body = loginPlaceholder.ReplaceAllStringFunc(tpl, func(m string) string {
			if strings.Contains(m, "content") {
				return p.content
			}
			return p.title
		})
	}
	var css string
	if s.cnf.BrowserLogin.CSS != "" {
		css = "<style>\n" + s.cnf.BrowserLogin.CSS + "\n</style>\n"
	}
	return `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="utf-8">
    <title>` + html.EscapeString(s.cnf.Application.Name) + `: Authentication (temporary URL)</title>
    <style>
        html {
            font-family: "Helvetica Neue", Helvetica, Arial, sans-serif;
            font-weight: 300;
            background-color: #eee;
        }
        body {
            text-align: center;
        }
        img.icon {
            display: block;
            margin: 3em auto 1em;
        }
        h1 {
            font-weight: 100;
            margin: 1em auto;
        }
        .error {
            color: darkred;
        }
        .error-hint {
            font-style: oblique;
        }
    </style>
    ` + css + `</head>
<body>
` + body + `
</body>
</html>
`
}
