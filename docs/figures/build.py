"""Build the repo's architecture and flow diagrams as SVG with the official AWS Architecture Icons.

Run: python3 docs/figures/build.py
The icon package is downloaded from AWS on first run, checked against its SHA-256 and cached outside
the repo (AWS_ICONS_DIR, default ~/.cache/ceap-aws-icons). The repo keeps only the built diagrams.
Each diagram is built twice: a wide copy for desktop and a narrow copy (two cards a line) for phones.
"""
import hashlib
import html
import os
import re
import urllib.request
import zipfile

OUT = os.path.dirname(os.path.abspath(__file__))
PACKAGE_URL = ("https://d1.awsstatic.com/onedam/marketing-channels/website/public/shared/"
               "architecture-icon-release/Icon-package_07312026.5846e92413caa21490223536cc97f1269e44fa92.zip")
PACKAGE_SHA256 = "d2d166c453526471749d520e0db022c459abef759d2946cf2dd1d1c992dc6526"
CACHE = os.environ.get("AWS_ICONS_DIR", os.path.expanduser("~/.cache/ceap-aws-icons"))

SVC = "Architecture-Service-Icons_07312026/"
RES = "Resource-Icons_07312026/"
GEN = RES + "Res_General-Icons/Res_48_Light/Res_"
GRP = "Architecture-Group-Icons_07312026/"
ICONS = {
    "apigw": SVC + "Arch_Networking-Content-Delivery/48/Arch_Amazon-API-Gateway_48.svg",
    "athena": SVC + "Arch_Analytics/48/Arch_Amazon-Athena_48.svg",
    "bedrock": SVC + "Arch_Artificial-Intelligence/48/Arch_Amazon-Bedrock_48.svg",
    "cloudfront": SVC + "Arch_Networking-Content-Delivery/48/Arch_Amazon-CloudFront_48.svg",
    "cognito": SVC + "Arch_Security-Identity/48/Arch_Amazon-Cognito_48.svg",
    "ddb": SVC + "Arch_Databases/48/Arch_Amazon-DynamoDB_48.svg",
    "eventbridge": SVC + "Arch_Application-Integration/48/Arch_Amazon-EventBridge_48.svg",
    "firehose": SVC + "Arch_Analytics/48/Arch_Amazon-Data-Firehose_48.svg",
    "glue": SVC + "Arch_Analytics/48/Arch_AWS-Glue_48.svg",
    "kms": SVC + "Arch_Security-Identity/48/Arch_AWS-Key-Management-Service_48.svg",
    "lambda": SVC + "Arch_Compute/48/Arch_AWS-Lambda_48.svg",
    "s3": SVC + "Arch_Storage/48/Arch_Amazon-Simple-Storage-Service_48.svg",
    "sagemaker": SVC + "Arch_Artificial-Intelligence/48/Arch_Amazon-SageMaker-AI_48.svg",
    "ses": SVC + "Arch_Business-Applications/48/Arch_Amazon-Simple-Email-Service_48.svg",
    "sfn": SVC + "Arch_Application-Integration/48/Arch_AWS-Step-Functions_48.svg",
    "sns": SVC + "Arch_Application-Integration/48/Arch_Amazon-Simple-Notification-Service_48.svg",
    "sqs": SVC + "Arch_Application-Integration/48/Arch_Amazon-Simple-Queue-Service_48.svg",
    "s3tables": RES + "Res_Storage/Res_Amazon-Simple-Storage-Service_S3-Tables_48.svg",
    "s3vectors": RES + "Res_Storage/Res_Amazon-Simple-Storage-Service_S3-Vectors_48.svg",
    "question": GEN + "Question_48_Light.svg",
    "scheduler": RES + "Res_Application-Integration/Res_Amazon-EventBridge_Scheduler_48.svg",
    "rule": RES + "Res_Application-Integration/Res_Amazon-EventBridge_Rule_48.svg",
    "users": GEN + "Users_48_Light.svg",
    "user": GEN + "Authenticated-User_48_Light.svg",
    "client": GEN + "Client_48_Light.svg",
    "internet": GEN + "Internet_48_Light.svg",
    "app": GEN + "Generic-Application_48_Light.svg",
    "search": GEN + "Magnifying-Glass_48_Light.svg",
    "shield": GEN + "Shield_48_Light.svg",
    "metrics": GEN + "Metrics_48_Light.svg",
    "gear": GEN + "Gear_48_Light.svg",
    "doc": GEN + "Document_48_Light.svg",
    "chat": GEN + "Chat_48_Light.svg",
    "code": GEN + "Source-Code_48_Light.svg",
    "git": GEN + "Git-Repository_48_Light.svg",
    "secrets": SVC + "Arch_Security-Identity/48/Arch_AWS-Secrets-Manager_48.svg",
    "cloudwatch": SVC + "Arch_Management-Tools/48/Arch_Amazon-CloudWatch_48.svg",
    "cloud": GRP + "AWS-Cloud-logo_32.svg",
}

