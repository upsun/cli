package commands

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestLoginServer() *loginServer {
	return &loginServer{
		cnf:       testConfig(),
		localURL:  "http://127.0.0.1:5555",
		authorize: "https://auth.example.com/oauth2/authorize",
		state:     "s",
		verifier:  "v",
		result:    make(chan loginResult, 1),
	}
}

func TestLoginServer(t *testing.T) {
	cases := []struct {
		name       string
		host       string
		query      string
		pasteMode  bool
		wantStatus int
		wantResult bool
	}{
		{name: "start", query: "", wantStatus: http.StatusFound},
		{name: "start in paste mode", query: "", pasteMode: true, wantStatus: http.StatusOK},
		{name: "other host", host: "attacker.example:1234", query: "", wantStatus: http.StatusMisdirectedRequest},
		{name: "code", query: "state=s&code=c", wantStatus: http.StatusFound, wantResult: true},
		{name: "code in paste mode", query: "state=s&code=c", pasteMode: true, wantStatus: http.StatusFound,
			wantResult: true},
		{name: "empty code", query: "state=s&code=", wantStatus: http.StatusUnauthorized},
		{name: "code with wrong state", query: "state=x&code=c", wantStatus: http.StatusUnauthorized},
		{name: "error", query: "state=s&error=access_denied", wantStatus: http.StatusUnauthorized, wantResult: true},
		{name: "error without state", query: "error=access_denied", wantStatus: http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ls := newTestLoginServer()
			ls.pasteMode = c.pasteMode
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/?"+c.query, http.NoBody)
			if c.host != "" {
				req.Host = c.host
			}
			w := httptest.NewRecorder()
			ls.ServeHTTP(w, req)
			assert.Equal(t, c.wantStatus, w.Code)
			assert.Equal(t, c.wantResult, len(ls.result) == 1)
		})
	}
}

func TestLoginServer_ReceivePastedURL(t *testing.T) {
	success := loginResult{code: "c", verifier: "v"}
	cases := []struct {
		name     string
		pasted   string
		wantEnds bool
		want     loginResult
	}{
		{name: "code", pasted: "http://127.0.0.1:5555/?code=c&scope=offline_access&state=s", wantEnds: true, want: success},
		{name: "no trailing slash", pasted: "http://127.0.0.1:5555?code=c&state=s", wantEnds: true, want: success},
		{name: "outer spaces", pasted: " \thttp://127.0.0.1:5555/?code=c&state=s \r", wantEnds: true, want: success},
		{name: "OAuth error", pasted: "http://127.0.0.1:5555/?error=access_denied&error_description=No&state=s",
			wantEnds: true, want: loginResult{err: "access_denied", errDescription: "No"}},
		{name: "OAuth error with wrong state", pasted: "http://127.0.0.1:5555/?error=access_denied&state=x"},
		{name: "wrong scheme", pasted: "https://127.0.0.1:5555/?code=c&state=s"},
		{name: "wrong host", pasted: "http://localhost:5555/?code=c&state=s"},
		{name: "wrong port", pasted: "http://127.0.0.1:5556/?code=c&state=s"},
		{name: "wrong path", pasted: "http://127.0.0.1:5555/other?code=c&state=s"},
		{name: "wrong state", pasted: "http://127.0.0.1:5555/?code=c&state=x"},
		{name: "no state", pasted: "http://127.0.0.1:5555/?code=c"},
		{name: "empty code", pasted: "http://127.0.0.1:5555/?code=&state=s"},
		{name: "no parameters", pasted: "http://127.0.0.1:5555/"},
		{name: "code only", pasted: "c"},
		{name: "empty line", pasted: ""},
		{name: "malformed URL", pasted: "http://127.0.0.1:5555/%zz?code=c&state=s\x00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ls := newTestLoginServer()
			require.Equal(t, c.wantEnds, ls.receivePastedURL(c.pasted))
			require.Equal(t, c.wantEnds, len(ls.result) == 1)
			if c.wantEnds {
				assert.Equal(t, c.want, <-ls.result)
			}
		})
	}
}

func TestLoginServer_FirstResponseWins(t *testing.T) {
	ls := newTestLoginServer()
	ls.handle(url.Values{"code": {"c"}, "state": {"s"}})
	ls.receivePastedURL("http://127.0.0.1:5555/?error=access_denied&state=s")
	assert.Equal(t, loginResult{code: "c", verifier: "v"}, <-ls.result)
	assert.Empty(t, ls.result)
}

