#!/usr/bin/env python3
"""Writes docs/img/overview-animated.svg, the README's opening picture: the
overview diagram (docs/img/overview.svg) with a proposal moving through it,
in two scenes. Everything is CSS keyframes on one timeline, so the file
plays as an image on GitHub, where scripts do not run.

    make overview-svg

The timeline and the captions are below. A caption is held about 0.4
seconds a word, as in the films. The boxes and arrows are copied from
overview.svg: change both when one changes."""
import sys

T = 54.0  # seconds, the whole loop
FADE = 0.4


def pct(t):
    return f"{max(0.0, min(100.0, t / T * 100)):.3f}%"


class Sheet:
    def __init__(self):
        self.rules = []
        self.n = 0

    def keyframes(self, frames):
        """frames: [(seconds, css-declarations)], in order."""
        self.n += 1
        name = f"k{self.n}"
        body = " ".join(f"{pct(t)} {{ {decl} }}" for t, decl in frames)
        self.rules.append(f"@keyframes {name} {{ {body} }}")
        return name

    def animate(self, selector, frames, extra=""):
        name = self.keyframes(frames)
        self.rules.append(f"{selector} {{ animation: {name} {T}s linear infinite; {extra} }}")


sheet = Sheet()


def shown(spans):
    """Opacity keyframes: visible during each (start, end), faded in and out."""
    frames = [(0, "opacity: 0")]
    for start, end in spans:
        frames += [(start, "opacity: 0"), (start + FADE, "opacity: 1"), (end - FADE, "opacity: 1"), (end, "opacity: 0")]
    frames.append((T, "opacity: 0"))
    return frames


def moves(points, visible):
    """A token's place and opacity. points: [(seconds, x, y)] or
    [(seconds, x, y, opacity)], held between entries with the same place;
    visible: (start, end)."""
    start, end = visible
    frames = []
    first = points[0][:3]
    frames.append((0, f"transform: translate({first[1]}px, {first[2]}px); opacity: 0"))
    frames.append((start, f"transform: translate({first[1]}px, {first[2]}px); opacity: 0"))
    frames.append((start + FADE, f"transform: translate({first[1]}px, {first[2]}px); opacity: 1"))
    for point in points:
        t, x, y = point[:3]
        if t <= start + FADE:
            continue
        opacity = point[3] if len(point) > 3 else 1
        frames.append((t, f"transform: translate({x}px, {y}px); opacity: {opacity}"))
    last = points[-1][:3]
    frames.append((end - FADE, f"transform: translate({last[1]}px, {last[2]}px); opacity: 1"))
    frames.append((end, f"transform: translate({last[1]}px, {last[2]}px); opacity: 0"))
    frames.append((T, f"transform: translate({last[1]}px, {last[2]}px); opacity: 0"))
    frames.sort(key=lambda f: f[0])
    return frames


# The timeline, in seconds. Scene one: a person decides.
A1, A2, A3, A4, A5, A6, B0 = 0.0, 5.0, 10.0, 13.5, 18.5, 22.5, 26.0
# Scene two: a mandate decides. CHECK is where the proposal is inside
# pgmandate and the database checks the mandate, before anything is sent.
B1, B2, CHECK, B3, B4, END = 26.0, 31.5, 35.5, 42.0, 46.5, 53.5

captions = [
    (A1, A2, "The agent holds no key to your system. It can only propose."),
    (A2, A3, "A €900 refund is high risk, so it waits for a person."),
    (A3, A4, "Alice reads it in the inbox and approves."),
    (A4, A5, "Only then is it sent, signed, to the receiver, which holds the key."),
    (A5, A6, "The receiver checks the facts and does the write."),
    (A6, B0, "The result goes back to the agent."),
    (B1, B2, "Alice has also granted a mandate: refunds up to €200, at most 40 a month."),
    (B2, CHECK, "A €40 refund fits it, so nobody has to be asked."),
    (CHECK, B3, "Before anything is sent, Postgres itself checks the mandate: the rule, the budget, the end date."),
    (B3, B4, "The receiver writes, and the result goes back."),
    (B4, END, "The rules are in the database itself, so a bug in the service cannot get past them."),
]

