#!/usr/bin/env python3
# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Build a per-representative vote index from the same payloads the party index uses.

The division payload (`voteringsresultat`) carries one row per representative, each
with `representant.id`, `representant.parti.id` and a `votering` code. The party
index throws those rows away and keeps only a per-party line, so nothing on the
site has ever said how an individual voted. This builds that, and it cross-checks
itself against the party index: if the party line derived from the per-person rows
disagrees with the stored line for any division, the extraction is wrong and the
build fails rather than shipping a plausible-looking file.

The interesting number is `deviation`: how often a representative votes against
the line their own party took in the same division. That is a fact about the
person, not the party, and it is the reason to build this at all.

Usage:
    uv run tools/analytics/build_person_vote_index.py            # full pass
    uv run tools/analytics/build_person_vote_index.py --limit 50 # smoke test
"""

from __future__ import annotations

import argparse
import collections
import datetime as dt
import json
import os
import pathlib
import sys
import tempfile
from typing import Callable

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import build_vote_index as bvi  # noqa: E402  reuse CODE, fetch, RESULTAT, role()

ROOT = pathlib.Path(__file__).resolve().parents[2]
PARTY_INDEX = ROOT / "internal/data/votes/index.json"
OUT = ROOT / "internal/data/votes/persons.json"


def rows_for(votering_id: int) -> list[dict]:
    payload = bvi.fetch(bvi.RESULTAT.format(votering_id))
    return payload.get("voteringsresultat_liste") or []


def person_of(row: dict) -> tuple[str, str, str]:
    """(person id, party id from the API, display name) for one row."""
    rep = row.get("representant") or {}
    parti = (rep.get("parti") or {}).get("id") or ""
    name = " ".join(x for x in (rep.get("fornavn"), rep.get("etternavn")) if x).strip()
    return rep.get("id") or "", parti, name


def build_person_votes(
    divisions: list[dict],
    get_rows: Callable[[int], list[dict]] = rows_for,
    *,
    divisions_in_party_index: int | None = None,
    progress: bool = False,
) -> tuple[dict | None, list[dict]]:
    """Build the per-representative vote artefact from divisions and a row fetcher."""
    people: dict[str, dict] = {}
    mismatches: list[dict] = []
    checked = 0
    with_rows = 0
    row_total = 0
    sessions_seen: dict[str, set[str]] = collections.defaultdict(set)
    party_events: dict[str, list[tuple[tuple[str, int], str]]] = collections.defaultdict(list)

    for n, division in enumerate(divisions, 1):
        vid = int(division["votering_id"])
        rows = get_rows(vid)
        checked += 1
        if not rows:
            continue
        with_rows += 1
        row_total += len(rows)

        # The party line, derived by the same function the party index uses, so a
        # disagreement here is a real disagreement and not two implementations
        # of "majority" drifting apart.
        derived = bvi.role(rows)
        stored = division.get("parties") or {}
        for pid, line in stored.items():
            if pid in derived and derived[pid] != line:
                mismatches.append(
                    {"votering_id": vid, "party": pid, "stored": line, "derived": derived[pid]}
                )

        date = str(division.get("date") or "")
        sort_key = (date, vid)
        session = division.get("session") or ""
        for row in rows:
            pid, party_api, name = person_of(row)
            if not pid:
                continue
            party = bvi.API_TO_ID.get(party_api, party_api.lower())
            p = people.setdefault(
                pid,
                {
                    "name": name,
                    "party": party,
                    "for": 0,
                    "mot": 0,
                    "absent": 0,
                    "deviation": 0,
                    "divisions": 0,
                },
            )
            if name and not p["name"]:
                p["name"] = name
            if party:
                party_events[pid].append((sort_key, party))
            code = row.get("votering")
            label = bvi.CODE.get(code)
            if label is None:
                continue
            p["divisions"] += 1
            if label == "for":
                p["for"] += 1
            elif label == "mot":
                p["mot"] += 1
            else:
                p["absent"] += 1
            # Deviation is counted only where both sides actually voted and the
            # party had a line: absent is not dissent, and "split" is not a line.
            line = derived.get(party) or stored.get(party)
            if label in ("for", "mot") and line in ("for", "mot") and label != line:
                p["deviation"] += 1
            if session:
                sessions_seen[pid].add(session)

        if progress and n % 2000 == 0:
            print(f"  {n}/{len(divisions)} divisions, {len(people)} people", flush=True)

    # A gate that cannot fail is not a gate: the party line is re-derived here
    # from rows this script read itself, and any disagreement with the stored
    # index stops the build.
    if mismatches:
        return None, mismatches
    if with_rows == 0:
        return None, []

    for pid, p in people.items():
        history: list[str] = []
        for _, pt in sorted(party_events.get(pid, ()), key=lambda item: item[0]):
            if not history or history[-1] != pt:
                history.append(pt)
        if history:
            p["party"] = history[-1]
        p["party_history"] = history
        p["sessions"] = sorted(sessions_seen.get(pid, ()))
        p["voted"] = p["for"] + p["mot"]

    total_divisions = len(divisions) if divisions_in_party_index is None else divisions_in_party_index
    out = {
        "generated_at": dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "source": "data.stortinget.no voteringsresultat, one row per representative",
        "codes": {str(k): v for k, v in bvi.CODE.items()},
        "divisions_in_party_index": total_divisions,
        "divisions_checked": checked,
        "divisions_with_rows": with_rows,
        "representative_rows": row_total,
        "party_line_mismatches": 0,
        "persons": dict(sorted(people.items())),
    }
    return out, []


def _write_json_atomic(path: pathlib.Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, ensure_ascii=False, indent=1) + "\n"
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp = pathlib.Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(payload)
            fh.flush()
            os.fsync(fh.fileno())
        os.replace(tmp, path)
    except Exception:
        tmp.unlink(missing_ok=True)
        raise


def main(
    argv: list[str] | None = None,
    *,
    fetch_rows: Callable[[int], list[dict]] | None = None,
) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--limit", type=int, default=0, help="only the first N divisions")
    ap.add_argument("--out", default=str(OUT))
    args = ap.parse_args(argv)

    out_path = pathlib.Path(args.out)
    if args.limit < 0:
        print("FAIL: --limit must be >= 0", file=sys.stderr)
        return 2
    if args.limit > 0 and out_path.resolve() == OUT.resolve():
        print(
            f"FAIL: refusing to overwrite {OUT} with --limit {args.limit}; "
            "pass --out <path> for a truncated run",
            file=sys.stderr,
        )
        return 2

    index = json.loads(PARTY_INDEX.read_text())
    all_divisions = index["votes"]
    divisions = all_divisions[: args.limit] if args.limit else all_divisions

    out, mismatches = build_person_votes(
        divisions,
        fetch_rows or rows_for,
        divisions_in_party_index=len(all_divisions),
        progress=True,
    )
    if mismatches:
        print(
            f"FAIL: {len(mismatches)} party-line mismatches between the per-person "
            f"rows and the stored party index; first: {mismatches[:3]}",
            file=sys.stderr,
        )
        return 2
    if out is None:
        print("FAIL: no division yielded representative rows; nothing was measured", file=sys.stderr)
        return 3

    _write_json_atomic(out_path, out)
    people = out["persons"]
    devs = sum(1 for p in people.values() if p["deviation"])
    print(
        f"wrote {out_path}: {len(people)} people, {out['representative_rows']} rows over "
        f"{out['divisions_with_rows']} divisions, {devs} with at least one deviation, 0 party-line mismatches"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
