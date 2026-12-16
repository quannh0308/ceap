package program

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

const AppRefRule = `^app:[a-z][a-z0-9-]{2,39}/[a-z][a-z0-9-]{2,39}$`

var appRefPattern = regexp.MustCompile(AppRefRule)

type InstalledApps interface {
	CheckAppChannel(ctx context.Context, programID, appID, kind, name string) (string, error)
}

type AppRef struct {
	Path  string
	Kind  string
	AppID string
	Name  string
}

func IsAppRef(v string) bool { return strings.HasPrefix(v, "app:") }

func (a *Action) AppRef() string {
	if IsAppRef(a.Channel) {
		return a.Channel
	}
	if IsAppRef(a.Method) {
		return a.Method
	}
	return ""
}

func ListAppRefs(s Spec) []AppRef {
	var refs []AppRef
	for i := range s.Actions {
		a := &s.Actions[i]
		ref := a.AppRef()
		if !appRefPattern.MatchString(ref) {
			continue
		}
		field := "channel"
		if ref == a.Method {
			field = "method"
		}
		id, name, _ := strings.Cut(strings.TrimPrefix(ref, "app:"), "/")
		refs = append(refs, AppRef{Path: fmt.Sprintf("actions[%d].%s", i, field), Kind: a.Kind, AppID: id, Name: name})
	}
	return refs
}

func ValidateAppRefs(ctx context.Context, s Spec, apps InstalledApps) ([]Problem, error) {
	var problems []Problem
	for _, ref := range ListAppRefs(s) {
		if apps == nil {
			problems = append(problems, Problem{Path: ref.Path, Message: "app " + ref.AppID + " is not installed in this stage"})
			continue
		}
		msg, err := apps.CheckAppChannel(ctx, s.Program, ref.AppID, ref.Kind, ref.Name)
		if err != nil {
			return nil, fmt.Errorf("check app %s: %w", ref.AppID, err)
		}
		if msg != "" {
			problems = append(problems, Problem{Path: ref.Path, Message: msg})
		}
	}
	return problems, nil
}

func checkAppRef(r *report, path string, a *Action) bool {
	ref := a.AppRef()
	if ref == "" {
		return false
	}
	field := ".channel"
	if ref == a.Method {
		field = ".method"
	}
	if !appRefPattern.MatchString(ref) {
		r.addProblem(path+field, "must match %s", AppRefRule)
	}
	return true
}