for i, (start, end, _) in enumerate(captions):
    sheet.animate(f".cap{i}", shown([(start, end)]), "opacity: 0;")

sheet.animate(".scene1", shown([(A1, B0)]), "opacity: 0;")
sheet.animate(".scene2", shown([(B1, END)]), "opacity: 0;")

# Scene one's proposal: out of the agent, to pgmandate, down to wait, then on
# to the receiver once approved.
sheet.animate(".tok1", moves([
    (A1 + 0.8, 190, 88), (A1 + 1.6, 190, 88), (A1 + 3.6, 318, 88),
    (A2 + 0.2, 318, 88), (A2 + 1.6, 318, 197),
    (A4 + 0.4, 318, 197), (A4 + 1.3, 318, 88), (A4 + 1.6, 318, 88, 0), (A4 + 1.7, 548, 88, 0), (A4 + 2.0, 548, 88),
    (A4 + 3.6, 648, 88), (A5 + 0.4, 648, 88),
], (A1 + 0.8, A5 + 0.9)), "opacity: 0;")
# Its border: amber while it waits, green once approved.
sheet.animate(".tok1 .state", [
    (0, "stroke: #d0d7de; fill: #ffffff"), (A2 + 1.4, "stroke: #d0d7de; fill: #ffffff"),
    (A2 + 1.8, "stroke: #bf8700; fill: #fff8c5"), (A3 + 2.2, "stroke: #bf8700; fill: #fff8c5"),
    (A3 + 2.6, "stroke: #1a7f37; fill: #dafbe1"), (T, "stroke: #1a7f37; fill: #dafbe1"),
])
sheet.animate(".waits", shown([(A2 + 1.6, A3 + 2.4)]), "opacity: 0;")
sheet.animate(".approved", shown([(A3 + 2.4, A4 + 0.6)]), "opacity: 0;")
# The database checks a decision when it is written, before anything leaves.
sheet.animate(".checks", shown([(A3 + 2.4, A4 + 1.9), (CHECK + 0.2, CHECK + 4.4)]), "opacity: 0;")
# Alice's approval rises from the inbox.
sheet.animate(".tick1", moves([(A3 + 0.8, 430, 232), (A3 + 1.2, 430, 232), (A3 + 2.3, 430, 186)], (A3 + 0.8, A3 + 2.9)), "opacity: 0;")
# The write, and the result on its way back.
sheet.animate(".write1", moves([(A5 + 1.6, 836, 100), (A5 + 2.0, 836, 100), (A5 + 2.9, 880, 100)], (A5 + 1.6, A5 + 3.4)), "opacity: 0;")
sheet.animate(".res1", moves([(A6 + 0.3, 648, 114), (A6 + 0.7, 648, 114), (A6 + 1.5, 552, 114), (A6 + 1.7, 552, 114, 0), (A6 + 1.8, 308, 114, 0),
    (A6 + 2.0, 308, 114), (A6 + 3.0, 210, 114)], (A6 + 0.3, B0)), "opacity: 0;")

# Scene two: the mandate, and a proposal that does not stop.
sheet.animate(".mandate", shown([(B1 + 0.4, END)]), "opacity: 0;")
sheet.animate(".used12", shown([(B1 + 0.4, CHECK + 3.4)]), "opacity: 0;")
sheet.animate(".used13", shown([(CHECK + 3.0, END)]), "opacity: 0;")
sheet.animate(".tok2", moves([
    (B2 + 0.3, 190, 88), (B2 + 0.8, 190, 88), (B2 + 2.6, 318, 88), (B2 + 3.0, 318, 88, 0),
    # Inside pgmandate while the database checks; out only after that.
    (CHECK + 3.8, 548, 88, 0), (CHECK + 4.2, 548, 88), (CHECK + 5.8, 648, 88), (B3 + 0.3, 648, 88),
], (B2 + 0.3, B3 + 0.8)), "opacity: 0;")
sheet.animate(".write2", moves([(B3 + 1.2, 836, 100), (B3 + 1.5, 836, 100), (B3 + 2.2, 880, 100)], (B3 + 1.2, B3 + 2.6)), "opacity: 0;")
sheet.animate(".res2", moves([(B3 + 2.3, 648, 114), (B3 + 2.6, 648, 114), (B3 + 3.0, 552, 114), (B3 + 3.1, 552, 114, 0), (B3 + 3.2, 308, 114, 0),
    (B3 + 3.4, 308, 114), (B3 + 3.9, 210, 114)], (B3 + 2.3, B4 + 0.4)), "opacity: 0;")