W, ICON, GAP, PAD, LANE_GAP = 226, 40, 56, 28, 30
SUB_WRAP, TITLE_WRAP = 32, 18
INK, MUTED, LINE, PLAN = "#0f172a", "#475569", "#94a3b8", "#b45309"
BADGES = {"GATE": ("#fef3c7", "#a16207"), "PERSON": ("#dbeafe", "#1d4ed8"), "AI": ("#ede9fe", "#6d28d9"),
          "coming": ("#fff7ed", PLAN)}
FONT = "font-family=\"Helvetica, Arial, sans-serif\""


def package():
    """Return the open icon package, downloading and checking it on first use."""
    path = os.path.join(CACHE, "icons.zip")
    if not os.path.exists(path):
        os.makedirs(CACHE, exist_ok=True)
        urllib.request.urlretrieve(PACKAGE_URL, path)
    digest = hashlib.sha256(open(path, "rb").read()).hexdigest()
    if digest != PACKAGE_SHA256:
        raise SystemExit(f"icon package checksum {digest} does not match {PACKAGE_SHA256}")
    return zipfile.ZipFile(path)


def icon_body(pkg, key):
    """The icon's inner SVG with ids and titles dropped, so it can repeat in one file unchanged."""
    text = pkg.read(ICONS[key]).decode()
    view = re.search(r'viewBox="([^"]+)"', text).group(1)
    inner = re.sub(r"^.*?<svg[^>]*>|</svg>\s*$", "", text, flags=re.S)
    inner = re.sub(r"<title>.*?</title>", "", inner, flags=re.S)
    inner = re.sub(r'\s(id|xmlns:xlink)="[^"]*"', "", inner)
    return view, inner


def wrap(text, width):
    words, lines, line = text.split(), [], ""
    for w in words:
        if line and len(line) + 1 + len(w) > width:
            lines.append(line)
            line = w
        else:
            line = f"{line} {w}".strip()
    return lines + ([line] if line else [])


def card(icon, title, sub="", badge=None, planned=False, notes=(), coming=None):
    """A card; coming names the open spec 50 task that builds it, and draws it dashed with that badge."""
    if coming:
        badge, planned = f"coming, {coming}", True
    return {"icon": icon, "title": title, "sub": sub, "badge": badge, "planned": planned, "notes": list(notes)}


def lane(name, *cards, planned=False, labels=()):
    """A left-to-right flow. labels[i] names the arrow after card i."""
    return {"name": name, "cards": list(cards), "planned": planned, "labels": list(labels)}


def card_height(c):
    t = len(wrap(c["title"], TITLE_WRAP))
    s = len(wrap(c["sub"], SUB_WRAP))
    n = sum(len(wrap(x, SUB_WRAP)) for x in c["notes"])
    return 14 + max(ICON, t * 17) + (8 + s * 15 if s else 0) + (6 + n * 14 if n else 0) + 12


