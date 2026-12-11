import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from cards import arrow, card, group, legend, render, row, stack

STEPS = [
    ("Find gaps", "what is missing or wrong, and where", "search", "grey"),
    ("Eligibility", "opt-outs, cooldowns, rules", "shield", "purple"),
    ("Choose action", "best value minus cost, per gap", "chart", "blue"),
    ("Arbitrate", "budgets: people, cost, load", "gate", "orange"),
    ("Execute", "ask, fill, enrich, fix, hold, route", "upload", "teal"),
    ("Capture", "answers, filled values, results", "doc", "amber"),
    ("Measure", "did the gap close? vs holdout", "check", "green"),
]


def loop():
    head = []
    for i, (t, s, _, c) in enumerate(STEPS):
        head.append(card(t, s, num=i + 1, color=c, badge="AI" if i == 2 else None))
        if i < len(STEPS) - 1:
            head.append(arrow())
    programs = [
        ("Catalog fill", "blue", ["rows with no description", "product still sold", "auto-fill, else ask",
                                  "fills first, asks capped", "lookup by stock code", "filled value, confidence",
                                  "accuracy on masked rows"]),
        ("Review request", "teal", ["orders with no rating", "no ask in 30 days", "ask only",
                                    "max 1 ask a day", "email", "rating, answer time", "answers per 1,000 asks"]),
        ("Fraud check", "red", ["risky transactions", "account reachable", "hold, then ask",
                                "fraud checks first", "hold + push", "confirm or deny", "loss vs holdout"]),
        ("Data fix", "orange", ["late or broken partitions", "owner on record", "fix, else route",
                                "max 2 reruns at once", "rerun job, issue", "partition healthy", "time to fix"]),
    ]
    rows = [row("The flow", *head)]
    for name, color, cells in programs:
        parts = []
        for i, txt in enumerate(cells):
            parts.append(card(txt, "", glyph=STEPS[i][2], color=color))
            if i < len(cells) - 1:
                parts.append(arrow())
        rows.append(row(name, *parts))
    body = "".join(rows) + legend([("AI", "models score the options; an LLM drafts specs and wording; code decides"),
                                   (None, "Each program is one YAML spec on the same 7 steps")])
    render("fig1_flow", "One flow: find a gap, pick the cheapest action that closes it", body)


def architecture():
    body = (
        row("Control",
            group("People", "grey", stack(card("Web GUI", "React, TypeScript", icon="client"),
                                          card("CLI", "Go binary", glyph="doc", color="grey"))),
            arrow("HTTPS"),
            group("Edge", "blue", stack(card("REST API", "API Gateway + Go Lambda", icon="apigw"),
                                        card("Cognito", "sign-in, tokens", icon="cognito"))),
            arrow(),
            group("Control plane (Go)", "purple",
                  stack(card("Program catalog", "YAML specs, versions", glyph="doc", color="purple"),
                        card("Arbiter", "budgets across programs", glyph="gate", color="orange")),
                  arrow(),
                  card("Run workflow", "Step Functions, daily or on event", icon="sfn"))) +
        row("Agents",
            group("AI agents", "grey", card("Any MCP client", "Kiro, Claude, others", glyph="robot", color="grey")),
            arrow("MCP"),
            group("Edge", "blue", card("MCP server", "Go Lambda, same service code", glyph="robot", color="purple")),
            "<div class='gap'></div>",
            group("Stores", "teal",
                  card("Lake", "S3 Tables, Iceberg", icon="s3"), arrow(),
                  card("State", "DynamoDB: actions, budgets, models", icon="ddb"), arrow(),
                  card("Bedrock", "specs, wording, auto-fill", icon="bedrock"))) +
        row("Data",
            group("Ingest", "grey", stack(card("S3 landing", "file upload", icon="s3"),
                                          card("Firehose", "result and trigger events", icon="firehose"))),
            arrow(),
            group("Data plane (Python, SQL)", "blue",
                  card("Glue Spark jobs", "gaps, features, scores", icon="glue"), arrow(),
                  card("Athena", "profiles, metrics, readouts", icon="athena"))) +
        row("Act",
            group("Execute (one executor per action kind)", "green",
                  stack(card("Ask", "SES email, SNS push", glyph="upload", color="green"),
                        card("Hold", "flag on the record", glyph="shield", color="red")),
                  "<div class='gap'></div>",
                  stack(card("Auto-fill, enrich", "lookup, model, Bedrock, outside API", icon="bedrock"),
                        card("Fix", "rerun a Glue job", icon="glue")),
                  "<div class='gap'></div>",
                  card("Route", "webhook, GitHub, MCP tools", glyph="plug", color="green")),
            arrow("results"),
            group("Capture", "amber", card("Result API", "back to Firehose", glyph="doc", color="amber"))) +
        legend([(None, "Executors are alternatives: the chosen action kind picks one. Go runs the control plane; Python and SQL run the data plane.")]))
    render("fig2_arch", "Architecture: Go control plane, Python data plane, one AWS account", body)


