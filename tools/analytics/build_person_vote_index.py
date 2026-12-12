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
    uv run tools/analytics/build_person_vote_index.py --incremental --prev-index /tmp/prev_index.json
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
RECENT_DEVIATION_SESSION = "2026-2027"
RECENT_DEVIATION_LIMIT = 20


def rows_for(votering_id: int) -> list[dict]:
    payload = bvi.fetch(bvi.RESULTAT.format(votering_id))
    return payload.get("voteringsresultat_liste") or []


def person_of(row: dict) -> tuple[str, str, str]:
    """(person id, party id from the API, display name) for one row."""
    rep = row.get("representant") or {}
    parti = (rep.get("parti") or {}).get("id") or ""
    name = " ".join(x for x in (rep.get("fornavn"), rep.get("etternavn")) if x).strip()
    return rep.get("id") or "", parti, name


def select_incremental_delta(
    new_divisions: list[dict],
    prev_persons: dict,
    prev_divisions: list[dict] | None = None,
) -> list[dict]:
    """Validate strict mathematical invariants and return only untallied divisions.

    Raises ValueError without mutating anything if the previous artefact and the
    party indices cannot be proven consistent.
    """
    if prev_persons.get("party_line_mismatches", 0) != 0:
        raise ValueError(
            "previous persons index records party-line mismatches; run a full rebuild"
        )
    prev_checked = prev_persons.get("divisions_checked")
    if not isinstance(prev_checked, int) or isinstance(prev_checked, bool) or prev_checked < 0:
        raise ValueError("previous persons index has an invalid divisions_checked count")

    new_vids = {int(d["votering_id"]) for d in new_divisions}
    if len(new_vids) != len(new_divisions):
        raise ValueError("new party index contains duplicate votering_id entries")

    if prev_divisions is not None:
        prev_vids = {int(d["votering_id"]) for d in prev_divisions}
        if len(prev_vids) != len(prev_divisions):
            raise ValueError("prev-index contains duplicate votering_id entries")
        if len(prev_vids) != prev_checked:
            raise ValueError(
                f"prev-index has {len(prev_vids)} divisions, but previous persons index "
                f"checked {prev_checked}; refusing incremental update"
            )
        missing = sorted(prev_vids - new_vids)
        if missing:
            raise ValueError(
                f"{len(missing)} previously tallied division(s) disappeared from the new "
                f"party index (first: {missing[:5]}); refusing incremental update"
            )
        return [d for d in new_divisions if int(d["votering_id"]) not in prev_vids]

    max_vid = prev_persons.get("tallied_max_votering_id")
    if not isinstance(max_vid, int) or isinstance(max_vid, bool):
        raise ValueError(
            "previous persons index has no tallied_max_votering_id and --prev-index was "
            "not supplied; pass --prev-index <path> or run a full rebuild"
        )
    already = [d for d in new_divisions if int(d["votering_id"]) <= max_vid]
    if len(already) != prev_checked:
        raise ValueError(
            f"new party index has {len(already)} division(s) with votering_id <= {max_vid}, "
            f"but previous persons index checked {prev_checked}; pass --prev-index <path> "
            f"or run a full rebuild"
        )
    return [d for d in new_divisions if int(d["votering_id"]) > max_vid]


def _seed_people_state(
    prev_persons: dict | None,
) -> tuple[
    dict[str, dict],
    dict[str, set[str]],
    dict[str, list[str]],
    dict[str, list[dict]],
    int,
    int,
    int,
]:
    if prev_persons is None:
        return {}, collections.defaultdict(set), {}, collections.defaultdict(list), 0, 0, 0

    people: dict[str, dict] = {}
    sessions_seen: dict[str, set[str]] = collections.defaultdict(set)
    prev_party_history: dict[str, list[str]] = {}
    recent_deviations: dict[str, list[dict]] = collections.defaultdict(list)
    for pid, rec in (prev_persons.get("persons") or {}).items():
        party = rec.get("party", "")
        people[pid] = {
            "name": rec.get("name", ""),
            "party": party,
            "for": int(rec.get("for", 0)),
            "mot": int(rec.get("mot", 0)),
            "absent": int(rec.get("absent", 0)),
            "deviation": int(rec.get("deviation", 0)),
            "divisions": int(rec.get("divisions", 0)),
        }
        sessions_seen[pid] = set(rec.get("sessions") or ())
        if isinstance(rec.get("party_history"), list):
            prev_party_history[pid] = [str(pt) for pt in rec["party_history"] if pt]
        elif party:
            prev_party_history[pid] = [party]
        else:
            prev_party_history[pid] = []
        if isinstance(rec.get("recent_deviations"), list):
            recent_deviations[pid] = [dict(item) for item in rec["recent_deviations"] if isinstance(item, dict)]

    return (
        people,
        sessions_seen,
        prev_party_history,
        recent_deviations,
        int(prev_persons.get("divisions_checked", 0)),
        int(prev_persons.get("divisions_with_rows", 0)),
        int(prev_persons.get("representative_rows", 0)),
    )