class Svg:
    def __init__(self, pkg):
        self.pkg, self.parts, self.used = pkg, [], {}

    def text(self, x, y, s, size=12, weight="normal", color=INK, anchor="start"):
        self.parts.append(f'<text x="{x}" y="{y}" font-size="{size}" font-weight="{weight}" fill="{color}" '
                          f'text-anchor="{anchor}" {FONT}>{html.escape(s)}</text>')

    def icon(self, key, x, y):
        if key not in self.used:
            self.used[key] = icon_body(self.pkg, key)
        view, _ = self.used[key]
        self.parts.append(f'<use href="#i-{key}" x="{x}" y="{y}" width="{ICON}" height="{ICON}"/>')

    def defs(self):
        out = []
        for key, (view, inner) in self.used.items():
            out.append(f'<symbol id="i-{key}" viewBox="{view}">{inner}</symbol>')
        return "<defs>" + "".join(out) + "</defs>"

    def card(self, c, x, y, h):
        dash = ' stroke-dasharray="6 4"' if c["planned"] else ""
        stroke = PLAN if c["planned"] else "#cbd5e1"
        self.parts.append(f'<rect x="{x}" y="{y}" width="{W}" height="{h}" rx="10" fill="#ffffff" '
                          f'stroke="{stroke}" stroke-width="1.4"{dash}/>')
        self.icon(c["icon"], x + 12, y + 12)
        ty = y + 12 + 14
        for line in wrap(c["title"], TITLE_WRAP):
            self.text(x + 12 + ICON + 10, ty, line, size=13.5, weight="bold")
            ty += 17
        sy = y + 14 + max(ICON, len(wrap(c["title"], TITLE_WRAP)) * 17) + 20
        for line in wrap(c["sub"], SUB_WRAP):
            self.text(x + 12, sy, line, size=12, color=MUTED)
            sy += 15
        if c["notes"]:
            sy += 4
            for note in c["notes"]:
                for line in wrap(note, SUB_WRAP):
                    self.text(x + 12, sy, line, size=11.5, color=INK)
                    sy += 14
        badge = c["badge"]
        if badge:
            bg, fg = BADGES[badge.split(",")[0]]
            bw = 9 + len(badge) * 7
            self.parts.append(f'<rect x="{x + W - bw - 10}" y="{y - 9}" width="{bw}" height="18" rx="9" '
                              f'fill="{bg}" stroke="{fg}" stroke-width="1"/>')
            self.text(x + W - bw / 2 - 10, y + 4, badge, size=10, weight="bold", color=fg, anchor="middle")

    def arrow(self, points, planned=False, label=None, label_at=None):
        color = PLAN if planned else LINE
        dash = ' stroke-dasharray="6 4"' if planned else ""
        d = "M" + " L".join(f"{px},{py}" for px, py in points)
        self.parts.append(f'<path d="{d}" fill="none" stroke="{color}" stroke-width="1.8"{dash} '
                          f'marker-end="url(#{"ap" if planned else "a"})"/>')
        if label and label_at:
            lines = wrap(label, 10)
            for i, line in enumerate(lines):
                self.text(label_at[0], label_at[1] - 6 - (len(lines) - 1 - i) * 13, line,
                          size=11, color=MUTED, anchor="middle")


def render(pkg, name, title, lanes, legend, per_line):
    svg = Svg(pkg)
    width = PAD * 2 + per_line * W + (per_line - 1) * GAP + 24
    y = PAD + 20
    for line in wrap(title, int((width - 2 * PAD) / 9.5)):
        svg.text(PAD, y, line, size=17, weight="bold")
        y += 22
    y += 4
    for ln in lanes:
        y += 8
        svg.text(PAD, y, ln["name"].upper(), size=11.5, weight="bold", color=PLAN if ln["planned"] else MUTED)
        y += 22
        cards = ln["cards"]
        chunks = [cards[i:i + per_line] for i in range(0, len(cards), per_line)]
        prev = None
        index = 0
        for chunk in chunks:
            h = max(card_height(c) for c in chunk)
            x = PAD + 12
            for c in chunk:
                planned = ln["planned"] or c["planned"]
                label = ln["labels"][index - 1] if 0 < index <= len(ln["labels"]) else None
                if prev:
                    px, py, ph, pplanned = prev
                    mid_y = y + h / 2
                    if py == y:
                        svg.arrow([(px + W, py + min(ph, h) / 2), (x - 4, py + min(ph, h) / 2)],
                                  planned or pplanned, label, ((px + W + x) / 2, py + min(ph, h) / 2))
                    else:
                        turn = py + ph + LANE_GAP / 2 + 2
                        svg.arrow([(px + W / 2, py + ph), (px + W / 2, turn), (x + W / 2, turn), (x + W / 2, y - 12)],
                                  planned or pplanned, label, (x + W / 2 + 60, turn + 4))
                svg.card(dict(c, planned=planned), x, y, h)
                prev = (x, y, h, planned)
                x += W + GAP
                index += 1
            y += h + LANE_GAP
        y += 6
    y += 4
    for key, text in legend:
        if key in BADGES:
            bg, fg = BADGES[key]
            bw = 9 + len(key) * 7
            svg.parts.append(f'<rect x="{PAD}" y="{y - 13}" width="{bw}" height="18" rx="9" fill="{bg}" '
                             f'stroke="{fg}" stroke-width="1"/>')
            svg.text(PAD + bw / 2, y, key, size=10, weight="bold", color=fg, anchor="middle")
            tx = PAD + bw + 8
        elif key == "dashed":
            svg.parts.append(f'<path d="M{PAD},{y - 4} L{PAD + 40},{y - 4}" stroke="{PLAN}" stroke-width="1.8" '
                             f'stroke-dasharray="6 4"/>')
            tx = PAD + 48
        else:
            tx = PAD
        for i, line in enumerate(wrap(text, 2 * SUB_WRAP if per_line > 2 else SUB_WRAP + 8)):
            svg.text(tx, y + i * 15, line, size=12, color=MUTED)
        y += 15 * len(wrap(text, 2 * SUB_WRAP if per_line > 2 else SUB_WRAP + 8)) + 8
    height = y + PAD
    markers = (f'<marker id="a" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">'
               f'<path d="M0,0 L10,5 L0,10 z" fill="{LINE}"/></marker>'
               f'<marker id="ap" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">'
               f'<path d="M0,0 L10,5 L0,10 z" fill="{PLAN}"/></marker>')
    body = "".join(svg.parts)
    doc = (f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height:.0f}" '
           f'viewBox="0 0 {width} {height:.0f}" role="img" aria-label="{html.escape(title)}">'
           f'<title>{html.escape(title)}</title>{svg.defs().replace("</defs>", markers + "</defs>")}'
           f'<rect width="100%" height="100%" fill="#ffffff"/>{body}</svg>\n')
    path = os.path.join(OUT, name + ".svg")
    open(path, "w").write(doc)
    print(path, width, f"{height:.0f}")


