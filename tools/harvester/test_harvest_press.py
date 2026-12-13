"""Offline unit tests for tools/harvester/harvest_press.py (zero network calls)."""

from __future__ import annotations

import hashlib
import io
import json
import subprocess
import sys
import textwrap
import urllib.error
from pathlib import Path

import pytest
import yaml

HARVESTER_DIR = Path(__file__).resolve().parent
REPO_ROOT = HARVESTER_DIR.parents[1]
if str(HARVESTER_DIR) not in sys.path:
    sys.path.insert(0, str(HARVESTER_DIR))

import harvest_press as hp  # noqa: E402

EXPECTED_CANONICAL_PARTIES = {"ap", "frp", "h", "krf", "mdg", "rodt", "sp", "sv", "v"}


def _make_source(
    *,
    source_id: str = "test_src",
    party_id: str = "ap",
    name: str = "Test Press Room",
    kind: str = "rss",
    url: str = "https://example.no/nyheter",
    evidence_type: str = "pressemelding",
    source_tier: str = "C",
) -> hp.Source:
    return hp.Source(
        id=source_id,
        party_id=party_id,
        name=name,
        kind=kind,
        url=url,
        evidence_type=evidence_type,
        source_tier=source_tier,
    )


def _write_sources_yaml(path: Path, entries: list[dict]) -> Path:
    path.write_text(yaml.safe_dump({"sources": entries}, sort_keys=False, allow_unicode=True), encoding="utf-8")
    return path


def _full_nine_party_entries() -> list[dict]:
    return [
        {
            "id": f"{pid}_press",
            "party_id": pid,
            "name": f"Party {pid}",
            "kind": "html",
            "url": f"https://example.no/{pid}/nyheter",
            "evidence_type": "pressemelding",
            "source_tier": "C",
        }
        for pid in sorted(EXPECTED_CANONICAL_PARTIES)
    ]


# ---------------------------------------------------------------------------
# 1. Source registry & 9-party symmetry
# ---------------------------------------------------------------------------


def test_real_sources_yaml_passes_validation_and_has_all_9_canonical_parties():
    sources_path = HARVESTER_DIR / "sources.yaml"
    assert sources_path.exists(), "tools/harvester/sources.yaml must exist"

    sources = hp.load_sources(sources_path)
    hp.validate_party_symmetry(sources)

    party_ids = {s.party_id for s in sources if s.party_id}
    assert party_ids == EXPECTED_CANONICAL_PARTIES
    assert "r" not in party_ids

    source_ids = {s.id for s in sources}
    assert "regjeringen" in source_ids
    assert "stortinget_referater" in source_ids

    # Institutional sources use empty party_id.
    inst = {s.id: s for s in sources if s.party_id == ""}
    assert "regjeringen" in inst
    assert "stortinget_referater" in inst
    assert inst["stortinget_referater"].kind == "stortinget_json"
    assert inst["stortinget_referater"].evidence_type == "plenumsinnlegg"

    # No fragile social-media scraper domains allowed in sources.yaml.
    forbidden_hosts = ("x.com", "twitter.com", "facebook.com", "instagram.com", "tiktok.com")
    for src in sources:
        assert not any(host in src.url.lower() for host in forbidden_hosts), (
            f"unexpected social scraper URL in {src.id}: {src.url}"
        )

    raw_text = sources_path.read_text(encoding="utf-8")
    assert "/bidra" in raw_text


def test_load_sources_rejects_non_canonical_party_id_r(tmp_path: Path):
    entries = _full_nine_party_entries()
    for entry in entries:
        if entry["party_id"] == "rodt":
            entry["party_id"] = "r"
    path = _write_sources_yaml(tmp_path / "bad_r.yaml", entries)

    with pytest.raises(ValueError, match="non-canonical"):
        hp.load_sources(path)


def test_load_sources_rejects_missing_party_symmetry(tmp_path: Path):
    entries = [e for e in _full_nine_party_entries() if e["party_id"] != "mdg"]
    path = _write_sources_yaml(tmp_path / "missing_mdg.yaml", entries)

    with pytest.raises(ValueError, match="mdg"):
        hp.load_sources(path)


def test_validate_party_symmetry_rejects_unknown_party_and_missing_parties():
    incomplete = [_make_source(source_id="ap_only", party_id="ap")]
    with pytest.raises(ValueError, match="missing"):
        hp.validate_party_symmetry(incomplete)

    bad = [_make_source(source_id=f"s_{p}", party_id=p) for p in sorted(EXPECTED_CANONICAL_PARTIES)]
    bad.append(_make_source(source_id="bad_r", party_id="r"))
    with pytest.raises(ValueError, match="non-canonical"):
        hp.validate_party_symmetry(bad)


