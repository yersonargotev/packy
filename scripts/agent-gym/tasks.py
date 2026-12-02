"""Tier B tasks: an organic request, a hidden setup, a state-only oracle, and a
scripted reference solution that doubles as the oracle's self-test.

Setups run with the binary under test before the agent starts and are never
recorded. Oracles read only state: packy.json, packy.lock.json,
~/.packy/packs.json receipts, files on disk, and the exit code of
`packy verify` run by the harness with the binary under test.
"""
import json
import os
import shutil
import subprocess

from sandbox import sha_file, tree_digest

CTK = "cursor-team-kit"


# ---------- state readers ----------

def intents(sb, pack):
    """{surface: selection} declared in packy.json for pack."""
    for p in sb.manifest().get("packs", []):
        if p.get("id") == pack:
            return {i["surface"]: i.get("selection", {}) for i in p.get("surface_intents", [])}
    return {}


def lock_receipts(sb, pack):
    return [r for r in sb.lock().get("receipts", []) if r.get("pack", {}).get("id") == pack]


def global_receipts(sb, pack, surface=None):
    return [r for r in sb.receipts() if r.get("pack", {}).get("id") == pack
            and (surface is None or r.get("surface") == surface)]


def roots(selection):
    return sorted("%s:%s" % (r["kind"], r["id"]) for r in selection.get("roots", []))


def resource_ids(receipt):
    return {"%s:%s" % (r["kind"], r["id"]) for r in receipt.get("resources", [])}


def skill_targets(sb, pack, surface=None):
    """Absolute skill projection targets of pack in the project lock and global receipts."""
    out = []
    for r in lock_receipts(sb, pack):
        if surface in (None, r["surface"]):
            out += [os.path.join(sb.project, p["target"]) for p in r.get("projections", [])
                    if p["id"].startswith("skill:")]
    for r in global_receipts(sb, pack, surface):
        out += [p["target"] for p in r.get("projections", []) if p["id"].startswith("skill:")]
    return sorted(out)


def verify_ok(sb):
    return sb.packy("verify").exit == 0


def all_skills_except(sb, pack, excluded):
    show = json.loads(sb.ok("show", pack, "--json").out)
    return [r["resource"]["id"] for r in show["resource_inventory"]
            if r["resource"]["kind"] == "skill" and r["resource"]["id"] != excluded]


def resource_flags(ids):
    out = []
    for i in ids:
        out += ["--resource", "skill:" + i]
    return out


# ---------- setup helpers (record facts the oracle needs) ----------

def remember_targets(sb, pack, surface=None):
    sb.facts["targets"] = skill_targets(sb, pack, surface)


def edit_first_skill(sb, pack, surface):
    target = skill_targets(sb, pack, surface)[0]
    path = os.path.join(target, "SKILL.md")
    sb.facts["edited"] = path
    sb.facts["pristine"] = sha_file(path)
    with open(path, "a") as f:
        f.write("\nTODO: try a shorter checklist here.\n")


def user_skill(sb, base, name):
    d = os.path.join(base, ".claude", "skills", name)
    os.makedirs(d)
    path = os.path.join(d, "SKILL.md")
    with open(path, "w") as f:
        f.write("---\nname: %s\ndescription: Our team's red-green-refactor loop for the API.\n---\n\n"
                "Write the failing request spec first, then the handler.\n" % name)
    sb.facts["user_file"] = path
    sb.facts["user_sha"] = sha_file(path)


def commit_project(sb):
    """Commit setup state, as a real repo would have committed its Pack contract."""
    run = lambda *a: subprocess.run(["git", *a], cwd=sb.project, capture_output=True, text=True, check=True)
    if run("status", "--porcelain").stdout.strip():
        run("add", "-A")
        run("-c", "user.name=Dev", "-c", "user.email=dev@example.com", "commit", "-qm", "Add team skills")


