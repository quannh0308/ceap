package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

func (s *Server) convertOwner(ctx context.Context, o org.Owner) gen.ObjectOwner {
	out := gen.ObjectOwner{Kind: o.Kind, Id: o.ID, Unit: o.Unit, UnitName: o.Unit, Steward: optional(o.Steward)}
	if t, err := s.deps.Org.Resolver.Tree(ctx); err == nil {
		if u, ok := t.Unit(o.Unit); ok {
			out.UnitName = u.Name
		}
	}
	return out
}

func convertGrant(g org.GrantView) gen.Grant {
	exp := g.Expires
	return gen.Grant{Kind: g.Kind, Id: g.ID, Unit: g.Unit, UnitName: g.UnitName, OwnerUnit: optional(g.Owner), OwnerUnitName: optional(g.OwnerOf),
		Level: gen.GrantLevel(g.Level), JoinHashed: g.JoinHashed, Expires: exp, ExpiresSoon: g.Soon}
}

func convertGrants(gs []org.GrantView) []gen.Grant {
	out := make([]gen.Grant, 0, len(gs))
	for i := range gs {
		out = append(out, convertGrant(gs[i]))
	}
	return out
}

// SetDataOwner sets a dataset's owning unit and steward; the old channel body points to the unit channel.
func (s *Server) SetDataOwner(ctx context.Context, req gen.SetDataOwnerRequestObject) (gen.SetDataOwnerResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Channel != nil || req.Body.Url != nil || req.Body.Secret != nil {
		return nil, &org.FieldError{Field: "channel", Reason: "is set on the unit now: PUT /org/units/{id}/channel"}
	}
	if req.Body.Unit == nil && req.Body.Steward == nil {
		return nil, &org.FieldError{Field: "unit", Reason: "or steward is required"}
	}
	person := s.deps.Person(ctx)
	var o org.Owner
	if req.Body.Unit != nil {
		if o, err = m.MoveObject(ctx, person, "dataset", req.Id, *req.Body.Unit); err != nil {
			return nil, err
		}
	}
	if req.Body.Steward != nil {
		if o, err = m.SetSteward(ctx, person, req.Id, *req.Body.Steward); err != nil {
			return nil, err
		}
	}
	return gen.SetDataOwner200JSONResponse(s.convertOwner(ctx, o)), nil
}

func (s *Server) MoveObject(ctx context.Context, req gen.MoveObjectRequestObject) (gen.MoveObjectResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	o, err := m.MoveObject(ctx, s.deps.Person(ctx), req.Kind, req.Id, req.Body.Unit)
	if err != nil {
		return nil, err
	}
	return gen.MoveObject200JSONResponse(s.convertOwner(ctx, o)), nil
}

