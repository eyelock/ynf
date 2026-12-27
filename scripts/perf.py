#!/usr/bin/env python3
"""Times ynf's commands against throwaway stores, a fake GitHub and a local git remote.

  python3 scripts/perf.py --ynf develop=bin/ynf --ynf release=/path/to/ynf-0.6.0/ynf

Nothing leaves the machine and nothing outside a new temporary folder is read or written: HOME,
XDG_STATE_HOME, YNH_HOME and YNR_SPOOL all point into it. ynh, ynm and ynr are used only when
named with --with, and docker only with --docker. docs/reference/performance.md says what the
last run found.
"""

import argparse, base64, json, os, shutil, sqlite3, statistics, subprocess, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, unquote, urlparse

LANES = """version: 1
lanes:
  fmt:
    kind: originate
    intake: [{github.search: "label:ynf:fmt", every: 5m}]
    run: {runner: command, executor: %(executor)s, image: %(image)s, command: {argv: [sh, -c, "echo x >> touched.txt"]}}
    when: {converged: open_pr}
  off:
    kind: originate
    enabled: false
    intake: [{github.search: "label:ynf:off", every: 5m}]
    run: {runner: command, command: {argv: ["true"]}}
    when: {converged: open_pr}
"""


# How many of a grown store's items are open proposals.
OPEN = 100
STEP = "start, an item already tracked"


def git(cwd, *args):
    """git with none of the user's settings: no signing, hooks or background maintenance."""
    env = dict(os.environ, GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
    base = ["git", "-c", "gc.auto=0", "-c", "maintenance.auto=false"]
    p = subprocess.run(base + list(args), cwd=cwd, env=env, capture_output=True, text=True)
    if p.returncode:
        raise subprocess.CalledProcessError(p.returncode, p.args, p.stdout, p.stderr)
    return p.stdout.strip()


class Forge:
    """Enough of GitHub for every command: issues, pull requests, checks, contents, search, GraphQL."""

    def __init__(self, remote, latency):
        self.remote, self.latency = remote, latency
        self.executor, self.image, self.lanes = "process", "alpine:3.20", None
        self.tickets, self.pulls, self.requests = {}, {}, []
        forge = self

        class H(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, *a):
                pass

            def handle_any(self):
                t = time.perf_counter()
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
                time.sleep(forge.latency)
                code, reply = forge.route(self.command, urlparse(self.path), json.loads(body or b"null"))
                data = json.dumps(reply).encode()
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
                forge.requests.append((self.command, urlparse(self.path).path, time.perf_counter() - t))

            do_GET = do_POST = do_PATCH = do_DELETE = do_PUT = handle_any

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), H)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.url = "http://127.0.0.1:%d" % self.server.server_port

    def ticket(self, n, labels, state="open"):
        self.tickets[n] = {"number": n, "state": state, "title": "Ticket %d" % n, "body": "Body of ticket %d. " % n * 20,
                           "labels": [{"name": x} for x in labels], "repository_url": self.url + "/repos/o/r",
                           "html_url": self.url + "/o/r/issues/%d" % n}

    def sha(self, ref):
        try:
            return git(self.remote, "rev-parse", "--verify", "-q", ref)
        except subprocess.CalledProcessError:
            return None

    def route(self, method, url, body):
        p, q = unquote(url.path), parse_qs(url.query)
        missing = (404, {"message": "Not Found"})
        if p == "/graphql":
            n = body["variables"]["number"]
            fix = self.tickets.get(n, {}).get("fix")
            nodes = []
            if fix:
                nodes = [{"closer": {"__typename": "PullRequest", "number": 1000 + n, "merged": True,
                                     "mergeCommit": {"oid": fix, "messageHeadline": "fix", "parents": {"totalCount": 1}},
                                     "commits": {"totalCount": 1, "nodes": [{"commit": {"messageHeadline": "fix"}}]}}}]
            return 200, {"data": {"repository": {"issue": {"timelineItems": {"nodes": nodes}}}}}
        if p == "/search/issues":
            query = q["q"][0]
            label = query.split("label:")[1].split()[0]
            closed = "is:closed" in query
            items = [t for t in self.tickets.values()
                     if (t["state"] == "closed") == closed and any(x["name"] == label for x in t["labels"])]
            return 200, {"total_count": len(items), "items": items[:100]}
        if p == "/repos/o/r":
            return 200, {"default_branch": "main", "full_name": "o/r"}
        rest = p.removeprefix("/repos/o/r/")
        if rest == p:
            return missing
        if rest.startswith("contents/"):
            path = rest.removeprefix("contents/")
            if path == ".agents/factory/lanes.yaml":
                text = self.lanes or LANES % {"executor": self.executor, "image": self.image}
                return 200, {"type": "file", "encoding": "base64", "content": base64.b64encode(text.encode()).decode()}
            if path == ".github/workflows":
                return 200, [{"type": "file", "name": "ci.yml"}]
            return missing
        if rest.startswith("branches/"):
            name = rest.removeprefix("branches/")
            if name.endswith("/protection/required_status_checks"):
                return 404, {"message": "Branch not protected"}
            sha = self.sha("refs/heads/" + name)
            return (200, {"name": name, "commit": {"sha": sha}}) if sha else missing
        if rest.startswith("rules/branches/"):
            return 200, []
        if rest.startswith("commits/"):
            tail = rest.removeprefix("commits/")
            if tail.endswith("/check-runs"):
                return 200, {"total_count": 1, "check_runs": [{"name": "ci", "status": "completed", "conclusion": "success", "app": {"id": 1, "slug": "ci"}}]}
            if tail.endswith("/status"):
                return 200, {"state": "success", "statuses": []}
            sha = self.sha(tail)
            return (200, {"sha": sha}) if sha else missing
        parts = rest.split("/")
        if parts[0] == "issues":
            n = int(parts[1])
            if len(parts) == 2:
                return (200, self.tickets[n]) if n in self.tickets else missing
            if parts[2] == "comments":
                return (201, {}) if method == "POST" else (200, [])
            return 200, []
        if parts[0] == "pulls":
            if len(parts) == 1 and method == "POST":
                n = 5000 + len(self.pulls)
                self.pulls[n] = body
                return 201, {"number": n}
            if len(parts) == 1:
                head = q.get("head", [""])[0].split(":")[-1]
                return 200, [{"number": n} for n, b in self.pulls.items() if b["head"] == head]
            n = int(parts[1])
            if n not in self.pulls:
                return missing
            if len(parts) == 3:
                return 200, []
            b = self.pulls[n]
            repo = {"full_name": "o/r"}
            return 200, {"number": n, "state": "open", "draft": True, "merged": False,
                         "head": {"ref": b["head"], "sha": self.sha("refs/heads/" + b["head"]), "repo": repo},
                         "base": {"ref": b["base"], "repo": repo}}
        return missing


