import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from cards import arrow, card, group, legend, render, row, stack

STEPS = [
    ("Candidates", "who could be asked, and why", "search", "grey"),
    ("Eligibility", "opt-outs, cooldowns, rules", "shield", "purple"),
    ("Rank", "value of the answer x chance to answer", "chart", "blue"),
    ("Arbitrate", "caps across all programs", "gate", "orange"),
    ("Send", "email, push, webhook", "upload", "teal"),
    ("Capture", "answers back as events", "doc", "amber"),
    ("Measure", "lift against a holdout", "check", "green"),
]


def loop():
    head = []
    for i, (t, s, _, c) in enumerate(STEPS):
        head.append(card(t, s, num=i + 1, color=c, badge="AI" if i == 2 else None))
        if i < len(STEPS) - 1:
            head.append(arrow())
    programs = [
        ("Review request", "teal", ["delivered orders", "no ask in 30 days", "propensity model", "max 1 ask a day",
                                    "email", "rating, answer time", "answers per 1,000 asks"]),
        ("Fraud check", "red", ["risky transactions", "card holder reachable", "fraud score", "fraud checks first",
                                "push", "confirm or deny", "loss vs holdout"]),
        ("Data fix", "orange", ["broken partitions", "owner on record", "rows affected", "1 issue per table",
                                "webhook, GitHub", "partition fixed", "time to fix"]),
    ]
    rows = [row("The flow", *head)]
    for name, color, cells in programs:
        parts = []
        for i, txt in enumerate(cells):
            parts.append(card(txt, "", glyph=STEPS[i][2], color=color))
            if i < len(cells) - 1:
                parts.append(arrow())
        rows.append(row(name, *parts))
    body = "".join(rows) + legend([("AI", "a model ranks; an LLM drafts specs and wording, code decides"),
                                   (None, "Each program is one YAML spec on the same 7 steps")])
    render("fig1_flow", "One ask flow, many programs", body)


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
                        card("Arbiter", "caps across programs", glyph="gate", color="orange")),
                  arrow(),
                  card("Run workflow", "Step Functions, daily or on event", icon="sfn"))) +
        row("Agents",
            group("AI agents", "grey", card("Any MCP client", "Kiro, Claude, others", glyph="robot", color="grey")),
            arrow("MCP"),
            group("Edge", "blue", card("MCP server", "Go Lambda, same service code", glyph="robot", color="purple")),
            "<div class='gap'></div>",
            group("Stores", "teal",
                  card("Lake", "S3 Tables, Iceberg", icon="s3"), arrow(),
                  card("State", "DynamoDB: asks, caps, models", icon="ddb"), arrow(),
                  card("Bedrock", "specs and wording only", icon="bedrock"))) +
        row("Data",
            group("Ingest", "grey", stack(card("S3 landing", "file upload", icon="s3"),
                                          card("Firehose", "answer and trigger events", icon="firehose"))),
            arrow(),
            group("Data plane (Python, SQL)", "blue",
                  card("Glue Spark jobs", "candidates, features, scores", icon="glue"), arrow(),
                  card("Athena", "profiles, metrics, readouts", icon="athena"))) +
        row("Act",
            group("Send", "green",
                  card("EventBridge", "one bus for every send", icon="eb"), arrow(),
                  card("SES, SNS push", "channel adapters in Go", glyph="upload", color="green"), arrow(),
                  card("Webhook, MCP tools", "GitHub, Slack, any URL", glyph="plug", color="green")),
            arrow("answers"),
            group("Capture", "amber", card("Answer API", "back to Firehose", glyph="doc", color="amber"))) +
        legend([(None, "Go runs the control plane; Python and SQL run the data plane")]))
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
            group("Inside CEAP", "teal", card("Send step", "an ask that is a task", glyph="upload", color="teal")),
            arrow("MCP client"),
            group("Other MCP servers", "green", card("GitHub, Slack, Jira", "no custom connector code", glyph="plug", color="green")),
            arrow("result"),
            card("Capture", "written as an answer", glyph="doc", color="amber")) +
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
                  card("Evaluate", "offline, vs champion, at a fixed ask budget", glyph="check", color="amber"), arrow("wins"),
                  card("Register", "S3 model file, DynamoDB record", icon="ddb"))) +
        row("Score",
            group("Batch", "blue", card("Glue scoring job", "daily candidates", icon="glue")),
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
        ("M2 Review request", "full flow on Olist, rules ranking", "6-8 days", None),
        ("Gate A", "flow runs end to end, holdout readout", "", "GATE"),
        ("M3 Training", "trainer workflow, propensity model", "3-5 days", None),
        ("M4 Fraud check", "PaySim program, online scorer", "4-6 days", None),
        ("Gate B", "model beats rules at same ask budget", "", "GATE"),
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
                                         (None, "Effort = focused build days with AI help, review time included. Total about 25-34 days.")])
    render("fig5_timeline", "Milestones and gates", body)


if __name__ == "__main__":
    loop()
    architecture()
    api_mcp()
    training()
    timeline()
