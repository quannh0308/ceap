package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

const (
	ManifestFile       = "app.yaml"
	Contract           = 1
	ContractBlocks     = 2
	RuntimeDeclarative = "declarative"
	RuntimeLambda      = "lambda"
	RuntimeExternal    = "external"
	RuntimeGlue        = "glue"
	// RuntimeSageMaker fills the train block with the app's own training image; RuntimeSageMakerEndpoint fills the
	// score block with an endpoint in the same account.
	RuntimeSageMaker         = "sagemaker"
	RuntimeSageMakerEndpoint = "sagemaker-endpoint"
	StageFeatures            = "features"
	StageModel               = "model"
	OutputTrees              = "trees"
	OutputScores             = "scores"
	maxRowsPerSecond         = 1_000_000
	ConnectorIndex           = "index"
	ConnectorLogs            = "logs"
	VectorsOwn               = "own"
	maxSummary               = 200
	maxCostPerCallUSD        = 1
)

var (
	idPattern       = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)
	versionPattern  = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)
	keyPattern      = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)
	schedulePattern = regexp.MustCompile(`^(rate|cron)\([^()]{1,200}\)$`)
	hostPattern     = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	modelPattern    = regexp.MustCompile(`^[a-z0-9-]{2,30}\.[a-z0-9.-]{2,80}(:\d+)?$`)
	codeRuntimes    = []string{RuntimeLambda, RuntimeExternal}
	entryPattern    = regexp.MustCompile(`^(features|model)/[a-z][a-z0-9_]{0,39}\.py$`)
	blockEntry      = regexp.MustCompile(`^(features|score|select|send)/[a-z][a-z0-9_]{0,39}\.py$`)
	appBlocks       = []string{"features", "score", "select", "send"}
	blockPurposes   = []string{"forecast", "rank", "classify", "segment"}
	outcomeKinds    = []string{"column", "event"}
	stageReports    = map[string][]string{
		StageFeatures: {"rows", "columns"},
		StageModel:    {"auc", "calibration", "examples"},
	}
)

type Manifest struct {
	App         string       `yaml:"app"`
	Version     string       `yaml:"version"`
	Publisher   string       `yaml:"publisher"`
	Summary     string       `yaml:"summary"`
	Contract    int          `yaml:"contract"`
	Default     bool         `yaml:"default,omitempty"`
	CostPerRun  string       `yaml:"costPerRun,omitempty"`
	Provides    Provides     `yaml:"provides"`
	Config      []ConfigKey  `yaml:"config,omitempty"`
	Permissions []Permission `yaml:"permissions,omitempty"`
}

type Provides struct {
	Templates  []Template  `yaml:"templates,omitempty"`
	Channels   []Channel   `yaml:"channels,omitempty"`
	Methods    []Channel   `yaml:"methods,omitempty"`
	Connectors []Connector `yaml:"connectors,omitempty"`
	Models     []Named     `yaml:"models,omitempty"`
	Panels     []Named     `yaml:"panels,omitempty"`
	Checks     []CheckKind `yaml:"checks,omitempty"`
	Stages     []Stage     `yaml:"stages,omitempty"`
	Blocks     []BlockApp  `yaml:"blocks,omitempty"`
}

type BlockApp struct {
	Block     string          `yaml:"block"`
	Purposes  []string        `yaml:"purposes"`
	Runtime   string          `yaml:"runtime"`
	Entry     string          `yaml:"entry"`
	Cost      StageCost       `yaml:"cost"`
	SageMaker *SageMakerBlock `yaml:"sagemaker,omitempty"`
}

// SageMakerBlock is a SageMaker block app's own parts: its training image by digest, the instance type its jobs run
// on, and the endpoint a score app calls.
type SageMakerBlock struct {
	Image        string `yaml:"image,omitempty"`
	InstanceType string `yaml:"instanceType,omitempty"`
	Endpoint     string `yaml:"endpoint,omitempty"`
}

