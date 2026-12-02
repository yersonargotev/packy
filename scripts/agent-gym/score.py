"""Scorecard: Tier B outcomes and Tier A friction per binary, with deltas vs a baseline.

Noise rule (also in README.md):
  rates  a delta is flagged when |delta| > 2 * sqrt(pb(1-pb)/nb + pc(1-pc)/nc), the
         trial-level standard error of the difference; with SE 0, any change is flagged.
  means  a delta is flagged when the current mean lies outside the baseline's min-max of
         per-trial-set means (trial set k = trial k of every task).
  tier A violations and bytes are deterministic: any change is flagged; ms is flagged
         beyond +-20%.
"""
import glob
import json
import math
import os
import statistics

MEANS = [("failed_packy_calls", "failed calls"), ("help_calls", "help calls"),
         ("packy_output_bytes", "packy bytes"), ("turns", "turns"), ("wall_ms", "wall ms"),
         ("cost_usd", "cost $")]


def mean(xs):
    xs = [x for x in xs if x is not None]
    return statistics.mean(xs) if xs else None


def summarize(trials):
    judged = [t for t in trials if not t.get("agent_error")]
    out = {"trials": len(judged), "agent_errors": len(trials) - len(judged),
           "success_rate": (sum(1 for t in judged if t["pass"]) / len(judged)) if judged else None}
    for key, _ in MEANS:
        out[key] = mean(t.get(key) for t in judged)
    return out


def load_binary(root):
    trials = [json.load(open(p)) for p in sorted(glob.glob(os.path.join(root, "*", "*", "metrics.json")))]
    tasks = {}
    for t in trials:
        tasks.setdefault(t["task"], []).append(t)
    per_task = {}
    for task, ts in sorted(tasks.items()):
        row = summarize(ts)
        for key, _ in MEANS + [("pass", "")]:
            vals = [t.get(key) for t in ts if not t.get("agent_error") and t.get(key) is not None]
            row[key + "_spread"] = [min(vals), max(vals)] if vals else None
        per_task[task] = row
    sets = {}
    for t in trials:
        sets.setdefault(t["trial"], []).append(t)
    set_means = {key: [summarize(ts)[key] for _, ts in sorted(sets.items())] for key, _ in MEANS}
    path = os.path.join(root, "binary.txt")
    return {"binary": open(path).read().strip() if os.path.exists(path) else None,
            "overall": summarize(trials), "trial_set_means": set_means, "tasks": per_task}


def build(out):
    card = {"binaries": {}}
    shas = {os.path.basename(p) for p in glob.glob(os.path.join(out, "tier-b", "*"))} | \
           {os.path.basename(p) for p in glob.glob(os.path.join(out, "tier-a", "*"))}
    for sha in sorted(shas):
        entry = load_binary(os.path.join(out, "tier-b", sha)) if os.path.isdir(os.path.join(out, "tier-b", sha)) \
            else {"binary": None, "overall": {}, "trial_set_means": {}, "tasks": {}}
        fa = os.path.join(out, "tier-a", sha, "friction.json")
        if os.path.exists(fa):
            f = json.load(open(fa))
            entry["binary"] = entry["binary"] or f["binary"]
            entry["tier_a"] = {"violations": f["violations"], "by_rule": f["by_rule"],
                               "total_bytes": f["total_bytes"], "median_ms": f["median_ms"],
                               "work_done": f["work_done"], "errors": f["errors"]}
        card["binaries"][sha] = entry
    return card


def flag_rate(b, c, nb, nc):
    if None in (b, c) or not nb or not nc:
        return False
    se = math.sqrt(b * (1 - b) / nb + c * (1 - c) / nc)
    return abs(c - b) > 2 * se if se else c != b


