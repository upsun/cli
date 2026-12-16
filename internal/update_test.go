package internal

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/upsun/cli/internal/state"
)

func TestNotificationFromState(t *testing.T) {
	const now = 1_700_000_000

	newState := func(latest string, lastNotified int64) state.State {
		var s state.State
		s.Updates.KnownLatestVersion = latest
		s.Updates.LastNotified = lastNotified
		return s
	}

	t.Run("newer version not yet notified", func(t *testing.T) {
		rel := notificationFromState(newState("v2.0.0", 0), "upsun/cli", "v1.0.0", now)
		if assert.NotNil(t, rel) {
			assert.Equal(t, "v2.0.0", rel.Version)
			assert.Equal(t, "https://github.com/upsun/cli/releases/tag/v2.0.0", rel.URL)
		}
	})

	t.Run("no cached version", func(t *testing.T) {
		assert.Nil(t, notificationFromState(newState("", 0), "upsun/cli", "v1.0.0", now))
	})

	t.Run("cached version not newer", func(t *testing.T) {
		assert.Nil(t, notificationFromState(newState("v1.0.0", 0), "upsun/cli", "v1.0.0", now))
		assert.Nil(t, notificationFromState(newState("v0.9.0", 0), "upsun/cli", "v1.0.0", now))
	})

	t.Run("nightly build", func(t *testing.T) {
		const nightly = "5.15.3-nightly.20261103+abc1234"
		assert.Nil(t, notificationFromState(newState("v5.15.2", 0), "upsun/cli", nightly, now))
		assert.NotNil(t, notificationFromState(newState("v5.15.3", 0), "upsun/cli", nightly, now))
		assert.NotNil(t, notificationFromState(newState("v5.16.0", 0), "upsun/cli", nightly, now))
	})

	t.Run("notified within the past week is throttled", func(t *testing.T) {
		lastNotified := int64(now - 3*24*60*60) // 3 days ago
		assert.Nil(t, notificationFromState(newState("v2.0.0", lastNotified), "upsun/cli", "v1.0.0", now))
	})

	t.Run("notified over a week ago shows again", func(t *testing.T) {
		lastNotified := int64(now - 8*24*60*60) // 8 days ago
		assert.NotNil(t, notificationFromState(newState("v2.0.0", lastNotified), "upsun/cli", "v1.0.0", now))
	})

	t.Run("a version newer than the one notified is not throttled", func(t *testing.T) {
		s := newState("v2.1.0", now-3*24*60*60)
		s.Updates.NotifiedVersion = "v2.0.0"
		rel := notificationFromState(s, "upsun/cli", "v1.0.0", now)
		if assert.NotNil(t, rel) {
			assert.Equal(t, "v2.1.0", rel.Version)
		}
	})

	t.Run("the version notified is throttled, then shown again", func(t *testing.T) {
		s := newState("v2.0.0", now-3*24*60*60)
		s.Updates.NotifiedVersion = "v2.0.0"
		assert.Nil(t, notificationFromState(s, "upsun/cli", "v1.0.0", now))
		s.Updates.LastNotified = now - 8*24*60*60
		assert.NotNil(t, notificationFromState(s, "upsun/cli", "v1.0.0", now))
	})

	t.Run("notifies when last notified is in the future", func(t *testing.T) {
		lastNotified := int64(now + 30*24*60*60) // clock skew
		assert.NotNil(t, notificationFromState(newState("v2.0.0", lastNotified), "upsun/cli", "v1.0.0", now))
	})
}

func TestUpdateCheckWait(t *testing.T) {
	t.Run("nil check returns immediately", func(t *testing.T) {
		var c *UpdateCheck
		start := time.Now()
		assert.False(t, c.Wait(time.Second))
		assert.Less(t, time.Since(start), 100*time.Millisecond)
	})

	t.Run("returns when the check finishes", func(t *testing.T) {
		c := &UpdateCheck{done: make(chan struct{})}
		go func() {
			time.Sleep(10 * time.Millisecond)
			close(c.done)
		}()
		start := time.Now()
		assert.True(t, c.Wait(5*time.Second))
		assert.Less(t, time.Since(start), time.Second)
	})

	t.Run("gives up after the timeout", func(t *testing.T) {
		c := &UpdateCheck{done: make(chan struct{})}
		start := time.Now()
		assert.False(t, c.Wait(50*time.Millisecond))
		assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond)
	})
}

func TestLatestWingetVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifests/u/Upsun/CLI":
			fmt.Fprint(w, `[{"name":"5.9.0","type":"dir"},{"name":"5.13.0","type":"dir"},`+
				`{"name":"5.10.1","type":"dir"},{"name":"README.md","type":"file"},{"name":"other","type":"dir"}]`)
		case "/manifests/e/Example/Empty":
			fmt.Fprint(w, `[]`)
		case "/manifests/e/Example/Error":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cases := []struct {
		pkg     string
		want    string
		wantErr bool
	}{
		{"Upsun.CLI", "v5.13.0", false},
		{"Example.Empty", "", false},
		{"Example.Missing", "", false},
		{"Example.Error", "", true},
	}
	for _, c := range cases {
		t.Run(c.pkg, func(t *testing.T) {
			got, err := latestWingetVersion(srv.Client(), srv.URL+"/manifests", c.pkg)
			if c.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, c.want, got)
		})
	}
}

func TestIsDevVersion(t *testing.T) {
	cases := []struct {
		version string
		dev     bool
	}{
		{"0.0.0", true},
		{"0.0.0-pr123+abc1234", true},
		{"v0.0.0-20261103101500-abc123456789+dirty", true},
		{"5.15.2", false},
		{"v5.15.2", false},
		{"5.15.3-2026-11-03-abc1234-next", false},
	}
	for _, c := range cases {
		t.Run(c.version, func(t *testing.T) {
			assert.Equal(t, c.dev, isDevVersion(c.version))
		})
	}
}

func TestUpdatesDisabledByEnv(t *testing.T) {
	cases := []struct {
		name     string
		env      map[string]string
		disabled bool
	}{
		{"none", nil, false},
		{"disabled", map[string]string{"TEST_UPDATES_CHECK": "0"}, true},
		{"enabled", map[string]string{"TEST_UPDATES_CHECK": "1"}, false},
		{"CI", map[string]string{"CI": "true"}, true},
		{"Jenkins", map[string]string{"BUILD_NUMBER": "1"}, true},
		{"run by the legacy CLI", map[string]string{"TEST_WRAPPED": "1"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"TEST_UPDATES_CHECK", "TEST_WRAPPED", "CI", "BUILD_NUMBER", "RUN_ID"} {
				t.Setenv(k, c.env[k])
			}
			assert.Equal(t, c.disabled, updatesDisabledByEnv("TEST_"))
		})
	}
}