// Stage is a model stage an app may replace for one outcome: its features, or its model with its scorer.
type Stage struct {
	Stage    string    `yaml:"stage"`
	Outcomes []string  `yaml:"outcomes"`
	Runtime  string    `yaml:"runtime"`
	Entry    string    `yaml:"entry"`
	Output   string    `yaml:"output,omitempty"`
	Cost     StageCost `yaml:"cost"`
	Reports  []string  `yaml:"reports,omitempty"`
}

// StageCost sizes a slot run from the rows of its input.
type StageCost struct {
	RowsPerWorkerSecond int64 `yaml:"rowsPerWorkerSecond"`
}

type CheckKind struct {
	Kind string `yaml:"kind"`
}

type Template struct {
	Name     string             `yaml:"name"`
	Dir      string             `yaml:"dir"`
	Requires []need.Requirement `yaml:"requires,omitempty"`
}

type Channel struct {
	Kind           string     `yaml:"kind"`
	Name           string     `yaml:"name"`
	Runtime        string     `yaml:"runtime"`
	Handler        string     `yaml:"handler,omitempty"`
	Endpoint       string     `yaml:"endpoint,omitempty"`
	RateLimit      *RateLimit `yaml:"rateLimit,omitempty"`
	CostPerCallUSD float64    `yaml:"costPerCallUsd,omitempty"`
}

type RateLimit struct {
	PerSecond float64 `yaml:"perSecond"`
	Burst     int     `yaml:"burst"`
}

const (
	MaxPerSecond = 100
	MaxBurst     = 1000
)

type Connector struct {
	Name     string `yaml:"name"`
	Kind     string `yaml:"kind,omitempty"`
	Schedule string `yaml:"schedule"`
	Runtime  string `yaml:"runtime"`
	Handler  string `yaml:"handler,omitempty"`
}

type Named struct {
	Name string `yaml:"name"`
}

type ConfigKey struct {
	Key      string `yaml:"key"`
	Secret   bool   `yaml:"secret,omitempty"`
	Required bool   `yaml:"required,omitempty"`
	Default  string `yaml:"default,omitempty"`
}

type Permission struct {
	Secrets string   `yaml:"secrets,omitempty"`
	Network []string `yaml:"network,omitempty"`
	Bedrock []string `yaml:"bedrock,omitempty"`
	Vectors string   `yaml:"vectors,omitempty"`
}

func (m *Manifest) Runtime() string {
	if len(m.Provides.Stages) > 0 {
		return RuntimeGlue
	}
	for _, c := range slices.Concat(m.Provides.Channels, m.Provides.Methods) {
		return c.Runtime
	}
	for _, c := range m.Provides.Connectors {
		return c.Runtime
	}
	return RuntimeDeclarative
}

func (m *Manifest) Hosts() []string {
	var hosts []string
	for _, p := range m.Permissions {
		hosts = append(hosts, p.Network...)
	}
	return hosts
}

func (m *Manifest) BedrockModels() []string {
	var models []string
	for _, p := range m.Permissions {
		models = append(models, p.Bedrock...)
	}
	return models
}

func (m *Manifest) UsesVectors() bool {
	return slices.ContainsFunc(m.Permissions, func(p Permission) bool { return p.Vectors == VectorsOwn })
}

func (m *Manifest) ConfigDefaults() map[string]string {
	out := map[string]string{}
	for _, k := range m.Config {
		if k.Default != "" {
			out[k.Key] = k.Default
		}
	}
	return out
}

func (m *Manifest) FindConnector(name string) (Connector, bool) {
	for _, c := range m.Provides.Connectors {
		if name == "" || c.Name == name {
			return c, true
		}
	}
	return Connector{}, false
}

func (m *Manifest) Endpoint() string {
	for _, c := range slices.Concat(m.Provides.Channels, m.Provides.Methods) {
		if c.Endpoint != "" {
			return c.Endpoint
		}
	}
	return ""
}

// FindStage is the app's stage of that name, for an outcome of that kind.
func (m *Manifest) FindStage(stage, kind string) (Stage, bool) {
	for _, st := range m.Provides.Stages {
		if st.Stage == stage && slices.Contains(st.Outcomes, kind) {
			return st, true
		}
	}
	return Stage{}, false
}

