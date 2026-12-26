package api

import (
	"context"
	"fmt"
	"maps"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/app/endpointcall"
)

// probeEndpointBundle is the install-time contract call of an upload: each endpoint block of the bundle must answer
// probe rows in the reply contract, or the upload is refused with the reason.
func probeEndpointBundle(ctx context.Context, b app.BlockBundle) error {
	if !slices.ContainsFunc(b.Blocks, isEndpointBlock) {
		return nil
	}
	api, err := endpointcall.Default(ctx)
	if err != nil {
		return err
	}
	err = endpointcall.ProbeBlocks(ctx, api, b.Blocks, nil)
	if endpointcall.IsRefusal(err) {
		return bundleRefusal("%v", err)
	}
	return err
}

func isEndpointBlock(b app.BlockApp) bool { return b.Runtime == app.RuntimeSageMakerEndpoint }

// endpointProblems checks every app a recipe save names, by create or by propose, with the rule the run applies: the
// pinned bundle must have been uploaded to the recipe's family, and an endpoint app must pass its contract call now.
// An app uploaded before this check, or an endpoint changed since its upload, is refused with the reason.
func (s *Server) endpointProblems(ctx context.Context, r mr.Recipe) ([]mr.Problem, error) {
	if s.deps.PinObjects == nil {
		return nil, nil
	}
	var problems []mr.Problem
	for _, name := range slices.Sorted(maps.Keys(r.Blocks)) {
		b := r.Blocks[name]
		if b.App == nil {
			continue
		}
		field := fmt.Sprintf("blocks.%s.app", name)
		bundle, err := app.ReadBundleRecord(ctx, s.deps.PinObjects.GetObject, b.App.App, b.App.SHA256, r.Family)
		if err != nil {
			problems = append(problems, mr.Problem{Field: field, Reason: fmt.Sprintf("the app %s was not uploaded to %s; upload its bundle to this family first", b.App.App, r.Family)})
			continue
		}
		ba, ok := bundle.FindBlock(name, r.Purpose)
		if !ok || !isEndpointBlock(ba) || ba.SageMaker == nil {
			continue
		}
		api, err := endpointcall.Default(ctx)
		if err != nil {
			return nil, err
		}
		err = endpointcall.Probe(ctx, api, ba.SageMaker.Endpoint, []string{r.Purpose}, nil)
		if endpointcall.IsRefusal(err) {
			problems = append(problems, mr.Problem{Field: field, Reason: fmt.Sprintf("the app %s failed its contract call: %s", b.App.App, endpointcall.Words(err))})
		} else if err != nil {
			return nil, err
		}
	}
	return problems, nil
}