def api_mcp():
    svc = lambda sub: card("Service layer (Go)", sub, glyph="server", color="purple")
    body = (
        row("People, code",
            group("Callers", "grey", stack(card("Web GUI", "", icon="client"), card("Scripts, CI", "", glyph="doc", color="grey"))),
            arrow("JSON over HTTPS"),
            group("REST API", "blue", card("OpenAPI 3.1", "server code generated with oapi-codegen", icon="apigw")),
            arrow("calls"),
            svc("one code path for every face")) +
        row("AI agents",
            group("Callers", "grey", card("MCP client", "Kiro, Claude", glyph="robot", color="grey")),
            arrow("MCP, Streamable HTTP"),
            group("MCP server", "purple", card("Tools + resources", "from tagged OpenAPI operations", glyph="robot", color="purple")),
            arrow("calls"),
            svc("same checks, same audit log")) +
        row("Platform as client",
            group("Inside CEAP", "teal", card("Execute step", "a route or fix action", glyph="upload", color="teal")),
            arrow("MCP client"),
            group("Other MCP servers", "green", card("GitHub, Slack, Jira", "no custom connector code", glyph="plug", color="green")),
            arrow("result"),
            card("Capture", "written as a result", glyph="doc", color="amber")) +
        legend([(None, "API = contract for programs. MCP = thin adapter for agents. Neither has logic of its own.")]))
    render("fig3_api_mcp", "API and MCP: two doors to the same service", body)


def training():
    body = (
        row("Train",
            group("Trigger", "grey", card("EventBridge Scheduler", "weekly, or on demand", icon="sched")),
            arrow(),
            group("Step Functions workflow", "purple",
                  card("Features", "Glue Spark, point in time", icon="glue"), arrow(),
                  card("Train", "SageMaker job, XGBoost", icon="sagemaker"), arrow(),
                  card("Evaluate", "offline, vs champion, at a fixed action budget", glyph="check", color="amber"), arrow("wins"),
                  card("Register", "S3 model file, DynamoDB record", icon="ddb"))) +
        row("Score",
            group("Batch", "blue", card("Glue scoring job", "daily gaps", icon="glue")),
            "<div class='gap'></div>",
            group("Online, fraud only", "red", card("Go scorer Lambda", "model file in memory, no endpoint", icon="lambda")),
            "<div class='gap'></div>",
            group("Experiments", "grey", card("Notebook toolkit", "tuning, comparison, promotion", glyph="search", color="grey"))) +
        legend([(None, "Both scorers read the registered model file")]))
    render("fig4_training", "Model training, generic per program", body)


