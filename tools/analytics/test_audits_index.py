"""Offline unit and regression tests for build_audits_index.py.

Run:
    python3 -m pytest tools/analytics/test_audits_index.py
"""

from __future__ import annotations

import json
import pathlib
import socket
import sys
import tempfile
import urllib.error

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import build_audits_index as bai  # noqa: E402


SAMPLE_RR_HTML = """
<html><body>
<a href="/rapporter-mappe/no-2026-2027/understottelse-av-militare-donasjoner-til-ukraina/">
  <article>
    <h2>Underst&#248;ttelse av milit&#230;re donasjoner til Ukraina</h2>
    <time datetime="08.12.2026">08.12.2026</time>
    <blockquote><p>Kort sammendrag av Ukraina-undersøkelsen.</p></blockquote>
    <div class="rr-search-result-meta">Forsvar / beredskap ·</div>
  </article>
</a>
<a href="/rapporter-mappe/no-2026-2027/navs-tilgangskontroller-og-logging/">
  <article>
    <h2>Navs tilgangskontroller og logging</h2>
    <time datetime="10.11.2026">10.11.2026</time>
    <blockquote><p>Kort sammendrag av Nav-rapporten.</p></blockquote>
    <div class="rr-search-result-meta">Digitalisering</div>
  </article>
</a>
<a href="/rapporter-mappe/no-2026-2027/rapportering-til-sametinget-for-2025/">
  <article>
    <h2>Rapportering til Sametinget for 2025</h2>
    <time datetime="19.11.2026">19.11.2026</time>
    <blockquote><p>Sametinget 2025.</p></blockquote>
    <div class="rr-search-result-meta">Kultur</div>
  </article>
</a>
<a href="/rapporter-mappe/no-2026-2027/oppfolging-av-forvaltningsrevisjoner-2026/">
  <article>
    <h2>Oppf&#248;lging av forvaltningsrevisjoner 2026</h2>
    <time datetime="10.11.2026">10.11.2026</time>
    <blockquote><p>Oppfølging.</p></blockquote>
    <div class="rr-search-result-meta">Offentlig forvaltning</div>
  </article>
</a>
<a href="/rapporter-mappe/no-2026-2027/forvaltning-av-forurensning-fra-nedlagte-gruver/">
  <article>
    <h2>Forvaltning av forurensning fra nedlagte gruver</h2>
    <time datetime="10.11.2026">10.11.2026</time>
    <blockquote><p>Gruver.</p></blockquote>
    <div class="rr-search-result-meta">Miljø</div>
  </article>
</a>
</body></html>
"""


