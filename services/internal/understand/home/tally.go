package home

import (
	"fmt"
	"strings"
)

// Business action states, read from the record that keeps each one: a person's Accept, a started test, or none.
const (
	StateAccepted       = "accepted"
	StateTesting        = "reading"
	StateWaitingForData = "waiting_for_data"
	StateExample        = "example"
)

// Tally counts a family's actions by where they stand. Every page that says how many actions run or wait reads it,
// so the pages cannot disagree.
type Tally struct {
	Accepted, Testing, Waiting, Person, Running, Blocked int
	// Example is how many plans are worked examples, and Stopped why: the data gets no new rows.
	Example    int
	Stopped    string
	BlockedWhy string
}

// TallyActions counts the data actions by their own state.
func TallyActions(all []Action) Tally {
	var t Tally
	for i := range all {
		t.Add(all[i].State)
		if all[i].State == StateBlocked && t.BlockedWhy == "" {
			t.BlockedWhy = strings.TrimSuffix(all[i].Blocked, ".")
		}
	}
	return t
}

// Add counts one action in its state.
func (t *Tally) Add(state string) {
	switch state {
	case StateAccepted:
		t.Accepted++
	case StateTesting:
		t.Testing++
	case StateWaitingForData:
		t.Waiting++
	case StateRunning:
		t.Running++
	case StateBlocked:
		t.Blocked++
	case StateExample:
		t.Example++
		t.Person++
	case StateDone:
	default:
		t.Person++
	}
}

// Total is every action counted.
func (t Tally) Total() int {
	return t.Accepted + t.Testing + t.Waiting + t.Person + t.Running + t.Blocked
}

// Started is every action a person accepted or started, or that runs.
func (t Tally) Started() int { return t.Accepted + t.Testing + t.Waiting + t.Running }

// Text says the tally in one sentence, such as "5 actions: 1 accepted, 4 wait for a person."
func (t Tally) Text() string {
	if t.Total() == 0 {
		return "No action yet."
	}
	text := CountOf(int64(t.Total()), "action") + ": " + t.Counts() + "."
	if t.Example > 0 && t.Stopped != "" {
		text += " " + t.Stopped
	}
	return text
}

// Counts says each state with its count, such as "1 accepted, 4 wait for a person".
func (t Tally) Counts() string {
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, pickWord(n, one, many)))
		}
	}
	add(t.Accepted, "accepted", "accepted")
	add(t.Running, "running", "running")
	add(t.Testing, "test reads new data", "tests read new data")
	add(t.Waiting, "test waits for new data", "tests wait for new data")
	add(t.Blocked, "blocked", "blocked")
	if t.Blocked > 0 && t.BlockedWhy != "" {
		parts[len(parts)-1] += " (" + t.BlockedWhy + ")"
	}
	add(t.Person, "waits for a person", "wait for a person")
	return strings.Join(parts, ", ")
}

func pickWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
