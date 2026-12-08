# /// script
# requires-python = ">=3.11"
# dependencies = []
# ///
"""Build internal/data/budget/rammer-2027.json from verified Stortinget primary sources.

Combines two primary sources for Statsbudsjettet 2027:
1. Innst. 2 S (2026-2027) (Finansinnstillingen — BERIKTIGET, avgitt 2026-11-30),
   Table 3.2: all 22 rammeområder with official Norwegian names, committees,
   Prop. 1 S (2026-2027) baseline, the A/SV(subs.)/Sp/R innstillingsforlik, and
   all 6 single-party alternative budgets (FrP, H, SV, MDG, KrF, V) in tusen kroner.
2. Stortinget Rammevedtak (7 December 2026, sak 200449, votering_id=28829):
   - Forslag nr. 84 (adopted 22 rammeområder in exact kroner)
   - Forslag nr. 76-83 (adopted companion anmodningsvedtak from Ap, SV, Sp, Rødt, MDG)
   - Official vote result (52 FOR - 49 MOT, per-party breakdown)

Every arithmetic invariant is verified to the exact krone before atomic write.
Any mismatch raises VerificationError, exits non-zero, and writes nothing.

Usage:
  uv run tools/analytics/build_budget_frames_2027.py
"""

from __future__ import annotations

import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import hashlib
import html
from html.parser import HTMLParser
import json
import os
import pathlib
import re
import socket
import sys
import time
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT_PATH = ROOT / "internal/data/budget/rammer-2027.json"
CACHE = pathlib.Path.home() / ".cache/ektevalgomat-sources"
UA = "Mozilla/5.0 (ektevalgomat budget-frames-2027; +https://ektevalgomat.no)"

INNST_2S_URL = (
    "https://www.stortinget.no/no/Saker-og-publikasjoner/Publikasjoner/"
    "Innstillinger/Stortinget/2026-2027/inns-202627-002s/?all=true"
)
SAK_ID = 200449
VOTERING_ID = 28829
SAK_URL = f"https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p={SAK_ID}"
VOTERING_URL = (
    f"https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/"
    f"Voteringsoversikt/?p={SAK_ID}&dnid=1"
)
API_VOTERINGER_URL = f"https://data.stortinget.no/eksport/voteringer?sakid={SAK_ID}&format=json"
API_FORSLAG_URL = (
    f"https://data.stortinget.no/eksport/voteringsforslag?voteringid={VOTERING_ID}&format=json"
)
API_RESULTAT_URL = (
    f"https://data.stortinget.no/eksport/voteringsresultat?voteringid={VOTERING_ID}&format=json"
)

# Canonical party IDs across ektevalgomat (NEVER emit "r").
CANONICAL_PARTIES = ("ap", "sv", "sp", "rodt", "mdg", "frp", "h", "krf", "v")
PARTY_MAP = {
    "a": "ap",
    "ap": "ap",
    "arbeiderpartiet": "ap",
    "sv": "sv",
    "sosialistisk venstreparti": "sv",
    "sp": "sp",
    "senterpartiet": "sp",
    "r": "rodt",
    "rødt": "rodt",
    "rodt": "rodt",
    "mdg": "mdg",
    "miljøpartiet de grønne": "mdg",
    "frp": "frp",
    "fremskrittspartiet": "frp",
    "h": "h",
    "høyre": "h",
    "hoyre": "h",
    "krf": "krf",
    "kristelig folkeparti": "krf",
    "v": "v",
    "venstre": "v",
}

PARTY_SHORT_LABEL = {
    "ap": "Ap",
    "sv": "SV",
    "sp": "Sp",
    "rodt": "R",
    "mdg": "MDG",
    "frp": "FrP",
    "h": "H",
    "krf": "KrF",
    "v": "V",
}

