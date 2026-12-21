package app

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

const templateSpec = "program: sample\ndataset: d\ngaps: gaps.sql\nsubject: id\nactions:\n  - kind: ask\n    who: owner\n    channel: webhook\n"

func buildFiles() fstest.MapFS {
	return fstest.MapFS{
		"template/program.yaml": {Data: []byte(templateSpec)},
		"template/gaps.sql":     {Data: []byte("select 1")},
	}
}

func buildManifest() Manifest {
	return Manifest{
		App: "sample-app", Version: "1.0.0", Publisher: "ceap", Summary: "A sample.", Contract: 1,
		Provides: Provides{Templates: []Template{{Name: "sample", Dir: "template"}}},
	}
}

func TestValidateManifestAcceptsATemplateApp(t *testing.T) {
	m := buildManifest()
	if got := ValidateManifest(&m, buildFiles()); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}
	if m.Runtime() != RuntimeDeclarative {
		t.Fatalf("runtime %s", m.Runtime())
	}
}

func TestValidateManifestRules(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Manifest)
		path string
	}{
		{"bad id", func(m *Manifest) { m.App = "A" }, "app"},
		{"bad version", func(m *Manifest) { m.Version = "1.0" }, "version"},
		{"no publisher", func(m *Manifest) { m.Publisher = "" }, "publisher"},
		{"empty summary", func(m *Manifest) { m.Summary = "" }, "summary"},
		{"long summary", func(m *Manifest) { m.Summary = strings.Repeat("a", 201) }, "summary"},
		{"contract", func(m *Manifest) { m.Contract = 3 }, "contract"},
		{"nothing provided", func(m *Manifest) { m.Provides = Provides{} }, "provides"},
		{"channel kind", func(m *Manifest) { m.Provides.Channels = []Channel{{Kind: "call", Name: "slack", Runtime: "lambda"}} }, "provides.channels[0].kind"},
		{"channel name", func(m *Manifest) { m.Provides.Channels = []Channel{{Kind: "ask", Name: "S", Runtime: "lambda"}} }, "provides.channels[0].name"},
		{"method runtime", func(m *Manifest) { m.Provides.Methods = []Channel{{Kind: "enrich", Name: "geo", Runtime: "inline"}} }, "provides.methods[0].runtime"},
		{"rate per second", func(m *Manifest) {
			m.Provides.Channels = []Channel{{Kind: "ask", Name: "slack", Runtime: "lambda", RateLimit: &RateLimit{PerSecond: 0, Burst: 1}}}
		}, "provides.channels[0].rateLimit.perSecond"},
		{"rate burst", func(m *Manifest) {
			m.Provides.Channels = []Channel{{Kind: "ask", Name: "slack", Runtime: "lambda", RateLimit: &RateLimit{PerSecond: 1, Burst: -1}}}
		}, "provides.channels[0].rateLimit.burst"},
		{"template name", func(m *Manifest) { m.Provides.Templates[0].Name = "X" }, "provides.templates[0].name"},
		{"template dir outside", func(m *Manifest) { m.Provides.Templates[0].Dir = "../x" }, "provides.templates[0].dir"},
		{"template dir missing", func(m *Manifest) { m.Provides.Templates[0].Dir = "other" }, "provides.templates[0].dir"},
		{"config key", func(m *Manifest) { m.Config = []ConfigKey{{Key: "Bad"}} }, "config[0].key"},
		{"config duplicate", func(m *Manifest) { m.Config = []ConfigKey{{Key: "token"}, {Key: "token"}} }, "config[1].key"},
		{"secrets scope", func(m *Manifest) { m.Permissions = []Permission{{Secrets: "all"}} }, "permissions[0].secrets"},
		{"check kind", func(m *Manifest) { m.Provides.Checks = []CheckKind{{Kind: "not_empty"}, {Kind: "guess"}} }, "provides.checks[1].kind"},
		{"network host", func(m *Manifest) { m.Permissions = []Permission{{Network: []string{"http://x"}}} }, "permissions[0].network[0]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := buildManifest()
			tc.edit(&m)
			problems := ValidateManifest(&m, buildFiles())
			if len(problems) == 0 || problems[0].Path != tc.path {
				t.Fatalf("want %s, got %v", tc.path, problems)
			}
		})
	}
}

func TestValidateManifestModelAndVectorRules(t *testing.T) {
	cases := []struct {
		edit func(*Manifest)
		path string
	}{
		{func(m *Manifest) { m.Permissions = []Permission{{Bedrock: []string{"Any Model"}}} }, "permissions[0].bedrock[0]"},
		{func(m *Manifest) { m.Permissions = []Permission{{Vectors: "all"}} }, "permissions[0].vectors"},
		{func(m *Manifest) {
			m.Provides.Methods = []Channel{{Kind: "enrich", Name: "grounded", Runtime: "lambda", CostPerCallUSD: -1}}
		}, "provides.methods[0].costPerCallUsd"},
		{func(m *Manifest) {
			m.Provides.Connectors = []Connector{{Name: "index", Kind: "push", Schedule: "rate(1 day)", Runtime: "lambda"}}
		}, "provides.connectors[0].kind"},
	}
	for _, tc := range cases {
		m := buildManifest()
		tc.edit(&m)
		if problems := ValidateManifest(&m, buildFiles()); len(problems) == 0 || problems[0].Path != tc.path {
			t.Errorf("want %s, got %v", tc.path, problems)
		}
	}
}