func (m *Manifest) TemplateNames() []string {
	names := make([]string, 0, len(m.Provides.Templates))
	for _, t := range m.Provides.Templates {
		names = append(names, t.Name)
	}
	return names
}

func ParseManifest(raw []byte) (Manifest, []program.Problem) {
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	err := dec.Decode(&m)
	if errors.Is(err, io.EOF) {
		return m, []program.Problem{{Path: ManifestFile, Message: "is empty"}}
	}
	if err != nil {
		return m, []program.Problem{{Path: ManifestFile, Message: err.Error()}}
	}
	return m, nil
}

func MarshalManifest(m *Manifest) ([]byte, error) {
	out, err := yaml.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("marshal manifest %s: %w", m.App, err)
	}
	return out, nil
}

type checker struct{ problems []program.Problem }

func (c *checker) require(ok bool, at, message string) {
	if !ok {
		c.problems = append(c.problems, program.Problem{Path: at, Message: message})
	}
}

func ValidateManifest(m *Manifest, files fs.FS) []program.Problem {
	c := &checker{}
	c.require(idPattern.MatchString(m.App), "app", "must match "+idPattern.String())
	c.require(!strings.HasPrefix(strings.ToLower(m.App), "ceap-"), "app", "must not start with ceap-, in any case; that prefix is CEAP's own")
	c.require(versionPattern.MatchString(m.Version), "version", "must be a semantic version such as 1.2.0")
	c.require(m.Publisher != "", "publisher", "is required")
	n := utf8.RuneCountInString(m.Summary)
	c.require(n >= 1 && n <= maxSummary, "summary", fmt.Sprintf("must be 1-%d characters", maxSummary))
	c.require(m.Contract == Contract || m.Contract == ContractBlocks, "contract", fmt.Sprintf("must be %d, or %d for an app that provides blocks", Contract, ContractBlocks))
	c.require(len(m.Provides.Blocks) == 0 || m.Contract == ContractBlocks, "contract", fmt.Sprintf("an app that provides blocks uses contract %d", ContractBlocks))
	checkProvides(c, &m.Provides)
	checkTemplates(c, m.Provides.Templates, files)
	checkStages(c, m, files)
	checkBlocks(c, m, files)
	checkConfig(c, m.Config)
	checkPermissions(c, m.Permissions)
	return c.problems
}

func checkRateLimit(c *checker, at string, r *RateLimit) {
	if r == nil {
		return
	}
	c.require(r.PerSecond > 0 && r.PerSecond <= MaxPerSecond, at+".rateLimit.perSecond", fmt.Sprintf("must be above 0 and at most %d", MaxPerSecond))
	c.require(r.Burst >= 0 && r.Burst <= MaxBurst, at+".rateLimit.burst", fmt.Sprintf("must be from 0 to %d", MaxBurst))
}

func (c Catalog) FindRateLimit(appID, name string) *RateLimit {
	e, err := c.FindApp(appID)
	if err != nil {
		return nil
	}
	for _, ch := range slices.Concat(e.Manifest.Provides.Channels, e.Manifest.Provides.Methods) {
		if ch.Name == name {
			return ch.RateLimit
		}
	}
	return nil
}

func (c Catalog) FindCostPerCall(appID, name string) float64 {
	e, err := c.FindApp(appID)
	if err != nil {
		return 0
	}
	for _, ch := range e.Manifest.Provides.Methods {
		if ch.Name == name {
			return ch.CostPerCallUSD
		}
	}
	return 0
}