class World:
    """A scratch home with a config, a remote repository and a fake forge."""

    def __init__(self, ynf, args, latency=0.0, spool=True):
        self.ynf, self.args = ynf, args
        self.root = tempfile.mkdtemp(prefix="ynf-perf-")
        self.home = os.path.join(self.root, "home")
        os.makedirs(os.path.join(self.home, "factory"))
        self.path = os.path.join(self.root, "path")
        os.makedirs(self.path)
        for tool in ["git", *args.with_tools, *(["docker"] if args.docker else [])]:
            found = shutil.which(tool)
            if not found:
                sys.exit("%s is not on PATH" % tool)
            os.symlink(found, os.path.join(self.path, tool))
            if tool == "ynm" and shutil.which("node"):
                os.symlink(shutil.which("node"), os.path.join(self.path, "node"))
        self.env = {"HOME": self.home, "PATH": self.path + ":/usr/bin:/bin", "GITHUB_TOKEN": "x",
                    "XDG_STATE_HOME": os.path.join(self.root, "state"), "YNH_HOME": os.path.join(self.root, "ynh"),
                    "GIT_CONFIG_GLOBAL": os.path.join(self.root, "gitconfig"), "GIT_CONFIG_NOSYSTEM": "1"}
        if spool:
            self.env["YNR_SPOOL"] = os.path.join(self.root, "spool")
            os.makedirs(self.env["YNR_SPOOL"])
        self.remote = self.make_remote()
        with open(self.env["GIT_CONFIG_GLOBAL"], "w") as f:
            f.write('[url "file://%s"]\n\tinsteadOf = https://github.com/o/r.git\n' % self.remote)
        if "ynm" in args.with_tools:
            subprocess.run(["ynm", "init", "--personal", "--no-hooks", "--no-clients"], env=self.env, cwd=self.home,
                           check=True, capture_output=True)
        self.forge = Forge(self.remote, latency)
        self.env["YNF_GITHUB_API"] = self.forge.url
        self.config = os.path.join(self.home, "factory", "config.yaml")
        with open(self.config, "w") as f:
            f.write("version: 1\nrepos: [o/r]\n")
        self.lanes_file = os.path.join(self.root, "lanes.yaml")
        with open(self.lanes_file, "w") as f:
            f.write(LANES % {"executor": "process", "image": "alpine:3.20"})

    def make_remote(self):
        src, bare = os.path.join(self.root, "src"), os.path.join(self.root, "origin.git")
        git(None, "init", "-q", "-b", "main", src)
        for i in range(self.args.files):
            d = os.path.join(src, "pkg%02d" % (i % 40))
            os.makedirs(d, exist_ok=True)
            with open(os.path.join(d, "f%04d.go" % i), "w") as f:
                f.write("package p%02d\n\n// F%d is a function.\nfunc F%d() int { return %d }\n" % (i % 40, i, i, i) * 1)
                f.write("// %s\n" % base64.b64encode(os.urandom(3000)).decode())
        who = ["-c", "user.name=p", "-c", "user.email=p@example.invalid"]
        git(src, "add", "-A")
        git(src, *who, "commit", "-qm", "files")
        for i in range(self.args.commits):
            git(src, *who, "commit", "-qm", "c%d" % i, "--allow-empty")
        self.base = git(src, "rev-parse", "HEAD")
        with open(os.path.join(src, "fix.txt"), "w") as f:
            f.write("fixed\n")
        git(src, "add", "-A")
        git(src, *who, "commit", "-qm", "fix")
        self.fix = git(src, "rev-parse", "HEAD")
        git(None, "clone", "-q", "--bare", src, bare)
        return bare

    def run(self, *argv, extra=None, check=True, glob=(), stdin=""):
        env = dict(self.env, **(extra or {}))
        start = time.perf_counter()
        p = subprocess.run([self.ynf, "--config", self.config, *glob, *argv], env=env, cwd=self.root,
                           capture_output=True, text=True, input=stdin, timeout=600)
        ms = (time.perf_counter() - start) * 1000
        if check is not None and (p.returncode == 0) != check:
            sys.exit("ynf %s: exit %d\n%s%s" % (" ".join(argv), p.returncode, p.stdout, p.stderr))
        p.ms = ms
        return p

    def breakdown(self, argv, glob=()):
        """Runs a command once more, traced: how long its git, ynh, ynm and ynr children and the fake
        forge's requests took. Children may overlap, and the trace and shims add a little time."""
        trace = os.path.join(self.root, "git-trace")
        log = os.path.join(self.root, "tool-trace")
        shims = os.path.join(self.root, "shims")
        os.makedirs(shims, exist_ok=True)
        for tool in ("ynh", "ynm", "ynr", "docker"):
            found = os.path.join(self.path, tool)
            if os.path.exists(found):
                with open(os.path.join(shims, tool), "w") as f:
                    f.write("#!%s -IS\nimport subprocess,sys,time\nt=time.time()\n"
                            "c=subprocess.call([%r]+sys.argv[1:])\n"
                            "open(%r,'a').write('%s %%s %%f\\n'%%(' '.join(a for a in sys.argv[1:3] if a.isalpha()) or '-',time.time()-t))\n"
                            "sys.exit(c)\n" % (sys.executable, found, log, tool))
                os.chmod(os.path.join(shims, tool), 0o755)
        for f in (trace, log):
            if os.path.exists(f):
                os.remove(f)
        seen = len(self.forge.requests)
        p = self.run(*argv, glob=glob, extra={"GIT_TRACE2_EVENT": trace, "PATH": shims + ":" + self.env["PATH"]})
        requests = self.forge.requests[seen:]
        names, parts = {}, {}

        def add(k, ms):
            n, total = parts.get(k, (0, 0))
            parts[k] = (n + 1, total + ms)

        if os.path.exists(trace):
            with open(trace) as f:
                for line in f:
                    e = json.loads(line)
                    if "/" in e["sid"]:
                        continue  # a git that git started: its time is in its parent's
                    if e["event"] == "start":
                        words = e["argv"][1:]
                        while words and words[0] == "-c":
                            words = words[2:]
                        names[e["sid"]] = "git " + words[0]
                    elif e["event"] == "atexit":
                        add(names.get(e["sid"], "git"), e["t_abs"] * 1000)
        if os.path.exists(log):
            with open(log) as f:
                for line in f:
                    *name, secs = line.split()
                    add(" ".join(name), float(secs) * 1000)
        return dict(total_ms=round(p.ms), api_requests=len(requests),
                    api_ms=round(sum(r[2] for r in requests) * 1000),
                    children={k: [n, round(t)] for k, (n, t) in sorted(parts.items(), key=lambda x: -x[1][1])})

    def db(self):
        return sqlite3.connect(os.path.join(os.path.dirname(self.config), "state.db"))

    def grow(self, n):
        """Copies the one item in the store, with its log, until there are n items. The first OPEN are
        left in review, as that one is; the rest are done: stored items a step has no use for."""
        db = self.db()
        (key, version, body), = db.execute("select key, version, body from docs where key like 'item/%'").fetchall()
        log = db.execute("select item, id, time, kind, body from log where item = ?", (key,)).fetchall()
        doc = json.loads(body)
        number = key.rsplit("/", 1)[1]
        for i in range(1, n):
            m = 100000 + i
            new = key[: -len(number)] + str(m)
            text = body.decode().replace(key, new).replace('"number":%s' % number, '"number":%d' % m).replace("#%s" % number, "#%d" % m)
            if i >= OPEN:
                text = json.dumps(dict(json.loads(text), state="done"), separators=(",", ":"))
            db.execute("insert into docs values (?, ?, ?)", (new, version, text.encode()))
            db.executemany("insert into log values (?, ?, ?, ?, ?)",
                           [(new, r[1], r[2], r[3], r[4]) for r in log])
        db.commit()
        db.execute("pragma wal_checkpoint(truncate)")
        db.close()
        return doc, len(log)

    def close(self):
        self.forge.server.shutdown()
        shutil.rmtree(self.root, ignore_errors=True)


