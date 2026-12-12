"""Offline unit and privacy-guard tests for build_hearings_index.py.

Run:
    pytest tools/analytics/test_hearings_index.py
"""

from __future__ import annotations

import json
import pathlib
import socket
import sys
import urllib.error

import pytest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import build_hearings_index as bhi  # noqa: E402


def test_parse_oral_organisation_extracts_before_semicolon_only():
    org = bhi.parse_oral_organisation(
        "NÆRINGSLIVETS HOVEDORGANISASJON (NHO);Per Øyvind Langeland, næringspolitisk direktør;Nejra Macic, sjeføkonom",
        "08.30 - 08.40",
    )
    assert org == "NÆRINGSLIVETS HOVEDORGANISASJON (NHO)"
    for leaked in ("Per Øyvind", "Langeland", "Nejra", "Macic", "sjeføkonom", ";"):
        assert leaked not in org

    # Whitespace normalization
    org2 = bhi.parse_oral_organisation(
        "  LANDSORGANISASJONEN   I  NORGE (LO)  ; Kine Asper Vistnes, leder ",
        "08.40 - 08.50",
    )
    assert org2 == "LANDSORGANISASJONEN I NORGE (LO)"

    # Presenter suffix `v/ ...` inside pre-semicolon segment must also be stripped
    org3 = bhi.parse_oral_organisation(
        "Norad v/ direktør Gunn Jorid Roset;Bisittere:;Monica Svenskerud",
        "15.05 - 16.15",
    )
    assert org3 == "Norad"
    assert "Gunn" not in org3 and "Roset" not in org3


def test_parse_oral_organisation_skips_non_orgs_and_missing_time():
    # Empty tidsangivelse -> must be skipped even with semicolon
    assert bhi.parse_oral_organisation("JURISTFORBUNDET;Sverre Bromander, president", "") == ""
    assert bhi.parse_oral_organisation("JURISTFORBUNDET;Sverre Bromander, president", "   ") == ""

    # Missing semicolon -> must be skipped even with tidsangivelse
    assert bhi.parse_oral_organisation("Pause", "10.30 - 10.45") == ""
    assert bhi.parse_oral_organisation("Felles spørsmålsrunde", "09.00 - 09.30") == ""
    assert bhi.parse_oral_organisation("DEN NORSKE FORLEGGERFORENING", "10.00 - 10.10") == ""

    # Non-organisation schedule markers with semicolon must be skipped
    for label in (
        "Pause;10 min",
        "Pause for Stortingsmøte;Info",
        "Lunsj;Kantine",
        "Felles spørsmålsrunde;3 instanser",
        "Felles høring;Alle",
        "Innledning;Komitéleder",
        "Oppsummering;Komiteen",
        "Spørsmål;Alle",
        "Avslutning;Komitéleder",
        "Komitéleders innledning;Navn",
    ):
        assert bhi.parse_oral_organisation(label, "10.00 - 10.15") == "", f"should skip {label!r}"

    # Cancelled / absent entries must be skipped
    assert bhi.parse_oral_organisation("MARITIMT FORUM - MØTER IKKE, HAR MELDT FORFALL;Navn", "12.00 - 12.10") == ""
    assert bhi.parse_oral_organisation("KRAFTFYLKA - HAR MELDT FORFALL;Navn", "12.10 - 12.20") == ""

    # Individual minister / former official witnesses (not organisations) must be skipped
    assert bhi.parse_oral_organisation("Tidl. utviklingsminister Nikolai Astrup;Bisitter:;Råd", "09.05 - 10.30") == ""
    assert bhi.parse_oral_organisation("Utenriksminister Espen Barth Eide;Bisitter:;Råd", "17.45 - 18.55") == ""