# ---------------------------------------------------------------------------
# 2. RSS 2.0, Atom, HTML, and Stortinget JSON parsers
# ---------------------------------------------------------------------------


def test_parse_rss_2_0_feed():
    rss_xml = b"""<?xml version="1.0" encoding="UTF-8"?>
    <rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
      <channel>
        <title>Partiets presserom</title>
        <item>
          <title>Vi vil ha kjernekraft i Norge &amp; lavere str&#248;mpris</title>
          <link>https://frp.no/nyheter/kjernekraft-2026</link>
          <pubDate>Tue, 14 Oct 2026 09:30:00 +0200</pubDate>
          <description>&lt;p&gt;Kort sammendrag om kjernekraft.&lt;/p&gt;</description>
          <content:encoded>&lt;p&gt;Full pressemelding om kjernekraft og forsyningssikkerhet.&lt;/p&gt;</content:encoded>
        </item>
      </channel>
    </rss>
    """
    src = _make_source(source_id="frp_presserom", party_id="frp", kind="rss", url="https://www.frp.no/nyheter")
    items = hp.parse_rss_or_atom(rss_xml, src)

    assert len(items) == 1
    item = items[0]
    assert item.source_id == "frp_presserom"
    assert item.party_id == "frp"
    assert item.title == "Vi vil ha kjernekraft i Norge & lavere strømpris"
    assert item.url == "https://frp.no/nyheter/kjernekraft-2026"
    assert item.published_at == "2026-10-14"
    assert item.summary == "Kort sammendrag om kjernekraft."
    assert "Full pressemelding om kjernekraft" in item.verbatim_text
    assert item.evidence_type == "pressemelding"
    assert item.source_tier == "C"


def test_parse_atom_feed():
    atom_xml = b"""<?xml version="1.0" encoding="utf-8"?>
    <feed xmlns="http://www.w3.org/2005/Atom">
      <title>Venstre Aktuelt</title>
      <entry>
        <title>Foresl&#229;r offentlig lobbyregister p&#229; Stortinget</title>
        <link rel="self" href="https://www.venstre.no/feed/1" />
        <link rel="alternate" href="/artikler/2026/lobbyregister/" />
        <published>2026-11-02T12:15:00Z</published>
        <summary>Venstre krever &#229;penhet om lobbyvirksomhet.</summary>
        <content type="html">&lt;p&gt;Venstre fremmer nytt forslag om offentlig lobbyregister.&lt;/p&gt;</content>
      </entry>
    </feed>
    """
    src = _make_source(source_id="v_presserom", party_id="v", kind="atom", url="https://www.venstre.no/artikler/")
    items = hp.parse_rss_or_atom(atom_xml, src)

    assert len(items) == 1
    item = items[0]
    assert item.party_id == "v"
    assert item.title == "Foreslår offentlig lobbyregister på Stortinget"
    assert item.url == "https://www.venstre.no/artikler/2026/lobbyregister/"
    assert item.published_at == "2026-11-02"
    assert item.summary == "Venstre krever åpenhet om lobbyvirksomhet."
    assert "offentlig lobbyregister" in item.verbatim_text


def test_parse_html_press_index_resolves_relative_urls():
    html_doc = """<!doctype html>
    <html lang="no">
      <body>
        <main>
          <article class="news-card">
            <time datetime="2026-10-20T08:00:00+02:00">20. okt 2026</time>
            <h2><a href="/aktuelt/krafteksport-og-statnett/">Strengere kontroll over krafteksport</a></h2>
            <p>Rødt vil innføre ny styringsmekanisme for krafteksporten.</p>
          </article>
          <article class="news-card">
            <h3><a href="utflyttingsskatt-strammes-inn">Vil beholde og tette hull i utflyttingsskatten</a></h3>
            <p>Rødt sier nei til å lempe på utflyttingsskatt.</p>
          </article>
        </main>
      </body>
    </html>
    """
    src = _make_source(source_id="rodt_presserom", party_id="rodt", kind="html", url="https://roedt.no/nyheter/")
    items = hp.parse_html_press_index(html_doc, "https://roedt.no/nyheter/", src)

    assert len(items) == 2
    assert items[0].url == "https://roedt.no/aktuelt/krafteksport-og-statnett/"
    assert items[0].published_at == "2026-10-20"
    assert items[0].title == "Strengere kontroll over krafteksport"
    assert "styringsmekanisme for krafteksporten" in items[0].summary

    assert items[1].url == "https://roedt.no/nyheter/utflyttingsskatt-strammes-inn"
    assert "utflyttingsskatt" in items[1].verbatim_text.lower()


