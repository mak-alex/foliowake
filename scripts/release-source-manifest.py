import hashlib
import json
import os
from pathlib import Path
import stat
import sys


ROOT_FILES = (
    ".gitattributes", ".gitignore", "AGENTS.md", "CHANGELOG.md", "Makefile", "README.md", "RELEASE.md", "apps/android/icon.png",
    "config.example.json", "go.mod", "go.sum", "tests/testdata/scanned-two-pages.pdf",
)
ROOT_DIRS = (
    ".github", "apps", "assets", "book", "cache", "catalog", "cmd", "config", "demo",
    "docs", "format", "httpapi", "instance", "internal", "jobs", "landiscovery", "metadata", "narration", "reader",
    "registry", "scripts", "service", "source", "tests", "tui", "web",
)
EXCLUDED_DIRS = {
    ".git", ".mygo", ".npm-cache", ".test-bin", ".test-data", "__pycache__",
    "bin", "dist", "node_modules", "var",
}
EXCLUDED_FILES = {"docs/RELEASE_GATE.md", "docs/verification.json", "docs/performance/benchmark.json"}
SUFFIXES = {
    ".c", ".css", ".gif", ".go", ".h", ".html", ".icns", ".ico", ".js", ".json",
    ".kt", ".md", ".mjs", ".png", ".py", ".sh", ".svg", ".swift", ".txt", ".webp",
    ".woff2", ".yaml", ".yml",
}


def selected_paths(root):
    if (root / "LICENSE").is_file():
        yield root / "LICENSE"
    for name in ROOT_FILES:
        yield root / name
    for folder in ROOT_DIRS:
        for current, children, files in os.walk(root / folder):
            children[:] = [name for name in children if name not in EXCLUDED_DIRS]
            for name in children.copy():
                path = Path(current) / name
                if path.is_symlink():
                    children.remove(name)
                    yield path
            for name in files:
                path = Path(current) / name
                if path.relative_to(root).as_posix() in EXCLUDED_FILES:
                    continue
                if path.suffix in SUFFIXES or name in {"go.mod", "go.sum", ".gitignore"} or name.startswith("LICENSE"):
                    yield path


def describe(root, path):
    mode = path.lstat().st_mode
    item = {"path": path.relative_to(root).as_posix(), "mode": format(stat.S_IMODE(mode), "04o")}
    if stat.S_ISLNK(mode):
        target = os.readlink(path)
        item.update(type="symlink", target=target, sha256=hashlib.sha256(os.fsencode(target)).hexdigest())
    elif stat.S_ISREG(mode):
        digest = hashlib.sha256()
        with path.open("rb") as source:
            for chunk in iter(lambda: source.read(256 << 10), b""):
                digest.update(chunk)
        item.update(type="file", sha256=digest.hexdigest())
    else:
        raise ValueError(f"Недопустимый элемент манифеста: {path}")
    return item


root = Path(sys.argv[1]).resolve()
files = [describe(root, path) for path in sorted(set(selected_paths(root)))]
json.dump({"format": 1, "hash": "sha256", "files": files}, sys.stdout, ensure_ascii=False, indent=2)
sys.stdout.write("\n")