def test_build_hearings_doc_separates_written_and_oral_counts_and_never_stores_tekst():
    hearings = [
        {
            "id": 10005954,
            "komite": {"id": "FINANS", "navn": "Finanskomiteen"},
            "horing_status": "Avholdt",
            "start_dato": "/Date(1791928800000+0200)/",
            "horing_sak_info_liste": [{"sak_id": 200281, "sak_korttittel": "Statsbudsjettet"}],
        },
        {
            "id": 10005899,
            "komite": {"id": "KOMMFORV", "navn": "Kommunal- og forvaltningskomiteen"},
            "horing_status": "Avholdt",
            "start_dato": "/Date(1791324000000+0200)/",
            "horing_sak_info_liste": [{"sak_id": 200280, "sak_korttittel": "Integrering"}],
        },
        {
            "id": 10005999,
            "komite": {"id": "ENERGI", "navn": "Energi- og miljøkomiteen"},
            "horing_status": "Avholdt",
            "start_dato": "/Date(1792015200000+0200)/",
            "horing_sak_info_liste": [{"sak_id": 200300, "sak_korttittel": "Klima"}],
        },
    ]

    def fake_subs(hid: int) -> dict:
        if hid == 10005954:
            return {
                "horingsinnspill_liste": [
                    {"organisasjon": "Fagforbundet", "dato": "/Date(1791842400000+0200)/", "tekst": "Hemmelig tekst"},
                    {"organisasjon": "Fellesforbundet", "dato": "/Date(1791842400000+0200)/", "tekst": "Personnavn her"},
                ]
            }
        if hid == 10005899:
            raise urllib.error.HTTPError("https://example.test", 500, "Internal Server Error", None, None)
        return {"horingsinnspill_liste": []}

    def fake_program(hid: int) -> dict:
        if hid == 10005954:
            return {
                "horingsprogram_liste": [
                    {
                        "dato": "/Date(1791928800000+0200)/",
                        "horingsprogram_element_liste": [
                            {"tidsangivelse": "", "tekst": "onsdag 14. oktober"},
                            {"tidsangivelse": "08.30 - 08.40", "tekst": "NÆRINGSLIVETS HOVEDORGANISASJON (NHO);Per Øyvind Langeland, direktør"},
                            {"tidsangivelse": "08.40 - 08.50", "tekst": "Fellesforbundet;Jørn Eggum, leder"},
                            {"tidsangivelse": "09.00 - 09.30", "tekst": "Felles spørsmålsrunde"},
                            {"tidsangivelse": "09.30 - 10.00", "tekst": "Pause for Stortingsmøte"},
                        ],
                    }
                ]
            }
        if hid == 10005999:
            return {
                "horingsprogram_liste": [
                    {
                        "dato": "/Date(1792015200000+0200)/",
                        "horingsprogram_element_liste": [
                            {"tidsangivelse": "10.00 - 10.10", "tekst": "Naturvernforbundet;Truls Gulowsen, leder"},
                            {"tidsangivelse": "10.10 - 10.20", "tekst": "Bellona;Frederic Hauge, stifter"},
                        ],
                    }
                ]
            }
        return {"horingsprogram_liste": []}

    doc = bhi.build_hearings_doc("2026-2027", hearings, fake_subs, fetch_program=fake_program)

    s = doc["summary"]
    assert s["hearings"] == 3
    assert s["hearings_with_submissions"] == 1
    assert s["hearings_http_500_no_data"] == 1
    assert s["submissions"] == 2
    assert s["distinct_organisasjoner"] == 2
    assert s["hearings_with_written"] == 1
    assert s["hearings_with_oral"] == 2
    assert s["oral_appearances"] == 4
    assert s["distinct_oral_organisasjoner"] == 4
    assert s["distinct_all_organisasjoner"] >= 4

    h_finans = next(h for h in doc["hearings"] if h["hearing_id"] == 10005954)
    assert h_finans["n_submissions"] == 2
    assert h_finans["n_oral"] == 2
    assert [x["organisasjon"] for x in h_finans["oral_organisations"]] == [
        "NÆRINGSLIVETS HOVEDORGANISASJON (NHO)",
        "Fellesforbundet",
    ]

    h_energi = next(h for h in doc["hearings"] if h["hearing_id"] == 10005999)
    assert h_energi["n_submissions"] == 0
    assert h_energi["n_oral"] == 2

    blob = json.dumps(doc, ensure_ascii=False)
    for forbidden in ('"tekst"', "Hemmelig tekst", "Personnavn her", "Per Øyvind", "Langeland", "Jørn Eggum", "Truls Gulowsen", "Frederic Hauge"):
        assert forbidden not in blob, f"leaked forbidden content {forbidden!r}"


def test_write_json_atomic_rejects_tekst(tmp_path):
    bad = {"hearings": [{"hearing_id": 1, "tekst": "should fail"}]}
    with pytest.raises(RuntimeError, match="tekst"):
        bhi._write_json_atomic(tmp_path / "out.json", bad)


def test_prefer_ipv4_prefers_af_inet():
    fake = [
        (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("::1", 443, 0, 0)),
        (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("85.88.67.11", 443)),
    ]
    res = bhi._prefer_ipv4(fake)
    assert len(res) == 1
    assert res[0][0] == socket.AF_INET
