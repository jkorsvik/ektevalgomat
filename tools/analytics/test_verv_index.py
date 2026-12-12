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


def test_sanitize_verv_text_strips_all_monetary_formats():
    # Currency before digits (including newline splits and ca.), ,- / .- suffixes,
    # spelled-out kroner, $, USD, EUR, Formueverdi/nåverdi/verdi, and bare amounts.
    cases = [
        (
            "selskapsinteresse",
            "KLASSEKAMPEN AS - 925 350 605 - 1 aksje til verdi av kr 1\n215,72\n"
            "PALESTINABUTIKKEN I BERGEN AS - 919 672 137 2 aksjer til\nen verdi av kr 5 479,48",
            ["KLASSEKAMPEN AS", "PALESTINABUTIKKEN I BERGEN AS"],
            ["1 215", "215,72", "5 479,48", "kr", "verdi"],
        ),
        (
            "lonnet_stilling",
            "Har for inntektsåret 2021 mottatt lønn fra Scanvulk AS, ca. kr 65\n000,-\n"
            "Lønn fra Styreverv i Svanvik Folkehøyskole, ca. kr 2 500.-",
            ["Scanvulk AS", "Svanvik Folkehøyskole", "2021"],
            ["kr", "65", "000,-", "2 500", ".-"],
        ),
        (
            "naering",
            'Har avtale med Kagge Forlag om å skrive memoarer, når tiden for det\n'
            'kommer. Boken kommer i november 2026 - forskudd utbetalt i 2026\n950.000,-',
            ["Kagge Forlag", "november 2026", "forskudd utbetalt i 2026"],
            ["950.000", ",-"],
        ),
        (
            "selskapsinteresse",
            "REC Silicon ASA 1373 aksjer kjøpt år 2022 nåverdi 521,-\n"
            "T1 Energy Inc 268 akjer kjøpt år 2022 nåverdi 20.467,-",
            ["REC Silicon ASA", "T1 Energy Inc"],
            ["521", "20.467", ",-", "nåverdi", "1373", "268", "aksjer", "akjer"],
        ),
        (
            "selskapsinteresse",
            "Selskap: 991 356 568 Furutangen Aktivitetssenter AS\n"
            "Selskapsform: Aksjeselskap\nAntall aksjer: 3\nFormueverdi: 5.217",
            ["Furutangen Aktivitetssenter AS", "991 356 568"],
            ["Formueverdi", "5.217", "Antall aksjer"],
        ),
        (
            "naering",
            "Oppdrag over 50.000 kroner:\nRoyalties overstiger 50 000 kroner.\n"
            "Honorar var på 64.000 kroner. Totalt 464729 kroner i 2022.",
            ["Oppdrag", "Royalties", "2022"],
            ["50.000", "50 000", "64.000", "464729", "kroner"],
        ),
        (
            "lonnet_stilling",
            "Deltakelse i Sommer i P2, utbetalt som lønn fra NRK. 12.000 kroner brutto.\n"
            "Honorar: 30.000 kroner. Reisetillegg NOK 4 500, EUR 300 og USD 250 / $ 120.",
            ["NRK", "Sommer i P2"],
            ["12.000", "30.000", "kroner", "NOK", "EUR", "USD", "$", "4 500", "300", "250", "120"],
        ),
        (
            "verv",
            "Styremedlem Schleppegrells Gate 22 Boligsameie. Årlig godtgjørelse\n5000,-\n"
            "Styreleder Årnes Vannverk, 2023- Årlig godtgjørelse 50.000,-. +\n"
            "møtegodtgjørelse 2000,- per møte (ca. 10 møter per år).\n"
            "Styremedlem Vangslia Alpinklubb. Årlig godtgjørelse på 5000 kroner.\n"
            "Styremedlem DSD Explore (mer enn 50.000 - gis direkte til Redd Barna)\n"
            "President i 1000 klubben (ulønnet)",
            [
                "Schleppegrells Gate 22 Boligsameie",
                "Årnes Vannverk",
                "Vangslia Alpinklubb",
                "DSD Explore",
                "Redd Barna",
                "1000 klubben",
            ],
            ["5000,-", "50.000", "2000,-", "5000 kroner", "50.000", "kroner", ",-"],
        ),
        (
            "naering",
            "Honorerte foredrag for Cappelen Damm, samlet mer enn 50.000 kr\n"
            "Salg av bokrettigheter Min Skyld til Viaplay/Global - mer enn kr.\n50.000, og fornyelse\n"
            "Honorert for TV-program TVNorge over 50.000 (2009)\n"
            "Småkraftverk: eingangsbeløp på 200 000 i vederlag, og deretter ei fast inntekt mellom 50 000-60 000 pr år.\n"
            "ENK: Karsten Østeberg (02.100 Skogskjøtsel og andre skogbruksaktiviteter)",
            ["Cappelen Damm", "Viaplay/Global", "TVNorge", "2009", "Småkraftverk", "02.100"],
            ["50.000", "200 000", "60 000", "kr"],
        ),
        (
            "selskapsinteresse",
            "SafetyWing. Antall aksjer: 2 093 873 (verdsatt av Carta Valuations\n"
            "LLC til 0.04$ per aksje, per 31.12.25)\n"
            "REC Silicon sommeren 2026 (Antall: 370 341) til 0,24 kr aksjen.\n"
            "Kongsberg gruppen -17 798 - 55 stk\nAker Horizons - 27 kr - 68 stk\n"
            "Equinor - 1254 - 5 stk\nmowi - 215kr . 1 stk",
            ["SafetyWing", "REC Silicon", "Kongsberg gruppen", "Aker Horizons", "Equinor", "mowi"],
            ["2 093 873", "0.04", "$", "370 341", "0,24", "kr", "17 798", "1254", "27", "215", "stk", "aksjer"],
        ),
    ]
    for kind, raw, must_keep, must_strip in cases:
        cleaned = B.sanitize_verv_text(kind, raw)
        for k in must_keep:
            assert k in cleaned, f"{kind}: expected {k!r} to be preserved in {cleaned!r}"
        for s in must_strip:
            if s == "kr":
                import re

                assert not re.search(r"(?i)\bkr\.?\b|\d\s*kr\b", cleaned), (
                    f"{kind}: expected currency {s!r} to be stripped from {cleaned!r}"
                )
            else:
                assert s not in cleaned, f"{kind}: expected {s!r} to be stripped from {cleaned!r}"
        assert "()" not in cleaned and "( )" not in cleaned, f"empty parens left in {cleaned!r}"