func TestLoginServer_SwitchToPaste(t *testing.T) {
	t.Run("starts a new authorization request", func(t *testing.T) {
		ls := newTestLoginServer()
		before, err := url.Parse(ls.authorizeURL())
		require.NoError(t, err)

		require.True(t, ls.switchToPaste())

		after, err := url.Parse(ls.authorizeURL())
		require.NoError(t, err)
		assert.NotEqual(t, before.Query().Get("state"), after.Query().Get("state"))
		assert.NotEqual(t, before.Query().Get("code_challenge"), after.Query().Get("code_challenge"))
		assert.False(t, ls.receivePastedURL("http://127.0.0.1:5555/?code=c&state=s"), "the first state must not be accepted")
		require.True(t, ls.receivePastedURL("http://127.0.0.1:5555/?code=c&state="+after.Query().Get("state")))
		assert.Equal(t, after.Query().Get("code_challenge"), pkceChallenge((<-ls.result).verifier))
	})

	t.Run("keeps a result that has arrived", func(t *testing.T) {
		ls := newTestLoginServer()
		ls.handle(url.Values{"code": {"c"}, "state": {"s"}})
		assert.False(t, ls.switchToPaste())
		assert.Equal(t, loginResult{code: "c", verifier: "v"}, <-ls.result)
	})
}

func TestWaitForLogin(t *testing.T) {
	const validURL = "http://127.0.0.1:5555/?code=c&state=s"
	success := loginResult{code: "c", verifier: "v"}

	t.Run("asks again after an invalid URL", func(t *testing.T) {
		r, w := io.Pipe()
		defer w.Close()
		go func() { _, _ = io.WriteString(w, "http://127.0.0.1:5555/?code=secret&state=x\n"+validURL+"\n") }()
		var stderr bytes.Buffer
		res, pending, err := waitForLogin(t.Context(), newTestLoginServer(), r, &stderr, time.Minute)
		require.NoError(t, err)
		assert.Equal(t, success, res)
		assert.Nil(t, pending)
		assert.Contains(t, stderr.String(), "This URL is not valid for this login.")
		assert.NotContains(t, stderr.String(), "secret")
	})

	t.Run("waits for the callback after the end of the input", func(t *testing.T) {
		ls := newTestLoginServer()
		r, w := io.Pipe()
		require.NoError(t, w.Close())
		// The callback arrives only after the message about the input.
		stderrReader, stderrWriter := io.Pipe()
		go func() {
			_, _ = readLine(stderrReader)
			ls.handle(url.Values{"code": {"c"}, "state": {"s"}})
		}()
		res, pending, err := waitForLogin(t.Context(), ls, r, stderrWriter, time.Minute)
		require.NoError(t, err)
		assert.Equal(t, success, res)
		assert.Nil(t, pending)
	})

	t.Run("leaves the input to the next question after a callback", func(t *testing.T) {
		ls := newTestLoginServer()
		r, w := io.Pipe()
		defer w.Close()
		ls.handle(url.Values{"code": {"c"}, "state": {"s"}})
		res, pending, err := waitForLogin(t.Context(), ls, r, io.Discard, time.Minute)
		require.NoError(t, err)
		assert.Equal(t, success, res)
		require.NotNil(t, pending)

		// The user types only after the message.
		stderrReader, stderrWriter := io.Pipe()
		go func() {
			message, _ := readLine(stderrReader)
			_, _ = io.WriteString(w, message+"\nanswer\n")
		}()
		finishRead(pending, stderrWriter)
		line, err := readLine(r)
		require.NoError(t, err)
		assert.Equal(t, "answer", line)
	})

	t.Run("times out during a read", func(t *testing.T) {
		r, w := io.Pipe()
		defer w.Close()
		res, _, err := waitForLogin(t.Context(), newTestLoginServer(), r, io.Discard, 20*time.Millisecond)
		require.NoError(t, err)
		assert.Equal(t, loginResult{}, res)
	})
}

func TestStripControl(t *testing.T) {
	assert.Equal(t, "a[31mbcdef é 日本", stripControl("a\x1b[31mb\rc\nd\x7fe\u009bf é 日本"))
}