# Table 3.2 cell format in tusen kroner: "21 169 123" or "20 910 587 (-258 536)".
CELL_RE = re.compile(r"^(-?[\d ]+)(?:\s*\(([+-]?[\d ]+)\))?$")
FORSLAG_AREA_RE = re.compile(r"^\s*(\d+)\t([^\t]+)\t(-?[\d \u00a0]+)\s*$")
FORSLAG_NR_RE = re.compile(r"^Forslag nr\.\s*(\d+)\s+fra\s+(.+?)\s+på vegne av\s+(.+)$")


class VerificationError(RuntimeError):
    """Raised when any source or arithmetic verification gate fails."""


def canonical_party(raw: str) -> str:
    key = re.sub(r"\s+", " ", raw.strip().lower())
    if key not in PARTY_MAP:
        raise VerificationError(f"unknown party identifier: {raw!r}")
    return PARTY_MAP[key]


def parse_party_list(text: str) -> list[str]:
    """Parse a Norwegian party list like 'Arbeiderpartiet, SV, Sp og Rødt' -> canonical IDs."""
    cleaned = re.sub(r"\([^)]*\)", "", text)
    cleaned = cleaned.rstrip(":").strip()
    parts = re.split(r"\s*,\s*|\s+og\s+", cleaned)
    out: list[str] = []
    for part in parts:
        part = part.strip()
        if not part:
            continue
        pid = canonical_party(part)
        if pid not in out:
            out.append(pid)
    return out


def _prefer_ipv4(results: list[tuple]) -> list[tuple]:
    """Prefer AF_INET (IPv4) results to avoid intermittent IPv6 ENETUNREACH on data.stortinget.no."""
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


def fetch_bytes(url: str, *, retries: int = 4, backoff: float = 1.0, refresh: bool = False) -> bytes:
    """Fetch URL with local SHA-256 cache, IPv4 preference, retries, and atomic cache write."""
    CACHE.mkdir(parents=True, exist_ok=True)
    cache_file = CACHE / hashlib.sha256(url.encode("utf-8")).hexdigest()
    if not refresh and cache_file.exists() and cache_file.stat().st_size > 0:
        return cache_file.read_bytes()

    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": UA})
            with _ipv4_preferred():
                with urllib.request.urlopen(req, timeout=60) as resp:
                    body = resp.read()
            tmp = cache_file.with_suffix(".tmp")
            tmp.write_bytes(body)
            os.replace(tmp, cache_file)
            return body
        except (urllib.error.URLError, TimeoutError, OSError) as err:
            last_err = err
            if attempt + 1 < retries:
                time.sleep(backoff * (2 ** attempt))
    raise VerificationError(f"failed to fetch {url} after {retries} attempts: {last_err}")


class _SimpleTableParser(HTMLParser):
    """Parse top-level HTML <table> elements within a slice into lists of cell rows."""

    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.depth = 0
        self.tables: list[list[list[str]]] = []
        self.rows: list[list[str]] = []
        self.row: list[str] | None = None
        self.cell: list[str] | None = None
        self.span = 1

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag == "table":
            self.depth += 1
            if self.depth == 1:
                self.rows = []
        elif tag == "tr" and self.depth == 1:
            self.row = []
        elif tag in ("td", "th") and self.depth == 1 and self.row is not None:
            self.cell = []
            try:
                self.span = max(1, int(dict(attrs).get("colspan") or 1))
            except ValueError:
                self.span = 1
        elif tag == "br" and self.cell is not None:
            self.cell.append(" ")

    def handle_data(self, data: str) -> None:
        if self.cell is not None:
            self.cell.append(data)

    def handle_endtag(self, tag: str) -> None:
        if tag in ("td", "th") and self.cell is not None and self.row is not None:
            text = re.sub(r"\s+", " ", "".join(self.cell)).strip()
            self.row.append(text)
            self.row.extend([""] * (self.span - 1))
            self.cell = None
            self.span = 1
        elif tag == "tr" and self.row is not None and self.depth == 1:
            if any(c for c in self.row):
                self.rows.append(self.row)
            self.row = None
        elif tag == "table":
            if self.depth == 1:
                self.tables.append(self.rows)
            self.depth = max(0, self.depth - 1)


