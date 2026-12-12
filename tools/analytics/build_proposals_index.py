#!/usr/bin/env python3
"""Build the representative-proposals index: what each party put on the table.

Source: data.stortinget.no, /eksport/saker for each session, filtered to the records
that carry proposers. A representative proposal (representantforslag, "Dokument 8")
is the cheapest way a party can state a demand in the Storting, so counting them per
party across sessions is a direct measure of initiative: not what a party promised
in a programme, and not how it voted, but what it chose to spend political capital on.

Three decisions the code makes explicit rather than silent:

  - A proposal is kept with every proposer, not attributed to one party. Most are
    co-signed, and picking the first signer would undercount the others.
  - A party the dataset does not score (Pasientfokus appears in this dataset) is kept
    with an empty party_id and reported. Dropping the proposal would delete a real
    initiative; inventing a party id would corrupt the counts.
  - The status code is stored as the source's own code. Its meaning is not guessed:
    the codes seen are 1, 2, 3 and 5, and this file does not claim to know which is
    "rejected" or "in progress". A reader who needs that must consult the source.

Subjects (emne_liste) are often empty for these records, so the index does not build
a topic breakdown on them; it stores what is there and no more.
"""

from __future__ import annotations

import collections
from contextlib import contextmanager
import datetime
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
API = "https://data.stortinget.no/eksport"
SESSIONS = ("2026-2027", "2025-2026")
OUT = ROOT / "internal/data/proposals/index.json"

_DATE_RE = re.compile(r"Date\((-?\d+)([+-]\d{4})?\)")

# The nine parties the dataset scores. Any other party is stored with an empty id.
PARTIES = {
    "Arbeiderpartiet": "ap",
    "Fremskrittspartiet": "frp",
    "Høyre": "h",
    "Sosialistisk Venstreparti": "sv",
    "Senterpartiet": "sp",
    "Rødt": "rodt",
    "Miljøpartiet De Grønne": "mdg",
    "Kristelig Folkeparti": "krf",
    "Venstre": "v",
}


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
    """Convert Stortinget '/Date(ms+offset)/' or ISO timestamp to 'YYYY-MM-DD'."""
    if not raw:
        return ""
    s = str(raw).strip()
    m = _DATE_RE.search(s)
    if m:
        ms = int(m.group(1))
        off = m.group(2) or "+0000"
        delta = datetime.timedelta(hours=int(off[1:3]), minutes=int(off[3:5])) * (
            1 if off[0] == "+" else -1
        )
        return datetime.datetime.fromtimestamp(ms / 1000.0, datetime.timezone(delta)).date().isoformat()
    if re.match(r"^\d{4}-\d{2}-\d{2}", s):
        return s[:10]
    return ""


def get(path: str, *, retries: int = 4, backoff: float = 1.5, timeout: int = 45) -> dict:
    url = f"{API}/{path}"
    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": "ektevalgomat-proposals/1"})
            with _ipv4_preferred():
                with urllib.request.urlopen(req, timeout=timeout) as r:
                    return json.loads(r.read().decode("utf-8"))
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


def _sort_key(p: dict) -> tuple[str, str, int, str]:
    pid = str(p.get("id") or "")
    return (
        str(p.get("session") or ""),
        str(p.get("updated_at") or ""),
        int(pid) if pid.isdigit() else 0,
        pid,
    )