def load():
    return "%.1f" % os.getloadavg()[0]


def summary(times, **more):
    return dict(first_ms=round(times[0]), median_ms=round(statistics.median(times[1:] or times)),
                min_ms=round(min(times)), max_ms=round(max(times)), runs=len(times), **more)


def measure(world, argv, runs, before=None, **kw):
    """Runs a command runs+1 times: the first is reported alone, the rest as the warm median.
    before(i) prepares the store for run i and may return the arguments to use."""
    times, reqs = [], []
    for i in range(runs + 1):
        args = (before(i) if before else None) or argv
        seen = len(world.forge.requests)
        times.append(world.run(*args, **kw).ms)
        reqs.append(len(world.forge.requests) - seen)
    return summary(times, requests=reqs[-1], load=load())


def startup(ynf, args, out):
    w = World(ynf, args)
    # A copy at a new path: the first start of a binary the machine has not seen.
    cold = []
    for i in range(3):
        copy = os.path.join(w.root, "ynf-copy%d" % i)
        shutil.copy(ynf, copy)
        with open(copy, "ab") as f:
            f.write(b"\0" * (i + 1))
        subprocess.run(["codesign", "-f", "-s", "-", copy], capture_output=True)
        t = time.perf_counter()
        subprocess.run([copy, "version"], env=w.env, capture_output=True, check=True)
        cold.append((time.perf_counter() - t) * 1000)
    out["binary, first start"] = dict(median_ms=round(statistics.median(cold)), runs=3)
    for argv in (["version"], ["help"], ["telemetry", "registry"]):
        out[" ".join(argv)] = measure(w, argv, args.runs)
    w.close()


