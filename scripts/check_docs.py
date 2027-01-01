"""Offline checks for public Markdown links, local paths and agent symlinks."""
import os
from pathlib import Path
import re
import sys
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[1]
ALIASES = {"CLAUDE.md": "AGENTS.md", ".claude/skills": "../.agents/skills"}
LOCAL_PATH = re.compile(r"/(?:Users/[^/\s]+/|Volumes/[^\s]*?/github/)")
FENCE = re.compile(r"^ {0,3}(`{3,}|~{3,})(.*)$")
INLINE_CODE = re.compile(r"(?<!`)(`+)(?!`).*?(?<!`)\1(?!`)")
# Inline links, images and reference definitions. Ignore optional titles.
LINK = re.compile(r"(?:\]\(\s*|^ {0,3}\[[^\]]+\]:\s*)(?:<([^>]+)>|((?:[^\s()]|\([^()]*\))+))")
EXTERNAL = re.compile(r"^(?:[a-zA-Z][\w+.-]*:|//)")


def check_document(root, doc, *, linked=None):
    name = doc.relative_to(root)
    if not doc.is_file() or doc.is_symlink():
        yield f"{name}:1: expected a regular Markdown file"
        return

    fence = ""
    for number, line in enumerate(doc.read_text(encoding="utf-8").splitlines(), 1):
        location = f"{name}:{number}"
        # Examples must be portable too. Do not echo a developer's path in CI.
        if LOCAL_PATH.search(line):
            yield f"{location}: replace machine-specific path with a portable example"
        marker = FENCE.match(line)
        if marker:
            if not fence:
                fence = marker[1]
            elif marker[1].startswith(fence) and not marker[2].strip():
                fence = ""
            continue
        if fence:
            continue

        for bare, ordinary in LINK.findall(INLINE_CODE.sub("", line)):
            target = bare or ordinary
            path = re.split(r"[?#]", target, 1)[0]
            if not path or EXTERNAL.match(path):
                continue
            try:
                resolved = (doc.parent / unquote(path)).resolve()
                resolved.relative_to(root)
                if not resolved.exists():
                    yield f"{location}: missing link target {path}"
                elif linked is not None:
                    linked.add(resolved)
            except (ValueError, RuntimeError, OSError):
                yield f"{location}: invalid link or target outside repository {path}"


def check(root):
    for name, expected in ALIASES.items():
        alias = root / name
        if not alias.is_symlink() or os.readlink(alias) != expected or not alias.exists():
            yield f"{name}:1: expected relative symlink to {expected}"
    for name in ("README.md", "CONTRIBUTING.md", "AGENTS.md"):
        yield from check_document(root, root / name)
    for name in ("README.zh-CN.md", "SECURITY.md", "CODE_OF_CONDUCT.md"):
        optional = root / name
        if optional.exists():
            yield from check_document(root, optional)
    index = root / "docs/README.md"
    linked = set()
    yield from check_document(root, index, linked=linked)
    for doc in sorted(index.parent.glob("*.md")):
        if doc == index:
            continue
        if doc not in linked:
            yield f"docs/README.md:1: add a link to {doc.name}"
        yield from check_document(root, doc)


if __name__ == "__main__":
    errors = list(check(ROOT))
    if errors:
        print("\n".join(errors), file=sys.stderr)
        sys.exit(1)
    print("Public documentation index, links, portable paths and agent symlinks passed")