func TestValidateManifestRejectsBadTemplateFiles(t *testing.T) {
	m := buildManifest()
	bad := fstest.MapFS{"template/program.yaml": {Data: []byte("nope: [")}}
	if len(ValidateManifest(&m, bad)) == 0 {
		t.Fatal("want a problem for an unparsable template")
	}
	noGaps := fstest.MapFS{"template/program.yaml": {Data: []byte(templateSpec)}}
	if len(ValidateManifest(&m, noGaps)) == 0 {
		t.Fatal("want a problem for a missing gaps file")
	}
}

func TestRuntimeOfACodeApp(t *testing.T) {
	m := buildManifest()
	m.Provides.Channels = []Channel{{Kind: "ask", Name: "slack", Runtime: RuntimeLambda}}
	m.Permissions = []Permission{{Secrets: "own", Network: []string{"slack.com"}}}
	if got := ValidateManifest(&m, buildFiles()); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}
	if m.Runtime() != RuntimeLambda {
		t.Fatalf("runtime %s", m.Runtime())
	}
}

func TestParseManifestErrors(t *testing.T) {
	for _, raw := range []string{"", "app: x\nunknown: 1\n", "app: [\n"} {
		if _, problems := ParseManifest([]byte(raw)); len(problems) == 0 {
			t.Fatalf("want a problem for %q", raw)
		}
	}
}

func TestManifestRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := buildManifest()
		m.App = rapid.StringMatching(`[a-z][a-z0-9-]{2,20}`).Draw(t, "app")
		m.Summary = rapid.StringMatching(`[A-Za-z ]{1,50}`).Draw(t, "summary")
		m.Config = []ConfigKey{{Key: "token", Secret: rapid.Bool().Draw(t, "secret")}}
		raw, err := MarshalManifest(&m)
		if err != nil {
			t.Fatal(err)
		}
		got, problems := ParseManifest(raw)
		if len(problems) != 0 {
			t.Fatalf("problems: %v", problems)
		}
		if diff := cmp.Diff(m, got); diff != "" {
			t.Fatal(diff)
		}
	})
}

func TestValidateManifestChecksExternalEndpoints(t *testing.T) {
	cases := []struct {
		runtime, endpoint string
		ok                bool
	}{
		{RuntimeExternal, "https://hooks.example.com/ceap", true},
		{RuntimeExternal, "http://hooks.example.com/ceap", false},
		{RuntimeExternal, "", false},
		{RuntimeLambda, "https://hooks.example.com/ceap", false},
		{RuntimeLambda, "", true},
	}
	for _, c := range cases {
		m := buildManifest()
		m.Provides = Provides{Channels: []Channel{{Kind: "ask", Name: "hook", Runtime: c.runtime, Endpoint: c.endpoint}}}
		got := ValidateManifest(&m, buildFiles())
		if (len(got) == 0) != c.ok {
			t.Errorf("%s %q: %v", c.runtime, c.endpoint, got)
		}
		if c.ok && m.Endpoint() != c.endpoint {
			t.Errorf("endpoint %q", m.Endpoint())
		}
	}
}

func TestConnectorAppIsALambdaApp(t *testing.T) {
	m := buildManifest()
	m.Provides = Provides{Connectors: []Connector{{Name: "daily", Schedule: "cron(0 6 * * ? *)", Runtime: "lambda", Handler: "handler.zip"}}}
	m.Permissions = []Permission{{Secrets: "own"}, {Network: []string{"data.example.org", "files.example.org"}}}
	if got := ValidateManifest(&m, buildFiles()); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}
	if m.Runtime() != RuntimeLambda {
		t.Fatalf("runtime %s", m.Runtime())
	}
	if diff := cmp.Diff([]string{"data.example.org", "files.example.org"}, m.Hosts()); diff != "" {
		t.Fatalf("hosts (-want +got):\n%s", diff)
	}
	for _, name := range []string{"", "daily"} {
		if c, ok := m.FindConnector(name); !ok || c.Name != "daily" {
			t.Fatalf("find %q = %+v %v", name, c, ok)
		}
	}
	if _, ok := m.FindConnector("weekly"); ok {
		t.Fatal("found a connector that is not there")
	}
}

