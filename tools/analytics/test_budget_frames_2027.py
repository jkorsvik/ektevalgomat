"""Offline unit tests for tools/analytics/build_budget_frames_2027.py.

Verifies:
- Table 3.2 extraction anchored strictly on m3_2-title..m3_3-title (ignoring any
  embedded hydration JSON after m3_3-title).
- Forslag nr. 84 and Forslag nr. 76-83 parsing from Stortinget JSON.
- Strict arithmetic verification: any krone mismatch fails and writes NOTHING.
- Canonical party ID enforcement ("rodt", never "r").
- IPv4-first cached fetch retry behavior on transient network errors.
"""

import json
import os
import pathlib
import socket
import tempfile
import unittest
from unittest import mock
import urllib.error

import build_budget_frames_2027 as bbf


def _make_table_3_2_html(area1_frp_cell="20 910 587 (-258 536)", sum_frp_cell="20 910 587 (-258 536)", num_areas=22):
    """Build a minimal synthetic Innst. 2 S HTML page with an m3_2-title section
    plus a fake React hydration JSON blob after m3_3-title."""
    rows_html = [
        "<tr><th>Komité</th><th>Nr.</th><th></th>"
        "<th>Prop. 1 S (2026-2027)</th>"
        "<th>A, SV (subs.), Sp og R</th>"
        "<th>FrP</th><th>H</th><th>SV</th><th>MDG</th><th>KrF</th><th>V</th></tr>"
    ]
    # Use simple exact numbers across 22 areas so sums match when uncorrupted
    prop_total = 0
    forlik_total = 0
    frp_total = 0
    h_total = 0
    sv_total = 0
    mdg_total = 0
    krf_total = 0
    v_total = 0

    for area in range(1, num_areas + 1):
        comm = "Testkomiteen" if area == 1 else ""
        if area == 1:
            prop = 21_169_123
            forlik = 21_192_972
            frp = 20_910_587
            h = 16_972_853
            sv = 21_095_623
            mdg = 21_191_123
            krf = 21_061_272
            v = 20_742_223
            frp_cell = area1_frp_cell
        else:
            prop = 1_000 * area
            forlik = prop + 100
            frp = prop - 50
            h = prop - 20
            sv = prop + 30
            mdg = prop + 40
            krf = prop - 10
            v = prop + 5
            frp_cell = f"{frp} ({frp - prop:+d})"

        prop_total += prop
        forlik_total += forlik
        frp_total += frp
        h_total += h
        sv_total += sv
        mdg_total += mdg
        krf_total += krf
        v_total += v

        def fmt(val, base):
            diff = val - base
            sign = "+" if diff > 0 else ""
            return f"{val} ({sign}{diff})"

        rows_html.append(
            f"<tr><td>{comm}</td><td>{area}</td><td>Område {area}</td>"
            f"<td>{prop}</td>"
            f"<td>{fmt(forlik, prop)}</td>"
            f"<td>{frp_cell}</td>"
            f"<td>{fmt(h, prop)}</td>"
            f"<td>{fmt(sv, prop)}</td>"
            f"<td>{fmt(mdg, prop)}</td>"
            f"<td>{fmt(krf, prop)}</td>"
            f"<td>{fmt(v, prop)}</td></tr>"
        )

    def fmt_sum(val, base):
        diff = val - base
        sign = "+" if diff > 0 else ""
        return f"{val} ({sign}{diff})"

    if sum_frp_cell is None:
        sum_frp_cell = fmt_sum(frp_total, prop_total)

    rows_html.append(
        f"<tr><td></td><td></td>"
        f"<td>Sum før lånetransaksjoner og overføringer til og fra Statens pensjonsfond utland</td>"
        f"<td>{prop_total}</td>"
        f"<td>{fmt_sum(forlik_total, prop_total)}</td>"
        f"<td>{sum_frp_cell}</td>"
        f"<td>{fmt_sum(h_total, prop_total)}</td>"
        f"<td>{fmt_sum(sv_total, prop_total)}</td>"
        f"<td>{fmt_sum(mdg_total, prop_total)}</td>"
        f"<td>{fmt_sum(krf_total, prop_total)}</td>"
        f"<td>{fmt_sum(v_total, prop_total)}</td></tr>"
    )

    hydration_trap = (
        '<script>window.__DATA__={"html":"\\u003ch2 id=\\"m3_2-title\\"\\u003e'
        '\\u003ctable\\u003e\\u003ctr\\u003e\\u003ctd\\u003eFAKE\\u003c/td\\u003e'
        '\\u003c/tr\\u003e\\u003c/table\\u003e"};</script>'
    )
    return (
        "<html><body>"
        "<h2 class='strtngt_tittel' id=\"m3_2-title\">3.2 Oversikt</h2>"
        "<table>" + "".join(rows_html) + "</table>"
        "<h2 class='strtngt_tittel' id=\"m3_3-title\">3.3 Neste</h2>"
        + hydration_trap
        + "</body></html>"
    )


