"""Offline unit and regression tests for build_verv_index.py and build_verv_history.py.

Run:
    python3 -m pytest tools/analytics/test_verv_index.py
"""

from __future__ import annotations

import json
import pathlib
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import build_verv_index as B  # noqa: E402


def test_defaults_point_to_december_2026_snapshot():
    assert B.SNAPSHOT_DATE == "2026-12-12"
    assert B.SOURCE_URL == (
        "https://www.stortinget.no/globalassets/pdf/verv-og-okonomiske-interesser/"
        "arkiv_2026-2027/pr-12-desember-2026.pdf"
    )


def test_section_9a_debt_is_dropped_and_never_leaks_into_section_9():
    sample_text = "\n".join(
        [
            "Skjæran, Bjørnar (A, Nordland)",
            "",
            "§2    Styreverv mv.           Parlamentarisk leder Arbeiderpartiet - godtgjørelse",
            "§8    Eiendom i næring        Eier landbrukseiendommen Gnr 29, Bnr 2 i Lurøy kommune.",
            "§9    Selskapsinteresser      5 aksjer i Aldersund Allaktivitetshus AS.",
            "§9a   Gjeld i næringsvirksomhet                 Rammelån Sparebank 1 Helgeland, med ramme på kr.",
            "                              2.000.000,-. Lånet er sikret med pant i fast eiendom Gnr 29 Bnr 2.",
            "",
            "Midtun, Rune (FrP, Rogaland)",
            "§9    Selskapsinteresser      Det er 3000 aksjer i Rumasi Holding AS",
            "§9a   Gjeld i næringsvirksomhet               Gjeld i selskapet er 4 744 561.",
        ]
    )

    assert "gjeld" in B.DROP.values(), "§9a debt section must be listed in DROP"
    people, dropped = B.parse(sample_text)
    assert len(people) == 2
    assert dropped.get("gjeld") == 2, f"expected 2 dropped gjeld sections, got {dropped}"

    skjaeran = people[0]
    sec9 = [r for r in skjaeran["roles"] if r["section"] == 9]
    assert len(sec9) == 1
    assert "Aldersund Allaktivitetshus AS" in sec9[0]["text"]
    for leaked in ("Rammelån", "2.000.000", "Lånet", "pant", "Gjeld"):
        assert leaked not in sec9[0]["text"], f"§9a debt leaked into §9: {sec9[0]['text']!r}"


def test_page_footers_are_stripped_from_roles():
    sample_text = "\n".join(
        [
            "Bergstø, Kirsti (SV, Akershus)",
            "",
            "§2    Styreverv mv.            Leder i Sosialistisk Venstreparti (ikke lønnet)",
            "                                      Ajourført pr. 12. desember 2026                                    9",
            "",
            "Sand, Reidar (SV, Rogaland)",
            "§2    Styreverv mv.            Kommunestyrerepresentant, Suldal Kommune.",
            "34                                  Ajourført pr. 12. desember 2026",
            "                               Vararepresentant Fylkestinget.",
        ]
    )
    people, _ = B.parse(sample_text)
    assert len(people) == 2
    for person in people:
        for role in person["roles"]:
            assert "Ajourført pr." not in role["text"], (
                f"page footer leaked into {person['name']}: {role['text']!r}"
            )
    assert "Vararepresentant Fylkestinget." in people[1]["roles"][0]["text"]


def test_cli_flags_override_source_url_and_snapshot_date(monkeypatch):
    synthetic_text = "\n".join(
        f"Person{i}, Test (A, Oslo)\n§2    Styreverv mv.            Styremedlem Org {i} AS"
        for i in range(155)
    )

    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        pdf_path = tmp / "dummy.pdf"
        pdf_path.write_bytes(b"%PDF-1.4\n")
        out_path = tmp / "index.json"

        monkeypatch.setattr(B, "pdf_to_text", lambda _p: synthetic_text)
        monkeypatch.setattr(
            sys,
            "argv",
            [
                "build_verv_index.py",
                "--pdf",
                str(pdf_path),
                "--out",
                str(out_path),
                "--source-url",
                "https://example.com/custom.pdf",
                "--snapshot-date",
                "2026-12-01",
            ],
        )
        rc = B.main()
        assert rc == 0
        payload = json.loads(out_path.read_text(encoding="utf-8"))
        assert payload["source_url"] == "https://example.com/custom.pdf"
        assert payload["snapshot_date"] == "2026-12-01"
        assert payload["counts"]["people"] == 155