BUILT = [("dashed", "Planned, not built yet. Solid cards and arrows are built.")]


def main_flow():
    return ("How CEAP flows: from your data to a measured action", [
        lane("Built",
             card("s3tables", "Your data", "In your own AWS account."),
             card("glue", "Understand", "Stories, checks and models."),
             card("bedrock", "Brief", "Written by CEAP, every number checked.", badge="AI"),
             card("search", "Pick targets", "A model recipe picks zone-hours or buyers."),
             card("app", "Send", "To your dispatch system or app."),
             card("metrics", "Measure", "Against control zone-hours.")),
    ], [("AI", "An LLM phrases. Code supplies every number.")])


def pipelines():
    return ("Three pipelines per model: each a chain of blocks you can swap", [
        lane("Experiment",
             card("search", "Sample", "A sample of the data."),
             card("gear", "Trials under a cap", "At most 8 settings, under a cost cap."),
             card("metrics", "Compare", "The trials side by side."),
             card("user", "Promote", "The best setting goes on.")),
        lane("Weekly training",
             card("doc", "Target", "What the model must predict."),
             card("glue", "Train", "In Glue, on the new data."),
             card("metrics", "Judge on a later window", "Better than the live model?"),
             card("shield", "Accept", "Only a better model goes live.")),
        lane("Daily scoring",
             card("glue", "Score", "Each target, every day."),
             card("shield", "Filter", "No repeats, no opted-out drivers."),
             card("search", "Select", "The targets to act on."),
             card("app", "Send", "Through the executors and budgets."),
             card("metrics", "Measure", "Against the control group.")),
    ], [(None, "Each block writes a checked output; a swapped block must fit the same contract.")])


def flow():
    return ("The flow: find a gap, pick the cheapest action that closes it", [
        lane("Every program, every run",
             card("search", "1 Find gaps", "What is missing or wrong, and where."),
             card("shield", "2 Eligibility", "Remove gaps that must not be acted on."),
             card("metrics", "3 Choose action", "Best value minus cost, per gap.", badge="AI"),
             card("gear", "4 Arbitrate", "Budgets across programs: asks, spend, reruns."),
             card("app", "5 Execute", "Ask, auto-fill, enrich, fix, hold or route."),
             card("doc", "6 Capture", "Answers, filled values and job results."),
             card("user", "7 Measure", "Did the gap close? Compare with the control group.")),
    ], [("AI", "A model scores the options. Code decides."),
        (None, "Each program is one YAML spec on these 7 steps.")])


