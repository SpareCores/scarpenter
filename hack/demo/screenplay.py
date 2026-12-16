#!/usr/bin/env python3
"""Renders the README demo: a scripted, emulated session as an asciinema cast.

Nothing here talks to a cluster or a cloud. The screen is split: k9s on top
(an emulation of its pods and nodes views), a shell at the bottom, where
commands are typed at a human pace and their (emulated) output is printed.
Every frame is drawn by this script with absolute cursor positions, so the
cast plays the same in asciinema-player and in `asciinema play` (in a terminal
of at least 144x50).

Instance types and prices are those the Spare Cores data had for these
selectors when the demo was written (2026-12); names, addresses and digests
are made up.

    screenplay.py docs/demo
    build-page.py hack/demo/page.html <asciinema-player 3.8.0 css> docs/demo

writes <out>/demo.cast, <out>/annotations.json (chapters and the notes the
web page shows under the player), <out>/poster.svg (one frame, for the page)
and <out>/readme.svg (the same with a play button, for the README).
"""

import json
import os
import random
import re
import sys
import textwrap

COLS, ROWS = 144, 50
K9S_ROWS = 28  # rows 1..28: k9s
BAR_ROW = 29  # the divider
SHELL_TOP, SHELL_ROWS = 30, 21  # rows 30..50: the shell
TICK = 2.0  # k9s refreshes every 2 s
VERSION = "0.7.25"


def sgr(*codes) -> str:
    return "\x1b[" + ";".join(str(c) for c in codes) + "m"


RESET = "\x1b[0m"
FG = lambda n: sgr(38, 5, n)  # noqa: E731
# k9s' default skin, in the 256-colour palette
C_LABEL, C_VALUE, C_HOT, C_KEY, C_DESC, C_LOGO = FG(214), FG(255), FG(201), FG(33), FG(250), FG(214)
C_BORDER, C_TITLE, C_COUNT, C_HEAD = FG(33), FG(51), FG(201), sgr(1, 38, 5, 255)
C_ROW, C_PENDING, C_KILL, C_ERR, C_DONE = FG(117), FG(208), FG(141), FG(202), FG(103)
C_SELECT = sgr(38, 5, 16, 48, 5, 117)
# the shell
C_PROMPT, C_NOTE, C_EXT, C_OUT, C_DIM = sgr(1, 38, 5, 114), sgr(3, 38, 5, 109), sgr(3, 38, 5, 179), FG(252), FG(244)
C_CURSOR = sgr(48, 5, 252)


def human_age(s: float) -> str:
    """kubectl's HumanDuration."""
    s = int(s)
    if s < 120:
        return f"{s}s"
    m = s // 60
    if m < 10:
        return f"{m}m{s % 60}s" if s % 60 else f"{m}m"
    if m < 180:
        return f"{m}m"
    h = m // 60
    if h < 8:
        return f"{h}h{m % 60}m" if m % 60 else f"{h}h"
    if h < 48:
        return f"{h}h"
    if h < 192:
        return f"{h // 24}d{h % 24}h" if h % 24 else f"{h // 24}d"
    return f"{h // 24}d"


def fit(text: str, width: int, right: bool = False) -> str:
    text = text[:width]
    return text.rjust(width) if right else text.ljust(width)


def render(segs, width: int = COLS) -> str:
    """A row from (style, text) segments, cut or padded to the width."""
    out, used = [], 0
    for style, text in segs:
        if used >= width:
            break
        text = text[: width - used]
        out.append(style + text + RESET)
        used += len(text)
    # The rest of the row is cleared, not padded: smaller, and a wider terminal stays clean.
    out.append("\x1b[K" if used < width else "")
    return "".join(out)


# ---------------------------------------------------------------- the cluster


class Pod:
    def __init__(self, ns, name, node, ip, born, status="Running", ready="1/1", cpu=1, mem=10, restarts=0):
        self.ns, self.name, self.node, self.ip, self.born = ns, name, node, ip, born
        self.status, self.ready, self.cpu, self.mem, self.restarts = status, ready, cpu, mem, restarts


class Node:
    def __init__(self, name, ip, born, role="<none>", arch="amd64", version="v1.37.1", cpus=1, mem_gi=4.0):
        self.name, self.ip, self.born, self.role, self.arch, self.version = name, ip, born, role, arch, version
        self.cpus, self.mem_gi, self.status = cpus, mem_gi, "NotReady"


class Cluster:
    def __init__(self, rng: random.Random):
        self.rng = rng
        self.pods: dict[tuple, Pod] = {}
        self.nodes: dict[str, Node] = {}

    def suffix(self, n=5) -> str:
        return "".join(self.rng.choice("bcdfghjklmnpqrstvwxz2456789") for _ in range(n))

    def add(self, pod: Pod) -> Pod:
        self.pods[(pod.ns, pod.name)] = pod
        return pod

    def remove(self, pod: Pod) -> None:
        self.pods.pop((pod.ns, pod.name), None)


# ---------------------------------------------------------------- the screen


