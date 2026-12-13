#!/usr/bin/env python3
# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Symmetrical 9-party press-room, government & Stortinget floor-speech harvester.

Monitors official public press rooms across ALL 9 Norwegian parliamentary parties
(ap, frp, h, krf, mdg, rodt, sp, sv, v — never "r"), regjeringen.no, and
Stortinget plenary transcripts/saker. Archives exact verbatim pre-vote snapshots
with SHA-256 integrity, matches leads against all 60 statements + topics.yaml,
and cross-matches matched leads against internal/data/votes/index.json.

Staging-only discipline (matching tools/harvester/harvest.py):
  - NEVER writes into internal/data/content/ (enforced by a hard path guard).
  - Writes staged Markdown reports, immutable SHA-256 snapshots, and TODO YAML
    evidence skeletons strictly under --out-dir (default:
    tools/harvester/reports/<date>/, which is gitignored).

Usage:
  python3 tools/harvester/harvest_press.py --dry-run
  uv run tools/harvester/harvest_press.py --party rodt --limit 20
"""

from __future__ import annotations

import argparse
import datetime
import email.utils
import hashlib
import html
import http.client
import json
import os
import re
import socket
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from dataclasses import dataclass
from html.parser import HTMLParser
from pathlib import Path
from typing import Any

import yaml

# ---------------------------------------------------------------------------
# Paths & canonical domain constants
# ---------------------------------------------------------------------------

HARVESTER_DIR = Path(__file__).resolve().parent
REPO_ROOT = HARVESTER_DIR.parents[1]
CONTENT_ROOT = REPO_ROOT / "internal/data/content"
DEFAULT_SOURCES_FILE = HARVESTER_DIR / "sources.yaml"
DEFAULT_TOPICS_FILE = HARVESTER_DIR / "topics.yaml"
DEFAULT_STATEMENTS_DIR = CONTENT_ROOT / "statements"
DEFAULT_EVIDENCE_DIR = CONTENT_ROOT / "evidence"
DEFAULT_VOTES_INDEX = REPO_ROOT / "internal/data/votes/index.json"
REPORTS_DIR = HARVESTER_DIR / "reports"

CANONICAL_PARTY_IDS: frozenset[str] = frozenset(
    {"ap", "frp", "h", "krf", "mdg", "rodt", "sp", "sv", "v"}
)
VALID_STORTINGET_PARTY_CODES: frozenset[str] = frozenset(
    {"A", "FrP", "H", "KrF", "MDG", "R", "Sp", "SV", "V"}
)
VALID_SOURCE_KINDS: frozenset[str] = frozenset(
    {"rss", "atom", "html", "stortinget_json", "wp_json"}
)
VALID_EVIDENCE_TYPES: frozenset[str] = frozenset(
    {"pressemelding", "plenumsinnlegg", "uttalelse"}
)
VALID_SOURCE_TIERS: frozenset[str] = frozenset({"C"})
RETRYABLE_HTTP_CODES: frozenset[int] = frozenset({429, 500, 502, 503, 504})

USER_AGENT = "ektevalgomat-press-harvester/0.1 (+https://github.com/jkorsvik/ektevalgomat)"

# Norwegian generic words that must not become standalone single-word keywords.
_NORWEGIAN_STOPWORDS: frozenset[str] = frozenset(
    {
        "aktivitet",
        "aktivt",
        "alene",
        "alle",
        "andre",
        "anonym",
        "anonyme",
        "arbeid",
        "avvikle",
        "avvikling",
        "bedre",
        "beholde",
        "betaler",
        "bevilgninger",
        "bruke",
        "bør",
        "dagens",
        "dette",
        "egen",
        "egne",
        "eksisterende",
        "eller",
        "etter",
        "eventuell",
        "eventuelt",
        "fast",
        "felles",
        "finansiering",
        "fjernes",
        "flere",
        "forby",
        "forslag",
        "fortsatt",
        "fortsette",
        "fremfor",
        "frivillige",
        "fullfinansiere",
        "fullfinansierer",
        "fullt",
        "generelt",
        "gradvis",
        "gratis",
        "hurtig",
        "høy",
        "høye",
        "ikke",
        "individuell",
        "informere",
        "innen",
        "innføring",
        "innsats",
        "internasjonalt",
        "kan",
        "kartlegge",
        "kommersiell",
        "kommersielle",
        "kommunale",
        "kompetanseheving",
        "kontroll",
        "kostnad",
        "kostnaden",
        "krav",
        "lempes",
        "lovfeste",
        "lovfestet",
        "lovfesting",
        "lukket",
        "med",
        "mer",
        "mindre",
        "modell",
        "mot",
        "myndighetenes",
        "målrettet",
        "nasjonal",
        "nasjonalt",
        "norge",
        "norsk",
        "norske",
        "nye",
        "nytt",
        "offentlig",
        "offentlige",
        "over",
        "politisk",
        "politikere",
        "profesjonell",
        "program",
        "rapport",
        "rask",
        "regjeringen",
        "registrert",
        "regulere",
        "reguleres",
        "rett",
        "sak",
        "saker",
        "samlet",
        "sektor",
        "selv",
        "senere",
        "senkes",
        "skal",
        "skatt",
        "skatten",
        "skjerpede",
        "skriftlig",
        "slik",
        "som",
        "stans",
        "start",
        "staten",
        "statlig",
        "sterkere",
        "stopp",
        "store",
        "stortinget",
        "strategi",
        "strenge",
        "strengere",
        "struktur",
        "styring",
        "større",
        "system",
        "systematisk",
        "særskilt",
        "teller",
        "tidsfrist",
        "til",
        "tillate",
        "tilstrekkelig",
        "trappes",
        "uavhengig",
        "ubetinget",
        "under",
        "utbygging",
        "utenfor",
        "utrede",
        "utredning",
        "ved",
        "velger",
        "videreføre",
        "vil",
        "være",
        "økt",
    }
)

# Common Norwegian political spelling variants where official statements and
# press rooms use closely related compound spellings.
_DOMAIN_SYNONYMS: dict[str, tuple[str, ...]] = {
    "utflytterskatt": ("utflyttingsskatt", "exitskatt"),
    "utflytterskatten": ("utflytterskatt", "utflyttingsskatt", "exitskatt"),
    "kjernekraft": ("atomkraft",),
    "krafteksport": ("strømeksport", "utenlandskabler"),
    "krafteksporten": ("krafteksport", "strømeksport"),
    "lobbyregister": ("lobbyvirksomhet",),
    "formuesskatt": ("formueskatt",),
    "formuesskatten": ("formuesskatt", "formueskatt"),
    "stroempris": ("strømpris", "makspris strøm"),
    "dorterskeltjeneste": ("dørterskeltjeneste",),
    "nodnett": ("nødnett",),
    "bredbandsstotte": ("bredbåndsstøtte",),
    "saakorn": ("såkorn",),
    "apen": ("åpen kildekode",),
    "arv": ("arveavgift", "arveskatt"),
    "arveavgift": ("arveskatt",),
    "arveskatt": ("arveavgift",),
    "ki": ("kunstig intelligens",),
}

# ---------------------------------------------------------------------------
# Data models
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class Source:
    id: str
    party_id: str
    name: str
    kind: str
    url: str
    evidence_type: str
    source_tier: str
    stortinget_party_code: str = ""


@dataclass(frozen=True)
class PressItem:
    source_id: str
    party_id: str
    title: str
    url: str
    published_at: str
    summary: str
    verbatim_text: str
    evidence_type: str
    source_tier: str


@dataclass(frozen=True)
class MatchedLead:
    item: PressItem
    statement_id: str
    matched_keywords: tuple[str, ...]


@dataclass(frozen=True)
class SnapshotRecord:
    path: Path
    sha256: str
    created: bool
    url: str
    fetched_at: str


@dataclass(frozen=True)
class VoteCrossMatch:
    lead: MatchedLead
    votering_id: int
    vote_date: str
    party_side: str
    forslag_excerpt: str
    match_reason: str


# ---------------------------------------------------------------------------
# IPv4-first HTTP opener with polite rate limiting & exponential backoff
# (mirrors tools/analytics/build_vote_index.py)
# ---------------------------------------------------------------------------

_GATE = threading.Lock()
_NEXT_SLOT = [0.0]
MIN_INTERVAL = 0.5


def wait_for_slot() -> None:
    with _GATE:
        now = time.monotonic()
        slot = max(now, _NEXT_SLOT[0])
        _NEXT_SLOT[0] = slot + MIN_INTERVAL
    delay = slot - time.monotonic()
    if delay > 0:
        time.sleep(delay)


def _create_connection_ipv4_first(
    address: tuple[str, int],
    timeout: float | None = socket._GLOBAL_DEFAULT_TIMEOUT,
    source_address: tuple[str, int] | None = None,
) -> socket.socket:
    """Prefer IPv4 (AF_INET) before falling back to IPv6 (AF_INET6)."""
    host, port = address
    last_err: OSError | None = None
    for family in (socket.AF_INET, socket.AF_INET6):
        try:
            infos = socket.getaddrinfo(host, port, family, socket.SOCK_STREAM)
        except socket.gaierror as err:
            last_err = err
            continue
        for af, socktype, proto, _, sa in infos:
            sock = None
            try:
                sock = socket.socket(af, socktype, proto)
                if timeout is not socket._GLOBAL_DEFAULT_TIMEOUT:
                    sock.settimeout(timeout)
                if source_address:
                    sock.bind(source_address)
                sock.connect(sa)
                return sock
            except OSError as err:
                last_err = err
                if sock is not None:
                    sock.close()
    if last_err is not None:
        raise last_err
    raise OSError(f"getaddrinfo returned empty list for {host!r}:{port}")


class _IPv4FirstHTTPConnection(http.client.HTTPConnection):
    def __init__(self, *args: Any, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        self._create_connection = _create_connection_ipv4_first


class _IPv4FirstHTTPSConnection(http.client.HTTPSConnection):
    def __init__(self, *args: Any, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        self._create_connection = _create_connection_ipv4_first


class _IPv4FirstHTTPHandler(urllib.request.HTTPHandler):
    def http_open(self, req: urllib.request.Request) -> http.client.HTTPResponse:
        return self.do_open(_IPv4FirstHTTPConnection, req)


class _IPv4FirstHTTPSHandler(urllib.request.HTTPSHandler):
    def https_open(self, req: urllib.request.Request) -> http.client.HTTPResponse:
        return self.do_open(_IPv4FirstHTTPSConnection, req, context=self._context)


_OPENER = urllib.request.build_opener(_IPv4FirstHTTPHandler(), _IPv4FirstHTTPSHandler())


def _urlopen(req: urllib.request.Request, timeout: float = 30.0) -> Any:
    return _OPENER.open(req, timeout=timeout)


def fetch_url(
    url: str,
    *,
    tries: int = 4,
    timeout: float = 30.0,
    accept: str | None = None,
) -> bytes:
    """GET bytes from url using IPv4-first opener, polite rate limit, and backoff.

    Retries ONLY transient HTTP errors (429/5xx) and transport/network errors.
    Never retries 400/404 (or any non-retryable 4xx).
    """
    headers = {"User-Agent": USER_AGENT}
    if accept:
        headers["Accept"] = accept
    backoff = 2.0
    last_err: Exception | None = None
    for attempt in range(tries):
        try:
            wait_for_slot()
            req = urllib.request.Request(url, headers=headers)
            with _urlopen(req, timeout=timeout) as resp:
                return resp.read()
        except urllib.error.HTTPError as exc:
            if exc.code in RETRYABLE_HTTP_CODES:
                last_err = exc
                if attempt + 1 < tries:
                    delay = backoff
                    retry_after = (exc.headers or {}).get("Retry-After") if exc.headers else None
                    if retry_after:
                        try:
                            delay = min(max(1.0, float(retry_after)), 30.0)
                        except ValueError:
                            pass
                    time.sleep(delay)
                    backoff = min(backoff * 2.0, 30.0)
                    continue
                break
            raise
        except (urllib.error.URLError, TimeoutError, OSError, http.client.HTTPException) as exc:
            last_err = exc
            if attempt + 1 < tries:
                time.sleep(backoff)
                backoff = min(backoff * 2.0, 30.0)
                continue
            break
    raise RuntimeError(f"gave up after {tries} tries ({last_err}): {url}") from last_err


# ---------------------------------------------------------------------------
# Source registry loading & 9-party symmetry validation
# ---------------------------------------------------------------------------


def validate_party_symmetry(sources: list[Source]) -> None:
    """Verify every party_id is canonical (or '') and all 9 parties are present."""
    covered: set[str] = set()
    for src in sources:
        if src.party_id == "":
            continue
        if src.party_id not in CANONICAL_PARTY_IDS:
            raise ValueError(
                f"source {src.id!r} uses non-canonical party_id {src.party_id!r}; "
                f"must be one of {sorted(CANONICAL_PARTY_IDS)} or ''"
            )
        covered.add(src.party_id)

    missing = sorted(CANONICAL_PARTY_IDS - covered)
    if missing:
        raise ValueError(
            f"party symmetry check failed: missing sources for {', '.join(missing)}"
        )


def load_sources(path: Path) -> list[Source]:
    """Load and validate sources.yaml, including strict 9-party symmetry."""
    with path.open(encoding="utf-8") as fh:
        raw = yaml.safe_load(fh)

    if isinstance(raw, dict):
        entries = raw.get("sources")
    elif isinstance(raw, list):
        entries = raw
    else:
        entries = None

    if not isinstance(entries, list) or not entries:
        raise ValueError(f"{path}: expected a non-empty 'sources' list")

    required_fields = ("id", "party_id", "name", "kind", "url", "evidence_type", "source_tier")
    seen_ids: set[str] = set()
    sources: list[Source] = []

    for idx, entry in enumerate(entries):
        if not isinstance(entry, dict):
            raise ValueError(f"{path}: source entry #{idx} must be a mapping")
        for field in required_fields:
            if field not in entry:
                raise ValueError(f"{path}: source entry #{idx} missing required field {field!r}")
            if not isinstance(entry[field], str):
                raise ValueError(
                    f"{path}: source entry #{idx} field {field!r} must be a string, got {type(entry[field]).__name__}"
                )

        raw_stortinget_code = entry.get("stortinget_party_code", "")
        if not isinstance(raw_stortinget_code, str):
            raise ValueError(
                f"{path}: source entry #{idx} field 'stortinget_party_code' must be a string, "
                f"got {type(raw_stortinget_code).__name__}"
            )
        stortinget_code = raw_stortinget_code.strip()

        src = Source(
            id=entry["id"].strip(),
            party_id=entry["party_id"].strip(),
            name=entry["name"].strip(),
            kind=entry["kind"].strip(),
            url=entry["url"].strip(),
            evidence_type=entry["evidence_type"].strip(),
            source_tier=entry["source_tier"].strip(),
            stortinget_party_code=stortinget_code,
        )
        if not src.id:
            raise ValueError(f"{path}: source entry #{idx} has empty id")
        if src.id in seen_ids:
            raise ValueError(f"{path}: duplicate source id {src.id!r}")
        seen_ids.add(src.id)

        if not src.name:
            raise ValueError(f"{path}: source {src.id!r} has empty name")
        if src.kind not in VALID_SOURCE_KINDS:
            raise ValueError(
                f"{path}: source {src.id!r} has invalid kind {src.kind!r}; "
                f"expected one of {sorted(VALID_SOURCE_KINDS)}"
            )
        if src.evidence_type not in VALID_EVIDENCE_TYPES:
            raise ValueError(
                f"{path}: source {src.id!r} has invalid evidence_type {src.evidence_type!r}; "
                f"expected one of {sorted(VALID_EVIDENCE_TYPES)}"
            )
        if src.source_tier not in VALID_SOURCE_TIERS:
            raise ValueError(
                f"{path}: source {src.id!r} has invalid source_tier {src.source_tier!r}; "
                f"expected one of {sorted(VALID_SOURCE_TIERS)}"
            )
        if src.stortinget_party_code and src.stortinget_party_code not in VALID_STORTINGET_PARTY_CODES:
            raise ValueError(
                f"{path}: source {src.id!r} has invalid stortinget_party_code "
                f"{src.stortinget_party_code!r}; expected one of {sorted(VALID_STORTINGET_PARTY_CODES)}"
            )
        if not src.url.startswith(("http://", "https://")):
            raise ValueError(f"{path}: source {src.id!r} url must be http(s): {src.url!r}")

        sources.append(src)

    validate_party_symmetry(sources)
    return sources


# ---------------------------------------------------------------------------
# Dynamic Norwegian statement keyword loading (æøå preserved)
# ---------------------------------------------------------------------------

_WORD_RE = re.compile(r"[0-9a-zæøå]+(?:-[0-9a-zæøå]+)?")


def _stem_norwegian_definite(token: str) -> str | None:
    """Strip common Norwegian definite suffixes on long compound nouns."""
    if len(token) < 9:
        return None
    if token.endswith("støtten"):
        return token[:-1]  # bredbåndsstøtten -> bredbåndsstøtte
    if token.endswith("ene") and len(token) - 3 >= 6:
        return token[:-3]
    if token.endswith("en") and len(token) - 2 >= 6:
        return token[:-2]
    if token.endswith("et") and not token.endswith("tet") and len(token) - 2 >= 6:
        return token[:-2]
    return None


def _add_unique(bucket: list[str], seen: set[str], kw: str) -> None:
    cleaned = re.sub(r"\s+", " ", kw.strip().lower())
    if not cleaned or cleaned in seen:
        return
    seen.add(cleaned)
    bucket.append(cleaned)


def load_statement_keywords(
    statements_dir: Path,
    topics_path: Path | None = None,
) -> dict[str, list[str]]:
    """Extract Norwegian keywords from all statements/*.yaml merged with topics.yaml.

    Preserves literal æøå folding (lowercase only, never ASCII-stripping).
    """
    yaml_files = sorted(statements_dir.glob("*.yaml"))
    if not yaml_files:
        raise ValueError(f"{statements_dir}: no statement *.yaml files found")

    keyword_map: dict[str, list[str]] = {}
    seen_map: dict[str, set[str]] = {}

    for stmt_path in yaml_files:
        with stmt_path.open(encoding="utf-8") as fh:
            data = yaml.safe_load(fh)
        if not isinstance(data, dict) or not data.get("id"):
            raise ValueError(f"{stmt_path}: malformed statement YAML (missing 'id')")

        stmt_id = str(data["id"]).strip()
        bucket = keyword_map.setdefault(stmt_id, [])
        seen = seen_map.setdefault(stmt_id, set())

        short_name = str(data.get("short_name") or "").strip()
        case_tag = str(data.get("case_tag") or "").strip()
        text = str(data.get("text") or "").strip()

        if len(short_name) >= 4:
            _add_unique(bucket, seen, short_name)

        if case_tag and case_tag.lower() != "generelt":
            tag_phrase = case_tag.replace("_", " ").strip().lower()
            if len(tag_phrase) >= 4:
                _add_unique(bucket, seen, tag_phrase)

        # Extract salient Norwegian domain words from case_tag, short_name, and text.
        tag_tokens = [t.lower() for t in case_tag.split("_") if t]
        short_tokens = _WORD_RE.findall(short_name.lower())
        text_tokens = _WORD_RE.findall(text.lower())

        for tok in tag_tokens + short_tokens:
            if tok in _NORWEGIAN_STOPWORDS or tok.isdigit():
                continue
            if len(tok) >= 6 or tok in {"ets2", "sfo", "otp", "ki", "eøs", "isa"}:
                if tok != "ki":  # too short/noisy as standalone substring
                    _add_unique(bucket, seen, tok)
            stem = _stem_norwegian_definite(tok)
            if stem and stem not in _NORWEGIAN_STOPWORDS:
                _add_unique(bucket, seen, stem)
            for syn in _DOMAIN_SYNONYMS.get(tok, ()):
                _add_unique(bucket, seen, syn)
            if stem:
                for syn in _DOMAIN_SYNONYMS.get(stem, ()):
                    _add_unique(bucket, seen, syn)

        # Include long compound domain nouns (>= 9 chars) from statement text.
        for tok in text_tokens:
            if tok in _NORWEGIAN_STOPWORDS or tok.isdigit():
                continue
            if len(tok) >= 9:
                _add_unique(bucket, seen, tok)
                stem = _stem_norwegian_definite(tok)
                if stem and stem not in _NORWEGIAN_STOPWORDS:
                    _add_unique(bucket, seen, stem)
                for syn in _DOMAIN_SYNONYMS.get(tok, ()):
                    _add_unique(bucket, seen, syn)

    if topics_path is not None and topics_path.exists():
        with topics_path.open(encoding="utf-8") as fh:
            topics = yaml.safe_load(fh)
        if isinstance(topics, dict):
            for stmt_id, topic in topics.items():
                if not isinstance(topic, dict):
                    continue
                bucket = keyword_map.setdefault(stmt_id, [])
                seen = seen_map.setdefault(stmt_id, set())
                for kw in topic.get("keywords") or []:
                    if isinstance(kw, str):
                        _add_unique(bucket, seen, kw)

    return keyword_map


# ---------------------------------------------------------------------------
# Text & date normalization helpers
# ---------------------------------------------------------------------------

_TAG_RE = re.compile(r"<[^>]+>")
_STORTINGET_MS_DATE_RE = re.compile(r"/Date\((-?\d+)([+-]\d{4})?\)/")
_ISO_DATE_RE = re.compile(r"(\d{4}-\d{2}-\d{2})")


def _strip_html(raw: str | None) -> str:
    if not raw:
        return ""
    text = _TAG_RE.sub(" ", raw)
    text = html.unescape(text)
    return re.sub(r"\s+", " ", text).strip()


def normalize_verbatim_text(text: str) -> str:
    """Canonicalize whitespace and line endings before hashing or archiving."""
    normalized = text.replace("\r\n", "\n").replace("\r", "\n")
    lines = [re.sub(r"[ \t]+", " ", line).strip() for line in normalized.split("\n")]
    # Collapse consecutive blank lines while keeping paragraph breaks.
    collapsed: list[str] = []
    prev_blank = False
    for line in lines:
        if not line:
            if not prev_blank and collapsed:
                collapsed.append("")
            prev_blank = True
        else:
            collapsed.append(line)
            prev_blank = False
    return "\n".join(collapsed).strip()


def _parse_date_iso(raw: str | None) -> str:
    """Normalize RFC 2822, ISO 8601, or Stortinget /Date(...)/ into YYYY-MM-DD."""
    if not raw:
        return ""
    value = raw.strip()
    if not value:
        return ""

    # Stortinget ASP.NET JSON date: /Date(1792022400000+0200)/
    ms_match = _STORTINGET_MS_DATE_RE.search(value)
    if ms_match:
        millis = int(ms_match.group(1))
        offset_str = ms_match.group(2)
        if offset_str:
            sign = 1 if offset_str[0] == "+" else -1
            hours = int(offset_str[1:3])
            mins = int(offset_str[3:5])
            tz = datetime.timezone(datetime.timedelta(hours=sign * hours, minutes=sign * mins))
        else:
            tz = datetime.timezone.utc
        dt = datetime.datetime.fromtimestamp(millis / 1000.0, tz=tz)
        return dt.date().isoformat()

    # ISO date prefix (YYYY-MM-DD...)
    iso_match = _ISO_DATE_RE.search(value)
    if iso_match:
        return iso_match.group(1)

    # RFC 2822 (RSS pubDate)
    try:
        dt = email.utils.parsedate_to_datetime(value)
        return dt.date().isoformat()
    except (TypeError, ValueError):
        return ""


# ---------------------------------------------------------------------------
# Feed & document parsers (stdlib only)
# ---------------------------------------------------------------------------


def _local_name(tag: str) -> str:
    if "}" in tag:
        return tag.rsplit("}", 1)[1].lower()
    return tag.lower()


def _child_text(elem: ET.Element, *names: str) -> str:
    wanted = {n.lower() for n in names}
    for child in elem:
        if _local_name(child.tag) in wanted:
            txt = "".join(child.itertext()).strip()
            if txt:
                return txt
    return ""


def parse_rss_or_atom(xml_bytes: bytes | str, source: Source) -> list[PressItem]:
    """Parse RSS 2.0 (<item>) or Atom (<entry>) XML into normalized PressItems."""
    if isinstance(xml_bytes, str):
        raw = xml_bytes.encode("utf-8")
    else:
        raw = xml_bytes

    try:
        root = ET.fromstring(raw)
    except ET.ParseError as exc:
        raise ValueError(f"invalid RSS/Atom XML from {source.id}: {exc}") from exc

    root_name = _local_name(root.tag)
    items: list[PressItem] = []

    if root_name in {"rss", "rdf"}:
        nodes = [el for el in root.iter() if _local_name(el.tag) == "item"]
        for node in nodes:
            title = _strip_html(_child_text(node, "title"))
            link = _child_text(node, "link")
            if link:
                link = urllib.parse.urljoin(source.url, link)
            pub_raw = _child_text(node, "pubdate", "date", "published", "updated")
            published_at = _parse_date_iso(pub_raw)
            summary = _strip_html(_child_text(node, "description", "summary"))
            full_content = _strip_html(_child_text(node, "encoded", "content"))
            verbatim = full_content or summary or title
            if not title and not link:
                continue
            items.append(
                PressItem(
                    source_id=source.id,
                    party_id=source.party_id,
                    title=title,
                    url=link,
                    published_at=published_at,
                    summary=summary,
                    verbatim_text=normalize_verbatim_text(verbatim),
                    evidence_type=source.evidence_type,
                    source_tier=source.source_tier,
                )
            )
        return items

    if root_name == "feed":
        nodes = [el for el in root if _local_name(el.tag) == "entry"]
        for node in nodes:
            title = _strip_html(_child_text(node, "title"))
            link = ""
            fallback_link = ""
            for child in node:
                if _local_name(child.tag) != "link":
                    continue
                href = (child.attrib.get("href") or "").strip()
                if not href:
                    continue
                rel = (child.attrib.get("rel") or "alternate").strip().lower()
                if rel == "alternate" and not link:
                    link = href
                elif not fallback_link:
                    fallback_link = href
            chosen_link = link or fallback_link
            if chosen_link:
                chosen_link = urllib.parse.urljoin(source.url, chosen_link)
            pub_raw = _child_text(node, "published", "updated", "date")
            published_at = _parse_date_iso(pub_raw)
            summary = _strip_html(_child_text(node, "summary"))
            full_content = _strip_html(_child_text(node, "content"))
            verbatim = full_content or summary or title
            if not title and not chosen_link:
                continue
            items.append(
                PressItem(
                    source_id=source.id,
                    party_id=source.party_id,
                    title=title,
                    url=chosen_link,
                    published_at=published_at,
                    summary=summary,
                    verbatim_text=normalize_verbatim_text(verbatim),
                    evidence_type=source.evidence_type,
                    source_tier=source.source_tier,
                )
            )
        return items

    raise ValueError(f"unsupported XML root element <{root.tag}> from {source.id}")


class _PressHTMLParser(HTMLParser):
    """Stdlib HTMLParser extracting <article> blocks and heading-link fallbacks."""

    HEADINGS = frozenset({"h1", "h2", "h3", "h4"})

    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.articles: list[dict[str, Any]] = []
        self.heading_links: list[dict[str, str]] = []

        self._article_depth = 0
        self._cur_article: dict[str, Any] | None = None

        self._heading_depth = 0
        self._heading_buf: list[str] = []
        self._heading_href: str = ""

        self._a_stack: list[str] = []
        self._in_p = False
        self._p_buf: list[str] = []
        self._in_time = False
        self._time_buf: list[str] = []
        self._time_dt: str = ""

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        tag = tag.lower()
        attr_map = {k.lower(): (v or "") for k, v in attrs}

        if tag == "article":
            if self._article_depth == 0:
                self._cur_article = {
                    "title": "",
                    "href": "",
                    "fallback_href": "",
                    "date": "",
                    "paragraphs": [],
                }
            self._article_depth += 1
            return

        if tag == "a":
            href = attr_map.get("href", "").strip()
            self._a_stack.append(href)
            if self._cur_article is not None and href and not self._cur_article["fallback_href"]:
                self._cur_article["fallback_href"] = href
            if self._heading_depth > 0 and href and not self._heading_href:
                self._heading_href = href
            return

        if tag in self.HEADINGS:
            if self._heading_depth == 0:
                self._heading_buf = []
                self._heading_href = self._a_stack[-1] if self._a_stack else ""
            self._heading_depth += 1
            return

        if tag == "time":
            self._in_time = True
            self._time_buf = []
            self._time_dt = attr_map.get("datetime", "").strip()
            return

        if tag == "p" and self._cur_article is not None:
            self._in_p = True
            self._p_buf = []

    def handle_endtag(self, tag: str) -> None:
        tag = tag.lower()

        if tag == "a":
            if self._a_stack:
                self._a_stack.pop()
            return

        if tag in self.HEADINGS and self._heading_depth > 0:
            self._heading_depth -= 1
            if self._heading_depth == 0:
                heading_text = re.sub(r"\s+", " ", "".join(self._heading_buf)).strip()
                href = self._heading_href
                if heading_text and href:
                    self.heading_links.append({"title": heading_text, "href": href})
                if self._cur_article is not None and heading_text and not self._cur_article["title"]:
                    self._cur_article["title"] = heading_text
                    if href:
                        self._cur_article["href"] = href
                self._heading_buf = []
                self._heading_href = ""
            return

        if tag == "time" and self._in_time:
            self._in_time = False
            date_candidate = self._time_dt or "".join(self._time_buf).strip()
            if self._cur_article is not None and date_candidate and not self._cur_article["date"]:
                self._cur_article["date"] = date_candidate
            self._time_buf = []
            self._time_dt = ""
            return

        if tag == "p" and self._in_p:
            self._in_p = False
            p_text = re.sub(r"\s+", " ", "".join(self._p_buf)).strip()
            if self._cur_article is not None and p_text:
                self._cur_article["paragraphs"].append(p_text)
            self._p_buf = []
            return

        if tag == "article" and self._article_depth > 0:
            self._article_depth -= 1
            if self._article_depth == 0 and self._cur_article is not None:
                self.articles.append(self._cur_article)
                self._cur_article = None

    def handle_data(self, data: str) -> None:
        if self._heading_depth > 0:
            self._heading_buf.append(data)
        if self._in_p:
            self._p_buf.append(data)
        if self._in_time:
            self._time_buf.append(data)


_SPA_PLACEHOLDER_RE = re.compile(r"^\s*(?:@\{[^}]+\}|\{\{[^}]+\}\})\s*$")


def _is_spa_placeholder(text: str) -> bool:
    return bool(_SPA_PLACEHOLDER_RE.match(text))


def _is_usable_href(href: str) -> bool:
    low = href.strip().lower()
    if not low or low.startswith(("#", "javascript:", "mailto:", "tel:")):
        return False
    return True


def parse_html_press_index(html_text: str, base_url: str, source: Source) -> list[PressItem]:
    """Parse a press-room HTML listing page into normalized PressItems."""
    parser = _PressHTMLParser()
    parser.feed(html_text)
    parser.close()

    items: list[PressItem] = []
    seen_urls: set[str] = set()

    for art in parser.articles:
        title = art["title"].strip()
        raw_href = (art["href"] or art["fallback_href"]).strip()
        if not title or _is_spa_placeholder(title) or not _is_usable_href(raw_href):
            continue
        resolved_url = urllib.parse.urljoin(base_url, raw_href)
        if resolved_url in seen_urls:
            continue
        seen_urls.add(resolved_url)
        paragraphs = [p for p in art["paragraphs"] if not _is_spa_placeholder(p)]
        summary = " ".join(paragraphs).strip()
        published_at = _parse_date_iso(art["date"])
        verbatim = f"{title}\n\n{summary}" if summary else title
        items.append(
            PressItem(
                source_id=source.id,
                party_id=source.party_id,
                title=title,
                url=resolved_url,
                published_at=published_at,
                summary=summary,
                verbatim_text=normalize_verbatim_text(verbatim),
                evidence_type=source.evidence_type,
                source_tier=source.source_tier,
            )
        )

    if items:
        return items

    # Fallback when page doesn't wrap cards in <article>.
    for hl in parser.heading_links:
        title = hl["title"].strip()
        raw_href = hl["href"].strip()
        if not title or _is_spa_placeholder(title) or not _is_usable_href(raw_href):
            continue
        resolved_url = urllib.parse.urljoin(base_url, raw_href)
        if resolved_url in seen_urls:
            continue
        seen_urls.add(resolved_url)
        items.append(
            PressItem(
                source_id=source.id,
                party_id=source.party_id,
                title=title,
                url=resolved_url,
                published_at="",
                summary="",
                verbatim_text=normalize_verbatim_text(title),
                evidence_type=source.evidence_type,
                source_tier=source.source_tier,
            )
        )

    return items


def parse_wp_json(payload: Any, source: Source) -> list[PressItem]:
    """Parse WordPress REST API (/wp-json/wp/v2/posts) JSON into PressItems."""
    if not isinstance(payload, list):
        raise ValueError(f"expected JSON list for wp_json from {source.id}")

    items: list[PressItem] = []
    for rec in payload:
        if not isinstance(rec, dict):
            continue
        content_obj = rec.get("content") if isinstance(rec.get("content"), dict) else {}
        if content_obj.get("protected") is True:
            continue
        title_obj = rec.get("title") if isinstance(rec.get("title"), dict) else {}
        excerpt_obj = rec.get("excerpt") if isinstance(rec.get("excerpt"), dict) else {}

        title = _strip_html(str(title_obj.get("rendered") or ""))
        if not title or title.lower().startswith("beskyttet:"):
            continue
        link = str(rec.get("link") or "").strip()
        if link:
            link = urllib.parse.urljoin(source.url, link)
        published_at = _parse_date_iso(str(rec.get("date") or rec.get("date_gmt") or ""))
        summary = _strip_html(str(excerpt_obj.get("rendered") or ""))
        full_content = _strip_html(str(content_obj.get("rendered") or ""))
        verbatim = full_content or summary or title
        items.append(
            PressItem(
                source_id=source.id,
                party_id=source.party_id,
                title=title,
                url=link,
                published_at=published_at,
                summary=summary,
                verbatim_text=normalize_verbatim_text(verbatim),
                evidence_type=source.evidence_type,
                source_tier=source.source_tier,
            )
        )
    return items


def parse_stortinget_referater(
    payload: dict[str, Any] | list[dict[str, Any]],
    source: Source,
) -> list[PressItem]:
    """Parse Stortinget publikasjoner (referat), saker, or skriftligesporsmal JSON."""
    record_kind = "referat"
    if isinstance(payload, list):
        records = payload
    elif isinstance(payload, dict):
        if "publikasjoner_liste" in payload:
            records = payload.get("publikasjoner_liste") or []
        elif "saker_liste" in payload:
            records = payload.get("saker_liste") or []
            record_kind = "sak"
        elif "sporsmal_liste" in payload:
            records = payload.get("sporsmal_liste") or []
            record_kind = "sporsmal"
        else:
            raise ValueError(
                f"unexpected Stortinget JSON payload keys from {source.id}: {sorted(payload)}"
            )
    else:
        raise ValueError(f"expected dict or list for Stortinget JSON from {source.id}")

    items: list[PressItem] = []
    for rec in records:
        if not isinstance(rec, dict):
            continue

        if record_kind == "sporsmal":
            fra = rec.get("sporsmal_fra") if isinstance(rec.get("sporsmal_fra"), dict) else {}
            parti_obj = fra.get("parti") if isinstance(fra.get("parti"), dict) else {}
            stortinget_pid = str(parti_obj.get("id") or "").strip()
            if source.stortinget_party_code and stortinget_pid != source.stortinget_party_code:
                continue

            rec_id = str(rec.get("id") or "").strip()
            title = _strip_html(str(rec.get("tittel") or ""))
            speaker = " ".join(
                p for p in (str(fra.get("fornavn") or "").strip(), str(fra.get("etternavn") or "").strip()) if p
            )
            emner = [
                _strip_html(str(e.get("navn") or ""))
                for e in (rec.get("emne_liste") or [])
                if isinstance(e, dict) and e.get("navn")
            ]
            summary_parts = [p for p in (speaker, ", ".join(emner)) if p]
            summary = " — ".join(summary_parts)
            raw_date = str(rec.get("datert_dato") or rec.get("sendt_dato") or "")
            published_at = _parse_date_iso(raw_date)
            url = (
                f"https://www.stortinget.no/no/Saker-og-publikasjoner/Sporsmal/"
                f"Skriftlige-sporsmal-og-svar/Skriftlig-sporsmal/?qid={rec_id}"
                if rec_id
                else ""
            )
            verbatim = "\n\n".join(p for p in (title, summary) if p)
            if not title and not url:
                continue
            items.append(
                PressItem(
                    source_id=source.id,
                    party_id=source.party_id,
                    title=title,
                    url=url,
                    published_at=published_at,
                    summary=summary,
                    verbatim_text=normalize_verbatim_text(verbatim),
                    evidence_type=source.evidence_type,
                    source_tier=source.source_tier,
                )
            )
            continue

        rec_id = str(rec.get("id") or "").strip()
        title = _strip_html(str(rec.get("tittel") or rec.get("korttittel") or ""))
        subtitle = _strip_html(str(rec.get("undertittel") or rec.get("henvisning") or ""))
        body = _strip_html(str(rec.get("tekst") or ""))
        emner = [
            _strip_html(str(e.get("navn") or ""))
            for e in (rec.get("emne_liste") or [])
            if isinstance(e, dict) and e.get("navn")
        ]
        summary_parts = [p for p in (subtitle, ", ".join(emner)) if p]
        summary = " — ".join(summary_parts)

        raw_date = str(
            rec.get("dato")
            or rec.get("sist_oppdatert_dato")
            or rec.get("publisert_dato")
            or ""
        )
        published_at = _parse_date_iso(raw_date)

        url = str(rec.get("url") or "").strip()
        if not url and rec_id:
            if record_kind == "sak":
                url = f"https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p={rec_id}"
            else:
                sesjon = str(rec.get("sesjon_id") or "").strip()
                if sesjon:
                    url = (
                        f"https://www.stortinget.no/no/Saker-og-publikasjoner/"
                        f"Publikasjoner/Referater/Stortinget/{sesjon}/{rec_id}/"
                    )
                else:
                    url = f"https://www.stortinget.no/no/Saker-og-publikasjoner/Publikasjoner/{rec_id}/"

        verbatim_parts = [p for p in (title, summary, body) if p]
        verbatim = "\n\n".join(verbatim_parts)
        if not title and not url:
            continue
        items.append(
            PressItem(
                source_id=source.id,
                party_id=source.party_id,
                title=title,
                url=url,
                published_at=published_at,
                summary=summary,
                verbatim_text=normalize_verbatim_text(verbatim),
                evidence_type=source.evidence_type,
                source_tier=source.source_tier,
            )
        )

    return items


# ---------------------------------------------------------------------------
# Keyword matching (æøå preserved)
# ---------------------------------------------------------------------------


def _keyword_matches_text(keyword: str, haystack_lower: str) -> bool:
    kw = keyword.strip().lower()
    if not kw:
        return False
    if " " in kw or len(kw) >= 6:
        return kw in haystack_lower
    return bool(re.search(rf"(?<![0-9a-zæøå]){re.escape(kw)}(?![0-9a-zæøå])", haystack_lower))


def match_items_to_statements(
    items: list[PressItem],
    keyword_map: dict[str, list[str]],
) -> list[MatchedLead]:
    """Match normalized PressItems case-insensitively (æøå preserved) to statements."""
    leads: list[MatchedLead] = []
    for item in items:
        haystack = f"{item.title}\n{item.summary}\n{item.verbatim_text}".lower()
        for statement_id, keywords in keyword_map.items():
            matched: list[str] = []
            seen: set[str] = set()
            for kw in keywords:
                kw_norm = kw.strip().lower()
                if not kw_norm or kw_norm in seen:
                    continue
                if _keyword_matches_text(kw_norm, haystack):
                    seen.add(kw_norm)
                    matched.append(kw_norm)
            if matched:
                leads.append(
                    MatchedLead(
                        item=item,
                        statement_id=statement_id,
                        matched_keywords=tuple(matched),
                    )
                )
    return leads


# ---------------------------------------------------------------------------
# Atomic writes, staging path guard, & pre-vote verbatim SHA-256 archival
# ---------------------------------------------------------------------------


def _assert_safe_output_dir(out_dir: Path, *, content_root: Path = CONTENT_ROOT) -> None:
    """Hard safety gate: refuse any write resolving inside internal/data/content."""
    resolved_out = out_dir.resolve()
    resolved_content = content_root.resolve()
    if resolved_out == resolved_content or resolved_out.is_relative_to(resolved_content):
        raise ValueError(
            f"refusing to write staged outputs inside protected content directory "
            f"{resolved_content}: {resolved_out}"
        )


def _write_text_atomic(path: Path, body: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(body)
            fh.flush()
            os.fsync(fh.fileno())
        os.replace(tmp, path)
    except Exception:
        tmp.unlink(missing_ok=True)
        raise


def archive_verbatim_snapshot(
    item: PressItem,
    snapshot_dir: Path,
    *,
    fetched_at: str | None = None,
    content_root: Path = CONTENT_ROOT,
) -> SnapshotRecord:
    """Archive an immutable SHA-256 verbatim JSON snapshot atomically.

    Never overwrites an existing snapshot for the same (url, sha256). Raises
    ValueError if an existing snapshot at the target path fails integrity checks.
    """
    _assert_safe_output_dir(snapshot_dir, content_root=content_root)

    normalized_text = normalize_verbatim_text(item.verbatim_text)
    sha256 = hashlib.sha256(normalized_text.encode("utf-8")).hexdigest()
    url_hash = hashlib.sha256(item.url.encode("utf-8")).hexdigest()[:12]
    prefix = item.party_id or "inst"
    target = snapshot_dir / f"{prefix}-{url_hash}-{sha256[:16]}.json"

    if target.exists():
        existing = json.loads(target.read_text(encoding="utf-8"))
        existing_norm = normalize_verbatim_text(str(existing.get("verbatim_text") or ""))
        existing_sha = hashlib.sha256(existing_norm.encode("utf-8")).hexdigest()
        if (
            existing.get("url") != item.url
            or existing.get("sha256") != sha256
            or existing_sha != sha256
        ):
            raise ValueError(
                f"snapshot tamper detected at {target}: stored digest/text does not match {sha256}"
            )
        return SnapshotRecord(
            path=target,
            sha256=sha256,
            created=False,
            url=item.url,
            fetched_at=str(existing.get("fetched_at") or ""),
        )

    ts = (
        fetched_at
        or datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0).isoformat()
    )
    record = {
        "url": item.url,
        "fetched_at": ts,
        "party_id": item.party_id,
        "source_id": item.source_id,
        "title": item.title,
        "published_at": item.published_at,
        "verbatim_text": normalized_text,
        "sha256": sha256,
    }
    _write_text_atomic(target, json.dumps(record, ensure_ascii=False, indent=2) + "\n")
    return SnapshotRecord(
        path=target,
        sha256=sha256,
        created=True,
        url=item.url,
        fetched_at=ts,
    )


def verify_verbatim_snapshot(snapshot_path: Path) -> bool:
    """Verify a snapshot JSON file's verbatim_text matches its recorded sha256."""
    try:
        data = json.loads(snapshot_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return False
    if not isinstance(data, dict):
        return False
    stored_sha = data.get("sha256")
    verbatim = data.get("verbatim_text")
    if not isinstance(stored_sha, str) or not isinstance(verbatim, str):
        return False
    computed = hashlib.sha256(normalize_verbatim_text(verbatim).encode("utf-8")).hexdigest()
    return computed == stored_sha


# ---------------------------------------------------------------------------
# Vote-index cross-matching
# ---------------------------------------------------------------------------


def _load_evidence_to_statements(evidence_dir: Path | None) -> dict[str, set[str]]:
    mapping: dict[str, set[str]] = {}
    if evidence_dir is None or not evidence_dir.exists():
        return mapping
    for path in sorted(evidence_dir.glob("*.yaml")):
        try:
            with path.open(encoding="utf-8") as fh:
                data = yaml.safe_load(fh)
        except Exception:
            continue
        if not isinstance(data, dict):
            continue
        ev_id = str(data.get("id") or "").strip()
        if not ev_id:
            continue
        stmts: set[str] = set()
        primary = str(data.get("statement_id") or "").strip()
        if primary:
            stmts.add(primary)
        for sec in data.get("secondary_statement_ids") or []:
            if isinstance(sec, str) and sec.strip():
                stmts.add(sec.strip())
        if stmts:
            mapping[ev_id] = stmts
    return mapping


def _parse_iso_day(value: str) -> datetime.date | None:
    if not value:
        return None
    try:
        return datetime.date.fromisoformat(value[:10])
    except ValueError:
        return None


def _excerpt(text: str, limit: int = 220) -> str:
    clean = re.sub(r"\s+", " ", text.strip())
    if len(clean) <= limit:
        return clean
    return clean[: limit - 1].rstrip() + "…"


def cross_match_votes(
    matched_leads: list[MatchedLead],
    votes_index_path: Path,
    *,
    date_window_days: int | None = None,
    evidence_dir: Path | None = None,
    max_per_lead: int = 10,
) -> list[VoteCrossMatch]:
    """Cross-reference matched leads against internal/data/votes/index.json."""
    if not matched_leads:
        return []
    with votes_index_path.open(encoding="utf-8") as fh:
        payload = json.load(fh)
    votes = payload.get("votes") if isinstance(payload, dict) else None
    if not isinstance(votes, list):
        raise ValueError(f"{votes_index_path}: expected JSON object with 'votes' list")

    ev_to_stmt = _load_evidence_to_statements(evidence_dir)
    results: list[VoteCrossMatch] = []

    for lead in matched_leads:
        lead_date = _parse_iso_day(lead.item.published_at)
        candidates: list[tuple[int, str, VoteCrossMatch]] = []

        for vote in votes:
            if not isinstance(vote, dict):
                continue
            parties = vote.get("parties") or {}
            if lead.item.party_id:
                party_side = parties.get(lead.item.party_id)
                if not party_side:
                    continue
            else:
                for_p = sorted(p for p, side in parties.items() if side == "for")
                mot_p = sorted(p for p, side in parties.items() if side == "mot")
                party_side = f"for:{','.join(for_p)} / mot:{','.join(mot_p)}"

            vote_date = str(vote.get("date") or "")
            if date_window_days is not None and lead_date is not None:
                v_day = _parse_iso_day(vote_date)
                if v_day is not None and abs((v_day - lead_date).days) > date_window_days:
                    continue

            cited_by = vote.get("cited_by") or []
            cited_match = lead.statement_id in cited_by or any(
                lead.statement_id in ev_to_stmt.get(str(cid), ()) for cid in cited_by
            )

            forslag = str(vote.get("forslag") or "")
            forslag_lower = forslag.lower()
            kw_match = any(_keyword_matches_text(kw, forslag_lower) for kw in lead.matched_keywords)

            if not cited_match and not kw_match:
                continue

            reason = "cited_by+keyword" if (cited_match and kw_match) else ("cited_by" if cited_match else "keyword")
            priority = 0 if cited_match else 1
            cross = VoteCrossMatch(
                lead=lead,
                votering_id=int(vote["votering_id"]),
                vote_date=vote_date,
                party_side=str(party_side),
                forslag_excerpt=_excerpt(forslag),
                match_reason=reason,
            )
            candidates.append((priority, vote_date, cross))

        # Prioritize cited_by matches, then newest vote date first.
        candidates.sort(key=lambda row: (row[0], "" if not row[1] else row[1]), reverse=False)
        cited_rows = sorted(
            [row for row in candidates if row[0] == 0],
            key=lambda row: row[1],
            reverse=True,
        )
        kw_rows = sorted(
            [row for row in candidates if row[0] == 1],
            key=lambda row: row[1],
            reverse=True,
        )
        for _, _, cross in (cited_rows + kw_rows)[:max_per_lead]:
            results.append(cross)

    return results


# ---------------------------------------------------------------------------
# Staged report & YAML skeleton rendering
# ---------------------------------------------------------------------------


def _yaml_quote(value: str) -> str:
    return json.dumps(value, ensure_ascii=False)


def render_press_skeleton_yaml(
    lead: MatchedLead,
    *,
    snapshot: SnapshotRecord | None = None,
    cross_matches: list[VoteCrossMatch] | None = None,
) -> str:
    """Render a valid YAML evidence skeleton with explicit TODO verification markers."""
    item = lead.item
    url_hash = hashlib.sha256(item.url.encode("utf-8")).hexdigest()[:8]
    party_field = (
        item.party_id
        if item.party_id
        else 'TODO — set canonical party_id or "" for institutional context'
    )
    date_field = item.published_at or "TODO — YYYY-MM-DD"
    snap_comment = (
        f"# Pre-vote verbatim snapshot: {snapshot.path.name} (sha256={snapshot.sha256})\n"
        if snapshot is not None
        else ""
    )
    vote_lines = ""
    if cross_matches:
        refs = ", ".join(
            f"votering_id={m.votering_id} ({m.vote_date}, {m.party_side})"
            for m in cross_matches[:5]
        )
        vote_lines = f"# Candidate vote cross-matches: {refs}\n"

    return (
        f"# LEAD — NOT EVIDENCE. Verify primary source and snapshot before removing any TODO.\n"
        f"# Source: {item.source_id} | Matched keywords: {', '.join(lead.matched_keywords)}\n"
        f"{snap_comment}"
        f"{vote_lines}"
        f"id: TODO-{lead.statement_id}-{item.party_id or 'inst'}-{url_hash}\n"
        f"statement_id: {lead.statement_id}\n"
        f"party_id: {_yaml_quote(party_field)}\n"
        f'actor: "TODO — speaker or party organ"\n'
        f"date: {_yaml_quote(date_field)}\n"
        f"evidence_type: {item.evidence_type}\n"
        f'evidence_class: "TODO — fakta | partiets_begrunnelse | analyse | uklart"\n'
        f'scan_summary: "TODO — one sentence"\n'
        f"claim_action: >\n"
        f"  TODO — what the party or speaker stated, in the source's own terms\n"
        f"verbatim_excerpt: >\n"
        f"  TODO — verify exact verbatim quote from the archived snapshot before promoting.\n"
        f'status: "TODO"\n'
        f"position: null  # TODO — never guess before primary-source read\n"
        f"source_tier: {item.source_tier}\n"
        f"source_name: {_yaml_quote(item.source_id)}\n"
        f"source_url: {_yaml_quote(item.url)}\n"
        f'claim_confidence: "TODO"\n'
        f"context_note: >\n"
        f"  TODO — compare pre-vote press statement against Stortinget vote record if applicable.\n"
        f"retrieved_at: {_yaml_quote(datetime.date.today().isoformat())}\n"
        f"# Headline for reference (not a YAML field): {item.title}\n"
    )


def write_staged_outputs(
    matches: list[MatchedLead],
    cross_matches: list[VoteCrossMatch],
    out_dir: Path,
    *,
    snapshots: dict[str, SnapshotRecord] | None = None,
    content_root: Path = CONTENT_ROOT,
) -> Path:
    """Write staged Markdown report and TODO YAML skeletons atomically.

    Hard safety gate: refuses if out_dir resolves inside internal/data/content/.
    """
    _assert_safe_output_dir(out_dir, content_root=content_root)
    out_dir.mkdir(parents=True, exist_ok=True)
    skeletons_dir = out_dir / "skeletons"
    skeletons_dir.mkdir(parents=True, exist_ok=True)

    cross_by_key: dict[tuple[str, str], list[VoteCrossMatch]] = {}
    for cm in cross_matches:
        cross_by_key.setdefault((cm.lead.statement_id, cm.lead.item.url), []).append(cm)

    today = datetime.date.today().isoformat()
    lines = [
        f"# Press & Floor-Speech Leads — {today}",
        "",
        f"Matched leads: **{len(matches)}** | Vote cross-matches: **{len(cross_matches)}**",
        "",
        "Every entry below is a **staged lead for review**, never published evidence.",
        "",
    ]

    if not matches:
        lines.append("_No statement-matched leads found in this run._")
        lines.append("")
    else:
        for lead in matches:
            item = lead.item
            snap = (snapshots or {}).get(item.url)
            lead_cross = cross_by_key.get((lead.statement_id, item.url), [])
            url_hash = hashlib.sha256(item.url.encode("utf-8")).hexdigest()[:8]
            skel_name = f"{lead.statement_id}-{item.party_id or 'inst'}-{url_hash}.yaml"
            skel_path = skeletons_dir / skel_name
            _write_text_atomic(
                skel_path,
                render_press_skeleton_yaml(lead, snapshot=snap, cross_matches=lead_cross),
            )

            party_label = item.party_id or "institutional"
            lines.append(f"## {lead.statement_id} — [{party_label}] {item.title}")
            lines.append("")
            lines.append(f"- **Source:** `{item.source_id}` ({item.evidence_type}, tier `{item.source_tier}`)")
            lines.append(f"- **Published:** `{item.published_at or 'unknown'}`")
            lines.append(f"- **URL:** {item.url}")
            lines.append(f"- **Matched keywords:** {', '.join(lead.matched_keywords)}")
            if snap is not None:
                lines.append(f"- **Snapshot:** `{snap.path.name}` (sha256 `{snap.sha256[:12]}…`)")
            lines.append(f"- **Skeleton:** `skeletons/{skel_name}`")
            if lead_cross:
                lines.append("- **Candidate vote cross-matches:**")
                for cm in lead_cross:
                    lines.append(
                        f"  - `votering_id={cm.votering_id}` ({cm.vote_date}) — "
                        f"side `{cm.party_side}` [{cm.match_reason}]: {cm.forslag_excerpt}"
                    )
            lines.append("")

    report_path = out_dir / "press-leads.md"
    _write_text_atomic(report_path, "\n".join(lines))
    return report_path


# ---------------------------------------------------------------------------
# Network harvest orchestration & CLI
# ---------------------------------------------------------------------------


def fetch_source_items(source: Source, *, limit: int | None = None) -> list[PressItem]:
    """Fetch and parse one source according to its declared kind."""
    accept = "application/json" if source.kind in {"stortinget_json", "wp_json"} else None
    raw_bytes = fetch_url(source.url, accept=accept)
    if source.kind in {"rss", "atom"}:
        items = parse_rss_or_atom(raw_bytes, source)
    elif source.kind == "html":
        html_text = raw_bytes.decode("utf-8", errors="replace")
        items = parse_html_press_index(html_text, source.url, source)
    elif source.kind == "stortinget_json":
        payload = json.loads(raw_bytes.decode("utf-8"))
        items = parse_stortinget_referater(payload, source)
    elif source.kind == "wp_json":
        payload = json.loads(raw_bytes.decode("utf-8"))
        items = parse_wp_json(payload, source)
    else:
        raise ValueError(f"unsupported source kind {source.kind!r}")

    if limit is not None and limit >= 0:
        return items[:limit]
    return items


def build_arg_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Symmetrical 9-party press-room, government & Stortinget floor-speech harvester.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Validate sources.yaml 9-party symmetry and print source/keyword counts with zero network calls.",
    )
    parser.add_argument(
        "--sources",
        type=Path,
        default=DEFAULT_SOURCES_FILE,
        help=f"Path to sources.yaml (default: {DEFAULT_SOURCES_FILE})",
    )
    parser.add_argument(
        "--party",
        default=None,
        help="Restrict harvest to one canonical party_id (ap, frp, h, krf, mdg, rodt, sp, sv, v).",
    )
    parser.add_argument(
        "--out-dir",
        type=Path,
        default=None,
        help="Staging directory for report & skeletons (default: tools/harvester/reports/<date>/).",
    )
    parser.add_argument(
        "--snapshot-dir",
        type=Path,
        default=None,
        help="Directory for immutable pre-vote verbatim SHA-256 snapshots (default: <out-dir>/snapshots).",
    )
    parser.add_argument(
        "--votes-index",
        type=Path,
        default=DEFAULT_VOTES_INDEX,
        help=f"Path to votes/index.json (default: {DEFAULT_VOTES_INDEX})",
    )
    parser.add_argument(
        "--statements-dir",
        type=Path,
        default=DEFAULT_STATEMENTS_DIR,
        help=f"Path to statements directory (default: {DEFAULT_STATEMENTS_DIR})",
    )
    parser.add_argument(
        "--topics-file",
        type=Path,
        default=DEFAULT_TOPICS_FILE,
        help=f"Path to topics.yaml (default: {DEFAULT_TOPICS_FILE})",
    )
    parser.add_argument(
        "--limit",
        type=int,
        default=None,
        help="Maximum number of items to take per source.",
    )
    parser.add_argument(
        "--date-window-days",
        type=int,
        default=None,
        help="Optional max days between press item date and vote date when cross-matching.",
    )
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_arg_parser()
    args = parser.parse_args(argv)

    sources = load_sources(args.sources)

    if args.party is not None:
        party = args.party.strip()
        if party not in CANONICAL_PARTY_IDS:
            parser.error(
                f"--party {party!r} is not a canonical party_id; "
                f"expected one of {', '.join(sorted(CANONICAL_PARTY_IDS))}"
            )
        selected_sources = [s for s in sources if s.party_id == party]
    else:
        selected_sources = sources

    keyword_map = load_statement_keywords(args.statements_dir, args.topics_file)
    total_keywords = sum(len(kws) for kws in keyword_map.values())
    party_sources = [s for s in sources if s.party_id]
    inst_sources = [s for s in sources if not s.party_id]

    if args.dry_run:
        covered_parties = sorted({s.party_id for s in party_sources})
        print(
            f"dry-run OK: {len(sources)} sources validated "
            f"({len(covered_parties)}/9 canonical parties: {', '.join(covered_parties)}; "
            f"{len(inst_sources)} institutional)"
        )
        print(
            f"keywords loaded: {len(keyword_map)} statements, {total_keywords} total keywords "
            f"(selected sources: {len(selected_sources)})"
        )
        for src in selected_sources:
            label = src.party_id or "institutional"
            print(f"  - [{label:13s}] {src.id} ({src.kind}, {src.evidence_type}, tier {src.source_tier}) -> {src.url}")
        return 0

    out_dir = args.out_dir or (REPORTS_DIR / datetime.date.today().isoformat())
    snapshot_dir = args.snapshot_dir or (out_dir / "snapshots")
    _assert_safe_output_dir(out_dir)
    _assert_safe_output_dir(snapshot_dir)

    all_items: list[PressItem] = []
    for src in selected_sources:
        try:
            fetched = fetch_source_items(src, limit=args.limit)
            all_items.extend(fetched)
            print(f"fetched {len(fetched):3d} item(s) from {src.id}", file=sys.stderr)
        except Exception as exc:
            print(f"  ! {src.id}: fetch/parse failed ({exc}) — skipping", file=sys.stderr)

    leads = match_items_to_statements(all_items, keyword_map)

    snapshots: dict[str, SnapshotRecord] = {}
    for lead in leads:
        if lead.item.url not in snapshots:
            snapshots[lead.item.url] = archive_verbatim_snapshot(lead.item, snapshot_dir)

    cross_matches: list[VoteCrossMatch] = []
    if args.votes_index.exists():
        cross_matches = cross_match_votes(
            leads,
            args.votes_index,
            date_window_days=args.date_window_days,
            evidence_dir=DEFAULT_EVIDENCE_DIR,
        )

    report_path = write_staged_outputs(leads, cross_matches, out_dir, snapshots=snapshots)
    print(
        f"staged {len(leads)} lead(s), {len(snapshots)} snapshot(s), "
        f"{len(cross_matches)} vote cross-match(es) -> {report_path}"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