def deltas(cur, base):
    out = {}
    co, bo = cur.get("overall", {}), base.get("overall", {})
    if co.get("success_rate") is not None and bo.get("success_rate") is not None:
        out["success_rate"] = {"base": bo["success_rate"], "cur": co["success_rate"],
                               "delta": co["success_rate"] - bo["success_rate"],
                               "flag": flag_rate(bo["success_rate"], co["success_rate"], bo["trials"], co["trials"])}
    for key, _ in MEANS:
        b, c, band = bo.get(key), co.get(key), [x for x in base.get("trial_set_means", {}).get(key, []) if x is not None]
        if b is None or c is None:
            continue
        out[key] = {"base": b, "cur": c, "delta": c - b, "pct": (c - b) / b * 100 if b else None,
                    "flag": bool(band) and not (min(band) <= c <= max(band))}
    ca, ba = cur.get("tier_a"), base.get("tier_a")
    if ca and ba:
        for key in ("violations", "total_bytes"):
            out["tier_a_" + key] = {"base": ba[key], "cur": ca[key], "delta": ca[key] - ba[key],
                                    "pct": (ca[key] - ba[key]) / ba[key] * 100 if ba[key] else None,
                                    "flag": ca[key] != ba[key]}
        b, c = ba["median_ms"], ca["median_ms"]
        out["tier_a_median_ms"] = {"base": b, "cur": c, "delta": c - b, "pct": (c - b) / b * 100 if b else None,
                                   "flag": bool(b) and abs(c - b) / b > 0.2}
    return out


def fmt(v, key=""):
    if v is None:
        return "-"
    if key == "success_rate":
        return "%.0f%%" % (v * 100)
    if isinstance(v, float):
        return "%.3f" % v if abs(v) < 10 else "%.0f" % v
    return str(v)


def render(card, delta_block):
    lines = ["# Agent gym scorecard", "",
             "| binary | first-try success | trials | agent errors | " + " | ".join(l for _, l in MEANS)
             + " | tier A violations | tier A bytes | tier A median ms |",
             "|---" * (7 + len(MEANS)) + "|"]
    for sha, e in card["binaries"].items():
        o, a = e.get("overall", {}), e.get("tier_a", {})
        lines.append("| %s %s | %s | %s | %s | %s | %s | %s | %s |" % (
            sha, os.path.basename(e.get("binary") or ""), fmt(o.get("success_rate"), "success_rate"),
            fmt(o.get("trials")), fmt(o.get("agent_errors")),
            " | ".join(fmt(o.get(k)) for k, _ in MEANS), fmt(a.get("violations")), fmt(a.get("total_bytes")),
            fmt(a.get("median_ms"))))
    for sha, e in card["binaries"].items():
        if e.get("tier_a"):
            lines += ["", "Tier A %s by rule: %s" % (sha, ", ".join("%s=%d" % kv for kv in e["tier_a"]["by_rule"].items())
                                                    or "none")]
        if not e.get("tasks"):
            continue
        lines += ["", "## %s %s per task" % (sha, os.path.basename(e.get("binary") or "")), "",
                  "| task | success | trials | " + " | ".join(l + " (min-max)" for _, l in MEANS) + " |",
                  "|---" * (3 + len(MEANS)) + "|"]
        for task, r in e["tasks"].items():
            cells = []
            for k, _ in MEANS:
                s = r.get(k + "_spread")
                cells.append("%s (%s-%s)" % (fmt(r.get(k)), fmt(s[0]), fmt(s[1])) if s else "-")
            lines.append("| %s | %s | %s | %s |" % (task, fmt(r["success_rate"], "success_rate"), r["trials"],
                                                     " | ".join(cells)))
    for title, d in delta_block:
        lines += ["", "## Delta: " + title, "", "| metric | baseline | current | delta | % | beyond noise |",
                  "|---|---|---|---|---|---|"]
        for key, v in d.items():
            lines.append("| %s | %s | %s | %s | %s | %s |" % (
                key, fmt(v["base"], key), fmt(v["cur"], key), fmt(v["delta"], key),
                "-" if v.get("pct") is None else "%+.1f%%" % v["pct"], "YES" if v["flag"] else "no"))
    return "\n".join(lines) + "\n"


def run(args):
    card = build(args.out)
    delta_block = []
    if args.baseline:
        base = json.load(open(args.baseline))
        bsha = args.baseline_bin or (list(base["binaries"])[0] if len(base["binaries"]) == 1 else None)
        if bsha is None:
            raise SystemExit("baseline has several binaries; pass --baseline-bin")
        for sha, e in card["binaries"].items():
            d = deltas(e, base["binaries"][bsha])
            e["delta_vs_" + bsha] = d
            delta_block.append(("%s vs baseline %s" % (sha, bsha), d))
    md = render(card, delta_block)
    with open(os.path.join(args.out, "scorecard.json"), "w") as f:
        json.dump(card, f, indent=1)
    with open(os.path.join(args.out, "scorecard.md"), "w") as f:
        f.write(md)
    print(md)
    return card
