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

BASE = "https://data.stortinget.no/eksport"
API_HOST = "data.stortinget.no"
ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = ROOT / "internal/data/hearings/index.json"
DATE = re.compile(r"/Date\((\d+)")
PRESENTER_V_RE = re.compile(r"\s+v/.*$", re.IGNORECASE)
UA = "ektevalgomat-hearings/1"

SKIP_PREFIXES = (
    "pause",
    "lunsj",
    "felles spørsmålsrunde",
    "felles høring",
    "innledning",
    "oppsummering",
    "spørsmål",
    "avslutning",
    "velkommen",
    "komitéleder",
    "komiteleder",
    "fungerende komitéleder",
    "merknad",
    "møteleder",
    "tidl.",
    "tidligere ",
    "statsråd ",
    "forsvarssjef ",
    "generalløytnant ",
    "generalmajor ",
    "admiral ",
    "kontreadmiral ",
    "viseadmiral ",
    "riksrevisor ",
    "riksadvokat ",
    "politimester ",
    "sivilombud ",
    "barneombud ",
    "høyesterettsjustitiarius ",
    "direktør ",
    "professor ",
    "førsteamanuensis ",
    "dr. ",
    "privatperson",
)
SKIP_EXACT = {
    "pause",
    "lunsj",
    "innledning",
    "oppsummering",
    "spørsmål",
    "avslutning",
    "bisitter",
    "bisittere",
    "felles høring",
    "felles spørsmålsrunde",
    "forsvarssjef",
    "sivilombud",
    "høyesterettsjustitiarius",
    "privatperson",
}
SKIP_CONTAINS = (
    "har meldt forfall",
    "møter ikke",
    "avlyst",
    "utgår",
)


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


def fetch_json(url: str, *, timeout: int = 25, retries: int = 5, backoff: float = 2.0) -> dict:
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


def _fetch_stortinget_keepalive(conn: http.client.HTTPSConnection, path: str, *, retries: int = 6) -> dict:
    """Fetch Stortinget export JSON over an IPv4-preferred keep-alive HTTPS connection."""
    url = f"https://{API_HOST}{path}"
    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            conn.request("GET", path, headers={"User-Agent": UA, "Connection": "keep-alive"})
            resp = conn.getresponse()
            raw = resp.read()
            if resp.status == 200:
                return json.loads(raw.decode("utf-8"))
            if resp.status == 429 and attempt + 1 < retries:
                time.sleep(min(2.0 * (2 ** attempt), 30.0))
                continue
            raise urllib.error.HTTPError(url, resp.status, resp.reason or "", resp.headers, None)
        except urllib.error.HTTPError:
            raise
        except (http.client.HTTPException, TimeoutError, OSError, json.JSONDecodeError) as e:
            conn.close()
            last_err = e
            if attempt + 1 < retries:
                time.sleep(min(1.5 * (2 ** attempt), 15.0))
                continue
            raise
    assert last_err is not None
    raise last_err


def parse_oral_organisation(tekst: str, tidsangivelse: str) -> str:
    """Extract only the testifying organisation segment before ';' when tidsangivelse is present.

    Never returns presenter names, job titles (everything after ';'), schedule markers,
    cancellations, or individual minister witnesses.
    """
    if not (tidsangivelse or "").strip():
        return ""
    raw_text = tekst or ""
    if ";" not in raw_text:
        return ""
    pre = raw_text.split(";", 1)[0]
    org = " ".join(pre.split()).strip(" \t\r\n:;-–")
    if not org:
        return ""
    org = PRESENTER_V_RE.sub("", org).strip(" \t\r\n:;-–")
    if len(org) < 2:
        return ""
    low = org.lower()
    if low in SKIP_EXACT:
        return ""
    if any(low.startswith(p) for p in SKIP_PREFIXES):
        return ""
    if any(marker in low for marker in SKIP_CONTAINS):
        return ""
    words = low.split()
    first_word = words[0]
    if first_word.endswith("minister") and len(words) >= 2:
        return ""
    if first_word == "general" and len(words) >= 3 and not any(
        tok in {"electric", "motors", "as", "asa", "sa", "norge"} for tok in words[1:]
    ):
        return ""
    return org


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


