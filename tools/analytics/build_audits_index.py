#!/usr/bin/env python3
"""Build the Riksrevisjonen index: what the state's auditor published, and when.

Sources:
  1. https://www.riksrevisjonen.no/rapporter/ (the auditor's ten most recent
     reports, with publication date, title, summary, and categories).
  2. https://data.stortinget.no/eksport/saker?sesjonid=2026-2027&format=json
     (Stortinget's open-data `Dokument 3:` audit cases for the 2026-2027 session,
     deduplicated against the Riksrevisjonen listing so older 2026 reports that
     rolled off the 10-item page remain visible with valid Stortinget URLs).

What is collectable, and what is not, is recorded rather than glossed:
riksrevisjonen.no/sitemap.xml answers 404, /robots.txt 403, and /rapporter/?page=2
returns the same ten reports as page one, so the full Riksrevisjonen historical
archive cannot be enumerated by URL.
"""

from __future__ import annotations

from contextlib import contextmanager
import datetime
import html as htmllib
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
PAGE = "https://www.riksrevisjonen.no/rapporter/"
SESSION = "2026-2027"
SAKER_URL = f"https://data.stortinget.no/eksport/saker?sesjonid={SESSION}&format=json"
STORTINGET_SAK_URL = "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p={}"
OUT = ROOT / "internal/data/audits/index.json"

LIMITS = [
    "/sitemap.xml -> 404",
    "/sitemap_index.xml -> 404",
    "/robots.txt -> 403",
    "/rapporter/?page=2 -> same 10 reports as page 1",
]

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


def fetch_text(
    url: str,
    *,
    retries: int = 5,
    backoff: float = 1.5,
    timeout: int = 25,
) -> str:
    """GET UTF-8 text with IPv4-preferred socket resolution and transient retries."""
    last_err: Exception | None = None
    for attempt in range(retries):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": "ektevalgomat-audits/1"})
            with _ipv4_preferred():
                with urllib.request.urlopen(req, timeout=timeout) as r:
                    return r.read().decode("utf-8", errors="replace")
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


def text(fragment: str) -> str:
    return re.sub(r"\s+", " ", htmllib.unescape(re.sub(r"<[^>]+>", " ", fragment))).strip()


def parse_stortinget_date(raw: str | None) -> str:
    """Convert Stortinget '/Date(ms+offset)/' to 'YYYY-MM-DD' in the stated offset."""
    if not raw:
        return ""
    m = _DATE_RE.search(str(raw))
    if not m:
        return ""
    ms = int(m.group(1))
    off = m.group(2) or "+0000"
    delta = datetime.timedelta(hours=int(off[1:3]), minutes=int(off[3:5])) * (
        1 if off[0] == "+" else -1
    )
    return datetime.datetime.fromtimestamp(ms / 1000.0, datetime.timezone(delta)).date().isoformat()


def _audit_dedup_key(title: str) -> str:
    s = htmllib.unescape(title).lower()
    s = re.sub(r"\s+", " ", s).strip()
    for prefix in (
        "riksrevisjonens undersøkelse av ",
        "riksrevisjonen si undersøking av ",
        "riksrevisjonens ",
        "riksrevisjonen si ",
    ):
        if s.startswith(prefix):
            s = s[len(prefix):]
            break
    s = re.sub(r"\s+som er behandlet av stortinget$", "", s)
    s = re.sub(r"\s+\d{4}$", "", s)
    s = s.replace("årlige ", "årlig ")
    s = re.sub(r"[^\w\s]", " ", s)
    return re.sub(r"\s+", " ", s).strip()


def parse_riksrevisjonen_reports(page: str) -> list[dict]:
    """Parse the Riksrevisjonen listing HTML into report dicts."""
    reports: list[dict] = []
    token = re.compile(r'href="(/rapporter-mappe/[^"]+)"|<article.*?</article>', re.S | re.I)
    last_url = None
    for m in token.finditer(page):
        if m.group(1):
            last_url = m.group(1)
            continue
        art = m.group(0)
        if not last_url:
            continue
        d = re.search(r'<time[^>]+datetime="(\d{2})\.(\d{2})\.(\d{4})"', art)
        if not d:
            d = re.search(r"Offentliggjort\s+(\d{2})\.(\d{2})\.(\d{4})", text(art))
        if not d:
            raise ValueError(f"no publication date for {last_url}")
        day, month, year = d.groups()
        published = f"{year}-{month}-{day}"
        h2 = re.search(r"<h2[^>]*>(.*?)</h2>", art, re.S | re.I)
        title = text(h2.group(1)) if h2 else ""
        if not title:
            raise ValueError(f"no heading for {last_url}")
        para = re.search(r"<blockquote.*?<p[^>]*>(.*?)</p>", art, re.S | re.I)
        summary = text(para.group(1))[:400] if para else ""
        cats = re.search(r'rr-search-result-meta[^>]*>(.*?)</div>', art, re.S | re.I)
        categories = (
            [c.strip().rstrip("·").strip() for c in text(cats.group(1)).split("/") if c.strip().rstrip("·").strip()]
            if cats
            else []
        )
        session = re.search(r"/rapporter-mappe/(no-\d{4}-\d{4})/", last_url)
        reports.append(
            {
                "url": "https://www.riksrevisjonen.no" + last_url,
                "session": session.group(1) if session else "",
                "published": published,
                "title": title,
                "summary": summary,
                "categories": categories,
            }
        )
        last_url = None

    if len(reports) < 5:
        raise ValueError(f"only {len(reports)} reports parsed from Riksrevisjonen: refusing to write")
    return reports


