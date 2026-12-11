package program

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeInstalled struct {
	provided map[string]bool
	err      error
}

func (f fakeInstalled) CheckAppChannel(_ context.Context, _, appID, kind, name string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if !f.provided[appID+"/"+kind+"/"+name] {
		return "app " + appID + " does not provide " + name + " for " + kind, nil
	}
	return "", nil
}

var slackInstalled = fakeInstalled{provided: map[string]bool{"slack-ask/ask/slack": true}}

func appSpec(channel string) string {
	return strings.Replace(catalogFillYAML, "channel: webhook", "channel: "+channel, 1)
}

func TestValidateRulesAcceptsAnAppChannel(t *testing.T) {
	b, problems := ParseBundle([]byte(appSpec("app:slack-ask/slack")), []byte(validGapsSQL))
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if problems, _ := ValidateRules(b); len(problems) > 0 {
		t.Fatalf("problems %v", problems)
	}
	b, _ = ParseBundle([]byte(appSpec("app:Slack")), []byte(validGapsSQL))
	problems, _ = ValidateRules(b)
	if len(problems) != 1 || problems[0].Path != "actions[1].channel" {
		t.Fatalf("problems %v", problems)
	}
}

func TestListAppRefsReadsChannelsAndMethods(t *testing.T) {
	s := Spec{Actions: []Action{{Kind: "ask", Channel: "app:slack-ask/slack"}, {Kind: "enrich", Method: "app:geo-coder/lookup"}, {Kind: "ask", Channel: "email"}}}
	refs := ListAppRefs(s)
	if len(refs) != 2 || refs[0].Path != "actions[0].channel" || refs[1] != (AppRef{Path: "actions[1].method", Kind: "enrich", AppID: "geo-coder", Name: "lookup"}) {
		t.Fatalf("refs %+v", refs)
	}
}

func TestCreateProgramChecksAppChannelsAgainstInstalledApps(t *testing.T) {
	cases := []struct {
		name    string
		channel string
		apps    InstalledApps
		ok      bool
	}{
		{"installed", "app:slack-ask/slack", slackInstalled, true},
		{"other name", "app:slack-ask/dm", slackInstalled, false},
		{"nothing installed", "app:slack-ask/slack", nil, false},
	}
	for _, c := range cases {
		sub := Submission{SpecYAML: appSpec(c.channel), GapsSQL: validGapsSQL, Actor: "u", Now: submitted, Apps: c.apps}
		_, err := CreateProgram(context.Background(), &memStore{}, retailReader(), sub)
		var pe *ProblemsError
		if c.ok != (err == nil) || !c.ok && (!errors.As(err, &pe) || pe.Problems[0].Path != "actions[1].channel") {
			t.Errorf("%s: err %v", c.name, err)
		}
	}
}

func TestCreateProgramFailsWhenTheAppReaderFails(t *testing.T) {
	boom := errors.New("table down")
	sub := Submission{SpecYAML: appSpec("app:slack-ask/slack"), GapsSQL: validGapsSQL, Actor: "u", Now: submitted, Apps: fakeInstalled{err: boom}}
	if _, err := CreateProgram(context.Background(), &memStore{}, retailReader(), sub); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}
