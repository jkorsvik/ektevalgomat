# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml", "pymupdf", "rapidfuzz"]
# ///
"""Plan historical evidence, verify staged drafts, and propose reviewed intake."""

import argparse
import fcntl
import hashlib
import json
import os
import pathlib
import re
import shlex
import sqlite3
import subprocess
import sys
import tempfile
from collections import defaultdict
from contextlib import closing, contextmanager, nullcontext
from typing import NamedTuple

import yaml

import gate
from gen_history_queue import year
from verify_excerpts import CACHE, full_document_url

AUTOPILOT = pathlib.Path(__file__).resolve().parent
METHODS = ("history.md", "excerpt.md", "position-scale.md")
EVIDENCE_FIELDS = ("id", "date", "position", "status", "source_name", "source_url")
GATE_METADATA = {"item.yaml", "meta.yaml"}
ITEM_ID = re.compile(r"(?<![\w-])voteringsspor-[\w-]+-second-dates(?![\w-])")


class Proposal(NamedTuple):
    item_id: str
    title: str
    notes: str
    cells: int
    packet: pathlib.Path
    digest: str


def read_yaml(path):
    doc = yaml.safe_load(path.read_text(encoding="utf-8"))
    if not isinstance(doc, dict):
        raise ValueError(f"{path}: expected a YAML mapping")
    return doc


def write_text(path, text):
    if path.resolve().is_relative_to(gate.CONTENT.resolve()):
        raise ValueError(f"output must be outside the content tree: {path}")
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def json_text(value):
    return json.dumps(value, indent=2, ensure_ascii=False) + "\n"


def coded(row):
    pos = row.get("position")
    return type(pos) is int and -2 <= pos <= 2


def read_gaps(content, queue_history=None):
    statement_rows = (read_yaml(path) for path in sorted((content / "statements").glob("*.yaml")))
    statements = {row["id"]: row for row in statement_rows}
    queued = {}
    if queue_history is not None and queue_history.exists():
        queued = {item["id"]: item for item in read_yaml(queue_history).get("items", [])}

    observations = defaultdict(lambda: defaultdict(list))
    for path in sorted((content / "evidence").glob("*.yaml")):
        row = read_yaml(path)
        party = row.get("party_id")
        observed_year = year(row.get("date"))
        if not party or not coded(row) or observed_year is None:
            continue
        for sid in dict.fromkeys([row["statement_id"], *(row.get("secondary_statement_ids") or [])]):
            if sid in statements:
                observations[sid][party].append(row)

    gaps = []
    for sid, parties in observations.items():
        cells = []
        for party, rows in sorted(parties.items()):
            years = {year(row["date"]) for row in rows}
            if len(years) == 1:
                cells.append({
                    "party_id": party,
                    "year": next(iter(years)),
                    "existing_evidence": [evidence_ref(row) for row in rows],
                })
        if not cells:
            continue
        item_id = f"voteringsspor-{sid}-second-dates"
        queue_item = queued.get(item_id, {})
        gaps.append({
            "item_id": item_id,
            "statement_id": sid,
            "short_name": statements[sid].get("short_name", sid),
            "statement": statements[sid]["text"].strip(),
            "cells_need_second_year": len(cells),
            "cells": cells,
            "queue": {key: queue_item[key] for key in ("status", "route", "note", "blocked_on")
                      if key in queue_item},
        })
    return sorted(gaps, key=lambda gap: (-gap["cells_need_second_year"], gap["statement_id"]))


def evidence_ref(row):
    return {key: str(row[key]) if key == "date" else row[key]
            for key in EVIDENCE_FIELDS if key in row}


