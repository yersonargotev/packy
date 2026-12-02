"""Tier B: a blinded terminal agent attempts each task; the oracle judges state."""
import concurrent.futures
import json
import os
import shutil
import subprocess
import time
import traceback

import tasks as taskmod
from sandbox import SYSTEM_PATH, HarnessError, Sandbox, base_env, bin_sha, neutral_tempdir

TRIAL_TIMEOUT = 600
CLAUDE_TOOLS = "Bash,Read,Edit,Write,Glob,Grep"
CLAUDE_DENIED = "WebFetch,WebSearch,Task,Agent"


def install_shim(sb, shim):
    bindir = os.path.join(sb.home, ".local", "bin")
    libdir = os.path.join(sb.home, ".local", "lib", "pk")
    os.makedirs(bindir, exist_ok=True)
    os.makedirs(libdir, exist_ok=True)
    subprocess.run(["cp", "-c", shim, os.path.join(bindir, "packy")], check=True)
    subprocess.run(["cp", "-c", sb.binary, os.path.join(libdir, "packy-bin")], check=True)
    return bindir


def agent_env(sb, bindir, log):
    env = base_env(sb.home, sb.xdg, bindir + ":" + SYSTEM_PATH)
    env["PK_CALL_LOG"] = log
    # Keep Claude Code from installing updates into the sandbox HOME.
    env["DISABLE_AUTOUPDATER"] = "1"
    key = os.environ.get("ANTHROPIC_API_KEY")
    if key:
        env["ANTHROPIC_API_KEY"] = key
    return env


def read_jsonl(path):
    out = []
    if os.path.exists(path):
        with open(path) as f:
            for line in f:
                line = line.strip()
                if line:
                    try:
                        out.append(json.loads(line))
                    except ValueError:
                        pass
    return out


def call_metrics(calls):
    def is_help(argv):
        return bool(argv) and (argv[0] == "help" or "--help" in argv or "-h" in argv)
    return {
        "packy_calls": len(calls),
        "failed_packy_calls": sum(1 for c in calls if c.get("exit") != 0),
        "help_calls": sum(1 for c in calls if is_help(c.get("argv", []))),
        "bare_calls": sum(1 for c in calls if not c.get("argv")),
        "packy_output_bytes": sum(c.get("stdout_bytes", 0) + c.get("stderr_bytes", 0) for c in calls),
    }


def run_agent(sb, task, args, trial_dir, log):
    bindir = install_shim(sb, args.shim)
    argv = [args.claude, "-p", task.request, "--model", args.model,
            "--output-format", "stream-json", "--verbose", "--max-turns", "40",
            "--tools", CLAUDE_TOOLS, "--disallowedTools", CLAUDE_DENIED, "--allowedTools", CLAUDE_TOOLS,
            "--permission-prompts", "none"]
    start = time.monotonic()
    error = None
    with open(os.path.join(trial_dir, "transcript.jsonl"), "wb") as out, \
            open(os.path.join(trial_dir, "agent-stderr.txt"), "wb") as err:
        p = subprocess.Popen(argv, cwd=sb.project, env=agent_env(sb, bindir, log),
                             stdin=subprocess.DEVNULL, stdout=out, stderr=err, start_new_session=True)
        try:
            p.wait(timeout=TRIAL_TIMEOUT)
        except subprocess.TimeoutExpired:
            os.killpg(p.pid, 9)
            p.wait()
            error = "timeout"
    wall = int((time.monotonic() - start) * 1000)
    result = next((e for e in reversed(read_jsonl(os.path.join(trial_dir, "transcript.jsonl")))
                   if e.get("type") == "result"), None)
    if error is None:
        if result is None:
            error = "no result event (exit %s)" % p.returncode
        elif result.get("is_error") and result.get("subtype") != "error_max_turns":
            error = "agent error: %s %s" % (result.get("subtype"), str(result.get("result", ""))[:200])
    if error is None and any(c.get("rate_limited") for c in read_jsonl(log)):
        error = "packy network rate limited"
    return {"wall_ms": wall, "turns": (result or {}).get("num_turns"),
            "cost_usd": (result or {}).get("total_cost_usd"), "agent_error": error,
            "stop": (result or {}).get("subtype")}