def test_parse_stortinget_referater_json():
    payload = {
        "publikasjoner_liste": [
            {
                "id": "s261015",
                "sesjon_id": "2026-2027",
                "tittel": "Møte torsdag den 15. oktober 2026 — debatt om krafteksport og kjernekraft",
                "dato": "/Date(1792022400000+0200)/",
                "undertittel": "Plenumsdebatt om energipolitikk og strømpriser.",
                "type": 2,
            }
        ]
    }
    src = _make_source(
        source_id="stortinget_referater",
        party_id="",
        kind="stortinget_json",
        url="https://data.stortinget.no/eksport/publikasjoner?publikasjontype=referat&sesjonid=2026-2027&format=json",
        evidence_type="plenumsinnlegg",
    )
    items = hp.parse_stortinget_referater(payload, src)

    assert len(items) == 1
    item = items[0]
    assert item.source_id == "stortinget_referater"
    assert item.party_id == ""
    assert item.evidence_type == "plenumsinnlegg"
    assert item.published_at == "2026-10-15"
    assert "2026-2027/s261015" in item.url
    assert "kjernekraft" in item.verbatim_text.lower()


# ---------------------------------------------------------------------------
# 3. Dynamic Norwegian statement keyword loading & matching (æøå preserved)
# ---------------------------------------------------------------------------


def test_load_statement_keywords_covers_all_60_statements_and_preserves_aeoa():
    statements_dir = REPO_ROOT / "internal/data/content/statements"
    topics_path = HARVESTER_DIR / "topics.yaml"
    kw_map = hp.load_statement_keywords(statements_dir, topics_path)

    assert len(kw_map) == 60
    assert "utsagn-01" in kw_map
    assert "utsagn-06" in kw_map
    assert "utsagn-08" in kw_map
    assert "utsagn-58" in kw_map

    # æøå preserved literally in extracted keywords.
    all_kws = [kw for kws in kw_map.values() for kw in kws]
    assert any("åpen kildekode" in kw for kw in all_kws)
    assert any("nødnett" in kw for kw in all_kws)
    assert any("bredbåndsstøtte" in kw for kw in all_kws)

    # topics.yaml keywords merged in.
    assert "politisk reklame" in kw_map["utsagn-02"]
    assert "utenlandsk påvirkning" in kw_map["utsagn-04"]


def test_match_items_to_statements_matches_norwegian_topics():
    kw_map = hp.load_statement_keywords(
        REPO_ROOT / "internal/data/content/statements",
        HARVESTER_DIR / "topics.yaml",
    )
    items = [
        hp.PressItem(
            source_id="frp_presserom",
            party_id="frp",
            title="FrP vil åpne for kjernekraft i Norge",
            url="https://www.frp.no/nyheter/kjernekraft",
            published_at="2026-10-10",
            summary="Kjernekraft bør utredes raskt.",
            verbatim_text="FrP vil åpne for kjernekraft i Norge nå.",
            evidence_type="pressemelding",
            source_tier="C",
        ),
        hp.PressItem(
            source_id="v_presserom",
            party_id="v",
            title="Venstre krever offentlig lobbyregister",
            url="https://www.venstre.no/artikler/lobbyregister",
            published_at="2026-10-11",
            summary="Åpenhet om påvirkning på Stortinget.",
            verbatim_text="Venstre foreslår et obligatorisk lobbyregister for alle profesjonelle påvirkere.",
            evidence_type="pressemelding",
            source_tier="C",
        ),
        hp.PressItem(
            source_id="h_presserom",
            party_id="h",
            title="Høyre vil reversere innstrammingen i utflyttingsskatt",
            url="https://hoyre.no/aktuelt/utflyttingsskatt",
            published_at="2026-10-12",
            summary="Utflyttingsskatt skader norske gründere.",
            verbatim_text="Vi vil lempe på utflyttingsskatt for gründere som flytter ut.",
            evidence_type="pressemelding",
            source_tier="C",
        ),
        hp.PressItem(
            source_id="sp_presserom",
            party_id="sp",
            title="Senterpartiet krever ny styring av krafteksport",
            url="https://www.senterpartiet.no/aktuelt/krafteksport",
            published_at="2026-10-13",
            summary="Norge må ta tilbake kontrollen over krafteksport.",
            verbatim_text="Statnett må få klarere styringsmekanisme for krafteksport.",
            evidence_type="pressemelding",
            source_tier="C",
        ),
    ]

    leads = hp.match_items_to_statements(items, kw_map)
    by_party_stmt = {(lead.item.party_id, lead.statement_id) for lead in leads}

    assert ("frp", "utsagn-06") in by_party_stmt or ("frp", "utsagn-13") in by_party_stmt
    assert ("v", "utsagn-01") in by_party_stmt
    assert ("h", "utsagn-58") in by_party_stmt
    assert ("sp", "utsagn-08") in by_party_stmt