def plan(content, queue_history, output):
    gaps = read_gaps(content, queue_history)
    methods = "\n".join(
        f"\n---\n\nSource: `tools/autopilot/method/{name}`\n\n"
        + (AUTOPILOT / "method" / name).read_text(encoding="utf-8")
        for name in METHODS
    )
    summary = ["# Konsistens gaps", "",
               f"{len(gaps)} statements with at least one party coded in exactly one year.", ""]
    for rank, gap in enumerate(gaps, start=1):
        item_id = gap["item_id"]
        prompt_path = pathlib.Path("prompts") / f"{item_id}.md"
        gap["rank"] = rank
        gap["prompt"] = prompt_path.as_posix()
        gap["staging"] = f"tools/autopilot/staging/{item_id}/"
        parties = ", ".join(f"{cell['party_id']} ({cell['year']})" for cell in gap["cells"])
        summary.append(f"{rank}. [{gap['statement_id']} {gap['short_name']}]({prompt_path})"
                       f" · {gap['cells_need_second_year']} cells · {parties}")
        prompt = f"""# Historical evidence research for {gap['statement_id']}

`{gap['statement']}`

Find an earlier, independently sourced observation of the same policy question
for each target party below. Start with the historical leads command in the
method, using `--statement {gap['statement_id']}`. If you lack repo access, use
the supplied source references to trace earlier cases in the official Stortinget
records. Read the cited sources and verify each excerpt or recorded vote.
When the record is insufficient, report the search and leave that party out.

Return one draft evidence YAML per defensible party and vote, using the schema
below. Use `statement_id: {gap['statement_id']}`, the event date and a unique
evidence ID. Put the files in `{gap['staging']}` or return them with filenames
for the operator to stage. Leave all existing content and positions untouched.
Stop at drafts for the operator's verification and review.

## Targets and existing source references

```json
{json_text(gap).rstrip()}
```
"""
        write_text(output / prompt_path, prompt + methods)
    write_text(output / "gaps.json", json_text({"gaps": gaps}))
    write_text(output / "gaps.md", "\n".join(summary) + "\n")
    print(f"{len(gaps)} research packets in {output}")


def packet_files(packet):
    files = {}
    for path in sorted(packet.iterdir()):
        if path.is_symlink() or not path.is_file():
            raise ValueError(f"expected a regular file in flat staging packet: {path}")
        files[path.name] = path.read_bytes()
    return files


def packet_sha256(files):
    manifest = {name: hashlib.sha256(body).hexdigest() for name, body in files.items()}
    return hashlib.sha256(json.dumps(manifest, sort_keys=True).encode()).hexdigest()


def evidence_files(files):
    return {name: body for name, body in files.items()
            if name.endswith(".yaml") and name not in GATE_METADATA}


def cached_source(url):
    key = hashlib.sha256(full_document_url(url).encode()).hexdigest()
    return (CACHE / key).read_bytes()


def verify(packet, receipt_path, content, fetch_bytes=None):
    packet = packet.resolve()
    receipt_path = receipt_path.resolve()
    if receipt_path.is_relative_to(packet) or receipt_path.suffix != ".json":
        raise ValueError("receipt must be a .json file outside the packet")
    receipt = {
        "verdict": "FAIL",
        "packet": os.path.relpath(packet, receipt_path.parent),
        "packet_sha256": None,
        "files_checked": 0,
        "reports": [],
        "errors": [],
    }
    try:
        files = packet_files(packet)
        receipt["packet_sha256"] = packet_sha256(files)
        rows = evidence_files(files)
        if not rows:
            raise ValueError("no evidence YAML files checked")
        with tempfile.TemporaryDirectory() as tmp:
            snapshot = pathlib.Path(tmp)
            # Run the evidence gate on exactly the bytes covered by the receipt.
            for name, body in rows.items():
                (snapshot / name).write_bytes(body)
            stmts, parties = gate.known_ids(content)
            result = gate.check_item(snapshot, stmts, parties, set(), fetch_bytes=fetch_bytes)
        receipt["files_checked"] = result["files"]
        receipt["reports"] = result["reports"]
        if not result["ok"] or result["files"] != len(rows):
            raise ValueError("mechanical gate failed")
        for name, body in rows.items():
            row = yaml.safe_load(body)
            claims_vote = gate.VOTE_STATUS_RE.search(row["status"])
            if claims_vote and row["party_id"] not in gate.PARTY:
                raise ValueError(f"{name}: no official vote mapping for this party")
            if not (row.get("verbatim_excerpt") or "").strip() and not claims_vote:
                raise ValueError(f"{name}: evidence must carry a verifiable excerpt or vote")
        if packet_sha256(packet_files(packet)) != receipt["packet_sha256"]:
            raise ValueError("packet changed while verifying")
        receipt["verdict"] = "PASS"
    except (OSError, ValueError, KeyError, TypeError, AttributeError, yaml.YAMLError) as exc:
        receipt["errors"].append(str(exc))

    # Replace the receipt as one operation, including when a recheck fails.
    if receipt_path.is_relative_to(gate.CONTENT.resolve()):
        raise ValueError("receipt must be outside the content tree")
    receipt_path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=receipt_path.parent,
                                     delete=False) as tmp:
        tmp.write(json_text(receipt))
        temp_path = pathlib.Path(tmp.name)
    try:
        temp_path.replace(receipt_path)
    finally:
        temp_path.unlink(missing_ok=True)
    print(f"{receipt['verdict']} ({receipt['files_checked']} files) {receipt_path}")
    for report in receipt["reports"]:
        for error in report["errors"]:
            print(f"{report['file']}: {error}", file=sys.stderr)
    for error in receipt["errors"]:
        print(error, file=sys.stderr)
    return 0 if receipt["verdict"] == "PASS" else 1


