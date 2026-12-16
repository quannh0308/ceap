package main

import (
	"testing"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func loadCatalog(t *testing.T) app.Catalog {
	t.Helper()
	c, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestReadChannelLimits(t *testing.T) {
	limits := readChannelLimits(loadCatalog(t))
	cases := []struct {
		channel string
		want    int
	}{
		{"email", EmailPerHour},
		{"webhook", 0},
		{"app:slack-ask/slack", 3600},
		{"app:slack-ask/nope", 0},
	}
	for _, c := range cases {
		if got := limits(c.channel); got != c.want {
			t.Errorf("%s: %d, want %d", c.channel, got, c.want)
		}
	}
}
