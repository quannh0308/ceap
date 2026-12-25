package modelrecipe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

// Approval states of a SageMaker model package, as SageMaker names them.
const (
	Approved        = "Approved"
	Rejected        = "Rejected"
	PendingApproval = "PendingManualApproval"
	// approvalMark starts every approval description the registry sync writes, with the state it set, so a later
	// check tells a change it made from one made in the console.
	approvalMark = "ceap set "
	// maxGroupName is SageMaker's limit on a model package group name.
	maxGroupName = 63
	// versionProperty is the customer metadata key that ties a package to its CEAP model version.
	versionProperty = "ceapModelVersion"
	recipeProperty  = "ceapRecipeId"
	// DriftKeepDays is how long a revert stays on the Quality tab after the last check that found one.
	DriftKeepDays = 7
)

// PackageGroupName is the model package group of one recipe: ceap-<stage>-<recipeId>, cut with a hash of the id when
// SageMaker's 63-character limit would be passed, so two long ids never share a group.
func PackageGroupName(stage, recipeID string) string {
	name := fmt.Sprintf("ceap-%s-%s", stage, recipeID)
	if len(name) <= maxGroupName {
		return name
	}
	sum := sha256.Sum256([]byte(recipeID))
	tail := "-" + hex.EncodeToString(sum[:])[:8]
	return strings.TrimRight(name[:maxGroupName-len(tail)], "-") + tail
}

// ErrArchiveUnreadable is a package SageMaker would not make because it cannot read the version's model archive, as
// when the archive was deleted after its job.
var ErrArchiveUnreadable = errors.New("the model archive cannot be read")

// Package is one model package as the registry sync reads it.
type Package struct {
	Arn          string
	Version      int
	Status       string
	Description  string
	ModifiedAt   time.Time
	ModelDataURL string
}

// PackageSpec is what a new package of one model version holds.
type PackageSpec struct {
	Group        string
	RecipeID     string
	Version      int
	Image        string
	ModelDataURL string
	Status       string
	Description  string
}

// Packages is the part of SageMaker's model registry the sync uses.
type Packages interface {
	EnsureGroup(ctx context.Context, name, recipeID string) error
	ListGroups(ctx context.Context, prefix string) ([]string, error)
	GroupRecipe(ctx context.Context, name string) (string, error)
	List(ctx context.Context, group string) ([]Package, error)
	Create(ctx context.Context, p PackageSpec) (string, error)
	SetApproval(ctx context.Context, arn, status, description string) error
}

// SyncReport is what one sync of one recipe found and did.
type SyncReport struct {
	RecipeID string   `json:"recipeId"`
	Group    string   `json:"group"`
	Champion int      `json:"champion"`
	Created  []int    `json:"created"`
	Moved    []int    `json:"moved"`
	Reverted []int    `json:"reverted"`
	Linked   []int    `json:"linked"`
	Skipped  []string `json:"skipped"`
}

// Registry mirrors CEAP's model versions into SageMaker model packages. MODEL# and LIVE are the truth: it is the only
// writer of package approval, and it sets back any approval changed anywhere else.
type Registry struct {
	Store    *Store
	Packages Packages
	// Jobs reads a training job's model archive and image, for a version that records only its job.
	Jobs  TrainingJobs
	Stage string
	Now   func() time.Time
}

// TrainingJobs reads what a finished SageMaker training job made.
type TrainingJobs interface {
	TrainingJob(ctx context.Context, arn string) (modelDataURL, image string, err error)
}

// withJobOutputs fills a SageMaker version's model archive and image from its training job when its record names
// only the job, as a version a judge step picked does.
func (g *Registry) withJobOutputs(ctx context.Context, m *Model) error {
	if m.Backend != "sagemaker" || m.JobArn == "" || g.Jobs == nil {
		return nil
	}
	if _, reason := packaged(m); reason == "" {
		return nil
	}
	url, image, err := g.Jobs.TrainingJob(ctx, m.JobArn)
	if err != nil {
		return fmt.Errorf("read the training job of version %d: %w", m.Version, err)
	}
	if url != "" && !slices.ContainsFunc(m.Artifacts, func(a string) bool { return strings.HasSuffix(a, "model.tar.gz") }) {
		m.Artifacts = append(slices.Clone(m.Artifacts), url)
	}
	if m.ImageDigest == "" {
		m.ImageDigest = image
	}
	return nil
}

