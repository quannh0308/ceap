"""Card-style diagrams (icon, title, role, badge, dashed groups) rendered to PNG with headless Chromium."""
import base64, os, subprocess, sys
import diagrams.aws.compute as compute
import diagrams.aws.database as database
import diagrams.aws.storage as storage
import diagrams.aws.integration as integration
import diagrams.aws.analytics as analytics
import diagrams.aws.general as general
import diagrams.aws.network as network
import diagrams.aws.ml as ml
import diagrams.aws.security as security

OUT = os.path.dirname(os.path.abspath(__file__))
RES = os.path.join(os.path.dirname(os.path.dirname(compute.__file__)), "..", "resources")
SHELL = os.path.expanduser("~/.cache/ms-playwright/chromium_headless_shell-1243/chrome-headless-shell-linux64/chrome-headless-shell")


def aws(cls):
    path = os.path.normpath(os.path.join(RES, cls._icon_dir.replace("resources/", ""), cls._icon))
    return "data:image/png;base64," + base64.b64encode(open(path, "rb").read()).decode()


ICON = {
    "ecs": aws(compute.ECS), "lambda": aws(compute.Lambda), "ddb": aws(database.Dynamodb),
    "s3": aws(storage.S3), "sns": aws(integration.SNS), "sqs": aws(integration.SQS),
    "kinesis": aws(analytics.KinesisDataStreams), "users": aws(general.Users), "client": aws(general.Client),
    "sfn": aws(integration.StepFunctions), "eb": aws(integration.Eventbridge), "apigw": aws(network.APIGateway),
    "cf": aws(network.CloudFront), "bedrock": aws(ml.Bedrock), "cognito": aws(security.Cognito), "athena": aws(analytics.Athena), "glue": aws(analytics.Glue), "sagemaker": aws(ml.Sagemaker), "firehose": aws(analytics.KinesisDataFirehose), "sched": aws(integration.EventbridgeScheduler) if hasattr(integration, "EventbridgeScheduler") else aws(integration.Eventbridge),
}
GLYPH = {  # simple white glyphs on a coloured tile, for non-AWS parts
    "upload": "<path d='M12 4l6 6h-4v6h-4v-6H6z M5 18h14v2H5z'/>",
    "image": "<path d='M4 5h16v14H4z M6 16l4-5 3 4 2-2 3 3z' fill-rule='evenodd'/>",
    "server": "<path d='M5 5h14v5H5z M5 13h14v5H5z M7 7h2v1H7z M7 15h2v1H7z'/>",
    "shield": "<path d='M12 3l7 3v5c0 5-3 8-7 10-4-2-7-5-7-10V6z'/>",
    "check": "<path d='M9 16l-4-4 1.5-1.5L9 13l8.5-8.5L19 6z'/>",
    "gate": "<path d='M12 3l9 9-9 9-9-9z'/>",
    "num": "",
    "robot": "<path d='M9 3h6v2h-2v2h5a2 2 0 012 2v8a2 2 0 01-2 2H6a2 2 0 01-2-2V9a2 2 0 012-2h5V5H9z M8 11h2v2H8z M14 11h2v2h-2z M9 15h6v1.5H9z'/>",
    "doc": "<path d='M6 3h8l4 4v14H6z M8 10h8v1.5H8z M8 13h8v1.5H8z M8 16h5v1.5H8z'/>",
    "plug": "<path d='M9 3h2v4h2V3h2v4h1a1 1 0 011 1v3a5 5 0 01-4 4.9V21h-2v-5.1A5 5 0 017 11V8a1 1 0 011-1h1z'/>",
    "search": "<path d='M10 4a6 6 0 014.8 9.6l4.6 4.6-1.4 1.4-4.6-4.6A6 6 0 1110 4zm0 2a4 4 0 100 8 4 4 0 000-8z'/>",
    "chart": "<path d='M4 19h16v2H4z M6 11h3v7H6z M11 6h3v12h-3z M16 13h3v5h-3z'/>",
}
COL = {"grey": "#64748b", "blue": "#2563eb", "purple": "#7c3aed", "orange": "#c2410c", "green": "#047857",
       "red": "#b91c1c", "teal": "#0f766e", "amber": "#b45309"}
BADGE = {"NEW": ("#dcfce7", "#15803d"), "CHANGED": ("#ffedd5", "#c2410c"), "REMOVED": ("#fee2e2", "#b91c1c"),
         "RISK": ("#fee2e2", "#b91c1c"), "GATE": ("#fef3c7", "#a16207"), "DONE": ("#dbeafe", "#1d4ed8"), "AI": ("#ede9fe", "#6d28d9")}

