"""Tier A: deterministic CLI friction scan (no LLM).

Every scenario runs in fresh sandboxes. Rules:
  json_not_json            --json stdout is not entirely JSON (or is empty)
  json_multiple_documents  --json stdout holds more than one JSON document
  json_error_code_missing  nonzero exit without a string error.code in the last document
  json_error_unclassified  error.code is "unclassified" (a defect by Packy's own contract)
  json_changes_outcome     adding --json turns success into failure or back
  remediation_missing      a blocker names no runnable packy command
  remediation_failed       running each named command (plus --yes for lifecycle verbs)
                           and then the original command does not clear the blocker
  not_idempotent           a success verb fails, or its identical rerun fails or does
                           not report that nothing changed
"""
import concurrent.futures
import json
import os
import re
import statistics
import traceback

import tasks as taskmod
from sandbox import LIFECYCLE_VERBS, HarnessError, Sandbox, bin_sha

VERBS = {"activate", "audit", "catalog", "check", "deactivate", "doctor", "export", "get", "help",
         "init", "install", "list", "search", "show", "status", "uninstall", "update", "verify", "version"}
READ_VERBS = {"version", "list", "show", "search", "doctor", "audit", "status", "verify", "get", "check"}
# How each version says an identical rerun changed nothing: main prints
# "... is already installed/active/inactive ...; no changes" or "is not installed ...; no
# changes"; v0.2.40 prints "Plan disposition: converged" / "Verified no-op"; catalog refresh
# prints "unchanged".
CONVERGED = re.compile(r"no changes|already|converged|no-op|unchanged|nothing to", re.I)
STOP = {"to", "or", "and", "then", "for", "first", "before", "after", "if", "when", "again", "it",
        "with", "the", "a", "an", "instead", "so", "that", "which", "on", "in"}
RATE_LIMIT = "rate limit"
JSON_LT, JSON_GT = "\\" + "u003c", "\\" + "u003e"


class Skip(Exception):
    """The scenario cannot be reached on this binary (an earlier reference step fails)."""


class Scenario:
    def __init__(self, id, argv, setup=None, cwd="project", kind=None, fresh_home=False, issues=()):
        self.id, self.argv, self.setup_fns, self.cwd = id, argv, setup or [], cwd
        self.fresh_home, self.issues = fresh_home, issues
        self.kind = kind or auto_kind(argv if not callable(argv) else ["install"])

    def prepare(self, binary, out):
        sb = Sandbox(binary, out, fresh_home=self.fresh_home)
        for fn in self.setup_fns:
            fn(sb)
        return sb

    def resolve(self, sb):
        return self.argv(sb) if callable(self.argv) else self.argv


def auto_kind(argv):
    if argv[0] in LIFECYCLE_VERBS or argv[0] == "init" or argv[:2] == ["catalog", "refresh"]:
        return "success"
    if argv[0] in READ_VERBS or argv[:2] == ["catalog", "list"]:
        return "read"
    return "once"


# ---------- setups ----------

def proj(pack, surface, *extra):
    return lambda sb: sb.ok("install", pack, "--surface", surface, "--yes", *extra)


def glob(pack, surface):
    return lambda sb: sb.ok("activate", pack, "--surface", surface, "--yes")


def tamper_snapshot(sb):
    """Change one retained Catalog Snapshot file, as a stray edit or disk fault would."""
    root = os.path.join(sb.home, ".local", "share", "packy", "catalog")
    files = sorted(os.path.join(d, f) for d, _, fs in os.walk(root) for f in fs if f == "SKILL.md")
    with open(files[0], "a") as f:
        f.write("\nstray edit\n")


def nonempty_plugin(sb):
    os.makedirs(sb.path("plugin"))
    with open(sb.path("plugin/notes.txt"), "w") as f:
        f.write("draft\n")


