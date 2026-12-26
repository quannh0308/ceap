package api

import (
	"context"
	"io/fs"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/awslabs/aws-lambda-go-api-proxy/core"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/story"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

type ProgramSchedules interface {
	SyncSchedule(ctx context.Context, spec program.Spec) error
}

type Deps struct {
	// SourceFetch reads a table enrichment source, such as the zone polygons, from its fixed URL.
	SourceFetch SourceFetcher
	Datasets    dataset.Repository
	Presigner   dataset.Presigner
	Profiles    dataset.ProfileReader
	Sampler     story.RowSampler
	Programs    program.Store
	Templates   fs.FS
	Drafter     program.Drafter

	DatasetVersions gap.DatasetVersions
	Runs            store.RunStore
	Starter         gap.Starter
	Schedules       ProgramSchedules
	Events          gap.Publisher
	NewID           func() string
	Ask             ask.ConnectDeps
	Fix             fix.ConnectDeps
	Route           route.ConnectDeps
	Hold            hold.ConnectDeps
	Results         result.Deps
	ReceiptFiles    ReceiptFileReader
	Counts          ActionCounter
	Readouts        ReadoutDeps
	ActionDetails   ActionDetailReader
	Models          ModelDeps
	Checker         PaymentChecker
	Scorer          RecordScorer
	Catalog         Catalog
	Tokens          TokenStore
	Apps            app.Catalog
	AppRegistry     AppRegistry
	AppDeployer     AppDeployer
	Installer       InstallStarter
	NewSigningKey   func() string
	Approvers       ApproverCheck
	Connectors      ConnectorDeps
	AppEnables      AppEnableStore
	Audit           AuditLog
	IsAppApprover   func(context.Context) bool
	Findings        check.FindingReader
	Checks          check.Runner
	CheckStore      check.Store
	Alarms          AlarmReader
	Candidates      CandidateReader
	Agent           AgentStore
	Questions       business.Store
	Miner           QuestionMiner
	Worder          business.QuestionWorder
	Roles           business.RoleReader
	Groups          GroupStore
	PackChoices     PackStore
	Needs           NeedStore
	Sender          NeedSender
	Home            HomeDeps
	Health          HealthDeps
	Briefs          brief.ClaimReader
	BriefLater      BriefLater
	AskLater        AskLater
	// ModelsLater asks for a fresh stored Models list after a change; a stage without it builds the list on read.
	ModelsLater   ModelsLater
	Pins          pin.Store
	PinObjects    pin.Objects
	Docs          DocStore
	Trail         audit.Store
	MemoWords     llm.Converser
	QuestionWords llm.Converser
	AuditArchive  ArchiveObjects
	Org           *org.Manager
	Limits        *org.Limiter
	Glue          GlueLimits
	PeakReplay    PeakReplayDeps
	Access        *access.Decider
	Shadow        ShadowCounter
	Names         NameReader
	Imports       ImportDeps
	Uploads       UploadDeps
	// Flows reads the schedules, rules, machines and job runs behind the drawn flows, read-only.
	Flows pipeline.Live
	// FreeAsk answers free-text questions; a stage with no model answers none.
	FreeAsk FreeAskDeps
	// Writeup holds the parts of CEAP's brief; a stage that wires none answers 501.
	Writeup WriteupDeps
	Recipes RecipeDeps
	// Timeline keeps when each understanding step of a version starts and ends; nil records nothing.
	Timeline timeline.Recorder

	Now    func() time.Time
	Actor  func(context.Context) string
	Person func(context.Context) string
}

type ActionDetailReader interface {
	GetAction(ctx context.Context, runID, actionID string) (store.Action, error)
	GetResult(ctx context.Context, runID, actionID string) (store.Result, bool, error)
}

type ActionCounter interface {
	CountRunActions(ctx context.Context, runID string) (store.ActionCounts, error)
}

type Server struct {
	cfg   config.Config
	deps  Deps
	names sync.Map
	flows *flowsCache
	reads gen.StrictServerInterface
}

// NameReader finds the email of a signed-in person by their user id.
type NameReader interface {
	LookupEmail(ctx context.Context, sub string) (string, error)
}

func NewServer(cfg config.Config, deps Deps) *Server {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.NewID == nil {
		deps.NewID = gap.NewRunID
	}
	if deps.Actor == nil {
		deps.Actor = readTokenSubject
	}
	if deps.Person == nil {
		deps.Person = readPersonSubject
	}
	if deps.IsAppApprover == nil {
		deps.IsAppApprover = readApproverClaim
	}
	s := &Server{cfg: cfg, deps: deps, flows: newFlowsCache()}
	s.wireBuilt()
	s.wireWriteup()
	return s
}

// Guard builds the server and puts the guard in front of it; every caller that acts for a person takes the result.
func Guard(cfg config.Config, deps Deps, d *access.Decider, owners access.Owners) *access.Guard {
	srv := NewServer(cfg, deps)
	if srv.deps.Access == nil {
		srv.deps.Access = d
	}
	g := access.Wrap(srv, access.Config{Decider: d, Owners: owners, Parents: srv, Listed: deps.Approvers, Person: srv.deps.Person})
	srv.reads = g
	if deps.Approvers != nil {
		srv.deps.Approvers = g.RunApprovers()
	}
	return g
}

// OrgRecords reads owner items and grants, and writes the owner item of a new object.
type OrgRecords interface {
	access.Records
	access.Owners
}

// StageGuard builds the guard of one stage over its state table; the decider shares the org manager's resolver.
func StageGuard(cfg config.Config, deps Deps, orgs OrgRecords) *access.Guard {
	if deps.Org == nil || orgs == nil {
		return Guard(cfg, deps, nil, nil)
	}
	d := deps.Access
	if d == nil {
		d = access.NewDecider(deps.Org.Resolver, orgs, nil)
	}
	return Guard(cfg, deps, d, orgs)
}

func NewHandler(g access.Guarded) http.Handler {
	options := gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  writeRequestError,
		ResponseErrorHandlerFunc: writeError,
	}
	middlewares := []gen.StrictMiddlewareFunc{checkRequired}
	if inner, ok := g.(interface {
		Inner() gen.StrictServerInterface
	}); ok {
		if srv, ok := inner.Inner().(*Server); ok {
			middlewares = append(middlewares, srv.checkWrites, srv.markWrites, srv.checkRecipeFamily)
		}
	}
	strict := gen.NewStrictHandlerWithOptions(g, middlewares, options)
	return withFamilyCache(withCostFamily(withOwnerWords(withRawBody(gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{ErrorHandlerFunc: writeRequestError})))))
}

