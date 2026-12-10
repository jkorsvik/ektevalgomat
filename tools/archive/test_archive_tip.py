"""Offline unit, regression, and guard tests for tools/archive/archive_tip.py
and .github/ISSUE_TEMPLATE/tips-utsagn.yml.

Run:
    uv run --with pytest --with pyyaml pytest --rootdir=. -v tools/archive/test_archive_tip.py
"""

from __future__ import annotations

import hashlib
import json
import pathlib
import sys

import pytest
import yaml

HERE = pathlib.Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(ROOT / "tools/verify"))

import archive_tip as AT  # noqa: E402
import verify_excerpts as ve  # noqa: E402


def _valid_tip(**overrides) -> dict:
    base = {
        "party_id": "ap",
        "actor": "Jonas Gahr Støre (statsminister, Ap)",
        "evidence_type": "pressemelding",
        "date": "2026-04-15",
        "source_url": "https://www.regjeringen.no/no/aktuelt/pressemelding-eksempel/id3000001/",
        "statement_id": "utsagn-01",
        "verbatim_excerpt": (
            "Regjeringen vil sikre full åpenhet om møter mellom politisk ledelse "
            "og eksterne aktører i alle departementer."
        ),
        "context_note": "Uttalelse gitt i pressemelding i forbindelse med debatt om lobbyregister.",
    }
    base.update(overrides)
    return base


@pytest.mark.parametrize(
    ("evidence_type", "party_id", "source_url"),
    [
        (
            "pressemelding",
            "ap",
            "https://www.regjeringen.no/no/aktuelt/pressemelding-eksempel/id3000001/",
        ),
        (
            "sosiale_medier",
            "rodt",
            "https://bsky.app/profile/roedt.no/post/3lm9876543210987654",
        ),
        (
            "plenumsinnlegg",
            "v",
            "https://www.stortinget.no/no/Saker-og-publikasjoner/Publikasjoner/Referater/Stortinget/2025-2026/refs-202526-04-15/",
        ),
        (
            "uttalelse",
            "frp",
            "https://www.frp.no/nyheter/eksempel-uttalelse-2026",
        ),
    ],
)
def test_valid_tips_archive_atomically_with_sha256_and_tier_c_skeleton(
    tmp_path: pathlib.Path,
    evidence_type: str,
    party_id: str,
    source_url: str,
):
    tip = _valid_tip(
        party_id=party_id,
        evidence_type=evidence_type,
        source_url=source_url,
    )
    errs = AT.validate_tip(tip, statements_dir=ROOT / "internal/data/content/statements")
    assert errs == [], f"expected valid tip, got errors: {errs}"

    out_dir = tmp_path / "staging"
    archive_dir = tmp_path / "archive"
    result = AT.archive_tip(
        tip,
        out_dir=out_dir,
        archive_dir=archive_dir,
        statements_dir=ROOT / "internal/data/content/statements",
        fetched_at="2026-04-16",
    )

    archive_path = pathlib.Path(result["archive_path"])
    yaml_path = pathlib.Path(result["yaml_path"])
    assert archive_path.exists()
    assert yaml_path.exists()
    assert archive_path.parent == archive_dir
    assert yaml_path.parent == out_dir

    # Verify immutable SHA-256 archive window JSON
    archived = json.loads(archive_path.read_text(encoding="utf-8"))
    expected_sha = hashlib.sha256(archived["window_text"].encode("utf-8")).hexdigest()
    assert archived["sha256"] == expected_sha
    assert archived["document_sha256"] == expected_sha
    assert len(archived["sha256"]) == 64
    assert archived["url"] == source_url
    assert archived["fetched_at"] == "2026-04-16"
    assert archived["party_id"] == party_id
    assert archived["actor"] == tip["actor"]
    assert archived["date"] == tip["date"]
    assert archived["evidence_type"] == evidence_type
    assert archived["verbatim_excerpt"] == tip["verbatim_excerpt"]

    # Compatible with check_archive.py's verbatim fragment containment check
    normed_window = ve.norm(archived["window_text"])
    frags = ve.fragments(archived["verbatim_excerpt"])
    assert frags, "excerpt must yield at least one verifiable fragment"
    for frag in frags:
        assert frag in normed_window

    # Verify staged Tier-C evidence YAML skeleton with TODO markers for human review
    staged = yaml.safe_load(yaml_path.read_text(encoding="utf-8"))
    assert staged["id"] == result["id"]
    assert staged["party_id"] == party_id
    assert staged["statement_id"] == "utsagn-01"
    assert staged["evidence_type"] == evidence_type
    assert staged["source_tier"] == "C"
    assert staged["evidence_class"] == "partiets_begrunnelse"
    assert staged["source_url"] == source_url
    assert staged["verbatim_excerpt"] == tip["verbatim_excerpt"]
    assert "TODO" in str(staged["position"])
    assert "TODO" in str(staged["claim_action"])

    # No leftover temporary files from atomic write
    assert not list(out_dir.glob("*.tmp"))
    assert not list(archive_dir.glob("*.tmp"))


