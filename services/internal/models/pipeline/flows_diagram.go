package pipeline

import (
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/touch"
)

const (
	NodeStep    = "step"
	NodeCompute = "compute"
	NodeData    = "data"

	NodeInUse    = "in_use"
	NodeProposed = "proposed"

	EdgeRuns   = "runs"
	EdgeReads  = "reads"
	EdgeWrites = "writes"
	EdgeNext   = "next"

	// DetailUnrecorded marks a step that ran in the newest run but whose record names nothing that ran it;
	// DetailNotRun a step the newest run never reached.
	DetailUnrecorded = "ran, not recorded"
	DetailNotRun     = "not run"
)

// Diagram is the architecture of one recipe flow, drawn only from its recipe's blocks and its newest run's record:
// the state machine that runs it, one node per step, one node per function or job that ran steps, and one node per
// AWS resource those steps' own calls read or wrote.
type Diagram struct {
	Machine, MachineState string
	Nodes                 []DiagramNode
	Edges                 []DiagramEdge
}

// DiagramNode is one box of a flow's diagram. A node is in use when a run record names it, else proposed.
type DiagramNode struct {
	ID, Role, Service, Name, State, Detail string
	// Step is the index of the flow step a step node stands for.
	Step int
}

// DiagramEdge is one arrow of a flow's diagram: a function runs a step, a step reads or writes a resource, or a step
// hands over to the next.
type DiagramEdge struct {
	From, To, Verb, Label string
}

// diagramOf draws a recipe flow's diagram from its blocks and the run that marked its steps, or from its blocks
// alone when it never ran, every node then proposed. The train step is drawn on the backend that trained the run's
// model when its record says, so a run that trained on SageMaker never reads as trained on Glue.
func diagramOf(f *Flow, machine string, blocks []string, run *modelrecipe.Run, t Trained) *Diagram {
	d := &Diagram{Machine: machine, MachineState: NodeProposed}
	if run != nil {
		d.MachineState = NodeInUse
	}
	for i, b := range blocks {
		id := "step:" + b
		var ran modelrecipe.Ran
		recorded := false
		if run != nil {
			st, ok := run.Blocks[b]
			ran, recorded = engineOf(b, st, run, t), ok
		}
		state, detail := NodeInUse, ""
		switch {
		case ran.Resource != "":
		case recorded:
			state, detail = NodeProposed, DetailUnrecorded
		default:
			state, detail = NodeProposed, DetailNotRun
		}
		d.Nodes = append(d.Nodes, DiagramNode{ID: id, Role: NodeStep, Name: f.Steps[i].Name, State: state, Detail: detail, Step: i, Service: ran.Kind})
		if i > 0 {
			d.Edges = append(d.Edges, DiagramEdge{From: "step:" + blocks[i-1], To: id, Verb: EdgeNext})
		}
		if ran.Resource != "" {
			c := d.add(DiagramNode{ID: "compute:" + ran.Kind + ":" + ran.Resource, Role: NodeCompute, Service: ran.Kind, Name: ran.Resource, State: NodeInUse})
			d.Edges = append(d.Edges, DiagramEdge{From: c, To: id, Verb: EdgeRuns})
		}
		d.addTouches(id, ran.Touches)
	}
	return d
}

// add keeps one node per id and returns the id.
func (d *Diagram) add(n DiagramNode) string {
	if !slices.ContainsFunc(d.Nodes, func(x DiagramNode) bool { return x.ID == n.ID }) {
		d.Nodes = append(d.Nodes, n)
	}
	return n.ID
}

// addTouches draws the resources a step's calls touched, with an arrow each way it touched them; the step's own
// function is drawn as what runs it, not as a resource it calls.
func (d *Diagram) addTouches(step string, touches []touch.Touch) {
	for _, t := range touches {
		service := serviceKind(t.Service)
		node, label := DiagramNode{ID: "data:" + service + ":" + t.Resource, Role: NodeData, Service: service, Name: t.Resource, State: NodeInUse}, ""
		if service == "s3" {
			label = t.Detail
		} else {
			node.Detail = t.Detail
		}
		id := d.add(node)
		e := DiagramEdge{From: id, To: step, Verb: EdgeReads, Label: label}
		if t.Write {
			e = DiagramEdge{From: step, To: id, Verb: EdgeWrites, Label: label}
		}
		if !slices.Contains(d.Edges, e) {
			d.Edges = append(d.Edges, e)
		}
	}
}

// serviceKinds name each SDK service id by the icon kind the page draws it with.
var serviceKinds = map[string]string{
	"S3": "s3", "DynamoDB": "ddb", "Athena": "athena", "Glue": "glue", "Lambda": "lambda", "SFN": "sfn", "SNS": "sns", "SQS": "sqs",
	"EventBridge": "eventbridge", "Scheduler": "scheduler", "Bedrock Runtime": "bedrock", "Bedrock": "bedrock", "S3Tables": "s3tables",
	"S3Vectors": "s3vectors", "API Gateway": "apigw", "ApiGatewayManagementApi": "apigw", "Secrets Manager": "secrets", "CloudWatch": "cloudwatch",
	"Firehose": "firehose", "SES": "ses", "SESv2": "ses", "SageMaker": "sagemaker", "SageMaker Runtime": "sagemaker",
}

func serviceKind(id string) string {
	if k, ok := serviceKinds[id]; ok {
		return k
	}
	return strings.ToLower(strings.ReplaceAll(id, " ", ""))
}