def timeline():
    rows_def = [
        ("Core loop", [
            ("1 Deploy an empty CEAP", "repo, CI, base stacks, sign-in", "2-3 days", None),
            ("2 Bring your data", "upload, Iceberg, profiles", "2-3 days", None),
            ("3 Understand the data", "keys, time, PII, LLM notes", "2 days", None),
            ("4 Describe a goal", "program YAML, draft from words", "2 days", None),
            ("5 See the gaps", "gap SQL, dry run, preview", "3 days", None),
            ("6 Fill gaps automatically", "Auto-fill, masked accuracy", "2-3 days", None),
            ("7 Ask the right person", "Ask, budgets, results", "3-4 days", None),
            ("8 Prove it worked", "holdout, readouts", "2-3 days", None),
            ("Gate A", "catalog fill and review request show a readout", "", "GATE"),
        ]),
        ("Expand", [
            ("9 Let agents help", "read-only MCP tools", "1-2 days", None),
            ("10 Learn from results", "training workflow, model", "3-4 days", None),
            ("Gate B", "model beats rule at the same budget", "", "GATE"),
            ("11 Stop fraud while checking", "Hold, fraud program, scorer", "3 days", None),
            ("12 Fix broken data", "Fix, Route, MCP client", "2-3 days", None),
            ("13 Run it from the GUI", "full GUI, MCP write tools", "3-4 days", None),
        ]),
        ("Apps and GUI", [
            ("14 Apps as packages", "catalog, declarative apps", "3-4 days", None),
            ("15 Apps that act", "Slack, GitHub, app stacks", "4-5 days", None),
            ("16 Apps that bring data", "CSV connector, schedules", "2-3 days", None),
            ("17 The App Store page", "install, enable, uninstall", "3-4 days", None),
            ("18 A GUI people understand", "Material 3, program page", "5-7 days", None),
        ]),
        ("Reliable", [
            ("19 One side effect per action", "idempotency keys, rate limits", "3-4 days", None),
            ("20 Long work off the API path", "SQS, worker, dead letters", "2-3 days", None),
            ("21 One trace and safe installs", "X-Ray, contract tests, saga", "3-4 days", None),
            ("26 Proven under load", "10M rows, SLOs, game days", "3-4 days", None),
        ]),
        ("AI actions", [
            ("22 Grounded Enrich", "RAG with citations", "4-5 days", None),
            ("23 One evaluation harness", "models, prompts, fill methods", "3-4 days", None),
            ("Gate C", "grounded beats exact match", "", "GATE"),
            ("24 An operations agent", "proposes, never acts", "4-6 days", None),
            ("25 Online scoring", "shadow, drift watch", "3-4 days", None),
        ]),
    ]
    body = ""
    for label, ms in rows_def:
        parts = []
        for i, (t, s, e, b) in enumerate(ms):
            parts.append(card(t, s, glyph="gate" if b else "check", color="amber" if b else "blue",
                              badge=b, load=("none", e) if e else None))
            if i < len(ms) - 1:
                parts.append(arrow())
        body += row(label, *parts)
    body += legend([("GATE", "go on only if this passes"),
                    (None, "Effort = focused build days with AI help, tests included. Total about 72-96 days.")])
    render("fig5_timeline", "Implementation plan: 26 milestones, 3 gates", body)

def journey():
    stages = [
        ("Deploy", "one cdk deploy, admin user", "server", "grey", "about 20 min"),
        ("Connect data", "upload a file or link S3", "plug", "grey", "about 2 min"),
        ("Confirm meaning", "keys, time, PII columns", "search", "purple", "about 5 min"),
        ("Set a goal", "template or plain words", "doc", "blue", "about 5 min"),
        ("Preview", "gaps, actions, cost; nothing runs", "chart", "blue", "about 1 min"),
        ("Connect actions", "email, webhook, MCP tool, budgets", "upload", "teal", "about 15 min"),
        ("Approve", "first run by hand", "check", "amber", "1 click"),
        ("Results", "closed gaps, accuracy, lift", "gate", "green", "hours to days"),
    ]
    head = []
    for i, (t, s, _, c, e) in enumerate(stages):
        head.append(card(t, s, num=i + 1, color=c, badge="AI" if i in (2, 3) else None, load=("none", e)))
        if i < len(stages) - 1:
            head.append(arrow())
    paths = [
        ("API, CLI", "blue", ["cdk deploy", "POST /datasets", "PATCH /datasets/{id}/schema", "POST /programs",
                              "POST /programs/{id}/preview", "PUT /programs/{id}/actions", "POST /runs/{id}/approve",
                              "GET /programs/{id}/readout"]),
        ("AI agent (MCP)", "purple", ["not by an agent", "not by an agent", "explain_dataset", "draft_program",
                                      "preview_actions", "not by an agent", "needs a person's token", "get_readout"]),
    ]
    rows = [row("GUI", *head)]
    for name, color, cells in paths:
        parts = []
        for i, txt in enumerate(cells):
            human = txt.startswith("not ") or txt.startswith("needs ")
            title, sub = (txt.split(" ", 1) + [""])[:2] if txt.split(" ", 1)[0] in ("GET", "POST", "PUT", "PATCH") else (txt, "")
            parts.append(card(title, sub, glyph="shield" if human else stages[i][2], color="grey" if human else color))
            if i < len(cells) - 1:
                parts.append(arrow())
        rows.append(row(name, *parts))
    body = "".join(rows) + legend([("AI", "an LLM proposes, the person confirms"),
                                   (None, "Times are targets on the sample data. Grey cards: a person must do this step.")])
    render("fig6_journey", "Onboarding journey: the same 8 stages from the GUI, the API or an agent", body)


