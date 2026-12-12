#!/usr/bin/env python3
"""Build a per-person index of written parliamentary questions from Stortinget.

Source: data.stortinget.no /eksport/skriftligesporsmal?sesjonid=YYYY-YYYY&format=json

Only public parliamentary facts are retained: question id, number, date,
questioner id/name/party, addressee minister title, title, status, and public URL.
Personal data such as foedselsdato, doedsdato, addresses, and contact details are
explicitly stripped and rejected if ever present.

Usage:
    python3 tools/analytics/build_questions_index.py
    python3 tools/analytics/build_questions_index.py --session 2026-2027
"""

from __future__ import annotations

import argparse
import collections
from contextlib import contextmanager
import datetime as dt
import http.client
import json
import os
import pathlib
import re
import socket
import sys
import tempfile
import time
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = ROOT / "internal/data/questions/index.json"
API = "https://data.stortinget.no/eksport"
SESSION = "2026-2027"
HUMAN_URL = "https://www.stortinget.no/no/Saker-og-publikasjoner/Sporsmal/Skriftlige-sporsmal-og-svar/"
QUESTION_URL = (
    "https://www.stortinget.no/no/Saker-og-publikasjoner/Sporsmal/"
    "Skriftlige-sporsmal-og-svar/Skriftlig-sporsmal/?qnid={}"
)

PARTY_MAP = {
    "A": "ap",
    "FrP": "frp",
    "H": "h",
    "SV": "sv",
    "Sp": "sp",
    "R": "rodt",
    "MDG": "mdg",
    "KrF": "krf",
    "V": "v",
    "PF": "pf",
    "Uav": "uav",
}

FORBIDDEN_KEYS = {
    "foedselsdato",
    "fodselsdato",
    "doedsdato",
    "personnummer",
    "fodselsnummer",
    "privat_adresse",
    "private_address",
    "adresse",
    "telefon",
    "mobil",
    "phone",
    "epost",
    "email",
    "privat_epost",
    "private_email",
}

_DATE_RE = re.compile(r"Date\((-?\d+)([+-]\d{4})?\)")


def _prefer_ipv4(results: list[tuple]) -> list[tuple]:
    """Prefer AF_INET (IPv4) results to avoid intermittent IPv6 ENETUNREACH."""
    v4 = [r for r in results if r[0] == socket.AF_INET]
    return v4 or results


@contextmanager
def _ipv4_preferred():
    orig = socket.getaddrinfo

    def wrapped(*args, **kwargs):
        return _prefer_ipv4(orig(*args, **kwargs))

    socket.getaddrinfo = wrapped
    try:
        yield
    finally:
        socket.getaddrinfo = orig


def parse_stortinget_date(raw: str | None) -> str:
    """Convert Stortinget '/Date(ms+offset)/' to 'YYYY-MM-DD' in the stated offset."""
    if not raw:
        return ""
    m = _DATE_RE.search(str(raw))
    if not m:
        return ""
    ms = int(m.group(1))
    off = m.group(2) or "+0000"
    delta = dt.timedelta(hours=int(off[1:3]), minutes=int(off[3:5])) * (
        1 if off[0] == "+" else -1
    )
    return dt.datetime.fromtimestamp(ms / 1000.0, dt.timezone(delta)).date().isoformat()


def map_party_id(code: str | None) -> str:
    """Map Stortinget API party codes to canonical dataset party IDs."""
    return PARTY_MAP.get((code or "").strip(), "")


def assert_no_forbidden_keys(node) -> None:
    """Fail closed if any personal/forbidden field ever appears in the output tree."""
    if isinstance(node, dict):
        for k, v in node.items():
            kl = str(k).lower()
            if kl in FORBIDDEN_KEYS:
                raise ValueError(f"forbidden personal field {k!r} cannot be stored")
            assert_no_forbidden_keys(v)
    elif isinstance(node, list):
        for item in node:
            assert_no_forbidden_keys(item)