DRIFT = [taskmod._setup_drifted]
GDRIFT = [taskmod._setup_global_drift]
UTDD = [lambda sb: taskmod.user_skill(sb, sb.project, "tdd")]
GTDD = [lambda sb: taskmod.user_skill(sb, sb.home, "tdd")]
WARP_G = [glob("warp", "agents")]
WARP_P = [proj("warp", "agents")]
PSTACK_BOTH = [proj("pstack", "agents"), proj("pstack", "claude")]
EMIL_ALL = [proj("emil", "agents"), proj("emil", "claude"), glob("emil", "agents")]
S = Scenario

SCENARIOS = [
    # read-only commands
    S("version", ["version"], issues=(981,)),
    S("list", ["list"], issues=(979,)),
    S("show", ["show", "pstack"], issues=(979, 1018)),
    S("show-surface", ["show", "pstack", "--surface", "claude"], issues=(960,)),
    S("search", ["search", "slop", "--surface", "claude"], issues=(960, 961)),
    S("doctor", ["doctor"]),
    S("audit", ["audit"]),
    S("status", ["status"], WARP_G + WARP_P, issues=(1022, 1042, 1048, 1052, 1053, 1054, 1056, 1057, 1068)),
    S("status-project", ["status", "--project"], WARP_P, issues=(1052, 1053)),
    S("status-pack", ["status", "warp", "--surface", "agents"], WARP_G, issues=(978,)),
    S("status-pack-project", ["status", "warp", "--project", "--surface", "agents"], WARP_P, issues=(1055,)),
    S("catalog-list", ["catalog", "list"], issues=(979, 985)),
    S("verify-no-contract", ["verify"], issues=(981,)),
    S("get-skill", ["get", "skill", "cursor-team-kit:deslop", "--surface", "claude"], issues=(967, 1001)),
    S("check-dry-run", ["check", "warp", "--surface", "agents", "--dry-run"], WARP_G, issues=(977, 1012, 1014)),
    S("export", ["export", "pstack", "--surface", "agents", "--output", "./plugin"], issues=(980, 1024)),
    S("catalog-refresh", ["catalog", "refresh"], issues=(994, 1008)),
    # success verbs (an identical rerun must converge)
    S("init-fresh", ["init"], fresh_home=True),
    S("install", ["install", "pstack", "--surface", "claude", "--yes"], issues=(966, 978, 1031)),
    S("install-one-resource", ["install", "cursor-team-kit", "--surface", "claude", "--resource", "skill:deslop",
                               "--yes"], issues=(973,)),
    S("activate", ["activate", "warp", "--surface", "agents", "--yes"], issues=(966, 978)),
    S("deactivate", ["deactivate", "warp", "--surface", "agents", "--yes"], WARP_G, issues=(974, 1044)),
    S("uninstall", ["uninstall", "warp", "--yes"], WARP_P),
    S("uninstall-both-surfaces", ["uninstall", "pstack", "--yes"], PSTACK_BOTH, issues=(972,)),
    S("uninstall-one-surface", ["uninstall", "pstack", "--surface", "claude", "--yes"], PSTACK_BOTH, issues=(972,)),
    S("uninstall-with-personal", ["uninstall", "emil", "--yes"], EMIL_ALL, issues=(993,)),
    S("update-reselect", ["update", "matty", "--project", "--surface", "agents", "--resource", "skill:grilling",
                          "--yes"], [proj("matty", "agents")], issues=(973,)),
    S("update-global", ["update", "warp", "--surface", "agents", "--yes"], WARP_G),
    S("uninstall-not-installed", ["uninstall", "warp", "--yes"], issues=(981,)),
    S("deactivate-not-active", ["deactivate", "warp", "--surface", "agents", "--yes"], issues=(974,)),
    # failures (JSON contract only)
    S("unknown-command", ["frobnicate"], kind="fail", issues=(976,)),
    S("unknown-pack-show", ["show", "nope"], kind="fail", issues=(976,)),
    S("unknown-pack-install", ["install", "nope", "--surface", "claude", "--yes"], kind="fail", issues=(976, 984)),
    S("unknown-pack-activate", ["activate", "nope", "--surface", "agents", "--yes"], kind="fail", issues=(984,)),
    S("unknown-surface", ["install", "pstack", "--surface", "codex", "--yes"], kind="fail", issues=(976,)),
    S("missing-surface-install", ["install", "pstack", "--yes"], kind="fail", issues=(976,)),
    S("missing-surface-activate", ["activate", "pstack", "--yes"], kind="fail", issues=(976,)),
    S("missing-surface-search", ["search", "slop"], kind="fail", issues=(976,)),
    S("outside-git", ["install", "pstack", "--surface", "claude", "--yes"], cwd="outside", kind="fail",
      issues=(976,)),
    S("outside-git-status", ["status", "--project"], cwd="outside", kind="fail", issues=(1016,)),
    S("dry-run-with-yes", ["install", "pstack", "--surface", "claude", "--dry-run", "--yes"], kind="fail",
      issues=(966,)),
    S("unknown-resource", ["install", "cursor-team-kit", "--surface", "claude", "--resource", "skill:nope", "--yes"],
      kind="fail", issues=(976, 1011)),
    S("export-nonempty", ["export", "pstack", "--surface", "agents", "--output", "./plugin"], [nonempty_plugin],
      kind="fail", issues=(980,)),
    S("bad-identity", ["get", "skill", "Deslop", "--surface", "claude"], kind="fail", issues=(976,)),
    S("check-result-no-tty", ["check", "warp", "--surface", "agents", "--result", "positive"], WARP_G, kind="fail",
      issues=(977, 1017)),
    S("status-require-unmet", ["status", "warp", "--surface", "agents", "--require", "usable"], WARP_G, kind="fail",
      issues=(1007,)),
    S("catalog-add-malformed", ["catalog", "add", "not-a-repo"], kind="fail", issues=(985, 1008)),
    S("catalog-remove-official", ["catalog", "remove", "yersonargotev/packy-catalog"], kind="fail", issues=(985,)),
    S("catalog-refresh-malformed", ["catalog", "refresh", "not-a-repo"], kind="fail", issues=(1008,)),
    # blockers (a named remediation must clear them)
    S("uninitialized-list", ["list"], fresh_home=True, kind="blocker"),
    S("uninitialized-install", ["install", "pstack", "--surface", "claude", "--yes"], fresh_home=True,
      kind="blocker"),
    S("drift-verify", ["verify"], DRIFT, kind="blocker", issues=(975, 987)),
    S("drift-install", ["install", "warp", "--surface", "agents", "--yes"], DRIFT, kind="blocker", issues=(975,)),
    S("drift-uninstall", ["uninstall", "warp", "--yes"], DRIFT, kind="blocker", issues=(975,)),
    S("drift-global-activate", ["activate", "warp", "--surface", "agents", "--yes"], GDRIFT, kind="blocker",
      issues=(1020,)),
    S("drift-global-deactivate", ["deactivate", "warp", "--surface", "agents", "--yes"], GDRIFT, kind="blocker",
      issues=(974, 1020, 1044)),
    S("collision-project", ["install", "matty", "--surface", "claude", "--yes"], UTDD, kind="blocker",
      issues=(990,)),
    S("collision-global", ["activate", "matty", "--surface", "claude", "--yes"], GTDD, kind="blocker",
      issues=(990, 1020)),
    S("tampered-snapshot", ["list"], [tamper_snapshot], kind="blocker", issues=(944, 994, 1042)),
    S("collision-between-packs", ["install", "matty", "--surface", "agents", "--yes"], [proj("pstack", "agents")],
      kind="blocker", issues=(1038,)),
]