def entities():
    body = (
        row("Define",
            group("Data", "grey", card("Dataset", "a source, versioned", icon="s3"), arrow(),
                  card("Column profile", "stats and confirmed roles", glyph="search", color="grey")),
            arrow("feeds"),
            group("Intent", "blue", card("Program", "YAML spec, versioned", glyph="doc", color="blue"), arrow(),
                  stack(card("Action option", "a kind the program allows", glyph="upload", color="blue"),
                        card("Budget", "caps per day", glyph="gate", color="orange")))) +
        row("Run",
            group("Run (a flow, 7 stages)", "purple",
                  stack(card("Run", "one execution of a program", icon="sfn"),
                        card("Approval", "a person says yes before execute", glyph="check", color="amber")), arrow(),
                  card("Gap", "one missing thing on a subject", glyph="search", color="purple"), arrow(),
                  card("Proposal", "an option scored for a gap", glyph="chart", color="purple"), arrow(),
                  card("Action", "the chosen proposal, or held out", glyph="upload", color="teal"))) +
        row("Learn",
            group("Results", "green", card("Result", "answer, filled value, job status", glyph="doc", color="amber"), arrow(),
                  card("Outcome", "success metric per gap", glyph="check", color="green"), arrow(),
                  card("Readout", "lift vs holdout", glyph="chart", color="green")),
            arrow("trains"),
            group("Models", "red", card("Model version", "scores proposals once promoted", icon="sagemaker"))) +
        legend([(None, "Some entities are computed, not stored (Proposal scores, Readout). The doc lists where each one lives.")]))
    render("fig7_entities", "CEAP entities: define, run, learn", body)


def appstore():
    body = (
        row("Install",
            group("Catalog", "grey", stack(card("App folder", "app.yaml + assets", glyph="doc", color="grey"),
                                           card("Later: S3 index", "signed apps", icon="s3"))),
            arrow("install"),
            group("Control plane", "purple",
                  card("App registry", "validate, permissions, secrets", icon="ddb"), arrow(),
                  card("Enable per program", "program spec names app:&lt;id&gt;", glyph="check", color="purple")),
            arrow("deploy"),
            group("Per-app stack", "teal", card("ceap-&lt;stage&gt;-app-&lt;id&gt;", "own role, own secrets", icon="lambda"))) +
        row("Run",
            group("Core decides", "purple",
                  card("Chooser", "picks kind and channel", glyph="chart", color="purple"), arrow(),
                  card("Arbiter", "budgets, holdout", glyph="gate", color="orange"), arrow(),
                  card("Approval", "a person says yes", glyph="check", color="amber")),
            arrow("signed call"),
            group("App acts", "teal", stack(card("Lambda app", "e.g. slack-ask", icon="lambda"),
                                            card("External app", "HTTPS + HMAC", glyph="plug", color="teal"))),
            arrow("result"),
            group("Capture", "amber", card("POST /results", "answers, fills, statuses", glyph="doc", color="amber"))) +
        legend([(None, "Apps extend the six action kinds. The core keeps budgets, approval and the holdout.")]))
    render("fig8_appstore", "App Store: install once, act only through the core", body)


if __name__ == "__main__":
    loop()
    architecture()
    api_mcp()
    training()
    timeline()
    journey()
    entities()
    appstore()
