#!/usr/bin/env python3
"""Build the party-finance index from SSB table 11233.

This is reference data, not evidence: it carries no position and says nothing
about what a party wants. It answers the money half of the god's-eye view, "who
paid for the parties, and how much came from the state", with the state's own
statistics rather than with documents about them.

Source: SSB 11233 "Partifinansiering, etter regnskapspost, politisk parti,
statistikkvariabel og år". The table is annual, per party, per accounting post,
in kroner, and covers 2005 onwards. It is fetched over the open API, so the index
can be rebuilt and the numbers re-derived at any time; the retrieved_at date is
recorded so a stale index is visible as stale.

What this index deliberately does NOT contain: anonymous donations. The table has
no such field. Its nearest is A.3.5 "Bidrag fra andre, ikke kategoriserte givere",
which is a residual, not an anonymity count, and reading it as one would be a
fabrication. Anonymous and intermediary-routed contributions are the Partiloven
register's business, and that is a different source with a different shape.

Reconciliation is the point of the fetch being more than a copy: A.1 + A.2 + A.3
must equal A for every party-year, and the five contribution subtypes must sum to
A.3. A row that does not reconcile is reported, not silently stored, because an
income composition that does not add up is not usable as a denominator.
"""

from __future__ import annotations

from contextlib import contextmanager
import datetime
import json
import os
import pathlib
import socket
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

API = "https://data.ssb.no/api/v0/no/table/11233"

# The nine parties the dataset scores. SSB's codes are not the dataset's ids, and
# the mapping is explicit so a missing party fails loudly instead of vanishing.
PARTIES = {
    "01": "ap",
    "02": "frp",
    "03": "h",
    "04": "krf",
    "05": "sp",
    "06": "sv",
    "07": "v",
    "08": "mdg",
    "55": "rodt",
}

# Accounting posts, with the meaning the table gives them. A.3.5 is kept but
# named for what it is.
POSTS = {
    "A": "Inntekter i alt",
    "A.1": "Offentlig støtte",
    "A.1.1": "Statlig støtte",
    "A.1.2": "Kommunal/fylkeskommunal støtte",
    "A.2": "Egen virksomhet i alt",
    "A.3": "Bidrag i alt",
    "A.3.1": "Bidrag fra privatpersoner",
    "A.3.2": "Bidrag fra kommersielle foretak",
    "A.3.3": "Bidrag fra organisasjoner i arbeidslivet",
    "A.3.4": "Bidrag fra andre organisasjoner",
    "A.3.5": "Bidrag fra andre, ikke kategoriserte givere",
}

ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = ROOT / "internal/data/finance/index.json"

# The second source: Statsforvalteren's register of contributions reported under
# Partiloven, served behind partifinansiering.no. It answers a different question
# from SSB 11233 and must not be added to it: SSB reports the parties' accounts,
# the register reports individual contributions above the statutory threshold.
# Same kroner, two definitions, so they are stored as two blocks and never summed.
REGISTER = "https://partistatistikkclient.statsforvalteren.no/financing"
REGISTER_HUMAN = "https://www.partifinansiering.no/nb/arlige-bidrag/"

# The register names parties; the dataset names ids. An unmapped scored party is a
# failure, not a silent omission.
REGISTER_PARTIES = {
    "Arbeiderpartiet": "ap",
    "Høyre": "h",
    "Fremskrittspartiet": "frp",
    "Sosialistisk Venstreparti": "sv",
    "Rødt": "rodt",
    "Venstre": "v",
    "Senterpartiet": "sp",
    "Miljøpartiet De Grønne": "mdg",
    "Kristelig Folkeparti": "krf",
}

# Exact ListCode -> canonical party ID mapping for PaginatedAnnualContributions
# (partyLevelId=4, "Sentral partiorganisasjon").
CENTRAL_PARTY_CODES = {
    "A": "ap",
    "FRP": "frp",
    "H": "h",
    "SV": "sv",
    "SP": "sp",
    "RØDT": "rodt",
    "MDG": "mdg",
    "KRF": "krf",
    "V": "v",
}

CENTRAL_DONOR_YEARS = ("2024", "2025")
CENTRAL_PARTY_LEVEL_ID = "4"
ALL_LEVEL_PARTY_LEVEL_ID = "-1"
CENTRAL_PARTY_LEVEL_NAME = "Sentral partiorganisasjon"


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


