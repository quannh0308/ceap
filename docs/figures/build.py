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
    ms = [
        ("M0 Skeleton", "CDK deploy, CI, fixtures, data download", "3-4 days", None),
        ("M1 Lake + specs", "Iceberg tables, program spec, profiles", "4-5 days", None),
        ("M2 Ask + Auto-fill", "review request and catalog fill", "7-9 days", None),
        ("Gate A", "flow runs end to end, holdout readout", "", "GATE"),
        ("M3 Training", "trainer workflow, propensity model", "3-5 days", None),
        ("M4 Fraud check", "Hold + Ask on PaySim, online scorer", "4-6 days", None),
        ("Gate B", "model beats rules at the same budget", "", "GATE"),
        ("M5 GUI + MCP", "review screen, MCP tools, demo video", "5-6 days", None),
    ]
    parts, n = [], -1
    for i, (t, s, e, b) in enumerate(ms):
        n += 0 if b else 1
        parts.append(card(t, s, glyph="gate" if b else "num", num=None if b else n, color="amber" if b else "blue",
                          badge=b, load=("none", e) if e else None))
        if i < len(ms) - 1:
            parts.append(arrow())
    body = row("Plan", *parts) + legend([("GATE", "go on only if this passes"),
                                         (None, "Effort = focused build days with AI help, review time included. Total about 26-35 days.")])
    render("fig5_timeline", "Milestones and gates", body)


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


if __name__ == "__main__":
    loop()
    architecture()
    api_mcp()
    training()
    timeline()
    journey()