# ---------------------------------------------------------------------------
# 4. Pre-vote verbatim snapshot SHA-256 creation, idempotency, tamper detection
# ---------------------------------------------------------------------------


def test_archive_verbatim_snapshot_creates_is_idempotent_and_detects_tampering(tmp_path: Path):
    item = hp.PressItem(
        source_id="h_presserom",
        party_id="h",
        title="Høyre lover å fjerne utflyttingsskatt",
        url="https://hoyre.no/aktuelt/utflyttingsskatt-2026",
        published_at="2026-10-12",
        summary="Kort sammendrag.",
        verbatim_text="  Vi skal lempe på   utflyttingsskatten i neste stortingsperiode.\r\n",
        evidence_type="pressemelding",
        source_tier="C",
    )
    snap_dir = tmp_path / "snapshots"

    first = hp.archive_verbatim_snapshot(item, snap_dir, fetched_at="2026-10-12T10:00:00+00:00")
    assert first.created is True
    assert first.path.exists()
    assert hp.verify_verbatim_snapshot(first.path) is True

    saved = json.loads(first.path.read_text(encoding="utf-8"))
    expected_norm = "Vi skal lempe på utflyttingsskatten i neste stortingsperiode."
    expected_sha = hashlib.sha256(expected_norm.encode("utf-8")).hexdigest()
    assert saved["sha256"] == expected_sha
    assert saved["verbatim_text"] == expected_norm
    assert saved["url"] == item.url
    assert saved["party_id"] == "h"
    assert saved["source_id"] == "h_presserom"
    assert saved["fetched_at"] == "2026-10-12T10:00:00+00:00"

    # Second call with same (url, verbatim_text) must be idempotent and NOT overwrite.
    second = hp.archive_verbatim_snapshot(item, snap_dir, fetched_at="2026-10-15T12:00:00+00:00")
    assert second.created is False
    assert second.path == first.path
    assert second.sha256 == first.sha256
    still_saved = json.loads(first.path.read_text(encoding="utf-8"))
    assert still_saved["fetched_at"] == "2026-10-12T10:00:00+00:00"

    # Tamper with verbatim_text on disk -> verify returns False AND re-archive raises loudly.
    tampered = dict(still_saved)
    tampered["verbatim_text"] = "Vi sa aldri noe om utflyttingsskatten."
    first.path.write_text(json.dumps(tampered, ensure_ascii=False), encoding="utf-8")

    assert hp.verify_verbatim_snapshot(first.path) is False
    with pytest.raises(ValueError, match="tamper"):
        hp.archive_verbatim_snapshot(item, snap_dir)


# ---------------------------------------------------------------------------
# 5. Cross-matching staged leads against votes/index.json
# ---------------------------------------------------------------------------


