package api

import (
	"context"
	"fmt"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	defaultProductPage = 50
	maxProductPage     = 200
)

var (
	productSorts   = []string{"units", "revenue", "reviews", "score", "no_review", "completeness"}
	productFilters = []string{"all", "no_review", "low_score", "few_photos", "incomplete"}
)

type productFilter = struct {
	Count  int64  `json:"count"`
	Filter string `json:"filter"`
}

func readProductQuery(p gen.ListDatasetProductsParams) (home.ProductQuery, error) {
	pq := home.ProductQuery{Sort: "units", Filter: "all", Limit: defaultProductPage}
	if p.Sort != nil {
		pq.Sort = *p.Sort
	}
	if p.Filter != nil {
		pq.Filter = *p.Filter
	}
	if p.Q != nil {
		pq.Search = *p.Q
	}
	if p.Limit != nil {
		pq.Limit = *p.Limit
	}
	if p.Offset != nil {
		pq.Offset = *p.Offset
	}
	switch {
	case !slices.Contains(productSorts, pq.Sort):
		return pq, &dataset.FieldError{Field: "sort", Reason: "must be one of units, revenue, reviews, score, no_review, completeness"}
	case !slices.Contains(productFilters, pq.Filter):
		return pq, &dataset.FieldError{Field: "filter", Reason: "must be one of all, no_review, low_score, few_photos, incomplete"}
	case pq.Limit < 1 || pq.Limit > maxProductPage:
		return pq, &dataset.FieldError{Field: "limit", Reason: "must be from 1 to 200"}
	case pq.Offset < 0 || len(pq.Search) > 100:
		return pq, &dataset.FieldError{Field: "offset", Reason: "must be 0 or more, with a search of at most 100 characters"}
	}
	return pq, nil
}

func (s *Server) ListDatasetProducts(ctx context.Context, req gen.ListDatasetProductsRequestObject) (gen.ListDatasetProductsResponseObject, error) {
	pq, err := readProductQuery(req.Params)
	if err != nil {
		return nil, err
	}
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.DatasetProducts{Id: f.ID, State: home.StateUnavailable, Filters: []productFilter{}, Rows: []gen.ProductRow{}, Limit: pq.Limit, Offset: pq.Offset}
	if _, ok := home.PlanRollup(f); !ok {
		out.Reason = optional("No table in this family lists products or items on order lines, so there is no product summary.")
		return gen.ListDatasetProducts200JSONResponse(out), nil
	}
	r, err := s.refreshRollup(ctx, f)
	if err != nil {
		return nil, err
	}
	out.State = home.StateBuilding
	if r == nil || r.Table == "" {
		return gen.ListDatasetProducts200JSONResponse(out), nil
	}
	out.State, out.BuiltAt, out.Versions, pq.Named = r.Status, parseBuiltAt(r.BuiltAt), &r.Versions, r.Named
	out.Filters = append(out.Filters, productFilter{Filter: "all", Count: r.Rows})
	for _, name := range productFilters[1:] {
		out.Filters = append(out.Filters, productFilter{Filter: name, Count: r.Filters[name]})
	}
	preds, err := s.readPredictions(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	if out.Rows, out.Total, err = s.readProductPage(ctx, r.Table, preds[home.OutcomeLowScore].ProductTable, pq); err != nil {
		return nil, err
	}
	if len(out.Rows) == 0 && pq.Search == "" {
		out.Total = out.Filters[slices.Index(productFilters, pq.Filter)].Count
	}
	if err := s.pinProducts(ctx, f, r, &out); err != nil {
		return nil, err
	}
	return gen.ListDatasetProducts200JSONResponse(out), nil
}

func (s *Server) readProductPage(ctx context.Context, table, riskTable string, pq home.ProductQuery) ([]gen.ProductRow, int64, error) {
	sql, params := home.ProductsSQL(table, riskTable, pq)
	raw, err := s.deps.Readouts.Queries.RunQuery(ctx, sql, params)
	if err != nil {
		return nil, 0, fmt.Errorf("products of %s: %w: %w", table, dataset.ErrQueryFailed, err)
	}
	rows := make([][]string, 0, len(raw))
	for _, r := range raw {
		rows = append(rows, r)
	}
	products, total, err := home.ReadProducts(rows)
	if err != nil {
		return nil, 0, err
	}
	out := make([]gen.ProductRow, 0, len(products))
	for i := range products {
		p := &products[i]
		row := gen.ProductRow{Product: p.Product, Category: optional(p.Category), Name: optional(p.Name), Units: p.Units, Orders: p.Orders, Buyers: p.Buyers, Revenue: p.Revenue,
			Reviews: p.Reviews, Score: p.Score, NoReviewBuyers: p.NoReviewBuyer, Photos: p.Photos, Completeness: p.Completeness, Flags: p.Flags, Risk: p.Risk}
		if label, id, ok := home.NextFor(*p); ok {
			row.Next = &struct {
				ActionId string `json:"actionId"` //nolint:revive // the generated struct names the field
				Label    string `json:"label"`
			}{id, label}
		}
		out = append(out, row)
	}
	return out, total, nil
}
