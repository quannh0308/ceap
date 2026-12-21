package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
)

type Scanner interface {
	Scan(ctx context.Context, in *dynamodb.ScanInput, opts ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type Flows interface {
	ListExecutions(ctx context.Context, in *sfn.ListExecutionsInput, opts ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error)
	DescribeExecution(ctx context.Context, in *sfn.DescribeExecutionInput, opts ...func(*sfn.Options)) (*sfn.DescribeExecutionOutput, error)
}

// Reader reads every model shape that runs on a stage today.
type Reader struct {
	DB        Scanner
	Flows     Flows
	Table     string
	LearnFlow string
	MaxLearns int
}

// Left is a model the migration does not write a recipe for, with the reason.
type Left struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Inventory is every entry to migrate and every model left out.
type Inventory struct {
	Entries []Entry `json:"entries"`
	Left    []Left  `json:"left"`
}

type learnInput struct {
	Dataset string          `json:"dataset"`
	Kind    string          `json:"kind"`
	Mode    string          `json:"mode"`
	Name    string          `json:"name"`
	Spec    json.RawMessage `json:"spec"`
	Plan    json.RawMessage `json:"plan"`
}

// Read builds the inventory: brain column outcomes and shop plans from the input of their newest learn run, programs
// from the program store, and finders from their newest runs.
func (r *Reader) Read(ctx context.Context) (Inventory, error) {
	var inv Inventory
	learns, err := r.latestLearns(ctx)
	if err != nil {
		return inv, err
	}
	for _, l := range learns {
		entries, err := r.learnEntries(ctx, l)
		if err != nil {
			return inv, err
		}
		inv.Entries = append(inv.Entries, entries...)
	}
	programs, err := r.programEntries(ctx)
	if err != nil {
		return inv, err
	}
	inv.Entries = append(inv.Entries, programs...)
	finders, err := r.finderEntries(ctx)
	if err != nil {
		return inv, err
	}
	inv.Entries = append(inv.Entries, finders...)
	inv.Left, err = r.leftModels(ctx, inv.Entries)
	slices.SortFunc(inv.Entries, func(a, b Entry) int { return cmp.Compare(a.RecipeID, b.RecipeID) })
	return inv, err
}

func (r *Reader) latestLearns(ctx context.Context) ([]learnInput, error) {
	in := &sfn.ListExecutionsInput{StateMachineArn: aws.String(r.LearnFlow), MaxResults: 100}
	seen := map[string]bool{}
	var out []learnInput
	for read := 0; read < r.MaxLearns; {
		page, err := r.Flows.ListExecutions(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list the learn runs: %w", err)
		}
		read += len(page.Executions)
		learns, err := r.readLearns(ctx, page.Executions)
		if err != nil {
			return nil, err
		}
		for _, l := range learns {
			if k := l.Dataset + "|" + l.Kind + "|" + l.Name; !seen[k] {
				seen[k] = true
				out = append(out, l)
			}
		}
		if page.NextToken == nil {
			break
		}
		in.NextToken = page.NextToken
	}
	return out, nil
}

func (r *Reader) readLearns(ctx context.Context, executions []sfntypes.ExecutionListItem) ([]learnInput, error) {
	var out []learnInput
	for i := range executions {
		e := &executions[i]
		if e.Status != sfntypes.ExecutionStatusSucceeded {
			continue
		}
		d, err := r.Flows.DescribeExecution(ctx, &sfn.DescribeExecutionInput{ExecutionArn: e.ExecutionArn})
		if err != nil {
			return nil, fmt.Errorf("read learn run %s: %w", aws.ToString(e.Name), err)
		}
		var l learnInput
		if err := json.Unmarshal([]byte(aws.ToString(d.Input)), &l); err != nil {
			return nil, fmt.Errorf("decode learn run %s: %w", aws.ToString(e.Name), err)
		}
		out = append(out, l)
	}
	return out, nil
}

func (r *Reader) learnEntries(ctx context.Context, l learnInput) ([]Entry, error) {
	switch l.Kind {
	case brain.KindOutcome:
		var s brain.Spec
		if err := json.Unmarshal(l.Spec, &s); err != nil {
			return nil, fmt.Errorf("decode the spec of %s: %w", l.Name, err)
		}
		c, err := r.outcomeChampion(ctx, s.Dataset, s.Name)
		if err != nil {
			return nil, err
		}
		return []Entry{ColumnEntry(s, c, l.Mode != brain.ModeFull)}, nil
	case brain.KindShop:
		var p brain.Plan
		if err := json.Unmarshal(l.Plan, &p); err != nil {
			return nil, fmt.Errorf("decode the plan of %s: %w", l.Dataset, err)
		}
		var out []Entry
		for i := range p.Outcomes {
			o := p.Outcomes[i]
			c, old, err := r.pointerChampion(ctx, o.Name+"@"+p.Dataset)
			if err != nil {
				return nil, err
			}
			e := PlanEntry(p, o, c)
			e.OldItem = old
			out = append(out, e)
		}
		return out, nil
	}
	return nil, nil
}

func (r *Reader) get(ctx context.Context, pk, sk string) (map[string]types.AttributeValue, error) {
	out, err := r.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(r.Table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}})
	if err != nil {
		return nil, fmt.Errorf("get %s/%s: %w", pk, sk, err)
	}
	return out.Item, nil
}