def build_proposals_doc(
    by_session: dict[str, dict],
    *,
    sessions: tuple[str, ...] = SESSIONS,
    retrieved_at: str | None = None,
) -> dict:
    proposals: list[dict] = []
    unscored: collections.Counter[str] = collections.Counter()
    seen_ids: set[str] = set()
    non_proposer_ids: set[str] = set()
    non_proposer_count = 0

    for ses in sessions:
        payload = by_session.get(ses) or {}
        saker = payload.get("saker_liste") or []
        if not saker:
            raise ValueError(f"no saker returned for session {ses}: refusing to write")
        for s in saker:
            sid = str(s.get("id") or "").strip()
            if not sid:
                continue
            proposers = s.get("forslagstiller_liste") or []
            if not proposers:
                if sid not in non_proposer_ids and sid not in seen_ids:
                    non_proposer_ids.add(sid)
                    non_proposer_count += 1
                continue
            if sid in seen_ids:
                continue
            seen_ids.add(sid)
            if sid in non_proposer_ids:
                non_proposer_ids.remove(sid)
                non_proposer_count = max(0, non_proposer_count - 1)

            people = []
            for p in proposers:
                party = p.get("parti") or {}
                name = party.get("navn") or ""
                pid = PARTIES.get(name, "")
                if name and not pid:
                    unscored[name] += 1
                people.append(
                    {
                        "id": p.get("id"),
                        "name": f"{p.get('fornavn') or ''} {p.get('etternavn') or ''}".strip(),
                        "party_name": name,
                        "party_id": pid,
                    }
                )
            komite = s.get("komite") or {}
            proposals.append(
                {
                    "id": sid,
                    "session": ses,
                    "updated_at": parse_stortinget_date(s.get("sist_oppdatert_dato")),
                    "reference": s.get("henvisning") or "",
                    "title": s.get("korttittel") or s.get("tittel") or "",
                    "status_code": s.get("status"),
                    "committee_id": komite.get("id") or "",
                    "committee": komite.get("navn") or "",
                    "subjects": [e.get("navn") for e in (s.get("emne_liste") or []) if e.get("navn")],
                    "proposers": people,
                }
            )

    if not proposals:
        raise ValueError("no proposal with a proposer: refusing to write")

    proposals.sort(key=_sort_key, reverse=True)

    per_party: collections.Counter[str] = collections.Counter()
    by_ses_counts: collections.Counter[str] = collections.Counter()
    for p in proposals:
        by_ses_counts[p["session"]] += 1
        for party in {x["party_id"] for x in p["proposers"] if x["party_id"]}:
            per_party[party] += 1
    missing = sorted(set(PARTIES.values()) - set(per_party))

    return {
        "source": {
            "name": "Stortinget, åpne data: saker med forslagstillere",
            "api": API,
            "human_url": "https://data.stortinget.no/",
            "session": ", ".join(sessions),
            "sessions": list(sessions),
            "retrieved_at": retrieved_at or datetime.date.today().isoformat(),
            "note": (
                "Representative proposals and other business that carries named proposers "
                f"across sessions {', '.join(sessions)} (deduplicated by sak id, keeping the newest session). "
                "A proposal is attributed to every proposer's party, not to the first signer. "
                "status_code is the source's own code and is not interpreted here."
            ),
        },
        "parties": PARTIES,
        "proposals": proposals,
        "proposals_per_party": dict(sorted(per_party.items(), key=lambda kv: -kv[1])),
        "proposals_by_session": {ses: by_ses_counts.get(ses, 0) for ses in sessions},
        "unscored_parties": dict(unscored),
        "scored_parties_without_proposals": missing,
        "records_without_proposers": non_proposer_count,
    }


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


def main() -> int:
    by_session: dict[str, dict] = {}
    for ses in SESSIONS:
        d = get(f"saker?sesjonid={ses}&dokumenttypeid=8&format=json")
        if not (d.get("saker_liste") or []):
            print(f"no saker returned for {ses}: refusing to write", file=sys.stderr)
            return 2
        by_session[ses] = d

    doc = build_proposals_doc(by_session, sessions=SESSIONS)
    _write_json_atomic(OUT, doc)

    proposals = doc["proposals"]
    print(f"wrote {OUT}: {len(proposals)} deduplicated proposals across {SESSIONS}")
    print("by session: " + ", ".join(f"{k} {v}" for k, v in doc["proposals_by_session"].items()))
    print("per party: " + ", ".join(f"{k} {v}" for k, v in doc["proposals_per_party"].items()))
    if doc["unscored_parties"]:
        print(f"unscored parties kept with empty id: {doc['unscored_parties']}")
    if doc["scored_parties_without_proposals"]:
        print(f"scored parties with no proposal: {doc['scored_parties_without_proposals']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