def seeded(ynf, args, items, spool=True):
    """A world with items items: one worked to a draft pull request by sweep, then copied."""
    w = World(ynf, args, spool=spool)
    w.forge.ticket(1, ["ynf:fmt"])
    w.run("sweep", glob=["--interactive"])
    time.sleep(0.2)
    w.run("sweep", glob=["--interactive"])
    w.forge.tickets[1]["labels"] = []
    _, entries = w.grow(items)
    return w, entries


def due(w, args, count, out, label, runs=None):
    """Times a sweep that finds count of the items due, as open pull requests are every few minutes."""
    db = w.db()
    keys = [k for (k,) in db.execute("select key from docs where key like 'item/%%' order by key limit ?", (count,))]
    db.close()
    for k in keys:
        n = int(k.rsplit("/", 1)[1])
        if n not in w.forge.tickets:
            w.forge.ticket(n, [])

    def schedule(i):
        db = w.db()
        db.execute("delete from timers")
        db.executemany("insert into timers values (?, 0)", [(k,) for k in keys])
        db.commit()
        db.close()

    out[label] = measure(w, ["sweep"], args.runs if runs is None else runs, before=schedule)


def store(ynf, args, items, out):
    w, entries = seeded(ynf, args, items)
    size = os.path.getsize(os.path.join(os.path.dirname(w.config), "state.db"))
    out["_store"] = dict(items=items, log_entries_per_item=entries, state_db_bytes=size)
    host = "127.0.0.1"
    ref = "o/r#1"
    event = os.path.join(w.root, "event.json")
    with open(event, "w") as f:
        json.dump({"action": "labeled", "repository": {"full_name": "o/r"}, "issue": {"number": 1}}, f)
    cases = [
        ["doctor"], ["lanes", "validate", "--file", w.lanes_file], ["lanes", "validate", "--file", w.lanes_file, "--repo", "o/r"],
        ["lanes", "show"], ["harness"], ["forges"], ["trackers"], ["ticket", ref],
        ["items", "ls"], ["--format=json", "items", "ls"], ["items", "show", ref], ["items", "log", ref], ["replay", ref], ["stats"],
        ["sweep"], ["handle", "--github-event", event, "--github-event-name", "issues"],
        ["handle", "--github-event", event, "--github-event-name", "schedule"],
        ["shadow", "ls"],
    ]
    for argv in cases:
        label = " ".join(a for a in argv if a not in (w.lanes_file, event, "--file", "--github-event"))
        glob = [argv[0]] if argv[0].startswith("--") else []
        out[label] = measure(w, argv[len(glob):], args.runs, glob=glob, check=None)
        p = w.run(*argv[len(glob):], glob=glob, check=None)
        out[label]["exit"] = p.returncode
    # One step of one item and nothing else: what a step costs by the number of stored items.
    out[STEP] = measure(w, ["start", ref, "--lane", "fmt"], args.runs, glob=["--interactive"])
    for argv in (["doctor"], ["sweep"]):
        out["_where %s goes" % argv[0]] = w.breakdown(argv)
    out["pause"] = measure(w, ["pause", "fmt", "--reason", "perf"], args.runs)
    out["resume"] = measure(w, ["resume", "fmt", "--reason", "perf"], args.runs)
    out["items release"] = measure(w, ["items", "release", ref], args.runs)
    for count in (10, 100):
        if count <= items:
            due(w, args, count, out, "sweep, %d items due" % count, runs=3)
            w.forge.latency = args.latency
            due(w, args, count, out, "sweep, %d items due, %d ms per request" % (count, args.latency * 1000), runs=0)
            w.forge.latency = 0
    w.close()


