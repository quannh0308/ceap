package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

var ErrNeedsStoreMissing = errors.New("this stage keeps no data needs")

type NeedStore interface {
	ListNeeds(ctx context.Context, datasetID string) ([]need.Need, []need.Request, error)
	PutNeed(ctx context.Context, datasetID string, n need.Need) error
	PutRequest(ctx context.Context, datasetID string, r need.Request) error
}

func (s *Server) ListDataNeeds(ctx context.Context, req gen.ListDataNeedsRequestObject) (gen.ListDataNeedsResponseObject, error) {
	d, needs, err := s.findNeeds(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.DataNeeds{Id: d.ID, Version: d.Version, Needs: make([]gen.DataNeed, 0, len(needs))}
	for i := range needs {
		out.Needs = append(out.Needs, convertNeed(needs[i], d.ID))
	}
	return gen.ListDataNeeds200JSONResponse(out), nil
}

func (s *Server) ReviewDataNeed(ctx context.Context, req gen.ReviewDataNeedRequestObject) (gen.ReviewDataNeedResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	person, d, n, err := s.findNeedForWrite(ctx, req.Id, req.NeedId)
	if err != nil {
		return nil, err
	}
	reviewed, err := need.ReviewNeed(n, string(req.Body.Action))
	if err != nil {
		return nil, err
	}
	if err := s.deps.Needs.PutNeed(ctx, d.ID, reviewed); err != nil {
		return nil, err
	}
	if err := s.writeNeedAudit(ctx, person, "need."+reviewed.Status, d.ID+"/"+n.ID); err != nil {
		return nil, err
	}
	return gen.ReviewDataNeed200JSONResponse(convertNeed(reviewed, d.ID)), nil
}

func (s *Server) RequestDataNeed(ctx context.Context, req gen.RequestDataNeedRequestObject) (gen.RequestDataNeedResponseObject, error) {
	person, d, n, err := s.findNeedForWrite(ctx, req.Id, req.NeedId)
	if err != nil {
		return nil, err
	}
	r, err := s.sendRequest(ctx, d.ID, n, req.Body, person)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Needs.PutRequest(ctx, d.ID, r); err != nil {
		return nil, err
	}
	if err := s.addToInbox(ctx, req.Body, d.ID, r); err != nil {
		return nil, err
	}
	if err := s.writeNeedAudit(ctx, person, "need.request."+r.Status, d.ID+"/"+n.ID); err != nil {
		return nil, err
	}
	n.Request = &r
	return gen.RequestDataNeed200JSONResponse(convertNeed(n, d.ID)), nil
}

// addToInbox puts a newly sent request in the dataset's Requests inbox, where its approvers and steward answer it.
func (s *Server) addToInbox(ctx context.Context, body *gen.NeedRequestInput, datasetID string, r need.Request) error {
	if s.deps.Org == nil || s.deps.Org.Records == nil || body != nil && body.Status != nil {
		return nil
	}
	return s.deps.Org.AddRequest(ctx, org.InboxItem{Dataset: datasetID, NeedID: r.NeedID, What: r.What, By: r.UpdatedBy, Channel: r.Channel})
}

func (s *Server) sendRequest(ctx context.Context, datasetID string, n need.Need, body *gen.NeedRequestInput, person string) (need.Request, error) {
	now := s.deps.Now().UTC()
	if body != nil && body.Status != nil {
		channel := ""
		if n.Request != nil {
			channel = n.Request.Channel
		}
		return need.SetRequest(n, string(*body.Status), channel, person, now)
	}
	if _, err := need.SetRequest(n, "", "", person, now); err != nil {
		return need.Request{}, err
	}
	channel, err := s.deliverRequest(ctx, datasetID, n, now)
	if err != nil {
		return need.Request{}, err
	}
	return need.SetRequest(n, "", channel, person, now)
}

func (s *Server) findNeedForWrite(ctx context.Context, id, needID string) (string, dataset.Dataset, need.Need, error) {
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return "", dataset.Dataset{}, need.Need{}, err
	}
	if s.deps.Needs == nil {
		return "", dataset.Dataset{}, need.Need{}, ErrNeedsStoreMissing
	}
	d, needs, err := s.findNeeds(ctx, id)
	if err != nil {
		return "", dataset.Dataset{}, need.Need{}, err
	}
	i := slices.IndexFunc(needs, func(n need.Need) bool { return n.ID == needID })
	if i < 0 {
		return "", dataset.Dataset{}, need.Need{}, fmt.Errorf("find need %s of %s: %w", needID, id, need.ErrNeedNotFound)
	}
	return person, d, needs[i], nil
}