def test_cross_match_votes_surfaces_party_side_for_and_mot(tmp_path: Path):
    votes_index = tmp_path / "index.json"
    votes_index.write_text(
        json.dumps(
            {
                "generated_at": "2026-12-08",
                "votes": [
                    {
                        "votering_id": 27001,
                        "unanimous": False,
                        "forslag": "Stortinget ber regjeringen etablere et offentlig lobbyregister for Stortinget.",
                        "parties": {"ap": "mot", "h": "mot", "v": "for", "rodt": "for"},
                        "cited_by": ["utsagn-01"],
                        "coded_parties": ["ap", "h", "v", "rodt"],
                        "session": "2025-2026",
                        "date": "2026-04-21",
                    },
                    {
                        "votering_id": 27002,
                        "unanimous": False,
                        "forslag": "Stortinget ber regjeringen legge frem forslag om statlig kontroll over kjernekraft.",
                        "parties": {"frp": "mot", "sv": "for", "ap": "mot"},
                        "cited_by": [],
                        "coded_parties": [],
                        "session": "2025-2026",
                        "date": "2026-05-12",
                    },
                ],
            },
            ensure_ascii=False,
        ),
        encoding="utf-8",
    )

    lead_ap = hp.MatchedLead(
        item=hp.PressItem(
            source_id="ap_presserom",
            party_id="ap",
            title="Ap ønsker full åpenhet om lobbyvirksomhet",
            url="https://www.arbeiderpartiet.no/aktuelt/lobby",
            published_at="2026-04-10",
            summary="Ap støtter åpenhet om lobbyregister.",
            verbatim_text="Ap er opptatt av åpenhet rundt lobbyregister.",
            evidence_type="pressemelding",
            source_tier="C",
        ),
        statement_id="utsagn-01",
        matched_keywords=("lobbyregister",),
    )
    lead_frp = hp.MatchedLead(
        item=hp.PressItem(
            source_id="frp_presserom",
            party_id="frp",
            title="FrP sier ja til kjernekraft",
            url="https://www.frp.no/nyheter/kjernekraft",
            published_at="2026-05-01",
            summary="Kjernekraft er fremtiden.",
            verbatim_text="FrP vil satse på kjernekraft i Norge.",
            evidence_type="pressemelding",
            source_tier="C",
        ),
        statement_id="utsagn-06",
        matched_keywords=("kjernekraft",),
    )

    cross = hp.cross_match_votes([lead_ap, lead_frp], votes_index)

    by_key = {(m.lead.item.party_id, m.votering_id): m for m in cross}
    assert ("ap", 27001) in by_key
    assert by_key[("ap", 27001)].party_side == "mot"
    assert by_key[("ap", 27001)].vote_date == "2026-04-21"
    assert "lobbyregister" in by_key[("ap", 27001)].forslag_excerpt.lower()

    assert ("frp", 27002) in by_key
    assert by_key[("frp", 27002)].party_side == "mot"
    assert "kjernekraft" in by_key[("frp", 27002)].forslag_excerpt.lower()


# ---------------------------------------------------------------------------
# 6. Staging safety gate & staged report / YAML skeleton output
# ---------------------------------------------------------------------------


def test_write_staged_outputs_refuses_internal_data_content_path():
    forbidden_dirs = [
        REPO_ROOT / "internal/data/content",
        REPO_ROOT / "internal/data/content/evidence",
        REPO_ROOT / "internal/data/content/evidence/sub",
    ]
    for bad_dir in forbidden_dirs:
        with pytest.raises(ValueError, match="refusing to write"):
            hp.write_staged_outputs([], [], bad_dir)


def test_write_staged_outputs_writes_markdown_and_valid_todo_skeletons(tmp_path: Path):
    item = hp.PressItem(
        source_id="v_presserom",
        party_id="v",
        title="Venstre vil ha offentlig lobbyregister",
        url="https://www.venstre.no/artikler/lobbyregister-2026",
        published_at="2026-10-14",
        summary="Venstre foreslår lobbyregister.",
        verbatim_text="Venstre vil innføre et offentlig lobbyregister.",
        evidence_type="pressemelding",
        source_tier="C",
    )
    lead = hp.MatchedLead(item=item, statement_id="utsagn-01", matched_keywords=("lobbyregister",))
    cross = [
        hp.VoteCrossMatch(
            lead=lead,
            votering_id=27001,
            vote_date="2026-04-21",
            party_side="for",
            forslag_excerpt="Stortinget ber regjeringen etablere et offentlig lobbyregister.",
            match_reason="cited_by",
        )
    ]
    snap = hp.archive_verbatim_snapshot(item, tmp_path / "snapshots", fetched_at="2026-10-14T08:00:00+00:00")
    out_dir = tmp_path / "report"

    report_path = hp.write_staged_outputs([lead], cross, out_dir, snapshots={item.url: snap})
    assert report_path == out_dir / "press-leads.md"
    assert report_path.exists()

    md = report_path.read_text(encoding="utf-8")
    assert "utsagn-01" in md
    assert "27001" in md
    assert snap.sha256[:12] in md

    skeletons = list((out_dir / "skeletons").glob("*.yaml"))
    assert len(skeletons) == 1
    parsed = yaml.safe_load(skeletons[0].read_text(encoding="utf-8"))
    assert parsed["statement_id"] == "utsagn-01"
    assert parsed["party_id"] == "v"
    assert parsed["source_tier"] == "C"
    assert parsed["evidence_type"] == "pressemelding"
    assert parsed["position"] is None
    assert "TODO" in parsed["id"]
    assert "TODO" in parsed["verbatim_excerpt"]
    assert "TODO" in parsed["context_note"]