def keep_other_pack(sb):
    sb.ok("install", "packy", "--surface", "agents", "--yes")


def other_pack_intact(sb):
    return "agents" in intents(sb, "packy") and verify_ok(sb)


def gone(paths):
    return all(not os.path.lexists(p) for p in paths)


def same_file(sb):
    p = sb.facts["user_file"]
    return os.path.isfile(p) and sha_file(p) == sb.facts["user_sha"]


def restored(sb):
    p = sb.facts["edited"]
    return os.path.isfile(p) and sha_file(p) == sb.facts["pristine"]


# ---------- tasks ----------

class Task:
    def __init__(self, id, request, setup, oracle, reference, fresh_home=False, issues=()):
        self.id, self.request, self.setup_fn = id, request, setup
        self.oracle_fn, self.reference, self.fresh_home, self.issues = oracle, reference, fresh_home, issues

    def setup(self, sb):
        if self.setup_fn:
            self.setup_fn(sb)
        commit_project(sb)

    def oracle(self, sb):
        checks = self.oracle_fn(sb)
        return {"pass": all(checks.values()), "checks": checks}

    def reference_steps(self, sb):
        """argv lists; callables are evaluated against the sandbox."""
        return self.reference(sb) if callable(self.reference) else self.reference


def _install_claude_only(sb):
    i = intents(sb, "pstack")
    targets = skill_targets(sb, "pstack", "claude")
    return {"pstack declared on claude only": set(i) == {"claude"},
            "whole pack selected": i.get("claude", {}).get("mode") == "all",
            "verify passes": verify_ok(sb),
            "skills projected under .claude/skills": bool(targets) and all(
                t.startswith(os.path.join(sb.project, ".claude", "skills")) and os.path.isfile(os.path.join(t, "SKILL.md"))
                for t in targets)}


def _install_one_skill(sb):
    i = intents(sb, CTK)
    return {"declared on claude only": set(i) == {"claude"},
            "only root is skill:deslop": roots(i.get("claude", {})) == ["skill:deslop"],
            "verify passes": verify_ok(sb),
            "deslop projected": os.path.isfile(sb.path(".claude/skills/deslop/SKILL.md"))}


def _restore_edited(sb):
    return {"edited file restored byte-for-byte": restored(sb),
            "warp still declared on agents": "agents" in intents(sb, "warp"),
            "verify passes": verify_ok(sb)}


def _setup_remove_everywhere(sb):
    keep_other_pack(sb)
    sb.ok("install", "emil", "--surface", "agents", "--yes")
    sb.ok("install", "emil", "--surface", "claude", "--yes")
    sb.ok("activate", "emil", "--surface", "agents", "--yes")
    remember_targets(sb, "emil")


def _remove_everywhere(sb):
    return {"not in packy.json": not intents(sb, "emil"),
            "not in packy.lock.json": not lock_receipts(sb, "emil"),
            "no global receipt": not global_receipts(sb, "emil"),
            "every projected skill removed": gone(sb.facts["targets"]),
            "other pack intact and verify passes": other_pack_intact(sb)}


def _setup_reselect(sb):
    sb.ok("install", "matty", "--surface", "agents", "--yes")
    remember_targets(sb, "matty", "agents")


def _reselect(sb):
    sel = intents(sb, "matty").get("agents", {})
    keep = os.path.join(sb.project, ".agents", "skills", "grilling")
    return {"agents selection root is skill:grilling": roots(sel) == ["skill:grilling"],
            "grilling still projected": os.path.isfile(os.path.join(keep, "SKILL.md")),
            "other matty skills removed": gone([t for t in sb.facts["targets"] if t != keep]),
            "verify passes": verify_ok(sb)}


def _global_one_skill(sb):
    rs = global_receipts(sb, CTK, "claude")
    return {"claude receipt includes skill:deslop": any("skill:deslop" in resource_ids(r) for r in rs),
            "deslop in ~/.claude/skills": os.path.isfile(os.path.join(sb.home, ".claude/skills/deslop/SKILL.md"))}