class Screen:
    def __init__(self):
        self.rng = random.Random(42)
        self.t = 0.0  # cast time
        self.sim = 0.0  # cluster time (runs faster in time-lapses)
        self.next_tick = TICK
        self.lapse = 1.0
        self.events: list[list] = []
        self.prev = [None] * ROWS
        self.cluster = Cluster(random.Random(7))
        self.view = "pods"
        self.k9s_cmd = None
        self.chapter_no, self.chapter_count, self.chapter = 0, 0, ""
        self.lines: list[list] = [[]]  # the shell: rows of segments
        self.cursor = True
        self.notes: list[dict] = []
        self.chapters: list[dict] = []
        self.jitter: dict[str, float] = {}
        # Narration for a narrated video: seconds of speech per note text; None for the plain cast.
        self.narration: dict[str, float] | None = None
        self.speech_end = 0.0

    # -- time

    def emit(self, text: str) -> None:
        self.events.append([round(self.t, 3), "o", text])

    def frame(self) -> None:
        rows = self.k9s_rows() + [self.bar_row()] + self.shell_rows()
        changed = [f"\x1b[{i + 1};1H{row}" for i, row in enumerate(rows) if row != self.prev[i]]
        if changed:
            self.emit("".join(changed))
            self.prev = rows

    def wait(self, seconds: float, lapse: float = 1.0) -> None:
        """Lets time pass; k9s refreshes on its tick. lapse > 1 is a time-lapse."""
        self.lapse = lapse
        end = self.t + seconds
        while self.t < end - 1e-9:
            step = min(end - self.t, self.next_tick - self.t)
            self.t += step
            self.sim += step * lapse
            if self.t >= self.next_tick - 1e-9:
                self.next_tick += TICK
                self.jitter = {}
                self.frame()
        self.lapse = 1.0
        self.frame()

    # -- k9s

    def j(self, key: str, base: float, spread: float = 0.15) -> int:
        if key not in self.jitter:
            self.jitter[key] = base * (1 + self.rng.uniform(-spread, spread))
        return max(0, round(self.jitter[key]))

    def k9s_rows(self) -> list[str]:
        cl = self.cluster
        cpu_pct = self.j("cl-cpu", 3 + 2 * len(cl.nodes), 0.3)
        mem_pct = self.j("cl-mem", 24, 0.05)
        info = [
            ("Context:", "demo [RW]"),
            ("Cluster:", "demo"),
            ("User:", "admin"),
            ("K9s Rev:", "v0.51.0"),
            ("K8s Rev:", "v1.37.2+k3s1"),
            ("CPU:", f"{cpu_pct}%"),
            ("MEM:", f"{mem_pct}%"),
        ]
        hot = [("<0>", "all"), ("<1>", "default")]
        if any(p.ns == "scarpenter-system" for p in cl.pods.values()):
            hot.append(("<2>", "scarpenter-system"))
        if self.view == "pods":
            keys = [
                ("<a>", "Attach"), ("<ctrl-d>", "Delete"), ("<d>", "Describe"), ("<e>", "Edit"), ("<?>", "Help"),
                ("<shift-j>", "Jump Owner"), ("<ctrl-k>", "Kill"), ("<l>", "Logs"), ("<p>", "Logs Previous"),
                ("<shift-f>", "Port-Forward"), ("<z>", "Sanitize"), ("<s>", "Shell"), ("<o>", "Show Node"),
                ("<y>", "YAML"),
            ]
        else:
            keys = [
                ("<c>", "Cordon"), ("<ctrl-d>", "Delete"), ("<d>", "Describe"), ("<r>", "Drain"), ("<e>", "Edit"),
                ("<?>", "Help"), ("<g>", "Show Pods"), ("<s>", "Shell"), ("<u>", "Uncordon"), ("<y>", "YAML"),
            ]
        logo = [
            r" ____  __ ________       ",
            r"|    |/  /   __   \______",
            r"|       /\____    /  ___/",
            r"|    \   \  /    /\___  \ ",
            r"|____|\__ \/____//____  /",
            r"         \/           \/ ",
        ]
        rows = []
        for i in range(7):
            segs = []
            label, value = info[i]
            segs += [(C_LABEL, fit(label, 9)), (C_VALUE, fit(value, 14))]
            if i < len(hot):
                segs += [(C_HOT, fit(hot[i][0], 4)), (C_VALUE, fit(hot[i][1], 18))]
            else:
                segs.append(("", " " * 22))
            for col in range(3):
                k = col * 5 + i
                if i < 5 and k < len(keys):
                    segs += [(C_KEY, fit(keys[k][0], 10)), (C_DESC, fit(keys[k][1], 14))]
                else:
                    segs.append(("", " " * 24))
            if i < len(logo):
                segs.append((C_LOGO, logo[i]))
            rows.append(render(segs))
        if self.k9s_cmd is not None:
            rows[6] = render([("", " "), (C_BORDER, "> "), (C_VALUE, self.k9s_cmd), (C_CURSOR, " ")])
        table = self.pods_table() if self.view == "pods" else self.nodes_table()
        return rows + table

    def frame_rows(self, title: str, scope: str, count: int, header: str, body: list[tuple]) -> list[str]:
        inner = COLS - 2
        label = f" {title}({scope})[{count}] "
        left = (inner - len(label)) // 2
        rows = [render([(C_BORDER, "┌" + "─" * left), (C_TITLE, f" {title}"), (C_COUNT, f"({scope})"),
                        (C_VALUE, f"[{count}] "), (C_BORDER, "─" * (inner - left - len(label)) + "┐")])]
        rows.append(render([(C_BORDER, "│"), (C_HEAD, fit(header, inner)), (C_BORDER, "│")]))
        space = K9S_ROWS - 7 - 3
        for i in range(space):
            if i < len(body):
                style, text = body[i]
                rows.append(render([(C_BORDER, "│"), (C_SELECT if i == 0 else style, fit(text, inner)), (C_BORDER, "│")]))
            else:
                rows.append(render([(C_BORDER, "│"), ("", " " * inner), (C_BORDER, "│")]))
        rows.append(render([(C_BORDER, "└" + "─" * inner + "┘")]))
        return rows

    def pods_table(self) -> list[str]:
        w = [(17, 0), (31, 0), (2, 0), (5, 0), (17, 0), (8, 1), (5, 1), (5, 1), (14, 0), (15, 0), (7, 0)]
        names = ["NAMESPACE↑", "NAME", "PF", "READY", "STATUS", "RESTARTS", "CPU", "MEM", "IP", "NODE", "AGE"]
        line = lambda vals: " " + " ".join(fit(v, n, r) for v, (n, r) in zip(vals, w))  # noqa: E731
        body = []
        for pod in sorted(self.cluster.pods.values(), key=lambda p: (p.ns, p.name)):
            running = pod.status == "Running" and pod.ready.split("/")[0] == pod.ready.split("/")[1]
            cpu = str(self.j(pod.name + "c", pod.cpu)) if running else "0"
            mem = str(self.j(pod.name + "m", pod.mem, 0.03)) if running else "0"
            style = C_ROW
            if pod.status == "Terminating":
                style = C_KILL
            elif pod.status in ("Error", "CrashLoopBackOff"):
                style = C_ERR
            elif pod.status == "Completed":
                style = C_DONE
            elif not running:
                style = C_PENDING
            vals = [pod.ns, pod.name, "●", pod.ready, pod.status, str(pod.restarts), cpu, mem,
                    pod.ip or "n/a", pod.node or "n/a", human_age(self.sim - pod.born)]
            body.append((style, line(vals)))
        return self.frame_rows("pods", "all", len(body), line(names), body)

    def nodes_table(self) -> list[str]:
        w = [(15, 0), (9, 0), (19, 0), (6, 0), (6, 1), (12, 0), (13, 0), (4, 1), (5, 1), (6, 1), (4, 1), (4, 1), (5, 1), (6, 1), (6, 0)]
        names = ["NAME↑", "STATUS", "ROLE", "ARCH", "TAINTS", "VERSION", "INTERNAL-IP", "PODS", "CPU", "MEM", "%CPU", "%MEM",
                 "CPU/A", "MEM/A", "AGE"]
        line = lambda vals: " " + " ".join(fit(v, n, r) for v, (n, r) in zip(vals, w))  # noqa: E731
        body = []
        for node in sorted(self.cluster.nodes.values(), key=lambda n: n.name):
            pods = [p for p in self.cluster.pods.values() if p.node == node.name]
            ready = node.status == "Ready"
            cpu = self.j(node.name + "c", 40 + 25 * len(pods)) if ready else 0
            mem = self.j(node.name + "m", 300 + 60 * len(pods), 0.03) if ready else 0
            alloc_c, alloc_m = node.cpus * 1000 - 100, int(node.mem_gi * 1024 * 0.9)
            vals = [node.name, node.status, node.role, node.arch, "0", node.version, node.ip, str(len(pods)), str(cpu),
                    str(mem), str(cpu * 100 // alloc_c), str(mem * 100 // alloc_m), str(alloc_c), str(alloc_m),
                    human_age(self.sim - node.born)]
            body.append((C_ROW if ready else C_PENDING, line(vals)))
        return self.frame_rows("nodes", "all", len(body), line(names), body)

    # -- the divider

    def bar_row(self) -> str:
        bg = sgr(48, 5, 236)
        segs = [(sgr(1, 38, 5, 16, 48, 5, 214), " SCarpenter "), (bg, " ")]
        if self.chapter:
            segs += [(sgr(38, 5, 214, 48, 5, 236), f"{self.chapter_no}/{self.chapter_count}"),
                     (sgr(38, 5, 255, 48, 5, 236), f"  {self.chapter}")]
        right = "▲ k9s: what the cluster does    ▼ shell: what you type "
        if self.lapse > 1:
            right = f"▶▶ time-lapse {self.lapse:.0f}×   " + right
        used = sum(len(t) for _, t in segs)
        segs.append((bg, " " * max(1, COLS - used - len(right))))
        segs.append((sgr(38, 5, 214 if self.lapse > 1 else 246, 48, 5, 236), right))
        return render(segs)

    # -- the shell

    def shell_rows(self) -> list[str]:
        visible = self.lines[-SHELL_ROWS:]
        rows = []
        for i, segs in enumerate(visible):
            if self.cursor and i == len(visible) - 1:
                segs = segs + [(C_CURSOR, " ")]
            rows.append(render(segs))
        return rows + [render([])] * (SHELL_ROWS - len(rows))

    def write(self, text: str, style: str = C_OUT) -> None:
        """Appends to the shell, wrapping at the right edge."""
        for n, part in enumerate(text.split("\n")):
            if n:
                self.lines.append([])
            while part:
                used = sum(len(t) for _, t in self.lines[-1])
                room = COLS - 1 - used
                if room <= 0:
                    self.lines.append([])
                    continue
                self.lines[-1].append((style, part[:room]))
                part = part[room:]

    def clear(self) -> None:
        self.lines = [[]]

    def prompt(self) -> None:
        if self.lines[-1]:
            self.write("\n")
        self.write("$ ", C_PROMPT)
        self.frame()

    def type(self, text: str) -> None:
        """Types like a person: about 5-7 keys a second, pauses between words."""
        for ch in text:
            delay = self.rng.uniform(0.06, 0.15)
            if ch == " ":
                delay += self.rng.uniform(0.03, 0.12)
            if self.rng.random() < 0.025:
                delay += self.rng.uniform(0.25, 0.6)
            self.wait(delay)
            self.write(ch)
            self.frame()

    def run(self, cmd: str, *, think: float = 0.5) -> None:
        """A prompt, the command typed (long ones over continuation lines), Enter."""
        self.prompt()
        self.wait(think)
        parts = cmd.split(" \\\n")
        for n, part in enumerate(parts):
            if n:
                self.write("\n> ", C_PROMPT)
                self.frame()
            self.type(part + (" \\" if n < len(parts) - 1 else ""))
        self.wait(self.rng.uniform(0.3, 0.55))
        self.write("\n")
        self.frame()

    def paste(self, text: str) -> None:
        """A heredoc body, pasted: it appears line by line, quickly."""
        self.wait(0.5)
        for line in text.strip("\n").split("\n"):
            self.write("> ", C_PROMPT)
            self.write(line + "\n")
            self.wait(0.025)

    def out(self, text: str, gap: float = 0.03, style: str = C_OUT) -> None:
        for line in text.strip("\n").split("\n"):
            self.write(line + "\n", style)
            self.wait(gap)

    def ctrl_c(self) -> None:
        self.write("^C", C_DIM)
        self.frame()
        self.wait(0.3)

    def snapshot(self) -> None:
        """Keeps the current screen for the poster."""
        self.frame()
        self.poster = list(self.prev)

    # -- story

    def finish_speech(self) -> None:
        """With narration, waits until the narrator has finished the last note."""
        if self.narration is not None and self.t < self.speech_end:
            self.wait(self.speech_end - self.t)

    def start_chapter(self, title: str) -> None:
        self.finish_speech()
        self.chapter_no += 1
        self.chapter = title
        self.chapters.append({"start": round(self.t, 3), "label": f"{self.chapter_no}. {title}"})
        self.events.append([round(self.t, 3), "m", f"{self.chapter_no}. {title}"])
        self.clear()
        self.frame()
        self.wait(0.6)

    def note(self, text: str, web: str = "", external: bool = False) -> None:
        """A comment in the shell (short) and a caption on the web page (longer)."""
        spoken = " ".join((web or text).split())
        self.finish_speech()
        if self.narration is not None:
            self.speech_end = self.t + self.narration[spoken] + 0.4
        if self.notes and self.notes[-1]["end"] is None:
            self.notes[-1]["end"] = round(self.t, 3)
        self.notes.append({"start": round(self.t, 3), "end": None, "chapter": f"{self.chapter_no}. {self.chapter}",
                           "text": spoken, "external": external})
        if self.lines[-1]:
            self.write("\n")
        prefix = "# [done separately] " if external else "# "
        for i, line in enumerate(textwrap.wrap(" ".join(text.split()), COLS - 4 - len(prefix))):
            self.write((prefix if i == 0 else "#" + " " * (len(prefix) - 1)) + line + "\n", C_EXT if external else C_NOTE)
        self.frame()
        self.wait(min(6.0, max(1.8, len(text) * 0.04)))


# ---------------------------------------------------------------- the play

DAY = 86400.0


def play(s: Screen) -> None:
    cl = s.cluster
    s.sim = 12 * DAY  # the cluster is twelve days old

    def hexdigest(n=64):
        return "".join(s.rng.choice("0123456789abcdef") for _ in range(n))

    # The cluster as it is before SCarpenter: one k3s server on the tailnet,
    # flannel and kube-proxy as DaemonSets (so remote nodes get them), cloudflared.
    cp = Node("cp-1", "100.64.0.1", 0.0, role="control-plane,etcd", version="v1.37.2+k3s1", cpus=4, mem_gi=8)
    cp.status = "Ready"
    cl.nodes["cp-1"] = cp
    base = [
        Pod("cloudflared", f"cloudflared-5f6b8d9c47-{cl.suffix()}", "cp-1", "10.42.0.12", 3 * DAY, cpu=2, mem=31),
        Pod("cloudflared", f"cloudflared-5f6b8d9c47-{cl.suffix()}", "cp-1", "10.42.0.13", 3 * DAY, cpu=1, mem=28),
        Pod("kube-flannel", f"kube-flannel-ds-{cl.suffix()}", "cp-1", "100.64.0.1", 0.0, cpu=6, mem=18),
        Pod("kube-system", f"coredns-697968c856-{cl.suffix()}", "cp-1", "10.42.0.3", 0.0, cpu=3, mem=22),
        Pod("kube-system", f"kube-proxy-{cl.suffix()}", "cp-1", "100.64.0.1", 0.0, cpu=1, mem=19),
        Pod("kube-system", f"metrics-server-7d8f9c6b4-{cl.suffix()}", "cp-1", "10.42.0.4", 0.0, cpu=5, mem=26),
    ]
    old_cloudflared = base[:2]
    for p in base:
        cl.add(p)

    def node_up(node: Node, pod_cidr: str, extra: list[Pod], quick: bool = False) -> list[Pod]:
        """A node registers: its DaemonSet pods start, it turns Ready, the pending pods start."""
        step = 0.8 if quick else 2.0
        cl.nodes[node.name] = node
        node.born = s.sim
        ds = [
            cl.add(Pod("kube-flannel", f"kube-flannel-ds-{cl.suffix()}", node.name, node.ip, s.sim, "Init:0/2", "0/1", cpu=6, mem=17)),
            cl.add(Pod("kube-system", f"kube-proxy-{cl.suffix()}", node.name, node.ip, s.sim, "ContainerCreating", "0/1", cpu=1, mem=18)),
        ]
        s.wait(step, lapse=4)
        ds[0].status = "Init:1/2"
        ds[1].status, ds[1].ready = "Running", "1/1"
        s.wait(step, lapse=4)
        ds[0].status, ds[0].ready = "Running", "1/1"
        node.status = "Ready"
        for i, p in enumerate(extra):
            p.node, p.status, p.ip = node.name, "ContainerCreating", f"{pod_cidr}.{5 + i}"
        s.wait(step, lapse=2)
        for p in extra:
            n = p.ready.split("/")[1]
            p.status, p.ready = "Running", f"{n}/{n}"
        s.frame()
        return ds

    def k9s_view(name: str) -> None:
        """Types :<name> into k9s and switches the view."""
        s.k9s_cmd = ""
        s.frame()
        s.wait(0.4)
        for ch in name:
            s.k9s_cmd += ch
            s.frame()
            s.wait(0.12)
        s.wait(0.4)
        s.k9s_cmd = None
        s.view = name
        s.frame()

    s.chapter_count = 11
    s.frame()
    s.wait(1.0)

    # 1 ------------------------------------------------------------------
    s.start_chapter("An empty cluster")
    s.note("A k3s cluster with one control-plane node and no workers.",
           "A k3s cluster with a single control-plane node and no worker nodes. SCarpenter works with any conformant "
           "control plane (k3s, kubeadm, RKE2): nodes join through standard kubelet TLS bootstrap.")
    s.note("The cluster itself, the tailnet the API server is on, flannel and kube-proxy as DaemonSets, and a "
           "Cloudflare Tunnel (the cloudflared pods) are set up beforehand.",
           "Done separately, before the demo: the cluster, the tailnet its API server is reachable on (Tailscale or "
           "Headscale), a CNI and kube-proxy running as DaemonSets so they also run on remote nodes, and a Cloudflare "
           "Tunnel served by the cloudflared pods. These are cluster prerequisites, not part of SCarpenter.",
           external=True)
    s.run("kubectl get nodes")
    s.wait(0.6)
    s.out("NAME   STATUS   ROLES                AGE   VERSION\n"
          "cp-1   Ready    control-plane,etcd   12d   v1.37.2+k3s1")
    s.wait(1.5)
    s.run("kubectl get nodepools,scnodeclasses")
    s.wait(0.5)
    s.out('error: the server doesn\'t have a resource type "nodepools"')
    s.note("No Karpenter, no SCarpenter yet. Watch the pods in k9s above.")
    s.wait(1.0)

    # 2 ------------------------------------------------------------------
    s.start_chapter("Add the credentials")
    s.note("SCarpenter reads everything secret from Secrets: the vendors' API credentials, the Spare Cores "
           "Keeper API key and the tailnet auth key for new nodes.",
           "SCarpenter reads everything secret from Kubernetes Secrets that the Helm chart only references: the "
           "vendors' API credentials, the API key of the Spare Cores Keeper API (the catalog of instance types, "
           "regions and prices) and the tailnet auth key new nodes join with.")
    s.note("The cloud accounts, their least-privilege roles and the keys are created beforehand (by hand or with "
           "your IaC tool); here they arrive as one manifest from your secret store.",
           "Done separately: creating the cloud accounts or projects, the least-privilege roles and the API keys "
           "(each provider's set-up guide lists the permissions), the Keeper API key and the tailnet auth key. "
           "Here they arrive as one manifest exported from a secret store; its values never show on screen.",
           external=True)
    s.run("kubectl apply -f credentials.yaml")
    s.wait(0.8)
    secrets = [("aws-credentials", 2), ("gcp-credentials", 1), ("hcloud-token", 1), ("keeper-api-key", 1),
               ("ovh-credentials", 5), ("ts-node-key", 1), ("upcloud-token", 1), ("vultr-api-key", 1)]
    s.out("namespace/scarpenter-system created", 0.08)
    for name, _ in secrets:
        s.out(f"secret/{name} created", 0.08)
    s.wait(1.0)
    s.run("kubectl -n scarpenter-system get secrets")
    s.wait(0.5)
    s.out("NAME              TYPE     DATA   AGE\n"
          + "\n".join(f"{n:<17} Opaque   {d:<4}   9s" for n, d in secrets))
    s.note("Six vendors: AWS, Google Cloud, Hetzner Cloud, OVHcloud, UpCloud and Vultr. Only names are listed, "
           "no values.")
    s.wait(1.0)

    # 3 ------------------------------------------------------------------
    s.start_chapter("Install SCarpenter")
    s.note("The chart values: the cluster's name, the API server address nodes use (on the tailnet), and which "
           "Secret holds what.",
           "The Helm values: the cluster's name (tagged on every vendor resource), the API server address the "
           "nodes use (its tailnet address here), the kubelet client CA source that k3s needs, and for each "
           "vendor which Secret holds its credentials. Nothing secret is in this file.")
    s.run("cat values.yaml")
    s.wait(0.3)
    s.out("""
cluster:
  name: demo
  apiServerEndpoint: https://100.64.0.1:6443        # the API server on the tailnet
kubeletClientCA:
  source: extensionApiserverAuthentication          # k3s
keeper:
  apiKey: {existingSecret: keeper-api-key}
vendors:
  aws:     {enabled: true, credentials: {mode: secret, secret: {existingSecret: aws-credentials}}}
  gcp:     {enabled: true, project: demo-project, credentials: {mode: secret, secret: {existingSecret: gcp-credentials}}}
  hcloud:  {enabled: true, credentials: {secret: {existingSecret: hcloud-token}}}
  ovh:     {enabled: true, credentials: {secret: {existingSecret: ovh-credentials}}}
  upcloud: {enabled: true, credentials: {secret: {existingSecret: upcloud-token}}}
  vultr:   {enabled: true, credentials: {secret: {existingSecret: vultr-api-key}}}
""", 0.04)
    s.wait(3.5)
    s.run(f"helm install scarpenter oci://ghcr.io/sparecores/charts/scarpenter --version {VERSION} \\\n"
          "-n scarpenter-system -f values.yaml")
    s.wait(1.6)
    s.out(f"Pulled: ghcr.io/sparecores/charts/scarpenter:{VERSION}\nDigest: sha256:{hexdigest()}", 0.2)
    s.wait(1.4)
    pod = cl.add(Pod("scarpenter-system", f"scarpenter-6c9d7f8b5d-{cl.suffix()}", "cp-1", "10.42.0.21", s.sim,
                     "ContainerCreating", "0/1", cpu=12, mem=310))
    s.out("NAME: scarpenter\nLAST DEPLOYED: Tue Dec  1 10:14:03 2026\nNAMESPACE: scarpenter-system\n"
          "STATUS: deployed\nREVISION: 1\nTEST SUITE: None\nNOTES:\n"
          f"SCarpenter {VERSION} is installed in the namespace scarpenter-system.\n\n"
          "Cluster demo; nodes reach the API server at https://100.64.0.1:6443.", 0.04)
    s.note("The chart installs the CRDs (SCNodeClass, Karpenter's NodePool and NodeClaim), RBAC and one Deployment.")

    # 4 ------------------------------------------------------------------
    s.start_chapter("The controller starts")
    s.note("One Deployment, no other infrastructure. Its pod appears in k9s.",
           "One Deployment in the cluster and no other infrastructure: the controller links Karpenter core, so "
           "pending pods, disruption, expiry and drift work as in Karpenter. Its pod appears in k9s above.")
    s.run("kubectl -n scarpenter-system rollout status deployment/scarpenter")
    s.out('Waiting for deployment "scarpenter" rollout to finish: 0 of 1 updated replicas are available...')
    s.wait(3.0)
    pod.status = "Running"
    s.wait(4.0)
    pod.ready = "1/1"
    s.out('deployment "scarpenter" successfully rolled out')
    s.wait(1.0)
    s.note("Now an SCNodeClass (how nodes look: Flatcar, Kubernetes version, the tailnet) and a NodePool "
           "(what may be launched). No region, no instance type: all six vendors, every region.",
           "An SCNodeClass says how nodes are built (the Flatcar and Kubernetes versions, the tailscale network "
           "template and its auth key) and which vendors it may use; with no regions listed, every region of "
           "each vendor. The NodePool says what may be launched: here any instance type, on-demand only.")
    s.run("kubectl apply -f - <<EOF")
    s.paste("""
apiVersion: scarpenter.sparecores.com/v1alpha1
kind: SCNodeClass
metadata: {name: default}
spec:
  flatcar: {version: "4757.2.3"}
  kubernetes: {version: "v1.37.1"}
  network:
    template: tailscale
    tailscale:
      version: "v1.98.10"
      authKeySecretRef: {name: ts-node-key, namespace: scarpenter-system, key: authkey}
      tags: ["tag:k8s-node"]
  vendors: {aws: {}, gcp: {}, hcloud: {}, ovh: {}, upcloud: {}, vultr: {}}
---
apiVersion: karpenter.sh/v1
kind: NodePool
metadata: {name: general}
spec:
  template:
    spec:
      nodeClassRef: {group: scarpenter.sparecores.com, kind: SCNodeClass, name: default}
      requirements:
        - {key: karpenter.sh/capacity-type, operator: In, values: [on-demand]}
  limits: {cpu: "32"}
EOF
""")
    s.wait(0.7)
    s.out("scnodeclass.scarpenter.sparecores.com/default created\nnodepool.karpenter.sh/general created", 0.15)
    s.wait(2.0)
    s.run("kubectl get scnodeclass")
    s.wait(0.5)
    s.out("NAME      VENDORS                            READY   AGE\n"
          "default   aws,gcp,hcloud,ovh,upcloud,vultr   True    14s")
    s.note("Ready: the catalog (instance types, regions, live prices) comes from the Spare Cores Keeper API, "
           "not from tables in the code.")
    s.wait(1.0)

    # 5 ------------------------------------------------------------------
    s.start_chapter("The cheapest 4 GiB node, anywhere")
    s.note("A pod that wants a node with at least 4 GiB of memory, in any cloud, in any region.",
           "A single pod whose only wish is a node with at least 4 GiB of memory (memory-mib > 4095), in any "
           "of the six clouds, in any region. Every instance type carries its catalog facts as labels, so pods "
           "and NodePools can select on them.")
    s.run("kubectl apply -f - <<EOF")
    s.paste("""
apiVersion: v1
kind: Pod
metadata: {name: hello}
spec:
  affinity:
    nodeAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
        nodeSelectorTerms:
          - matchExpressions:
              - {key: scarpenter.sparecores.com/memory-mib, operator: Gt, values: ["4095"]}
  containers:
    - {name: hello, image: traefik/whoami:v1.12, resources: {requests: {cpu: 250m, memory: 256Mi}}}
EOF
""")
    s.wait(0.6)
    hello = cl.add(Pod("default", "hello", None, None, s.sim, "Pending", "0/1", cpu=1, mem=4))
    s.out("pod/hello created")
    s.wait(0.8)
    s.run("kubectl get nodeclaims -w")
    s.wait(1.2)
    hdr = "NAME            TYPE                        CAPACITY    ZONE         NODE            READY     AGE"
    claim_types = {"general-x7k2p": ("upcloud.STARTER-1xCPU-4GB", "de-fra1"),
                   "general-q4m9d": ("upcloud.STARTER-1xCPU-4GB", "us-sjo1"),
                   "general-p2v8h": ("aws.t4g.medium", "ap-south-1a"),
                   "general-k3t7w": ("gcp.e2-medium", "us-central1-b"),
                   "general-h8n2c": ("hcloud.cx23", "hel1"),
                   "general-v6b9r": ("ovh.d2-4", "bhs5-a"),
                   "general-m5z4q": ("upcloud.STARTER-2xCPU-4GB", "au-syd1"),
                   "general-w2j8d": ("vultr.vc2-2c-4gb", "jnb"),
                   "general-b7x3n": ("vultr.vc2-1c-1gb", "jnb"),
                   "general-r4k8s": ("upcloud.STARTER-1xCPU-1GB", "au-syd1"),
                   "general-f9t2v": ("vultr.vc2-1c-1gb", "scl")}
    claim_born: dict[str, float] = {}

    def claim(name, node, ready, launched=True):
        """A row of `kubectl get nodeclaims`; the age follows the cluster clock."""
        claim_born.setdefault(name, s.sim)
        typ, zone = claim_types[name] if launched else ("", "")
        age = human_age(s.sim - claim_born[name])
        return f"{name:<15} {typ:<27} on-demand   {zone:<12} {node:<15} {ready:<9} {age}"

    s.out(hdr + "\n" + claim("general-x7k2p", "", "Unknown"))
    s.note("Karpenter compared every offering that fits; the cheapest is UpCloud's 1 vCPU / 4 GiB plan in "
           "Frankfurt.",
           "Karpenter compared every offering of the six vendors that fits the pod, with real prices from Spare "
           "Cores, and launched the cheapest: UpCloud's STARTER-1xCPU-4GB in Frankfurt, about $0.017 an hour. "
           "If the vendor had no capacity, the next offering would be tried.")
    s.note("Time-lapse while the server boots Flatcar and joins: about a minute and a half in real life.")
    s.wait(5.0, lapse=12)
    n1 = Node("general-x7k2p", "100.64.0.7", s.sim, cpus=1, mem_gi=4)
    s.out(claim("general-x7k2p", "general-x7k2p", "Unknown"))
    node_up(n1, "10.42.1", [hello])
    s.out(claim("general-x7k2p", "general-x7k2p", "True"))
    s.wait(2.0)
    s.ctrl_c()

    # 6 ------------------------------------------------------------------
    s.start_chapter("What was created")
    s.note("A Flatcar node from UpCloud joined through kubelet TLS bootstrap; the pod runs on it.")
    s.run("kubectl get pod hello -o wide")
    s.wait(0.5)
    s.out("NAME    READY   STATUS    RESTARTS   AGE    IP          NODE            NOMINATED NODE   READINESS GATES\n"
          f"hello   1/1     Running   0          {human_age(s.sim - hello.born):<6} 10.42.1.5   general-x7k2p   "
          "<none>           <none>")
    s.wait(1.2)
    s.note("The node carries the facts of its offering as labels, from the Spare Cores catalog:")
    s.run("kubectl describe node general-x7k2p | grep sparecores.com/ | head -n 12")
    s.wait(0.7)
    labels = ["api-reference=STARTER-1xCPU-4GB", "city=frankfurt", "continent=europe", "country=de",
              "cpu-allocation=Shared", "cpu-family=EPYC", "cpu-manufacturer=AMD", "family=Starter",
              "green-energy=true", "memory-mib=4096", "vcpus=1", "vendor=upcloud"]
    for i, lab in enumerate(labels):
        s.out(("Labels:             " if i == 0 else "                    ") + "scarpenter.sparecores.com/" + lab, 0.04)
    s.wait(1.5)
    s.run("kubectl describe nodeclaim general-x7k2p | grep price")
    s.wait(0.5)
    s.out("              scarpenter.sparecores.com/price: 0.0173")
    s.note("USD per hour, recorded at launch. In k9s: the new node, then its pods.")
    k9s_view("nodes")
    s.wait(6.0)

    # 7 ------------------------------------------------------------------
    s.start_chapter("Two ends of the world, one network")
    s.note("Two pods: one in California, one in India. Each gets the cheapest offering there, whatever the vendor.",
           "Two pods, one that must run in California and one in India (the state and country labels of the "
           "offerings). SCarpenter picks the cheapest offering in each place, whichever vendor it belongs to.")
    s.run("kubectl apply -f - <<EOF")
    s.paste("""
apiVersion: v1
kind: Pod
metadata: {name: ping-us}
spec:
  nodeSelector: {scarpenter.sparecores.com/state: california}
  containers: [{name: shell, image: busybox:1.37, command: [sleep, infinity]}]
---
apiVersion: v1
kind: Pod
metadata: {name: ping-in}
spec:
  nodeSelector: {scarpenter.sparecores.com/country: in}
  containers: [{name: shell, image: busybox:1.37, command: [sleep, infinity]}]
EOF
""")
    s.wait(0.5)
    p_us = cl.add(Pod("default", "ping-us", None, None, s.sim, "Pending", "0/1", cpu=0, mem=1))
    p_in = cl.add(Pod("default", "ping-in", None, None, s.sim, "Pending", "0/1", cpu=0, mem=1))
    s.out("pod/ping-us created\npod/ping-in created", 0.1)
    s.view = "pods"
    s.frame()
    s.wait(0.8)
    s.run("kubectl get nodeclaims -w")
    s.wait(1.0)
    s.out(hdr + "\n"
          + claim("general-p2v8h", "", "Unknown") + "\n"
          + claim("general-q4m9d", "", "Unknown") + "\n"
          + claim("general-x7k2p", "general-x7k2p", "True"), 0.06)
    s.note("San Jose: UpCloud again. Mumbai: an AWS Graviton (arm64) t4g.medium; busybox is multi-arch.",
           "California: UpCloud's San Jose region is the cheapest there. India: an AWS t4g.medium in Mumbai, "
           "an arm64 Graviton instance; the same Flatcar image line and the multi-arch busybox image work on it.")
    s.wait(4.0, lapse=12)
    n2 = Node("general-q4m9d", "100.64.0.8", s.sim, cpus=1, mem_gi=4)
    s.out(claim("general-q4m9d", "general-q4m9d", "Unknown"))
    node_up(n2, "10.42.2", [p_us])
    s.out(claim("general-q4m9d", "general-q4m9d", "True"))
    s.wait(1.0, lapse=8)
    n3 = Node("general-p2v8h", "100.64.0.9", s.sim, arch="arm64", cpus=2, mem_gi=4)
    s.out(claim("general-p2v8h", "general-p2v8h", "Unknown"))
    node_up(n3, "10.42.3", [p_in])
    s.out(claim("general-p2v8h", "general-p2v8h", "True"))
    s.wait(1.5)
    s.ctrl_c()
    s.note("Every node joined the tailnet at boot (the 100.64.x.x addresses of the node pods in k9s). Pod "
           "traffic rides flannel over it: from San Jose to Mumbai, no VPC peering, no public pod ports.",
           "Every node joined the tailnet at boot with the auth key from the SCNodeClass; the 100.64.x.x "
           "addresses in k9s are the nodes' tailnet addresses. Pod traffic rides flannel over the tailnet, so a "
           "pod in San Jose reaches a pod in Mumbai directly: no VPC peering, no VPN gateways, no public ports.")
    s.run("kubectl exec ping-us -- ping -c 4 10.42.3.5")
    s.wait(0.4)
    s.out("PING 10.42.3.5 (10.42.3.5): 56 data bytes")
    for seq, ms in enumerate([231.412, 229.871, 230.204, 230.918]):
        s.wait(1.0)
        s.out(f"64 bytes from 10.42.3.5: seq={seq} ttl=62 time={ms:.3f} ms")
    s.wait(0.3)
    s.out("\n--- 10.42.3.5 ping statistics ---\n4 packets transmitted, 4 packets received, 0% packet loss\n"
          "round-trip min/avg/max = 229.871/230.601/231.412 ms")
    s.wait(1.2)
    s.run("kubectl exec ping-in -- traceroute -n 10.42.2.5")
    s.wait(0.5)
    s.out("traceroute to 10.42.2.5 (10.42.2.5), 30 hops max, 46 byte packets")
    s.wait(0.8)
    s.out(" 1  10.42.2.0  231.077 ms  230.553 ms  230.880 ms")
    s.wait(0.8)
    s.out(" 2  10.42.2.5  231.304 ms  230.716 ms  231.112 ms")
    s.snapshot()
    s.note("Two hops: the remote node's flannel interface, then the pod. The ~230 ms is the distance, not overhead.")
    s.wait(1.0)

    # 8 ------------------------------------------------------------------
    s.start_chapter("Public, through a Cloudflare Tunnel")
    s.note("The tunnel and its DNS record (*.demo.example.com points at it) were created in Cloudflare beforehand.",
           "Done separately, in Cloudflare: the tunnel itself, its credentials (mounted into the cloudflared "
           "pods) and a wildcard DNS record, *.demo.example.com, that points at the tunnel.", external=True)
    s.note("A web app and a Service. It needs no public IP and no load balancer.")
    s.run("kubectl create deployment web --image=traefik/whoami:v1.12 --port=80")
    s.wait(0.5)
    web = cl.add(Pod("default", f"web-6d8f7c9b54-{cl.suffix()}", "general-x7k2p", "10.42.1.6", s.sim,
                     "ContainerCreating", "0/1", cpu=1, mem=5))
    s.out("deployment.apps/web created")
    s.wait(1.5)
    web.status, web.ready = "Running", "1/1"
    s.run("kubectl expose deployment web --port=80")
    s.wait(0.5)
    s.out("service/web exposed")
    s.note("The web pod fits on the Frankfurt node next to hello, so no new node is needed.")
    s.note("Point a hostname at the Service in cloudflared's configuration, then restart it.")
    s.run("kubectl -n cloudflared apply -f - <<EOF")
    s.paste("""
apiVersion: v1
kind: ConfigMap
metadata: {name: cloudflared}
data:
  config.yaml: |
    tunnel: demo
    credentials-file: /etc/cloudflared/creds/credentials.json
    ingress:
      - hostname: hello.demo.example.com
        service: http://web.default.svc.cluster.local:80
      - service: http_status:404
EOF
""")
    s.wait(0.6)
    s.out("configmap/cloudflared configured")
    s.run("kubectl -n cloudflared rollout restart deployment/cloudflared")
    s.wait(0.4)
    s.out("deployment.apps/cloudflared restarted")
    new_cf = [cl.add(Pod("cloudflared", f"cloudflared-7b9c4d8f65-{cl.suffix()}", "cp-1", f"10.42.0.{30 + i}", s.sim,
                         "ContainerCreating", "0/1", cpu=2, mem=29)) for i in range(2)]
    s.wait(2.0)
    new_cf[0].status, new_cf[0].ready = "Running", "1/1"
    old_cloudflared[0].status, old_cloudflared[0].ready = "Terminating", "0/1"
    s.wait(2.0)
    cl.remove(old_cloudflared[0])
    new_cf[1].status, new_cf[1].ready = "Running", "1/1"
    old_cloudflared[1].status, old_cloudflared[1].ready = "Terminating", "0/1"
    s.wait(2.0)
    cl.remove(old_cloudflared[1])
    s.frame()
    s.note("From anywhere on the internet:")
    s.run("curl https://hello.demo.example.com")
    s.wait(0.9)
    s.out(f"""
Hostname: {web.name}
IP: 127.0.0.1
IP: 10.42.1.6
RemoteAddr: 10.42.0.30:48216
GET / HTTP/1.1
Host: hello.demo.example.com
User-Agent: curl/8.11.1
Accept: */*
Cdn-Loop: cloudflare; loops=1
Cf-Connecting-Ip: 203.0.113.7
Cf-Ray: 8f2a1c3b4d5e6f70-FRA
X-Forwarded-Proto: https
""", 0.03)
    s.note("Internet, Cloudflare, cloudflared on cp-1 (RemoteAddr), the tailnet, the pod on UpCloud in Frankfurt.",
           "The request went from the internet to Cloudflare, through the tunnel to a cloudflared pod on cp-1 "
           "(the RemoteAddr above), then over the tailnet to the web pod on the UpCloud node in Frankfurt. The "
           "node has no inbound port open for it.")
    s.wait(1.0)

    # 9 ------------------------------------------------------------------
    s.start_chapter("One app, six clouds")
    s.note("What if a whole cloud goes down? Spread one Deployment over every vendor, the way you spread over zones.",
           "What if a whole cloud provider goes down? Spread one ordinary Deployment over every vendor, the way "
           "you would spread it over zones: a topology spread constraint on the vendor label. minDomains: 6 makes "
           "the scheduler wait for all six vendors instead of stacking replicas on the first nodes that come up.")
    s.note("A second tunnel, edge, sends edge.demo.example.com to localhost:80; its token is in the Secret "
           "edge-tunnel.",
           "Done separately, in Cloudflare: a second, remotely managed tunnel named edge, whose public hostname "
           "edge.demo.example.com points at http://localhost:80, and its token stored in the Secret edge-tunnel.",
           external=True)
    s.note("Each replica carries its own cloudflared: every cloud gets its own tunnel connector.",
           "Each replica runs cloudflared next to the app, all with the same tunnel token, so every cloud has its "
           "own connector. Per Cloudflare's docs, each replica opens four connections to at least two Cloudflare "
           "data centers, and Cloudflare forwards each request to the geographically closest replica.")
    s.run("kubectl apply -f - <<EOF")
    s.paste("""
apiVersion: apps/v1
kind: Deployment
metadata: {name: edge}
spec:
  replicas: 6
  selector: {matchLabels: {app: edge}}
  template:
    metadata: {labels: {app: edge}}
    spec:
      topologySpreadConstraints:
        - {topologyKey: scarpenter.sparecores.com/vendor, maxSkew: 1, minDomains: 6,
           whenUnsatisfiable: DoNotSchedule, labelSelector: {matchLabels: {app: edge}}}
      containers:
        - name: web
          image: traefik/whoami:v1.12
          env: [{name: WHOAMI_NAME, valueFrom: {fieldRef: {fieldPath: spec.nodeName}}}]
          resources: {requests: {cpu: "1", memory: 2Gi}}
        - name: tunnel
          image: cloudflare/cloudflared:2026.11.2
          args: [tunnel, --no-autoupdate, run]
          env: [{name: TUNNEL_TOKEN, valueFrom: {secretKeyRef: {name: edge-tunnel, key: token}}}]
EOF
""")
    s.wait(0.6)
    edge = [cl.add(Pod("default", f"edge-7f9c5d6b8-{cl.suffix()}", None, None, s.sim, "Pending", "0/2", cpu=3, mem=34))
            for _ in range(6)]
    s.out("deployment.apps/edge created")
    s.wait(1.5)
    edge[0].node, edge[0].ip, edge[0].status = "general-p2v8h", "10.42.3.6", "ContainerCreating"
    s.wait(1.5)
    edge[0].status, edge[0].ready = "Running", "2/2"
    s.note("The AWS replica fits on the Mumbai node that is already running. The other five need nodes.")
    s.run("kubectl get nodeclaims -w")
    s.wait(1.0)
    fresh = [claim(n, "", "Unknown", launched=(n != "general-k3t7w"))
             for n in ("general-h8n2c", "general-k3t7w", "general-m5z4q", "general-v6b9r", "general-w2j8d")]
    running = [claim(n, n, "True") for n in ("general-p2v8h", "general-q4m9d", "general-x7k2p")]
    s.out(hdr + "\n" + "\n".join(fresh + running), 0.05)
    s.note("Each new node is the cheapest fitting offering of its own cloud. Google Cloud's row has no type yet:")
    s.wait(1.5)
    s.out(claim("general-k3t7w", "", "Unknown"))
    s.note("its first pick had no capacity, and the same launch tried the next offering.",
           "Google Cloud answered ZONE_RESOURCE_POOL_EXHAUSTED for e2-medium in us-central1-a. SCarpenter marked "
           "that offering unavailable (for 3 minutes by default, for every class) and the same launch tried the "
           "next candidate: the same type and price in us-central1-b. No human, no retry loop of your own.")
    s.run("kubectl describe nodeclaim general-k3t7w | tail -n 5")
    s.wait(0.6)
    s.out("Events:\n"
          "  Type    Reason          Age   From       Message\n"
          "  ----    ------          ----  ----       -------\n"
          "  Normal  LaunchAttempts  9s    karpenter  launch-attempts v1 tried=2 shown=2 "
          "launched=us-central1|us-central1-b|on-demand|gcp.e2-medium\n"
          "us-central1|us-central1-a|on-demand|gcp.e2-medium|InsufficientCapacity|ZONE_RESOURCE_POOL_EXHAUSTED|"
          "The zone 'projects/demo-project/zones/us", 0.05)
    s.wait(2.0)
    s.note("Time-lapse while five servers in five countries boot.")
    k9s_view("nodes")
    places = [  # node, tailnet IP, pod CIDR, arch, cpus
        ("general-h8n2c", "100.64.0.11", "10.42.5", "amd64", 2),
        ("general-w2j8d", "100.64.0.14", "10.42.8", "amd64", 2),
        ("general-m5z4q", "100.64.0.13", "10.42.7", "amd64", 2),
        ("general-k3t7w", "100.64.0.10", "10.42.4", "amd64", 2),
        ("general-v6b9r", "100.64.0.12", "10.42.6", "amd64", 2),
    ]
    s.wait(3.0, lapse=12)
    for i, (name, ip, cidr, arch, cpus) in enumerate(places):
        node_up(Node(name, ip, s.sim, arch=arch, cpus=cpus, mem_gi=4), cidr, [edge[i + 1]], quick=True)
    s.wait(1.0)
    s.ctrl_c()
    s.run("kubectl get nodes -L scarpenter.sparecores.com/vendor,scarpenter.sparecores.com/city")
    s.wait(0.6)
    cities = {"cp-1": ("", ""), "general-h8n2c": ("hcloud", "helsinki"), "general-k3t7w": ("gcp", "council-bluffs"),
              "general-m5z4q": ("upcloud", "sydney"), "general-p2v8h": ("aws", "mumbai"),
              "general-q4m9d": ("upcloud", "san-jose"), "general-v6b9r": ("ovh", "beauharnois"),
              "general-w2j8d": ("vultr", "johannesburg"), "general-x7k2p": ("upcloud", "frankfurt")}
    rows = ["NAME            STATUS   ROLES                AGE     VERSION        VENDOR    CITY"]
    for name in sorted(cl.nodes):
        n = cl.nodes[name]
        vendor, city = cities[name]
        rows.append(f"{name:<15} {n.status:<8} {n.role:<20} {human_age(s.sim - n.born):<7} {n.version:<14} "
                    f"{vendor:<9} {city}")
    s.out("\n".join(rows), 0.05)
    s.note("Six clouds, five continents, one Deployment. No federation layer, no per-cloud node groups.")
    s.wait(2.0)

    s.note("From a laptop in Europe: which replica answers?")
    s.run("while sleep 1; do curl -s https://edge.demo.example.com | grep Name; done")
    for _ in range(4):
        s.wait(1.1)
        s.out("Name: general-h8n2c")
    s.note("Helsinki, the closest replica to a European visitor.",
           "Cloudflare forwards each request to the geographically closest replica (Cloudflare's tunnel "
           "availability docs): for a visitor in Europe, the replica on the Hetzner node in Helsinki.")
    s.wait(1.0)
    s.out("Name: general-h8n2c")
    s.note("Now the Hetzner server in Helsinki is powered off in Hetzner's console, to play an outage.",
           "Done separately, to play an outage: the Hetzner server in Helsinki is powered off in Hetzner's "
           "console. Nothing in the cluster is told about it.", external=True)
    s.wait(3.2)
    for _ in range(5):
        s.out("Name: general-v6b9r")
        s.wait(1.1)
    s.note("The requests moved to another replica: OVHcloud in Beauharnois.",
           "The Helsinki connector's connections are gone, and when a connection fails Cloudflare retries "
           "with other replicas (its docs give no guarantee which one; here OVHcloud in Beauharnois). Expect a "
           "short hiccup: Cloudflare does not document how fast it notices that a host vanished. Replicas are "
           "for failover, not load balancing.")
    s.ctrl_c()
    s.note("Kubernetes notices too, after the node-monitor grace period (50 s by default):")
    hel = cl.nodes["general-h8n2c"]
    s.wait(4.0, lapse=12)
    hel.status = "NotReady"
    for p in cl.pods.values():
        if p.node == hel.name:
            p.ready = "0/" + p.ready.split("/")[1]
    s.frame()
    s.wait(2.5)
    s.note("The node is NotReady and its pods are marked not ready, so cluster Services skip them too. "
           "Cloudflare did not have to wait for that.",
           "Kubernetes noticed after node-monitor-grace-period (50 s by default): the node is NotReady and its "
           "pods are no longer ready, so in-cluster Services stop sending them traffic too. For health checks "
           "and steering policies (latency, geography, failover pools) Cloudflare Load Balancing can sit in front: "
           "one tunnel per cloud, one pool per tunnel; its monitor checks that cloudflared is reachable, not the "
           "app behind it.")
    s.note("Clean up: delete the Deployment, and the NodeClaim of the dead server, which SCarpenter deletes at "
           "Hetzner.")
    s.run("kubectl delete deployment edge")
    s.wait(0.4)
    for p in edge:
        p.status = "Terminating"
    s.out('deployment.apps "edge" deleted')
    s.wait(1.5)
    for p in edge:
        cl.remove(p)
    s.frame()
    s.run("kubectl delete nodeclaim general-h8n2c")
    s.wait(0.6)
    s.out('nodeclaim.karpenter.sh "general-h8n2c" deleted', 0.5)
    s.note("Karpenter consolidates the empty nodes; time-lapse.")
    for name in ("general-h8n2c", "general-k3t7w", "general-v6b9r", "general-m5z4q", "general-w2j8d"):
        for p in list(cl.pods.values()):
            if p.node == name:
                cl.remove(p)
        del cl.nodes[name]
        s.wait(1.0, lapse=8)
    s.wait(1.5)
    k9s_view("pods")
    s.wait(1.0)

    # 10 -----------------------------------------------------------------
    s.start_chapter("Is my website fast everywhere?")
    s.note("A site hosted elsewhere (not in this cluster): can people reach it all around the world, and how fast?",
           "A website that has nothing to do with this cluster, hosted in Nuremberg: can people reach it from "
           "everywhere, and how slow is it far away? Instead of a monitoring service, run a probe from the "
           "cheapest node of every continent, and let the nodes go when the probes are done.")
    s.note("The probe: one pod per continent, curl timings, then a table with the city and vendor of each node.")
    s.run("cat probe.sh")
    s.wait(0.3)
    s.out(r"""
#!/bin/sh
# probe.sh URL: time URL from the cheapest node of every continent
continents="africa asia europe north-america oceania south-america"
for c in $continents; do
  kubectl run "probe-$c" --restart=Never --labels=app=probe --image=curlimages/curl:8.23.0 \
    --overrides='{"spec":{"nodeSelector":{"scarpenter.sparecores.com/continent":"'"$c"'"}}}' \
    -- -s -o /dev/null -w '%{time_connect} %{time_appconnect} %{time_starttransfer} %{http_code}' "$1"
done
kubectl wait pod -l app=probe --for=jsonpath='{.status.phase}'=Succeeded --timeout=10m >/dev/null
echo "CONTINENT      CITY           VENDOR    CONNECT     TLS  1ST BYTE  HTTP"
for c in $continents; do
  node=$(kubectl get pod "probe-$c" -o jsonpath='{.spec.nodeName}')
  where=$(kubectl get node "$node" -o jsonpath='{.metadata.labels.scarpenter\.sparecores\.com/city} {.metadata.labels.scarpenter\.sparecores\.com/vendor}')
  kubectl logs "probe-$c" | awk -v c="$c" -v w="$where" '{split(w, a, " ");
    printf "%-14s %-14s %-8s %5.0f ms %4.0f ms %6.0f ms  %s\n", c, a[1], a[2], $1*1000, $2*1000, $3*1000, $4}'
done
kubectl delete pod -l app=probe --wait=false >/dev/null
""", 0.03)
    s.wait(3.0)
    s.run("./probe.sh https://shop.example.com")
    s.wait(0.5)
    conts = ["africa", "asia", "europe", "north-america", "oceania", "south-america"]
    probes = {}
    for c in conts:
        probes[c] = cl.add(Pod("default", f"probe-{c}", None, None, s.sim, "Pending", "0/1", cpu=1, mem=3))
        s.out(f"pod/probe-{c} created", 0.35)
    s.note("Europe, Asia and North America fit on nodes that already run. Africa, Oceania and South America get "
           "the cheapest node there.",
           "Three probes fit on the nodes that already run (Frankfurt, Mumbai, San Jose), which costs nothing extra. "
           "For Africa, Oceania and South America SCarpenter launches the cheapest node of each continent: a "
           "1 GiB Vultr instance in Johannesburg, an UpCloud plan in Sydney, a Vultr instance in Santiago.")
    for c, node, ip in (("europe", "general-x7k2p", "10.42.1.9"), ("asia", "general-p2v8h", "10.42.3.9"),
                        ("north-america", "general-q4m9d", "10.42.2.9")):
        probes[c].node, probes[c].ip, probes[c].status = node, ip, "ContainerCreating"
    s.wait(1.5)
    for c in ("europe", "asia", "north-america"):
        probes[c].status = "Completed"
    s.wait(3.0, lapse=12)
    for c, (name, ip, cidr) in {"africa": ("general-b7x3n", "100.64.0.15", "10.42.9"),
                                "oceania": ("general-r4k8s", "100.64.0.16", "10.42.10"),
                                "south-america": ("general-f9t2v", "100.64.0.17", "10.42.11")}.items():
        node_up(Node(name, ip, s.sim, cpus=1, mem_gi=1), cidr, [probes[c]], quick=True)
        probes[c].status, probes[c].ready = "Completed", "0/1"
    s.wait(1.5)
    results = [  # continent, city, vendor, connect, TLS, first byte (ms)
        ("africa", "johannesburg", "vultr", 166, 333, 521),
        ("asia", "mumbai", "aws", 121, 243, 386),
        ("europe", "frankfurt", "upcloud", 4, 9, 33),
        ("north-america", "san-jose", "upcloud", 153, 306, 481),
        ("oceania", "sydney", "upcloud", 272, 545, 839),
        ("south-america", "santiago", "vultr", 226, 452, 702),
    ]
    s.write("CONTINENT      CITY           VENDOR    CONNECT     TLS  1ST BYTE  HTTP")
    s.write("   # example figures\n", C_NOTE)
    s.wait(0.03)
    for c, city, vendor, conn, tls, ttfb in results:
        s.out(f"{c:<14} {city:<14} {vendor:<8} {conn:5d} ms {tls:4d} ms {ttfb:6d} ms  200", 0.25)
    for p in probes.values():
        p.status = "Terminating"
    s.wait(1.0)
    for p in probes.values():
        cl.remove(p)
    s.frame()
    s.note("In this example the site is reachable everywhere (HTTP 200), but Sydney waits 0.8 s for the first byte: "
           "that would be a case for a CDN or a copy in Asia-Pacific.",
           "The response times are example figures. In this example the site answers on every continent. Connect "
           "time is about one round trip; TLS adds one more and the first byte another plus the server's time. Sydney "
           "waits 0.8 s for the first byte, Frankfurt 33 ms: that would be a case for a CDN or a copy of the site in "
           "Asia-Pacific.")
    s.note("The three extra nodes are empty again; Karpenter removes them (time-lapse).")
    for name in ("general-b7x3n", "general-r4k8s", "general-f9t2v"):
        for p in list(cl.pods.values()):
            if p.node == name:
                cl.remove(p)
        del cl.nodes[name]
        s.wait(1.0, lapse=8)
    s.wait(1.5)

    # 11 -----------------------------------------------------------------
    s.start_chapter("Clean up")
    s.note("Delete the workloads; Karpenter removes the nodes that became empty, and SCarpenter deletes the "
           "servers.")
    s.run("kubectl delete pod ping-us ping-in")
    s.wait(0.4)
    for p in (p_us, p_in):
        p.status, p.ready = "Terminating", "0/1"
    s.out('pod "ping-us" deleted', 0.6)
    s.out('pod "ping-in" deleted', 0.4)
    s.wait(1.5)
    for p in (p_us, p_in):
        cl.remove(p)
    s.frame()
    s.run("kubectl get nodeclaims -w")
    s.wait(0.8)
    s.out(hdr + "\n"
          + claim("general-p2v8h", "general-p2v8h", "True") + "\n"
          + claim("general-q4m9d", "general-q4m9d", "True") + "\n"
          + claim("general-x7k2p", "general-x7k2p", "True"), 0.05)
    s.wait(3.0, lapse=6)
    for name, ip in (("general-p2v8h", "100.64.0.9"), ("general-q4m9d", "100.64.0.8")):
        cl.nodes[name].status = "NotReady"
        for p in list(cl.pods.values()):
            if p.node == name:
                p.status, p.ready = "Terminating", "0/1"
        s.wait(1.5, lapse=6)
        for p in list(cl.pods.values()):
            if p.node == name:
                cl.remove(p)
        del cl.nodes[name]
        s.frame()
    s.wait(1.5)
    s.ctrl_c()
    s.run("kubectl get nodeclaims")
    s.wait(0.5)
    s.out(hdr + "\n" + claim("general-x7k2p", "general-x7k2p", "True"))
    s.note("The Frankfurt node stays: hello and web still run on it.")
    s.wait(1.0)
    s.note("Docs, set-up guides for each cloud, and the API: github.com/SpareCores/scarpenter")
    s.finish_speech()
    s.prompt()
    s.wait(4.0)
    if s.notes[-1]["end"] is None:
        s.notes[-1]["end"] = round(s.t, 3)


def xterm256(n: int) -> str:
    base = ["#000000", "#cd0000", "#00cd00", "#cdcd00", "#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
            "#7f7f7f", "#ff0000", "#00ff00", "#ffff00", "#5c5cff", "#ff00ff", "#00ffff", "#ffffff"]
    if n < 16:
        return base[n]
    if n < 232:
        n -= 16
        lv = [0, 95, 135, 175, 215, 255]
        return "#%02x%02x%02x" % (lv[n // 36], lv[n // 6 % 6], lv[n % 6])
    g = 8 + 10 * (n - 232)
    return "#%02x%02x%02x" % (g, g, g)


def spans(row: str):
    """(text, fg, bg, bold, italic) runs of a row this script rendered."""
    fg, bg, bold, italic = None, None, False, False
    for part in re.split(r"(\x1b\[[0-9;]*[mK])", row):
        if not part:
            continue
        if part.startswith("\x1b["):
            if part.endswith("K"):
                continue
            codes = [int(c) for c in part[2:-1].split(";") if c] or [0]
            i = 0
            while i < len(codes):
                c = codes[i]
                if c == 0:
                    fg, bg, bold, italic = None, None, False, False
                elif c == 1:
                    bold = True
                elif c == 3:
                    italic = True
                elif c in (38, 48) and i + 2 < len(codes):
                    if c == 38:
                        fg = xterm256(codes[i + 2])
                    else:
                        bg = xterm256(codes[i + 2])
                    i += 2
                i += 1
            continue
        yield part, fg, bg, bold, italic


def poster_svg(rows: list[str], play_button: bool, minutes: int) -> str:
    from xml.sax.saxutils import escape
    cw, lh, fs, pad, bar = 8.4, 17, 14, 14, 30
    w, h = COLS * cw + 2 * pad, ROWS * lh + 2 * pad + bar
    out = [f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w:.0f} {h:.0f}" width="{w:.0f}" height="{h:.0f}" '
           'role="img" aria-label="SCarpenter walkthrough: k9s on top, the shell below">',
           f'<rect width="{w:.0f}" height="{h:.0f}" rx="10" fill="#0a0b0e"/>',
           f'<rect width="{w:.0f}" height="{bar}" rx="10" fill="#1b1e24"/><rect y="{bar - 10}" width="{w:.0f}" height="10" fill="#1b1e24"/>',
           '<circle cx="20" cy="15" r="6" fill="#ff5f57"/><circle cx="40" cy="15" r="6" fill="#febc2e"/>'
           '<circle cx="60" cy="15" r="6" fill="#28c840"/>',
           f'<text x="{w / 2:.0f}" y="20" fill="#9aa2ae" font-family="system-ui, sans-serif" font-size="13" '
           'text-anchor="middle">SCarpenter: from an empty cluster to nodes on five continents</text>',
           f'<g font-family="\'IBM Plex Mono\', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace" '
           f'font-size="{fs}" xml:space="preserve">']
    for r, row in enumerate(rows):
        col = 0
        y = bar + pad + r * lh
        for text, fg, bg, bold, italic in spans(row):
            x = pad + col * cw
            if bg:
                out.append(f'<rect x="{x:.1f}" y="{y:.1f}" width="{len(text) * cw:.1f}" height="{lh}" fill="{bg}"/>')
            attrs = f' fill="{fg or "#d0d0d0"}"'
            attrs += ' font-weight="700"' if bold else ""
            attrs += ' font-style="italic"' if italic else ""
            # Every word at its own column: alignment holds whatever monospace font renders it.
            for m in re.finditer(r"\S+", text):
                out.append(f'<text x="{x + m.start() * cw:.1f}" y="{y + lh - 4:.1f}"{attrs}>{escape(m.group())}</text>')
            col += len(text)
    out.append("</g>")
    if play_button:
        cx, cy = w / 2, bar + pad + (BAR_ROW - 0.5) * lh
        out.append(f'<rect width="{w:.0f}" height="{h:.0f}" rx="10" fill="#000" opacity=".25"/>')
        out.append(f'<g transform="translate({cx:.0f} {cy:.0f})"><rect x="-380" y="-52" width="760" height="104" rx="52" '
                   'fill="#f5a524"/><path d="M-325 -24 L-283 0 L-325 24 Z" fill="#111"/>'
                   '<text x="28" y="12" fill="#111" font-family="system-ui, sans-serif" font-size="38" font-weight="600" '
                   f'text-anchor="middle">Take the walkthrough · {minutes} min</text></g>')
    out.append("</svg>")
    return "\n".join(out) + "\n"


def main() -> None:
    out = sys.argv[1]
    os.makedirs(out, exist_ok=True)
    s = Screen()
    s.emit("\x1b[?25l\x1b[2J\x1b[H")
    play(s)
    header = {
        "version": 2,
        "width": COLS,
        "height": ROWS,
        "timestamp": 1796112000,
        "title": "SCarpenter: from an empty cluster to nodes on five continents (emulated)",
        "env": {"TERM": "xterm-256color", "SHELL": "/bin/bash"},
    }
    with open(os.path.join(out, "demo.cast"), "w") as f:
        f.write(json.dumps(header) + "\n")
        for e in s.events:
            f.write(json.dumps(e, ensure_ascii=False) + "\n")
    with open(os.path.join(out, "annotations.json"), "w") as f:
        json.dump({"duration": round(s.t, 3), "chapters": s.chapters, "notes": s.notes}, f, indent=1)
    for name, button in (("poster.svg", False), ("readme.svg", True)):
        with open(os.path.join(out, name), "w") as f:
            f.write(poster_svg(s.poster, button, round(s.t / 60)))
    print(f"demo.cast: {s.t:.0f}s, {len(s.events)} events, {len(s.chapters)} chapters, {len(s.notes)} notes")


if __name__ == "__main__":
    main()