func (s *Server) ListObjectGrants(ctx context.Context, req gen.ListObjectGrantsRequestObject) (gen.ListObjectGrantsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	gs, err := m.ObjectGrants(ctx, req.Kind, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.ListObjectGrants200JSONResponse{Items: convertGrants(gs)}, nil
}

func (s *Server) PutObjectGrant(ctx context.Context, req gen.PutObjectGrantRequestObject) (gen.PutObjectGrantResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	in := org.GrantInput{Kind: req.Kind, ID: req.Id, Unit: req.Unit}
	if b := req.Body; b != nil {
		if b.Level != nil {
			in.Level = string(*b.Level)
		}
		if b.JoinHashed != nil {
			in.JoinHashed = *b.JoinHashed
		}
		if b.Expires != nil {
			in.Expires = *b.Expires
		}
	}
	g, err := m.Grant(ctx, s.deps.Person(ctx), in)
	if err != nil {
		return nil, err
	}
	return gen.PutObjectGrant200JSONResponse(convertGrant(g)), nil
}

func (s *Server) DeleteObjectGrant(ctx context.Context, req gen.DeleteObjectGrantRequestObject) (gen.DeleteObjectGrantResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	if err := m.Revoke(ctx, s.deps.Person(ctx), req.Kind, req.Id, req.Unit); err != nil {
		return nil, err
	}
	return gen.DeleteObjectGrant204Response{}, nil
}

func (s *Server) ListOwnedObjects(ctx context.Context, req gen.ListOwnedObjectsRequestObject) (gen.ListOwnedObjectsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	objs, err := m.Owned(ctx, s.deps.Person(ctx), req.Id)
	if err != nil {
		return nil, err
	}
	root, err := s.rootChannel(ctx, m)
	if err != nil {
		return nil, err
	}
	live, err := s.liveReports(ctx)
	if err != nil {
		return nil, err
	}
	out := gen.OwnedList{Items: make([]gen.OwnedObject, 0, len(objs))}
	for i := range objs {
		if objs[i].Kind == "report" && !live[objs[i].ID] {
			continue
		}
		out.Items = append(out.Items, s.convertOwned(ctx, &objs[i], root))
	}
	return gen.ListOwnedObjects200JSONResponse(out), nil
}

func (s *Server) convertOwned(ctx context.Context, o *org.ObjectView, root need.Owner) gen.OwnedObject {
	item := gen.OwnedObject{Kind: o.Kind, Id: o.ID, Unit: o.Unit, UnitName: o.UnitName, Steward: optional(o.Steward), Grants: convertGrants(o.Grants)}
	if o.Steward != "" {
		item.StewardEmail = optional(s.personName(ctx, &audit.Entry{ActorKind: audit.ActorPerson, Actor: o.Steward}))
	}
	if o.Kind == "dataset" {
		if ch, err := s.datasetOverride(ctx, o.ID, root); err == nil && ch != "" {
			item.ChannelBeforeUnits = &ch
		}
	}
	return item
}

// liveReports is the set of reports the report list holds; an owner item of a deleted report stays behind.
func (s *Server) liveReports(ctx context.Context) (map[string]bool, error) {
	rows, err := s.readReportIndex(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.ID] = true
	}
	return out, nil
}

func (s *Server) ListReceivedGrants(ctx context.Context, req gen.ListReceivedGrantsRequestObject) (gen.ListReceivedGrantsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	gs, err := m.Received(ctx, s.deps.Person(ctx), req.Id)
	if err != nil {
		return nil, err
	}
	return gen.ListReceivedGrants200JSONResponse{Items: convertGrants(gs)}, nil
}

func convertRequest(r org.RequestView) gen.InboxRequest {
	return gen.InboxRequest{Dataset: r.Dataset, NeedId: r.NeedID, What: r.What, Status: r.Status, By: r.By, At: r.At, Unit: r.Unit, UnitName: r.UnitName,
		Steward: r.Steward, Channel: optional(r.Channel), AnsweredBy: optional(r.AnsweredBy)}
}

func (s *Server) GetInbox(ctx context.Context, _ gen.GetInboxRequestObject) (gen.GetInboxResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	v, err := m.Inbox(ctx, s.deps.Person(ctx))
	if err != nil {
		return nil, err
	}
	out := gen.Inbox{Requests: make([]gen.InboxRequest, 0, len(v.Requests)), Notices: make([]gen.InboxNotice, 0, len(v.Notices))}
	for i := range v.Requests {
		out.Requests = append(out.Requests, convertRequest(v.Requests[i]))
	}
	for _, n := range v.Notices {
		out.Notices = append(out.Notices, gen.InboxNotice{Unit: n.Unit, Kind: n.Kind, Text: n.Text, At: n.At})
	}
	return gen.GetInbox200JSONResponse(out), nil
}