def _parse_tusen_cell(raw: str) -> tuple[int, int | None]:
    """Parse a Table 3.2 cell (tusen kroner) into (amount_kr, change_kr_or_None)."""
    cleaned = raw.replace("\u00a0", " ").replace("\u2212", "-").strip()
    m = CELL_RE.match(cleaned)
    if not m:
        raise VerificationError(f"unparseable Table 3.2 cell: {raw!r}")
    amt = int(m.group(1).replace(" ", "")) * 1000
    chg = int(m.group(2).replace(" ", "")) * 1000 if m.group(2) is not None else None
    return amt, chg


def _classify_table_3_2_header(header_text: str) -> dict:
    """Map a Table 3.2 column header to structured column metadata."""
    h = re.sub(r"\s+", " ", header_text).strip()
    if h.startswith("Prop. 1 S"):
        return {"key": "prop1s", "kind": "government", "label": "Prop. 1 S (2026–2027)", "header": h}
    if "," in h or " og " in h:
        parties = parse_party_list(h)
        return {
            "key": "forlik",
            "kind": "forlik",
            "label": "Innst. 2 S forlik",
            "header": h,
            "parties": parties,
        }
    pid = canonical_party(h)
    return {
        "key": pid,
        "kind": "party",
        "party": pid,
        "label": PARTY_SHORT_LABEL[pid],
        "header": h,
    }


