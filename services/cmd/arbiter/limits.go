package main

import (
	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	EmailPerHour = 3600
	secondsHour  = 3600
)

func readChannelLimits(catalog app.Catalog) arbiter.ChannelLimits {
	return func(channel string) int {
		if channel == "email" {
			return EmailPerHour
		}
		id, name, ok := app.ParseChannelRef(channel)
		if !ok {
			return 0
		}
		if limit := catalog.FindRateLimit(id, name); limit != nil {
			return int(limit.PerSecond * secondsHour)
		}
		return 0
	}
}
