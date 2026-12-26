// Command endpoints keeps each recipe's SageMaker endpoint in line with its LIVE pointer: after a move for one
// recipe, and every 15 minutes for every recipe with a live model, an endpoint or a CEAP-made config, model or alarm
// left behind, which also reserves each day's endpoint hours at the gate and deletes what no live model needs.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"

	"github.com/quannh0308/ceap/services/internal/models/endpoints"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/smapi"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

// Request is one sync: a recipe after its move, or the check of every recipe.
type Request struct {
	RecipeID string `json:"recipeId,omitempty"`
	Move     string `json:"move,omitempty"`
	Check    string `json:"check,omitempty"`
}

type syncer interface {
	Sync(ctx context.Context, recipeID string) (endpoints.Report, error)
	Clear(ctx context.Context, recipeID string, tagged []endpoints.Tagged) (endpoints.Report, error)
	Leftovers(ctx context.Context) (map[string][]endpoints.Tagged, error)
	SweepScaling(ctx context.Context) (int, error)
}

type lister interface {
	LiveRecipes(ctx context.Context) ([]string, error)
	RepairReadCopies(ctx context.Context) ([]string, error)
}

// endpointRecipes lists the recipes that have a CEAP endpoint, by the endpoint's recipe tag.
type endpointRecipes func(ctx context.Context) ([]string, error)

func handle(ctx context.Context, s syncer, live lister, tagged endpointRecipes, req Request) ([]endpoints.Report, error) {
	switch {
	case req.RecipeID != "":
		rep, err := s.Sync(ctx, req.RecipeID)
		slog.InfoContext(ctx, "endpoint synced after a move", "recipe", req.RecipeID, "move", req.Move, "action", rep.Action, "words", rep.Words)
		return []endpoints.Report{rep}, err
	case req.Check != "":
		return check(ctx, s, live, tagged)
	}
	return nil, errors.New("the endpoints function needs a recipe id or a check")
}

// check syncs every recipe with a live model or an endpoint, clears every other recipe that left tagged configs,
// models or alarms, deregisters scaling targets of endpoints that are gone, and repairs champion read copies. Each
// step runs whatever another one does: a failure is logged, joined, and the rest still run.
func check(ctx context.Context, s syncer, live lister, tagged endpointRecipes) ([]endpoints.Report, error) {
	var errs []error
	failed := func(step string, err error) bool {
		if err == nil {
			return false
		}
		slog.ErrorContext(ctx, "a step of the endpoints check failed; the rest still run", "step", step, "error", err.Error())
		errs = append(errs, err)
		return true
	}
	ids, err := live.LiveRecipes(ctx)
	failed("list live recipes", err)
	more, err := tagged(ctx)
	failed("list tagged endpoints", err)
	ids = append(ids, more...)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	left, err := s.Leftovers(ctx)
	failed("list tagged leftovers", err)
	reps, syncErrs := syncAll(ctx, ids, s.Sync)
	errs = append(errs, syncErrs...)
	for _, id := range sortedRecipes(left) {
		if slices.Contains(ids, id) {
			continue
		}
		cleared, clearErrs := syncAll(ctx, []string{id}, func(ctx context.Context, id string) (endpoints.Report, error) { return s.Clear(ctx, id, left[id]) })
		reps, errs = append(reps, cleared...), append(errs, clearErrs...)
	}
	if n, err := s.SweepScaling(ctx); !failed("sweep scaling targets", err) && n > 0 {
		slog.InfoContext(ctx, "deregistered scaling targets of deleted endpoints", "targets", n)
	}
	repaired, err := live.RepairReadCopies(ctx)
	failed("repair champion read copies", err)
	for _, words := range repaired {
		slog.WarnContext(ctx, "repaired a champion read copy", "words", words)
	}
	return reps, errors.Join(errs...)
}

func sortedRecipes(m map[string][]endpoints.Tagged) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// syncAll runs one sync per recipe and keeps the reports of the syncs that did something.
func syncAll(ctx context.Context, ids []string, sync func(context.Context, string) (endpoints.Report, error)) ([]endpoints.Report, []error) {
	var reps []endpoints.Report
	var errs []error
	for _, id := range ids {
		rep, err := sync(ctx, id)
		if err != nil {
			errs = append(errs, err)
			slog.ErrorContext(ctx, "an endpoint sync failed; the next check tries again", "recipe", id, "error", err.Error())
			continue
		}
		if rep.Action != endpoints.ActionNone {
			reps = append(reps, rep)
		}
	}
	return reps, errs
}