func (s *Server) writeNeedAudit(ctx context.Context, person, action, target string) error {
	if s.deps.Audit == nil {
		return nil
	}
	return s.writeAudit(ctx, person, action, target)
}

func (s *Server) findNeeds(ctx context.Context, id string) (dataset.Dataset, []need.Need, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, id)
	if err != nil {
		return dataset.Dataset{}, nil, err
	}
	in := need.Input{Rows: d.RowCount, Unlocks: s.listUnlockers()}
	shape := ""
	if s.deps.Profiles != nil {
		cols, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
		if err != nil {
			return dataset.Dataset{}, nil, err
		}
		kinds := map[string]string{}
		for _, f := range d.Schema.Personal {
			kinds[f.Column] = f.Kind
		}
		for i := range cols {
			in.Columns = append(in.Columns, need.Column{Name: cols[i].Name, Empty: cols[i].NullCount, Kind: kinds[cols[i].Name]})
		}
		shape = cube.Shape(business.Table{Dataset: d.ID, Version: d.Version, Rows: d.RowCount, Columns: cols})
	}
	if s.deps.Needs != nil {
		if in.Stored, in.Requests, err = s.deps.Needs.ListNeeds(ctx, d.ID); err != nil {
			return dataset.Dataset{}, nil, err
		}
	}
	needs, err := s.wordNeedsForPacks(ctx, d.ID, dropProposalsTheDataAnswers(dropUnfitProposals(dropUnfitNeeds(dropContactWithoutPeople(need.FindNeeds(in), shape, len(d.Schema.PIIColumns) > 0), shape), in.Columns), in.Columns))
	return d, needs, err
}

// dropContactWithoutPeople leaves out the ask for an email or phone column on data that names no person: taxi rides,
// log lines, or any table with no person-level column, such as weather readings or network cells. Nobody in it could
// be asked anything.
func dropContactWithoutPeople(needs []need.Need, shape string, people bool) []need.Need {
	if people && shape != cube.ShapeTrip && shape != cube.ShapeLog {
		return needs
	}
	return slices.DeleteFunc(needs, func(n need.Need) bool { return n.ID == need.SourceTemplate+":contact" })
}

var (
	shopWords   = regexp.MustCompile(`(?i)\b(products?|orders?|inventory|deliver(y|ies|ed)?|discounts?|promotion(al)?s?|payments?|purchases?|carts?|sku|shipping)\b`)
	personWords = regexp.MustCompile(`(?i)\b(customers?|feedback|ratings?|subscribers?|cancellations?|transactions?|weather)\b`)
)

// dropUnfitNeeds leaves out the needs that cannot exist in this kind of data: a shop column, such as a delivery date
// or a product category, on taxi rides, log lines or subscribers, and on rides or log lines also a person's feedback,
// a rating, a cancellation or the weather, which CEAP joins as an outside table. Shop data keeps them all.
func dropUnfitNeeds(needs []need.Need, shape string) []need.Need {
	if shape != cube.ShapeTrip && shape != cube.ShapeLog && shape != cube.ShapeSnapshot {
		return needs
	}
	return slices.DeleteFunc(needs, func(n need.Need) bool {
		if n.Source == need.SourceMeasured || n.Status == need.StatusDelivered {
			return false
		}
		text := n.What + " " + suggestedColumn(n)
		return shopWords.MatchString(text) || shape != cube.ShapeSnapshot && personWords.MatchString(text)
	})
}