def urlopen_json(req_or_url, *, timeout: int = 60, retries: int = 4, backoff: float = 1.0):
    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            with _ipv4_preferred():
                with urllib.request.urlopen(req_or_url, timeout=timeout) as r:
                    return json.loads(r.read().decode("utf-8"))
        except urllib.error.HTTPError as err:
            if err.code not in (429, 500, 502, 503, 504):
                raise
            last_err = err
        except (urllib.error.URLError, TimeoutError, OSError) as err:
            last_err = err
        if attempt + 1 < retries:
            time.sleep(backoff * (2 ** attempt))
    assert last_err is not None
    raise last_err


def fetch(query: dict) -> dict:
    req = urllib.request.Request(
        API,
        data=json.dumps(query).encode(),
        headers={"Content-Type": "application/json", "User-Agent": "ektevalgomat-finance/1"},
    )
    return urlopen_json(req, timeout=60)


def flatten(js: dict) -> list[dict]:
    """json-stat2 -> one dict per cell, in the order the payload declares."""
    dim_ids = js["id"]
    cats = []
    for dim in dim_ids:
        idx = js["dimension"][dim]["category"]["index"]
        cats.append([code for code, _ in sorted(idx.items(), key=lambda kv: kv[1])])
    rows = []
    import itertools

    for i, combo in enumerate(itertools.product(*cats)):
        rows.append({"cells": dict(zip(dim_ids, combo)), "value": js["value"][i]})
    return rows


def get_json(url: str) -> object:
    return urlopen_json(url, timeout=60)


def post_register_page(
    year: str,
    central_party_list_code: str,
    page_number: int = 1,
    page_size: int = 100,
    party_level_id: str = CENTRAL_PARTY_LEVEL_ID,
) -> dict:
    body = urllib.parse.urlencode(
        {
            "year": str(year),
            "name": "",
            "centralPartyListCode": central_party_list_code,
            "partyLevelId": str(party_level_id),
            "countyId": "-1",
            "municipalityId": "-1",
            "pageNumber": str(page_number),
            "pageSize": str(page_size),
            "columnSort": "-5",
        }
    ).encode("utf-8")
    req = urllib.request.Request(
        f"{REGISTER}/PaginatedAnnualContributions",
        data=body,
        headers={
            "Content-Type": "application/x-www-form-urlencoded",
            "User-Agent": "ektevalgomat-finance/1",
        },
    )
    res = urlopen_json(req, timeout=60)
    if not isinstance(res, dict):
        raise RuntimeError(f"unexpected PaginatedAnnualContributions payload type: {type(res).__name__}")
    return res


def sanitize_donor_entry(entry: dict, *, party_id: str, year: str) -> dict:
    """Keep strictly public statutory donor fields; strip ContributorAddress forever."""
    if not party_id or party_id not in set(PARTIES.values()):
        raise ValueError(f"non-canonical or unknown party_id: {party_id!r}")
    contributor_name = (entry.get("ContributorName") or "").strip()
    if not contributor_name:
        raise ValueError(f"empty ContributorName for party={party_id} year={year}")
    party_name = (entry.get("PartyName") or "").strip()
    party_level = (entry.get("PartyLevel") or "").strip()
    raw_amount = entry.get("Amount")
    if isinstance(raw_amount, bool) or raw_amount is None:
        raise ValueError(f"invalid Amount {raw_amount!r} for {contributor_name}")
    amount = int(raw_amount)
    if amount <= 0:
        raise ValueError(f"non-positive Amount {amount} for {contributor_name}")
    return {
        "contributor_name": contributor_name,
        "party_id": party_id,
        "party_name": party_name,
        "party_level": party_level,
        "amount": amount,
        "year": str(year),
    }


