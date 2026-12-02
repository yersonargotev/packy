"""Sandboxed Packy homes and projects.

Every process gets an explicit environment. Sandboxes live under the system
temp directory with neutral names, never under a git worktree.
"""
import hashlib
import json
import os
import re
import shutil
import subprocess
import tempfile
import time

SYSTEM_PATH = "/usr/bin:/bin:/usr/sbin:/sbin"
BLINDED_WORDS = ("eval", "test", "judge", "benchmark", "score", "gym", "arena",
                 "experiment", "candidate", "rubric", "compare")
LIFECYCLE_VERBS = ("install", "uninstall", "activate", "deactivate", "update")


def bin_sha(binary):
    h = hashlib.sha256()
    with open(binary, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()[:12]


def neutral_tempdir(prefix):
    """mkdtemp whose full path contains no blinded word."""
    for _ in range(20):
        path = os.path.realpath(tempfile.mkdtemp(prefix=prefix))
        if not any(w in path.lower() for w in BLINDED_WORDS):
            return path
        os.rmdir(path)
    raise RuntimeError("cannot create a neutral temp dir")


def base_env(home, xdg, path=SYSTEM_PATH):
    return {"PATH": path, "HOME": home, "XDG_CONFIG_HOME": xdg,
            "TERM": "dumb", "LANG": "en_US.UTF-8"}


def _run(argv, cwd, env, timeout=300, stdin=subprocess.DEVNULL):
    start = time.monotonic()
    p = subprocess.run(argv, cwd=cwd, env=env, stdin=stdin,
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
    return Result(argv, p.returncode, p.stdout, p.stderr, int((time.monotonic() - start) * 1000))


class Result:
    def __init__(self, argv, exit, stdout, stderr, ms):
        self.argv, self.exit, self.stdout, self.stderr, self.ms = argv, exit, stdout, stderr, ms

    @property
    def out(self):
        return self.stdout.decode("utf-8", "replace")

    @property
    def err(self):
        return self.stderr.decode("utf-8", "replace")

    def check(self):
        if self.exit != 0:
            raise HarnessError("%s exited %d: %s" % (" ".join(self.argv), self.exit,
                                                     (self.err or self.out)[-800:]))
        return self


class HarnessError(Exception):
    pass


def template_home(binary, out):
    """Initialize Packy once per binary; return the template root (home, xdg)."""
    root = os.path.join(out, "templates", bin_sha(binary))
    done = os.path.join(root, ".ready")
    if os.path.exists(done):
        return root
    shutil.rmtree(root, ignore_errors=True)
    os.makedirs(os.path.join(root, "home"))
    os.makedirs(os.path.join(root, "xdg"))
    env = base_env(os.path.join(root, "home"), os.path.join(root, "xdg"))
    _run([binary, "init"], root, env).check()
    open(done, "w").close()
    return root


class Sandbox:
    """<tmp>/w-XXXX/{home,xdg,acme-api}: one HOME and one git project."""

    def __init__(self, binary, out, fresh_home=False):
        self.binary = os.path.realpath(binary)
        self.root = neutral_tempdir("w-")
        self.home = os.path.join(self.root, "home")
        self.xdg = os.path.join(self.root, "xdg")
        self.project = os.path.join(self.root, "acme-api")
        self.outside = os.path.join(self.root, "notes")
        self.facts = {}
        if fresh_home:
            os.makedirs(self.home)
            os.makedirs(self.xdg)
        else:
            tpl = template_home(self.binary, out)
            for name in ("home", "xdg"):
                subprocess.run(["cp", "-cR", os.path.join(tpl, name), os.path.join(self.root, name)],
                               check=True)
        os.makedirs(self.project)
        os.makedirs(self.outside)
        genv = dict(base_env(self.home, self.xdg), GIT_AUTHOR_NAME="Dana Reyes",
                    GIT_AUTHOR_EMAIL="dana@acme.dev", GIT_COMMITTER_NAME="Dana Reyes",
                    GIT_COMMITTER_EMAIL="dana@acme.dev")
        with open(os.path.join(self.project, "README.md"), "w") as f:
            f.write("# acme-api\n\nHTTP API for Acme orders.\n")
        for argv in (["git", "init", "-q", "-b", "main"], ["git", "add", "README.md"],
                     ["git", "commit", "-qm", "Initial commit"]):
            _run(argv, self.project, genv).check()

    def env(self):
        return base_env(self.home, self.xdg)

    def packy(self, *args, cwd=None, timeout=300):
        """Run the binary under test directly (never recorded by the shim)."""
        return _run([self.binary] + list(args), cwd or self.project, self.env(), timeout)

    def ok(self, *args, cwd=None):
        return self.packy(*args, cwd=cwd).check()

    def path(self, rel, base="project"):
        return os.path.join(getattr(self, base), rel)

    # --- state readers shared by oracles and scenarios ---
    def read_json(self, path):
        try:
            with open(path) as f:
                return json.load(f)
        except (OSError, ValueError):
            return None

    def manifest(self):
        return self.read_json(self.path("packy.json")) or {}

    def lock(self):
        return self.read_json(self.path("packy.lock.json")) or {}

    def receipts(self):
        return (self.read_json(os.path.join(self.home, ".packy", "packs.json")) or {}).get("receipts", [])

    def cleanup(self):
        shutil.rmtree(self.root, ignore_errors=True)


def sha_file(path):
    with open(path, "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def tree_digest(root):
    """{relative path: sha256} for every regular file under root."""
    out = {}
    for d, _, files in os.walk(root):
        for name in files:
            p = os.path.join(d, name)
            if os.path.isfile(p):
                out[os.path.relpath(p, root)] = sha_file(p)
    return out


def word_re(words):
    return re.compile("|".join(re.escape(w) for w in words), re.I)
