#!/usr/bin/env python3
"""Build the hearing-submissions index: which organisations are heard, and on what.

This is lane L's access dataset. The question it answers is not "what does the
organisation think" but "who gets a seat at the table, on which case, and when".

Sources, both proven on 2026-11-09:
  horinger?sesjonid=YYYY-YYYY        the hearings, committee and case
  horingsinnspill?horingid=<id>      the written submissions, one per organisation

Only `organisasjon`, `dato` and the hearing/case keys are stored. The `tekst`
field is free text that can name individuals and is never stored.

    python3 tools/analytics/build_hearings_index.py [--session 2026-2027]

Writes internal/data/hearings/index.json. Derived reference data, no position.
"""

from __future__ import annotations

import argparse
import collections
from contextlib import contextmanager
import datetime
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

BASE = "https://data.stortinget.no/eksport"
ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = ROOT / "internal/data/hearings/index.json"
DATE = re.compile(r"/Date\((\d+)")
UA = "ektevalgomat-hearings/1"


def iso(raw: str) -> str:
    m = DATE.search(raw or "")
    if not m:
        return ""
    return (
        datetime.datetime.fromtimestamp(
            int(m.group(1)) / 1000, datetime.timezone(datetime.timedelta(hours=1))
        )
        .date()
        .isoformat()
    )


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


