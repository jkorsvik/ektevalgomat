# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Promote a passed lane-L person record out of staging.

Default is a dry run. It re-runs the gate with the fetch ON, then shows the
destination. `--apply` writes the file.

    uv run tools/autopilot/lobby/promote_people.py tools/autopilot/lobby/staging/<id>
    uv run tools/autopilot/lobby/promote_people.py tools/autopilot/lobby/staging/<id> --apply

Destination is `internal/data/content/people/<id>.yaml`, inside the
embedded content root so the Go loader can read it. The Go loader and the `/personer` page are the next
loop item; until they exist, a promoted record is verified but not served. That
is honest: a record the site cannot show is not yet a claim on the site.

A destination that already exists is not overwritten silently. A changed record
is a review event: pass `--force` only after reading the diff.
"""

from __future__ import annotations

import argparse
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile

import yaml

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import gate_people as G  # noqa: E402 - reuse the one validator

ROOT = pathlib.Path(__file__).resolve().parents[3]
DEST = ROOT / "internal/data/content/people"
STAGING = pathlib.Path(__file__).resolve().parent / "staging"


def _subprocess_env() -> dict[str, str]:
    env = os.environ.copy()
    homebrew = "/opt/homebrew/bin"
    path = env.get("PATH", "")
    if os.path.isdir(homebrew) and homebrew not in path.split(os.pathsep):
        env["PATH"] = homebrew + (os.pathsep + path if path else "")
    return env


def run_tests() -> tuple[bool, str]:
    p = subprocess.run(["go", "test", "./..."], cwd=ROOT, capture_output=True, text=True,
                       env=_subprocess_env())
    lines = p.stdout.strip().splitlines() + p.stderr.strip().splitlines()
    if p.returncode == 0:
        return True, "\n".join(lines[-4:])
    interesting = [ln for ln in lines
                   if ln.startswith(("--- FAIL", "FAIL", "panic:", "# "))
                   or ".go:" in ln or "Error" in ln or "error:" in ln]
    if interesting:
        return False, "\n".join(interesting[:40])
    return False, "\n".join(lines[-10:])


def _display_path(p: pathlib.Path) -> str:
    try:
        return str(p.relative_to(ROOT))
    except ValueError:
        return str(p)


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("path", nargs="?", default="--all",
                    help="staging directory or person.yaml (default: --all)")
    ap.add_argument("--all", action="store_true", help="promote every staged record")
    ap.add_argument("--apply", action="store_true", help="write the file (default: dry run)")
    ap.add_argument("--force", action="store_true", help="overwrite an existing record")
    ap.add_argument("--no-fetch", action="store_true", help="skip the source fetch (offline)")
    ap.add_argument("--skip-tests", action="store_true", help="skip running go test ./... after applying")
    args = ap.parse_args(argv)

    if args.all or args.path == "--all":
        return promote_all(args)

    target = pathlib.Path(args.path)
    if not target.exists():
        print(f"no such path: {target}", file=sys.stderr)
        return 2
    files = G.collect(target)
    if len(files) != 1:
        print(f"expected exactly one person record, found {len(files)}", file=sys.stderr)
        return 2
    src = files[0]

    scope = yaml.safe_load(G.SCOPE.read_text())
    snap = G.effective_snapshot_date()
    errs = G.validate(src, scope, snap, not args.no_fetch)
    if errs:
        print(f"FAIL {src}")
        for e in errs:
            print(f"   - {e}")
        print("not promoted")
        return 1

    doc = yaml.safe_load(src.read_text())
    pid = doc["id"]
    out = DEST / f"{pid}.yaml"
    if out.exists() and not args.force:
        print(f"destination exists: {_display_path(out)} (use --force after reading the diff)")
        return 1

    print(f"PASS {src}")
    print(f"-> {_display_path(out)}")
    if not args.apply:
        print("dry run; pass --apply to write")
        return 0

    with tempfile.TemporaryDirectory() as tmpdir:
        backup: pathlib.Path | None = None
        dest_existed = DEST.exists()
        if out.exists():
            backup = pathlib.Path(tmpdir) / out.name
            shutil.copyfile(out, backup)
        DEST.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src, out)

        def rollback() -> None:
            if backup is not None:
                shutil.copyfile(backup, out)
            else:
                out.unlink(missing_ok=True)
                if not dest_existed and DEST.exists() and not any(DEST.iterdir()):
                    DEST.rmdir()

        if not args.skip_tests:
            try:
                ok, msg = run_tests()
            except Exception:
                rollback()
                raise
            if not ok:
                rollback()
                print(f"FAIL go test ./...:\n{msg}", file=sys.stderr)
                return 1

    print(f"wrote {_display_path(out)}")
    return 0


def promote_all(args) -> int:
    """Promote every staged record in one process. Existing files need --force."""
    scope = yaml.safe_load(G.SCOPE.read_text())
    snap = G.effective_snapshot_date()
    ok = skipped = failed = 0
    skip_tests = getattr(args, "skip_tests", False)

    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        dest_existed = DEST.exists()
        created: list[pathlib.Path] = []
        created_set: set[pathlib.Path] = set()
        backups: dict[pathlib.Path, pathlib.Path] = {}

        def rollback() -> None:
            for p in created:
                p.unlink(missing_ok=True)
            for out, backup in backups.items():
                shutil.copyfile(backup, out)
            if not dest_existed and DEST.exists() and not any(DEST.iterdir()):
                DEST.rmdir()

        try:
            if args.apply:
                DEST.mkdir(parents=True, exist_ok=True)

            for src in sorted(G.collect(STAGING)):
                errs = G.validate(src, scope, snap, not args.no_fetch)
                if errs:
                    failed += 1
                    print(f"FAIL {src}: {errs[0]}")
                    continue
                doc = yaml.safe_load(src.read_text())
                out = DEST / f"{doc['id']}.yaml"
                if out.exists() and not args.force:
                    skipped += 1
                    continue
                if args.apply:
                    if out.exists():
                        if out not in backups and out not in created_set:
                            backup = tmp / f"{len(backups)}-{out.name}"
                            shutil.copyfile(out, backup)
                            backups[out] = backup
                    elif out not in created_set:
                        created.append(out)
                        created_set.add(out)
                    shutil.copyfile(src, out)
                ok += 1

            if args.apply and ok > 0 and not skip_tests:
                tests_ok, msg = run_tests()
                if not tests_ok:
                    rollback()
                    print(f"FAIL go test ./...:\n{msg}", file=sys.stderr)
                    return 1
        except Exception:
            if args.apply:
                rollback()
            raise

    print(f"promoted {ok}, unchanged {skipped}, failed {failed}"
          f"{'' if args.apply else ' (dry run)'}")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