def test_sanitize_verv_text_selskapsinteresse_strips_shares_pct_and_keeps_company_digits():
    raw = (
        "Anthope AS, 33 pst. - 132 av 400 aksjer (B-aksjer uten stemmerett)\n"
        "SPAREBANK 1 SMN, 1440 aksjer.\n"
        "DI Norge II (aksjefond) 21,5584 andeler.\n"
        "Sundrevegen 86 as, 3570 Ål\nStyreleder og aksjonær (50%)\n"
        "5th Planet Games 4000 aksjer\n"
        "Haslevangen 14 F-G AS, 510 000 aksjer (100%)\n"
        "K8 og K9 Holding AS, 425 aksjer (4,25%)\n"
        "Odfjell Technology Ltd, 24 av 39,5 mill aksjer, mindre enn 1 pst\n"
        "Aksjer i REC Silicon 22 204 stk\n"
        "137 Borregaard ASA\n"
        "Solstad maritime 508\n"
        "og 100 000 i Nykode Therapeutics\n"
        "862 grunnfondsbevis i Sunndal sparebank\n"
        "Eier 100% av TheHe AS\n"
        "Vaara AS: Eies 100 pst. av Tor Mikkel Wara.\n"
        "Aksje i Raumnes AS (Eierandel: mindre enn 1 %)\n"
        "Klima2020 10 aksjer"
    )
    cleaned = B.sanitize_verv_text("selskapsinteresse", raw)
    for company in (
        "Anthope AS",
        "SPAREBANK 1 SMN",
        "DI Norge II",
        "Sundrevegen 86 as",
        "5th Planet Games",
        "Haslevangen 14 F-G AS",
        "K8 og K9 Holding AS",
        "Odfjell Technology Ltd",
        "REC Silicon",
        "Borregaard ASA",
        "Solstad maritime",
        "Nykode Therapeutics",
        "Sunndal sparebank",
        "TheHe AS",
        "Vaara AS",
        "Raumnes AS",
        "Klima2020",
    ):
        assert company in cleaned, f"missing company {company!r} in {cleaned!r}"
    for leak in (
        "33 pst",
        "132",
        "400",
        "1440",
        "21,5584",
        "andeler",
        "50%",
        "4000",
        "510 000",
        "100%",
        "425",
        "4,25%",
        "39,5 mill",
        "1 pst",
        "22 204",
        "stk",
        "137",
        "508",
        "100 000",
        "862",
        "grunnfondsbevis",
        "100 pst",
        "1 %",
        "aksjer",
        "%",
        "pst",
    ):
        assert leak.lower() not in cleaned.lower(), f"leaked {leak!r} in {cleaned!r}"
    import re
    assert not re.search(r"(?i)\baksje\b", cleaned), f"leaked standalone 'aksje' in {cleaned!r}"
    assert "()" not in cleaned and "( )" not in cleaned