def run_reference(sb, task, trial_dir):
    steps = []
    start = time.monotonic()
    for argv in task.reference_steps(sb):
        r = sb.packy(*argv)
        steps.append({"argv": argv, "exit": r.exit, "stderr": r.err[-400:]})
    with open(os.path.join(trial_dir, "reference.json"), "w") as f:
        json.dump(steps, f, indent=1)
    return {"wall_ms": int((time.monotonic() - start) * 1000), "turns": None, "cost_usd": None,
            "agent_error": None, "steps_failed": sum(1 for s in steps if s["exit"] != 0)}


def run_trial(binary, task, trial, args, root):
    trial_dir = os.path.join(root, task.id, str(trial))
    for attempt in (1, 2):
        shutil.rmtree(trial_dir, ignore_errors=True)
        os.makedirs(trial_dir)
        sb = None
        logdir = neutral_tempdir("l-")
        log = os.path.join(logdir, "c.jsonl")
        metrics = {"task": task.id, "trial": trial, "attempt": attempt, "solver": args.solver}
        try:
            sb = Sandbox(binary, args.out, fresh_home=task.fresh_home)
            task.setup(sb)
            if args.solver == "agent":
                metrics.update(run_agent(sb, task, args, trial_dir, log))
            elif args.solver == "reference":
                metrics.update(run_reference(sb, task, trial_dir))
            else:
                metrics.update({"wall_ms": 0, "turns": None, "cost_usd": None, "agent_error": None})
            oracle = task.oracle(sb)
        except Exception as e:  # harness error: setup, sandbox, or oracle crash
            metrics["agent_error"] = "harness: %s" % e
            oracle = {"pass": False, "checks": {}, "error": traceback.format_exc()[-2000:]}
        finally:
            if os.path.exists(log):
                shutil.copy(log, os.path.join(trial_dir, "calls.jsonl"))
            shutil.rmtree(logdir, ignore_errors=True)
            if sb and not args.keep:
                sb.cleanup()
            elif sb:
                metrics["sandbox"] = sb.root
        metrics.update(call_metrics(read_jsonl(os.path.join(trial_dir, "calls.jsonl"))))
        metrics["pass"] = bool(oracle["pass"]) and not metrics["agent_error"]
        with open(os.path.join(trial_dir, "oracle.json"), "w") as f:
            json.dump(oracle, f, indent=1)
        with open(os.path.join(trial_dir, "metrics.json"), "w") as f:
            json.dump(metrics, f, indent=1)
        if not metrics["agent_error"] or args.solver != "agent":
            return metrics
    return metrics


def run(args):
    binary = os.path.realpath(args.bin)
    selected = taskmod.TASKS if not args.tasks else [taskmod.BY_ID[t] for t in args.tasks.split(",")]
    sub = "tier-b" if args.solver == "agent" else "tier-b-" + args.solver
    root = os.path.join(args.out, sub, bin_sha(binary))
    os.makedirs(root, exist_ok=True)
    with open(os.path.join(root, "binary.txt"), "w") as f:
        f.write(binary + "\n")
    trials = args.trials if args.solver == "agent" else 1
    jobs = [(t, k) for t in selected for k in range(trials)]
    results = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.jobs) as pool:
        futures = {pool.submit(run_trial, binary, t, k, args, root): (t, k) for t, k in jobs}
        for f in concurrent.futures.as_completed(futures):
            m = f.result()
            results.append(m)
            print("%-24s trial %d  %s  calls=%s failed=%s help=%s%s" % (
                m["task"], m["trial"], "PASS" if m["pass"] else "fail", m["packy_calls"],
                m["failed_packy_calls"], m["help_calls"],
                ("  ERROR " + m["agent_error"]) if m["agent_error"] else ""), flush=True)
    passed = sum(1 for m in results if m["pass"])
    errors = sum(1 for m in results if m["agent_error"])
    print("%s %s: %d/%d passed, %d harness/agent errors -> %s" % (
        sub, bin_sha(binary), passed, len(results), errors, root))
    return results