// AnswerInboxRequest writes the answer where needs.go keeps the request status, then closes the inbox item.
func (s *Server) AnswerInboxRequest(ctx context.Context, req gen.AnswerInboxRequestRequestObject) (gen.AnswerInboxRequestResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	person, status := s.deps.Person(ctx), string(req.Body.Status)
	if err := m.CheckAnswer(ctx, person, req.Dataset); err != nil {
		return nil, err
	}
	if s.deps.Needs == nil {
		return nil, ErrNeedsStoreMissing
	}
	_, needs, err := s.findNeeds(ctx, req.Dataset)
	if err != nil {
		return nil, err
	}
	n, ok := pickNeed(needs, req.NeedId)
	if !ok {
		return nil, fmt.Errorf("find need %s of %s: %w", req.NeedId, req.Dataset, need.ErrNeedNotFound)
	}
	r, err := need.AnswerRequest(n, status, person, s.deps.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.deps.Needs.PutRequest(ctx, req.Dataset, r); err != nil {
		return nil, err
	}
	it, err := m.CloseRequest(ctx, person, req.Dataset, req.NeedId, status)
	if err != nil {
		return nil, err
	}
	o, _, _ := m.Records.GetOwner(ctx, "dataset", req.Dataset)
	owner := s.convertOwner(ctx, o)
	return gen.AnswerInboxRequest200JSONResponse(convertRequest(org.RequestView{InboxItem: it, Unit: owner.Unit, UnitName: owner.UnitName})), nil
}

func optionalFloat(v *float64) *float32 {
	if v == nil {
		return nil
	}
	f := float32(*v)
	return &f
}

func convertLimitsInput(l org.Limits) gen.LimitsInput {
	out := gen.LimitsInput{AiUsdMonth: optionalFloat(l.AIUSDMonth), GlueUsdMonth: optionalFloat(l.GlueUSDMonth), AsksPerPerson30d: l.AsksPerPerson30d, AutoTrainFirstModel: l.AutoTrainFirst,
		ExperimentUsd: optionalFloat(l.ExperimentUSD), ExperimentTrials: l.ExperimentTrials}
	if q := l.Quiet; q != nil {
		out.QuietHours = &gen.QuietHours{From: q.From, To: q.To}
	}
	return out
}

func cents(v *float32) *float64 {
	if v == nil {
		return nil
	}
	x := math.Round(float64(*v)*100) / 100
	return &x
}

func readLimitsInput(in gen.LimitsInput) org.Limits {
	f := func(v *float32) *float64 {
		if v == nil {
			return nil
		}
		x := float64(*v)
		return &x
	}
	l := org.Limits{AIUSDMonth: f(in.AiUsdMonth), GlueUSDMonth: f(in.GlueUsdMonth), AsksPerPerson30d: in.AsksPerPerson30d, AutoTrainFirst: in.AutoTrainFirstModel,
		ExperimentUSD: cents(in.ExperimentUsd), ExperimentTrials: in.ExperimentTrials}
	if q := in.QuietHours; q != nil {
		l.Quiet = &org.Quiet{From: q.From, To: q.To}
	}
	return l
}

func (s *Server) readUnitLimits(ctx context.Context, m *org.Manager, unit string) (gen.UnitLimits, error) {
	u, views, c, err := m.ReadLimits(ctx, s.deps.Person(ctx), unit)
	if err != nil {
		return gen.UnitLimits{}, err
	}
	out := gen.UnitLimits{Unit: u.ID, UnitName: u.Name, Own: convertLimitsInput(u.Limits()), Budgets: []gen.BudgetLimit{}, QuietHours: []int{}, QuietFrom: c.QuietFrom}
	if out.QuietFrom == nil {
		out.QuietFrom = []string{}
	}
	for _, v := range views {
		b := gen.BudgetLimit{Kind: gen.BudgetLimitKind(v.Kind), Own: optionalFloat(v.Own), ParentLimit: optionalFloat(v.ParentLimit),
			Spent: float32(v.Spent), Reserved: float32(v.Reserved)}
		if v.HasLimit {
			b.Limit, b.From, b.FromName = optionalFloat(&v.Effective), optional(v.From), optional(v.FromName)
		}
		out.Budgets = append(out.Budgets, b)
	}
	if c.AsksFrom != "" {
		out.AsksPerPerson30d, out.AsksFrom = &c.AsksPerPerson30d, &c.AsksFrom
	}
	for h, on := range c.Quiet {
		if on {
			out.QuietHours = append(out.QuietHours, h)
		}
	}
	on, from, err := m.AutoTrainView(ctx, u.ID)
	out.AutoTrainFirstModel = &on
	if from.ID != "" {
		out.AutoTrainFrom = &from.ID
	}
	return out, err
}

func (s *Server) GetUnitLimits(ctx context.Context, req gen.GetUnitLimitsRequestObject) (gen.GetUnitLimitsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	out, err := s.readUnitLimits(ctx, m, req.Id)
	return gen.GetUnitLimits200JSONResponse(out), err
}

func (s *Server) PutUnitLimits(ctx context.Context, req gen.PutUnitLimitsRequestObject) (gen.PutUnitLimitsResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	if _, err := m.SetLimits(ctx, s.deps.Person(ctx), req.Id, readLimitsInput(*req.Body)); err != nil {
		return nil, err
	}
	out, err := s.readUnitLimits(ctx, m, req.Id)
	return gen.PutUnitLimits200JSONResponse(out), err
}

// PutUnitChannel sets a unit's delivery channel; a webhook secret goes to the unit's own secret name.
func (s *Server) PutUnitChannel(ctx context.Context, req gen.PutUnitChannelRequestObject) (gen.PutUnitChannelResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Channel == nil {
		return nil, &org.FieldError{Field: "channel", Reason: "is required"}
	}
	o := need.Owner{Channel: string(*req.Body.Channel), URL: readText(req.Body.Url)}
	if err := need.CheckOwner(o); err != nil {
		return nil, err
	}
	var ch *org.Channel
	if o.Channel != need.ChannelCopy {
		ch = &org.Channel{Kind: o.Channel, URL: o.URL}
	}
	if secret := readText(req.Body.Secret); ch != nil && o.Channel == need.ChannelWebhook && secret != "" {
		ch.SecretName = UnitSecretName(s.cfg.Stage, req.Id)
		if err := s.deps.Sender.Secrets.PutSecret(ctx, ch.SecretName, []byte(secret)); err != nil {
			return nil, err
		}
	}
	u, err := m.SetChannel(ctx, s.deps.Person(ctx), req.Id, ch)
	if err != nil {
		return nil, err
	}
	return gen.PutUnitChannel200JSONResponse(convertUnit(org.UnitView{Unit: u, InReach: true})), nil
}

// UnitSecretName is where a unit's webhook signing secret lives.
func UnitSecretName(stage, unit string) string {
	return "ceap/" + stage + "/unit/" + unit + "/owner-webhook"
}

// SweepOrg is the daily sweep: grant warnings and expiry, and Glue reservations whose job never reported its end.
func (s *Server) SweepOrg(ctx context.Context) (org.SweepResult, error) {
	if s.deps.Org == nil {
		return org.SweepResult{}, nil
	}
	res, err := s.deps.Org.SweepGrants(ctx)
	if err != nil {
		return res, err
	}
	res.Released, err = s.deps.Limits.ReleaseLost(ctx)
	return res, err
}

// GlueLimits starts the daily score runs and settles finished Glue runs; only the API function has it.
type GlueLimits interface {
	StartScores(ctx context.Context, owners org.OwnerReader, job string, programs []json.RawMessage) error
	Settle(ctx context.Context, job, runID string) error
}

// OrgDaily runs the daily sweep and logs what it did.
func (s *Server) OrgDaily(ctx context.Context) error {
	res, err := s.SweepOrg(ctx)
	slog.InfoContext(ctx, "org daily sweep", "warned", res.Warned, "expired", res.Expired, "released", res.Released)
	return err
}

func (s *Server) StartScores(ctx context.Context, e ScoreEvent) error {
	if s.deps.Glue == nil || s.deps.Org == nil || s.deps.Org.Records == nil {
		return nil
	}
	return s.deps.Glue.StartScores(ctx, s.deps.Org.Records, e.Job, e.Programs)
}

func (s *Server) GlueEnded(ctx context.Context, e GlueEndedEvent) error {
	if s.deps.Glue == nil || e.JobRunID == "" || e.State == "RUNNING" || e.State == "STARTING" || e.State == "STOPPING" {
		return nil
	}
	if err := s.endCube(ctx, e); err != nil {
		slog.WarnContext(ctx, "record the failed cube run failed", "run", e.JobRunID, "error", err)
	}
	s.endFirstModel(ctx, e)
	return s.deps.Glue.Settle(ctx, e.JobName, e.JobRunID)
}