def _deviation_entry(division: dict, label: str, line: str) -> dict:
    return {
        "votering_id": int(division["votering_id"]),
        "date": str(division.get("date") or ""),
        "session": str(division.get("session") or ""),
        "sak_id": str(division.get("sak_id") or ""),
        "vote": label,
        "party_line": line,
        "forslag": str(division.get("forslag") or ""),
    }


def _collect_session_deviations(
    divisions: list[dict],
    rows_fn: Callable[[int], list[dict]],
    *,
    session: str,
    recent_deviations: dict[str, list[dict]],
    progress_every: int = 2000,
) -> list[dict]:
    """Scan all divisions for `session` to rebuild recent_deviations without double-counting totals."""
    for pid in list(recent_deviations):
        recent_deviations[pid] = [
            d for d in recent_deviations[pid] if d.get("session") != session
        ]
    mismatches: list[dict] = []
    target_divs = [d for d in divisions if (d.get("session") or "") == session]
    for n, division in enumerate(target_divs, 1):
        vid = int(division["votering_id"])
        rows = rows_fn(vid)
        if not rows:
            continue
        derived = bvi.role(rows)
        stored = division.get("parties") or {}
        for pid, line in stored.items():
            if pid in derived and derived[pid] != line:
                mismatches.append(
                    {"votering_id": vid, "party": pid, "stored": line, "derived": derived[pid]}
                )
        for row in rows:
            pid, party_api, _ = person_of(row)
            if not pid:
                continue
            party = bvi.API_TO_ID.get(party_api, party_api.lower())
            label = bvi.CODE.get(row.get("votering"))
            if label not in ("for", "mot"):
                continue
            line = derived.get(party) or stored.get(party)
            if line in ("for", "mot") and label != line:
                recent_deviations[pid].append(_deviation_entry(division, label, line))
        if progress_every and n % progress_every == 0:
            print(f"  deviations scan ({session}): {n}/{len(target_divs)}", flush=True)
    return mismatches


def tally_divisions(
    divisions: list[dict],
    rows_fn: Callable[[int], list[dict]],
    *,
    people: dict[str, dict] | None = None,
    sessions_seen: dict[str, set[str]] | None = None,
    party_events: dict[str, list[tuple[tuple[str, int], str]]] | None = None,
    recent_deviations: dict[str, list[dict]] | None = None,
    checked: int = 0,
    with_rows: int = 0,
    row_total: int = 0,
    progress_every: int = 2000,
) -> dict:
    """Tally divisions into per-representative counts and check party-line agreement."""
    if people is None:
        people = {}
    if sessions_seen is None:
        sessions_seen = collections.defaultdict(set)
    if party_events is None:
        party_events = collections.defaultdict(list)
    if recent_deviations is None:
        recent_deviations = collections.defaultdict(list)
    mismatches: list[dict] = []

    for n, division in enumerate(divisions, 1):
        vid = int(division["votering_id"])
        rows = rows_fn(vid)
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
                if session == RECENT_DEVIATION_SESSION:
                    recent_deviations[pid].append(_deviation_entry(division, label, line))
            if session:
                sessions_seen[pid].add(session)

        if progress_every and n % progress_every == 0:
            print(f"  {n}/{len(divisions)} divisions, {len(people)} people", flush=True)

    return {
        "people": people,
        "sessions_seen": sessions_seen,
        "party_events": party_events,
        "recent_deviations": recent_deviations,
        "checked": checked,
        "with_rows": with_rows,
        "row_total": row_total,
        "mismatches": mismatches,
    }


