#!/usr/bin/env python3
"""Build the committed meeting-register snapshot from two public party CSVs.

Only fields present in the sources are emitted. No person or organisation is
resolved, and no exact date is manufactured for MDG's year/week entries.

Usage:
    uv run tools/lobby/build_meetings.py             # fetch and snapshot
    uv run tools/lobby/build_meetings.py --offline   # rebuild from saved CSVs
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import io
import json
import re
import urllib.request
from datetime import date, datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
RAW = ROOT / "research" / "raw" / "lobby"
OUT = ROOT / "internal" / "data" / "lobby" / "meetings.json"

SOURCES = {
    "rodt": {
        "party_id": "rodt",
        "party_name": "Rødt",
        "register_name": "Rødts møte- og lobbyregister",
        "landing_url": "https://roedt.no/lobbyregister",
        "csv_url": "https://docs.google.com/spreadsheets/d/e/2PACX-1vT0t1J6-7LYDMvUlaiO1lzZL4FcF2vXQmHf7RWFGVgtOqjqizBlOM-BXP9XdS-YzrozY1dd2bqNZduB/pub?output=csv",
        "header": ["Dato:", "Tema:", "Deltakere:", "Fra Rødt:"],
        "date_precision": "day",
    },
    "mdg": {
        "party_id": "mdg",
        "party_name": "MDG",
        "register_name": "Miljøpartiet De Grønnes lobbyregister: Stortingsgruppa",
        "landing_url": "https://www.mdg.no/lobbyregister",
        "csv_url": "https://docs.google.com/spreadsheets/u/0/d/1g89ENR1Qp_Q62rXoAY3nk1LxW6rSj8VFYaAVF2O7NM0/pub?output=csv",
        "header": ["Dato", "Organisasjon", "Tema", "Med"],
        "date_precision": "week",
    },
}


def clean(value: str) -> str:
    """Collapse layout whitespace, never rewrite the source's words."""
    return " ".join(value.split())


def fetch(source_id: str, url: str) -> bytes:
    request = urllib.request.Request(url, headers={"User-Agent": "ektevalgomat-meetings/1"})
    with urllib.request.urlopen(request, timeout=45) as response:
        if response.status != 200:
            raise RuntimeError(f"{source_id}: HTTP {response.status}")
        payload = response.read()
    if len(payload) < 1000:
        raise RuntimeError(f"{source_id}: only {len(payload)} bytes; refusing a possible error page")
    return payload


def meeting_id(source: str, fields: list[str]) -> str:
    canonical = "\x1f".join([source, *fields]).encode("utf-8")
    return f"{source}-{hashlib.sha256(canonical).hexdigest()[:16]}"


def parse_rodt(rows: list[list[str]]) -> tuple[list[dict], int]:
    meetings = []
    skipped = 0
    for line, source_row in enumerate(rows, 2):
        row = (source_row + [""] * 4)[:4]
        try:
            parsed = datetime.strptime(row[0].strip(), "%d.%m.%Y").date()
        except ValueError:
            skipped += 1
            continue
        topic, participants, party_people = map(clean, row[1:])
        if not topic or not participants or not party_people:
            raise RuntimeError(f"rodt line {line}: a meeting is missing a required public field")
        date_text = parsed.isoformat()
        fields = [date_text, topic, participants, party_people]
        meetings.append({
            "id": meeting_id("rodt", fields),
            "source": "rodt",
            "party_id": "rodt",
            "year": parsed.year,
            "date": date_text,
            "week": 0,
            "date_label": row[0].strip(),
            "organisation": "",
            "topic": topic,
            "participants": participants,
            "party_participants": party_people,
        })
    return meetings, skipped