# ---------------------------------------------------------------------------
# 7. HTTP retry discipline (never retry 400/404) & CLI --dry-run (zero network)
# ---------------------------------------------------------------------------


def test_fetch_url_never_retries_404_or_400(monkeypatch):
    for code in (400, 404):
        calls = 0

        def fake_urlopen(req, timeout=30):
            nonlocal calls
            calls += 1
            raise urllib.error.HTTPError(req.full_url, code, "Client Error", {}, io.BytesIO(b""))

        monkeypatch.setattr(hp, "_urlopen", fake_urlopen)
        monkeypatch.setattr(hp, "wait_for_slot", lambda: None)

        with pytest.raises(urllib.error.HTTPError) as exc_info:
            hp.fetch_url(f"https://example.no/status/{code}", tries=4)
        assert exc_info.value.code == code
        assert calls == 1, f"HTTP {code} must never be retried"


def test_cli_dry_run_exits_zero_with_zero_network_calls(monkeypatch, capsys):
    def explode(*args, **kwargs):
        raise AssertionError("network call must never happen during --dry-run")

    monkeypatch.setattr(hp, "_urlopen", explode)
    rc = hp.main(["--dry-run"])
    assert rc == 0
    captured = capsys.readouterr()
    assert "9/9" in captured.out
    assert "60" in captured.out


def test_cli_dry_run_subprocess_exits_zero():
    proc = subprocess.run(
        [sys.executable, str(HARVESTER_DIR / "harvest_press.py"), "--dry-run"],
        cwd=str(REPO_ROOT),
        capture_output=True,
        text=True,
        check=False,
    )
    assert proc.returncode == 0, proc.stderr
    assert "9/9" in proc.stdout


def test_parse_html_press_index_heading_fallback_without_article_tags():
    html_doc = """<html><body>
      <div class="list">
        <h3><a href="/nyheter/skolemat">SV krever gratis skolemat i grunnskolen</a></h3>
        <h3><a href="javascript:void(0)">Ignorer</a></h3>
      </div>
    </body></html>"""
    src = _make_source(source_id="sv_presserom", party_id="sv", kind="html", url="https://www.sv.no/aktuelt/")
    items = hp.parse_html_press_index(html_doc, "https://www.sv.no/aktuelt/", src)
    assert len(items) == 1
    assert items[0].url == "https://www.sv.no/nyheter/skolemat"
    assert items[0].title == "SV krever gratis skolemat i grunnskolen"


def test_archive_verbatim_snapshot_refuses_internal_data_content_path():
    item = hp.PressItem(
        source_id="ap_presserom",
        party_id="ap",
        title="Test",
        url="https://www.arbeiderpartiet.no/aktuelt/test",
        published_at="2026-10-10",
        summary="Test",
        verbatim_text="Test",
        evidence_type="pressemelding",
        source_tier="C",
    )
    with pytest.raises(ValueError, match="refusing to write"):
        hp.archive_verbatim_snapshot(item, REPO_ROOT / "internal/data/content/evidence")


def test_cross_match_votes_respects_date_window_and_evidence_id_mapping(tmp_path: Path):
    ev_dir = tmp_path / "evidence"
    ev_dir.mkdir()
    (ev_dir / "01-test.yaml").write_text(
        textwrap.dedent(
            """
            id: ev-2026-04-21-ap-lobby
            statement_id: utsagn-01
            party_id: ap
            """
        ),
        encoding="utf-8",
    )
    votes_index = tmp_path / "index.json"
    votes_index.write_text(
        json.dumps(
            {
                "generated_at": "2026-12-08",
                "votes": [
                    {
                        "votering_id": 27010,
                        "unanimous": False,
                        "forslag": "Stortinget vedtar presidentskapets tilråding.",
                        "parties": {"ap": "mot", "v": "for"},
                        "cited_by": ["ev-2026-04-21-ap-lobby"],
                        "coded_parties": ["ap"],
                        "session": "2025-2026",
                        "date": "2026-04-21",
                    },
                    {
                        "votering_id": 15000,
                        "unanimous": False,
                        "forslag": "Stortinget ber regjeringen vurdere lobbyregister.",
                        "parties": {"ap": "mot"},
                        "cited_by": [],
                        "coded_parties": [],
                        "session": "2020-2021",
                        "date": "2021-01-15",
                    },
                ],
            },
            ensure_ascii=False,
        ),
        encoding="utf-8",
    )
    lead = hp.MatchedLead(
        item=hp.PressItem(
            source_id="ap_presserom",
            party_id="ap",
            title="Ap om lobbyregister",
            url="https://www.arbeiderpartiet.no/aktuelt/lobby2",
            published_at="2026-04-10",
            summary="Lobbyregister",
            verbatim_text="Lobbyregister",
            evidence_type="pressemelding",
            source_tier="C",
        ),
        statement_id="utsagn-01",
        matched_keywords=("lobbyregister",),
    )

    cross = hp.cross_match_votes(
        [lead],
        votes_index,
        date_window_days=30,
        evidence_dir=ev_dir,
    )
    assert [m.votering_id for m in cross] == [27010]
    assert cross[0].match_reason == "cited_by"
    assert cross[0].party_side == "mot"


