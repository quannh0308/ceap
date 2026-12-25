package api

import (
	"context"
	"encoding/json"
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

// endpointProblems is the same contract call when a recipe is saved with an endpoint app in any block, by create or
// by propose: an app uploaded before this check, or an endpoint changed since its upload, is refused with the reason.
func (s *Server) endpointProblems(ctx context.Context, r mr.Recipe) ([]mr.Problem, error) {
	var problems []mr.Problem
	for _, name := range slices.Sorted(maps.Keys(r.Blocks)) {
		b := r.Blocks[name]
		ba, ok := s.endpointBlockOf(ctx, name, b, r.Purpose)
		if !ok {
			continue
		}
		api, err := endpointcall.Default(ctx)
		if err != nil {
			return nil, err
		}
		err = endpointcall.Probe(ctx, api, ba.SageMaker.Endpoint, []string{r.Purpose}, nil)
		if endpointcall.IsRefusal(err) {
			problems = append(problems, mr.Problem{Field: fmt.Sprintf("blocks.%s.app", name), Reason: fmt.Sprintf("the app %s failed its contract call: %v", b.App.App, err)})
		} else if err != nil {
			return nil, err
		}
	}
	return problems, nil
}

// endpointBlockOf is the endpoint block a code block's pinned bundle provides for that block and purpose, if any.
func (s *Server) endpointBlockOf(ctx context.Context, name string, b mr.Block, purpose string) (app.BlockApp, bool) {
	if b.Source != mr.SourceCode || b.App == nil || s.deps.PinObjects == nil {
		return app.BlockApp{}, false
	}
	raw, err := s.deps.PinObjects.GetObject(ctx, app.BundleRecordKey(b.App.App, b.App.SHA256))
	if err != nil {
		return app.BlockApp{}, false
	}
	var bundle app.BlockBundle
	if json.Unmarshal(raw, &bundle) != nil {
		return app.BlockApp{}, false
	}
	ba, ok := bundle.FindBlock(name, purpose)
	return ba, ok && isEndpointBlock(ba) && ba.SageMaker != nil
}