def parse_mdg(rows: list[list[str]]) -> tuple[list[dict], int]:
    meetings = []
    skipped = 0
    year = None
    for line, source_row in enumerate(rows, 2):
        row = (source_row + [""] * 4)[:4]
        marker = re.fullmatch(r"\s*(\d{4})\s*:?\s*", row[0])
        if marker and not any(cell.strip() for cell in row[1:]):
            year = int(marker.group(1))
            continue
        week_match = re.match(r"(?i)^\s*uke\s+(\d+)", row[0])
        if year is None or not week_match:
            skipped += 1
            continue
        organisation, topic, party_people = map(clean, row[1:])
        # Empty sheet rows and calendar markers such as Valgkamp/Sommerferie
        # are not meetings. Travel with an organisation and topic remains.
        if not organisation and not topic and not party_people:
            skipped += 1
            continue
        if not party_people and re.match(r"(?i)^(valgkamp|sommerferie)\b", organisation):
            skipped += 1
            continue
        week = int(week_match.group(1))
        if not 1 <= week <= 53:
            raise RuntimeError(f"mdg line {line}: invalid week {week}")
        date_label = f"{clean(row[0])}, {year}"
        fields = [str(year), date_label, organisation, topic, party_people]
        meetings.append({
            "id": meeting_id("mdg", fields),
            "source": "mdg",
            "party_id": "mdg",
            "year": year,
            "date": "",
            "week": week,
            "date_label": date_label,
            "organisation": organisation,
            "topic": topic,
            "participants": "",
            "party_participants": party_people,
        })
    return meetings, skipped


def build(offline: bool) -> dict:
    if offline:
        snapshot_date = date.fromisoformat(json.loads(OUT.read_text())["generated_at"])
    else:
        snapshot_date = date.today()
    published_date = snapshot_date.isoformat()
    all_meetings = []
    source_views = []
    for source_id, config in SOURCES.items():
        raw_path = RAW / f"{source_id}.csv"
        payload = raw_path.read_bytes() if offline else fetch(source_id, config["csv_url"])
        text = payload.decode("utf-8-sig")
        rows = list(csv.reader(io.StringIO(text)))
        if not rows or rows[0] != config["header"]:
            raise RuntimeError(f"{source_id}: header changed: {rows[0] if rows else 'empty'}")
        if source_id == "rodt":
            meetings, skipped = parse_rodt(rows[1:])
        else:
            meetings, skipped = parse_mdg(rows[1:])
        if len(meetings) < 100:
            raise RuntimeError(f"{source_id}: only {len(meetings)} meetings; refusing an empty or truncated source")
        ids = [m["id"] for m in meetings]
        if len(ids) != len(set(ids)):
            raise RuntimeError(f"{source_id}: duplicate meetings after normalisation")
        if not offline:
            raw_path.parent.mkdir(parents=True, exist_ok=True)
            raw_path.write_bytes(payload)
        years = [m["year"] for m in meetings]
        exact_dates = [m["date"] for m in meetings if m["date"]]
        source_views.append({
            "id": source_id,
            "party_id": config["party_id"],
            "party_name": config["party_name"],
            "register_name": config["register_name"],
            "landing_url": config["landing_url"],
            "csv_url": config["csv_url"],
            "source_tier": "B",
            "retrieved_at": published_date,
            "date_precision": config["date_precision"],
            "records": len(meetings),
            "excluded_rows": skipped,
            "first_year": min(years),
            "last_year": max(years),
            "first_date": min(exact_dates) if exact_dates else "",
            "last_date": max(exact_dates) if exact_dates else "",
        })
        all_meetings.extend(meetings)
        print(f"{source_id}: {len(meetings)} meetings, {skipped} non-meeting/unparsed rows excluded")

    all_meetings.sort(key=lambda m: (m["year"], m["date"], m["week"], m["id"]), reverse=True)
    return {
        "generated_at": published_date,
        "sources": source_views,
        "meetings": all_meetings,
    }


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--offline", action="store_true", help="use research/raw/lobby/*.csv")
    args = parser.parse_args()
    dataset = build(args.offline)
    OUT.parent.mkdir(parents=True, exist_ok=True)
    temporary = OUT.with_suffix(".tmp")
    temporary.write_text(json.dumps(dataset, ensure_ascii=False, indent=2) + "\n")
    temporary.replace(OUT)
    print(f"wrote {OUT.relative_to(ROOT)}: {len(dataset['meetings'])} meetings, {len(dataset['sources'])} sources")


if __name__ == "__main__":
    main()
