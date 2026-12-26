#!/bin/sh
# Record docs/assets/demo-framed-{dark,light}.gif again from scripts/demo.sh.
#
#   make build VERSION=vX.Y.Z && scripts/record-demo.sh
#
# Needs python3, ffmpeg and google-chrome (or CHROME=path). It runs demo.sh with
# an empty environment and a throwaway HOME, keeps the steps from the room to
# the answer, types them out in a drawn terminal window and makes the GIFs.
# Look at the result before committing it: no user, home or host name may show.
set -eu
cd "$(dirname "$0")/.."
BIN=$(pwd)/bin/a2p2
[ -x "$BIN" ] || { echo "record-demo: run make build VERSION=vX.Y.Z first" >&2; exit 2; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
env -i HOME="$work" PATH="$PATH" A2P2_BIN="$BIN" sh scripts/demo.sh >"$work/demo.log" ||
  { cat "$work/demo.log" >&2; exit 1; }
python3 -I - "$work" "${CHROME:-google-chrome}" <<'PY'
import html, os, re, subprocess, sys
work, chrome = sys.argv[1], sys.argv[2]
W, H, BATCH = 1422, 1020, 10
log = open(work + "/demo.log").read().split("\n")

# (title, [(side, start of the command, output lines left out)])
SCENES = [
  ("1. Alpha makes a room and an invite", [("alpha", "room create", None), ("alpha", "invite", None)]),
  ("2. Beta joins", [("beta", "join", None)]),
  ("3. Compare the fingerprints, then alpha confirms",
   [("alpha", "confirm", "Requested|Run a2p2 confirm"), ("alpha", "confirm q_", "Request |If approved|chose its own|Requested|Invite expires")]),
  ("4. The planner on alpha asks the reviewer on beta", [("alpha", "send --as planner --room design-review --to", "May not read")]),
  ("5. The reviewer on beta reads and replies",
   [("beta", "inbox --as reviewer", "holds for this command"), ("beta", "reply", None)]),
  ("6. The planner reads the answer", [("alpha", "inbox --as planner", "holds for this command")]),
]

def block(side, start, drop):
    for i, line in enumerate(log):
        if not line.startswith(f"{side}$ a2p2 {start}") or (start == "confirm" and " q_" in line):
            continue
        cmd = re.sub(r"\s+\(repeated until.*\)$", "", line.split("$ ", 1)[1])
        cmd = re.sub(r"((?:--to \S+|reply --as \S+ \S+)) (.+)$", r'\1 "\2"', cmd)
        out = []
        for o in log[i + 1:]:
            if not o.startswith("  "):
                break
            if o.strip() and not (drop and re.search(drop, o)):
                out.append(o.rstrip())
        return side, cmd, out
    sys.exit(f"record-demo: demo.sh printed no '{side}$ a2p2 {start}'")

def mark(text):
    text = html.escape(text)
    return re.sub(r"((?:[0-9a-f]{4} ){15}[0-9a-f]{4})", r"<b>\1</b>", text)

frames = []  # (terminal html, seconds)
for title, cmds in SCENES:
    done = f'<i>== {html.escape(title)}</i>\n'
    frames.append((done + "<s> </s>", 0.9))
    for side, start, drop in cmds:
        side, cmd, out = block(side, start, drop)
        done += f"\n<em>{side}$</em> "
        for n in range(3, len(cmd) + 3, 3):
            frames.append((done + html.escape(cmd[:n]) + "<s> </s>", 0.09))
        frames[-1] = (frames[-1][0], 0.6)
        done += html.escape(cmd) + "\n" + "".join(mark(o) + "\n" for o in out)
        frames.append((done + "<s> </s>", min(1.0 + 0.3 * len(out), 3.2)))
    frames[-1] = (frames[-1][0], frames[-1][1] + 1.0)
frames[-1] = (frames[-1][0], 3.5)
total = sum(s for _, s in frames)
print(f"record-demo: {len(frames)} frames, {total:.0f} s")

CSS = """body{margin:0;width:%dpx}
.f{position:relative;width:%dpx;height:%dpx;overflow:hidden;background:var(--bg)}
.w{position:absolute;left:119px;top:58px;width:1184px;height:885px;border-radius:28px;background:#0c1011;box-shadow:var(--shadow);overflow:hidden}
.t{height:49px;background:#161b1e;border-bottom:1px solid #2a3033;color:#8a9398;font:22px/49px 'DejaVu Sans Mono',monospace;text-align:center}
.t u{position:absolute;top:15px;width:20px;height:20px;border-radius:50%%}
pre{margin:0;padding:30px 19px;font:17px/27px 'DejaVu Sans Mono',monospace;color:#e4e7e5;white-space:pre-wrap;word-break:break-all}
i{font-style:normal;font-weight:bold}em{font-style:normal;color:#56d3a0}b{font-weight:normal;color:#f0b24a}
s{text-decoration:none;background:#e4e7e5}""" % (W, W, H)
THEMES = {"dark": "--bg:#0b0f14;--shadow:0 12px 40px #0009", "light": "--bg:#fdfdfd;--shadow:0 12px 44px #0004"}
DOTS = "".join(f'<u style="left:{x}px;background:{c}"></u>' for x, c in ((23, "#ff5f57"), (57, "#febc2e"), (91, "#28c840")))

for theme, colours in THEMES.items():
    pngs = []
    for b in range(0, len(frames), BATCH):
        part = frames[b:b + BATCH]
        page = f'<meta charset="utf-8"><style>:root{{{colours}}}{CSS}</style>' + "".join(
            f'<div class="f"><div class="w"><div class="t">{DOTS}alpha and beta, one computer</div><pre>{t}</pre></div></div>'
            for t, _ in part)
        stem = f"{work}/{theme}{b:04d}"
        open(stem + ".html", "w").write(page)
        subprocess.run([chrome, "--headless=new", "--hide-scrollbars", "--force-device-scale-factor=1",
                        f"--user-data-dir={work}/chrome", f"--window-size={W},{H * BATCH}",
                        f"--screenshot={stem}.png", "file://" + stem + ".html"],
                       check=True, capture_output=True, timeout=120)
        subprocess.run(["ffmpeg", "-v", "error", "-i", stem + ".png", "-vf", f"untile=1x{BATCH}",
                        "-frames:v", str(len(part)), stem + "-%02d.png"], check=True)
        pngs += [f"{stem}-{n + 1:02d}.png" for n in range(len(part))]
    listing = f"{work}/{theme}.txt"
    open(listing, "w").write("".join(f"file '{p}'\nduration {s}\n" for p, (_, s) in zip(pngs, frames)))
    out = f"docs/assets/demo-framed-{theme}.gif"
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "concat", "-safe", "0", "-i", listing, "-vf",
                    "split[a][b];[a]palettegen=max_colors=96[p];[b][p]paletteuse=dither=none:diff_mode=rectangle",
                    "-fps_mode", "vfr", "-final_delay", str(int(frames[-1][1] * 100)), out], check=True)
    print(f"record-demo: {out}: {os.path.getsize(out) // 1000} KB")
PY