func checkProvides(c *checker, p *Provides) {
	total := len(p.Templates) + len(p.Channels) + len(p.Methods) + len(p.Connectors) + len(p.Models) + len(p.Panels) + len(p.Checks) + len(p.Stages) + len(p.Blocks)
	c.require(total > 0, "provides", "must list at least one template, channel, method, connector, model, panel, check, stage or block")
	for i, k := range p.Checks {
		kinds := slices.Concat(check.BuiltInKinds, check.LearnedKinds)
		c.require(slices.Contains(kinds, k.Kind), fmt.Sprintf("provides.checks[%d].kind", i), "must be one of "+strings.Join(kinds, ", "))
	}
	for i, ch := range slices.Concat(p.Channels, p.Methods) {
		at := fmt.Sprintf("provides.channels[%d]", i)
		if i >= len(p.Channels) {
			at = fmt.Sprintf("provides.methods[%d]", i-len(p.Channels))
		}
		c.require(slices.Contains(program.ActionKinds, ch.Kind), at+".kind", "must be one of the action kinds")
		c.require(idPattern.MatchString(ch.Name), at+".name", "must match "+idPattern.String())
		c.require(slices.Contains(codeRuntimes, ch.Runtime), at+".runtime", "must be lambda or external")
		c.require(ch.Runtime != RuntimeExternal || CheckEndpoint(ch.Endpoint) == nil, at+".endpoint", "must be an https URL for an external app")
		c.require(ch.Runtime == RuntimeExternal || ch.Endpoint == "", at+".endpoint", "is only for external apps")
		checkRateLimit(c, at, ch.RateLimit)
		c.require(ch.CostPerCallUSD >= 0 && ch.CostPerCallUSD <= maxCostPerCallUSD, at+".costPerCallUsd", fmt.Sprintf("must be from 0 to %d", maxCostPerCallUSD))
	}
	for i, cn := range p.Connectors {
		at := fmt.Sprintf("provides.connectors[%d]", i)
		c.require(idPattern.MatchString(cn.Name), at+".name", "must match "+idPattern.String())
		c.require(schedulePattern.MatchString(cn.Schedule), at+".schedule", "must be a rate(...) or cron(...) expression")
		c.require(cn.Runtime == RuntimeLambda, at+".runtime", "must be lambda")
		c.require(cn.Kind == "" || cn.Kind == ConnectorIndex || cn.Kind == ConnectorLogs, at+".kind", "must be empty, index or logs")
	}
}

// checkStages keeps a slot app to the features or model stage, run in Glue with no host to reach.
func checkStages(c *checker, m *Manifest, files fs.FS) {
	seen := map[string]bool{}
	for i, st := range m.Provides.Stages {
		at := fmt.Sprintf("provides.stages[%d]", i)
		reports, known := stageReports[st.Stage]
		c.require(known, at+".stage", "must be features or model")
		c.require(!seen[st.Stage], at+".stage", "must be listed once")
		seen[st.Stage] = true
		c.require(len(st.Outcomes) > 0 && !slices.ContainsFunc(st.Outcomes, func(k string) bool { return !slices.Contains(outcomeKinds, k) }), at+".outcomes", "must list column or event")
		c.require(st.Runtime == RuntimeGlue, at+".runtime", "must be glue")
		_, err := fs.Stat(files, st.Entry)
		c.require(entryPattern.MatchString(st.Entry) && strings.HasPrefix(st.Entry, st.Stage+"/") && err == nil, at+".entry", "must be a Python file in the app's "+st.Stage+" folder")
		if st.Stage == StageModel {
			c.require(st.Output == OutputTrees || st.Output == OutputScores, at+".output", "must be trees or scores")
		} else {
			c.require(st.Output == "", at+".output", "is only for the model stage")
		}
		c.require(st.Cost.RowsPerWorkerSecond > 0 && st.Cost.RowsPerWorkerSecond <= maxRowsPerSecond, at+".cost.rowsPerWorkerSecond", fmt.Sprintf("must be from 1 to %d", maxRowsPerSecond))
		c.require(!slices.ContainsFunc(st.Reports, func(r string) bool { return !slices.Contains(reports, r) }), at+".reports", "must be among "+strings.Join(reports, ", "))
	}
	if len(m.Provides.Stages) > 0 {
		c.require(len(m.Hosts()) == 0, "permissions", "a stage app has no internet access, so it may not name hosts")
		other := len(m.Provides.Templates) + len(m.Provides.Channels) + len(m.Provides.Methods) + len(m.Provides.Connectors)
		c.require(other == 0, "provides", "a stage app provides only stages")
	}
}