def _fetch_donors_with_post(
    years: tuple[str, ...],
    codes: dict[str, str],
    post_page,
) -> list[dict]:
    donors: list[dict] = []
    for year in years:
        for list_code, party_id in codes.items():
            first = post_page(str(year), list_code, page_number=1, page_size=100)
            entries = list(first.get("PageEntries") or [])
            last_page = int(first.get("LastPageNumber") or 1)
            raw_total = first.get("TotalResults")
            for page in range(2, last_page + 1):
                nxt = post_page(str(year), list_code, page_number=page, page_size=100)
                entries.extend(nxt.get("PageEntries") or [])
            if raw_total is not None and len(entries) != int(raw_total):
                raise RuntimeError(
                    f"paginated donors mismatch for {list_code} {year}: "
                    f"got {len(entries)} entries, TotalResults={int(raw_total)}"
                )
            for entry in entries:
                donors.append(sanitize_donor_entry(entry, party_id=party_id, year=str(year)))
    donors.sort(
        key=lambda d: (
            -int(d["year"]),
            d["party_id"],
            -d["amount"],
            d["contributor_name"],
            d["party_level"],
            d["party_name"],
        )
    )
    return donors


def fetch_central_donors(
    years: tuple[str, ...] = CENTRAL_DONOR_YEARS,
    codes: dict[str, str] = CENTRAL_PARTY_CODES,
    post_page=None,
) -> list[dict]:
    """Fetch statutory central-party contributions (Sentral partiorganisasjon) across all 9 parties."""
    if post_page is None:
        post_page = post_register_page
    return _fetch_donors_with_post(years, codes, post_page)


def fetch_all_level_donors(
    years: tuple[str, ...] = CENTRAL_DONOR_YEARS,
    codes: dict[str, str] = CENTRAL_PARTY_CODES,
    post_page=None,
) -> list[dict]:
    """Fetch statutory contributions across ALL party levels (partyLevelId=-1: central, county, municipal, youth)."""
    if post_page is None:

        def post_all_levels(year: str, list_code: str, page_number: int = 1, page_size: int = 100) -> dict:
            return post_register_page(
                year,
                list_code,
                page_number=page_number,
                page_size=page_size,
                party_level_id=ALL_LEVEL_PARTY_LEVEL_ID,
            )

        post_page = post_all_levels
    return _fetch_donors_with_post(years, codes, post_page)


def build_all_level_summary(all_level_donors: list[dict]) -> list[dict]:
    """Summarize all-level donors per party and year with central vs regional/local split."""
    grouped: dict[tuple[str, str], dict] = {}
    for d in all_level_donors:
        key = (str(d["year"]), d["party_id"])
        rec = grouped.get(key)
        if rec is None:
            rec = {
                "party_id": d["party_id"],
                "year": str(d["year"]),
                "central_total": 0,
                "regional_local_total": 0,
                "all_level_total": 0,
                "central_count": 0,
                "regional_local_count": 0,
                "donor_count": 0,
                "by_level": {},
            }
            grouped[key] = rec
        amt = int(d["amount"])
        lvl = d["party_level"] or "Ukjent"
        if lvl == CENTRAL_PARTY_LEVEL_NAME:
            rec["central_total"] += amt
            rec["central_count"] += 1
        else:
            rec["regional_local_total"] += amt
            rec["regional_local_count"] += 1
        rec["all_level_total"] += amt
        rec["donor_count"] += 1
        lvl_entry = rec["by_level"].setdefault(lvl, {"count": 0, "amount": 0})
        lvl_entry["count"] += 1
        lvl_entry["amount"] += amt

    out = list(grouped.values())
    for rec in out:
        rec["by_level"] = {k: rec["by_level"][k] for k in sorted(rec["by_level"])}
    out.sort(key=lambda r: (-int(r["year"]), r["party_id"]))
    return out


def reconcile_all_level_donors(
    all_level_donors: list[dict],
    parties: list[dict],
    years: tuple[str, ...] = CENTRAL_DONOR_YEARS,
) -> None:
    """Verify all_level_donors sums reconcile exactly with published per-party yearly totals."""
    sums: dict[tuple[str, str], int] = {}
    for d in all_level_donors:
        key = (d["party_id"], str(d["year"]))
        sums[key] = sums.get(key, 0) + int(d["amount"])
    for p in parties:
        pid = p.get("party_id") or ""
        if not pid:
            continue
        by_y = {str(r["year"]): int(r["amount"]) for r in p.get("by_year") or []}
        for yr in years:
            if yr not in by_y:
                continue
            expected = by_y[yr]
            got = sums.get((pid, yr), 0)
            if got != expected:
                raise RuntimeError(
                    f"all_level_donors mismatch for {pid} {yr}: sum={got}, register party total={expected}"
                )