var (
	contactAsk  = regexp.MustCompile(`(?i)\b(e-?mails?|phones?|mobiles?|address(es)?|birth|dob)\b`)
	personNoun  = regexp.MustCompile(`(?i)\b(drivers?|passengers?|riders?|customers?|users?|members?|patients?|persons?|people)('s)?\b`)
	personField = regexp.MustCompile(`(?i)\b(names?|ids?|numbers?)\b`)
	nameWord    = regexp.MustCompile(`(?i)\bnames?$`)
)

// dropUnfitProposals leaves out the columns the language model proposed that CEAP must not ask for: personal data,
// such as a passenger's name or a driver id, and the name of a thing the data already holds by its id, such as a
// pickup location name next to a pickup location id, which a lookup table joined on that id holds.
func dropUnfitProposals(needs []need.Need, cols []need.Column) []need.Need {
	return slices.DeleteFunc(needs, func(n need.Need) bool {
		if n.Source != need.SourceProposed || n.Status == need.StatusDelivered {
			return false
		}
		text := strings.TrimSpace(n.What + " " + suggestedColumn(n))
		personal := contactAsk.MatchString(text) || personNoun.MatchString(text) && personField.MatchString(text)
		return personal || namesAnIDTheDataHolds(suggestedColumn(n), cols)
	})
}

// namesAnIDTheDataHolds says whether a proposed "<thing> name" column names a thing the data keeps by an id column.
func namesAnIDTheDataHolds(column string, cols []need.Column) bool {
	if !nameWord.MatchString(column) {
		return false
	}
	words := strings.Fields(nameWord.ReplaceAllString(strings.ToLower(column), ""))
	return slices.ContainsFunc(cols, func(c need.Column) bool {
		flat := strings.NewReplacer("_", "", " ", "").Replace(strings.ToLower(c.Name))
		return strings.HasSuffix(flat, "id") && slices.ContainsFunc(words, func(w string) bool { return len(w) > 3 && strings.Contains(flat, w) })
	})
}

var (
	wordSplit     = regexp.MustCompile(`[^a-z]+`)
	plainWord     = regexp.MustCompile(`^(no|the|of|a|an|and|per|for|customers?|products?|orders?|items?|date|time|at|values?|number|name|ids?|data|type)$`)
	spanWord      = regexp.MustCompile(`^(start|end|lifetime|duration|since|until)$`)
	spanColumn    = regexp.MustCompile(`^(tenure|duration|length|age)$`)
	customerWords = regexp.MustCompile(`^(feedback|reviews?|comments?|ratings?|opinions?|satisfaction)$`)
	catalogWord   = regexp.MustCompile(`^(categor(y|ies)|brands?|departments?)$`)
)

// dropProposalsTheDataAnswers leaves out the columns the language model proposed that the data's shape answers or
// cannot take: one another need already asks for (a delivery date beside the shop's own delivery ask), one the data
// already holds or derives (service usage beside phone and internet service, a subscription start or a lifetime
// value beside tenure), the customers' own words, which customers give and no data owner holds, and a catalog label
// of an item the data names by code alone, which a product list holds and an order line cannot.
func dropProposalsTheDataAnswers(needs []need.Need, cols []need.Column) []need.Need {
	var held []string
	for _, c := range cols {
		held = append(held, columnWords(c.Name)...)
	}
	heldStems := significant(held)
	asked := map[string]bool{}
	for i := range needs {
		if n := needs[i]; n.Source != need.SourceProposed {
			for _, w := range significant(columnWords(n.What + " " + suggestedColumn(n))) {
				asked[w] = true
			}
		}
	}
	return slices.DeleteFunc(needs, func(n need.Need) bool {
		if n.Source != need.SourceProposed || n.Status == need.StatusDelivered {
			return false
		}
		all := columnWords(n.What + " " + suggestedColumn(n))
		words := significant(all)
		holds := slices.ContainsFunc(words, func(w string) bool { return asked[w] || slices.Contains(heldStems, w) })
		other := slices.ContainsFunc(all, customerWords.MatchString) || slices.ContainsFunc(all, catalogWord.MatchString)
		return holds || other || slices.ContainsFunc(all, spanWord.MatchString) && slices.ContainsFunc(held, spanColumn.MatchString)
	})
}