def architecture_front():
    return ("Architecture 1 of 2: how people and agents reach CEAP", [
        lane("People",
             card("users", "Web GUI and CLI", "React GUI, Go command line tool."),
             card("cloudfront", "CloudFront", "Serves the web app."),
             card("cognito", "Cognito", "Sign-in and tokens."),
             card("apigw", "API Gateway", "HTTP API, OpenAPI 3.1 contract."),
             card("lambda", "api Lambda", "One Go service layer for every caller."),
             card("ddb", "DynamoDB state", "Datasets, runs, models, budgets, audit log."),
             labels=["HTTPS"]),
        lane("AI agents",
             card("client", "MCP client", "Kiro, Claude or any MCP client."),
             card("lambda", "mcp Lambda", "Tools from tagged OpenAPI operations. Same service layer."),
             card("bedrock", "Bedrock", "Stories, roles, program drafts. No personal values.", badge="AI"),
             labels=["MCP"]),
        lane("A program run",
             card("scheduler", "EventBridge Scheduler", "Daily, or on a new version."),
             card("sfn", "Run workflow", "ceap-<stage>-run"),
             card("glue", "Gap job", "Glue Spark: the program's gap SQL."),
             card("lambda", "Chooser and arbiter", "Best action per gap within budgets. Holdout kept."),
             card("user", "First run approval", "A person approves each new program version.", badge="PERSON"),
             card("lambda", "executor Lambda", "One executor per action kind."),
             card("ses", "SES, SNS and apps", "Email, push, Slack, GitHub, webhooks."),
             card("firehose", "Data Firehose", "Results come back as events.")),
        lane("Long work",
             card("sqs", "Work queue", "SQS, with a dead-letter queue."),
             card("lambda", "worker Lambda", "Long pulls and loads, off the API path.")),
        lane("Ask in your own words (milestone 47)",
             card("client", "GUI or MCP client", "One free-text ask. MCP tool ask_ceap."),
             card("lambda", "api Lambda", "The caller's team reach. Same service layer."),
             card("s3vectors", "Bedrock knowledge base", "What CEAP understood, on S3 Vectors. No rows."),
             card("athena", "Athena", "Checked SQL gives every number.", badge="GATE")),
    ], BUILT + [("AI", "An LLM proposes. A person or code decides."),
                ("PERSON", "A person must do this step."),
                ("GATE", "The cost check and the leak checks run first."),
                (None, "Architecture 2 of 2 shows the data plane. No always-on endpoints or clusters.")])


def architecture_data():
    return ("Architecture 2 of 2: how data gets in, is checked and is queried", [
        lane("Upload",
             card("users", "GUI or CLI upload", "One file. Over 1 GiB goes up in parts."),
             card("lambda", "api Lambda", "Presigned URLs, parts, resume and abort."),
             card("s3", "Landing bucket", "ceap-<stage>-landing-<account>")),
        lane("Import from S3 or a URL",
             card("internet", "Your S3 bucket or a URL", "Your bucket, AWS Open Data, or a public https URL."),
             card("sfn", "Import workflow", "ceap-<stage>-import"),
             card("lambda", "Cost check", "Refuses a copy over the team budget.", badge="GATE"),
             card("lambda", "copier Lambda", "Server-side copy. No byte through the API."),
             card("lambda", "verify Lambda", "Checks the SHA-256 of each file."),
             card("s3", "Landing bucket", "imports/ prefix")),
        lane("Ingest",
             card("rule", "EventBridge rule", "A new file in the landing bucket."),
             card("sfn", "Ingest workflow", "ceap-<stage>-ingest"),
             card("lambda", "Cost check", "Sizes workers from the rows, then reserves.", badge="GATE"),
             card("glue", "Ingest and profile", "Glue Spark: file to Iceberg, column profiles."),
             card("s3tables", "S3 Tables", "Iceberg tables in ceap-<stage>-tables."),
             card("lambda", "proposer Lambda", "Story and roles from the profile.", badge="AI")),
        lane("Personal values",
             card("glue", "Personal split", "Names, phones and ids leave the shared tables."),
             card("s3tables", "Personal bucket", "ceap-<stage>-personal. Shared tables keep hashes."),
             card("kms", "Own KMS key", "Only the loading job writes. Only the send step reads.")),
        lane("Checks",
             card("sfn", "Checks workflow", "Waits when Glue is busy. Says why a check did not run."),
             card("glue", "Checks, anomaly, cube", "Built-in checks, unusual rows, the story cube."),
             card("ddb", "Findings", "Each finding with the cheapest fix.")),
        lane("Understand with models",
             card("rule", "Cube ready, or daily", "A built cube, or the 04:00 UTC catch-up."),
             card("sfn", "Understand workflow", "ceap-<stage>-understand-with-models"),
             card("lambda", "Cost check", "Reserves each finder before it runs.", badge="GATE"),
             card("glue", "Four finders", "Forecast, groups, unusual rows, what changed."),
             card("bedrock", "Analyst", "Ideas, each checked on data the brief did not use.", badge="AI"),
             card("ddb", "Findings and actions", "Proposed actions, and the run timeline.")),
        lane("Logs",
             card("sfn", "Log run workflow", "ceap-<stage>-logrun"),
             card("glue", "Log mining", "Lines to event types."),
             card("sfn", "Ingest workflow", "Events load like any file.")),
        lane("Questions",
             card("lambda", "Question engine", "Roles, grammar per shape, change test, rank."),
             card("athena", "Cube queries", "Templates with filled slots. Stops at 1 USD.", badge="GATE"),
             card("bedrock", "Words", "Aggregates only. Every number checked.", badge="AI"),
             card("ddb", "Asked questions", "ASKED# per version and role.")),
        lane("Outside data",
             card("internet", "Outside sources", "Weather, TLC zones, for-hire trips. License checked.", badge="GATE"),
             card("sfn", "Import workflow", "A person starts the copy from its estimate."),
             card("lambda", "api Lambda", "Reads the zone polygons into pairs that touch."),
             card("athena", "Joins on the cube", "Day, place and base grains. Never the raw trips.")),
        lane("Business actions",
             card("lambda", "api Lambda", "One action per lever, under its goal. Ask check."),
             card("athena", "Guidance plan", "Pairs that do not touch. A/A power check. Replay.", badge="GATE"),
             card("ddb", "Guidance test", "GUIDANCE# window. Reads only new dates."),
             card("sfn", "Route executor", "Sends the zone list to your system.")),
        lane("Query",
             card("lambda", "api Lambda", "Pages, checks and pins."),
             card("athena", "Athena workgroups", "ceap-<stage>: at most 100 rows. Heavy: gated. Personal."),
             card("s3tables", "S3 Tables", "Iceberg tables.")),
        lane("Cost",
             card("rule", "Glue state change", "An EventBridge rule on each job end."),
             card("lambda", "Settle Lambda", "Real cost from the job's DPU seconds."),
             card("ddb", "Team budget", "Units, limits and use per team.")),
    ], [("GATE", "The cost check runs before every Glue job, copy and heavy query; a source needs a license."),
        ("AI", "An LLM proposes. A person confirms.")])