def fetch_register(post_page=None, post_all_level_page=None) -> dict:
    """Per-party and total contributions per year, cross-checked against each other.

    The register publishes both a per-party breakdown and a yearly total. They must
    agree; a difference means one of the two endpoints is filtered differently, and
    storing the disagreement would make every derived share wrong without saying so.
    """
    totals = get_json(f"{REGISTER}/AnnualContributionsTotalPerYear")
    per_party = get_json(f"{REGISTER}/AnnualContributionsTotalPerYearForParties")
    if not totals or not per_party:
        raise RuntimeError("register returned no rows")

    by_year = {int(r["Year"]): int(r["Amount"]) for r in totals}
    parties, sums = [], {}
    for p in per_party:
        rows = [
            {"year": str(r["Year"]), "amount": int(r["Amount"])}
            for r in p.get("AnnualPartyContributions") or []
            if r.get("Amount") is not None
        ]
        for r in rows:
            sums[int(r["year"])] = sums.get(int(r["year"]), 0) + r["amount"]
        parties.append(
            {
                "name": p["PartyName"],
                "list_code": p.get("ListCode"),
                "party_id": REGISTER_PARTIES.get(p["PartyName"], ""),
                "by_year": sorted(rows, key=lambda r: r["year"]),
            }
        )

    mismatched = [
        {"year": str(y), "published": by_year[y], "sum_of_parties": sums.get(y, 0)}
        for y in sorted(by_year)
        if sums.get(y, 0) != by_year[y]
    ]
    if mismatched:
        print(f"register does not reconcile: {mismatched[:3]}", file=sys.stderr)

    missing = sorted(set(REGISTER_PARTIES.values()) - {p["party_id"] for p in parties})
    if missing:
        print(f"scored parties absent from the register: {missing}", file=sys.stderr)

    central_donors = fetch_central_donors(post_page=post_page)
    all_level_donors = fetch_all_level_donors(post_page=post_all_level_page)
    reconcile_all_level_donors(all_level_donors, parties, years=CENTRAL_DONOR_YEARS)
    all_level_summary = build_all_level_summary(all_level_donors)

    return {
        "source": {
            "name": "Statsforvalteren, register over bidrag etter partiloven",
            "api": REGISTER,
            "human_url": REGISTER_HUMAN,
            "retrieved_at": datetime.date.today().isoformat(),
            "unit": "kroner",
            "note": (
                "Statutory contributions above the threshold reported under Partiloven §§ 18–20. "
                "Not the same measure as SSB 11233 A.3 and never added to it. "
                "register.central_donors holds individual statutory contributions to central party "
                "organisations (Sentral partiorganisasjon, partyLevelId=4) for 2024–2025; "
                "register.all_level_donors captures all party levels (partyLevelId=-1: central, "
                "county, municipal, and youth organisations) for 2024–2025. Street addresses "
                "and postal codes are stripped across every level."
            ),
        },
        "totals_by_year": [{"year": str(y), "amount": by_year[y]} for y in sorted(by_year)],
        "parties": sorted(parties, key=lambda p: p["name"]),
        "central_donors": central_donors,
        "all_level_donors": all_level_donors,
        "all_level_summary": all_level_summary,
        "mismatched_years": mismatched,
        "missing_scored_parties": missing,
    }