func columnWords(text string) []string {
	return strings.Fields(wordSplit.ReplaceAllString(strings.ToLower(text), " "))
}

// significant are the words that name what a column holds, cut to a stem so delivery and delivered match.
func significant(words []string) []string {
	var out []string
	for _, w := range words {
		if len(w) < 4 || plainWord.MatchString(w) || spanWord.MatchString(w) {
			continue
		}
		out = append(out, w[:min(len(w), 6)])
	}
	return out
}

func suggestedColumn(n need.Need) string {
	if n.Suggested == nil {
		return ""
	}
	return strings.ReplaceAll(n.Suggested.Column, "_", " ")
}

func (s *Server) listUnlockers() []need.Unlocker {
	var out []need.Unlocker
	entries := s.deps.Apps.Apps()
	for i := range entries {
		out = append(out, entries[i].Manifest.ListRequirements()...)
	}
	return append(out, need.ActionKinds...)
}

func convertNeed(n need.Need, datasetID string) gen.DataNeed {
	out := gen.DataNeed{NeedId: n.ID, Source: gen.DataNeedSource(n.Source), What: n.What, Why: n.Why,
		Unlocks: append([]string{}, n.Unlocks...), Reach: gen.NeedReach{Rows: n.Rows}, Status: gen.DataNeedStatus(n.Status),
		Effect: gen.NeedEffect{Measured: n.Effect.Measured}}
	if n.Effect.Text != "" {
		out.Effect.Text = &n.Effect.Text
	}
	if n.Effect.Measured {
		out.Effect.Rows = &n.Effect.Rows
	}
	if sg := n.Suggested; sg != nil {
		out.Suggested = &gen.NeedSuggestion{Column: sg.Column, Type: sg.Type, Personal: sg.Personal}
	}
	if r := n.Request; r != nil {
		out.Request = &gen.NeedRequest{Channel: gen.NeedRequestChannel(r.Channel), Status: gen.NeedRequestStatus(r.Status), SentAt: r.SentAt}
		if r.UpdatedBy != "" {
			out.Request.UpdatedBy = &r.UpdatedBy
		}
		if r.Channel == need.ChannelHandOff {
			file := need.RequestFileKey(datasetID, n.ID)
			out.Request.File = &file
		}
	}
	if n.Status != need.StatusDelivered {
		text := need.BuildRequestText(n, datasetID, "/data/"+datasetID)
		out.RequestText = &text
	}
	return out
}

func mapNeedError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, need.ErrBadNeedReview), errors.Is(err, need.ErrBadRequest):
		body.Code = "invalid_request"
		return http.StatusBadRequest, body, true
	case errors.Is(err, ErrOwnerUnreachable):
		body.Code = "owner_unreachable"
		return http.StatusBadGateway, body, true
	case errors.Is(err, need.ErrNeedNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	}
	return 0, body, false
}

func (s *Server) describeTopNeed(ctx context.Context, id string) []string {
	d, needs, err := s.findNeeds(ctx, id)
	if err != nil {
		return nil
	}
	var out []string
	if i := slices.IndexFunc(needs, func(n need.Need) bool { return n.Source != need.SourceProposed }); i >= 0 && needs[i].Status != need.StatusDelivered {
		out = append(out, need.DescribeTop(needs[i]))
	}
	if line, ok := s.describeReach(ctx, d); ok {
		out = append(out, line)
	}
	return out
}

func (s *Server) describeReach(ctx context.Context, d dataset.Dataset) (string, bool) {
	if len(d.Schema.Personal) == 0 || s.deps.Profiles == nil {
		return "", false
	}
	cols, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
	if err != nil {
		return "", false
	}
	var in []need.Column
	for _, f := range d.Schema.Personal {
		if i := slices.IndexFunc(cols, func(c dataset.ColumnProfile) bool { return c.Name == f.Column }); i >= 0 {
			in = append(in, need.Column{Name: f.Column, Empty: cols[i].NullCount, Kind: f.Kind})
		}
	}
	return need.DescribeReach(in, d.RowCount, d.Schema.Status == dataset.SchemaConfirmed)
}