def build_hearings_doc(session: str, hearings: list[dict], fetch_subs, fetch_program=None) -> dict:
    rows = []
    org_subs: collections.Counter[str] = collections.Counter()
    org_hearings: dict[str, set] = collections.defaultdict(set)

    oral_org_counts: collections.Counter[str] = collections.Counter()
    oral_org_hearings: dict[str, set] = collections.defaultdict(set)
    all_org_keys: set[str] = set()

    comm_meta: dict[str, str] = {}
    comm_hearings_total: collections.Counter[str] = collections.Counter()
    comm_hearings_with_subs: collections.Counter[str] = collections.Counter()
    comm_hearings_with_oral: collections.Counter[str] = collections.Counter()
    comm_subs_total: collections.Counter[str] = collections.Counter()
    comm_oral_total: collections.Counter[str] = collections.Counter()
    comm_org_subs: dict[str, collections.Counter[str]] = collections.defaultdict(collections.Counter)
    comm_org_hearings: dict[str, dict[str, set]] = collections.defaultdict(lambda: collections.defaultdict(set))
    comm_oral_org_counts: dict[str, collections.Counter[str]] = collections.defaultdict(collections.Counter)
    comm_oral_org_hearings: dict[str, dict[str, set]] = collections.defaultdict(lambda: collections.defaultdict(set))

    for h in hearings:
        hid = h.get("id")
        komite_obj = h.get("komite") or {}
        komite = (komite_obj.get("navn") or "").strip()
        komite_id = (komite_obj.get("id") or "").strip()
        case = (h.get("horing_sak_info_liste") or [{}])[0]
        start_dato = iso(h.get("start_dato") or "")

        subs, err = [], ""
        seen_in_hearing: set[str] = set()
        try:
            d = fetch_subs(hid)
            for s in d.get("horingsinnspill_liste") or []:
                org = " ".join((s.get("organisasjon") or "").split())
                # Strictly store only organisasjon and dato; never store free-text `tekst`.
                subs.append({"organisasjon": org, "dato": iso(s.get("dato") or "")})
                if org:
                    org_subs[org] += 1
                    seen_in_hearing.add(org)
                    all_org_keys.add(" ".join(org.split()).lower())
                    if komite_id:
                        comm_org_subs[komite_id][org] += 1
        except Exception as e:  # noqa: BLE001 - one hearing must not stop the run
            err = f"{type(e).__name__}: {e}"[:120]

        for org in seen_in_hearing:
            org_hearings[org].add(hid)
            if komite_id:
                comm_org_hearings[komite_id][org].add(hid)

        oral_orgs, oral_err = [], ""
        seen_oral_in_hearing: set[str] = set()
        if fetch_program is not None:
            try:
                prog_payload = fetch_program(hid)
                for prog in prog_payload.get("horingsprogram_liste") or []:
                    prog_date = iso(prog.get("dato") or "") or start_dato
                    for el in prog.get("horingsprogram_element_liste") or []:
                        org = parse_oral_organisation(el.get("tekst") or "", el.get("tidsangivelse") or "")
                        if not org:
                            continue
                        oral_orgs.append({"organisasjon": org, "dato": prog_date})
                        oral_org_counts[org] += 1
                        seen_oral_in_hearing.add(org)
                        all_org_keys.add(" ".join(org.split()).lower())
                        if komite_id:
                            comm_oral_org_counts[komite_id][org] += 1
            except Exception as e:  # noqa: BLE001 - preserve written/oral error isolation
                oral_err = f"{type(e).__name__}: {e}"[:120]

        for org in seen_oral_in_hearing:
            oral_org_hearings[org].add(hid)
            if komite_id:
                comm_oral_org_hearings[komite_id][org].add(hid)

        if komite_id:
            if komite and komite_id not in comm_meta:
                comm_meta[komite_id] = komite
            comm_hearings_total[komite_id] += 1
            if subs:
                comm_hearings_with_subs[komite_id] += 1
                comm_subs_total[komite_id] += len(subs)
            if oral_orgs:
                comm_hearings_with_oral[komite_id] += 1
                comm_oral_total[komite_id] += len(oral_orgs)

        rows.append(
            {
                "hearing_id": hid,
                "komite": komite,
                "komite_id": komite_id,
                "status": h.get("horing_status") or "",
                "start_dato": start_dato,
                "sak_id": case.get("sak_id"),
                "sak_tittel": case.get("sak_korttittel") or case.get("sak_tittel") or "",
                "n_submissions": len(subs),
                "organisasjoner": subs,
                "n_oral": len(oral_orgs),
                "oral_organisations": oral_orgs,
                **({"error": err} if err else {}),
                **({"oral_error": oral_err} if oral_err else {}),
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
                "hearings_with_oral": comm_hearings_with_oral[cid],
                "oral_appearances": comm_oral_total[cid],
                "distinct_oral_organisasjoner": len(comm_oral_org_counts[cid]),
                "top_organisasjoner": _sort_org_stats(comm_org_hearings[cid], comm_org_subs[cid], limit=25),
                "top_oral_organisasjoner": _sort_org_stats(
                    comm_oral_org_hearings[cid], comm_oral_org_counts[cid], limit=25
                ),
            }
        )
    committees.sort(key=lambda c: (-c["hearings"], -c["submissions"], c["komite_id"]))

    total_subs = sum(r["n_submissions"] for r in rows)
    with_subs = sum(1 for r in rows if r["n_submissions"] > 0)
    http500 = sum(1 for r in rows if "HTTP Error 500" in r.get("error", ""))
    total_oral = sum(r["n_oral"] for r in rows)
    with_oral = sum(1 for r in rows if r["n_oral"] > 0)
    with_any = sum(1 for r in rows if r["n_submissions"] > 0 or r["n_oral"] > 0)
    oral_errors = sum(1 for r in rows if r.get("oral_error"))

    return {
        "generated_at": datetime.date.today().isoformat(),
        "session": session,
        "hearings": rows,
        "top_organisasjoner": _sort_org_stats(org_hearings, org_subs, limit=50),
        "top_oral_organisasjoner": _sort_org_stats(oral_org_hearings, oral_org_counts, limit=50),
        "committees": committees,
        "summary": {
            "hearings": len(rows),
            "hearings_with_submissions": with_subs,
            "hearings_with_written": with_subs,
            "hearings_http_500_no_data": http500,
            "submissions": total_subs,
            "distinct_organisasjoner": len(org_subs),
            "hearings_with_oral": with_oral,
            "hearings_with_any": with_any,
            "oral_appearances": total_oral,
            "distinct_oral_organisasjoner": len(oral_org_counts),
            "distinct_all_organisasjoner": len(all_org_keys),
            "oral_errors": oral_errors,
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
        subs_results: dict[int, tuple[dict | None, Exception | None]] = {}
        prog_results: dict[int, tuple[dict | None, Exception | None]] = {}
        conn = http.client.HTTPSConnection(API_HOST, timeout=20)
        try:
            for idx, h in enumerate(hearings, 1):
                hid = h.get("id")
                try:
                    subs_results[hid] = (
                        _fetch_stortinget_keepalive(conn, f"/eksport/horingsinnspill?horingid={hid}&format=json"),
                        None,
                    )
                except Exception as e:  # noqa: BLE001 - preserve per-hearing error record
                    subs_results[hid] = (None, e)

                time.sleep(0.08)
                try:
                    prog_results[hid] = (
                        _fetch_stortinget_keepalive(conn, f"/eksport/horingsprogram?horingid={hid}&format=json"),
                        None,
                    )
                except Exception as e:  # noqa: BLE001 - preserve per-hearing error record
                    prog_results[hid] = (None, e)

                time.sleep(0.08)
                if idx % 10 == 0 or idx == total:
                    print(f"  {idx}/{total} hearings", file=sys.stderr, flush=True)
        finally:
            conn.close()

    def fetch_from_results(store: dict[int, tuple[dict | None, Exception | None]], hid: int) -> dict:
        payload, exc = store[hid]
        if exc is not None:
            raise exc
        assert payload is not None
        return payload

    doc = build_hearings_doc(
        args.session,
        hearings,
        lambda hid: fetch_from_results(subs_results, hid),
        fetch_program=lambda hid: fetch_from_results(prog_results, hid),
    )
    _write_json_atomic(OUT, doc)

    s = doc["summary"]
    print(
        f"hearings {s['hearings']}, with written {s['hearings_with_submissions']}, "
        f"http500 {s['hearings_http_500_no_data']}, submissions {s['submissions']}, "
        f"distinct written orgs {s['distinct_organisasjoner']}, "
        f"with oral {s['hearings_with_oral']}, oral appearances {s['oral_appearances']}, "
        f"distinct oral orgs {s['distinct_oral_organisasjoner']}, "
        f"oral errors {s['oral_errors']}"
    )
    print(f"wrote {OUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