def _make_forslag_payload(area1_kr=21_192_972_000, sum_override=None, num_areas=22):
    lines = ["I", "Rammevedtak", "", "Nr.\tBetegnelse\tKroner"]
    total = 0
    for area in range(1, num_areas + 1):
        val = area1_kr if area == 1 else (1_000 * area + 100) * 1000
        total += val
        val_str = f"{val:,}".replace(",", " ")
        lines.append(f"{area}\tOmråde {area} ...\t{val_str}")
    doc_total = sum_override if sum_override is not None else total
    tot_str = f"{doc_total:,}".replace(",", " ")
    lines.append(f"\tSum før lånetransaksjoner og overføringer til og fra Statens pensjonsfond utland\t{tot_str}")

    forslag_list = []
    for nr in range(76, 84):
        forslag_list.append({
            "forslag_betegnelse": (
                f"Forslag nr. {nr} fra Tuva Moflag på vegne av "
                "Arbeiderpartiet, Sosialistisk Venstreparti, Senterpartiet, Rødt og Miljøpartiet De Grønne"
            ),
            "forslag_paa_vegne_av_tekst": (
                "Arbeiderpartiet, Sosialistisk Venstreparti, Senterpartiet, Rødt og Miljøpartiet De Grønne:"
            ),
            "forslag_tekst": f"<div class='strtngt_forslag'><p>Tekst for forslag {nr}.</p></div>",
        })
    forslag_list.append({
        "forslag_betegnelse": (
            "Forslag nr. 84 fra Even A. Røed på vegne av "
            "Arbeiderpartiet, Sosialistisk Venstreparti, Senterpartiet og Rødt"
        ),
        "forslag_paa_vegne_av_tekst": (
            "Arbeiderpartiet, Sosialistisk Venstreparti, Senterpartiet og Rødt:"
        ),
        "forslag_tekst": "<div class='strtngt_forslag'><p>" + "\n".join(lines) + "</p></div>",
    })
    return {"voteringsforslag_liste": forslag_list}


def _make_vote_payloads():
    voteringer = {
        "sak_votering_liste": [
            {
                "sak_id": 200449,
                "votering_id": 28829,
                "vedtatt": True,
                "antall_for": 52,
                "antall_mot": 49,
                "antall_ikke_tilstede": 68,
                "votering_tema": "Forslag 76-84 samt romertallene III-LX.",
                "votering_tid": "/Date(1796672832167+0100)/",
            }
        ]
    }
    counts = {
        "A": (32, 0, 21),
        "SV": (5, 0, 4),
        "Sp": (5, 0, 4),
        "R": (5, 0, 4),
        "MDG": (5, 0, 3),
        "FrP": (0, 29, 18),
        "H": (0, 14, 10),
        "KrF": (0, 4, 3),
        "V": (0, 2, 1),
    }
    rows = []
    for pid, (n_for, n_mot, n_abs) in counts.items():
        for _ in range(n_for):
            rows.append({"representant": {"parti": {"id": pid}}, "votering": 2})
        for _ in range(n_mot):
            rows.append({"representant": {"parti": {"id": pid}}, "votering": 3})
        for _ in range(n_abs):
            rows.append({"representant": {"parti": {"id": pid}}, "votering": 1})
    return voteringer, {"voteringsresultat_liste": rows}