// desiredApproval is the approval a version's package must hold: the live champion is approved, a version that failed
// its gate is rejected, and every other version waits.
func desiredApproval(m *Model, champion int) string {
	switch {
	case m.Version == champion:
		return Approved
	case !m.Passed:
		return Rejected
	default:
		return PendingApproval
	}
}

func approvalWords(status string, m *Model, champion int) string {
	switch status {
	case Approved:
		return fmt.Sprintf("%s%s: version %d is the live model in CEAP.", approvalMark, status, m.Version)
	case Rejected:
		return fmt.Sprintf("%s%s: version %d did not pass its gate in CEAP.", approvalMark, status, m.Version)
	}
	if champion == 0 {
		return fmt.Sprintf("%s%s: no version of this recipe is live in CEAP.", approvalMark, status)
	}
	return fmt.Sprintf("%s%s: version %d passed its gate; version %d is live in CEAP.", approvalMark, status, m.Version, champion)
}

// setByCEAP is the state the sync wrote in a package's approval description, or "" when the sync never wrote it.
func setByCEAP(description string) string {
	rest, ok := strings.CutPrefix(description, approvalMark)
	if !ok {
		return ""
	}
	state, _, _ := strings.Cut(rest, ":")
	return state
}

// ApprovalMark is the state an approval description says the sync set, for a store that keeps only a short value
// (SageMaker metadata takes letters, digits and a few signs).
func ApprovalMark(description string) string { return setByCEAP(description) }

// MarkedDescription reads such a stored state back as the sync's own description, "" when none was stored.
func MarkedDescription(state string) string {
	if state == "" {
		return ""
	}
	return approvalMark + state + ":"
}

// packaged is whether a version is served by SageMaker, so it has a package: a SageMaker version with a model archive
// and the image that serves it. The reason says why a version has none.
func packaged(m *Model) (dataURL, reason string) {
	if m.Backend != "sagemaker" {
		return "", ""
	}
	i := slices.IndexFunc(m.Artifacts, func(a string) bool { return strings.HasSuffix(a, "model.tar.gz") })
	switch {
	case i < 0:
		return "", fmt.Sprintf("version %d records no model archive, so it has no package", m.Version)
	case m.ImageDigest == "":
		return "", fmt.Sprintf("version %d records no serving image, so it has no package", m.Version)
	}
	return m.Artifacts[i], ""
}

// Sync makes the packages of one recipe follow CEAP: a package for every SageMaker-served version, the champion
// approved and every other one not. A package whose approval differs from the one the sync last set was changed
// elsewhere: it is set back, and the revert is recorded on the family's Quality tab.
func (g *Registry) Sync(ctx context.Context, recipeID string) (SyncReport, error) {
	rep := SyncReport{RecipeID: recipeID, Group: PackageGroupName(g.Stage, recipeID), Created: []int{}, Moved: []int{}, Reverted: []int{}, Linked: []int{}, Skipped: []string{}}
	models, err := g.Store.Models(ctx, recipeID)
	if err != nil {
		return rep, err
	}
	live, err := g.Store.GetLive(ctx, recipeID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return rep, err
	}
	rep.Champion = live.Champion.Version
	for i := range models {
		if err := g.withJobOutputs(ctx, &models[i]); err != nil {
			return rep, err
		}
	}
	serving := servingModels(models, &rep)
	if len(serving) == 0 {
		return rep, nil
	}
	if err := g.Packages.EnsureGroup(ctx, rep.Group, recipeID); err != nil {
		return rep, err
	}
	found, err := g.Packages.List(ctx, rep.Group)
	if err != nil {
		return rep, err
	}
	reverts, err := g.syncVersions(ctx, &rep, serving, found)
	return rep, errors.Join(err, g.recordDrift(ctx, models, recipeID, reverts))
}