def parse_table_3_2(html_doc: str) -> dict:
    """Extract Innst. 2 S (2026-2027) Table 3.2 anchored strictly on m3_2-title..m3_3-title."""
    # Anchor on the actual HTML heading tag (not the React hydration JSON copy later in the file).
    m_start = re.search(r"<h2\b[^>]*\bid=[\"']m3_2-title[\"'][^>]*>", html_doc)
    if not m_start:
        raise VerificationError("could not locate <h2 ... id='m3_2-title'> in Innst. 2 S HTML")
    m_end = re.search(r"\bid=[\"']m3_3-title[\"']", html_doc[m_start.end():])
    if not m_end:
        raise VerificationError("could not locate id='m3_3-title' after m3_2-title in Innst. 2 S HTML")
    section_html = html_doc[m_start.start(): m_start.end() + m_end.start()]

    parser = _SimpleTableParser()
    parser.feed(section_html)
    parser.close()
    if len(parser.tables) != 1:
        raise VerificationError(f"expected exactly 1 table in m3_2 section, found {len(parser.tables)}")

    rows = parser.tables[0]
    if len(rows) < 24:
        raise VerificationError(f"expected >=24 rows in Table 3.2, found {len(rows)}")

    header = rows[0]
    if len(header) < 5 or header[1] != "Nr.":
        raise VerificationError(f"unexpected Table 3.2 header: {header!r}")

    col_defs: list[tuple[int, dict]] = []
    for idx in range(3, len(header)):
        col_defs.append((idx, _classify_table_3_2_header(header[idx])))

    areas: list[dict] = []
    current_committee = ""
    sum_row: list[str] | None = None

    for row in rows[1:]:
        if len(row) < len(header):
            raise VerificationError(f"short row in Table 3.2: {row!r}")
        if row[0].strip():
            current_committee = row[0].strip()
        nr_text = row[1].strip()
        name_text = row[2].strip()
        if not nr_text and name_text.startswith("Sum "):
            sum_row = row
            continue
        if not nr_text.isdigit():
            raise VerificationError(f"unexpected non-numeric area row in Table 3.2: {row!r}")
        area_nr = int(nr_text)
        prop1s_kr, prop1s_chg = _parse_tusen_cell(row[3])
        if prop1s_chg not in (None, 0):
            raise VerificationError(f"area {area_nr} Prop. 1 S has unexpected change {prop1s_chg}")

        values: dict[str, dict[str, int]] = {}
        for idx, col in col_defs:
            amt_kr, chg_kr = _parse_tusen_cell(row[idx])
            if col["key"] == "prop1s":
                values["prop1s"] = {"amount_kr": amt_kr, "change_kr": 0}
            else:
                if chg_kr is None:
                    raise VerificationError(
                        f"area {area_nr} column {col['key']} missing parenthesized change in {row[idx]!r}"
                    )
                if chg_kr != amt_kr - prop1s_kr:
                    raise VerificationError(
                        f"area {area_nr} column {col['key']}: change {chg_kr} != {amt_kr} - {prop1s_kr}"
                    )
                values[col["key"]] = {"amount_kr": amt_kr, "change_kr": chg_kr}

        areas.append({
            "area": area_nr,
            "name": name_text,
            "committee": current_committee,
            "prop1s_kr": prop1s_kr,
            "values": values,
        })

    if sum_row is None:
        raise VerificationError("Table 3.2 missing Sum row")

    area_nums = [a["area"] for a in areas]
    if area_nums != list(range(1, 23)):
        raise VerificationError(f"Table 3.2 areas must be 1..22, got {area_nums}")

    sum_prop1s_kr, _ = _parse_tusen_cell(sum_row[3])
    totals_values: dict[str, dict[str, int]] = {}
    for idx, col in col_defs:
        amt_kr, chg_kr = _parse_tusen_cell(sum_row[idx])
        if col["key"] == "prop1s":
            totals_values["prop1s"] = {"amount_kr": amt_kr, "change_kr": 0}
        else:
            if chg_kr is None:
                raise VerificationError(f"Sum row column {col['key']} missing change in {sum_row[idx]!r}")
            if chg_kr != amt_kr - sum_prop1s_kr:
                raise VerificationError(
                    f"Sum row column {col['key']}: change {chg_kr} != {amt_kr} - {sum_prop1s_kr}"
                )
            totals_values[col["key"]] = {"amount_kr": amt_kr, "change_kr": chg_kr}

        # Verify column sum across all 22 areas equals Sum row to the exact krone.
        calc_amt = sum(a["values"][col["key"]]["amount_kr"] for a in areas)
        calc_chg = sum(a["values"][col["key"]]["change_kr"] for a in areas)
        if calc_amt != totals_values[col["key"]]["amount_kr"]:
            raise VerificationError(
                f"Table 3.2 column {col['key']} amount sum {calc_amt} != document sum {totals_values[col['key']]['amount_kr']}"
            )
        if calc_chg != totals_values[col["key"]]["change_kr"]:
            raise VerificationError(
                f"Table 3.2 column {col['key']} change sum {calc_chg} != document sum {totals_values[col['key']]['change_kr']}"
            )

    return {
        "columns": [col for _, col in col_defs],
        "areas": areas,
        "totals": {
            "label": sum_row[2].strip(),
            "prop1s_kr": sum_prop1s_kr,
            "values": totals_values,
        },
    }


def _strip_html(raw: str) -> str:
    return html.unescape(re.sub(r"<[^>]+>", "", raw or "")).strip()