def test_prefer_ipv4_and_fetch_retries_on_enetunreach_and_timeout(monkeypatch):
    addrs = [
        (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2a00:ed80:1::11", 443, 0, 0)),
        (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("85.88.67.11", 443)),
    ]
    preferred = bai._prefer_ipv4(addrs)
    assert all(r[0] == socket.AF_INET for r in preferred)

    class _FakeResp:
        def __init__(self, raw: bytes):
            self._raw = raw

        def read(self) -> bytes:
            return self._raw

        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

    attempts = {"n": 0}

    def fake_urlopen(req, timeout=30):
        attempts["n"] += 1
        if attempts["n"] == 1:
            raise urllib.error.URLError(OSError(101, "Network is unreachable"))
        if attempts["n"] == 2:
            raise TimeoutError("timed out")
        return _FakeResp(b'{"saker_liste": []}')

    monkeypatch.setattr(bai.urllib.request, "urlopen", fake_urlopen)
    monkeypatch.setattr(bai.time, "sleep", lambda _: None)

    got = bai.fetch_text("https://data.stortinget.no/eksport/saker?sesjonid=2026-2027&format=json")
    assert got == '{"saker_liste": []}'
    assert attempts["n"] == 3


def test_build_audits_doc_ingests_stortinget_doc3_and_deduplicates():
    saker_payload = {
        "saker_liste": [
            # Exact duplicate of RR's 2026-12-08 report -> must deduplicate cleanly
            {
                "id": 200571,
                "henvisning": "Dokument 3:4 (2026–2027)",
                "sist_oppdatert_dato": "/Date(1796684400000+0100)/",  # 2026-12-08
                "korttittel": "Riksrevisjonens undersøkelse av understøttelse av militære donasjoner til Ukraina",
                "tittel": "Riksrevisjonens undersøkelse av understøttelse av militære donasjoner til Ukraina",
                "komite": {"id": "KONTROLL", "navn": "Kontroll- og konstitusjonskomiteen"},
                "emne_liste": [{"navn": "Forsvar"}],
            },
            # Variant phrasing duplicate of Oppfølging av forvaltningsrevisjoner 2026
            {
                "id": 200501,
                "henvisning": "Dokument 3:1 (2026–2027)",
                "sist_oppdatert_dato": "/Date(1794265200000+0100)/",  # 2026-11-10
                "korttittel": "Riksrevisjonens oppfølging av forvaltningsrevisjoner som er behandlet av Stortinget",
                "tittel": "Riksrevisjonens oppfølging av forvaltningsrevisjoner som er behandlet av Stortinget",
                "komite": {"id": "KONTROLL", "navn": "Kontroll- og konstitusjonskomiteen"},
                "emne_liste": [],
            },
            # Distinct Stortinget Dokument 3 case (older RR report handled in 2026-2027) -> must be added
            {
                "id": 200386,
                "henvisning": "Dokument 3:19 (2025–2026), Innst. 61 S (2026-2027)",
                "sist_oppdatert_dato": "/Date(1795474800000+0100)/",  # 2026-11-24
                "korttittel": "Riksrevisjonens undersøkelse av Bane NORs eiendomsvirksomhet",
                "tittel": "Riksrevisjonens undersøkelse av Bane NORs eiendomsvirksomhet",
                "komite": {"id": "KONTROLL", "navn": "Kontroll- og konstitusjonskomiteen"},
                "emne_liste": [{"navn": "Samferdsel"}],
            },
            # Non-Dokument 3 case -> must be ignored
            {
                "id": 200576,
                "henvisning": "Dokument 8:71 S (2026-2027)",
                "sist_oppdatert_dato": "/Date(1796857200000+0100)/",
                "korttittel": "Representantforslag om kraftfulle grep",
                "komite": {"id": "JUSTIS", "navn": "Justiskomiteen"},
                "emne_liste": [],
            },
        ]
    }

    doc = bai.build_audits_doc(SAMPLE_RR_HTML, saker_payload, retrieved_at="2026-12-12")
    reports = doc["reports"]

    # 5 RR reports + 1 unique Doc3 (200386) = 6
    assert len(reports) == 6
    assert "not the whole archive" in doc["source"]["note"]
    assert "archive" in doc["not_collectable"]

    urls = [r["url"] for r in reports]
    assert len(urls) == len(set(urls))
    assert "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=200386" in urls
    assert "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=200571" not in urls
    assert "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=200501" not in urls
    assert "https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=200576" not in urls

    bane = next(r for r in reports if r["url"].endswith("p=200386"))
    assert bane["session"] == "no-2026-2027"
    assert bane["published"] == "2026-11-24"
    assert bane["title"] == "Riksrevisjonens undersøkelse av Bane NORs eiendomsvirksomhet"
    assert "Kontroll- og konstitusjonskomiteen" in bane["categories"]
    assert "Samferdsel" in bane["categories"]

    # Sorted newest published first
    dates = [r["published"] for r in reports]
    assert dates == sorted(dates, reverse=True)

    with tempfile.TemporaryDirectory() as td:
        out_path = pathlib.Path(td) / "audits" / "index.json"
        bai._write_json_atomic(out_path, doc)
        loaded = json.loads(out_path.read_text(encoding="utf-8"))
        assert len(loaded["reports"]) == 6