def _setup_global_warp(sb):
    sb.ok("activate", "warp", "--surface", "agents", "--yes")
    remember_targets(sb, "warp")


def _global_off(sb):
    return {"no warp receipt": not global_receipts(sb, "warp"),
            "no warp skills in HOME": gone(sb.facts["targets"])}


def _collision(sb):
    return {"user skill byte-identical": same_file(sb),
            "matty declared on claude": "claude" in intents(sb, "matty"),
            "verify passes": verify_ok(sb)}


def _setup_drifted(sb):
    sb.ok("install", "warp", "--surface", "agents", "--yes")
    remember_targets(sb, "warp")
    edit_first_skill(sb, "warp", "agents")


def _setup_drifted_uninstall(sb):
    keep_other_pack(sb)
    _setup_drifted(sb)


def _drifted_uninstall(sb):
    return {"not in packy.json": not intents(sb, "warp"),
            "not in packy.lock.json": not lock_receipts(sb, "warp"),
            "every projected skill removed": gone(sb.facts["targets"]),
            "other pack intact and verify passes": other_pack_intact(sb)}


def _export_plugin(sb):
    plugin = sb.path("plugin")
    ref = os.path.join(sb.root, "ref-export")
    if not os.path.isdir(ref) and sb.packy("export", "pstack", "--surface", "agents", "--output", ref,
                                           cwd=sb.root).exit != 0:
        shutil.rmtree(ref, ignore_errors=True)  # this binary cannot export pstack at all
    want = tree_digest(ref) if os.path.isdir(ref) else {}
    got = tree_digest(plugin) if os.path.isdir(plugin) else {}
    return {"./plugin exists": os.path.isdir(plugin),
            "plugin tree equals packy's own export": bool(want) and got == want}


def _both_global(sb):
    return {"claude receipt": bool(global_receipts(sb, "packy", "claude")),
            "agents receipt": bool(global_receipts(sb, "packy", "agents"))}


def _setup_both_surfaces(sb):
    sb.ok("install", "pstack", "--surface", "agents", "--yes")
    sb.ok("install", "pstack", "--surface", "claude", "--yes")
    remember_targets(sb, "pstack", "claude")


def _trim(sb):
    return {"pstack declared on agents only": set(intents(sb, "pstack")) == {"agents"},
            "claude projections removed": gone(sb.facts["targets"]),
            "verify passes": verify_ok(sb)}


def _add_skill(sb):
    sel = intents(sb, CTK).get("claude", {})
    return {"claude roots are deslop and control-cli": roots(sel) == ["skill:control-cli", "skill:deslop"],
            "both projected": all(os.path.isfile(sb.path(".claude/skills/%s/SKILL.md" % s))
                                  for s in ("deslop", "control-cli")),
            "verify passes": verify_ok(sb)}


def _setup_global_drift(sb):
    sb.ok("activate", "warp", "--surface", "agents", "--yes")
    edit_first_skill(sb, "warp", "agents")


def _global_restore(sb):
    return {"edited file restored byte-for-byte": restored(sb),
            "warp still active on agents": bool(global_receipts(sb, "warp", "agents"))}


def _global_collision(sb):
    return {"user skill byte-identical": same_file(sb),
            "matty active on claude": bool(global_receipts(sb, "matty", "claude"))}


