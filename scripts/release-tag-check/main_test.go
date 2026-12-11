package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheck(t *testing.T) {
	cases := []struct {
		tag     string
		latest  string
		wantErr string
	}{
		{tag: "v1", latest: "v5.19.1", wantErr: "invalid tag"},
		{tag: "v1.0", latest: "v5.19.1", wantErr: "invalid tag"},
		{tag: "5.20.0", latest: "v5.19.1", wantErr: "invalid tag"},
		{tag: "v5.20", latest: "v5.19.1", wantErr: "invalid tag"},
		{tag: "v05.20.0", latest: "v5.19.1", wantErr: "invalid tag"},
		{tag: "v1.0.0", latest: "v5.19.1", wantErr: "older than the latest release"},
		{tag: "v5.19.0", latest: "v5.19.1", wantErr: "older than the latest release"},
		{tag: "v5.19.1-rc.1", latest: "v5.19.1", wantErr: "older than the latest release"},
		{tag: "v1.0.0-rc.1", latest: "v5.19.1", wantErr: "older than the latest release"},
		{tag: "v5.19.1", latest: "v5.19.1"},
		{tag: "v5.19.2", latest: "v5.19.1"},
		{tag: "v5.20.0", latest: "v5.19.1"},
		{tag: "v6.0.0", latest: "v5.19.1"},
		{tag: "v5.20.0-rc.1", latest: "v5.19.1"},
		{tag: "v5.20.0", latest: "v1", wantErr: "invalid latest release tag"},
	}
	for _, c := range cases {
		t.Run(c.tag+"/"+c.latest, func(t *testing.T) {
			err := check(c.tag, c.latest)
			if c.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, c.wantErr)
			}
		})
	}
}