def models():
    return ("How CEAP learns, repairs and scores: one training path in Glue", [
        lane("A first model, by itself (milestone 44c)",
             card("s3tables", "New data version", "Ingest, checks and mining finished."),
             card("search", "Label column found", "For example is_fraud: 105,740 of 24,937,300 card payments."),
             card("athena", "Count per window", "At least 500 train and 100 test positives.", badge="GATE"),
             card("sfn", "Brain learn workflow", "ceap-<stage>-brainlearn. Hard cap 0.50 USD.", badge="GATE"),
             card("glue", "Train and judge", "XGBoost in Glue. PR-AUC and recall at the alert budget, against the rules."),
             card("client", "Proposal card", "Measured numbers, class balance and cost."),
             card("user", "Accept", "Nothing scores or acts before this.", badge="PERSON"),
             card("ddb", "Champion", "Scored on each new version.")),
        lane("Train a program model",
             card("scheduler", "EventBridge Scheduler", "Weekly, or on demand."),
             card("sfn", "Train workflow", "ceap-<stage>-train"),
             card("glue", "Features and train", "Point in time. XGBoost in Glue."),
             card("lambda", "Judge", "Beats the champion at the same budget? Calibration at most 0.05.", badge="GATE")),
        lane("Stage slots (milestone 44d)",
             card("gear", "Default stage", "Features and model stages that ship with CEAP."),
             card("app", "Slot app", "Replaces one stage, for example features-sql."),
             card("shield", "Slot role", "No raw personal columns, no egress, no test labels.", badge="GATE"),
             card("lambda", "Same gates", "Judged against the default. PaySim fraud: PR-AUC 0.994 against 0.953.",
                  badge="GATE")),
        lane("Score and watch",
             card("s3", "trees.json", "The champion's model file."),
             card("glue", "Batch score job", "Glue Spark, on each new version."),
             card("glue", "Monitor job", "Drift and model health."),
             card("lambda", "Go scorer Lambda", "Online scores in shadow.")),
        lane("Repair ladder, cheapest first",
             card("gear", "Rung 0: the rule decides", "When the rule beats the model.", badge="GATE"),
             card("metrics", "Rung 1: recalibrate", "A new isotonic map.", badge="GATE"),
             card("metrics", "Rung 2: retune the threshold", "A new risk cut.", badge="GATE"),
             card("glue", "Rung 3: retrain", "The Monday relearn, with replay.", badge="GATE"),
             card("user", "Rungs 4 and 5", "Fix features or a new model.", badge="PERSON")),
    ], [("GATE", "Nothing moves on unless it passes: counts, a cost cap, or a test on records it did not see."),
        ("PERSON", "A person must do this step."),
        (None, "No SageMaker: milestone 42 removed it.")])