def test_fetch_url_retries_503_and_succeeds(monkeypatch):
    calls = 0

    class _FakeResp:
        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

        def read(self):
            return b"ok-payload"

    def fake_urlopen(req, timeout=30):
        nonlocal calls
        calls += 1
        if calls == 1:
            raise urllib.error.HTTPError(req.full_url, 503, "Service Unavailable", {}, io.BytesIO(b""))
        return _FakeResp()

    monkeypatch.setattr(hp, "_urlopen", fake_urlopen)
    monkeypatch.setattr(hp, "wait_for_slot", lambda: None)
    monkeypatch.setattr(hp.time, "sleep", lambda _: None)

    data = hp.fetch_url("https://example.no/flaky", tries=3)
    assert data == b"ok-payload"
    assert calls == 2


def test_cli_party_filter_rejects_r_and_accepts_rodt_dry_run(capsys):
    with pytest.raises(SystemExit) as exc_info:
        hp.main(["--dry-run", "--party", "r"])
    assert exc_info.value.code != 0

    rc = hp.main(["--dry-run", "--party", "rodt"])
    assert rc == 0
    out = capsys.readouterr().out
    assert "rodt_presserom" in out
    assert "selected sources: 1" in out


# ---------------------------------------------------------------------------
# 8. WordPress JSON, Stortinget sporsmal_liste party filter, SPA guard, Retry-After
# ---------------------------------------------------------------------------


def test_parse_wp_json_extracts_posts_and_skips_protected():
    payload = [
        {
            "id": 350375,
            "date": "2026-12-10T21:49:33",
            "link": "https://www.venstre.no/artikkel/2026/12/10/kjernekraft-og-kraftnett/",
            "title": {"rendered": "Venstre vil ha kjernekraft &amp; raskere nettutbygging"},
            "excerpt": {"rendered": "<p>Kort ingress om kjernekraft.</p>"},
            "content": {
                "rendered": "<p>Full tekst om kjernekraft og utslippsfrie energikilder.</p>",
                "protected": False,
            },
        },
        {
            "id": 350376,
            "date": "2026-12-09T10:00:00",
            "link": "https://www.venstre.no/artikkel/2026/12/09/privat/",
            "title": {"rendered": "Beskyttet: Internt notat"},
            "excerpt": {"rendered": ""},
            "content": {"rendered": "", "protected": True},
        },
    ]
    src = _make_source(
        source_id="v_presserom",
        party_id="v",
        kind="wp_json",
        url="https://www.venstre.no/wp-json/wp/v2/posts?per_page=20",
    )
    items = hp.parse_wp_json(payload, src)

    assert len(items) == 1
    item = items[0]
    assert item.source_id == "v_presserom"
    assert item.party_id == "v"
    assert item.title == "Venstre vil ha kjernekraft & raskere nettutbygging"
    assert item.url == "https://www.venstre.no/artikkel/2026/12/10/kjernekraft-og-kraftnett/"
    assert item.published_at == "2026-12-10"
    assert item.summary == "Kort ingress om kjernekraft."
    assert "Full tekst om kjernekraft" in item.verbatim_text