def _finalize_person_doc(
    divisions: list[dict],
    tallied: dict,
    *,
    prev_party_history: dict[str, list[str]] | None = None,
    total_divisions_in_index: int | None = None,
) -> dict:
    people = tallied["people"]
    sessions_seen = tallied["sessions_seen"]
    party_events = tallied["party_events"]
    recent_deviations = tallied.get("recent_deviations") or {}
    for pid, p in people.items():
        history: list[str] = list((prev_party_history or {}).get(pid, ()))
        for _, pt in sorted(party_events.get(pid, ()), key=lambda item: item[0]):
            if not history or history[-1] != pt:
                history.append(pt)
        if history:
            p["party"] = history[-1]
        p["party_history"] = history
        p["sessions"] = sorted(sessions_seen.get(pid, ()))
        p["voted"] = p["for"] + p["mot"]
        by_vid: dict[int, dict] = {}
        for dev in recent_deviations.get(pid, ()):
            by_vid[int(dev["votering_id"])] = dev
        sorted_devs = sorted(
            by_vid.values(),
            key=lambda d: (str(d.get("date") or ""), int(d["votering_id"])),
            reverse=True,
        )[:RECENT_DEVIATION_LIMIT]
        if sorted_devs:
            p["recent_deviations"] = sorted_devs
        else:
            p.pop("recent_deviations", None)

    max_vid = max((int(d["votering_id"]) for d in divisions), default=0)
    total_in_index = len(divisions) if total_divisions_in_index is None else total_divisions_in_index

    return {
        "generated_at": dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "source": "data.stortinget.no voteringsresultat, one row per representative",
        "codes": {str(k): v for k, v in bvi.CODE.items()},
        "divisions_in_party_index": total_in_index,
        "divisions_checked": tallied["checked"],
        "divisions_with_rows": tallied["with_rows"],
        "representative_rows": tallied["row_total"],
        "party_line_mismatches": 0,
        "tallied_max_votering_id": max_vid,
        "persons": dict(sorted(people.items())),
    }


def build_person_votes(
    divisions: list[dict],
    get_rows: Callable[[int], list[dict]] = rows_for,
    *,
    divisions_in_party_index: int | None = None,
    progress: bool = False,
) -> tuple[dict | None, list[dict]]:
    """Build the per-representative vote artefact from divisions and a row fetcher."""
    tallied = tally_divisions(
        divisions,
        get_rows,
        progress_every=2000 if progress else 0,
    )
    if tallied["mismatches"]:
        return None, tallied["mismatches"]
    if tallied["with_rows"] == 0:
        return None, []
    return (
        _finalize_person_doc(
            divisions,
            tallied,
            total_divisions_in_index=divisions_in_party_index,
        ),
        [],
    )