def test_rejects_non_canonical_party_id_including_r():
    for bad_party in ("r", "R", "roedt", "hoyre", "unknown", ""):
        errs = AT.validate_tip(_valid_tip(party_id=bad_party))
        assert errs, f"party_id={bad_party!r} must be rejected"
        assert any("party_id" in e for e in errs), errs

    r_errs = AT.validate_tip(_valid_tip(party_id="r"))
    assert any("rodt" in e for e in r_errs), f"should guide 'r' -> 'rodt': {r_errs}"


def test_rejects_invalid_evidence_type():
    for bad_type in ("rykte", "blogg", "votering", "", None):
        errs = AT.validate_tip(_valid_tip(evidence_type=bad_type))
        assert any("evidence_type" in e for e in errs), f"{bad_type!r}: {errs}"


def test_rejects_invalid_iso_dates():
    for bad_date in ("2026-02-30", "2026-04-31", "2026-13-01", "15.04.2026", "2026", ""):
        errs = AT.validate_tip(_valid_tip(date=bad_date))
        assert any("date" in e for e in errs), f"{bad_date!r}: {errs}"


def test_rejects_non_https_and_malformed_urls():
    for bad_url in (
        "http://www.regjeringen.no/pressemelding",
        "javascript:alert(1)",
        "data:text/html,<h1>x</h1>",
        "https://",
        "https:///no-host",
        "not-a-url",
        "mailto:test@example.com",
        "https://user:pass@example.com/post",
        "",
    ):
        errs = AT.validate_tip(_valid_tip(source_url=bad_url))
        assert any("source_url" in e for e in errs), f"{bad_url!r}: {errs}"


def test_rejects_empty_short_or_todo_actor_and_excerpt():
    for bad_actor in ("", "   ", "TODO: navn"):
        errs = AT.validate_tip(_valid_tip(actor=bad_actor))
        assert any("actor" in e for e in errs), f"{bad_actor!r}: {errs}"

    for bad_excerpt in (
        "",
        "   ",
        "For kort sitat.",
        "   Kort   med   mellomrom   ",
        "TODO: lim inn ordrett sitat fra pressemeldingen senere.",
    ):
        errs = AT.validate_tip(_valid_tip(verbatim_excerpt=bad_excerpt))
        assert any("verbatim_excerpt" in e for e in errs), f"{bad_excerpt!r}: {errs}"


def test_validates_statement_id_format_and_directory():
    # Omitting statement_id is allowed (human editor can assign later)
    assert AT.validate_tip(_valid_tip(statement_id="")) == []

    # Invalid syntax rejected
    for bad_stmt in ("utsagn-1", "utsagn-100", "sak-01", "utsagn-ab"):
        errs = AT.validate_tip(_valid_tip(statement_id=bad_stmt))
        assert any("statement_id" in e for e in errs), f"{bad_stmt!r}: {errs}"

    # Unknown statement_id rejected when statements_dir is supplied
    errs = AT.validate_tip(
        _valid_tip(statement_id="utsagn-99"),
        statements_dir=ROOT / "internal/data/content/statements",
    )
    assert any("statement_id" in e and "utsagn-99" in e for e in errs), errs


@pytest.mark.parametrize(
    "forbidden_key",
    [
        "adresse",
        "telefon",
        "familie",
        "helse",
        "fødselsdato",
        "privat_epost",
        "private_address",
        "phone",
        "health",
    ],
)
def test_rejects_forbidden_private_life_keys(forbidden_key: str):
    tip = _valid_tip()
    tip[forbidden_key] = "skal aldri lagres"
    errs = AT.validate_tip(tip)
    assert any("personvern" in e.lower() or "private" in e.lower() or forbidden_key in e for e in errs), errs

    # Nested forbidden key is also rejected
    nested_tip = _valid_tip(extra={forbidden_key: "skjult felt"})
    nested_errs = AT.validate_tip(nested_tip)
    assert nested_errs, f"nested forbidden key {forbidden_key!r} must be rejected"


@pytest.mark.parametrize(
    ("field", "value"),
    [
        (
            "context_note",
            "Ring politikeren på tlf 912 34 567 for kommentar om saken.",
        ),
        (
            "verbatim_excerpt",
            "Vi vil kjempe for skolen, ta kontakt på telefon: 41234567 for møter.",
        ),
        (
            "context_note",
            "Direktenummer +47 987 65 432 ble oppgitt i tråden.",
        ),
        (
            "context_note",
            "Send e-post til ola.nordmann@privat.no hvis du har spørsmål.",
        ),
        (
            "verbatim_excerpt",
            "Dette handler om skattepolitikk og person 01019012345 i saken.",
        ),
        (
            "context_note",
            "Fødselsnummer 120585 43210 må aldri arkiveres i noen fil.",
        ),
    ],
)
def test_rejects_inline_private_contact_and_fodselsnummer_patterns(field: str, value: str):
    errs = AT.validate_tip(_valid_tip(**{field: value}))
    assert errs, f"expected privacy rejection for {field}={value!r}"