func taggedRecipes(sm *smapi.Client, stage string) endpointRecipes {
	return func(ctx context.Context) ([]string, error) {
		var ids []string
		token := ""
		for {
			page, err := listEndpoints(ctx, sm, stage, token)
			if err != nil {
				return nil, err
			}
			found, err := pageRecipes(ctx, sm, stage, page)
			if err != nil {
				return nil, err
			}
			ids = append(ids, found...)
			if page.NextToken == "" {
				return ids, nil
			}
			token = page.NextToken
		}
	}
}

// pageRecipes are the recipes the stage's endpoints on one page are tagged with.
func pageRecipes(ctx context.Context, sm *smapi.Client, stage string, page endpointPage) ([]string, error) {
	var ids []string
	for _, e := range page.Endpoints {
		if !strings.HasPrefix(e.EndpointName, "ceap-"+stage+"-") {
			continue
		}
		id, err := recipeTag(ctx, sm, e.EndpointArn)
		if err != nil {
			return nil, err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

type endpointPage struct {
	Endpoints []struct {
		EndpointName string `json:"EndpointName"`
		EndpointArn  string `json:"EndpointArn"`
	} `json:"Endpoints"`
	NextToken string `json:"NextToken"`
}

func listEndpoints(ctx context.Context, sm *smapi.Client, stage, token string) (endpointPage, error) {
	var page endpointPage
	in := map[string]any{"NameContains": "ceap-" + stage + "-", "MaxResults": 100}
	if token != "" {
		in["NextToken"] = token
	}
	err := sm.Call(ctx, "ListEndpoints", in, &page)
	return page, err
}

// recipeTag is the recipe an endpoint's tag names, or "" for an endpoint CEAP did not make for a recipe.
func recipeTag(ctx context.Context, sm *smapi.Client, arn string) (string, error) {
	in := map[string]any{"ResourceArn": arn}
	for {
		var tags struct {
			Tags      []struct{ Key, Value string } `json:"Tags"`
			NextToken string                        `json:"NextToken"`
		}
		if err := sm.Call(ctx, "ListTags", in, &tags); err != nil {
			return "", err
		}
		for _, t := range tags.Tags {
			if t.Key == endpoints.TagRecipe {
				return t.Value, nil
			}
		}
		if tags.NextToken == "" {
			return "", nil
		}
		in["NextToken"] = tags.NextToken
	}
}

func cpuImage() string {
	images := map[string]any{}
	_ = json.Unmarshal([]byte(os.Getenv("CEAP_SM_IMAGES")), &images)
	uri, _ := images["huggingface-inference-cpu"].(string)
	return uri
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		slog.Error("load AWS config", "error", err)
		os.Exit(1)
	}
	stage, table := os.Getenv("CEAP_STAGE"), os.Getenv("CEAP_TABLE_NAME")
	db := dynamodb.NewFromConfig(cfg)
	state := endpoints.DynamoState{DB: db, Table: table}
	sm := smapi.SageMaker(cfg)
	s := &endpoints.Syncer{SM: sm, Scaling: smapi.Scaling(cfg), Alarms: smapi.CloudWatch(cfg),
		Recipes: mr.NewStore(db, nil, table, ""), State: state,
		Gate:   endpoints.LambdaGate{Client: lambdasvc.NewFromConfig(cfg), Function: os.Getenv("CEAP_GATE_FUNCTION")},
		Quotas: &endpoints.ServiceQuotas{Client: servicequotas.NewFromConfig(cfg)}, Stage: stage, Image: cpuImage(),
		Objects: s3.NewFromConfig(cfg), Bucket: os.Getenv("CEAP_ARTIFACTS_BUCKET"),
		Network: endpoints.Network{Subnets: split(os.Getenv("CEAP_SM_SUBNETS")), Groups: split(os.Getenv("CEAP_SM_SECURITY_GROUPS"))},
		Now:     time.Now}
	lambda.Start(func(ctx context.Context, req Request) ([]endpoints.Report, error) {
		return handle(ctx, s, state, taggedRecipes(sm, stage), req)
	})
}