def build_person_index(
    divisions: list[dict],
    rows_fn: Callable[[int], list[dict]],
    *,
    prev_persons: dict | None = None,
    prev_divisions: list[dict] | None = None,
    total_divisions_in_index: int | None = None,
    refresh_deviations_session: str = "",
    progress_every: int = 2000,
) -> tuple[dict | None, int, str]:
    """Build or incrementally update the persons.json document.

    Returns (doc, exit_code, error_message). On non-zero exit_code, doc is None.
    """
    if prev_persons is not None:
        try:
            to_tally = select_incremental_delta(divisions, prev_persons, prev_divisions)
        except ValueError as e:
            return None, 2, f"FAIL: {e}"
    else:
        to_tally = divisions

    (
        people,
        sessions_seen,
        prev_party_history,
        recent_deviations,
        checked,
        with_rows,
        row_total,
    ) = _seed_people_state(prev_persons)

    tallied = tally_divisions(
        to_tally,
        rows_fn,
        people=people,
        sessions_seen=sessions_seen,
        recent_deviations=recent_deviations,
        checked=checked,
        with_rows=with_rows,
        row_total=row_total,
        progress_every=progress_every,
    )

    mismatches = list(tallied["mismatches"])
    if prev_persons is not None and refresh_deviations_session:
        # Rebuild recent_deviations for the requested session across all its divisions
        # (caching avoids double network work on already-fetched delta divisions).
        to_tally_vids = {int(d["votering_id"]) for d in to_tally}
        # Only re-scan non-delta divisions if we temporarily merge delta divisions' deviations after:
        delta_devs_for_session = {
            pid: [d for d in devs if d.get("session") == refresh_deviations_session]
            for pid, devs in tallied["recent_deviations"].items()
        }
        non_delta_divs = [
            d
            for d in divisions
            if (d.get("session") or "") == refresh_deviations_session
            and int(d["votering_id"]) not in to_tally_vids
        ]
        mismatches.extend(
            _collect_session_deviations(
                non_delta_divs,
                rows_fn,
                session=refresh_deviations_session,
                recent_deviations=tallied["recent_deviations"],
                progress_every=progress_every,
            )
        )
        for pid, devs in delta_devs_for_session.items():
            tallied["recent_deviations"][pid].extend(devs)

    # A gate that cannot fail is not a gate: the party line is re-derived here
    # from rows this script read itself, and any disagreement with the stored
    # index stops the build.
    if mismatches:
        return (
            None,
            2,
            f"FAIL: {len(mismatches)} party-line mismatches between the per-person "
            f"rows and the stored party index; first: {mismatches[:3]}",
        )
    if tallied["with_rows"] == 0:
        return None, 3, "FAIL: no division yielded representative rows; nothing was measured"

    doc = _finalize_person_doc(
        divisions,
        tallied,
        prev_party_history=prev_party_history,
        total_divisions_in_index=total_divisions_in_index,
    )
    return doc, 0, ""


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
    ap.add_argument("--index", default="", help="path to party vote index JSON")
    ap.add_argument("--out", default="", help="output path for persons.json")
    ap.add_argument(
        "--incremental",
        action="store_true",
        help="tally only divisions added since the previous build",
    )
    ap.add_argument(
        "--prev-index",
        default="",
        help="path to the previous party index.json corresponding to the existing persons.json",
    )
    ap.add_argument(
        "--prev-persons",
        default="",
        help="path to the existing persons.json (defaults to --out)",
    )
    ap.add_argument(
        "--refresh-deviations-session",
        default="",
        help="with --incremental, rescan all divisions in this session to rebuild recent_deviations",
    )
    args = ap.parse_args(argv)

    if args.limit < 0:
        print("FAIL: --limit must be >= 0", file=sys.stderr)
        return 2
    if args.incremental and args.limit:
        print("FAIL: --incremental and --limit cannot be combined", file=sys.stderr)
        return 2

    index_path = pathlib.Path(args.index) if args.index else PARTY_INDEX
    out_path = pathlib.Path(args.out) if args.out else OUT
    if args.limit > 0 and out_path.resolve() == OUT.resolve():
        print(
            f"FAIL: refusing to overwrite {OUT} with --limit {args.limit}; "
            "pass --out <path> for a truncated run",
            file=sys.stderr,
        )
        return 2

    index = json.loads(index_path.read_text())
    all_divisions = index["votes"]
    divisions = all_divisions[: args.limit] if args.limit else all_divisions

    prev_persons: dict | None = None
    prev_divisions: list[dict] | None = None
    if args.incremental:
        prev_persons_path = pathlib.Path(args.prev_persons) if args.prev_persons else out_path
        if not prev_persons_path.exists():
            print(
                f"FAIL: --incremental requires an existing persons index at {prev_persons_path}",
                file=sys.stderr,
            )
            return 2
        try:
            prev_persons = json.loads(prev_persons_path.read_text())
        except Exception as e:  # noqa: BLE001
            print(f"FAIL: cannot read previous persons index {prev_persons_path}: {e}", file=sys.stderr)
            return 2
        if args.prev_index:
            prev_index_path = pathlib.Path(args.prev_index)
            if not prev_index_path.exists():
                print(f"FAIL: --prev-index not found: {prev_index_path}", file=sys.stderr)
                return 2
            try:
                prev_divisions = json.loads(prev_index_path.read_text())["votes"]
            except Exception as e:  # noqa: BLE001
                print(f"FAIL: cannot read --prev-index {prev_index_path}: {e}", file=sys.stderr)
                return 2

    doc, rc, err = build_person_index(
        divisions,
        fetch_rows or rows_for,
        prev_persons=prev_persons,
        prev_divisions=prev_divisions,
        total_divisions_in_index=len(all_divisions),
        refresh_deviations_session=args.refresh_deviations_session,
    )
    if rc != 0 or doc is None:
        print(err, file=sys.stderr)
        return rc

    _write_json_atomic(out_path, doc)
    people = doc["persons"]
    devs = sum(1 for p in people.values() if p["deviation"])
    print(
        f"wrote {out_path}: {len(people)} people, {doc['representative_rows']} rows over "
        f"{doc['divisions_with_rows']} divisions, {devs} with at least one deviation, "
        f"0 party-line mismatches"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