# What the caption is about lights up.
sheet.animate(".hl-agent", shown([(A1 + 0.2, A1 + 2.0), (A6 + 2.6, B0), (B2 + 0.1, B2 + 1.2), (B3 + 3.6, B4 + 0.4)]), "opacity: 0;")
sheet.animate(".hl-person", shown([(A2 + 2.0, A3 + 2.6), (B1 + 0.2, B1 + 3.0)]), "opacity: 0;")
sheet.animate(".hl-receiver", shown([(A4 + 3.2, A5 + 2.2), (CHECK + 5.6, B3 + 1.6)]), "opacity: 0;")
sheet.animate(".hl-system", shown([(A5 + 2.6, A6 + 0.4), (B3 + 2.0, B3 + 3.0)]), "opacity: 0;")
sheet.animate(".hl-pg", shown([(A2 + 0.2, A2 + 1.8), (A3 + 2.4, A4 + 1.9), (CHECK + 0.2, CHECK + 4.4), (B4 + 0.2, END)]), "opacity: 0;")

css = "\n      ".join(sheet.rules)

caption_text = "\n".join(
    f'    <text class="caption cap{i}" x="510" y="351" text-anchor="middle">{text}</text>' for i, (_, _, text) in enumerate(captions)
)

svg = f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1020 376" width="1020" height="376" font-family="-apple-system, BlinkMacSystemFont, 'Segoe UI', Helvetica, Arial, sans-serif" role="img" aria-labelledby="title desc">
  <title id="title">How pgmandate sits between agents and your systems</title>
  <desc id="desc">An animation in two scenes. First: an agent with no credentials proposes a high-risk refund to pgmandate, which runs on Postgres. It waits until a person approves it in the inbox. Only then is it delivered, signed, to a receiver that holds the credential, checks the facts and writes to your system, and the result goes back to the agent. Second: the person has granted a mandate for refunds up to 200 euros, at most 40 a month. A 40 euro refund fits it, so nobody is asked. Before anything is sent, Postgres itself checks the mandate: the rule, the budget and the end date. Only then does the refund go to the receiver. In both scenes the database checks the decision when it is written, before the proposal leaves pgmandate.</desc>
  <defs>
    <marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto-start-reverse">
      <path d="M0,0 L10,5 L0,10 z" fill="#8c959f"/>
    </marker>
    <style>
      .box {{ stroke-width: 1.5; }}
      .title {{ font-size: 16px; font-weight: 600; fill: #1f2328; }}
      .sub {{ font-size: 13px; fill: #424a53; }}
      .edge {{ stroke: #8c959f; stroke-width: 2; fill: none; }}
      .pill {{ fill: #f6f8fa; stroke: #d0d7de; }}
      .label {{ font-size: 12.5px; fill: #1f2328; }}
      .hl {{ fill: none; stroke-width: 4; }}
      .token rect {{ stroke-width: 2; }}
      .token text {{ font-size: 13px; font-weight: 600; fill: #1f2328; }}
      .bar {{ fill: #f6f8fa; stroke: #d0d7de; }}
      .caption {{ font-size: 17px; fill: #1f2328; }}
      .scene {{ font-size: 13px; font-weight: 600; fill: #1f2328; }}
      .still {{ opacity: 0; }}
      {css}
      /* Without motion: the picture as it was, and one line that says it all. */
      @media (prefers-reduced-motion: reduce) {{
        * {{ animation: none !important; }}
        .still {{ opacity: 1; }}
      }}
    </style>
  </defs>

  <!-- Which scene is playing -->
  <g class="scene1">
    <rect class="bar" x="20" y="8" width="190" height="26" rx="13"/>
    <text class="scene" x="115" y="26" text-anchor="middle">1 · A person decides</text>
  </g>
  <g class="scene2">
    <rect class="bar" x="20" y="8" width="190" height="26" rx="13"/>
    <text class="scene" x="115" y="26" text-anchor="middle">2 · A mandate decides</text>
  </g>

  <!-- Agent -->
  <rect class="box" x="20" y="55" width="170" height="90" rx="10" fill="#ddf4ff" stroke="#54aeff"/>
  <text class="title" x="105" y="90" text-anchor="middle">Agent</text>
  <text class="sub" x="105" y="110" text-anchor="middle">any framework</text>
  <text class="sub" x="105" y="127" text-anchor="middle">holds no credentials</text>
  <rect class="hl hl-agent" x="20" y="55" width="170" height="90" rx="10" stroke="#0969da"/>

  <!-- pgmandate, a cylinder -->
  <path class="box" d="M330,62 a100,12 0 0 1 200,0 v96 a100,12 0 0 1 -200,0 z" fill="#fff1e5" stroke="#fb8f44"/>
  <path d="M330,62 a100,12 0 0 0 200,0" fill="none" stroke="#fb8f44" stroke-width="1.5"/>
  <text class="title" x="430" y="104" text-anchor="middle">pgmandate</text>
  <text class="sub" x="430" y="124" text-anchor="middle">on Postgres:</text>
  <text class="sub" x="430" y="141" text-anchor="middle">rules, mandates, the log</text>
  <path class="hl hl-pg" d="M330,62 a100,12 0 0 1 200,0 v96 a100,12 0 0 1 -200,0 z" stroke="#bc4c00"/>

  <!-- Receiver -->
  <rect class="box" x="660" y="55" width="160" height="90" rx="10" fill="#dafbe1" stroke="#4ac26b"/>
  <text class="title" x="740" y="90" text-anchor="middle">Receiver</text>
  <text class="sub" x="740" y="110" text-anchor="middle">holds the credential,</text>
  <text class="sub" x="740" y="127" text-anchor="middle">checks the facts</text>
  <rect class="hl hl-receiver" x="660" y="55" width="160" height="90" rx="10" stroke="#1a7f37"/>

  <!-- Your system -->
  <rect class="box" x="880" y="65" width="120" height="70" rx="10" fill="#f6f8fa" stroke="#afb8c1"/>
  <text class="title" x="940" y="96" text-anchor="middle">Your</text>
  <text class="title" x="940" y="116" text-anchor="middle">system</text>
  <rect class="hl hl-system" x="880" y="65" width="120" height="70" rx="10" stroke="#57606a"/>

  <!-- Person -->
  <rect class="box" x="345" y="225" width="170" height="60" rx="10" fill="#fbefff" stroke="#c297ff"/>
  <text class="title" x="430" y="251" text-anchor="middle">Person</text>
  <text class="sub" x="430" y="270" text-anchor="middle">in the inbox</text>
  <rect class="hl hl-person" x="345" y="225" width="170" height="60" rx="10" stroke="#8250df"/>

  <!-- Agent and pgmandate -->
  <line class="edge" x1="192" y1="88" x2="326" y2="88" marker-end="url(#arrow)"/>
  <line class="edge" x1="326" y1="114" x2="192" y2="114" marker-end="url(#arrow)"/>
  <rect class="pill" x="222" y="54" width="74" height="20" rx="10"/>
  <text class="label" x="259" y="68" text-anchor="middle">propose</text>
  <rect class="pill" x="198" y="128" width="122" height="20" rx="10"/>
  <text class="label" x="259" y="142" text-anchor="middle">decision, result</text>

  <!-- pgmandate and the receiver -->
  <line class="edge" x1="534" y1="88" x2="656" y2="88" marker-end="url(#arrow)"/>
  <line class="edge" x1="656" y1="114" x2="534" y2="114" marker-end="url(#arrow)"/>
  <rect class="pill" x="542" y="54" width="106" height="20" rx="10"/>
  <text class="label" x="595" y="68" text-anchor="middle">signed delivery</text>
  <rect class="pill" x="566" y="128" width="58" height="20" rx="10"/>
  <text class="label" x="595" y="142" text-anchor="middle">result</text>

  <!-- The receiver writes -->
  <line class="edge" x1="822" y1="100" x2="876" y2="100" marker-end="url(#arrow)"/>
  <rect class="pill" x="824" y="66" width="50" height="20" rx="10"/>
  <text class="label" x="849" y="80" text-anchor="middle">write</text>

  <!-- The person decides -->
  <line class="edge" x1="430" y1="221" x2="430" y2="174" marker-end="url(#arrow)"/>
  <rect class="pill" x="440" y="186" width="176" height="20" rx="10"/>
  <text class="label" x="528" y="200" text-anchor="middle">decides, grants mandates</text>

  <!-- Scene two: the mandate Alice granted, and how much of it is used -->
  <g class="mandate">
    <rect x="640" y="216" width="250" height="68" rx="10" fill="#fff8c5" stroke="#d4a72c" stroke-width="1.5"/>
    <text class="title" x="765" y="240" text-anchor="middle">Mandate</text>
    <text class="sub" x="765" y="258" text-anchor="middle">refunds up to €200, until March</text>
    <text class="sub used12" x="765" y="275" text-anchor="middle">12 of 40 used this month</text>
    <text class="sub used13" x="765" y="275" text-anchor="middle" font-weight="600">13 of 40 used this month</text>
  </g>

  <!-- Scene one: what the waiting proposal says -->
  <g class="waits">
    <rect class="pill" x="128" y="187" width="130" height="20" rx="10"/>
    <text class="label" x="193" y="201" text-anchor="middle">waits for a person</text>
  </g>
  <g class="approved">
    <rect x="128" y="187" width="130" height="20" rx="10" fill="#dafbe1" stroke="#4ac26b"/>
    <text class="label" x="193" y="201" text-anchor="middle">approved by Alice</text>
  </g>
  <g class="checks">
    <rect x="336" y="20" width="188" height="22" rx="11" fill="#fff1e5" stroke="#fb8f44"/>
    <text class="label" x="430" y="35" text-anchor="middle" font-weight="600">Postgres checks the rules</text>
  </g>

  <!-- The proposals, results and marks that move -->
  <g class="token tok1">
    <rect class="state" x="-52" y="-13" width="104" height="26" rx="13" fill="#ffffff" stroke="#d0d7de"/>
    <text x="0" y="5" text-anchor="middle">refund €900</text>
  </g>
  <g class="token tok2">
    <rect x="-48" y="-13" width="96" height="26" rx="13" fill="#dafbe1" stroke="#1a7f37"/>
    <text x="0" y="5" text-anchor="middle">refund €40</text>
  </g>
  <g class="token tick1">
    <circle r="13" fill="#8250df"/>
    <path d="M-6,0 L-2,5 L7,-5" fill="none" stroke="#ffffff" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"/>
  </g>
  <g class="token write1"><circle r="7" fill="#1a7f37"/></g>
  <g class="token write2"><circle r="7" fill="#1a7f37"/></g>
  <g class="token res1">
    <rect x="-30" y="-12" width="60" height="24" rx="12" fill="#dafbe1" stroke="#1a7f37"/>
    <text x="0" y="5" text-anchor="middle">done</text>
  </g>
  <g class="token res2">
    <rect x="-30" y="-12" width="60" height="24" rx="12" fill="#dafbe1" stroke="#1a7f37"/>
    <text x="0" y="5" text-anchor="middle">done</text>
  </g>

  <!-- What is happening, in words -->
  <rect class="bar" x="70" y="326" width="880" height="38" rx="19"/>
{caption_text}
  <text class="caption still" x="510" y="351" text-anchor="middle">Agents propose. A person, or a mandate a person granted, decides.</text>
</svg>
'''

open(sys.argv[1], "w", encoding="utf-8").write(svg)
print(len(svg), "bytes")