// syncVersions syncs each serving version and links it to its package. The first failed sync stops the rest; a failed
// link is reported and the next version still syncs.
func (g *Registry) syncVersions(ctx context.Context, rep *SyncReport, serving []*Model, found []Package) (reverts []string, err error) {
	var unlinked []error
	for _, m := range serving {
		line, arn, err := g.syncVersion(ctx, rep, m, found)
		if err != nil {
			return reverts, errors.Join(append(unlinked, err)...)
		}
		if line != "" {
			reverts = append(reverts, line)
		}
		if err := g.link(ctx, rep, m, arn); err != nil {
			unlinked = append(unlinked, err)
		}
	}
	return reverts, errors.Join(unlinked...)
}

// servingModels are the versions SageMaker serves; every other SageMaker version is listed as skipped with why.
func servingModels(models []Model, rep *SyncReport) []*Model {
	var serving []*Model
	for i := range models {
		if _, reason := packaged(&models[i]); reason != "" {
			rep.Skipped = append(rep.Skipped, reason)
		} else if models[i].Backend == "sagemaker" {
			serving = append(serving, &models[i])
		}
	}
	return serving
}

// syncVersion makes one version's package follow CEAP and returns the revert line, if any, and the package's ARN.
func (g *Registry) syncVersion(ctx context.Context, rep *SyncReport, m *Model, found []Package) (line, arn string, err error) {
	want := desiredApproval(m, rep.Champion)
	words := approvalWords(want, m, rep.Champion)
	i := slices.IndexFunc(found, func(p Package) bool { return p.Version == m.Version })
	if i < 0 {
		url, _ := packaged(m)
		arn, err = g.Packages.Create(ctx, PackageSpec{Group: rep.Group, RecipeID: rep.RecipeID, Version: m.Version, Image: m.ImageDigest, ModelDataURL: url, Status: want, Description: words})
		if errors.Is(err, ErrArchiveUnreadable) {
			rep.Skipped = append(rep.Skipped, fmt.Sprintf("version %d's model archive cannot be read (%s), so it has no package", m.Version, url))
			return "", "", nil
		}
		if err != nil {
			return "", "", err
		}
		rep.Created = append(rep.Created, m.Version)
		return "", arn, nil
	}
	p := &found[i]
	if p.Status == want && setByCEAP(p.Description) == want {
		return "", p.Arn, nil
	}
	ours := setByCEAP(p.Description)
	if err := g.Packages.SetApproval(ctx, p.Arn, want, words); err != nil {
		return "", "", err
	}
	if ours == "" || ours == p.Status {
		rep.Moved = append(rep.Moved, m.Version)
		return "", p.Arn, nil
	}
	rep.Reverted = append(rep.Reverted, m.Version)
	when := ""
	if !p.ModifiedAt.IsZero() {
		when = " on " + p.ModifiedAt.UTC().Format("2 Jan 2006 at 15:04 UTC")
	}
	_, why, _ := strings.Cut(words, ": ")
	return fmt.Sprintf("The SageMaker package of model version %d was set to %s outside CEAP%s. CEAP set it back to %s: %s",
		m.Version, p.Status, when, want, why), p.Arn, nil
}

// link records a version's package on its MODEL# record once, so the version names its package.
func (g *Registry) link(ctx context.Context, rep *SyncReport, m *Model, arn string) error {
	if arn == "" || m.PackageArn == arn {
		return nil
	}
	if err := g.Store.SetPackageArn(ctx, rep.RecipeID, m.Version, arn); err != nil {
		return fmt.Errorf("link version %d to its package: %w", m.Version, err)
	}
	m.PackageArn = arn
	rep.Linked = append(rep.Linked, m.Version)
	return nil
}