def insight():
    return ("From data to a measured action: the data story, questions and guidance", [
        lane("The data story (milestone 46a)",
             card("s3tables", "New data version", "Each version, every shape: trips, customers, payments, logs."),
             card("glue", "Cube step", "One full-data pass, a grain per shape. At most 0.50 USD.", badge="GATE"),
             card("shield", "Clean rules", "Impossible rows named and left out of every query."),
             card("doc", "Data story", "At most six statements, each with its number, denominator and SQL.")),
        lane("Questions (milestone 46b)",
             card("user", "Goal and role", "Three roles per shape. The owner picks one."),
             card("question", "Question grammar", "For trips: time by place by money."),
             card("metrics", "Method ladder", "Aggregate, change test, model, holdout test."),
             card("search", "Rank", "Value times confidence times actionability."),
             card("bedrock", "Words", "Cube aggregates only. Every number checked.", badge="AI")),
        lane("Outside data (milestone 46c)",
             card("internet", "Outside source", "Weather, taxi zones, for-hire trips.", badge="GATE"),
             card("athena", "Joined on the cube", "Day, place and base grains. Never the raw rows."),
             card("doc", "Need check", "A proposal only when a question rises in readiness.")),
        lane("Business actions (milestone 46d)",
             card("app", "Action under the goal", "One lever per goal, with the ask check."),
             card("athena", "Guidance plan", "15 zone pairs that do not touch. A/A power check.", badge="GATE"),
             card("user", "Approve", "A person approves the first run.", badge="PERSON"),
             card("sfn", "Route executor", "Sends the zone list to your system."),
             card("metrics", "Readout", "Reads only new dates. Labelled observed, estimated or proven.")),
    ], [("AI", "An LLM phrases. Code supplies every number."),
        ("GATE", "The cost check, the power check or the license check runs first."),
        ("PERSON", "A person must do this step.")])


def ask_built():
    return ("Built in milestone 47: ask CEAP in your own words", [
        lane("Keep what CEAP understood",
             card("lambda", "Mining ends", "MineQuestions, or a stored question set, starts the refresh."),
             card("lambda", "Entry builder", "Meanings, keys, stories, findings, answers. Stored records only.",
                  badge="GATE"),
             card("s3vectors", "Knowledge base", "Bedrock, on S3 Vectors. Each entry tagged by version and datasets.")),
        lane("Answer one ask",
             card("client", "GUI or agent", "One free-text ask. MCP tool ask_ceap."),
             card("lambda", "api Lambda", "The caller's reach decides the datasets."),
             card("s3vectors", "Retrieve", "Filtered on those datasets, then checked again in code."),
             card("bedrock", "Query plan", "A stored question id or a typed plan. No SQL text from the model.",
                  badge="AI"),
             card("shield", "SQL check", "No keys or personal columns. At least 20 rows a group.", badge="GATE"),
             card("athena", "Athena", "Under the athena budget kind; base tables through the heavy runner.",
                  badge="GATE"),
             card("chat", "Answer card", "How CEAP read it, the numbers code wrote, the strength label and the SQL.")),
    ], BUILT + [("AI", "An LLM proposes. Code checks it."),
                ("GATE", "Leak checks and the cost check run first."),
                (None, "130 test asks over six datasets, 3 phrasings by 3 runs: 0 confident wrong answers.")])


def drawings():
    return ("Built in milestone 45: CEAP draws what it understood and the flows it runs, in your words", [
        lane("How each picture is drawn",
             card("lambda", "Live state", "The API reads what CEAP keeps now. No stored drawing."),
             card("app", "Drawings app", "Installed by default. Lays out only; reads no rows."),
             card("client", "Card picture", "Your words in the customer view. AWS icons in the engineer view.")),
        lane("What CEAP understood about NYC taxi, as dev shows it",
             card("doc", "Taxi rides 2011-2016", "962,681,221 taxi rides, events in time."),
             card("metrics", "Zone and hour summary", "Built from 962,681,221 taxi rides."),
             card("gear", "Taxi-tip model (weak)", "Scores each taxi ride.", badge="GATE"),
             card("chat", "1 action", "In Actions.", badge="PERSON")),
        lane("The flows of the shop family, as dev shows them",
             card("rule", "When new data lands", "Read, load, profile, check, summary, ask, mark ready."),
             card("glue", "Check models", "Typical 4 min, 0.08 USD a run."),
             card("scheduler", "Every Monday: relearn", "Typical 5 min, measured from the job run."),
             card("user", "Weekly campaign", "Waits for you: approve the run.", badge="PERSON")),
    ], [("PERSON", "A person must do this step."), ("GATE", "It passed a gate before anything uses it."),
        (None, "Titles and numbers from dev on 2026-12-19. The app draws from live data, never by hand.")])