func (r *Reader) outcomeChampion(ctx context.Context, dataset, name string) (*Champion, error) {
	it, err := r.get(ctx, "BRAIN#"+dataset, "OUTCOME#"+name)
	if err != nil || it == nil {
		return nil, err
	}
	var body struct {
		Champion *struct {
			ModelURI   string    `json:"modelUri"`
			PromotedAt time.Time `json:"promotedAt"`
		} `json:"champion"`
	}
	if err := json.Unmarshal([]byte(str(it["body"])), &body); err != nil {
		return nil, fmt.Errorf("decode outcome %s of %s: %w", name, dataset, err)
	}
	if body.Champion == nil || body.Champion.ModelURI == "" {
		return nil, nil
	}
	return &Champion{Version: 1, URI: body.Champion.ModelURI, At: body.Champion.PromotedAt, Passed: true, Champion: true}, nil
}

// pointerChampion reads a MODEL#<ref> champion item and its version, or the newest version when no champion holds.
func (r *Reader) pointerChampion(ctx context.Context, ref string) (*Champion, map[string]types.AttributeValue, error) {
	pointer, err := r.get(ctx, "MODEL#"+ref, "CHAMPION")
	if err != nil {
		return nil, nil, err
	}
	version, champion := 0, pointer != nil
	if champion {
		version, _ = strconv.Atoi(str(pointer["version"]))
	} else {
		out, err := r.DB.Query(ctx, &dynamodb.QueryInput{TableName: aws.String(r.Table), KeyConditionExpression: aws.String("pk = :p AND begins_with(sk, :s)"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: "MODEL#" + ref}, ":s": &types.AttributeValueMemberS{Value: "VERSION#"}},
			ScanIndexForward:          aws.Bool(false), Limit: aws.Int32(1), ConsistentRead: aws.Bool(true)})
		if err != nil {
			return nil, nil, fmt.Errorf("query the versions of %s: %w", ref, err)
		}
		if len(out.Items) == 0 {
			return nil, nil, nil
		}
		version, _ = strconv.Atoi(str(out.Items[0]["version"]))
	}
	v, err := r.get(ctx, "MODEL#"+ref, fmt.Sprintf("VERSION#%06d", version))
	if err != nil {
		return nil, nil, err
	}
	at, _ := time.Parse(time.RFC3339, str(v["trainedAt"]))
	c := &Champion{Ref: ref, Version: version, URI: str(v["artifactUri"]), At: at, Passed: champion, Champion: champion}
	return c, pointer, nil
}

