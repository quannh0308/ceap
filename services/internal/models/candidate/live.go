package candidate

import (
	"context"
	"fmt"
)

const (
	DecisionRunning  = "running"
	DecisionPromoted = "promoted"
	DecisionRetired  = "retired"
	MinLiveOutcomes  = 100
	ArmChallenger    = "challenger"
)

type LivePair struct {
	Champion, Challenger string
}

type LiveVerdict struct {
	Challenger, Decision, Reason string
}

func (b Board) FindLivePair(kind string) (LivePair, bool) {
	champ := b.ChampionOf(kind)
	if champ == nil {
		return LivePair{}, false
	}
	for i := range b.Candidates {
		c := &b.Candidates[i]
		if c.Kind == kind && c.ID != champ.ID && (c.Status == StatusOfflinePassed || c.Status == StatusLive) {
			return LivePair{Champion: champ.ID, Challenger: c.ID}, true
		}
	}
	return LivePair{}, false
}

func DecideChallenger(champion, challenger, holdout ArmResult, minOutcomes int) (decision, reason string) {
	promote, reason := DecideLive(champion, challenger, holdout, minOutcomes)
	switch {
	case promote:
		return DecisionPromoted, reason
	case min(champion.Outcomes, challenger.Outcomes, holdout.Outcomes) < minOutcomes:
		return DecisionRunning, reason
	}
	return DecisionRetired, reason
}

func ApplyLive(ctx context.Context, s Store, board Board, kind string, arms [3]ArmResult, at string) (LiveVerdict, error) {
	pair, ok := board.FindLivePair(kind)
	if !ok {
		return LiveVerdict{}, nil
	}
	c, err := board.Find(pair.Challenger)
	if err != nil {
		return LiveVerdict{}, err
	}
	decision, reason := DecideChallenger(arms[0], arms[1], arms[2], MinLiveOutcomes)
	v := LiveVerdict{Challenger: c.ID, Decision: decision, Reason: reason}
	c.Reason, c.LiveArm = reason, ArmChallenger
	switch decision {
	case DecisionRunning:
		c.Status = StatusLive
	case DecisionRetired:
		c.Status, c.LiveArm = StatusRejected, ""
	case DecisionPromoted:
		c.Status, c.LiveArm = StatusChampion, ""
		if err := retireChampion(ctx, s, board, pair, at); err != nil {
			return v, err
		}
	}
	return v, s.PutCandidate(ctx, c)
}

func keepLiveStatus(board *Board, c *Candidate) bool {
	prev, err := board.Find(c.ID)
	if err != nil || (prev.Status != StatusLive && prev.Status != StatusRejected) {
		return false
	}
	c.Status, c.Reason, c.LiveArm = prev.Status, prev.Reason, prev.LiveArm
	return true
}

func retireChampion(ctx context.Context, s Store, board Board, pair LivePair, at string) error {
	old, err := board.Find(pair.Champion)
	if err != nil {
		return err
	}
	if err := s.SetChampion(ctx, old.Program, old.Kind, pair.Challenger, at); err != nil {
		return fmt.Errorf("promote %s: %w", pair.Challenger, err)
	}
	old.Status, old.Reason, old.LiveArm = StatusRejected, "replaced by "+pair.Challenger+" after the live check", ""
	return s.PutCandidate(ctx, old)
}