def fetch_json(url: str, *, timeout: int = 25, retries: int = 3, backoff: float = 1.5) -> dict:
    """Fetch JSON live with 429/network retries. Never retries HTTP 500."""
    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=timeout) as r:
                return json.loads(r.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            if e.code == 429 and attempt + 1 < retries:
                time.sleep(min(backoff * (2 ** attempt), 30))
                last_err = e
                continue
            raise
        except (urllib.error.URLError, TimeoutError, OSError) as e:
            last_err = e
            if attempt + 1 < retries:
                time.sleep(min(backoff * (2 ** attempt), 15))
                continue
            raise
    assert last_err is not None
    raise last_err


def _sort_org_stats(
    hearings_by_org: dict[str, set], subs_by_org: collections.Counter[str], limit: int | None = None
) -> list[dict]:
    items = [
        {
            "organisasjon": org,
            "hearings": len(hearings_by_org[org]),
            "submissions": subs_by_org[org],
        }
        for org in subs_by_org
    ]
    items.sort(key=lambda x: (-x["hearings"], -x["submissions"], x["organisasjon"]))
    if limit is not None:
        return items[:limit]
    return items


def build_hearings_doc(session: str, hearings: list[dict], fetch_subs) -> dict:
    rows = []
    org_subs: collections.Counter[str] = collections.Counter()
    org_hearings: dict[str, set] = collections.defaultdict(set)

    comm_meta: dict[str, str] = {}
    comm_hearings_total: collections.Counter[str] = collections.Counter()
    comm_hearings_with_subs: collections.Counter[str] = collections.Counter()
    comm_subs_total: collections.Counter[str] = collections.Counter()
    comm_org_subs: dict[str, collections.Counter[str]] = collections.defaultdict(collections.Counter)
    comm_org_hearings: dict[str, dict[str, set]] = collections.defaultdict(lambda: collections.defaultdict(set))

    for h in hearings:
        hid = h.get("id")
        komite_obj = h.get("komite") or {}
        komite = (komite_obj.get("navn") or "").strip()
        komite_id = (komite_obj.get("id") or "").strip()
        case = (h.get("horing_sak_info_liste") or [{}])[0]
        subs, err = [], ""
        seen_in_hearing: set[str] = set()
        try:
            d = fetch_subs(hid)
            for s in d.get("horingsinnspill_liste") or []:
                org = (s.get("organisasjon") or "").strip()
                # Strictly store only organisasjon and dato; never store free-text `tekst`.
                subs.append({"organisasjon": org, "dato": iso(s.get("dato") or "")})
                if org:
                    org_subs[org] += 1
                    seen_in_hearing.add(org)
                    if komite_id:
                        comm_org_subs[komite_id][org] += 1
        except Exception as e:  # noqa: BLE001 - one hearing must not stop the run
            err = f"{type(e).__name__}: {e}"[:120]

        for org in seen_in_hearing:
            org_hearings[org].add(hid)
            if komite_id:
                comm_org_hearings[komite_id][org].add(hid)

        if komite_id:
            if komite and komite_id not in comm_meta:
                comm_meta[komite_id] = komite
            comm_hearings_total[komite_id] += 1
            if subs:
                comm_hearings_with_subs[komite_id] += 1
                comm_subs_total[komite_id] += len(subs)

        rows.append(
            {
                "hearing_id": hid,
                "komite": komite,
                "komite_id": komite_id,
                "status": h.get("horing_status") or "",
                "start_dato": iso(h.get("start_dato") or ""),
                "sak_id": case.get("sak_id"),
                "sak_tittel": case.get("sak_korttittel") or case.get("sak_tittel") or "",
                "n_submissions": len(subs),
                "organisasjoner": subs,
                **({"error": err} if err else {}),
            }
        )

    committees = []
    for cid in comm_hearings_total:
        committees.append(
            {
                "komite_id": cid,
                "komite": comm_meta.get(cid, cid),
                "hearings": comm_hearings_total[cid],
                "hearings_with_submissions": comm_hearings_with_subs[cid],
                "submissions": comm_subs_total[cid],
                "distinct_organisasjoner": len(comm_org_subs[cid]),
                "top_organisasjoner": _sort_org_stats(comm_org_hearings[cid], comm_org_subs[cid], limit=25),
            }
        )
    committees.sort(key=lambda c: (-c["hearings"], -c["submissions"], c["komite_id"]))

    total_subs = sum(r["n_submissions"] for r in rows)
    with_subs = sum(1 for r in rows if r["n_submissions"] > 0)
    http500 = sum(1 for r in rows if "HTTP Error 500" in r.get("error", ""))

    return {
        "generated_at": datetime.date.today().isoformat(),
        "session": session,
        "hearings": rows,
        "top_organisasjoner": _sort_org_stats(org_hearings, org_subs, limit=50),
        "committees": committees,
        "summary": {
            "hearings": len(rows),
            "hearings_with_submissions": with_subs,
            "hearings_http_500_no_data": http500,
            "submissions": total_subs,
            "distinct_organisasjoner": len(org_subs),
        },
    }


def _write_json_atomic(path: pathlib.Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, ensure_ascii=False, indent=1) + "\n"
    if '"tekst"' in payload:
        raise RuntimeError('privacy invariant violated: "tekst" field found in hearings payload')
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


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--session", default="2026-2027")
    args = ap.parse_args(argv)

    with _ipv4_preferred():
        hearings = fetch_json(BASE + f"/horinger?format=json&sesjonid={args.session}").get("horinger_liste") or []
        if not hearings:
            print(f"no hearings for {args.session}; wrote nothing", file=sys.stderr)
            return 2

        total = len(hearings)
        results: dict[int, tuple[dict | None, Exception | None]] = {}
        for idx, h in enumerate(hearings, 1):
            hid = h.get("id")
            try:
                results[hid] = (fetch_json(BASE + f"/horingsinnspill?horingid={hid}&format=json", timeout=20), None)
            except Exception as e:  # noqa: BLE001 - preserve per-hearing error record
                results[hid] = (None, e)
            if idx % 10 == 0 or idx == total:
                print(f"  {idx}/{total} hearings", file=sys.stderr, flush=True)

    def fetch_from_results(hid: int) -> dict:
        payload, exc = results[hid]
        if exc is not None:
            raise exc
        assert payload is not None
        return payload

    doc = build_hearings_doc(args.session, hearings, fetch_from_results)
    _write_json_atomic(OUT, doc)

    s = doc["summary"]
    print(
        f"hearings {s['hearings']}, with submissions {s['hearings_with_submissions']}, "
        f"http500 {s['hearings_http_500_no_data']}, submissions {s['submissions']}, "
        f"distinct organisations {s['distinct_organisasjoner']}"
    )
    print(f"wrote {OUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