def task_scenarios():
    """Every Tier B task's reference path in its setup state, one scenario per step.

    fresh_home tasks start from the initialized template here; their init step is the
    init-fresh scenario.
    """
    out = []
    for t in taskmod.TASKS:
        n_steps = len([s for s in t.reference_steps(None) if s != ["init"]]) if not callable(t.reference) else 1
        for n in range(n_steps):
            def step(sb, t=t, n=n):
                return [s for s in t.reference_steps(sb) if s != ["init"]][n]

            def before(sb, t=t, n=n):
                for argv in [s for s in t.reference_steps(sb) if s != ["init"]][:n]:
                    r = sb.packy(*argv)
                    if r.exit != 0:
                        raise Skip("earlier reference step failed: packy %s: %s" % (" ".join(argv), r.err[-200:]))
            first = t.reference_steps(None)[0] if not callable(t.reference) else ["install"]
            out.append(Scenario("task:%s:%d" % (t.id, n + 1), step, [t.setup, before],
                                kind=auto_kind(first if first != ["init"] else t.reference_steps(None)[1]),
                                issues=t.issues))
    return out


# ---------- rules ----------

def json_docs(text):
    dec, i, docs = json.JSONDecoder(), 0, []
    while True:
        while i < len(text) and text[i].isspace():
            i += 1
        if i >= len(text):
            return docs, bool(docs)
        try:
            obj, i = dec.raw_decode(text, i)
        except ValueError:
            return docs, False
        docs.append(obj)