def proposal(receipt_path, gaps):
    receipt = json.loads(receipt_path.read_text(encoding="utf-8"))
    if receipt.get("verdict") != "PASS" or receipt.get("files_checked", 0) < 1:
        raise ValueError(f"{receipt_path}: expected a PASS receipt with checked evidence")
    packet = receipt_path.parent / receipt["packet"]
    files = packet_files(packet)
    digest = receipt.get("packet_sha256")
    if packet_sha256(files) != digest:
        raise ValueError(f"{packet}: packet_sha256 mismatch")
    rows = [yaml.safe_load(body) for body in evidence_files(files).values()]
    if len(rows) != receipt["files_checked"]:
        raise ValueError(f"{receipt_path}: checked file count mismatch")
    statements = {row["statement_id"] for row in rows}
    if len(statements) != 1:
        raise ValueError(f"{packet}: expected evidence for one statement")
    sid = statements.pop()
    gap = gaps.get(sid)
    target_years = {cell["party_id"]: cell["year"] for cell in gap["cells"]} if gap else {}
    added_years = defaultdict(set)
    sources = []
    for row in rows:
        party = row["party_id"]
        date_year = year(row["date"])
        if party in target_years and coded(row) and date_year is not None and date_year < target_years[party]:
            added_years[party].add(date_year)
            sources.append(f"- {party}: {row['id']} ({row['date']}, {row['status']}, "
                           f"position {row['position']}) · {row['source_name']} · {row['source_url']}")
    if not added_years:
        raise ValueError(f"{packet}: no coded evidence adds an earlier year to a current gap")
    impact = ", ".join(
        f"{party} ({target_years[party]} + {' / '.join(map(str, sorted(years)))})"
        for party, years in sorted(added_years.items())
    )
    notes = "\n".join([
        f"Item ID: {gap['item_id']}",
        f"Statement: {gap['statement']}",
        f"Adds a second coded year for {len(added_years)} of "
        f"{len(target_years)} single-year cells: {impact}.",
        f"Gate PASS · packet_sha256 {digest} · {packet.resolve()}",
        "Review source relevance and coding before any promotion.",
        *sources,
    ])
    return Proposal(gap["item_id"], f"Konsistens: historisk evidens for {sid}", notes,
                    len(added_years), packet, digest)


def personal_mesh_dir():
    # Match ctrl's personal intake location without loading its all-boundaries overview.
    configured = os.environ.get("JM_CTRL_PERSONAL_MESH")
    if not configured:
        config_path = pathlib.Path(os.environ.get("JM_CTRL_CONFIG") or "~/.config/jm-ctrl/local.json")
        try:
            config = json.loads(config_path.expanduser().read_text(encoding="utf-8"))
        except FileNotFoundError:
            config = {}
        configured = (config.get("personalMeshDir") or "").strip()
    mesh = pathlib.Path(configured or "~/.mesh").expanduser().resolve()
    if mesh.is_relative_to(pathlib.Path.home() / ".raiwork"):
        raise ValueError("personal intake must be outside the work boundary")
    return mesh