def runs(ynf, args, items, out, spool=True, latency=0.0, executor="process"):
    """The commands that work a ticket. The agent is a shell one-liner, so the time is ynf's own
    plus git, and docker's for the docker executor."""
    w, _ = seeded(ynf, args, items, spool=spool)
    w.forge.latency = latency
    w.forge.executor = executor
    glob = [] if executor == "docker" else ["--interactive"]
    n = dict(v=10)

    def ticket():
        n["v"] += 1
        w.forge.ticket(n["v"], ["ynf:fmt"])
        return n["v"]

    def start(i):
        return ["start", "o/r#%d" % ticket()]

    def start_detach(i):
        return ["start", "o/r#%d" % ticket(), "--detach"]

    out["start (to a draft pull request)"] = measure(w, None, args.runs, before=start, glob=glob)
    if executor == "docker":
        out["_where start goes"] = w.breakdown(start(0), glob=glob)
    if executor == "process":

        def start_cold(i):
            shutil.rmtree(os.path.join(os.path.dirname(w.config), "work"), ignore_errors=True)
            return start(i)

        out["start, no clone of the repository yet"] = measure(w, None, args.runs, before=start_cold, glob=glob)
        out["_where start goes"] = w.breakdown(start(0), glob=glob)
    if executor == "process":
        out["start --detach"] = measure(w, None, args.runs, before=start_detach, glob=glob)
        w.run("sweep", glob=glob)
        for t in w.forge.tickets.values():
            t["labels"] = []

        def one_new(i):
            for t in w.forge.tickets.values():
                t["labels"] = []
            ticket()

        out["sweep, one new ticket"] = measure(w, ["sweep"], args.runs, before=one_new, glob=glob)
        one_new(0)
        out["_where sweep with one new ticket goes"] = w.breakdown(["sweep"], glob=glob)
        event = os.path.join(w.root, "event.json")

        def labelled(i):
            with open(event, "w") as f:
                json.dump({"action": "labeled", "repository": {"full_name": "o/r"}, "issue": {"number": ticket()}}, f)

        out["handle, one new ticket"] = measure(w, ["handle", "--github-event", event, "--github-event-name", "issues"],
                                                args.runs, before=labelled, glob=glob)
        # Shadow mode: closed tickets whose fix is in the history.
        for t in w.forge.tickets.values():
            t["labels"] = []
        for k in (901, 902, 903, 904, 905):
            w.forge.ticket(k, ["ynf:fmt"], state="closed")
            w.forge.tickets[k]["fix"] = w.fix
        for count in (1, 5):
            argv = ["shadow", "run", "fmt", "--limit", str(count), "--since", "3650d"]
            out["shadow run, %d candidate(s)" % count] = measure(w, argv, args.runs, glob=glob)
        out["_where shadow run of 1 goes"] = w.breakdown(["shadow", "run", "fmt", "--limit", "1", "--since", "3650d"], glob=glob)
        out["shadow report"] = measure(w, ["shadow", "report"], args.runs)
        out["shadow ls (with runs)"] = measure(w, ["shadow", "ls"], args.runs)
    w.close()