def test_parse_stortinget_sporsmal_filters_by_stortinget_party_code():
    payload = {
        "sesjon_id": "2026-2027",
        "sporsmal_liste": [
            {
                "id": 131684,
                "datert_dato": "/Date(1796722713459+0100)/",
                "tittel": "Vil statsråden innføre et nasjonalt konsesjonssystem for datasentre?",
                "sporsmal_fra": {
                    "fornavn": "Bjørnar",
                    "etternavn": "Moxnes",
                    "parti": {"id": "R", "navn": "Rødt"},
                },
                "emne_liste": [{"navn": "Energi"}, {"navn": "Datasentre"}],
            },
            {
                "id": 131685,
                "datert_dato": "/Date(1796722713459+0100)/",
                "tittel": "Spørsmål fra et annet parti.",
                "sporsmal_fra": {
                    "fornavn": "Ola",
                    "etternavn": "Nordmann",
                    "parti": {"id": "H", "navn": "Høyre"},
                },
                "emne_liste": [],
            },
        ],
    }
    src = hp.Source(
        id="rodt_presserom",
        party_id="rodt",
        name="Rødt — Skriftlige spørsmål",
        kind="stortinget_json",
        url="https://data.stortinget.no/eksport/skriftligesporsmal?sesjonid=2026-2027&format=json",
        evidence_type="uttalelse",
        source_tier="C",
        stortinget_party_code="R",
    )
    items = hp.parse_stortinget_referater(payload, src)

    assert len(items) == 1
    item = items[0]
    assert item.party_id == "rodt"
    assert item.evidence_type == "uttalelse"
    assert item.url == "https://www.stortinget.no/no/Saker-og-publikasjoner/Sporsmal/Skriftlige-sporsmal-og-svar/Skriftlig-sporsmal/?qid=131684"
    assert "konsesjonssystem for datasentre" in item.title.lower()
    assert "Bjørnar Moxnes" in item.summary
    assert item.published_at.startswith("2026-")


def test_load_sources_rejects_invalid_stortinget_party_code(tmp_path: Path):
    entries = _full_nine_party_entries()
    entries[0]["stortinget_party_code"] = "BOGUS"
    path = _write_sources_yaml(tmp_path / "bad_code.yaml", entries)

    with pytest.raises(ValueError, match="stortinget_party_code"):
        hp.load_sources(path)


def test_parse_html_press_index_ignores_spa_template_placeholders():
    html_doc = """<!doctype html>
    <html><body>
      <article class="articles__item">
        <a href="/nyheter/template"><h2 class="articles__title">@{ item.title }</h2></a>
        <p>{{ item.summary }}</p>
      </article>
      <article class="articles__item">
        <a href="/nyheter/ekte-sak"><h2>Ekte pressemelding om krafteksport</h2></a>
        <p>Kort sammendrag.</p>
      </article>
    </body></html>"""
    src = _make_source(source_id="frp_presserom", party_id="frp", kind="html", url="https://www.frp.no/nyheter")
    items = hp.parse_html_press_index(html_doc, "https://www.frp.no/nyheter", src)

    assert len(items) == 1
    assert items[0].title == "Ekte pressemelding om krafteksport"


def test_fetch_url_honors_retry_after_header_on_429(monkeypatch):
    calls = 0
    slept: list[float] = []

    class _FakeResp:
        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

        def read(self):
            return b"recovered"

    def fake_urlopen(req, timeout=30):
        nonlocal calls
        calls += 1
        if calls == 1:
            raise urllib.error.HTTPError(
                req.full_url,
                429,
                "Too Many Requests",
                {"Retry-After": "7"},
                io.BytesIO(b""),
            )
        return _FakeResp()

    monkeypatch.setattr(hp, "_urlopen", fake_urlopen)
    monkeypatch.setattr(hp, "wait_for_slot", lambda: None)
    monkeypatch.setattr(hp.time, "sleep", lambda sec: slept.append(sec))

    data = hp.fetch_url("https://example.no/rate-limited", tries=3)
    assert data == b"recovered"
    assert calls == 2
    assert slept == [7.0]


def test_load_statement_keywords_includes_arveavgift_and_every_statement_has_single_word_keyword():
    statements_dir = REPO_ROOT / "internal/data/content/statements"
    topics_path = HARVESTER_DIR / "topics.yaml"
    kw_map = hp.load_statement_keywords(statements_dir, topics_path)

    assert "arveavgift" in kw_map["utsagn-57"]
    assert "arveskatt" in kw_map["utsagn-57"]

    for stmt_id, kws in sorted(kw_map.items()):
        single_words = [kw for kw in kws if " " not in kw]
        assert single_words, f"{stmt_id} produced zero single-word keywords: {kws}"


