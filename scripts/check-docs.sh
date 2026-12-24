#!/usr/bin/env bash
# Every relative link in a Markdown file must name a file or folder that exists. Pass files to check those only;
# with none it checks every tracked Markdown file.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

if [[ $# -gt 0 ]]; then
  files=("$@")
else
  mapfile -t files < <(git ls-files '*.md')
fi

python3 - "${files[@]}" <<'PY'
import os
import re
import sys

LINK = re.compile(r"!?\[[^\]]*\]\(\s*<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\s*\)")
REF = re.compile(r"^\s*\[[^\]]+\]:\s*(\S+)", re.M)
FENCE = re.compile(r"^(```|~~~).*?^\1", re.M | re.S)
CODE = re.compile(r"`[^`\n]*`")
REMOTE = re.compile(r"^([a-z][a-z0-9+.-]*:|//|#)", re.I)

broken = []
for path in sys.argv[1:]:
    text = open(path, encoding="utf-8").read()
    body = CODE.sub("", FENCE.sub("", text))
    targets = LINK.findall(body) + REF.findall(body)
    for target in targets:
        if REMOTE.match(target):
            continue
        clean = target.split("#", 1)[0].split("?", 1)[0]
        if not clean:
            continue
        resolved = os.path.normpath(os.path.join(os.path.dirname(path), clean))
        if not os.path.exists(resolved):
            broken.append(f"{path}: {target}")

if broken:
    print("Broken doc links (the target does not exist):")
    print("\n".join(broken))
    sys.exit(1)
print(f"docs ok: every relative link in {len(sys.argv) - 1} Markdown files names a file that exists")
PY