def test_sanitize_verv_text_redacts_family_and_parcel_while_preserving_orgs():
    sec3_family = B.sanitize_verv_text(
        "naering",
        "50% eier av Egeland & Andersen Holding AS sammen med kona\nNina Bø Egeland",
    )
    assert "Egeland & Andersen Holding AS" in sec3_family
    assert "kona" not in sec3_family.lower()
    assert "Nina Bø Egeland" not in sec3_family

    sec3_parcel = B.sanitize_verv_text("naering", "Gårdbruker Steinkjer kommune (GNR 189, BNR 2).")
    assert "Gårdbruker Steinkjer kommune" in sec3_parcel
    assert "GNR" not in sec3_parcel and "BNR" not in sec3_parcel

    sec9_family = B.sanitize_verv_text(
        "selskapsinteresse",
        "Fond (for mine to barn):\nDNB Barnefond A\n"
        "5 aksjer i Aldersund Allaktivitetshus AS. Selskapet har 2353 aksjer,\n"
        "slik at min eierandel er 0,21%. Min ektefelle Line Skjæran har også 5\n"
        "aksjer, det vil si samme eierandel.\n"
        "Eier 49% av aksjene i Gyllen AS, et lite familieselskap, hvor min\nsønn eier resterende 51%.\n"
        "Selskapsnavn: Scatec ASA. Antall aksjer 70 (min 16 år gamle sønn\n"
        "som eier de via hans ASK som står i mitt navn)\n"
        "Sundrevegen 86 as, 3570 Ål\nStyreleder og aksjonær (50%) (forretningsbygg arvet av min mor)\n"
        "Eg har vore styremedlem i Finnmark ishavsreker som er drifta av\nbroren min.\n"
        "Nielsenkaia AS\nOrganisasjonsnummer 982 956 625\nBossekopveien 51\n9513 Alta\n"
        "Min far Finn Diedrik Nielsen eier 938 aksjer.\n"
        "Min søster Marianne Nielsen eier 95 aksjer.\n"
        "Øvrige aksjer eies av min fars søskeebarn, mitt søskeebarn og mine søskenbarn.\n"
        "Nielsenkaia AS eier 30 stk aksjer i Orinor AS, organisasjonsnummer 983 251 463.",
    )
    for keep in (
        "DNB Barnefond A",
        "Aldersund Allaktivitetshus AS",
        "Gyllen AS",
        "Scatec ASA",
        "Sundrevegen 86 as",
        "Finnmark ishavsreker",
        "Nielsenkaia AS",
        "Orinor AS",
    ):
        assert keep in sec9_family, f"missing {keep!r} in {sec9_family!r}"
    for bad in (
        "mine to barn",
        "ektefelle",
        "Line Skjæran",
        "min sønn",
        "16 år gamle sønn",
        "min mor",
        "broren min",
        "Min far",
        "Finn Diedrik",
        "Min søster",
        "Marianne Nielsen",
        "søskeebarn",
        "søskenbarn",
        "Bossekopveien",
    ):
        assert bad.lower() not in sec9_family.lower(), f"leaked {bad!r} in {sec9_family!r}"

    # Org names containing "barna"/"barne" must stay intact in §2
    sec2_orgs = B.sanitize_verv_text(
        "verv",
        "Styremedlem DSD Explore - gis til Redd Barna\n"
        "SOS-barnebyer\n"
        "Styremedlem i Domkirkens barnehage AS\n"
        "Styremedlem, Kristiansand internasjonale barnefilmfestival\n"
        "Medlem av kommunestyret godtgjøres 40% av ordførers godtgjørelse",
    )
    for org in (
        "Redd Barna",
        "SOS-barnebyer",
        "Domkirkens barnehage AS",
        "Kristiansand internasjonale barnefilmfestival",
        "40%",
    ):
        assert org in sec2_orgs


def test_committed_verv_index_has_no_currency_share_family_or_parcel_leaks():
    import re

    idx_path = HERE.parents[1] / "internal/data/verv/index.json"
    data = json.loads(idx_path.read_text(encoding="utf-8"))

    money_re = re.compile(
        r"(?:\bkr\.?\s*\d|\d\s*kr\.?\b|\bkroner\b|,-|\d\.-|\$"
        r"|\b(?:USD|EUR|NOK)\s*\d|\d\s*(?:USD|EUR|NOK)\b"
        r"|Formueverdi|nåverdi|\b50[\s.]000\b|\b200[\s.]000\b)",
        re.IGNORECASE,
    )
    family_parcel_re = re.compile(
        r"(?:ektefelle|\bkona\b|min\s+sønn|mine\s+to\s+barn|min\s+mor\b|min\s+far\b"
        r"|min\s+søster|broren\s+min|søske?nbarn|\bGNR\b|\bBNR\b)",
        re.IGNORECASE,
    )
    sec9_share_re = re.compile(
        r"(?:%|pst\.?\b|\baksjer?\b|\baksjar\b|\bandeler\b|\bstk\.?\b|\bgrunnfondsbevis\b"
        r"|eierandel|Antall\s+aksjer)",
        re.IGNORECASE,
    )

    leaks: list[str] = []
    for p in data["people"]:
        for r in p["roles"]:
            txt = r["text"]
            if money_re.search(txt):
                leaks.append(f"{p['name']} §{r['section']} money: {txt!r}")
            if family_parcel_re.search(txt):
                leaks.append(f"{p['name']} §{r['section']} family/parcel: {txt!r}")
            if r["section"] == 9 and sec9_share_re.search(txt):
                leaks.append(f"{p['name']} §9 share/pct: {txt!r}")
            if re.search(r"\(\s*\)", txt):
                leaks.append(f"{p['name']} §{r['section']} empty parens: {txt!r}")

    assert not leaks, "Privacy/sanitization leaks in committed verv/index.json:\n" + "\n".join(leaks[:20])