func (s *Server) GetHealth(_ context.Context, _ gen.GetHealthRequestObject) (gen.GetHealthResponseObject, error) {
	return gen.GetHealth200JSONResponse{
		Status:  gen.HealthStatusOk,
		Stage:   s.cfg.Stage,
		Version: s.cfg.Version,
	}, nil
}

func (s *Server) PostDatasets(ctx context.Context, req gen.PostDatasetsRequestObject) (gen.PostDatasetsResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	reg := dataset.Registration{ID: req.Body.Id, Format: dataset.Format(req.Body.Format), FileName: req.Body.FileName}
	if req.Body.Size != nil && *req.Body.Size > dataset.MaxUploadBytes {
		reg.Size = *req.Body.Size
		return s.registerMultipart(ctx, reg)
	}
	d, upload, err := dataset.RegisterDataset(ctx, s.deps.Datasets, s.deps.Presigner, reg, s.deps.Now())
	if err != nil {
		return nil, err
	}
	return gen.PostDatasets201JSONResponse{
		Id:      d.ID,
		Version: d.Version,
		Status:  gen.DatasetStatus(d.Status),
		Upload:  &gen.PresignedPost{Url: upload.URL, Fields: upload.Fields, ExpiresAt: upload.ExpiresAt},
	}, nil
}

func (s *Server) GetDataset(ctx context.Context, req gen.GetDatasetRequestObject) (gen.GetDatasetResponseObject, error) {
	if req.Params.Include == nil || *req.Params.Include != gen.Profile {
		d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
		if err != nil {
			return nil, err
		}
		return s.attachConnectors(ctx, convertDataset(d))
	}
	d, columns, err := dataset.ReadDatasetProfile(ctx, s.deps.Datasets, s.deps.Profiles, req.Id)
	if err != nil {
		return nil, err
	}
	out := convertDataset(d)
	converted := convertColumns(columns)
	out.Columns = &converted
	return s.attachConnectors(ctx, out)
}

func (s *Server) attachConnectors(ctx context.Context, out gen.Dataset) (gen.GetDatasetResponseObject, error) {
	connectors, err := s.readConnectors(ctx, out.Id)
	if err != nil {
		return nil, err
	}
	out.Connectors = connectors
	hide, err := hidesPersonal(ctx, out.Id)
	if err != nil {
		return nil, err
	}
	if hide {
		out.Schema.Personal, out.PersonalHidden = nil, &hide
	}
	if s.deps.Findings != nil {
		all, err := s.deps.Findings.ListFindings(ctx, out.Id, out.Version)
		if err != nil {
			return nil, err
		}
		findings := convertFindings(check.SelectFailing(all), check.Context{Cancellation: check.FindCancellations(all)})
		out.Findings = &findings
	}
	return gen.GetDataset200JSONResponse(out), nil
}