def parse_forslag_84(forslag_payload: dict) -> dict:
    """Extract adopted Forslag nr. 84 (22 rammeområder + Sum row) from voteringsforslag JSON."""
    items = forslag_payload.get("voteringsforslag_liste") or []
    target = None
    for item in items:
        bet = (item.get("forslag_betegnelse") or "").strip()
        if bet.startswith("Forslag nr. 84"):
            target = item
            break
    if target is None:
        raise VerificationError("Forslag nr. 84 not found in voteringsforslag payload")

    betegnelse = (target.get("forslag_betegnelse") or "").strip()
    m_bet = FORSLAG_NR_RE.match(betegnelse)
    proposer = m_bet.group(2).strip() if m_bet else ""
    proposer_parties = parse_party_list(m_bet.group(3)) if m_bet else []

    text = _strip_html(target.get("forslag_tekst") or "")
    areas: dict[int, int] = {}
    doc_total: int | None = None
    for line in text.splitlines():
        m = FORSLAG_AREA_RE.match(line)
        if m:
            nr = int(m.group(1))
            val = int(m.group(3).replace(" ", "").replace("\u00a0", ""))
            if nr in areas:
                raise VerificationError(f"duplicate area {nr} in Forslag nr. 84")
            areas[nr] = val
        elif "Sum før lånetransaksjoner" in line:
            m_sum = re.search(r"(-?[\d \u00a0]+)\s*$", line)
            if not m_sum:
                raise VerificationError(f"unparseable Sum line in Forslag nr. 84: {line!r}")
            doc_total = int(m_sum.group(1).replace(" ", "").replace("\u00a0", ""))

    if sorted(areas.keys()) != list(range(1, 23)):
        raise VerificationError(f"Forslag nr. 84 areas must be 1..22, got {sorted(areas.keys())}")
    if doc_total is None:
        raise VerificationError("Forslag nr. 84 missing Sum row")

    calc_total = sum(areas.values())
    if calc_total != doc_total:
        raise VerificationError(
            f"Forslag nr. 84 sum {calc_total} != document sum {doc_total}"
        )

    return {
        "number": 84,
        "betegnelse": betegnelse,
        "proposer": proposer,
        "proposer_parties": proposer_parties,
        "areas": areas,
        "total_kr": doc_total,
    }


def parse_adopted_proposals(forslag_payload: dict) -> list[dict]:
    """Extract companion adopted Forslag nr. 76-83 from voteringsforslag JSON."""
    items = forslag_payload.get("voteringsforslag_liste") or []
    out: list[dict] = []
    for item in items:
        bet = (item.get("forslag_betegnelse") or "").strip()
        m = FORSLAG_NR_RE.match(bet)
        if not m:
            continue
        nr = int(m.group(1))
        if not (76 <= nr <= 83):
            continue
        proposer = m.group(2).strip()
        parties = parse_party_list(m.group(3))
        text = re.sub(r"\s+", " ", _strip_html(item.get("forslag_tekst") or "")).strip()
        out.append({
            "number": nr,
            "proposer": proposer,
            "parties": parties,
            "betegnelse": bet,
            "text": text,
        })
    out.sort(key=lambda p: p["number"])
    if [p["number"] for p in out] != list(range(76, 84)):
        raise VerificationError(f"expected Forslag 76..83, got {[p['number'] for p in out]}")
    return out


def _parse_stortinget_date(raw: str) -> str:
    """Convert Stortinget '/Date(1796672832167+0100)/' to 'YYYY-MM-DD' in local offset."""
    m = re.match(r"^/Date\((\d+)([+-])(\d{2})(\d{2})\)/$", raw or "")
    if not m:
        return "2026-12-07"
    ms = int(m.group(1))
    sign = 1 if m.group(2) == "+" else -1
    off_min = sign * (int(m.group(3)) * 60 + int(m.group(4)))
    dt = datetime.fromtimestamp(ms / 1000.0, tz=timezone.utc)
    # Apply Stortinget's Oslo offset cleanly.
    from datetime import timedelta

    local_dt = dt.astimezone(timezone(timedelta(minutes=off_min)))
    return local_dt.strftime("%Y-%m-%d")