def test_refuses_to_write_inside_internal_data_content(tmp_path: pathlib.Path):
    tip = _valid_tip()
    content_dir = ROOT / "internal/data/content"
    evidence_dir = content_dir / "evidence"

    for bad_dir in (content_dir, evidence_dir):
        with pytest.raises(ValueError, match="internal/data/content"):
            AT.archive_tip(tip, out_dir=bad_dir)

        with pytest.raises(ValueError, match="internal/data/content"):
            AT.archive_tip(tip, out_dir=tmp_path / "safe", archive_dir=bad_dir)

    # Even a symlink pointing into internal/data/content must be refused
    link = tmp_path / "sneaky_link"
    link.symlink_to(evidence_dir)
    with pytest.raises(ValueError, match="internal/data/content"):
        AT.archive_tip(tip, out_dir=link)


def test_archive_tip_rejects_invalid_tip_without_writing_files(tmp_path: pathlib.Path):
    out_dir = tmp_path / "out"
    with pytest.raises(ValueError):
        AT.archive_tip(_valid_tip(party_id="r"), out_dir=out_dir)
    assert not out_dir.exists() or not list(out_dir.iterdir())


def test_github_issue_form_tips_utsagn_is_valid_yaml_and_complete():
    form_path = ROOT / ".github/ISSUE_TEMPLATE/tips-utsagn.yml"
    assert form_path.exists(), ".github/ISSUE_TEMPLATE/tips-utsagn.yml is missing"

    data = yaml.safe_load(form_path.read_text(encoding="utf-8"))
    assert isinstance(data, dict)
    assert data["name"] == "Tips om offentlig utsagn (presse / sosiale medier)"
    assert "offentlig verv" in data["description"]
    assert "tips-utsagn" in (data.get("labels") or [])

    body = data.get("body")
    assert isinstance(body, list) and body

    by_id = {item["id"]: item for item in body if isinstance(item, dict) and "id" in item}
    expected_ids = {
        "party_id",
        "actor",
        "evidence_type",
        "date",
        "source_url",
        "statement_id",
        "verbatim_excerpt",
        "context_note",
        "public_office_confirm",
    }
    assert expected_ids.issubset(by_id.keys()), f"missing fields: {expected_ids - set(by_id)}"

    # All 9 canonical parties in party_id dropdown (no legacy "r")
    party_opts = by_id["party_id"]["attributes"]["options"]
    assert set(party_opts) == {"ap", "frp", "h", "krf", "mdg", "rodt", "sp", "sv", "v"}
    assert "r" not in party_opts

    # Evidence types dropdown
    ev_opts = by_id["evidence_type"]["attributes"]["options"]
    assert set(ev_opts) == {"pressemelding", "sosiale_medier", "plenumsinnlegg", "uttalelse"}

    # Required public-officeholder & privacy checkboxes
    confirm = by_id["public_office_confirm"]
    assert confirm["type"] == "checkboxes"
    opts = confirm["attributes"]["options"]
    assert len(opts) >= 3
    assert all(opt.get("required") is True for opt in opts)
    combined = " ".join(opt.get("label", "").lower() for opt in opts)
    assert "offentlig" in combined
    assert "privat" in combined
    assert "ordrett" in combined


def test_archive_tip_rejects_window_text_missing_verbatim_excerpt(tmp_path: pathlib.Path):
    tip = _valid_tip()
    with pytest.raises(ValueError, match="ordrette sitatet"):
        AT.archive_tip(
            tip,
            out_dir=tmp_path / "staged",
            window_text="Helt annen tekst som ikke inneholder det opprinnelige sitatet.",
        )


def test_cli_check_only_and_archive_end_to_end(tmp_path: pathlib.Path):
    tip_file = tmp_path / "tip.yaml"
    tip_file.write_text(yaml.safe_dump(_valid_tip(), allow_unicode=True), encoding="utf-8")

    # --check-only passes without writing files
    rc = AT.main(["--input", str(tip_file), "--check-only"])
    assert rc == 0

    # Full CLI archival writes both files
    staged_dir = tmp_path / "staged"
    archive_dir = tmp_path / "archive"
    rc = AT.main(
        [
            "--input",
            str(tip_file),
            "--out-dir",
            str(staged_dir),
            "--archive-dir",
            str(archive_dir),
            "--fetched-at",
            "2026-04-16",
        ]
    )
    assert rc == 0
    assert len(list(staged_dir.glob("*.yaml"))) == 1
    assert len(list(archive_dir.glob("*.archive.json"))) == 1

    # CLI rejects writing into internal/data/content
    rc_bad = AT.main(
        [
            "--input",
            str(tip_file),
            "--out-dir",
            str(ROOT / "internal/data/content/evidence"),
        ]
    )
    assert rc_bad == 1