def api_mcp():
    return ("API and MCP: two doors to the same service", [
        lane("People and code",
             card("client", "GUI, scripts, CI", "JSON over HTTPS."),
             card("apigw", "REST API", "OpenAPI 3.1. Server code from oapi-codegen."),
             card("lambda", "Service layer", "One Go code path for every caller.")),
        lane("AI agents",
             card("client", "MCP client", "Streamable HTTP or stdio."),
             card("lambda", "MCP server", "Tools from tagged OpenAPI operations."),
             card("lambda", "Service layer", "Same checks, same audit log.")),
        lane("CEAP as a client",
             card("lambda", "Execute step", "A route or fix action."),
             card("git", "Other MCP servers", "GitHub, Slack. No custom connector code."),
             card("firehose", "Capture", "Written back as a result.")),
    ], [(None, "The API is the contract. MCP is a thin adapter with no logic of its own.")])


def journey():
    return ("Onboarding: the same 8 stages from the GUI, the API or an agent", [
        lane("Stages",
             card("gear", "1 Deploy", "One cdk deploy, an admin user. About 20 min.", badge="PERSON"),
             card("s3", "2 Connect data", "Upload, S3 or URL import. About 2 min.",
                  notes=["API: POST /datasets", "Agent: none, a person does it"]),
             card("search", "3 Confirm meaning", "Keys, time, personal columns. About 5 min.", badge="AI",
                  notes=["API: PATCH /datasets/{id}/schema", "Agent: explain_dataset"]),
             card("doc", "4 Set a goal", "A template or plain words. About 5 min.", badge="AI",
                  notes=["API: POST /programs", "Agent: draft_program"]),
             card("metrics", "5 Preview", "Gaps, actions, cost. Nothing runs. About 1 min.",
                  notes=["API: POST /programs/{id}/preview", "Agent: preview_actions"]),
             card("app", "6 Connect actions", "Email, webhook, MCP tool, budgets. About 15 min.",
                  notes=["API: PUT /programs/{id}/actions", "Agent: none, a person does it"]),
             card("user", "7 Approve", "The first run, by hand. 1 click.", badge="PERSON",
                  notes=["API: POST /runs/{id}/approve", "Agent: needs a person's token"]),
             card("chat", "8 Results", "Closed gaps, accuracy, uplift.",
                  notes=["API: GET /programs/{id}/readout", "Agent: get_readout"])),
    ], [("AI", "An LLM proposes. The person confirms."),
        ("PERSON", "A person must do this step."),
        (None, "Times are targets on the sample data, not measurements.")])


def appstore():
    return ("App Store: install once, act only through the core", [
        lane("Install",
             card("doc", "App folder", "app.yaml and its assets."),
             card("ddb", "App registry", "Validates permissions and secrets."),
             card("code", "Enable per program", "The program spec names app:<id>."),
             card("lambda", "Per-app stack", "ceap-<stage>-app-<id>, own role and secrets."),
             labels=["install", "", "deploy"]),
        lane("Run",
             card("metrics", "Chooser", "Picks the kind and the channel."),
             card("gear", "Arbiter", "Budgets and holdout."),
             card("user", "Approval", "A person approves the first run.", badge="PERSON"),
             card("app", "The app acts", "A Lambda app, or an outside app over HTTPS with HMAC."),
             card("apigw", "POST /results", "Answers, fills and statuses."),
             labels=["", "", "signed call", "result"]),
    ], [(None, "Apps extend the six action kinds. The core keeps budgets, approval and the holdout.")])


DIAGRAMS = {
    "main-flow": main_flow, "pipelines": pipelines,
    "flow": flow, "architecture-front": architecture_front, "architecture-data": architecture_data,
    "models": models, "insight": insight, "ask-47": ask_built,
    "drawings-45": drawings, "api-mcp": api_mcp, "journey": journey, "appstore": appstore,
}

if __name__ == "__main__":
    pkg = package()
    for name, build in DIAGRAMS.items():
        title, lanes, legend = build()
        render(pkg, name, title, lanes, legend, per_line=4)
        render(pkg, name + "-narrow", title, lanes, legend, per_line=2)
