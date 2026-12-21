package main

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const DryRunDays = 14

// Action is the part of a stored action the dry run reads.
type Action struct {
	ProgramID  string `dynamodbav:"programId"`
	Kind       string `dynamodbav:"kind"`
	Status     string `dynamodbav:"status"`
	Source     string `dynamodbav:"source"`
	Arm        string `dynamodbav:"arm"`
	Channel    string `dynamodbav:"channel"`
	PersonKey  string `dynamodbav:"personKey"`
	Subject    string `dynamodbav:"subject"`
	ExecutedAt string `dynamodbav:"executedAt"`
	at         time.Time
}

// DryRun is how many of the last 14 days of actions the shared person key would have deferred.
type DryRun struct {
	From      string         `json:"from"`
	To        string         `json:"to"`
	Read      int            `json:"actionsRead"`
	Scoped    int            `json:"routeAndHandoffOnPersons"`
	Deferred  int            `json:"wouldDefer"`
	ByProgram map[string]int `json:"wouldDeferByProgram"`
	Programs  []string       `json:"programs"`
	Unscoped  DryRunOthers   `json:"programsNotOnStage"`
}

// DryRunOthers counts the route and hand-off actions of programs the stage no longer holds, which no migration can move.
type DryRunOthers struct {
	Programs []string `json:"programs"`
	Scoped   int      `json:"routeAndHandoffOnPersons"`
	Deferred int      `json:"wouldDefer"`
}

func spent(a *Action) bool {
	return a.Arm != string(chooser.ArmHoldout) && a.Status != "deferred" && a.Status != ""
}

func isRouteOrHandoff(a *Action) bool {
	return a.Kind == arbiter.KindRoute || a.Kind == arbiter.KindHandOff
}

func holdsPersonKey(a *Action) bool {
	return arbiter.IsPersonChannel(a.Channel) || (isRouteOrHandoff(a) && a.Source == "recipe")
}

// CountDeferrals replays each day in order: actions that already hold the shared person key (person channels and recipe
// route or hand-off) take it first, then each scoped action takes it or would have been deferred at the cap. A scoped
// action with no person key is keyed by its subject, as the recipe send keys a person unit.
func CountDeferrals(actions []Action, scoped func(*Action) bool) (scopedN, deferred int, byProgram map[string]int) {
	byProgram = map[string]int{}
	days := spentByDay(actions, scoped)
	for _, day := range slices.Sorted(slices.Values(mapKeys(days))) {
		n, d := replayDay(days[day], scoped, byProgram)
		scopedN, deferred = scopedN+n, deferred+d
	}
	return scopedN, deferred, byProgram
}

func spentByDay(actions []Action, scoped func(*Action) bool) map[string][]Action {
	days := map[string][]Action{}
	for i := range actions {
		a := actions[i]
		if scoped(&a) && a.PersonKey == "" {
			a.PersonKey = a.Subject
		}
		if spent(&a) && a.PersonKey != "" {
			day := arbiter.UTCDay(a.at)
			days[day] = append(days[day], a)
		}
	}
	return days
}

func replayDay(list []Action, scoped func(*Action) bool, byProgram map[string]int) (scopedN, deferred int) {
	slices.SortStableFunc(list, func(a, b Action) int { return a.at.Compare(b.at) })
	used := map[string]int{}
	for i := range list {
		if holdsPersonKey(&list[i]) {
			used[list[i].PersonKey]++
		}
	}
	for i := range list {
		a := &list[i]
		if !scoped(a) {
			continue
		}
		scopedN++
		if used[a.PersonKey] >= arbiter.DefaultPersonCap {
			deferred++
			byProgram[a.ProgramID]++
			continue
		}
		used[a.PersonKey]++
	}
	return scopedN, deferred
}

// RunDryRun counts, over the last 14 days, the route and hand-off actions on person units of the migrated programs
// that the shared person key would have deferred, and the same for programs no longer on the stage.
func RunDryRun(actions []Action, migrated []Entry, now time.Time) DryRun {
	from := now.Add(-DryRunDays * 24 * time.Hour)
	persons := map[string]bool{}
	for i := range migrated {
		if e := &migrated[i]; e.Shape == ShapeProgram && e.Recipe.IsPersonUnit() {
			persons[e.Program] = true
		}
	}
	var window []Action
	others := map[string]bool{}
	for i := range actions {
		a := &actions[i]
		if a.at.Before(from) || a.at.After(now) {
			continue
		}
		window = append(window, *a)
		if isRouteOrHandoff(a) && a.Source != "recipe" && !persons[a.ProgramID] {
			others[a.ProgramID] = true
		}
	}
	out := DryRun{From: from.Format(time.RFC3339), To: now.Format(time.RFC3339), Read: len(window), Programs: slices.Sorted(slices.Values(mapKeys(persons)))}
	out.Scoped, out.Deferred, out.ByProgram = CountDeferrals(window, func(a *Action) bool { return isRouteOrHandoff(a) && persons[a.ProgramID] })
	out.Unscoped.Programs = slices.Sorted(slices.Values(mapKeys(others)))
	out.Unscoped.Scoped, out.Unscoped.Deferred, _ = CountDeferrals(window, func(a *Action) bool { return isRouteOrHandoff(a) && others[a.ProgramID] })
	return out
}

// ReadActions reads every stored action and its time.
func (r *Reader) ReadActions(ctx context.Context) ([]Action, error) {
	items, err := r.scan(ctx, "begins_with(sk, :s) AND begins_with(pk, :p)", prefixValues("RUN#", "ACTION#"))
	if err != nil {
		return nil, err
	}
	out := make([]Action, 0, len(items))
	for _, it := range items {
		var a Action
		if err := attributevalue.UnmarshalMap(it, &a); err != nil {
			return nil, err
		}
		a.at, _ = time.Parse(time.RFC3339, a.ExecutedAt)
		out = append(out, a)
	}
	return out, nil
}

// ArmCheck compares the arm each migrated program recipe assigns with the arm of each stored action of its program; a
// program writes actions for its treated subjects only, so an action with no arm is treated.
type ArmCheck struct {
	Program string `json:"program"`
	Actions int    `json:"actions"`
	Same    int    `json:"same"`
}

func CheckArms(actions []Action, migrated []Entry) []ArmCheck {
	var out []ArmCheck
	for i := range migrated {
		e := &migrated[i]
		if e.Shape != ShapeProgram {
			continue
		}
		c := ArmCheck{Program: e.Program}
		for j := range actions {
			a := &actions[j]
			if a.ProgramID != e.Program {
				continue
			}
			c.Actions++
			if string(mr.AssignProgramArm(e.Recipe, a.Subject)) == cmp.Or(a.Arm, string(chooser.ArmTreated)) {
				c.Same++
			}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b ArmCheck) int { return cmp.Compare(a.Program, b.Program) })
	return out
}