def parse_vote(voteringer_payload: dict, resultat_payload: dict) -> dict:
    """Verify and aggregate vote 28829 from Stortinget API payloads."""
    vots = voteringer_payload.get("sak_votering_liste") or []
    meta = next((v for v in vots if v.get("votering_id") == VOTERING_ID), None)
    if meta is None:
        raise VerificationError(f"votering_id={VOTERING_ID} not found in sak {SAK_ID}")

    official_for = int(meta["antall_for"])
    official_mot = int(meta["antall_mot"])
    official_abs = int(meta["antall_ikke_tilstede"])
    adopted = bool(meta["vedtatt"])

    counts: dict[str, dict[str, int]] = {}
    for row in resultat_payload.get("voteringsresultat_liste") or []:
        raw_pid = row["representant"]["parti"]["id"]
        pid = canonical_party(raw_pid)
        bucket = counts.setdefault(pid, {"for": 0, "mot": 0, "ikke_tilstede": 0})
        code = int(row["votering"])
        if code == 2:
            bucket["for"] += 1
        elif code == 3:
            bucket["mot"] += 1
        elif code == 1:
            bucket["ikke_tilstede"] += 1
        else:
            raise VerificationError(f"unexpected votering code {code} for party {raw_pid!r}")

    sum_for = sum(v["for"] for v in counts.values())
    sum_mot = sum(v["mot"] for v in counts.values())
    sum_abs = sum(v["ikke_tilstede"] for v in counts.values())
    if sum_for != official_for or sum_mot != official_mot or sum_abs != official_abs:
        raise VerificationError(
            f"vote tally mismatch: summed ({sum_for}F/{sum_mot}M/{sum_abs}A) != "
            f"official ({official_for}F/{official_mot}M/{official_abs}A)"
        )
    if (sum_for, sum_mot) != (52, 49):
        raise VerificationError(f"expected 52 FOR / 49 MOT for vid={VOTERING_ID}, got {sum_for}/{sum_mot}")

    parties_out = []
    for pid in CANONICAL_PARTIES:
        if pid in counts:
            parties_out.append({
                "party": pid,
                "for": counts[pid]["for"],
                "mot": counts[pid]["mot"],
                "ikke_tilstede": counts[pid]["ikke_tilstede"],
            })

    return {
        "sak_id": SAK_ID,
        "votering_id": VOTERING_ID,
        "date": _parse_stortinget_date(meta.get("votering_tid") or ""),
        "adopted": adopted,
        "votering_tema": (meta.get("votering_tema") or "").strip(),
        "for": sum_for,
        "mot": sum_mot,
        "ikke_tilstede": sum_abs,
        "parties": parties_out,
    }