def main() -> int:
    meta = urlopen_json(API, timeout=60)
    title = meta["title"]

    query = {
        "query": [
            {"code": "PolitParti", "selection": {"filter": "item", "values": list(PARTIES)}},
            {"code": "Regnskapsp", "selection": {"filter": "item", "values": list(POSTS)}},
            {"code": "ContentsCode", "selection": {"filter": "item", "values": ["Partifinans"]}},
            {"code": "Tid", "selection": {"filter": "all", "values": ["*"]}},
        ],
        "response": {"format": "json-stat2"},
    }
    js = fetch(query)
    rows = flatten(js)
    if not rows:
        print("no rows returned: refusing to write an empty index", file=sys.stderr)
        return 2

    years = sorted({r["cells"]["Tid"] for r in rows})
    # party-year -> post -> kroner
    table: dict[tuple[str, str], dict[str, int | None]] = {}
    for r in rows:
        c = r["cells"]
        table.setdefault((c["PolitParti"], c["Tid"]), {})[c["Regnskapsp"]] = r["value"]

    out_rows, missing_cells, unreconciled = [], 0, []
    for code, pid in PARTIES.items():
        for year in years:
            post = table.get((code, year))
            if post is None:
                missing_cells += 1
                continue
            if post.get("A") is None:
                # A party with no published accounts that year. Kept as absent,
                # never as zero: zero income is a claim, no accounts is a gap.
                missing_cells += 1
                continue
            parts = [post.get(k) for k in ("A.1", "A.2", "A.3")]
            if any(p is not None for p in parts):
                s = sum(p or 0 for p in parts)
                # SSB rounds to whole kroner; a residual of a few kroner is
                # rounding, a larger one is a post we are not reading.
                if abs(s - post["A"]) > 10:
                    unreconciled.append((pid, year, post["A"], s))
            subs = [post.get(k) for k in ("A.3.1", "A.3.2", "A.3.3", "A.3.4", "A.3.5")]
            if post.get("A.3") is not None and any(p is not None for p in subs):
                if abs(sum(p or 0 for p in subs) - post["A.3"]) > 10:
                    unreconciled.append((pid, year, f"A.3={post['A.3']}", sum(p or 0 for p in subs)))
            out_rows.append(
                {
                    "party": pid,
                    "year": year,
                    "income": post.get("A"),
                    "public_support": post.get("A.1"),
                    "state_support": post.get("A.1.1"),
                    "own_activity": post.get("A.2"),
                    "contributions": post.get("A.3"),
                    "from_private_persons": post.get("A.3.1"),
                    "from_companies": post.get("A.3.2"),
                    "from_worker_orgs": post.get("A.3.3"),
                    "from_other_orgs": post.get("A.3.4"),
                    "from_uncategorised": post.get("A.3.5"),
                }
            )

    if not out_rows:
        print("every party-year was empty: refusing to write", file=sys.stderr)
        return 2
    if unreconciled:
        print(f"UNRECONCILED rows: {len(unreconciled)}", file=sys.stderr)
        for r in unreconciled[:10]:
            print("   ", r, file=sys.stderr)
        return 1

    doc = {
        "source": {
            "table": "11233",
            "title": title,
            "api": API,
            "human_url": "https://www.ssb.no/statbank/table/11233",
            "retrieved_at": datetime.date.today().isoformat(),
            "unit": "kroner",
            "note": (
                "Annual party accounts as reported to SSB. No field measures anonymous "
                "donations; A.3.5 is a residual for uncategorised givers and must not be "
                "read as an anonymity count."
            ),
        },
        "posts": POSTS,
        "parties": {pid: {"ssb_code": code} for code, pid in PARTIES.items()},
        "years": years,
        "rows": out_rows,
    }
    doc["register"] = fetch_register()
    reg = doc["register"]
    if reg["mismatched_years"] or reg["missing_scored_parties"]:
        print(
            f"register validation failed: {len(reg['mismatched_years'])} unreconciled years, "
            f"{len(reg['missing_scored_parties'])} scored parties missing",
            file=sys.stderr,
        )
        return 1

    _write_json_atomic(OUT, doc)

    print(f"{title}")
    print(f"wrote {OUT}: {len(out_rows)} party-years, {len(years)} years ({years[0]}-{years[-1]})")
    print(f"absent party-years (no published accounts): {missing_cells}")
    # A sanity read on the thing the index exists for: state money, per party.
    latest = years[-1]
    for pid in PARTIES.values():
        r = next((x for x in out_rows if x["party"] == pid and x["year"] == latest), None)
        if r and r["state_support"] is not None:
            print(f"  {pid:5s} {latest}: income {r['income']:>12,}  state {r['state_support']:>11,}")
    print(
        f"register: {len(reg['parties'])} parties, "
        f"{len(reg['totals_by_year'])} years, "
        f"{len(reg['central_donors'])} central-party donors, "
        f"{len(reg['all_level_donors'])} all-level donors, "
        f"{len(reg['mismatched_years'])} unreconciled years, "
        f"{len(reg['missing_scored_parties'])} scored parties missing"
    )
    return 0


def _write_json_atomic(path: pathlib.Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, ensure_ascii=False, indent=1) + "\n"
    for forbidden in ("ContributorAddress", "contributor_address", "PostCode", "post_code"):
        if forbidden in payload:
            raise RuntimeError(f"privacy invariant violated: {forbidden} found in output payload")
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


if __name__ == "__main__":
    sys.exit(main())
