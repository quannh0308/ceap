package chooser

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
)

type Arm string

const (
	ArmTreated   Arm = "treated"
	ArmHoldout   Arm = "holdout"
	holdoutScale     = 10_000
)

func AssignArm(programID, subject string, share float64) Arm {
	sum := sha256.Sum256([]byte("holdout|" + programID + "|" + subject))
	bucket := binary.BigEndian.Uint64(sum[:8]) % holdoutScale
	if bucket < uint64(math.Round(share*holdoutScale)) {
		return ArmHoldout
	}
	return ArmTreated
}

func SplitArms(programID string, share float64, gaps []Gap) (treated, holdout []Gap) {
	for _, g := range gaps {
		if AssignArm(programID, g.Subject, share) == ArmHoldout {
			holdout = append(holdout, g)
			continue
		}
		treated = append(treated, g)
	}
	return treated, holdout
}

const ArmChallenger Arm = "challenger"

func AssignLiveArm(programID, subject string, holdout, challenger float64) Arm {
	if AssignArm(programID, subject, holdout) == ArmHoldout {
		return ArmHoldout
	}
	sum := sha256.Sum256([]byte("challenger|" + programID + "|" + subject))
	bucket := binary.BigEndian.Uint64(sum[:8]) % holdoutScale
	if bucket < uint64(math.Round(challenger*holdoutScale)) {
		return ArmChallenger
	}
	return ArmTreated
}

func SplitChallenger(programID string, holdout, challenger float64, treated []Gap) (champion, trial []Gap) {
	for _, g := range treated {
		if AssignLiveArm(programID, g.Subject, holdout, challenger) == ArmChallenger {
			trial = append(trial, g)
			continue
		}
		champion = append(champion, g)
	}
	return champion, trial
}

func MarkArm(props []Proposal, arm Arm) []Proposal {
	for i := range props {
		props[i].Arm = arm
	}
	return props
}
