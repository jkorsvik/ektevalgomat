#!/usr/bin/env python3
"""Build a per-person index from the Storting verv register PDF.

The register is one dated PDF for the whole Storting, refreshed a few times a
year.  This script parses it once into a machine-readable index so the person
trackers do not each re-parse 3 900 lines.

What is stored: name, party, county, and the text of §2 (board and committee
posts), §3 (self-employed business type), §4 (paid position) plus company names
from §9 (company interests, names only, no share counts or values).

What is never stored: birth dates, addresses, phone, e-mail, health, family,
gifts, travel, debt, property, or any amount in kroner.  Those sections are
counted and dropped.

Usage:
    python3 tools/analytics/build_verv_index.py --pdf /tmp/ekv-register.pdf
"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
OUT = REPO / "internal/data/verv/index.json"
SOURCE_URL = (
    "https://www.stortinget.no/globalassets/pdf/verv-og-okonomiske-interesser/"
    "arkiv_2026-2027/pr-12-desember-2026.pdf"
)
SNAPSHOT_DATE = "2026-12-12"

PARTIES = {"A", "FrP", "H", "KrF", "MDG", "R", "Sp", "SV", "V", "PF", "Uav"}

# § -> short label. Only these are kept.
KEEP = {2: "verv", 3: "naering", 4: "lonnet_stilling", 9: "selskapsinteresse"}
DROP: dict[int | str, str] = {
    5: "tidligere_arbeidsgiver",
    6: "framtidig_arbeidsgiver",
    7: "okonomisk_stotte",
    8: "eiendom",
    "9a": "gjeld",
    10: "utenlandsreiser",
    11: "gaver",
    15: "andre_forhold",
}

HEADER = re.compile(r"^(?P<name>[^§()]{3,80}?) \((?P<party>[A-Za-zÆØÅæøå]{1,6}), (?P<county>[^)]+)\)\s*$")
SECTION = re.compile(r"^§(?P<num>\d{1,2}[a-z]?)\s{2,}(?P<label>[A-Za-zÆØÅæøå. ]{3,40}?)(?:\s{2,}(?P<text>.*))?$")
FOOTER = re.compile(r"^\s*(?:\d+\s+)?Ajourført pr\.\s+\d+\.\s+\w+\s+\d{4}(?:\s+\d+)?\s*$")


def pdf_to_text(pdf: Path) -> str:
    with tempfile.NamedTemporaryFile(suffix=".txt", delete=False) as fh:
        tmp = Path(fh.name)
    subprocess.run(["pdftotext", "-layout", str(pdf), str(tmp)], check=True)
    text = tmp.read_text(encoding="utf-8", errors="replace")
    tmp.unlink(missing_ok=True)
    return text


_NUM = r"\b(?:\d{1,3}(?:[ \t.\n]\d{3})+(?:,\d+)?|\d+(?:[.,]\d+)?)"

# 1. Valuation phrases (Formueverdi, nåverdi, verdi av ...) with amounts/currencies
_VALUATION_RE = re.compile(
    rf"(?i)(?:til\s+(?:en\s+)?)?(?:ca\.?\s*)?"
    rf"(?:Formueverdi|nåverdi|markedsverdi|verdi)\s*(?::|\b(?:av|på))?\s*"
    rf"(?:(?:ca\.?\s*)?(?:NOK|EUR|USD|kr\.?|[$€£])\s*)?{_NUM}(?:\s*[.,]-)?",
)
# Parenthetical share valuation like "(verdsatt av Carta Valuations LLC til 0.04$ per aksje, per 31.12.25)"
_VALUED_PAREN_RE = re.compile(r"(?i)\(\s*verdsatt\b[^)]*\)")
# Currency prefix before amount: "kr 1\n215,72", "ca. kr 65\n000,-", "mer enn kr.\n50.000", "NOK 4 500", "$ 120"
_PREFIX_CURR_RE = re.compile(
    rf"(?i)(?:(?:samlet|tilsammen|til sammen)\s+)?"
    rf"(?:(?:mer|meir|mindre)\s+enn\s+|over\s+|under\s+|på\s+|ca\.?\s+)?"
    rf"(?:\b(?:NOK|EUR|USD)|\bkr\.?|[$€£])\s*{_NUM}(?:\s*[.,]-)?",
)
# Amount followed by currency or ,- / .- : "950.000,-", "50.000 kroner", "0.04$", "215kr", "5000kr", "0,24 kr aksjen"
_SUFFIX_CURR_RE = re.compile(
    rf"(?i)(?:(?:samlet|tilsammen|til sammen)\s+)?"
    rf"(?:(?:mer|meir|mindre)\s+enn\s+|over\s+|under\s+|overstiger\s+|på\s+|fra\s+|til\s+|ca\.?\s+)?"
    rf"{_NUM}(?:\s*[-–]\s*{_NUM})?\s*"
    rf"(?:[.,]-|(?:(?:kr\.?(?!\w)|kroner\b|NOK\b|EUR\b|USD\b)|[$€£])(?:\s*[.,]-)?(?:\s+(?:aksjen|per\s+aksje|pr\.?\s*aksje))?)"
    rf"(?:\s+(?:brutto|netto))?",
)
# Bare monetary threshold / income amounts in §2/§3/§4 without explicit currency word
# (e.g. "mer enn 50.000", "under 50.000", "på 200 000", "mellom 50 000-60 000")
_BARE_MONEY_CONTEXT_RE = re.compile(
    r"(?i)(?:(?:samlet|tilsammen|til sammen)\s+)?"
    r"(?:(?:mer|meir|mindre)\s+enn|over|under|overstiger|mellom|på|"
    r"\b(?:beløp|honorar(?:\s+var)?|lønn|forskudd|godtgjørelse|inntekt)\s*(?::|\bpå)?)\s*"
    r"\b\d{1,3}(?:[\s.]\d{3})+(?:\s*[-–]\s*\d{1,3}(?:[\s.]\d{3})+)?(?:\s+eller\s+mer)?",
)
# Fallback for bare thousands amounts like 50.000 / 200 000 not part of a 9-digit org.nr. or NACE code
_BARE_THOUSANDS_RE = re.compile(
    r"(?<!\d)(?<!\d[\s.])\b[1-9]\d{1,2}(?:[.\s]\d{3})(?![.\s]\d{3})(?!\d)"
)

# 2. Parcel (GNR/BNR) and family annotations
_PARCEL_PAREN_RE = re.compile(r"(?i)\(\s*(?:GNR|BNR|Gnr|Bnr|gårdsnr|bruksnr)\.?\b[^)]*\)")
_PARCEL_INLINE_RE = re.compile(
    r"(?i)\b(?:GNR|BNR|Gnr|Bnr|gårdsnr|bruksnr)\.?\s*[:#]?\s*\d+"
    r"(?:\s*[,/]\s*(?:GNR|BNR|Gnr|Bnr|gårdsnr|bruksnr)\.?\s*[:#]?\s*\d+)*"
)
_FAM_NOUN = (
    r"(?:broren\s+min|søsteren\s+min|faren\s+min|moren\s+min|søske?nbarn\w*|"
    r"mine\s+(?:to\s+)?barn|ektefelle\w*|kona|kone|samboer\w*|sønn\w*|datter\w*|mor|far|bror|søster)\b"
)
_FAMILY_PAREN_RE = re.compile(
    r"(?i)\(\s*[^)]*\b(?:mine\s+(?:\w+\s+)?barn|ektefelle\w*|kona|kone|samboer\w*|"
    r"(?:min|mitt|mine)\b[^)]*\b(?:sønn|datter|mor|far|bror|søster))\b[^)]*\)"
)
_FAMILY_CLAUSE_RE = re.compile(
    rf"(?i),\s*(?:hvor|der)\s+(?:(?:min|mi|mitt|mine)\s+)?{_FAM_NOUN}[^.]*"
)
_FAMILY_PHRASE_RE = re.compile(
    rf"(?i)(?:,\s*)?\b(?:sammen\s+med|som\s+er\s+drifta\s+av|arvet\s+av|for)\s+"
    rf"(?:(?:min|mi|mitt|mine)\s+)?{_FAM_NOUN}(?:\s+[A-ZÆØÅ][a-zæøåA-ZÆØÅ.-]+){{0,4}}"
)
_FAMILY_SENTENCE_RE = re.compile(
    r"(?:^|(?<=[.\n]))\s*(?:(?:Min|Mi|Mitt|Mine)\s+"
    r"(?:ektefelle|kone|kona|sønn|datter|far|fars|mor|mors|bror|søster|søske?nbarn)|"
    r"Øvrige\s+aksjer\b[^.]*\bsøske?nbarn\b)"
    r"(?:[^.]|\bca\.|\.(?=\s*\d))*\.?",
    re.IGNORECASE | re.MULTILINE,
)
_FAMILY_STRAY_RE = re.compile(
    r"(?i)\b(?:(?:min|mi|mitt|mine)\s+)?(?:ektefelle\w*|kona\b|sønn\b|søske?nbarn\w*|"
    r"(?:broren|søsteren|faren|moren)\s+min|mine\s+(?:to\s+)?barn)\b(?:\s+[A-ZÆØÅ][a-zæøåA-ZÆØÅ.-]+){0,3}"
)

# 3. §9 share counts, percentages, and non-company boilerplate
_SEC9_PCT_PAREN_RE = re.compile(
    r"(?i)\(\s*(?:(?:eierandel|eigar|ca\.?|omtrent|mindre\s+enn|mer\s+enn|under|over)\s*:?\s*)*"
    r"\d+(?:[.,]\d+)?\s*(?:%|(?:pst\.?|prosent)\b)\s*(?:eierandel|eigar|av\s+aksjene)?\s*\)"
)
_SEC9_PCT_RE = re.compile(
    r"(?i)(?:(?:ca[.,]?|omtrent|mindre\s+enn|mer\s+enn|under|over)\s+)*"
    r"\d+(?:[.,]\d+)?\s*(?:%|(?:pst\.?|prosent)\b)"
    r"(?:\s+(?:eierandel|aksjeeier|eigar|av\s+aksjene(?:\s+i)?|av\s+selskapets?(?:\s+i)?|av(?=\s+aksjefondet)))?"
)
_SEC9_ANTALL_PAREN_RE = re.compile(rf"(?i)\(\s*(?:Antall|Ant\.?)(?:\s+aksjer)?\s*:?\s*{_NUM}\s*\)")
_SEC9_ANTALL_RE = re.compile(
    rf"(?i)\b(?:Antall|Ant\.?)(?:\s+aksjer)?\s*:?\s*{_NUM}(?:\s+(?:aksj\w+|stk\.?|andeler))?"
)
_SEC9_RATIO_SHARES_RE = re.compile(
    rf"(?i)(?:,\s*)?{_NUM}\s+av\s+{_NUM}\s*(?:mill\.?\s*)?(?:aksjer|aksjar|andeler|stk\.?)?"
)
_SEC9_SHARES_PAREN_RE = re.compile(
    rf"(?i)\(\s*{_NUM}\s*(?:[AB]-?\s*)?(?:pref\.?\s*)?(?:aksjer|aksjar|aksje|akjer|andeler|stk\.?|grunnfondsbevis)\s*\)"
)
_SEC9_SHARES_RE = re.compile(
    rf"(?i)(?:\(\s*{_NUM}\s*\)|{_NUM})\s*(?:[AB]-?\s*)?(?:pref\.?\s*)?"
    rf"(?:aksjer|aksjar|aksje|akjer|andeler|stk\.?|grunnfondsbevis)\b(?:\s*\(\s*EK-Bevis\s*\))?(?:\s+i\b)?"
)
_SEC9_LEADING_COUNT_RE = re.compile(r"(?m)^\s*(?!\d{3}\s+\d{3}\s+\d{3}\b)\d+(?:[\s.]\d{3})*\s+(?=[A-ZÆØÅ])")
_SEC9_EMBEDDED_COUNT_RE = re.compile(r"(?i)\b(eier|og)\s+\d{1,3}(?:[\s.]\d{3})+\s+(?=i\s+[A-ZÆØÅ])")
_SEC9_DASH_VALUE_RE = re.compile(r"(?:\s*[-–]\s*)\d+(?:[ \t]+\d{3})*(?:\s*[-–])?(?=\s|$)")
_SEC9_TRAILING_COUNT_RE = re.compile(
    r"(?<!\d)(?<!\d\s)(?:(?<=\bAS)|(?<=\bASA)|(?<=\bAB)|(?<=\bInc)|(?<=\bLtd)|(?<=\bPLC))\s+(?!(?:19|20)\d{2}\b)\d+\s*$"
    r"|(?<!\d)(?<!\d\s)\s+(?!(?:19|20)\d{2}\b)(?!\d{3}\s+\d{3}\s+\d{3}\b)\d{2,}(?:[ \t]+\d{3})*\s*$",
    re.MULTILINE,
)
_SEC9_BOILERPLATE_RE = [
    re.compile(r"(?i)(?:,\s*)?\bslik\s+at\s+min\s+eierandel\s+er\s*\.?"),
    re.compile(r"(?i)\bSelskapet\s+har\s*,\s*"),
    re.compile(r"(?i)Justert\s+for\s+[^.\n]*?\ber\s+eiersatsen\s*\.?"),
    re.compile(r"(?i)(?:,\s*)?\b(?:som|dette)\s+(?:tilsvarer|utgjør)\b[^.]*?\b(?:aksjer|selskapets?|antall)\b[^.]*\.?"),
    re.compile(r"(?i)\(\s*(?:Eierandel|Andel)\s*:?\s*(?:mindre\s+enn|under|over|ca\.?)?\s*\)"),
    re.compile(r"(?i)\b(?:Total\s+)?(?:Eierandel|Andel)\s*:?(?=\s|$|[.,)])"),
    re.compile(r"(?i)\(\s*[AB]-aksjer[^)]*\)"),
    re.compile(r"(?i)\bAksjetype\s*:\s*[AB]-aksjer\b"),
    re.compile(r"(?i)\s*[-–]?\s*\bpref\.?\s*aksjer\b"),
    re.compile(r"(?i)^\s*(?:Utenlandske\s+)?Aksjer(?:\s+i)?\s*:?\s*$", re.MULTILINE),
    re.compile(r"(?i)\b(?:Eier\s+privat|Selskapet\s+eier(?:\s+videre)?|som\s+eier)\s+aksjer\s+i\s*:?"),
    re.compile(r"(?i)\b(?:eier\s+(?:selskapet\s+)?aksjer\s+i|investerer\s+i\s+aksjer\s+og\s+andre\s+verdipapirer)\b"),
    re.compile(r"(?i)\baksjer\b(?:\s+i)?\s*:?"),
    re.compile(r"(?i)\bsalg\s+av\s+følgende\s+aksjer\b"),
    re.compile(r"(?i)\bpå\s+under\s+en\s+prosent\b"),
    re.compile(r"(?i)\b(?:Jeg\s+eier|Eier|Jeg\s+har|En\s+eierandel)\s+(?:av\s+aksjene\s+)?i\b"),
    re.compile(r"(?i)\bsom\s+igjen\s+eier\s+av\b"),
    re.compile(r"(?i)(?:^|(?<=\.\s))av\s+aksjene\s+i\b", re.MULTILINE),
    re.compile(r"(?i)(?:^|(?<=\.\s))\b(?:Aksjer|Aksje|Askjer)\s+i\s+(?=[A-ZÆØÅ])", re.MULTILINE),
    re.compile(r"^\s*i\s+(?=[A-ZÆØÅ])", re.MULTILINE),
    re.compile(r"(?<=\.\s)i\s+(?=[A-ZÆØÅ])"),
    re.compile(r"(?im)^\s*Bossekopveien\s+51\s*$"),
    re.compile(r"(?im)^\s*9513\s+Alta\s*$"),
    re.compile(r"(?im)^\s*Jeg\s+eier\s+(?:i\s+)?selskapet\b[^.\n]*\.?\s*$"),
]


def _strip_bare_thousands_outside_orgnr_and_nace(text: str) -> str:
    """Strip bare formatted amounts like 50.000 / 200 000 while keeping 9-digit orgnr and NACE codes."""
    def _repl(m: re.Match[str]) -> str:
        val = m.group(0)
        start, end = m.span()
        before = text[max(0, start - 20):start]
        after = text[end:min(len(text), end + 20)]
        # Preserve 9-digit org.nr. or NACE industry codes (e.g. 02.100, 79.121)
        if re.search(r"(?i)org\.?\s*nr\.?\s*:?\s*$", before):
            return val
        if re.match(r"^\d{2}\.\d{3}$", val) and (val.startswith("0") or re.match(r"^\s+[A-ZÆØÅ]", after)):
            return val
        return ""

    return _BARE_THOUSANDS_RE.sub(_repl, text)


def _tidy_sanitized_text(text: str) -> str:
    # Remove empty/punctuation-only parentheses left after stripping inner values
    text = re.sub(r"\(\s*(?:[,;:.–-]\s*)*\)", "", text)
    lines: list[str] = []
    for raw_line in text.splitlines():
        line = re.sub(r"[ \t]+", " ", raw_line).strip()
        # Collapse punctuation stranded by redactions while keeping legitimate trailing commas/hyphens
        line = re.sub(r"\(\s+", "(", line)
        line = re.sub(r"\s+\)", ")", line)
        line = re.sub(r"\s+([,.;:])", r"\1", line)
        line = re.sub(r"([.:;!?])\s*[-–]?\s*,", r"\1", line)
        line = re.sub(r",\s*([.;!?])", r"\1", line)
        line = re.sub(r"\.\s*\.", ".", line)
        line = re.sub(r",\s*,+", ",", line)
        line = re.sub(r"\(\s*(?:[,;:.–-]\s*)*\)", "", line).strip()
        line = re.sub(r"\s+[-–]\s*$", "", line).strip()
        line = re.sub(r"^\s*[,;+.]\s*", "", line).strip()
        if line in {".", ",", "-", "–", "+", ":"} or not line:
            continue
        lines.append(line)
    out = "\n".join(lines)
    # Clean trailing dangling comma or dash at the very end of a sanitized block
    out = re.sub(r"[,+]\s*$", "", out).strip()
    return out


def _truncate_clean(text: str, limit: int = 1200) -> str:
    if len(text) <= limit:
        return text
    cut = text[:limit]
    last_nl = cut.rfind("\n")
    if last_nl >= limit // 2:
        return cut[:last_nl].rstrip()
    last_sp = cut.rfind(" ")
    if last_sp >= limit // 2:
        return cut[:last_sp].rstrip()
    return cut.rstrip()


def sanitize_verv_text(kind: str, text: str) -> str:
    """Strip monetary amounts, share counts/percentages (§9), and family/parcel details."""
    s = text

    # 1. Strip explicit valuations & currencies across all kept sections
    s = _VALUED_PAREN_RE.sub("", s)
    s = _VALUATION_RE.sub("", s)
    s = _PREFIX_CURR_RE.sub("", s)
    s = _SUFFIX_CURR_RE.sub("", s)
    s = _BARE_MONEY_CONTEXT_RE.sub("", s)

    # 2. Strip GNR/BNR parcel numbers and personal family annotations across all kept sections
    s = _PARCEL_PAREN_RE.sub("", s)
    s = _PARCEL_INLINE_RE.sub("", s)
    s = _FAMILY_PAREN_RE.sub("", s)
    s = _FAMILY_CLAUSE_RE.sub("", s)
    s = _FAMILY_PHRASE_RE.sub("", s)
    s = _FAMILY_SENTENCE_RE.sub("", s)
    s = _FAMILY_STRAY_RE.sub("", s)

    # 3. For selskapsinteresse (§9), strip share counts, percentages, and related boilerplate
    #    BEFORE stripping bare thousands so share phrases ("90 000 aksjer") are removed as units.
    if kind == "selskapsinteresse":
        s = _SEC9_PCT_PAREN_RE.sub("", s)
        s = _SEC9_PCT_RE.sub("", s)
        s = _SEC9_ANTALL_PAREN_RE.sub("", s)
        s = _SEC9_ANTALL_RE.sub("", s)
        s = _SEC9_RATIO_SHARES_RE.sub("", s)
        s = _SEC9_SHARES_PAREN_RE.sub("", s)
        s = _SEC9_SHARES_RE.sub("", s)
        s = _SEC9_EMBEDDED_COUNT_RE.sub(r"\1 ", s)
        s = _SEC9_DASH_VALUE_RE.sub("", s)
        for pat in _SEC9_BOILERPLATE_RE:
            s = pat.sub("", s)
        s = _SEC9_LEADING_COUNT_RE.sub("", s)
        s = _SEC9_TRAILING_COUNT_RE.sub("", s)
        s = _SEC9_PCT_PAREN_RE.sub("", s)
        # Clean dangling ":" after company names (e.g. "Lildog AS:")
        s = re.sub(r"(?m)\b(AS|ASA|SA|BA|AB|Inc|Ltd|PLC)\s*:\s*$", r"\1", s)
        s = re.sub(r"(?m)^Nordic Semiconductor:\s*$", "Nordic Semiconductor", s)

    # 4. Catch any remaining bare formatted thousands amounts (e.g. "50.000", "200 000")
    s = _strip_bare_thousands_outside_orgnr_and_nace(s)

    return _tidy_sanitized_text(s)


def clean(chunks: list[str]) -> str:
    """Join continuation lines but keep the line breaks: one line is often one post."""
    out = []
    for c in chunks:
        s = re.sub(r"\s{2,}", " ", c.strip())
        if s:
            out.append(s)
    return "\n".join(out)


def parse(text: str):
    people = []
    cur = None
    sec: int | str | None = None
    buf: list[str] = []
    dropped: dict[str, int] = {}

    def flush():
        nonlocal sec, buf
        if cur is None or sec is None:
            buf, sec = [], None
            return
        body = clean(buf)
        if not body or body.replace("\n", " ") in {"-", "Ingen", "Har ingen registreringspliktige interesser"}:
            buf, sec = [], None
            return
        if sec in KEEP:
            kind = KEEP[sec]
            sanitized = _truncate_clean(sanitize_verv_text(kind, body))
            if sanitized:
                cur["roles"].append({"section": sec, "kind": kind, "text": sanitized})
        elif sec in DROP:
            dropped[DROP[sec]] = dropped.get(DROP[sec], 0) + 1
        buf, sec = [], None

    for raw in text.splitlines():
        line = raw.rstrip()
        if not line.strip() or FOOTER.match(line):
            continue
        m = HEADER.match(line.strip())
        if m and m.group("party") in PARTIES:
            flush()
            cur = {
                "name": m.group("name").strip(),
                "party": m.group("party"),
                "county": m.group("county").strip(),
                "roles": [],
            }
            people.append(cur)
            continue
        s = SECTION.match(line)
        if s:
            flush()
            raw_sec = s.group("num")
            sec = int(raw_sec) if raw_sec.isdigit() else raw_sec
            if s.group("text"):
                buf.append(s.group("text"))
            continue
        # continuation line of the current section
        if sec is not None and line.startswith("   "):
            buf.append(line)
    flush()
    return people, dropped


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf", type=Path, required=True)
    ap.add_argument("--out", type=Path, default=OUT)
    ap.add_argument("--source-url", default=SOURCE_URL, help="register PDF source URL")
    ap.add_argument("--snapshot-date", default=SNAPSHOT_DATE, help="register snapshot date (YYYY-MM-DD)")
    ap.add_argument("--check", action="store_true", help="verify the existing index only")
    args = ap.parse_args()

    dt.date.fromisoformat(args.snapshot_date)

    if args.check:
        if not args.out.exists():
            print(f"FAIL: {args.out} does not exist")
            return 1
        data = json.loads(args.out.read_text())
        n = len(data["people"])
        with_roles = sum(1 for p in data["people"] if p["roles"])
        print(f"index: {n} people, {with_roles} with roles, snapshot {data['snapshot_date']}")
        ok = n >= 150 and with_roles >= 80
        print("PASS" if ok else "FAIL: index is thinner than expected")
        return 0 if ok else 1

    text = pdf_to_text(args.pdf)
    people, dropped = parse(text)

    people.sort(key=lambda p: p["name"])
    names = [p["name"] for p in people]
    dupes = sorted({n for n in names if names.count(n) > 1})

    payload = {
        "generated_at": dt.datetime.now(dt.timezone.utc).replace(microsecond=0).isoformat(),
        "snapshot_date": args.snapshot_date,
        "source_url": args.source_url,
        "source_sha256": hashlib.sha256(args.pdf.read_bytes()).hexdigest(),
        "not_stored": sorted(DROP.values()),
        "retained_note": (
            "Section text is the register's own wording. Section 9 keeps company "
            "names only; share counts and kroner amounts are stripped. Compensation "
            "percentages in section 2 describe the office, not the person's wealth."
        ),
        "counts": {
            "people": len(people),
            "with_roles": sum(1 for p in people if p["roles"]),
            "roles": sum(len(p["roles"]) for p in people),
            "dropped_sections": dropped,
        },
        "people": people,
    }
    c = payload["counts"]
    print(f"people {c['people']}  with roles {c['with_roles']}  roles {c['roles']}")
    print(f"dropped sections: {c['dropped_sections'] or 'none'}")
    if dupes:
        print(f"WARN duplicate names ({len(dupes)}): {', '.join(dupes[:5])}")

    if c["people"] < 150:
        print(f"FAIL: only {c['people']} people parsed; expected 169 representatives")
        return 1
    if c["with_roles"] < 80:
        print(f"FAIL: only {c['with_roles']} with roles; the parser is probably misaligned")
        return 1

    _write_json_atomic(args.out, payload)
    print(f"wrote {args.out}")
    print("PASS")
    return 0


def _write_json_atomic(path: Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp = Path(tmp_name)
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