func (r *Reader) scan(ctx context.Context, filter string, values map[string]types.AttributeValue) ([]map[string]types.AttributeValue, error) {
	in := &dynamodb.ScanInput{TableName: aws.String(r.Table), FilterExpression: aws.String(filter), ExpressionAttributeValues: values}
	var out []map[string]types.AttributeValue
	for {
		page, err := r.DB.Scan(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", filter, err)
		}
		out = append(out, page.Items...)
		if page.LastEvaluatedKey == nil {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

func prefixValues(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: pk}, ":s": &types.AttributeValueMemberS{Value: sk}}
}

func (r *Reader) programEntries(ctx context.Context) ([]Entry, error) {
	items, err := r.scan(ctx, "begins_with(pk, :p) AND begins_with(sk, :s)", prefixValues("PROGRAM#", "VERSION#"))
	if err != nil {
		return nil, err
	}
	newest := map[string]map[string]types.AttributeValue{}
	for _, it := range items {
		pk := str(it["pk"])
		if old, ok := newest[pk]; !ok || str(it["sk"]) > str(old["sk"]) {
			newest[pk] = it
		}
	}
	var out []Entry
	for _, pk := range slices.Sorted(slices.Values(mapKeys(newest))) {
		it := newest[pk]
		if strings.HasPrefix(str(it["createdBy"]), "recipe ") {
			continue
		}
		e, err := r.programEntry(ctx, pk, it)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func (r *Reader) programEntry(ctx context.Context, pk string, it map[string]types.AttributeValue) (Entry, error) {
	b, problems := program.ParseBundle([]byte(str(it["specYaml"])), []byte(str(it["gapsSql"])))
	if len(problems) > 0 {
		return Entry{}, fmt.Errorf("read %s: %s %s", pk, problems[0].Path, problems[0].Message)
	}
	var c *Champion
	var old map[string]types.AttributeValue
	if b.Spec.Rank != nil && b.Spec.Rank.Model != "" {
		var err error
		if c, old, err = r.pointerChampion(ctx, b.Spec.Rank.Model); err != nil {
			return Entry{}, err
		}
	}
	e := ProgramEntry(b.Spec, c)
	e.OldItem = old
	return e, nil
}

func (r *Reader) finderEntries(ctx context.Context) ([]Entry, error) {
	items, err := r.scan(ctx, "begins_with(pk, :p) AND begins_with(sk, :s)", prefixValues("MODELRUN#", "VERSION#"))
	if err != nil {
		return nil, err
	}
	runs := map[string]FinderRun{}
	newestVersion := map[string]int{}
	for _, it := range items {
		run, err := finderRunOf(it)
		if err != nil {
			return nil, err
		}
		newestVersion[run.Dataset] = max(newestVersion[run.Dataset], run.Version)
		if _, ok := finderPurposes[run.Finder]; !ok {
			continue
		}
		k := run.Dataset + "|" + run.Finder
		if old, ok := runs[k]; !ok || newerRun(&run, &old) {
			runs[k] = run
		}
	}
	var out []Entry
	for _, k := range slices.Sorted(slices.Values(mapKeys(runs))) {
		run := runs[k]
		if run.Version == newestVersion[run.Dataset] && run.State == "succeeded" {
			out = append(out, FinderEntry(run))
		}
	}
	return out, nil
}

func newerRun(a, b *FinderRun) bool {
	return a.Version > b.Version || (a.Version == b.Version && a.At.After(b.At))
}

func finderRunOf(it map[string]types.AttributeValue) (FinderRun, error) {
	var f struct {
		FinderRun
		Judge *struct {
			Passed *bool `json:"passed"`
		} `json:"judge"`
	}
	if err := json.Unmarshal([]byte(str(it["body"])), &f); err != nil {
		return FinderRun{}, fmt.Errorf("decode %s: %w", str(it["sk"]), err)
	}
	run := f.FinderRun
	run.SK = str(it["sk"])
	if f.Judge != nil {
		run.Passed = f.Judge.Passed
	}
	return run, nil
}

// leftModels names every model item the migration covers no recipe for, so the report says why.
func (r *Reader) leftModels(ctx context.Context, entries []Entry) ([]Left, error) {
	items, err := r.scan(ctx, "begins_with(pk, :p) AND sk = :s", prefixValues("MODEL#", "OWNER"))
	if err != nil {
		return nil, err
	}
	covered := map[string]bool{}
	for i := range entries {
		e := &entries[i]
		if e.Model != nil && e.Model.Ref != "" {
			covered[e.Model.Ref] = true
		}
		if e.Shape == ShapePlan {
			covered[e.From[len("MODEL#"):]] = true
		}
	}
	var out []Left
	for _, it := range items {
		name := strings.TrimPrefix(str(it["pk"]), "MODEL#")
		if covered[name] {
			continue
		}
		reason, err := r.whyLeft(ctx, name)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			out = append(out, Left{Name: name, Reason: reason})
		}
	}
	slices.SortFunc(out, func(a, b Left) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (r *Reader) whyLeft(ctx context.Context, name string) (string, error) {
	out, err := r.DB.Query(ctx, &dynamodb.QueryInput{TableName: aws.String(r.Table), KeyConditionExpression: aws.String("pk = :p"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: "MODEL#" + name}}, ConsistentRead: aws.Bool(true)})
	if err != nil {
		return "", fmt.Errorf("query model %s: %w", name, err)
	}
	var versions []string
	for _, it := range out.Items {
		sk := str(it["sk"])
		switch {
		case sk == "CHAMPION" && it["recipeCopy"] != nil:
			return "", nil
		case strings.HasPrefix(sk, "VERSION#"):
			versions = append(versions, fmt.Sprintf("version %s (%s, program %s)", str(it["version"]), str(it["status"]), cmp.Or(str(it["program"]), "none")))
		}
	}
	if len(versions) == 0 {
		return "an owner item with no trained version and no program on this stage", nil
	}
	return "a program model whose program is not installed on this stage: " + strings.Join(versions, "; "), nil
}

func mapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
