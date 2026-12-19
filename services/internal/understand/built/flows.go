package built

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

var serviceWords = map[string]string{
	"stepfunctions": "Step Functions", "glue": "Glue", "lambda": "Lambda", "bedrock": "Bedrock",
	"s3vectors": "S3 Vectors", "events": "EventBridge", "scheduler": "EventBridge Scheduler",
}

// FlowSource reads a family's flows with the engineer names filled in.
type FlowSource interface {
	ReadFlows(ctx context.Context, family string) (pipeline.Flows, error)
}

// FlowsEngineer lists the jobs, machines and schedules of a family's live flows.
type FlowsEngineer struct {
	Flows FlowSource
}

// Resources reads the flows and keeps each AWS name once.
func (e FlowsEngineer) Resources(ctx context.Context, family string) ([]writeup.BuiltItem, error) {
	flows, err := e.Flows.ReadFlows(ctx, family)
	if err != nil {
		return nil, err
	}
	return FlowResources(flows), nil
}

// FlowResources are the steps' AWS names and the triggers' resources of the live flows, each once.
func FlowResources(flows pipeline.Flows) []writeup.BuiltItem {
	seen := map[string]bool{}
	var out []writeup.BuiltItem
	add := func(purpose, service, name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, writeup.BuiltItem{Purpose: purpose, Store: cmpOr(serviceWords[service], service), Engineer: name})
	}
	for i := range flows.Live {
		f := &flows.Live[i]
		for j := range f.Steps {
			if s := &f.Steps[j]; s.Engineer != nil {
				add(f.Title+": "+s.Name, s.Engineer.Service, s.Engineer.Resource)
			}
		}
		for _, t := range f.Triggers {
			add(f.Title+": "+t.Words, "events", t.Resource)
		}
	}
	return out
}
