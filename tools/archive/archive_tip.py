# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Validate and atomically archive verified press / official social-media tips.

Preserves a public officeholder's verbatim statement with a SHA-256 digest
before the source can be deleted or altered, enforces strict public-office
privacy boundaries, and writes a staged Tier-C evidence YAML skeleton with
explicit TODO markers for human editorial review before promote.py.

This script NEVER writes inside internal/data/content/.

Usage:
  uv run tools/archive/archive_tip.py --input tip.yaml --out-dir /tmp/staged
  uv run tools/archive/archive_tip.py --input tip.json --out-dir /tmp/staged --archive-dir /tmp/archive
  uv run tools/archive/archive_tip.py --input tip.yaml --check-only
"""

from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import os
import pathlib
import re
import sys
import tempfile
from typing import Any
from urllib.parse import urlparse

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
CONTENT_DIR = ROOT / "internal/data/content"
DEFAULT_STATEMENTS_DIR = CONTENT_DIR / "statements"

sys.path.insert(0, str(ROOT / "tools/verify"))
import verify_excerpts as ve  # noqa: E402

CANONICAL_PARTIES: frozenset[str] = frozenset(
    {"ap", "frp", "h", "krf", "mdg", "rodt", "sp", "sv", "v"}
)

ALLOWED_EVIDENCE_TYPES: frozenset[str] = frozenset(
    {"pressemelding", "sosiale_medier", "plenumsinnlegg", "uttalelse"}
)

# Forbidden private-life keys aligned with tools/autopilot/lobby/scope.yaml
# plus Norwegian/English variants that must never enter tip archives.
FORBIDDEN_PRIVACY_KEYS: frozenset[str] = frozenset(
    {
        "adresse",
        "privat_adresse",
        "private_address",
        "telefon",
        "phone",
        "familie",
        "family",
        "ektefelle",
        "spouse",
        "barn",
        "children",
        "helse",
        "health",
        "sykdom",
        "diagnose",
        "fødselsdato",
        "fodselsdato",
        "personnummer",
        "fødselsnummer",
        "fodselsnummer",
        "privat_epost",
        "private_email",
        "religion",
        "seksuell_orientering",
        "politisk_oppfatning_private",
        "bankkonto",
        "inntekt_privat",
        "formue_privat",
    }
)

ISO_DATE_RE = re.compile(r"^\d{4}-\d{2}-\d{2}\Z")
STATEMENT_ID_RE = re.compile(r"^utsagn-\d{2}\Z")
TODO_RE = re.compile(r"\bTODO\b", re.IGNORECASE)

# Inline private contact / identifier detectors (applied to free-text fields,
# never to source_url where social-media post IDs legitimately have 11+ digits).
PHONE_RE = re.compile(
    r"(?i)(?:\b(?:tlf\.?|telefon(?:\s*nr\.?)?)\s*[:.]?\s*(?:\+47[\s-]?)?(?:\d[\s-]?){8}\b"
    r"|\+47[\s-]?(?:\d[\s-]?){8}\b)"
)
EMAIL_RE = re.compile(r"\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b")
FODSELSNUMMER_RE = re.compile(r"(?<!\d)\d{6}[\s-]?\d{5}(?!\d)")

MIN_EXCERPT_CHARS = 20


def _walk_keys(node: Any, found: set[str]) -> None:
    if isinstance(node, dict):
        for k, v in node.items():
            found.add(str(k).strip().lower())
            _walk_keys(v, found)
    elif isinstance(node, list):
        for item in node:
            _walk_keys(item, found)


def _walk_text_values(node: Any, path: str = "") -> list[tuple[str, str]]:
    out: list[tuple[str, str]] = []
    if isinstance(node, dict):
        for k, v in node.items():
            key_str = str(k)
            if not path and key_str == "source_url":
                continue
            child_path = f"{path}.{key_str}" if path else key_str
            out.extend(_walk_text_values(v, child_path))
    elif isinstance(node, list):
        for i, item in enumerate(node):
            out.extend(_walk_text_values(item, f"{path}[{i}]"))
    elif isinstance(node, str):
        out.append((path or "value", node))
    return out


def _load_known_statements(statements_dir: pathlib.Path) -> set[str]:
    known: set[str] = set()
    if not statements_dir.is_dir():
        return known
    for f in sorted(statements_dir.glob("*.yaml")):
        doc = yaml.safe_load(f.read_text(encoding="utf-8")) or {}
        if isinstance(doc, dict):
            sid = str(doc.get("id") or "").strip()
            if sid:
                known.add(sid)
    return known


def _validate_https_url(raw: Any) -> str | None:
    if not isinstance(raw, str) or not raw.strip():
        return "source_url: mangler gyldig https://-lenke"
    url = raw.strip()
    if any(ch.isspace() for ch in url):
        return f"source_url: inneholder mellomrom ({url!r})"
    parsed = urlparse(url)
    if parsed.scheme.lower() != "https":
        return f"source_url: må bruke https:// (fikk {parsed.scheme or 'ingen protokoll'!r})"
    if not parsed.netloc or not parsed.hostname:
        return f"source_url: mangler gyldig vertsnavn ({url!r})"
    if parsed.username is not None or parsed.password is not None or "@" in parsed.netloc:
        return "source_url: brukerinfo (@) i URL er ikke tillatt"
    if "." not in parsed.hostname:
        return f"source_url: ugyldig vertsnavn {parsed.hostname!r}"
    return None


def validate_tip(
    tip: dict[str, Any],
    *,
    statements_dir: pathlib.Path | str | None = None,
) -> list[str]:
    """Validate a press/social statement tip. Returns a list of error strings."""
    if not isinstance(tip, dict):
        return ["tip må være et nøkkel/verdi-objekt (dict)"]

    errs: list[str] = []

    # 1. Strict privacy / public-officeholder boundary: forbidden keys.
    keys: set[str] = set()
    _walk_keys(tip, keys)
    bad_keys = sorted(keys & FORBIDDEN_PRIVACY_KEYS)
    if bad_keys:
        errs.append(
            "personvern: forbudte privatlivsfelt funnet "
            f"({', '.join(bad_keys)}) — kun offentlige uttalelser i offentlig verv er tillatt"
        )

    # 2. Strict privacy boundary: inline private contact / identifier patterns.
    for field_path, text in _walk_text_values(tip):
        if PHONE_RE.search(text):
            errs.append(
                f"personvern ({field_path}): ser ut til å inneholde telefonnummer"
            )
        if EMAIL_RE.search(text):
            errs.append(
                f"personvern ({field_path}): ser ut til å inneholde e-postadresse"
            )
        if FODSELSNUMMER_RE.search(text):
            errs.append(
                f"personvern ({field_path}): ser ut til å inneholde 11-sifret fødselsnummer"
            )

    # 3. Canonical 9-party ID (explicitly reject legacy "r").
    raw_party = tip.get("party_id")
    party_id = raw_party.strip() if isinstance(raw_party, str) else ""
    if party_id == "r":
        errs.append("party_id: bruk kanonisk 'rodt', ikke 'r'")
    elif party_id not in CANONICAL_PARTIES:
        errs.append(
            f"party_id: {raw_party!r} er ikke blant de 9 kanoniske partiene "
            f"{sorted(CANONICAL_PARTIES)}"
        )

    # 4. Allowed evidence_type.
    raw_type = tip.get("evidence_type")
    ev_type = raw_type.strip() if isinstance(raw_type, str) else ""
    if ev_type not in ALLOWED_EVIDENCE_TYPES:
        errs.append(
            f"evidence_type: {raw_type!r} må være en av {sorted(ALLOWED_EVIDENCE_TYPES)}"
        )

    # 5. Calendar-valid ISO date YYYY-MM-DD.
    raw_date = tip.get("date")
    date_str = raw_date.strip() if isinstance(raw_date, str) else ""
    if not ISO_DATE_RE.match(date_str):
        errs.append(f"date: {raw_date!r} må ha formatet YYYY-MM-DD")
    else:
        try:
            datetime.date.fromisoformat(date_str)
        except ValueError:
            errs.append(f"date: {date_str!r} er ikke en gyldig kalenderdato")

    # 6. Strict HTTPS source_url.
    url_err = _validate_https_url(tip.get("source_url"))
    if url_err:
        errs.append(url_err)

    # 7. Non-empty actor without TODO placeholder.
    raw_actor = tip.get("actor")
    actor = raw_actor.strip() if isinstance(raw_actor, str) else ""
    if not actor:
        errs.append("actor: må oppgi navn og offentlig verv")
    elif TODO_RE.search(actor):
        errs.append("actor: kan ikke inneholde TODO-plassholder")

    # 8. Non-empty verbatim_excerpt (>= 20 chars after normalization, no TODO,
    #    and at least one verifiable fragment for check_archive.py).
    raw_excerpt = tip.get("verbatim_excerpt")
    excerpt = raw_excerpt.strip() if isinstance(raw_excerpt, str) else ""
    normed_excerpt = ve.norm(excerpt) if excerpt else ""
    if not excerpt:
        errs.append("verbatim_excerpt: mangler ordrett sitat")
    elif TODO_RE.search(excerpt):
        errs.append("verbatim_excerpt: kan ikke inneholde TODO-plassholder")
    elif len(normed_excerpt) < MIN_EXCERPT_CHARS:
        errs.append(
            f"verbatim_excerpt: for kort etter normalisering "
            f"({len(normed_excerpt)} tegn, krav >= {MIN_EXCERPT_CHARS})"
        )
    elif not ve.fragments(excerpt):
        errs.append(
            "verbatim_excerpt: mangler et sjekkbart sitatfragment (>= 12 tegn)"
        )

    # 9. Optional statement_id (validated when provided).
    raw_stmt = tip.get("statement_id")
    if raw_stmt not in (None, ""):
        stmt_id = raw_stmt.strip() if isinstance(raw_stmt, str) else ""
        if not STATEMENT_ID_RE.match(stmt_id):
            errs.append(
                f"statement_id: {raw_stmt!r} må ha formatet 'utsagn-XX' (to sifre)"
            )
        elif statements_dir is not None:
            known = _load_known_statements(pathlib.Path(statements_dir))
            if not known:
                errs.append(
                    f"statement_id: fant ingen utsagnsfiler i {statements_dir}"
                )
            elif stmt_id not in known:
                errs.append(
                    f"statement_id: ukjent utsagn {stmt_id!r} i {statements_dir}"
                )

    return errs


def _refuse_content_dir(path: pathlib.Path, label: str) -> pathlib.Path:
    resolved = path.expanduser().resolve()
    content_resolved = CONTENT_DIR.resolve()
    if resolved == content_resolved or resolved.is_relative_to(content_resolved):
        raise ValueError(
            f"nekter å skrive {label} til {resolved}: "
            "archive_tip.py har forbud mot å skrive i internal/data/content/ "
            "(bruk staging-katalog og promote.py etter menneskelig gjennomgang)"
        )
    return resolved


def _atomic_write_text(dest: pathlib.Path, text: str) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(
        dir=dest.parent, prefix=f".{dest.name}.", suffix=".tmp"
    )
    tmp_path = pathlib.Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(text)
            fh.flush()
            os.fsync(fh.fileno())
        os.replace(tmp_path, dest)
    except Exception:
        tmp_path.unlink(missing_ok=True)
        raise


def archive_tip(
    tip: dict[str, Any],
    *,
    out_dir: pathlib.Path | str,
    archive_dir: pathlib.Path | str | None = None,
    statements_dir: pathlib.Path | str | None = None,
    fetched_at: str | None = None,
    window_text: str | None = None,
) -> dict[str, str]:
    """Validate and atomically write a SHA-256 archive window JSON and a staged
    Tier-C evidence YAML skeleton.

    Raises ValueError if validation fails or if any target path resolves inside
    internal/data/content/.
    """
    errs = validate_tip(tip, statements_dir=statements_dir)
    if errs:
        raise ValueError("Ugyldig tips:\n- " + "\n- ".join(errs))

    out_resolved = _refuse_content_dir(pathlib.Path(out_dir), "out_dir")
    archive_resolved = (
        _refuse_content_dir(pathlib.Path(archive_dir), "archive_dir")
        if archive_dir is not None
        else out_resolved
    )

    party_id = tip["party_id"].strip()
    actor = tip["actor"].strip()
    evidence_type = tip["evidence_type"].strip()
    date_str = tip["date"].strip()
    source_url = tip["source_url"].strip()
    statement_id = str(tip.get("statement_id") or "").strip()
    verbatim_excerpt = tip["verbatim_excerpt"].strip()
    context_note = str(tip.get("context_note") or "").strip()
    source_name = (
        str(tip.get("source_name") or "").strip()
        or f"{actor} ({evidence_type}, {date_str})"
    )

    window = (window_text or str(tip.get("window_text") or "") or verbatim_excerpt).strip()
    normed_window = ve.norm(window)
    for frag in ve.fragments(verbatim_excerpt):
        if frag not in normed_window:
            raise ValueError(
                "window_text inneholder ikke det ordrette sitatet etter normalisering"
            )

    fetched_date = (fetched_at or datetime.date.today().isoformat()).strip()
    if not ISO_DATE_RE.match(fetched_date):
        raise ValueError(f"fetched_at må ha formatet YYYY-MM-DD (fikk {fetched_date!r})")
    datetime.date.fromisoformat(fetched_date)

    window_bytes = window.encode("utf-8")
    digest = hashlib.sha256(window_bytes).hexdigest()
    tip_id = f"ev-{date_str}-{party_id}-{evidence_type}-{digest[:8]}"

    archive_record = {
        "id": tip_id,
        "url": source_url,
        "source_url": source_url,
        "fetched_at": fetched_date,
        "sha256": digest,
        "document_sha256": digest,
        "document_bytes": len(window_bytes),
        "verbatim_excerpt": verbatim_excerpt,
        "window_text": window,
        "party_id": party_id,
        "actor": actor,
        "date": date_str,
        "evidence_type": evidence_type,
        "statement_id": statement_id,
        "context_note": context_note,
    }

    staged_evidence = {
        "id": tip_id,
        "statement_id": statement_id or "TODO: utsagn-XX",
        "party_id": party_id,
        "actor": actor,
        "date": date_str,
        "evidence_type": evidence_type,
        # Canonical evidence_class enforced by internal/data/loader.go and
        # tools/autopilot/gate.py for a party's or officeholder's own statement.
        "evidence_class": "partiets_begrunnelse",
        "scan_summary": "TODO: kort oppsummering i én setning etter kildekontroll",
        "claim_action": "TODO: beskriv konkret offentlig uttalelse / påstand etter gjennomgang",
        "verbatim_excerpt": verbatim_excerpt,
        "status": "TODO: offentlig_uttalelse",
        "position": "TODO: -2 | -1 | 0 | 1 | 2 (eller fjern feltet hvis ikke kodet)",
        "source_tier": "C",
        "source_name": source_name,
        "source_url": source_url,
        "claim_confidence": "usikkert",
        "context_note": context_note or "TODO: nøktern kontekst rundt uttalelsen",
        "retrieved_at": fetched_date,
    }

    archive_path = archive_resolved / f"{tip_id}.archive.json"
    yaml_path = out_resolved / f"{tip_id}.yaml"

    archive_json = json.dumps(archive_record, ensure_ascii=False, indent=2) + "\n"
    yaml_header = (
        "# Staged Tier-C tip skeleton — review all TODO fields against the primary source\n"
        "# before running tools/autopilot/gate.py and tools/autopilot/promote.py.\n"
        f"# Archive SHA-256: {digest}\n"
    )
    yaml_body = yaml_header + yaml.safe_dump(
        staged_evidence, allow_unicode=True, sort_keys=False, width=100
    )

    _atomic_write_text(archive_path, archive_json)
    _atomic_write_text(yaml_path, yaml_body)

    return {
        "id": tip_id,
        "sha256": digest,
        "archive_path": str(archive_path),
        "yaml_path": str(yaml_path),
    }


def _load_tip_input(path_str: str) -> dict[str, Any]:
    if path_str == "-":
        raw = sys.stdin.read()
    else:
        raw = pathlib.Path(path_str).expanduser().read_text(encoding="utf-8")
    loaded = yaml.safe_load(raw)
    if not isinstance(loaded, dict):
        raise ValueError("Inndata må være et YAML- eller JSON-objekt")
    return loaded


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(
        description="Valider og arkiver tips om offentlige utsagn (presse / sosiale medier)."
    )
    ap.add_argument("--input", required=True, help="Sti til tipsfil (.yaml/.json) eller '-' for stdin")
    ap.add_argument("--out-dir", help="Målkatalog for staged Tier-C YAML (aldri internal/data/content/)")
    ap.add_argument("--archive-dir", default=None, help="Valgfri separat katalog for SHA-256 arkiv-JSON")
    ap.add_argument(
        "--statements-dir",
        default=str(DEFAULT_STATEMENTS_DIR),
        help="Katalog med utsagn-YAML for oppslag av statement_id",
    )
    ap.add_argument("--fetched-at", default=None, help="Overstyr arkiveringsdato (YYYY-MM-DD)")
    ap.add_argument("--check-only", action="store_true", help="Valider kun uten å skrive filer")
    args = ap.parse_args(argv)

    try:
        tip = _load_tip_input(args.input)
    except Exception as exc:  # noqa: BLE001
        print(f"FEIL ved lesing av inndata: {exc}", file=sys.stderr)
        return 1

    stmts_dir = pathlib.Path(args.statements_dir) if args.statements_dir else None
    errs = validate_tip(tip, statements_dir=stmts_dir)
    if errs:
        print("AVVIST:", file=sys.stderr)
        for e in errs:
            print(f"  - {e}", file=sys.stderr)
        return 1

    if args.check_only:
        print("OK: tipset er gyldig.")
        return 0

    if not args.out_dir:
        print("FEIL: --out-dir kreves når --check-only ikke er satt.", file=sys.stderr)
        return 2

    try:
        res = archive_tip(
            tip,
            out_dir=args.out_dir,
            archive_dir=args.archive_dir,
            statements_dir=stmts_dir,
            fetched_at=args.fetched_at,
        )
    except ValueError as exc:
        print(f"FEIL: {exc}", file=sys.stderr)
        return 1

    print(f"OK: arkivert {res['id']} (sha256={res['sha256']})")
    print(f"  archive: {res['archive_path']}")
    print(f"  staged:  {res['yaml_path']}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
