package arbiter

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	HourLayout         = "15"
	channelSharePrefix = "#channel:"
)

// ChannelLimits gives a shared channel's sends per hour; zero means the channel has no shared limit.
type ChannelLimits func(channel string) int

func ChannelShareKey(programID, channel string, at time.Time, hourly int, share float64) BudgetKey {
	limit := max(1, int(math.Floor(share*float64(hourly))))
	pk := fmt.Sprintf("BUDGET#%s%s%s:%s", programID, channelSharePrefix, channel, at.UTC().Format(HourLayout))
	return BudgetKey{PK: pk, Cap: limit}
}

func IsChannelShare(pk string) bool { return strings.Contains(pk, channelSharePrefix) }

func ShareKeys(limits ChannelLimits, programID, channel string, at time.Time, share float64) []BudgetKey {
	hourly := limits(channel)
	if hourly <= 0 {
		return nil
	}
	return []BudgetKey{ChannelShareKey(programID, channel, at, hourly, share)}
}