func checkBlocks(c *checker, m *Manifest, files fs.FS) {
	seen := map[string]bool{}
	for i, b := range m.Provides.Blocks {
		at := fmt.Sprintf("provides.blocks[%d]", i)
		c.require(slices.Contains(appBlocks, b.Block) || (b.Block == "train" && b.Runtime == RuntimeSageMaker), at+".block", "must be "+strings.Join(appBlocks, ", ")+", or train for a sagemaker app")
		c.require(!seen[b.Block], at+".block", "must be listed once")
		seen[b.Block] = true
		c.require(len(b.Purposes) > 0 && !slices.ContainsFunc(b.Purposes, func(p string) bool { return !slices.Contains(blockPurposes, p) }), at+".purposes", "must list "+strings.Join(blockPurposes, ", "))
		if b.Runtime == RuntimeSageMaker || b.Runtime == RuntimeSageMakerEndpoint {
			checkSageMakerBlock(c, at, b)
			continue
		}
		c.require(b.Runtime == RuntimeGlue, at+".runtime", "must be glue")
		_, err := fs.Stat(files, b.Entry)
		c.require(blockEntry.MatchString(b.Entry) && strings.HasPrefix(b.Entry, b.Block+"/") && err == nil, at+".entry", "must be a Python file in the app's "+b.Block+" folder")
		c.require(b.Cost.RowsPerWorkerSecond > 0 && b.Cost.RowsPerWorkerSecond <= maxRowsPerSecond, at+".cost.rowsPerWorkerSecond", fmt.Sprintf("must be from 1 to %d", maxRowsPerSecond))
	}
	if len(m.Provides.Blocks) > 0 {
		c.require(len(m.Hosts()) == 0, "permissions", "a block app has no internet access, so it may not name hosts")
		other := len(m.Provides.Templates) + len(m.Provides.Channels) + len(m.Provides.Methods) + len(m.Provides.Connectors)
		c.require(other == 0, "provides", "a block app provides only blocks and stages")
	}
}

func (m *Manifest) FindBlock(block, purpose string) (BlockApp, bool) {
	for _, b := range m.Provides.Blocks {
		if b.Block == block && slices.Contains(b.Purposes, purpose) {
			return b, true
		}
	}
	return BlockApp{}, false
}

func checkTemplates(c *checker, templates []Template, files fs.FS) {
	for i, t := range templates {
		at := fmt.Sprintf("provides.templates[%d]", i)
		c.require(idPattern.MatchString(t.Name), at+".name", "must match "+idPattern.String())
		if !fs.ValidPath(t.Dir) || t.Dir == "." {
			c.require(false, at+".dir", "must be a folder inside the app")
			continue
		}
		c.require(readTemplate(files, t.Dir) == nil, at+".dir", "must hold a valid program.yaml and its gaps SQL")
		checkRequires(c, at, t.Requires)
	}
}

func checkRequires(c *checker, at string, requires []need.Requirement) {
	for j, r := range requires {
		rat := fmt.Sprintf("%s.requires[%d]", at, j)
		c.require(idPattern.MatchString(r.ID), rat+".id", "must match "+idPattern.String())
		c.require(r.What != "" && r.Why != "", rat, "needs what and why in plain words")
		c.require(len(r.AnyOf) > 0, rat+".anyOf", "needs at least one column name part")
		c.require(r.Column != "" && r.Type != "", rat, "needs a suggested column and type")
	}
}

func (m *Manifest) ListRequirements() []need.Unlocker {
	var out []need.Unlocker
	for _, t := range m.Provides.Templates {
		if len(t.Requires) > 0 {
			out = append(out, need.Unlocker{Name: t.Name, Requires: t.Requires})
		}
	}
	return out
}

