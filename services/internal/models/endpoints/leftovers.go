package endpoints

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/smapi"
)

type taggedPage struct {
	Configs []struct {
		Name string `json:"EndpointConfigName"`
		Arn  string `json:"EndpointConfigArn"`
	} `json:"EndpointConfigs"`
	Models []struct {
		Name string `json:"ModelName"`
		Arn  string `json:"ModelArn"`
	} `json:"Models"`
	Alarms []struct {
		Name string `json:"AlarmName"`
		Arn  string `json:"AlarmArn"`
	} `json:"MetricAlarms"`
	NextToken string `json:"NextToken"`
}

type resource struct{ name, arn string }

// Tagged is one config, model or alarm whose ceap:recipe tag names a recipe.
type Tagged struct {
	Kind string // KindConfig, KindModel or KindAlarm
	Name string
}

// Kinds of tagged resources.
const (
	KindConfig = "config"
	KindModel  = "model"
	KindAlarm  = "alarm"
)

// Leftovers lists, by recipe, every config, model and alarm in this stage whose ceap:recipe tag names it, whatever its
// name. A recipe that no longer needs an endpoint is in no other list, so this is how its leftovers are found. A tag
// that cannot be read is skipped and its error returned with what was found, so one bad read stops nothing else.
func (s *Syncer) Leftovers(ctx context.Context) (map[string][]Tagged, error) {
	prefix := "ceap-" + s.Stage + "-"
	out := map[string][]Tagged{}
	var errs []error
	for _, l := range []struct {
		api              API
		kind, op, tagsOp string
		in               map[string]any
	}{
		{s.SM, KindConfig, "ListEndpointConfigs", "ListTags", map[string]any{"NameContains": prefix, "MaxResults": 100}},
		{s.SM, KindModel, "ListModels", "ListTags", map[string]any{"NameContains": prefix, "MaxResults": 100}},
		{s.Alarms, KindAlarm, "DescribeAlarms", "ListTagsForResource", map[string]any{"AlarmNamePrefix": prefix, "MaxRecords": 100}},
	} {
		found, err := s.listNamed(ctx, l.api, l.op, l.in)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, n := range found {
			if !strings.HasPrefix(n.name, prefix) {
				continue
			}
			id, err := recipeTagOf(ctx, l.api, l.tagsOp, n.arn)
			if err != nil {
				errs = append(errs, fmt.Errorf("read the tags of %s: %w", n.name, err))
				continue
			}
			if id != "" {
				out[id] = append(out[id], Tagged{Kind: l.kind, Name: n.name})
			}
		}
	}
	return out, errors.Join(errs...)
}

// deleteTagged deletes each tagged resource by its name, whatever another delete does; one already gone is fine.
func (s *Syncer) deleteTagged(ctx context.Context, tagged []Tagged) error {
	var alarms []string
	var errs []error
	for _, t := range tagged {
		var err error
		switch t.Kind {
		case KindConfig:
			err = s.SM.Call(ctx, "DeleteEndpointConfig", map[string]string{"EndpointConfigName": t.Name}, nil)
		case KindModel:
			err = s.SM.Call(ctx, "DeleteModel", map[string]string{"ModelName": t.Name}, nil)
		case KindAlarm:
			alarms = append(alarms, t.Name)
		}
		if err != nil && !smapi.NotFound(err) {
			errs = append(errs, fmt.Errorf("delete %s %s: %w", t.Kind, t.Name, err))
		}
	}
	if len(alarms) > 0 {
		errs = append(errs, s.Alarms.Call(ctx, "DeleteAlarms", map[string]any{"AlarmNames": alarms}, nil))
	}
	return errors.Join(errs...)
}

// listNamed reads every page of one list of configs, models or alarms.
func (s *Syncer) listNamed(ctx context.Context, api API, op string, in map[string]any) ([]resource, error) {
	var out []resource
	for {
		var page taggedPage
		if err := api.Call(ctx, op, in, &page); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		for _, c := range page.Configs {
			out = append(out, resource{c.Name, c.Arn})
		}
		for _, m := range page.Models {
			out = append(out, resource{m.Name, m.Arn})
		}
		for _, a := range page.Alarms {
			out = append(out, resource{a.Name, a.Arn})
		}
		if page.NextToken == "" {
			return out, nil
		}
		in["NextToken"] = page.NextToken
	}
}

// recipeTagOf is the recipe a resource's tag names, or "" when CEAP did not make it for a recipe.
func recipeTagOf(ctx context.Context, api API, op, arn string) (string, error) {
	in := map[string]any{"ResourceArn": arn}
	if op == "ListTagsForResource" {
		in = map[string]any{"ResourceARN": arn}
	}
	for {
		var tags struct {
			Tags      []struct{ Key, Value string } `json:"Tags"`
			NextToken string                        `json:"NextToken"`
		}
		if err := api.Call(ctx, op, in, &tags); err != nil {
			return "", err
		}
		for _, t := range tags.Tags {
			if t.Key == TagRecipe {
				return t.Value, nil
			}
		}
		if tags.NextToken == "" {
			return "", nil
		}
		in["NextToken"] = tags.NextToken
	}
}

// SweepScaling deregisters each scaling target of a CEAP endpoint in this stage that no longer exists, and says how
// many it removed.
func (s *Syncer) SweepScaling(ctx context.Context) (int, error) {
	prefix := "endpoint/ceap-" + s.Stage + "-"
	in := map[string]any{"ServiceNamespace": "sagemaker"}
	removed := 0
	for {
		var page struct {
			Targets []struct {
				ResourceID string `json:"ResourceId"`
				Dimension  string `json:"ScalableDimension"`
			} `json:"ScalableTargets"`
			NextToken string `json:"NextToken"`
		}
		if err := s.Scaling.Call(ctx, "DescribeScalableTargets", in, &page); err != nil {
			return removed, fmt.Errorf("list scaling targets: %w", err)
		}
		for _, t := range page.Targets {
			gone, err := s.dropTarget(ctx, prefix, t.ResourceID, t.Dimension)
			if err != nil {
				return removed, err
			}
			if gone {
				removed++
			}
		}
		if page.NextToken == "" {
			return removed, nil
		}
		in["NextToken"] = page.NextToken
	}
}

// dropTarget deregisters one scaling target of a stage endpoint when that endpoint no longer exists, and says whether it did.
func (s *Syncer) dropTarget(ctx context.Context, prefix, id, dimension string) (bool, error) {
	name, _, ok := strings.Cut(strings.TrimPrefix(id, "endpoint/"), "/variant/")
	if !ok || !strings.HasPrefix(id, prefix) {
		return false, nil
	}
	if _, exists, err := s.describe(ctx, name); err != nil || exists {
		return false, err
	}
	err := s.Scaling.Call(ctx, "DeregisterScalableTarget", map[string]any{"ServiceNamespace": "sagemaker", "ResourceId": id, "ScalableDimension": dimension}, nil)
	if err != nil && !smapi.NotFound(err) {
		return false, fmt.Errorf("deregister %s: %w", id, err)
	}
	return true, nil
}