def edit(ynf, args, out):
    """The commands that show and change factory and lanes files. All are local and offline, so the
    store's size does not matter. Each run starts from the same files."""
    w = World(ynf, args)
    head, lane = LANES.split("lanes:\n")
    lane = lane.split("  off:")[0] % {"executor": "process", "image": "alpine:3.20"}
    lanes = head + "lanes:\n" + "".join(lane.replace("fmt", "lane%d" % i) for i in range(args.lanes))
    factory = os.path.join(w.root, ".agents", "factory")
    w.run("factory", "init", ".", "--repo", "o/r", "--title", "perf")
    lanes_file, factory_file = os.path.join(factory, "lanes.yaml"), os.path.join(factory, "factory.yaml")
    with open(lanes_file, "w") as f:
        f.write(lanes)
    with open(factory_file) as f:
        original = {lanes_file: lanes, factory_file: f.read()}
    out["_files"] = dict(lanes=args.lanes, lanes_yaml_bytes=len(lanes))

    def fresh(i):
        for path, text in original.items():
            with open(path, "w") as f:
                f.write(text)
        shutil.rmtree(os.path.join(w.root, "new"), ignore_errors=True)

    def change(path, value):
        return json.dumps([{"op": "set", "path": path, "value": value}])

    l, fa = ["--file", lanes_file], ["--file", factory_file]
    cases = [
        ("factory show", ["factory", "show", *fa], ""),
        ("factory edit", ["factory", "edit", *fa], change("/title", "changed")),
        ("factory init", ["factory", "init", "new", "--repo", "o/r"], ""),
        ("lanes show --file", ["lanes", "show", *l], ""),
        ("lanes edit", ["lanes", "edit", *l], change("/lanes/lane0/enabled", False)),
        ("lanes set", ["lanes", "set", "lane0", "enabled=false", *l], ""),
        ("lanes unset", ["lanes", "unset", "lane0", "run.image", *l], ""),
        ("lanes remove", ["lanes", "remove", "lane0", *l], ""),
        ("lanes add", ["lanes", "add", "added", "--copy", "lane0", *l], ""),
        ("lanes starters", ["lanes", "starters"], ""),
    ]
    for label, argv, stdin in cases:
        out[label] = measure(w, argv, args.runs, before=fresh, stdin=stdin, check=None)
        fresh(0)
        out[label]["exit"] = w.run(*argv, stdin=stdin, check=None).returncode
    w.close()