func readTemplate(files fs.FS, dir string) error {
	raw, err := fs.ReadFile(files, path.Join(dir, program.SpecFile))
	if err != nil {
		return fmt.Errorf("read template %s: %w", dir, err)
	}
	b, problems := program.ParseBundle(raw, nil)
	if len(problems) > 0 {
		return fmt.Errorf("parse template %s: %s", dir, problems[0].Message)
	}
	if _, err := fs.Stat(files, path.Join(dir, b.Spec.Gaps)); err != nil {
		return fmt.Errorf("read template %s gaps: %w", dir, err)
	}
	return nil
}

func checkConfig(c *checker, keys []ConfigKey) {
	seen := map[string]bool{}
	for i, k := range keys {
		at := fmt.Sprintf("config[%d].key", i)
		c.require(keyPattern.MatchString(k.Key), at, "must match "+keyPattern.String())
		c.require(!seen[k.Key], at, "must be unique")
		seen[k.Key] = true
	}
}

func checkPermissions(c *checker, perms []Permission) {
	for i, p := range perms {
		at := fmt.Sprintf("permissions[%d]", i)
		c.require(p.Secrets == "" || p.Secrets == "own", at+".secrets", "must be own")
		for j, h := range p.Network {
			c.require(hostPattern.MatchString(h), fmt.Sprintf("%s.network[%d]", at, j), "must be a host name")
		}
		for j, id := range p.Bedrock {
			c.require(modelPattern.MatchString(id), fmt.Sprintf("%s.bedrock[%d]", at, j), "must be a Bedrock model id")
		}
		c.require(p.Vectors == "" || p.Vectors == VectorsOwn, at+".vectors", "must be own")
	}
}

var (
	ecrDigest    = regexp.MustCompile(`^\d{12}\.dkr\.ecr\.[a-z0-9-]+\.amazonaws\.com/[a-z0-9][a-z0-9._/-]{0,254}@sha256:[0-9a-f]{64}$`)
	cpuInstance  = regexp.MustCompile(`^ml\.(t3|m5|m6i|m7i|c5|c6i|c7i|r5|r6i)\.(medium|large|\d*xlarge)$`)
	endpointName = regexp.MustCompile(`^[a-zA-Z0-9](-*[a-zA-Z0-9]){0,62}$`)
)

// checkSageMakerBlock keeps a sagemaker app to the train block with an image pinned by digest on a CPU instance,
// and a sagemaker-endpoint app to the score block with an endpoint the owner runs, never one of CEAP's.
func checkSageMakerBlock(c *checker, at string, b BlockApp) {
	sm := b.SageMaker
	if sm == nil {
		c.require(false, at+".sagemaker", "is required for a "+b.Runtime+" app")
		return
	}
	c.require(b.Entry == "", at+".entry", "is only for glue apps")
	c.require(b.Cost.RowsPerWorkerSecond > 0 && b.Cost.RowsPerWorkerSecond <= maxRowsPerSecond, at+".cost.rowsPerWorkerSecond", fmt.Sprintf("must be from 1 to %d", maxRowsPerSecond))
	if b.Runtime == RuntimeSageMaker {
		c.require(b.Block == "train", at+".block", "a sagemaker app fills the train block")
		c.require(ecrDigest.MatchString(sm.Image), at+".sagemaker.image", "must be an ECR image pinned by @sha256 digest")
		c.require(cpuInstance.MatchString(sm.InstanceType), at+".sagemaker.instanceType", "must be a CPU instance type such as ml.m5.xlarge")
		c.require(sm.Endpoint == "", at+".sagemaker.endpoint", "is only for sagemaker-endpoint apps")
		return
	}
	c.require(b.Block == "score", at+".block", "a sagemaker-endpoint app fills the score block")
	c.require(endpointName.MatchString(sm.Endpoint) && !strings.HasPrefix(strings.ToLower(sm.Endpoint), "ceap-"), at+".sagemaker.endpoint", "must name your own endpoint in this account, not a ceap- one in any case")
	c.require(sm.Image == "" && sm.InstanceType == "", at+".sagemaker", "an endpoint app names only its endpoint")
}