class TestBudgetFrames2027(unittest.TestCase):
    def test_parse_table_3_2_extracts_all_22_areas_and_ignores_hydration_json(self):
        html_doc = _make_table_3_2_html(sum_frp_cell=None)
        parsed = bbf.parse_table_3_2(html_doc)
        self.assertEqual(len(parsed["areas"]), 22)
        self.assertEqual(parsed["areas"][0]["area"], 1)
        self.assertEqual(parsed["areas"][0]["committee"], "Testkomiteen")
        # Committee propagates from area 1 to area 2 when blank
        self.assertEqual(parsed["areas"][1]["committee"], "Testkomiteen")
        self.assertEqual(parsed["areas"][0]["values"]["prop1s"]["amount_kr"], 21_169_123_000)
        self.assertEqual(parsed["areas"][0]["values"]["frp"]["change_kr"], -258_536_000)
        self.assertEqual(parsed["totals"]["values"]["frp"]["change_kr"],
                         sum(a["values"]["frp"]["change_kr"] for a in parsed["areas"]))

    def test_parse_forslag_84_and_76_to_83(self):
        payload = _make_forslag_payload()
        f84 = bbf.parse_forslag_84(payload)
        self.assertEqual(len(f84["areas"]), 22)
        self.assertEqual(f84["areas"][1], 21_192_972_000)
        self.assertEqual(f84["total_kr"], sum(f84["areas"].values()))
        proposals = bbf.parse_adopted_proposals(payload)
        self.assertEqual([p["number"] for p in proposals], list(range(76, 84)))
        for p in proposals:
            self.assertIn("rodt", p["parties"])
            self.assertNotIn("r", p["parties"])

    def test_canonical_party_ids_never_emit_r(self):
        html_doc = _make_table_3_2_html(sum_frp_cell=None)
        forslag = _make_forslag_payload()
        vots, res = _make_vote_payloads()
        doc = bbf.build_document(html_doc, vots, forslag, res)

        # Check every party ID across columns, vote breakdown, and proposals
        canonical = {"ap", "sv", "sp", "rodt", "mdg", "frp", "h", "krf", "v"}
        for col in doc["columns"]:
            if "party" in col:
                self.assertIn(col["party"], canonical)
                self.assertNotEqual(col["party"], "r")
            for pid in col.get("parties", []):
                self.assertIn(pid, canonical)
                self.assertNotEqual(pid, "r")
        vote_pids = [p["party"] for p in doc["vote"]["parties"]]
        self.assertEqual(set(vote_pids), canonical)
        self.assertNotIn("r", vote_pids)
        rodt_row = [p for p in doc["vote"]["parties"] if p["party"] == "rodt"][0]
        self.assertEqual(rodt_row["for"], 5)
        self.assertEqual(rodt_row["mot"], 0)
        self.assertEqual(rodt_row["ikke_tilstede"], 4)

    def test_arithmetic_mismatch_in_table_3_2_raises_and_writes_nothing(self):
        # Corrupt FrP sum by 1000 kr (1 tusen kr)
        bad_html = _make_table_3_2_html(sum_frp_cell="999 999 999 (+1)")
        forslag = _make_forslag_payload()
        vots, res = _make_vote_payloads()
        with tempfile.TemporaryDirectory() as td:
            out = pathlib.Path(td) / "rammer-2027.json"
            with self.assertRaises(bbf.VerificationError):
                doc = bbf.build_document(bad_html, vots, forslag, res)
                bbf.atomic_write_json(out, doc)
            self.assertFalse(out.exists())

    def test_arithmetic_mismatch_in_forslag_84_raises_and_writes_nothing(self):
        html_doc = _make_table_3_2_html(sum_frp_cell=None)
        bad_forslag = _make_forslag_payload(sum_override=123_456_789_000)
        vots, res = _make_vote_payloads()
        with tempfile.TemporaryDirectory() as td:
            out = pathlib.Path(td) / "rammer-2027.json"
            with self.assertRaises(bbf.VerificationError):
                doc = bbf.build_document(html_doc, vots, bad_forslag, res)
                bbf.atomic_write_json(out, doc)
            self.assertFalse(out.exists())

    def test_change_kr_mismatch_raises(self):
        # Area 1 prop1s=21169123, frp=20910587, true change=-258536, inject wrong change -258535
        bad_html = _make_table_3_2_html(area1_frp_cell="20 910 587 (-258 535)", sum_frp_cell=None)
        forslag = _make_forslag_payload()
        vots, res = _make_vote_payloads()
        with self.assertRaises(bbf.VerificationError):
            bbf.build_document(bad_html, vots, forslag, res)

    def test_vote_tally_mismatch_raises(self):
        html_doc = _make_table_3_2_html(sum_frp_cell=None)
        forslag = _make_forslag_payload()
        vots, res = _make_vote_payloads()
        vots["sak_votering_liste"][0]["antall_for"] = 51  # mismatch vs 52
        with self.assertRaises(bbf.VerificationError):
            bbf.build_document(html_doc, vots, forslag, res)

    def test_ipv4_fetch_retries_and_caches_atomically(self):
        with tempfile.TemporaryDirectory() as td:
            cache_dir = pathlib.Path(td)
            calls = {"n": 0}

            class _Resp:
                def __init__(self, data: bytes):
                    self._data = data
                def read(self):
                    return self._data
                def __enter__(self):
                    return self
                def __exit__(self, *args):
                    return False

            def fake_urlopen(req, timeout=60):
                calls["n"] += 1
                if calls["n"] == 1:
                    raise urllib.error.URLError(OSError(101, "Network is unreachable"))
                return _Resp(b'{"ok":true}')

            with mock.patch.object(bbf, "CACHE", cache_dir), \
                 mock.patch.object(bbf.urllib.request, "urlopen", side_effect=fake_urlopen), \
                 mock.patch.object(bbf.time, "sleep") as sleep_mock:
                body = bbf.fetch_bytes("https://data.stortinget.no/eksport/test?format=json", retries=3)
                self.assertEqual(body, b'{"ok":true}')
                self.assertEqual(calls["n"], 2)
                sleep_mock.assert_called_once()
                # Second call hits cache without calling urlopen again
                body2 = bbf.fetch_bytes("https://data.stortinget.no/eksport/test?format=json", retries=3)
                self.assertEqual(body2, b'{"ok":true}')
                self.assertEqual(calls["n"], 2)

    def test_ipv4_getaddrinfo_filter_prefers_af_inet(self):
        fake_results = [
            (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2001:db8::1", 443, 0, 0)),
            (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("193.69.165.1", 443)),
        ]
        filtered = bbf._prefer_ipv4(fake_results)
        self.assertEqual(len(filtered), 1)
        self.assertEqual(filtered[0][0], socket.AF_INET)


if __name__ == "__main__":
    unittest.main()