def reposize(ynf, args, out):
    """A run clones, checks out, commits and removes the whole repository, so its size matters."""
    given = args.files
    for files in (200, 2000, 10000):
        args.files = files
        w, _ = seeded(ynf, args, 1)
        n = dict(v=10)

        def start(i):
            n["v"] += 1
            w.forge.ticket(n["v"], ["ynf:fmt"])
            return ["start", "o/r#%d" % n["v"]]

        out["start, %d files" % files] = measure(w, None, args.runs, before=start, glob=["--interactive"])
        out["_where start goes, %d files" % files] = w.breakdown(start(0), glob=["--interactive"])
        w.close()
    args.files = given


# A stand-in for the claude CLI: it answers ynh's stream-json protocol, changes one file and ends its
# turn at once, so a ynh lane's time is ynf's, ynh's and git's. It runs no hooks: the real CLI does.
CLAUDE = """#!%s -IS
import json, sys
def say(**e):
    print(json.dumps(e), flush=True)
mode = sys.argv[sys.argv.index("--permission-mode") + 1] if "--permission-mode" in sys.argv else "default"
for line in sys.stdin:
    m = json.loads(line)
    if m.get("type") == "control_request":
        say(type="control_response", response=dict(subtype="success", request_id=m["request_id"], response={}))
    elif m.get("type") == "user":
        open("touched.txt", "a").write("x\\n")
        use = dict(input_tokens=1, output_tokens=1)
        say(type="system", subtype="init", permissionMode=mode, model="claude-perf")
        say(type="assistant", message=dict(id="m", model="claude-perf", role="assistant", usage=use,
                                           content=[dict(type="text", text="done")]))
        say(type="result", subtype="success", result="done", usage=use, total_cost_usd=0)
"""

YNH_LANE = """version: 1
lanes:
  fmt:
    kind: originate
    intake: [{github.search: "label:ynf:fmt", every: 5m}]
    run: {runner: ynh, executor: process, ynh: {harness: %s}}
    when: {converged: open_pr}
"""


