"""Compile and exercise the public Go packages from outside Core's internal boundary."""
from pathlib import Path
import os
import shutil
import subprocess
import tempfile

CORE = Path(__file__).resolve().parents[1] / "core"
MODULE = "github.com/zhoushoujianwork/rollmori/core"


def main():
    with tempfile.TemporaryDirectory(prefix="rollmori-consumer-") as tmp:
        root = Path(tmp)
        env = dict(os.environ, GOWORK="off", GOPROXY="off", CGO_ENABLED="0")

        def go(*args):
            subprocess.run(["go", *args], cwd=root, env=env, check=True)

        go("mod", "init", "example.org/family")
        go("mod", "edit", f"-require={MODULE}@v0.0.0", f"-replace={MODULE}={CORE}")
        shutil.copyfile(CORE / "examples/source/main.go", root / "main.go")
        (root / "integration").mkdir()
        shutil.copyfile(CORE / "pkg/source/source_test.go", root / "integration/source_test.go")
        go("test", "-mod=mod", "-count=1", "./...")
        photos = root / "photos"
        photos.mkdir()
        (photos / "sample.jpg").write_bytes(b"synthetic-example")
        go("run", ".", str(photos))


if __name__ == "__main__":
    main()