// SetPackageArn records the model package of one stored version. It is the one field a stored version gains after it
// is written, and only the registry sync sets it; a version that names another package keeps it.
func (s *Store) SetPackageArn(ctx context.Context, recipeID string, version int, arn string) error {
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(RecipePrefix+recipeID, modelKey(version)),
		UpdateExpression:          aws.String("SET packageArn = :a"),
		ConditionExpression:       aws.String("attribute_exists(sk) AND (attribute_not_exists(packageArn) OR packageArn = :a)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":a": &types.AttributeValueMemberS{Value: arn}}})
	return err
}

// recordDrift keeps the reverts of one recipe on its family's Quality tab, and clears the record a week after the last
// check that found one.
func (g *Registry) recordDrift(ctx context.Context, models []Model, recipeID string, reverts []string) error {
	family, err := g.family(ctx, models, recipeID)
	if err != nil || family == "" {
		return err
	}
	id := "registry-" + recipeID
	now := g.Now().UTC()
	if len(reverts) > 0 {
		return g.Store.PutPageCheck(ctx, family, PageCheck{RecipeID: id, Title: "Model registry", Hits: reverts, At: now, Kind: "surface"})
	}
	checks, err := g.Store.PageChecks(ctx, family)
	if err != nil {
		return err
	}
	for _, c := range checks {
		if c.RecipeID == id && len(c.Hits) > 0 && now.Sub(c.At) > DriftKeepDays*24*time.Hour {
			return g.Store.DeletePageCheck(ctx, family, id)
		}
	}
	return nil
}

func (g *Registry) family(ctx context.Context, models []Model, recipeID string) (string, error) {
	if len(models) == 0 {
		return "", nil
	}
	v, err := g.Store.GetVersion(ctx, recipeID, models[len(models)-1].RecipeVersion)
	if err != nil {
		return "", err
	}
	r, err := v.Recipe()
	return r.Family, err
}

// SyncAll is the daily check: every recipe with a package group of this stage is synced again, so a console change
// made since the last move is set back.
func (g *Registry) SyncAll(ctx context.Context) ([]SyncReport, error) {
	groups, err := g.Packages.ListGroups(ctx, fmt.Sprintf("ceap-%s-", g.Stage))
	if err != nil {
		return nil, err
	}
	out := []SyncReport{}
	var errs []error
	for _, name := range groups {
		rid, err := g.Packages.GroupRecipe(ctx, name)
		if err != nil || rid == "" {
			errs = append(errs, fmt.Errorf("group %s names no recipe: %w", name, err))
			continue
		}
		rep, err := g.Sync(ctx, rid)
		if err != nil {
			errs = append(errs, fmt.Errorf("sync %s: %w", rid, err))
		}
		out = append(out, rep)
	}
	return out, errors.Join(errs...)
}

// SyncRequest is the registry sync's input: a recipe after a move, or the daily check.
type SyncRequest struct {
	RecipeID string `json:"recipeId,omitempty"`
	Move     string `json:"move,omitempty"`
	Check    string `json:"check,omitempty"`
}

// Invoker starts a Lambda function; *lambda.Client is one.
type Invoker interface {
	Invoke(ctx context.Context, in *lambda.InvokeInput, opts ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

// SyncAfterMove is the post-move hook that asks the registry sync to follow a move, without waiting for it. No
// function name gives a hook that does nothing, as in a stage without the sync.
func SyncAfterMove(inv Invoker, function string) PostMoveHook {
	return func(ctx context.Context, recipeID string, rec MoveRecord) error {
		if function == "" || inv == nil {
			return nil
		}
		body, err := json.Marshal(SyncRequest{RecipeID: recipeID, Move: rec.SK})
		if err != nil {
			return err
		}
		_, err = inv.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(function), InvocationType: lambdatypes.InvocationTypeEvent, Payload: body})
		return err
	}
}

// PackageVersion reads the CEAP model version a package's metadata names, or 0.
func PackageVersion(meta map[string]string) int {
	n, _ := strconv.Atoi(meta[versionProperty])
	return n
}

// PackageMetadata is the customer metadata the sync writes on a package.
func PackageMetadata(recipeID string, version int) map[string]string {
	return map[string]string{versionProperty: strconv.Itoa(version), recipeProperty: recipeID}
}