def ynhlane(ynf, args, out):
    """A ticket to a draft pull request on a ynh lane, with a harness of one sensor, without
    and with hooks, beside the same ticket on a command lane. Needs --with ynh."""
    w, _ = seeded(ynf, args, 100)
    claude = os.path.join(w.path, "claude")
    with open(claude, "w") as f:
        f.write(CLAUDE % sys.executable)
    os.chmod(claude, 0o755)
    hook = [{"command": "true"}]
    # ynh converges only when a blocking sensor passes, so each harness has one.
    sensor = {"ok": {"category": "behaviour", "source": {"command": "true"}, "output": {"format": "text"}}}
    harnesses = {
        "1 sensor": {"sensors": sensor},
        "1 sensor and 4 hooks": {
            "sensors": sensor,
            "hooks": {k: hook for k in ("before_tool", "after_tool", "before_prompt", "on_stop")},
        },
    }
    n = dict(v=10)

    def start(i):
        n["v"] += 1
        w.forge.ticket(n["v"], ["ynf:fmt"])
        return ["start", "o/r#%d" % n["v"]]

    glob = ["--interactive"]
    out["start, command lane"] = measure(w, None, args.runs, before=start, glob=glob)
    for i, (label, extra) in enumerate(harnesses.items()):
        folder = os.path.join(w.root, "harness%d" % i)
        os.makedirs(os.path.join(folder, ".agents", "harness"))
        with open(os.path.join(folder, ".agents", "harness", "plugin.json"), "w") as f:
            json.dump(dict(name="perf%d" % i, version="0.1.0", default_vendor="claude", **extra), f)
        w.forge.lanes = YNH_LANE % folder
        out["start, ynh lane, " + label] = measure(w, None, args.runs, before=start, glob=glob)
        out["_where it goes, " + label] = w.breakdown(start(0), glob=glob)
        log = w.run("items", "log", "o/r#%d" % n["v"]).stdout
        if "converged" not in log:
            sys.exit("the ynh lane run did not converge:\n" + log)
    w.close()


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--ynf", action="append", required=True, help="label=path, repeatable")
    ap.add_argument("--runs", type=int, default=7, help="warm runs per command (default 7)")
    ap.add_argument("--items", default="100,1000", help="store sizes (default 100,1000)")
    ap.add_argument("--files", type=int, default=2000, help="files in the repository (default 2000)")
    ap.add_argument("--commits", type=int, default=500, help="commits in the repository (default 500)")
    ap.add_argument("--lanes", type=int, default=10, help="lanes in the file the edit part changes (default 10)")
    ap.add_argument("--with", dest="with_tools", default="", help="tools ynf may find, such as ynh,ynm,ynr")
    ap.add_argument("--docker", action="store_true", help="also time a run in the docker executor")
    ap.add_argument("--only", default="startup,edit,store,runs,reposize,latency,nospool",
                    help="parts to run: startup,edit,store,runs,reposize,latency,nospool, and ynh with --with ynh")
    ap.add_argument("--latency", type=float, default=0.1, help="the latency part's delay per API request, seconds")
    ap.add_argument("--out", help="write the results as JSON here too")
    args = ap.parse_args()
    args.with_tools = [t for t in args.with_tools.split(",") if t]
    if "ynh" in args.only.split(",") and "ynh" not in args.with_tools:
        ap.error("--only ynh needs --with ynh")
    only, sizes = args.only.split(","), [int(x) for x in args.items.split(",")]
    results = dict(started=time.strftime("%Y-%m-%d %H:%M %Z"), load=load(), with_tools=args.with_tools,
                   runs=args.runs, files=args.files, commits=args.commits, binaries={})

    def show(name, table):
        print("\n## %s" % name)
        for k, v in table.items():
            if k.startswith("_"):
                print("   %s: %s" % (k[1:], v))
            else:
                print("%-52s first %5s  median %5s ms  (%s-%s)  api %s  load %s%s" % (
                    k, v.get("first_ms", "-"), v["median_ms"], v.get("min_ms", "-"), v.get("max_ms", "-"),
                    v.get("requests", "-"), v.get("load", "-"), "  exit %d" % v["exit"] if v.get("exit") else ""))
        sys.stdout.flush()

    for spec in args.ynf:
        label, _, path = spec.partition("=")
        path = os.path.abspath(path)
        version = subprocess.run([path, "version"], capture_output=True, text=True, env={"HOME": "/nonexistent"}).stdout.strip()
        tables = results["binaries"][label] = dict(version=version)

        def part(name, fn, *a, **kw):
            table = tables[name] = {}
            fn(path, args, *a, table, **kw)
            show("%s (%s): %s" % (label, version, name), table)
            if args.out:
                with open(args.out, "w") as f:
                    json.dump(results, f, indent=1)

        if "startup" in only:
            part("start-up", startup)
        if "edit" in only:
            part("factory and lanes files", edit)
        for n in sizes:
            if "store" in only:
                part("store of %d items" % n, store, n)
            if "runs" in only:
                part("runs, store of %d items" % n, runs, n)
        if "reposize" in only:
            part("repository size", reposize)
        if "ynh" in only:
            part("a ynh lane, store of 100 items", ynhlane)
        if "nospool" in only:
            part("runs without a spool, store of %d items" % sizes[0], runs, sizes[0], spool=False)
        if "latency" in only:
            part("runs, %d ms per API request" % (args.latency * 1000), runs, sizes[0], latency=args.latency)
        if args.docker:
            part("docker executor", runs, sizes[0], executor="docker")


if __name__ == "__main__":
    main()