def remediation_commands(text):
    """packy commands named in output, in order, without placeholders."""
    text = text.replace(JSON_LT, "<").replace(JSON_GT, ">")
    found = []
    for m in re.finditer(r"(?:^|[\s`'\"(:])packy\s+", text):
        rest = re.match(r"[^\n`\"]*", text[m.end():]).group(0)
        argv = []
        for tok in rest.split():
            end = tok[-1] in ",.;)"
            tok = tok.rstrip(",.;)")
            if tok in STOP or not re.match(r"^[-\w.:=/~<>@]+$", tok):
                break
            argv.append(tok)
            if end:
                break
        if argv and argv[0] in VERBS and argv not in found:
            found.append(argv)
    return found


def with_consent(argv):
    if argv[0] in LIFECYCLE_VERBS and "--yes" not in argv and "-y" not in argv and "--dry-run" not in argv:
        return argv + ["--yes"]
    return argv


def cwd_of(sb, sc):
    return {"project": sb.project, "outside": sb.outside, "home": sb.home}[sc.cwd]


def run_scenario(sc, binary, out):
    res = {"id": sc.id, "kind": sc.kind, "issues": list(sc.issues), "rules": {}, "error": None, "skipped": None}
    viol = res["rules"]
    sandboxes = []

    def fresh():
        sb = sc.prepare(binary, out)
        sandboxes.append(sb)
        return sb

    try:
        a = fresh()
        argv = res["argv"] = sc.resolve(a)
        t = a.packy(*argv, cwd=cwd_of(a, sc))
        b = a if sc.kind in ("read", "fail") else fresh()
        j = b.packy(*(argv + ["--json"]), cwd=cwd_of(b, sc))
        res.update(text_exit=t.exit, json_exit=j.exit,
                   text_bytes=len(t.stdout) + len(t.stderr), json_bytes=len(j.stdout) + len(j.stderr))
        seen = t.out + t.err + j.out + j.err
        docs, ok = json_docs(j.out)
        if not ok:
            viol["json_not_json"] = "stdout %d bytes, %d leading documents" % (len(j.stdout), len(docs))
        elif len(docs) > 1:
            viol["json_multiple_documents"] = "%d documents: %s" % (
                len(docs), ", ".join(str(d.get("report")) for d in docs if isinstance(d, dict)))
        if j.exit != 0:
            last = docs[-1] if docs and isinstance(docs[-1], dict) else {}
            err = last.get("error")
            code = err.get("code") if isinstance(err, dict) else None
            if not isinstance(code, str):
                viol["json_error_code_missing"] = "exit %d; last report %s" % (j.exit, last.get("report"))
            elif code == "unclassified":
                viol["json_error_unclassified"] = err.get("message", "")[:300]
            res["error_code"] = code
        if (t.exit == 0) != (j.exit == 0) and sc.kind != "fail":
            viol["json_changes_outcome"] = "text exit %d, json exit %d" % (t.exit, j.exit)
        if sc.kind == "success":
            if t.exit != 0:
                viol["not_idempotent"] = "first run failed: " + (t.err or t.out)[-300:]
            else:
                r = a.packy(*argv, cwd=cwd_of(a, sc))
                seen += r.out + r.err
                res["rerun_bytes"] = len(r.stdout) + len(r.stderr)
                if r.exit != 0 or not CONVERGED.search(r.out + r.err):
                    viol["not_idempotent"] = "rerun exit %d: %s" % (r.exit, (r.out + r.err)[-300:])
        if sc.kind == "blocker":
            res["blocked"] = t.exit != 0
            cmds = remediation_commands(t.out + "\n" + t.err + "\n" + j.out + "\n" + j.err)
            runnable = [c for c in cmds if not any("<" in x for x in c)]
            res["remediations"] = [" ".join(c) for c in cmds]
            if t.exit == 0:
                pass  # this binary does not block here
            elif not runnable:
                viol["remediation_missing"] = (t.err or t.out)[-300:]
            else:
                cleared, tried = False, []
                for c in runnable[:3]:
                    rr = a.packy(*with_consent(c), cwd=cwd_of(a, sc))
                    again = a.packy(*argv, cwd=cwd_of(a, sc))
                    seen += rr.out + rr.err + again.out + again.err
                    tried.append({"argv": with_consent(c), "exit": rr.exit, "rerun_exit": again.exit})
                    if again.exit == 0:
                        cleared = True
                        break
                res["remediation_runs"] = tried
                if not cleared:
                    viol["remediation_failed"] = json.dumps(tried)[:400]
        if sc.kind == "read":
            res["ms"] = statistics.median(a.packy(*argv, cwd=cwd_of(a, sc)).ms for _ in range(5))
        if RATE_LIMIT in seen:
            res["error"] = "network rate limited; scenario not judged"
            res["rules"] = {}
    except Skip as e:
        res["skipped"] = str(e)
        res["rules"] = {}
    except HarnessError as e:
        res["error"] = str(e)[-600:]
        res["rules"] = {}
    except Exception:
        res["error"] = traceback.format_exc()[-1500:]
        res["rules"] = {}
    finally:
        for sb in sandboxes:
            sb.cleanup()
    return res