def parse_stortinget_doc3_reports(saker_payload: dict, *, session: str = SESSION) -> list[dict]:
    """Extract Dokument 3 audit cases from a Stortinget saker?sesjonid= payload."""
    saker = saker_payload.get("saker_liste") or []
    out: list[dict] = []
    for s in saker:
        ref = str(s.get("henvisning") or "").strip()
        if "Dokument 3:" not in ref:
            continue
        sid = str(s.get("id") or "").strip()
        if not sid:
            continue
        published = parse_stortinget_date(s.get("sist_oppdatert_dato"))
        if not published:
            continue
        title = re.sub(r"\s+", " ", htmllib.unescape(str(s.get("korttittel") or s.get("tittel") or ""))).strip()
        if not title:
            continue
        komite = s.get("komite") or {}
        committee_name = str(komite.get("navn") or "").strip()
        subjects = [str(e.get("navn") or "").strip() for e in (s.get("emne_liste") or []) if str(e.get("navn") or "").strip()]
        categories: list[str] = []
        for cat in ([committee_name] if committee_name else []) + subjects:
            if cat and cat not in categories:
                categories.append(cat)
        summary = f"{ref} — {committee_name}" if committee_name else ref
        out.append(
            {
                "url": STORTINGET_SAK_URL.format(sid),
                "session": f"no-{session}",
                "published": published,
                "title": title,
                "summary": summary[:400],
                "categories": categories,
            }
        )
    return out


def build_audits_doc(
    rr_html: str,
    saker_payload: dict,
    *,
    session: str = SESSION,
    retrieved_at: str | None = None,
) -> dict:
    rr_reports = parse_riksrevisjonen_reports(rr_html)
    doc3_reports = parse_stortinget_doc3_reports(saker_payload, session=session)

    rr_keys = {_audit_dedup_key(r["title"]) for r in rr_reports}
    merged = list(rr_reports)
    seen_urls = {r["url"] for r in merged}
    if len(seen_urls) != len(merged):
        raise ValueError("duplicate Riksrevisjonen report URL")

    for r in doc3_reports:
        if r["url"] in seen_urls:
            continue
        if _audit_dedup_key(r["title"]) in rr_keys:
            continue
        seen_urls.add(r["url"])
        merged.append(r)

    merged.sort(key=lambda r: (r["published"], r["url"]), reverse=True)

    return {
        "source": {
            "name": "Riksrevisjonen og Stortinget (Dokument 3)",
            "url": PAGE,
            "retrieved_at": retrieved_at or datetime.date.today().isoformat(),
            "note": (
                "The listing page's ten most recent reports from riksrevisjonen.no merged with "
                f"Stortinget's {session} Dokument 3 audit cases (deduplicated by report title). "
                "This is not the whole archive: riksrevisjonen.no exposes no sitemap and no working "
                "pagination, so older reports outside the current Stortinget session cannot be "
                "enumerated; the limit is recorded under not_collectable rather than left for a reader to discover."
            ),
        },
        "reports": merged,
        "not_collectable": {
            "archive": {
                "reason": (
                    "Older Riksrevisjonen reports cannot be enumerated by URL from the public "
                    "site: no sitemap, robots.txt refuses, and the page parameter is ignored."
                ),
                "attempts": LIMITS,
            }
        },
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
    rr_html = fetch_text(PAGE)
    saker_payload = json.loads(fetch_text(SAKER_URL))
    doc = build_audits_doc(rr_html, saker_payload, session=SESSION)
    _write_json_atomic(OUT, doc)

    reports = doc["reports"]
    print(f"wrote {OUT}: {len(reports)} reports, {reports[0]['published']} to {reports[-1]['published']}")
    for r in reports[:5]:
        print(f"  {r['published']}  {r['title'][:70]}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