CSS = """
body{margin:0;background:#fff;font-family:'Inter','Helvetica Neue',Arial,sans-serif;color:#0f172a}
.fig{display:inline-block;padding:22px 26px}
.title{font-size:17px;font-weight:700;margin:0 0 14px 2px}
.row{display:flex;align-items:center;margin:0 0 14px 0}
.rowlabel{width:96px;font-size:12px;font-weight:700;color:#475569;text-transform:uppercase;letter-spacing:.04em}
.group{border:1.6px dashed;border-radius:12px;padding:26px 12px 12px;position:relative;display:flex;align-items:center}
.gtitle{position:absolute;top:7px;left:12px;font-size:12px;font-weight:700}
.stack{display:flex;flex-direction:column;gap:10px}
.card{background:#fff;border:1px solid #d7dde5;border-radius:10px;box-shadow:0 1px 3px rgba(15,23,42,.10);
      width:184px;min-height:62px;padding:10px 11px;position:relative;box-sizing:border-box}
.card.bad{border-color:#fca5a5}
.ic{width:30px;height:30px;border-radius:7px;display:block;margin-bottom:7px}
.tile{width:30px;height:30px;border-radius:7px;display:flex;align-items:center;justify-content:center;margin-bottom:7px;
      color:#fff;font-weight:700;font-size:15px}
.ct{font-size:13px;font-weight:700;line-height:1.25;overflow-wrap:anywhere}
.cs{font-size:11px;color:#64748b;margin-top:2px;line-height:1.3}
.badge{position:absolute;top:9px;right:9px;font-size:9.5px;font-weight:700;border-radius:999px;padding:2px 7px;border:1px solid}
.arrow{display:flex;flex-direction:column;align-items:center;min-width:52px;padding:0 4px}
.al{font-size:10.5px;color:#475569;margin-bottom:2px;white-space:nowrap}
.al.red{color:#b91c1c;font-weight:700}
.gap{width:40px}
.load{margin-top:7px;font-size:10.5px;font-weight:700;padding:3px 7px;border-radius:5px;line-height:1.3}
.legend{display:flex;gap:22px;font-size:11.5px;color:#475569;margin:6px 0 0 98px;align-items:center}
.legend span.b{font-size:9.5px;font-weight:700;border-radius:999px;padding:2px 7px;border:1px solid;margin-right:6px}
"""


LOAD = {"low": ("#dcfce7", "#15803d"), "watch": ("#fef3c7", "#a16207"), "high": ("#fee2e2", "#b91c1c"), "none": ("#f1f5f9", "#475569")}


def card(title, sub="", icon=None, glyph=None, color="blue", badge=None, num=None, bad=False, load=None):
    if icon:
        ic = f"<img class='ic' src='{ICON[icon]}'>"
    else:
        inner = str(num) if num is not None else (
            f"<svg width='20' height='20' viewBox='0 0 24 24' fill='#fff'>{GLYPH[glyph]}</svg>")
        ic = f"<div class='tile' style='background:{COL[color]}'>{inner}</div>"
    b = ""
    if badge:
        bg, fg = BADGE[badge]
        b = f"<span class='badge' style='background:{bg};color:{fg};border-color:{fg}55'>{badge}</span>"
    ld = ""
    if load:
        bg, fg = LOAD[load[0]]
        ld = f"<div class='load' style='background:{bg};color:{fg}'>{load[1]}</div>"
    return f"<div class='card{' bad' if bad else ''}'>{b}{ic}<div class='ct'>{title}</div><div class='cs'>{sub}</div>{ld}</div>"


def arrow(label="", red=False, dashed=False):
    color = "#b91c1c" if red else "#94a3b8"
    dash = "stroke-dasharray='5,4'" if dashed else ""
    return (f"<div class='arrow'><div class='al{' red' if red else ''}'>{label}</div>"
            f"<svg width='100%' height='12' viewBox='0 0 60 12' preserveAspectRatio='none'>"
            f"<line x1='0' y1='6' x2='52' y2='6' stroke='{color}' stroke-width='1.8' {dash}/>"
            f"<path d='M50 1l10 5-10 5z' fill='{color}'/></svg></div>")


def group(title, color, *items, bg=None):
    tint = bg or COL[color] + "0d"
    return (f"<div class='group' style='border-color:{COL[color]}99;background:{tint}'>"
            f"<div class='gtitle' style='color:{COL[color]}'>{title}</div>{''.join(items)}</div>")


def stack(*cards):
    return f"<div class='stack'>{''.join(cards)}</div>"


def row(label, *parts):
    return f"<div class='row'><div class='rowlabel'>{label}</div>{''.join(parts)}</div>"


def legend(items):
    out = []
    for name, text in items:
        if name:
            bg, fg = BADGE[name]
            out.append(f"<div><span class='b' style='background:{bg};color:{fg};border-color:{fg}55'>{name}</span>{text}</div>")
        else:
            out.append(f"<div>{text}</div>")
    return f"<div class='legend'>{''.join(out)}</div>"


def render(name, title, body):
    html = f"<html><head><style>{CSS}</style></head><body><div class='fig'><div class='title'>{title}</div>{body}</div></body></html>"
    src = os.path.join(OUT, name + ".html")
    open(src, "w").write(html)
    png = os.path.join(OUT, name + ".png")
    subprocess.run([SHELL, "--no-sandbox", "--hide-scrollbars", "--force-device-scale-factor=2",
                    "--window-size=3000,1400", f"--screenshot={png}", "file://" + src],
                   check=True, capture_output=True)
    subprocess.run(['convert', png, '-trim', '-bordercolor', 'white', '-border', '40', png], check=True)
    print(png, subprocess.run(['identify', '-format', '%wx%h', png], capture_output=True, text=True).stdout)


