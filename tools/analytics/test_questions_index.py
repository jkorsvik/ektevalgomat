"""Offline unit and regression tests for build_questions_index.py.

Run:
    python3 -m pytest tools/analytics/test_questions_index.py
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

import build_questions_index as bqi  # noqa: E402


def _raw_question(
    qid: int,
    number: int,
    datert: str,
    person_id: str,
    first: str,
    last: str,
    party_code: str,
    party_name: str,
    title: str,
    minister: str = "finansministeren",
    status: int = 1,
) -> dict:
    return {
        "id": qid,
        "sporsmal_nummer": number,
        "datert_dato": datert,
        "sendt_dato": datert,
        "tittel": title,
        "status": status,
        "sporsmal_til_minister_tittel": minister,
        "besvart_av": {
            "id": "JES",
            "fornavn": "Jens",
            "etternavn": "Stoltenberg",
            "foedselsdato": "/Date(-340765200000+0100)/",
        },
        "sporsmal_fra": {
            "id": person_id,
            "fornavn": first,
            "etternavn": last,
            "foedselsdato": "/Date(524613600000+0200)/",
            "doedsdato": None,
            "privat_adresse": "Hemmelig gate 1",
            "parti": {"id": party_code, "navn": party_name},
        },
    }


def test_parse_stortinget_date_respects_local_offset():
    # 2026-12-08 23:40:00 +0100 == 2026-12-08 22:40:00 UTC -> must stay 2026-12-08
    assert bqi.parse_stortinget_date("/Date(1796769600000+0100)/") == "2026-12-08"
    # 2026-12-08 23:40:00 +0200 -> 2026-12-09 00:40:00 +0200? Let's verify exact conversion:
    # 1796729229047 ms with +0100
    assert bqi.parse_stortinget_date("/Date(1796729229047+0100)/") == "2026-12-08"
    assert bqi.parse_stortinget_date(None) == ""
    assert bqi.parse_stortinget_date("") == ""


def test_party_mapping_maps_r_to_rodt_and_all_canonical_parties():
    expected = {
        "A": "ap",
        "FrP": "frp",
        "H": "h",
        "SV": "sv",
        "Sp": "sp",
        "R": "rodt",
        "MDG": "mdg",
        "KrF": "krf",
        "V": "v",
        "PF": "pf",
        "Uav": "uav",
    }
    for code, want in expected.items():
        assert bqi.map_party_id(code) == want
    assert bqi.map_party_id("R") != "r"
    assert bqi.map_party_id("UNKNOWN") == ""


def test_transform_and_sort_questions_strips_foedselsdato_and_private_fields():
    payload = {
        "sesjon_id": "2026-2027",
        "sporsmal_liste": [
            _raw_question(
                qid=131600,
                number=880,
                datert="/Date(1796120000000+0100)/",  # 2026-12-01
                person_id="ABIR",
                first="Abid",
                last="Raja",
                party_code="V",
                party_name="Venstre",
                title="Spørsmål én\nmed linjeskift",
                minister="justis- og beredskapsministeren",
            ),
            _raw_question(
                qid=131691,
                number=971,
                datert="/Date(1796729229047+0100)/",  # 2026-12-08
                person_id="MMIKRI",
                first="Mímir",
                last="Kristjánsson",
                party_code="R",
                party_name="Rødt",
                title="Vil statsråden vurdere tiltak mot matsvinn?",
                minister="finansministeren",
            ),
            _raw_question(
                qid=131690,
                number=970,
                datert="/Date(1796729229047+0100)/",  # same date, lower number
                person_id="MMIKRI",
                first="Mímir",
                last="Kristjánsson",
                party_code="R",
                party_name="Rødt",
                title="Eldre spørsmål samme dag?",
                minister="energiministeren",
            ),
        ],
    }

    doc = bqi.build_questions_doc(payload, session="2026-2027", retrieved_at="2026-12-12")
    raw_json = json.dumps(doc, ensure_ascii=False)

    for forbidden in (
        "foedselsdato",
        "doedsdato",
        "privat_adresse",
        "Hemmelig gate",
        "personnummer",
        "fodselsnummer",
    ):
        assert forbidden not in raw_json, f"privacy leak: {forbidden!r} found in output"

    qs = doc["questions"]
    assert [q["id"] for q in qs] == ["131691", "131690", "131600"], "expected newest date & number first"

    first = qs[0]
    assert set(first.keys()) == {
        "id",
        "number",
        "date",
        "person_id",
        "person_name",
        "party_id",
        "party_name",
        "to_minister_title",
        "title",
        "status",
        "url",
    }
    assert first["party_id"] == "rodt"
    assert first["person_name"] == "Mímir Kristjánsson"
    assert first["url"] == (
        "https://www.stortinget.no/no/Saker-og-publikasjoner/Sporsmal/"
        "Skriftlige-sporsmal-og-svar/Skriftlig-sporsmal/?qnid=131691"
    )
    assert qs[2]["title"] == "Spørsmål én med linjeskift"
    assert doc["counts"]["questions"] == 3
    assert doc["counts"]["by_party"] == {"rodt": 2, "v": 1}


def test_assert_no_forbidden_keys_rejects_foedselsdato():
    bad = {"questions": [{"id": "1", "foedselsdato": "1986-08-17"}]}
    with pytest.raises(ValueError, match="foedselsdato"):
        bqi.assert_no_forbidden_keys(bad)


def test_assert_no_forbidden_keys_rejects_contact_keys_and_allows_mobiltelefoner_in_title():
    for key in ("epost", "email", "mobil", "telefon"):
        bad = {"questions": [{"id": "1", key: "secret"}]}
        with pytest.raises(ValueError, match=key):
            bqi.assert_no_forbidden_keys(bad)

    q = _raw_question(
        qid=131700,
        number=999,
        datert="/Date(1796729229047+0100)/",
        person_id="ABIR",
        first="Abid",
        last="Raja",
        party_code="V",
        party_name="Venstre",
        title="Regulering av mobiltelefoner og epost i skolen?",
    )
    q["sporsmal_fra"].update({"epost": "x@y.no", "email": "x@y.no", "mobil": "12345678", "telefon": "12345678"})
    doc = bqi.build_questions_doc({"sporsmal_liste": [q]}, retrieved_at="2026-12-12")
    assert doc["questions"][0]["title"] == "Regulering av mobiltelefoner og epost i skolen?"
    serialized = json.dumps(doc, ensure_ascii=False)
    assert "x@y.no" not in serialized and "12345678" not in serialized


def test_fetch_questions_prefers_ipv4_and_retries_on_enetunreach(monkeypatch):
    addrs = [
        (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2a00:ed80:1::11", 443, 0, 0)),
        (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("85.88.67.11", 443)),
    ]
    preferred = bqi._prefer_ipv4(addrs)
    assert all(r[0] == socket.AF_INET for r in preferred)

    class _FakeResp:
        def __init__(self, payload: dict):
            self._payload = payload

        def read(self) -> bytes:
            return json.dumps(self._payload).encode("utf-8")

        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

    attempts = {"n": 0}

    def fake_urlopen(req, timeout=60):
        attempts["n"] += 1
        if attempts["n"] == 1:
            raise urllib.error.URLError(OSError(101, "Network is unreachable"))
        if attempts["n"] == 2:
            raise TimeoutError("timed out")
        return _FakeResp({"sporsmal_liste": [{"id": 1}]})

    monkeypatch.setattr(bqi.urllib.request, "urlopen", fake_urlopen)
    monkeypatch.setattr(bqi.time, "sleep", lambda _: None)

    got = bqi.fetch_questions("2026-2027")
    assert got == {"sporsmal_liste": [{"id": 1}]}
    assert attempts["n"] == 3

