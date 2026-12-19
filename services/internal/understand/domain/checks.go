package domain

import (
	"context"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	DefaultWait  = 60 * time.Second
	pollEvery    = 2 * time.Second
	ReasonNoCube = "the family has no cube of its main table"
)

// Answer is one stored 46b answer a check may read.
type Answer struct {
	ID       string             `json:"id"`
	Strength string             `json:"strength"`
	Numbers  map[string]float64 `json:"numbers"`
}

// CheckInput is what the practice checks of one family state read: the domain pick, the owner's role, the free ask
// scope with the cube of the main dataset, and the stored answers.
type CheckInput struct {
	Pick    Pick
	Role    cube.Role
	Scope   *askceap.Scope
	Main    string
	Answers []Answer
}

// Checker runs the practice checks as the analyst principal: a 47 plan on the cube under the writeup budget, or a
// stored answer read by its rule.
type Checker struct {
	Runner askceap.Runner
	Budget Budget
	Sleep  func(context.Context, time.Duration) error
	Wait   time.Duration
}

// CheckPractices checks every practice of the picked domain; a family read as other or not recognised gets none.
func (c *Checker) CheckPractices(ctx context.Context, in *CheckInput) ([]PracticeState, error) {
	d, ok := playbook.Find(in.Pick.Domain)
	if !ok {
		return nil, nil
	}
	out := make([]PracticeState, 0, len(d.Practices))
	for i := range d.Practices {
		p := &d.Practices[i]
		s := PracticeState{Domain: d.ID, Practice: p.ID, Checks: []CheckResult{}}
		for _, chk := range p.Checks {
			r, err := c.runCheck(ctx, in, chk)
			if err != nil {
				return nil, err
			}
			s.Checks = append(s.Checks, r)
		}
		s.Data = DataState(s.Checks)
		s.Setter, s.SetterName, s.SetterReason = WhoSets(&d, p, in.Pick.Place, in.Role)
		out = append(out, s)
	}
	return out, nil
}

func (c *Checker) runCheck(ctx context.Context, in *CheckInput, chk playbook.Check) (CheckResult, error) {
	rule, ok := Rules[chk.Rule]
	if !ok {
		return CheckResult{}, fmt.Errorf("check %s names rule %q, which code does not have", chk.ID, chk.Rule)
	}
	if chk.Plan != nil {
		return c.planCheck(ctx, in, chk, rule)
	}
	return answerCheck(in.Answers, chk, rule), nil
}

func answerCheck(answers []Answer, chk playbook.Check, rule Rule) CheckResult {
	out := CheckResult{ID: chk.ID, Result: ResultFailed, Reason: "no stored answer " + chk.Question}
	for _, a := range answers {
		if !chk.Matches(a.ID) {
			continue
		}
		res, n := rule.Read(Evidence{Strength: a.Strength, Numbers: a.Numbers})
		if a.Strength == cube.StrengthEstimated && !rule.ReadsChange {
			res = ResultSaysNothing
		}
		next := CheckResult{ID: chk.ID, Result: res, Numbers: n, Strength: a.Strength}
		if out.Result == ResultFailed || stronger(next.Result, out.Result) {
			out = next
		}
	}
	return out
}

func stronger(a, b string) bool { return rank(a) < rank(b) }

func rank(r string) int {
	switch r {
	case ResultInForce:
		return 0
	case ResultAgainst:
		return 1
	case ResultAgrees:
		return 2
	case ResultSaysNothing:
		return 3
	}
	return 4
}

func (c *Checker) planCheck(ctx context.Context, in *CheckInput, chk playbook.Check, rule Rule) (CheckResult, error) {
	failed := func(why string) (CheckResult, error) {
		return CheckResult{ID: chk.ID, Result: ResultFailed, Reason: why}, nil
	}
	table, ok := cubeTable(in.Scope, in.Main)
	if !ok || !rule.Plan || c.Runner == nil {
		return failed(ReasonNoCube)
	}
	plan := *chk.Plan
	plan.Table = table
	checked, err := askceap.Check(in.Scope, plan)
	if err != nil {
		return failed(err.Error())
	}
	rows, err := c.run(ctx, in.Scope.Unit, askceap.Render(&checked).SQL)
	if err != nil {
		return failed(err.Error())
	}
	res, n := rule.Read(Evidence{Groups: askceap.ReadRows(&checked, rows), Strength: cube.StrengthObserved})
	return CheckResult{ID: chk.ID, Result: res, Numbers: n, Strength: cube.StrengthObserved}, nil
}

func cubeTable(s *askceap.Scope, dataset string) (string, bool) {
	if s == nil {
		return "", false
	}
	for i := range s.Tables {
		if s.Tables[i].Cube && s.Tables[i].Dataset == dataset {
			return s.Tables[i].Name, true
		}
	}
	return "", false
}

// run reserves a cube query under the writeup kind, waits for its rows and settles at the 10 MB minimum.
func (c *Checker) run(ctx context.Context, unit, sql string) ([][]string, error) {
	res := ""
	if c.Budget != nil {
		var err error
		if res, err = c.Budget.Reserve(ctx, unit, org.KindWriteup, askceap.CubeReserveUSD); err != nil {
			return nil, fmt.Errorf("reserve the practice check: %w", err)
		}
	}
	id, err := c.Runner.Start(ctx, askceap.Job{SQL: sql, Unit: unit})
	if err != nil {
		return nil, fmt.Errorf("start the practice check: %w", err)
	}
	rows, scanned, err := c.poll(ctx, id)
	if c.Budget != nil {
		if serr := c.Budget.Settle(ctx, res, prices.AthenaUSD(scanned)); serr != nil && err == nil {
			err = serr
		}
	}
	return rows, err
}

func (c *Checker) poll(ctx context.Context, id string) (rows [][]string, scanned int64, err error) {
	wait := c.Wait
	if wait == 0 {
		wait = DefaultWait
	}
	sleep := c.Sleep
	if sleep == nil {
		sleep = sleepFor
	}
	for spent := time.Duration(0); ; spent += pollEvery {
		var done bool
		rows, scanned, done, err = c.Runner.Poll(ctx, id)
		if err != nil || done {
			return rows, scanned, err
		}
		if spent >= wait {
			return nil, scanned, fmt.Errorf("the practice check %s ran past %s", id, wait)
		}
		if err := sleep(ctx, pollEvery); err != nil {
			return nil, scanned, err
		}
	}
}

func sleepFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