func (s *Server) GetDatasetProfile(ctx context.Context, req gen.GetDatasetProfileRequestObject) (gen.GetDatasetProfileResponseObject, error) {
	d, columns, err := dataset.ReadDatasetProfile(ctx, s.deps.Datasets, s.deps.Profiles, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetDatasetProfile200JSONResponse{Id: d.ID, Version: d.Version, Columns: convertColumns(columns)}, nil
}

func (s *Server) PatchDatasetSchema(ctx context.Context, req gen.PatchDatasetSchemaRequestObject) (gen.PatchDatasetSchemaResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	c := dataset.Confirmation{
		ID: req.Id, Version: req.Body.Version, EntityKey: req.Body.EntityKey, TimeColumn: req.Body.TimeColumn,
		PIIColumns: req.Body.PiiColumns,
	}
	if req.Body.Meanings != nil {
		c.Meanings = *req.Body.Meanings
	}
	before, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	schema, err := dataset.ConfirmSchema(ctx, s.deps.Datasets, s.deps.Profiles, c, s.deps.Actor(ctx), s.deps.Now())
	if err != nil {
		return nil, err
	}
	s.startChecksAfterConfirm(ctx, req.Id, req.Body.Version)
	s.understandAfterConfirm(withTrigger(ctx, timeline.TriggerPerson), req.Id, req.Body.Version, before.Schema, schema)
	return gen.PatchDatasetSchema200JSONResponse(convertSchema(schema)), nil
}

func readTokenSubject(ctx context.Context) string {
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return ""
	}
	return rc.Authorizer.JWT.Claims["sub"]
}

type actingKey struct{}

type actingPerson struct{ person, via string }

func WithActingPerson(ctx context.Context, person, via string) context.Context {
	return context.WithValue(ctx, actingKey{}, actingPerson{person: person, via: via})
}

func ReadActingVia(ctx context.Context) string {
	acting, _ := ctx.Value(actingKey{}).(actingPerson)
	return acting.via
}

func readPersonSubject(ctx context.Context) string {
	if acting, ok := ctx.Value(actingKey{}).(actingPerson); ok {
		return acting.person
	}
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return ""
	}
	return pickPerson(rc.Authorizer.JWT.Claims)
}

func readApproverClaim(ctx context.Context) bool {
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return false
	}
	return readApproverGroup(rc.Authorizer.JWT.Claims)
}

func pickPerson(claims map[string]string) string {
	use := claims["token_use"]
	if use != "id" && use != "access" {
		return ""
	}
	if claims["username"] == "" && claims["cognito:username"] == "" {
		return ""
	}
	return claims["sub"]
}

func convertDataset(d dataset.Dataset) gen.Dataset {
	var reason *string
	if d.Reason != "" {
		reason = &d.Reason
	}
	out := gen.Dataset{
		Id: d.ID, Version: d.Version, Status: gen.DatasetStatus(d.Status), Table: d.Table,
		RowCount: d.RowCount, ColumnCount: d.ColumnCount, Reason: reason, Schema: convertSchema(d.Schema),
	}
	if d.Kind == dataset.KindAppend {
		kind, runs := gen.Append, d.Runs
		out.Kind, out.Runs = &kind, &runs
	}
	if len(d.Costs) > 0 {
		costs := make([]gen.StepCost, 0, len(d.Costs))
		for i := range d.Costs {
			c := &d.Costs[i]
			step := gen.StepCost{Step: c.Step, EstimateUsd: c.Estimate}
			if c.HasActual {
				step.ActualUsd = &c.Actual
			}
			costs = append(costs, step)
		}
		out.Costs = &costs
	}
	if r := d.Refusal; r != nil {
		out.Refusal = &gen.BudgetRefusal{Step: r.Step, Unit: r.Unit, UnitName: r.UnitName, Message: r.Message, LimitUsd: r.Limit, UsedUsd: r.Used, EstimateUsd: r.Estimate}
	}
	return out
}

func convertSchema(s dataset.Schema) gen.Schema {
	toPointer := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	copyList := func(v []string) []string { return append([]string{}, v...) }
	out := gen.Schema{
		Status: gen.SchemaStatus(s.Status), Source: toPointer(s.Source), EntityKey: copyList(s.EntityKey), TimeColumn: toPointer(s.TimeColumn),
		PiiColumns: copyList(s.PIIColumns), Meanings: map[string]string{}, Reasons: copyList(s.Reasons), Summary: toPointer(s.Summary),
		SuggestedKey: copyList(s.SuggestedKey), ConfirmedBy: toPointer(s.ConfirmedBy),
	}
	maps.Copy(out.Meanings, s.Meanings)
	if len(s.Personal) > 0 {
		found := make([]gen.PersonalColumn, 0, len(s.Personal))
		for _, p := range s.Personal {
			found = append(found, gen.PersonalColumn{Column: p.Column, Kind: p.Kind, Reason: p.Reason, Normaliser: p.Normaliser})
		}
		out.Personal = &found
	}
	if s.Status == "" {
		out.Status = gen.SchemaStatus(dataset.SchemaNone)
	}
	if !s.ConfirmedAt.IsZero() {
		at := s.ConfirmedAt.UTC()
		out.ConfirmedAt = &at
	}
	return out
}