def build_document(
    innst_html: str,
    voteringer_payload: dict,
    forslag_payload: dict,
    resultat_payload: dict,
) -> dict:
    """Parse, merge, and strictly verify all sources into the final JSON document."""
    t32 = parse_table_3_2(innst_html)
    f84 = parse_forslag_84(forslag_payload)
    proposals = parse_adopted_proposals(forslag_payload)
    vote = parse_vote(voteringer_payload, resultat_payload)

    adopted_parties = [p["party"] for p in vote["parties"] if p["for"] > 0]

    # Insert adopted ("vedtatt") right after Prop. 1 S.
    columns: list[dict] = []
    for col in t32["columns"]:
        columns.append(col)
        if col["key"] == "prop1s":
            columns.append({
                "key": "vedtatt",
                "kind": "adopted",
                "label": "Vedtatt 7. des.",
                "header": "Forslag nr. 84",
                "parties": adopted_parties,
            })

    areas: list[dict] = []
    for area_row in t32["areas"]:
        nr = area_row["area"]
        prop1s_kr = area_row["prop1s_kr"]
        vedtatt_kr = f84["areas"][nr]
        vedtatt_chg = vedtatt_kr - prop1s_kr
        merged_values = dict(area_row["values"])
        merged_values["vedtatt"] = {"amount_kr": vedtatt_kr, "change_kr": vedtatt_chg}
        areas.append({
            "area": nr,
            "name": area_row["name"],
            "committee": area_row["committee"],
            "prop1s_kr": prop1s_kr,
            "values": merged_values,
        })

    tot_prop1s_kr = t32["totals"]["prop1s_kr"]
    tot_vedtatt_kr = f84["total_kr"]
    tot_vedtatt_chg = tot_vedtatt_kr - tot_prop1s_kr

    # Re-verify adopted totals across all 22 areas to the exact krone.
    calc_vedtatt_amt = sum(a["values"]["vedtatt"]["amount_kr"] for a in areas)
    calc_vedtatt_chg = sum(a["values"]["vedtatt"]["change_kr"] for a in areas)
    if calc_vedtatt_amt != tot_vedtatt_kr or calc_vedtatt_chg != tot_vedtatt_chg:
        raise VerificationError(
            f"vedtatt total mismatch: ({calc_vedtatt_amt}, {calc_vedtatt_chg}) != "
            f"({tot_vedtatt_kr}, {tot_vedtatt_chg})"
        )

    totals_values = dict(t32["totals"]["values"])
    totals_values["vedtatt"] = {"amount_kr": tot_vedtatt_kr, "change_kr": tot_vedtatt_chg}

    # Final global check: every column in every area + totals satisfies change_kr == amount_kr - prop1s_kr
    # and every party ID is strictly canonical.
    col_keys = [c["key"] for c in columns]
    for col in columns:
        if "party" in col and col["party"] not in CANONICAL_PARTIES:
            raise VerificationError(f"non-canonical party ID in column: {col['party']!r}")
        for pid in col.get("parties", []):
            if pid not in CANONICAL_PARTIES:
                raise VerificationError(f"non-canonical party ID in column parties: {pid!r}")

    for k in col_keys:
        s_amt = 0
        s_chg = 0
        for a in areas:
            v = a["values"][k]
            if v["change_kr"] != v["amount_kr"] - a["prop1s_kr"]:
                raise VerificationError(f"area {a['area']} col {k}: change_kr invariant failed")
            s_amt += v["amount_kr"]
            s_chg += v["change_kr"]
        tv = totals_values[k]
        if s_amt != tv["amount_kr"] or s_chg != tv["change_kr"]:
            raise VerificationError(f"totals mismatch for col {k}")
        if tv["change_kr"] != tv["amount_kr"] - tot_prop1s_kr:
            raise VerificationError(f"totals change_kr invariant failed for col {k}")

    return {
        "year": 2027,
        "session": "2026-2027",
        "unit": "kr",
        "sources": {
            "innst_2s": {
                "document": "Innst. 2 S (2026–2027)",
                "title": "Finansinnstillingen (BERIKTIGET)",
                "date": "2026-11-30",
                "url": INNST_2S_URL,
            },
            "rammevedtak": {
                "sak_id": SAK_ID,
                "votering_id": VOTERING_ID,
                "date": vote["date"],
                "sak_url": SAK_URL,
                "votering_url": VOTERING_URL,
                "forslag_nr": f84["number"],
                "forslag_title": f84["betegnelse"],
                "votering_tema": vote["votering_tema"],
            },
        },
        "vote": vote,
        "adopted_proposals": proposals,
        "columns": columns,
        "areas": areas,
        "totals": {
            "label": t32["totals"]["label"],
            "prop1s_kr": tot_prop1s_kr,
            "values": totals_values,
        },
    }


def atomic_write_json(path: pathlib.Path, doc: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(doc, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    os.replace(tmp, path)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--out", type=pathlib.Path, default=OUT_PATH, help="Output JSON path")
    ap.add_argument("--refresh", action="store_true", help="Ignore cache and re-fetch live sources")
    args = ap.parse_args(argv)

    innst_html = fetch_bytes(INNST_2S_URL, refresh=args.refresh).decode("utf-8", "replace")
    voteringer = json.loads(fetch_bytes(API_VOTERINGER_URL, refresh=args.refresh).decode("utf-8"))
    forslag = json.loads(fetch_bytes(API_FORSLAG_URL, refresh=args.refresh).decode("utf-8"))
    resultat = json.loads(fetch_bytes(API_RESULTAT_URL, refresh=args.refresh).decode("utf-8"))

    doc = build_document(innst_html, voteringer, forslag, resultat)
    atomic_write_json(args.out, doc)

    print(
        f"Wrote {args.out}: {len(doc['areas'])} areas, {len(doc['columns'])} columns, "
        f"vote {doc['vote']['for']}-{doc['vote']['mot']}, "
        f"vedtatt total {doc['totals']['values']['vedtatt']['amount_kr']:,} kr "
        f"({doc['totals']['values']['vedtatt']['change_kr']:+,} kr vs Prop. 1 S)"
    )
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except VerificationError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        raise SystemExit(1)