def existing_proposals(mesh):
    database = mesh / "intake.sqlite"
    try:
        stat = database.lstat()
    except FileNotFoundError:
        return set(), set()
    if database.is_symlink() or not database.is_file() or stat.st_nlink != 1:
        raise ValueError("expected a regular personal intake database with a single link")
    titles, item_ids = set(), set()
    with closing(sqlite3.connect(database.as_uri() + "?mode=ro", uri=True)) as db:
        if db.execute("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'intake'").fetchone():
            for card_id, title, notes in db.execute(
                "SELECT id, title, notes FROM intake WHERE boundary = ? AND lower(repo) = ?",
                ("personal", "ektevalgomat"),
            ):
                titles.add(" ".join(title.casefold().split()))
                item_ids.add(card_id.casefold())
                item_ids.update(ITEM_ID.findall(f"{title}\n{notes or ''}".casefold()))
    return titles, item_ids


@contextmanager
def proposal_lock(mesh):
    mesh.mkdir(parents=True, exist_ok=True)
    with (mesh / "konsistens-proposals.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield


def propose(receipts, content, ctrl, apply, max_proposals):
    gaps = {gap["statement_id"]: gap for gap in read_gaps(content)}
    candidates = [proposal(path.resolve(), gaps) for path in receipts]
    candidates.sort(key=lambda item: (-item.cells, item.item_id, item.digest))
    if max_proposals == 0:
        return
    mesh = personal_mesh_dir()
    with proposal_lock(mesh) if apply else nullcontext():
        titles, item_ids = existing_proposals(mesh)
        sent = 0
        for item in candidates:
            if item.item_id in item_ids or item.title.casefold() in titles:
                print(f"SKIP duplicate {item.item_id}")
                continue
            if packet_sha256(packet_files(item.packet)) != item.digest:
                raise ValueError(f"{item.packet}: packet_sha256 mismatch")
            command = [str(ctrl), "propose", "--boundary", "personal", "--repo", "ektevalgomat",
                       "--level", "L2", "--notes", item.notes, item.title]
            if apply:
                subprocess.run(command, check=True, env={**os.environ, "JM_CTRL_PERSONAL_MESH": str(mesh)})
            else:
                print(shlex.join(command))
            item_ids.add(item.item_id)
            sent += 1
            if sent == max_proposals:
                break


def main(argv=None, *, fetch_bytes=None):
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    planning = commands.add_parser("plan", help="rank gaps and write research prompts")
    planning.add_argument("--queue-history", type=pathlib.Path, default=AUTOPILOT / "queue-history.yaml")
    planning.add_argument("--output-dir", type=pathlib.Path, default=AUTOPILOT / "reports/konsistens")
    checking = commands.add_parser("verify", help="gate a staged packet and write a receipt")
    checking.add_argument("packet", type=pathlib.Path)
    checking.add_argument("--receipt", type=pathlib.Path, help="receipt path outside the packet")
    checking.add_argument("--offline", action="store_true", help="read only cached source responses")
    proposing = commands.add_parser("propose", help="preview or submit PASS receipts to personal Cockpit")
    proposing.add_argument("receipts", type=pathlib.Path, nargs="+")
    mode = proposing.add_mutually_exclusive_group()
    mode.add_argument("--dry-run", action="store_true", help="print the command and payload (default)")
    mode.add_argument("--apply", action="store_true")
    proposing.add_argument("--ctrl", type=pathlib.Path, default=pathlib.Path("~/.local/bin/ctrl"))
    proposing.add_argument("--max-proposals", type=int, default=3)
    for command in (planning, checking, proposing):
        command.add_argument("--content-dir", type=pathlib.Path, default=gate.CONTENT)
    args = parser.parse_args(argv)

    try:
        if args.command == "plan":
            plan(args.content_dir, args.queue_history, args.output_dir)
        elif args.command == "verify":
            packet = args.packet.resolve()
            receipt_path = args.receipt or packet.with_name(f"{packet.name}.receipt.json")
            fetcher = fetch_bytes or (cached_source if args.offline else None)
            return verify(packet, receipt_path, args.content_dir, fetcher)
        else:
            if args.max_proposals < 0:
                parser.error("--max-proposals must be nonnegative")
            propose(args.receipts, args.content_dir, args.ctrl.expanduser().absolute(),
                    args.apply, args.max_proposals)
    except (OSError, ValueError, KeyError, TypeError, AttributeError, yaml.YAMLError,
            sqlite3.Error, subprocess.CalledProcessError) as exc:
        print(f"{args.command}: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
