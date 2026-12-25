// Package endpoints keeps one SageMaker real-time endpoint per recipe whose live champion is a network SageMaker
// trained and whose score block serves online: created after the move that makes it live, updated blue/green when
// the quota holds a copy and rolling when it does not, rolled back by its alarms, scaled from 1 to the smaller of 4
// and the quota left, its hours reserved at the gate each day, and deleted when the recipe no longer needs it. LIVE
// is the truth: the endpoint follows it, and the event lane refuses while they differ.
package endpoints

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	// maxName is SageMaker's limit on an endpoint, config or model name.
	maxName = 63
	// MaxInstances is the most instances autoscaling may run.
	MaxInstances = 4
	// Instance is the CPU type an endpoint runs on until a GPU type is named.
	Instance = "ml.m5.large"
	// RetryAfterRollback is how long a rolled-back version waits before the next try.
	RetryAfterRollbackMinutes = 30
	// BakeSeconds is how long a blue/green update watches its alarms before it keeps the new fleet.
	BakeSeconds = 300
	// TagRecipe and TagVersion name an endpoint's recipe and the version it serves.
	TagRecipe  = "ceap:recipe"
	TagVersion = "ceap:model-version"
	// HoursPerReservation is one day of an endpoint's hours, reserved at the gate.
	HoursPerReservation = 24
)

// Name is the endpoint of one recipe: ceap-<stage>-<recipeId>, cut with a hash of the id past SageMaker's limit.
func Name(stage, recipeID string) string {
	return cut(fmt.Sprintf("ceap-%s-%s", stage, recipeID), recipeID, maxName)
}

// VersionName names a model or endpoint config of one version: the endpoint name, -v<N>, and a short hash of
// the deployment so a retried version gets a fresh config.
func VersionName(endpoint string, version int, deploy string) string {
	sum := sha256.Sum256([]byte(endpoint + "|" + strconv.Itoa(version) + "|" + deploy))
	tail := fmt.Sprintf("-v%d-%s", version, hex.EncodeToString(sum[:])[:6])
	return strings.TrimRight(endpoint[:min(len(endpoint), maxName-len(tail))], "-") + tail
}

// AlarmName is one rollback alarm of one version.
func AlarmName(endpoint string, version int, kind string) string {
	return fmt.Sprintf("%s-v%d-%s", endpoint, version, kind)
}

func cut(name, id string, limit int) string {
	if len(name) <= limit {
		return name
	}
	sum := sha256.Sum256([]byte(id))
	tail := "-" + hex.EncodeToString(sum[:])[:8]
	return strings.TrimRight(name[:limit-len(tail)], "-") + tail
}