def run(args):
    binary = os.path.realpath(args.bin)
    scenarios = SCENARIOS + task_scenarios()
    if args.only:
        keep = set(args.only.split(","))
        scenarios = [s for s in scenarios if s.id in keep]
    results = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.jobs) as pool:
        for r in pool.map(lambda s: run_scenario(s, binary, args.out), scenarios):
            results.append(r)
            mark = "ERROR " + r["error"][-160:] if r["error"] else "SKIPPED " + r["skipped"][:160] if r["skipped"] \
                else "ok" if not r["rules"] else "VIOLATION " + ",".join(r["rules"])
            print("%-32s %-8s %s" % (r["id"], r["kind"], mark), flush=True)
    by_rule = {}
    for r in results:
        for rule in r["rules"]:
            by_rule[rule] = by_rule.get(rule, 0) + 1
    report = {
        "binary": binary, "binary_sha": bin_sha(binary),
        "violations": sum(by_rule.values()), "by_rule": dict(sorted(by_rule.items(), key=lambda kv: -kv[1])),
        "work_done": sum(1 for r in results if not r["error"] and not r["skipped"]),
        "errors": sum(1 for r in results if r["error"]),
        "skipped": sum(1 for r in results if r["skipped"]),
        "total_bytes": sum(r.get("text_bytes", 0) + r.get("json_bytes", 0) for r in results),
        "median_ms": statistics.median([r["ms"] for r in results if r.get("ms") is not None] or [0]),
        "scenarios": results,
    }
    d = os.path.join(args.out, "tier-a", report["binary_sha"])
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "friction.json"), "w") as f:
        json.dump(report, f, indent=1)
    print("tier-a %s: %d violations %s; %d scenarios run; %d harness errors; %d skipped -> %s" % (
        report["binary_sha"], report["violations"], json.dumps(report["by_rule"]), report["work_done"],
        report["errors"], report["skipped"], os.path.join(d, "friction.json")))
    return report