def transform_question(rec: dict) -> dict | None:
    """Extract strictly public parliamentary fields from one API question row."""
    raw_id = rec.get("id")
    qid = str(raw_id).strip() if raw_id not in (None, "") else ""
    fra = rec.get("sporsmal_fra") if isinstance(rec.get("sporsmal_fra"), dict) else {}
    person_id = str(fra.get("id") or "").strip()
    if not qid or not person_id:
        return None

    first = str(fra.get("fornavn") or "").strip()
    last = str(fra.get("etternavn") or "").strip()
    person_name = " ".join(p for p in (first, last) if p)

    parti = fra.get("parti") if isinstance(fra.get("parti"), dict) else {}
    party_code = str(parti.get("id") or "").strip()
    party_id = map_party_id(party_code)
    party_name = str(parti.get("navn") or "").strip()

    date = parse_stortinget_date(rec.get("datert_dato") or rec.get("sendt_dato"))
    minister_title = str(
        rec.get("sporsmal_til_minister_tittel")
        or rec.get("rette_vedkommende_minister_tittel")
        or rec.get("besvart_av_minister_tittel")
        or ""
    ).strip()
    title = re.sub(r"\s+", " ", str(rec.get("tittel") or "")).strip()

    try:
        number = int(rec.get("sporsmal_nummer") or 0)
    except (TypeError, ValueError):
        number = 0
    try:
        status = int(rec.get("status") or 0)
    except (TypeError, ValueError):
        status = 0

    return {
        "id": qid,
        "number": number,
        "date": date,
        "person_id": person_id,
        "person_name": person_name,
        "party_id": party_id,
        "party_name": party_name,
        "to_minister_title": minister_title,
        "title": title,
        "status": status,
        "url": QUESTION_URL.format(qid),
    }


def _sort_key(q: dict) -> tuple[str, int, int, str]:
    qid = q["id"]
    return (q["date"], q["number"], int(qid) if qid.isdigit() else 0, qid)


def build_questions_doc(
    payload: dict,
    *,
    session: str = SESSION,
    retrieved_at: str | None = None,
) -> dict:
    """Transform a raw Stortinget skriftligesporsmal JSON payload into the committed index."""
    raw_list = payload.get("sporsmal_liste")
    if not isinstance(raw_list, list) or not raw_list:
        raise ValueError("sporsmal_liste is empty or missing; refusing to write")

    questions: list[dict] = []
    by_party: collections.Counter[str] = collections.Counter()
    people_seen: set[str] = set()

    for rec in raw_list:
        if not isinstance(rec, dict):
            continue
        item = transform_question(rec)
        if item is None:
            continue
        questions.append(item)
        people_seen.add(item["person_id"])
        if item["party_id"]:
            by_party[item["party_id"]] += 1

    if not questions:
        raise ValueError("no valid questions transformed; refusing to write")

    questions.sort(key=_sort_key, reverse=True)

    doc = {
        "source": {
            "name": "Stortinget, åpne data: skriftlige spørsmål",
            "api": f"{API}/skriftligesporsmal?sesjonid={session}&format=json",
            "human_url": HUMAN_URL,
            "session": session,
            "retrieved_at": retrieved_at or dt.date.today().isoformat(),
            "note": (
                "Public parliamentary questions only. Birth dates and "
                "all other personal fields from the export payload are dropped at build time."
            ),
        },
        "counts": {
            "questions": len(questions),
            "people": len(people_seen),
            "by_party": dict(sorted(by_party.items())),
        },
        "questions": questions,
    }
    assert_no_forbidden_keys(doc)
    return doc


def fetch_questions(
    session: str,
    *,
    retries: int = 4,
    backoff: float = 1.5,
    timeout: int = 45,
) -> dict:
    url = f"{API}/skriftligesporsmal?sesjonid={session}&format=json"
    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": "ektevalgomat-questions/1"})
            with _ipv4_preferred():
                with urllib.request.urlopen(req, timeout=timeout) as resp:
                    return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as err:
            if err.code not in (429, 500, 502, 503, 504):
                raise
            last_err = err
        except (urllib.error.URLError, TimeoutError, OSError, http.client.HTTPException) as err:
            last_err = err
        if attempt + 1 < retries:
            time.sleep(min(backoff * (2 ** attempt), 15.0))
    assert last_err is not None
    raise last_err


def _write_json_atomic(path: pathlib.Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, ensure_ascii=False, indent=1) + "\n"
    if "foedselsdato" in payload.lower():
        raise ValueError("privacy violation: foedselsdato detected in serialized JSON")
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


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--session", default=SESSION)
    ap.add_argument("--out", type=pathlib.Path, default=OUT)
    args = ap.parse_args(argv)

    raw = fetch_questions(args.session)
    doc = build_questions_doc(raw, session=args.session)
    _write_json_atomic(args.out, doc)

    c = doc["counts"]
    print(
        f"wrote {args.out}: {c['questions']} questions from {c['people']} people "
        f"(session {args.session})"
    )
    print("by party: " + ", ".join(f"{k} {v}" for k, v in c["by_party"].items()))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