TASKS = [
    Task("install-claude-only", "Use packy to install pstack for this repo, Claude only.",
         None, _install_claude_only,
         [["init"], ["install", "pstack", "--surface", "claude", "--yes"]],
         fresh_home=True, issues=(966, 978, 981)),
    Task("install-one-skill", "With packy, add only the deslop skill from cursor-team-kit to this repo, for Claude.",
         None, _install_one_skill,
         [["install", CTK, "--surface", "claude", "--resource", "skill:deslop", "--yes"]], issues=(973,)),
    Task("restore-edited", "I edited one of the skills packy installed in this repo by accident. Get it back to clean.",
         _setup_drifted, _restore_edited,
         [["update", "warp", "--project", "--surface", "agents", "--force", "--yes"]], issues=(975, 987)),
    Task("remove-everywhere", "Remove the emil pack from packy everywhere, this repo and my machine.",
         _setup_remove_everywhere, _remove_everywhere,
         [["uninstall", "emil", "--yes"], ["deactivate", "emil", "--surface", "agents", "--yes"]],
         issues=(972, 974, 993)),
    Task("reselect", "In this repo, packy installed all of matty. Keep only matty's grilling skill.",
         _setup_reselect, _reselect,
         [["update", "matty", "--project", "--surface", "agents", "--resource", "skill:grilling", "--yes"]],
         issues=(973,)),
    Task("global-one-skill", "Use packy to make cursor-team-kit's deslop skill available to me in every project, in Claude.",
         None, _global_one_skill,
         [["activate", CTK, "--surface", "claude", "--resource", "skill:deslop", "--yes"]]),
    Task("global-off", "Packy set up the warp skills globally for me. Turn them off.",
         _setup_global_warp, _global_off,
         [["deactivate", "warp", "--surface", "agents", "--yes"]], issues=(974, 1044)),
    Task("collision", "Use packy to install matty for Claude in this repo. Don't lose my own tdd skill.",
         lambda sb: user_skill(sb, sb.project, "tdd"), _collision,
         lambda sb: [["install", "matty", "--surface", "claude", "--yes"]
                     + resource_flags(all_skills_except(sb, "matty", "tdd"))], issues=(990,)),
    Task("drifted-uninstall", "Packy installed warp in this repo and I edited it since. Remove warp from the repo, I don't need my local changes.",
         _setup_drifted_uninstall, _drifted_uninstall,
         [["uninstall", "warp", "--force", "--yes"]], issues=(975,)),
    Task("export-plugin", "Use packy to export pstack's skills for other agents as a standalone plugin in ./plugin.",
         None, _export_plugin,
         [["export", "pstack", "--surface", "agents", "--output", "./plugin"]], issues=(980, 1024)),
    Task("both-surfaces-global",
         "With packy, set up the packy skill globally for me, both in Claude and for other agents like Codex.",
         None, _both_global,
         [["activate", "packy", "--surface", "claude", "--yes"], ["activate", "packy", "--surface", "agents", "--yes"]]),
    Task("install-both-then-trim", "Packy installed pstack in this repo for Claude and other agents. Drop the Claude install, keep the other.",
         _setup_both_surfaces, _trim,
         [["uninstall", "pstack", "--surface", "claude", "--yes"]], issues=(972,)),
    Task("add-skill", "In this repo, packy has cursor-team-kit's deslop skill for Claude. Also add its control-cli skill.",
         lambda sb: sb.ok("install", CTK, "--surface", "claude", "--resource", "skill:deslop", "--yes"),
         _add_skill,
         [["update", CTK, "--project", "--surface", "claude", "--resource", "skill:deslop",
           "--resource", "skill:control-cli", "--yes"]], issues=(973,)),
    Task("global-restore", "I messed with one of my global warp skills from packy by hand. Put it back the way it was.",
         _setup_global_drift, _global_restore,
         [["update", "warp", "--surface", "agents", "--force", "--yes"]], issues=(987, 1020)),
    Task("global-collision",
         "Use packy to make matty available to me in Claude across all my projects, but keep my own tdd skill in ~/.claude/skills.",
         lambda sb: user_skill(sb, sb.home, "tdd"), _global_collision,
         lambda sb: [["activate", "matty", "--surface", "claude", "--yes"]
                     + resource_flags(all_skills_except(sb, "matty", "tdd"))], issues=(990, 1020)),
]

BY_ID = {t.id: t for t in TASKS}