func TestValidateManifestConnectorRules(t *testing.T) {
	cases := map[string]Connector{
		"provides.connectors[0].name":     {Name: "X", Schedule: "rate(1 day)", Runtime: "lambda"},
		"provides.connectors[0].schedule": {Name: "daily", Schedule: "every day", Runtime: "lambda"},
		"provides.connectors[0].runtime":  {Name: "daily", Schedule: "rate(1 day)", Runtime: "external"},
	}
	for path, c := range cases {
		m := buildManifest()
		m.Provides.Connectors = []Connector{c}
		if problems := ValidateManifest(&m, buildFiles()); len(problems) == 0 || problems[0].Path != path {
			t.Errorf("want %s, got %v", path, problems)
		}
	}
}

func TestDataInsightsIsADefaultChecksApp(t *testing.T) {
	m := Manifest{App: "data-insights", Version: "1.0.0", Publisher: "ceap", Summary: "checks", Contract: Contract, Default: true,
		Provides: Provides{Checks: []CheckKind{{Kind: "not_empty"}, {Kind: "volume"}}}}
	if problems := ValidateManifest(&m, buildFiles()); len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
}

func TestAnomalyWatchIsADefaultLearnedApp(t *testing.T) {
	m := Manifest{App: "anomaly-watch", Version: "1.0.0", Publisher: "ceap", Summary: "learned", Contract: Contract, Default: true,
		CostPerRun: "About $0.10", Provides: Provides{Checks: []CheckKind{{Kind: "anomaly"}}}}
	if problems := ValidateManifest(&m, buildFiles()); len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	m.Provides.Checks = []CheckKind{{Kind: "magic"}}
	if problems := ValidateManifest(&m, buildFiles()); len(problems) != 1 {
		t.Fatalf("problems = %v", problems)
	}
}

func TestTheCatalogNamesTheSlackChannelRateLimit(t *testing.T) {
	c, err := LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.FindRateLimit("slack-ask", "slack"); got == nil || got.PerSecond != 1 || got.Burst != 1 {
		t.Fatalf("slack limit %+v", got)
	}
	if c.FindRateLimit("slack-ask", "other") != nil || c.FindRateLimit("nope", "slack") != nil {
		t.Fatal("limit for an unknown channel")
	}
}

func TestTheCatalogHasTheGroundedEnrichApp(t *testing.T) {
	c, err := LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	e, err := c.FindApp("rag-enrich")
	if err != nil {
		t.Fatal(err)
	}
	m := e.Manifest
	if m.Runtime() != RuntimeLambda || !m.UsesVectors() || len(m.Hosts()) != 0 {
		t.Fatalf("runtime %s vectors %v hosts %v", m.Runtime(), m.UsesVectors(), m.Hosts())
	}
	if diff := cmp.Diff([]string{"amazon.titan-embed-text-v2:0", "amazon.nova-lite-v1:0"}, m.BedrockModels()); diff != "" {
		t.Fatalf("models (-want +got):\n%s", diff)
	}
	if cn, ok := m.FindConnector("index"); !ok || cn.Kind != ConnectorIndex {
		t.Fatalf("connector %+v", cn)
	}
	defaults := m.ConfigDefaults()
	if defaults["embedding_model"] != "amazon.titan-embed-text-v2:0" || defaults["text_model"] != "amazon.nova-lite-v1:0" || defaults["top_k"] != "5" {
		t.Fatalf("defaults %v", defaults)
	}
	if got := c.FindCostPerCall("rag-enrich", "grounded"); got <= 0 || got > 0.01 {
		t.Fatalf("cost per call %v", got)
	}
	if c.FindCostPerCall("rag-enrich", "other") != 0 || c.FindCostPerCall("nope", "grounded") != 0 {
		t.Fatal("cost for an unknown method")
	}
}

func TestEveryDefaultConfigValueIsAPermittedModel(t *testing.T) {
	c, err := LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Apps() {
		models := e.Manifest.BedrockModels()
		for key, v := range e.Manifest.ConfigDefaults() {
			if strings.HasSuffix(key, "_model") && !slices.Contains(models, v) {
				t.Errorf("app %s config %s=%s is not in its bedrock permission", e.Manifest.App, key, v)
			}
		}
	}
}

func TestValidateManifestRequiresRules(t *testing.T) {
	m := buildManifest()
	m.Provides.Templates[0].Requires = []need.Requirement{{ID: "X"}}
	got := ValidateManifest(&m, buildFiles())
	if len(got) != 4 {
		t.Fatalf("problems = %v", got)
	}
	m.Provides.Templates[0].Requires = []need.Requirement{{ID: "contact", What: "w", Why: "y", AnyOf: []string{"email"}, Column: "c", Type: "string"}}
	if got := ValidateManifest(&m, buildFiles()); len(got) != 0 {
		t.Fatalf("problems = %v", got)
	}
	if u := m.ListRequirements(); len(u) != 1 || u[0].Requires[0].ID != "contact" {
		t.Errorf("ListRequirements = %v", u)
	}
}
