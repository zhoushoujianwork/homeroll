#!/usr/bin/env python3
"""RollMori release policy. Also installed as standalone local Git hooks."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys

VERSION = re.compile(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}")


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def require(ok, message):
    if not ok:
        raise SystemExit("RollMori: " + message)


def manifest(ref):
    data = json.loads(git("show", ref + ":version.json"))
    version, build = data["version"], data["build"]
    require(isinstance(version, str) and VERSION.fullmatch(version), "版本必须为 X.Y.Z")
    require(type(build) is int and build > 0, "Build 必须为正整数")
    return version, build


def requested(version):
    require(os.environ.get("ROLLMORI_RELEASE_VERSION") == version,
            "仅在用户明确指定发布版本时为本次命令设置 ROLLMORI_RELEASE_VERSION=" + version)


def check_commit():
    if "version.json" not in git("diff", "--cached", "--name-only").splitlines():
        return
    version, build = manifest("")
    old_version, old_build = manifest("HEAD")
    if (version, build) != (old_version, old_build):
        requested(version)
        require(tuple(map(int, version.split("."))) >= tuple(map(int, old_version.split(".")))
                and build > old_build, "版本不得倒退，变更版本或 Build 时必须递增 Build")


def remote_ref(remote, ref):
    return git("ls-remote", "--exit-code", "--refs", remote, ref).split()[0]


def clean_branch(branch):
    require(git("branch", "--show-current") == branch and not git("status", "--porcelain"),
            "请使用干净的 " + branch + " 工作树")
    return git("rev-parse", "HEAD")


def check_tag(tag, remote):
    version, _ = manifest("HEAD")
    require(tag == "v" + version, "标签必须与 version.json 一致")
    ref = "refs/tags/" + tag
    require(git("cat-file", "-t", ref) == "tag", "必须使用附注标签")
    head = git("rev-parse", "HEAD")
    require(git("rev-parse", ref + "^{commit}") == head == remote_ref(remote, "refs/heads/main"),
            "标签、当前提交与远端 main 必须一致")
    return ref


def check_push(remote):
    for line in sys.stdin:
        local, oid, dest, old = line.split()
        if dest != "refs/heads/main" and not dest.startswith("refs/tags/v"):
            continue
        require(oid.strip("0"), "禁止删除 main 或版本标签")
        version, _ = manifest("HEAD")
        requested(version)
        head = clean_branch("main")
        subprocess.run([sys.executable, "-B", "scripts/sync_version.py", "--check"], check=True)
        if dest == "refs/heads/main":
            require(oid == head == remote_ref(remote, "refs/heads/dev"),
                    "main 必须快进至已验证并推送的 dev 提交")
            if old.strip("0"):
                git("merge-base", "--is-ancestor", old, head)
        else:
            require(not old.strip("0"), "禁止覆盖版本标签")
            ref = check_tag(dest[len("refs/tags/"):], remote)
            require(local == ref and oid == git("rev-parse", ref), "请推送同名附注标签")


def install():
    require(subprocess.run(["git", "config", "--get", "core.hooksPath"],
                           stdout=subprocess.DEVNULL).returncode == 1,
            "已有自定义 hooksPath，请先检查现有钩子")
    folder = Path(git("rev-parse", "--git-common-dir")) / "hooks"
    folder.mkdir(exist_ok=True)
    targets = [folder / name for name in ("pre-commit", "pre-push")]
    for target in targets:
        require(not target.is_symlink() and (not target.exists() or
                target.read_bytes() == Path(__file__).read_bytes()), "保留已有钩子 " + str(target))
    for target in targets:
        if not target.exists():
            with target.open("xb") as stream:
                stream.write(Path(__file__).read_bytes())
        target.chmod(0o755)
        print("Enabled", target)


if __name__ == "__main__":
    name = Path(sys.argv[0]).name
    if name == "pre-commit":
        check_commit()
    elif name == "pre-push":
        check_push(sys.argv[1])
    elif sys.argv[1:] == ["install"]:
        install()
    elif sys.argv[1:] == ["dev"]:
        require(clean_branch("dev") == remote_ref("origin", "refs/heads/dev"),
                "请先同步 origin/dev 并重新验证")
    elif sys.argv[1:] == ["ci"]:
        require(os.environ["GITHUB_REF"].startswith("refs/tags/"), "仅允许标签触发")
        tag_ref = check_tag(os.environ["GITHUB_REF"][len("refs/tags/"):], "origin")
        require(git("rev-parse", tag_ref) == remote_ref("origin", tag_ref),
                "远端附注标签已变化")
    else:
        sys.exit("usage: release_policy.py install|dev|ci")
