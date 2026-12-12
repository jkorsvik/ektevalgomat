#!/usr/bin/env python3
"""Offline unit tests for incremental vote index and person vote index builders.

All tests run completely offline (zero network calls) using mocked fetch/rows
helpers and temporary directories.
"""

from __future__ import annotations

import errno
import io
import json
import pathlib
import socket
import sys
import tempfile
import unittest
import urllib.error
from unittest import mock

ANALYTICS_DIR = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(ANALYTICS_DIR))

import build_person_vote_index as bpvi  # noqa: E402
import build_vote_index as bvi  # noqa: E402


def _rep_row(rep_id: str, party_api: str, fornavn: str, etternavn: str, code: int) -> dict:
    return {
        "representant": {
            "id": rep_id,
            "fornavn": fornavn,
            "etternavn": etternavn,
            "parti": {"id": party_api},
        },
        "votering": code,
    }


def _make_division(vid: int, session: str, date: str, rows: list[dict], sak_id: str = "200001") -> dict:
    doc = {
        "votering_id": vid,
        "unanimous": not rows,
        "forslag": f"Forslag for votering {vid}",
        "parties": bvi.role(rows),
        "cited_by": [],
        "coded_parties": [],
        "session": session,
        "date": date,
        "sak_id": sak_id,
        "sak_tittel": f"Sak {sak_id}",
    }
    um = bvi.unmapped(rows)
    if um:
        doc["unmapped_parties"] = um
    return doc


class TestFetchResilience(unittest.TestCase):
    def test_fetch_retries_transient_network_errors_and_ipv6_enetunreach(self) -> None:
        url = "https://data.stortinget.no/eksport/voteringsresultat?voteringid=99999&format=json"
        payload = {"voteringsresultat_liste": [{"votering": 2}]}

        class _FakeResp:
            def __init__(self, body: bytes) -> None:
                self._body = body

            def read(self) -> bytes:
                return self._body

            def __enter__(self):
                return self

            def __exit__(self, exc_type, exc, tb):
                return False

        errors = [
            OSError(errno.ENETUNREACH, "Network is unreachable"),
            urllib.error.URLError(OSError(errno.ENETUNREACH, "Network is unreachable")),
            TimeoutError("timed out"),
            urllib.error.HTTPError(url, 503, "Service Unavailable", {}, io.BytesIO(b"")),
            urllib.error.HTTPError(url, 429, "Too Many Requests", {}, io.BytesIO(b"")),
        ]
        calls = {"n": 0}

        def fake_urlopen(req, timeout=60):
            idx = calls["n"]
            calls["n"] += 1
            if idx < len(errors):
                raise errors[idx]
            return _FakeResp(json.dumps(payload).encode())

        sleeps: list[float] = []
        with tempfile.TemporaryDirectory() as td:
            with (
                mock.patch.object(bvi, "CACHE", pathlib.Path(td)),
                mock.patch.object(bvi, "wait_for_slot", lambda: None),
                mock.patch.object(bvi, "_urlopen", side_effect=fake_urlopen),
                mock.patch.object(bvi.time, "sleep", side_effect=lambda s: sleeps.append(s)),
            ):
                got = bvi.fetch(url, tries=8)

        self.assertEqual(got, payload)
        self.assertEqual(calls["n"], len(errors) + 1)
        self.assertEqual(len(sleeps), len(errors))
        self.assertTrue(all(s <= 30.0 for s in sleeps))

    def test_fetch_does_not_retry_client_404(self) -> None:
        url = "https://data.stortinget.no/eksport/votering?voteringid=1&format=json"
        calls = {"n": 0}

        def fake_urlopen(req, timeout=60):
            calls["n"] += 1
            raise urllib.error.HTTPError(url, 404, "Not Found", {}, io.BytesIO(b""))

        with tempfile.TemporaryDirectory() as td:
            with (
                mock.patch.object(bvi, "CACHE", pathlib.Path(td)),
                mock.patch.object(bvi, "wait_for_slot", lambda: None),
                mock.patch.object(bvi, "_urlopen", side_effect=fake_urlopen),
                mock.patch.object(bvi.time, "sleep", side_effect=AssertionError("must not sleep on 404")),
            ):
                with self.assertRaises(urllib.error.HTTPError) as ctx:
                    bvi.fetch(url, tries=6)
        self.assertEqual(ctx.exception.code, 404)
        self.assertEqual(calls["n"], 1)

    def test_fetch_use_cache_false_bypasses_stale_cache_and_updates_it(self) -> None:
        url = "https://data.stortinget.no/eksport/saker?sesjonid=2026-2027&format=json"
        old_payload = {"saker_liste": [{"id": 100}]}
        new_payload = {"saker_liste": [{"id": 100}, {"id": 101}]}

        class _FakeResp:
            def __init__(self, body: bytes) -> None:
                self._body = body

            def read(self) -> bytes:
                return self._body

            def __enter__(self):
                return self

            def __exit__(self, exc_type, exc, tb):
                return False

        calls = {"n": 0}

        def fake_urlopen(req, timeout=60):
            calls["n"] += 1
            return _FakeResp(json.dumps(new_payload).encode())

        with tempfile.TemporaryDirectory() as td:
            cache_dir = pathlib.Path(td)
            cache_file = cache_dir / bvi.hashlib.sha256(url.encode()).hexdigest()
            cache_file.write_text(json.dumps(old_payload))

            with (
                mock.patch.object(bvi, "CACHE", cache_dir),
                mock.patch.object(bvi, "wait_for_slot", lambda: None),
                mock.patch.object(bvi, "_urlopen", side_effect=fake_urlopen),
            ):
                self.assertEqual(bvi.fetch(url, use_cache=True), old_payload)
                self.assertEqual(calls["n"], 0)

                self.assertEqual(bvi.fetch(url, use_cache=False), new_payload)
                self.assertEqual(calls["n"], 1)

                # Cache file is now updated with the fresh response.
                self.assertEqual(bvi.fetch(url, use_cache=True), new_payload)
                self.assertEqual(calls["n"], 1)

    def test_ipv4_preferred_connection_tries_af_inet_first_and_falls_back(self) -> None:
        families_tried: list[int] = []

        class _FakeSock:
            def __init__(self, af, socktype, proto):
                self.af = af
                self.closed = False
                self.connected_to = None

            def settimeout(self, t):
                pass

            def bind(self, addr):
                pass

            def connect(self, sa):
                self.connected_to = sa

            def close(self):
                self.closed = True

        def fake_getaddrinfo(host, port, family=0, type=0):
            families_tried.append(family)
            if family == socket.AF_INET:
                return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("195.88.54.16", port))]
            if family == socket.AF_INET6:
                return [(socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2001:db8::1", port, 0, 0))]
            return []

        with (
            mock.patch.object(bvi.socket, "getaddrinfo", side_effect=fake_getaddrinfo),
            mock.patch.object(bvi.socket, "socket", side_effect=_FakeSock),
        ):
            sock = bvi._create_connection_ipv4_first(("data.stortinget.no", 443), timeout=10)

        self.assertEqual(families_tried, [socket.AF_INET])
        self.assertEqual(sock.af, socket.AF_INET)

        # Fallback to IPv6 when IPv4 has no A record.
        families_tried.clear()

        def fake_getaddrinfo_v6_only(host, port, family=0, type=0):
            families_tried.append(family)
            if family == socket.AF_INET:
                raise socket.gaierror(socket.EAI_NONAME, "no ipv4")
            return [(socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2001:db8::1", port, 0, 0))]

        with (
            mock.patch.object(bvi.socket, "getaddrinfo", side_effect=fake_getaddrinfo_v6_only),
            mock.patch.object(bvi.socket, "socket", side_effect=_FakeSock),
        ):
            sock2 = bvi._create_connection_ipv4_first(("ipv6-only.example", 443), timeout=10)

        self.assertEqual(families_tried, [socket.AF_INET, socket.AF_INET6])
        self.assertEqual(sock2.af, socket.AF_INET6)


class TestBuildVoteIndexIncremental(unittest.TestCase):
    def _write_evidence(self, ev_dir: pathlib.Path) -> None:
        ev_dir.mkdir(parents=True, exist_ok=True)
        # Cites existing vote 28601 (coded for ap) and new vote 28829 (coded for sv).
        (ev_dir / "ev-1.yaml").write_text(
            "id: ev-1\n"
            "party_id: ap\n"
            "position: 1\n"
            "source_name: Votering 28601\n"
        )
        (ev_dir / "ev-2.yaml").write_text(
            "id: ev-2\n"
            "party_id: sv\n"
            "position: 1\n"
            "source_name: https://www.stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/Voteringsoversikt/?p=1&dnid=1&vt=28829\n"
        )

    def _existing_index(self) -> dict:
        return {
            "generated_at": "2026-11-11",
            "votes": [
                {
                    "votering_id": 25000,
                    "unanimous": False,
                    "forslag": "Gammelt forslag 2025-2026",
                    "parties": {"ap": "for", "h": "mot"},
                    "cited_by": ["stale-ev"],
                    "coded_parties": ["h"],
                    "session": "2025-2026",
                    "date": "2026-03-10",
                },
                {
                    "votering_id": 28601,
                    "unanimous": False,
                    "forslag": "Tidlig 2026-2027 forslag",
                    "parties": {"ap": "for", "h": "mot"},
                    "cited_by": [],
                    "coded_parties": [],
                    "session": "",
                    "date": "",
                },
            ],
        }

    def test_incremental_preserves_history_fetches_only_new_and_refreshes_cites(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            ev_dir = root / "evidence"
            out_dir = root / "votes"
            out_dir.mkdir(parents=True)
            self._write_evidence(ev_dir)
            (out_dir / "index.json").write_text(json.dumps(self._existing_index(), indent=1) + "\n")

            fetch_calls: list[tuple[str, bool]] = []
            # 2026-10-20 -> 1792497600000 ms, 2026-12-07 -> 1796644800000 ms
            responses = {
                bvi.SAKER.format("2026-2027"): {
                    "saker_liste": [{"id": 90001, "korttittel": "Statsbudsjettet 2027", "tittel": "Statsbudsjettet 2027"}]
                },
                bvi.VOTERINGER.format(90001): {
                    "sak_votering_liste": [
                        {"votering_id": 28601, "votering_tid": "/Date(1792497600000+0200)/"},
                        {"votering_id": 28829, "votering_tid": "/Date(1796644800000+0100)/"},
                        {"votering_id": 28830, "votering_tid": "/Date(1796644800000+0100)/"},
                    ]
                },
                bvi.RESULTAT.format("28829"): {
                    "voteringsresultat_liste": [
                        _rep_row("AP1", "A", "A", "One", 2),
                        _rep_row("SV1", "SV", "S", "One", 2),
                        _rep_row("H1", "H", "H", "One", 3),
                    ]
                },
                bvi.FORSLAG.format("28829"): {
                    "voteringsforslag_liste": [{"forslag_tekst": "<p>Statsbudsjettet 2027</p>"}]
                },
                bvi.RESULTAT.format("28830"): {"voteringsresultat_liste": []},
                bvi.FORSLAG.format("28830"): {
                    "voteringsforslag_liste": [{"forslag_tekst": "Enstemmig vedtak"}]
                },
            }

            def fake_fetch(url: str, tries: int = 12, use_cache: bool = True) -> dict:
                fetch_calls.append((url, use_cache))
                if url not in responses:
                    raise AssertionError(f"unexpected URL fetched: {url}")
                return responses[url]

            with (
                mock.patch.object(bvi, "EVIDENCE", ev_dir),
                mock.patch.object(bvi, "OUT", out_dir),
                mock.patch.object(bvi, "fetch", side_effect=fake_fetch),
            ):
                rc = bvi.main(["--incremental", "--sessions", "2026-2027", "--workers", "1"])

            self.assertEqual(rc, 0)
            written = json.loads((out_dir / "index.json").read_text())
            by_vid = {v["votering_id"]: v for v in written["votes"]}
            self.assertEqual(sorted(by_vid), [25000, 28601, 28829, 28830])

            # Listings must bypass cache by default; immutable RESULTAT/FORSLAG must use cache.
            self.assertIn((bvi.SAKER.format("2026-2027"), False), fetch_calls)
            self.assertIn((bvi.VOTERINGER.format(90001), False), fetch_calls)
            self.assertIn((bvi.RESULTAT.format("28829"), True), fetch_calls)
            self.assertIn((bvi.FORSLAG.format("28829"), True), fetch_calls)

            # Existing historical vote was preserved and had stale citations cleared.
            self.assertEqual(by_vid[25000]["session"], "2025-2026")
            self.assertEqual(by_vid[25000]["cited_by"], [])
            self.assertEqual(by_vid[25000]["coded_parties"], [])

            # Existing 2026-2027 vote was NOT re-fetched, had citations refreshed, and empty date/session backfilled.
            self.assertEqual(by_vid[28601]["cited_by"], ["ev-1"])
            self.assertEqual(by_vid[28601]["coded_parties"], ["ap"])
            self.assertEqual(by_vid[28601]["date"], "2026-10-20")
            self.assertEqual(by_vid[28601]["session"], "2026-2027")
            self.assertEqual(by_vid[28601]["sak_id"], "90001")
            self.assertEqual(by_vid[28601]["sak_tittel"], "Statsbudsjettet 2027")

            # Newly fetched divided and unanimous votes are accurate.
            self.assertFalse(by_vid[28829]["unanimous"])
            self.assertEqual(by_vid[28829]["parties"], {"ap": "for", "sv": "for", "h": "mot"})
            self.assertEqual(by_vid[28829]["forslag"], "Statsbudsjettet 2027")
            self.assertEqual(by_vid[28829]["cited_by"], ["ev-2"])
            self.assertEqual(by_vid[28829]["coded_parties"], ["sv"])
            self.assertEqual(by_vid[28829]["date"], "2026-12-07")
            self.assertEqual(by_vid[28829]["session"], "2026-2027")
            self.assertEqual(by_vid[28829]["sak_id"], "90001")
            self.assertEqual(by_vid[28829]["sak_tittel"], "Statsbudsjettet 2027")

            self.assertTrue(by_vid[28830]["unanimous"])
            self.assertEqual(by_vid[28830]["parties"], {})
            self.assertEqual(by_vid[28830]["sak_id"], "90001")
            self.assertEqual(by_vid[28830]["sak_tittel"], "Statsbudsjettet 2027")

            # Historical 2025-2026 vote without sak_id stays compatible.
            self.assertNotIn("sak_id", by_vid[25000])

    def test_incremental_refuses_to_write_on_fetch_failure(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            ev_dir = root / "evidence"
            out_dir = root / "votes"
            out_dir.mkdir(parents=True)
            self._write_evidence(ev_dir)
            orig_text = json.dumps(self._existing_index(), indent=1) + "\n"
            (out_dir / "index.json").write_text(orig_text)

            def fake_fetch(url: str, tries: int = 12, use_cache: bool = True) -> dict:
                if url == bvi.SAKER.format("2026-2027"):
                    return {"saker_liste": [{"id": 90001}]}
                if url == bvi.VOTERINGER.format(90001):
                    return {
                        "sak_votering_liste": [
                            {"votering_id": 28829, "votering_tid": "/Date(1796644800000+0100)/"},
                        ]
                    }
                raise RuntimeError("simulated network outage")

            with (
                mock.patch.object(bvi, "EVIDENCE", ev_dir),
                mock.patch.object(bvi, "OUT", out_dir),
                mock.patch.object(bvi, "fetch", side_effect=fake_fetch),
            ):
                rc = bvi.main(["--incremental", "--sessions", "2026-2027", "--workers", "1"])

            self.assertNotEqual(rc, 0)
            self.assertEqual((out_dir / "index.json").read_text(), orig_text)

    def test_incremental_use_cached_listings_flag(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            ev_dir = root / "evidence"
            out_dir = root / "votes"
            out_dir.mkdir(parents=True)
            self._write_evidence(ev_dir)
            idx = self._existing_index()
            idx["votes"].append(
                {
                    "votering_id": 28829,
                    "unanimous": False,
                    "forslag": "Already present",
                    "parties": {"ap": "for"},
                    "cited_by": [],
                    "coded_parties": [],
                    "session": "2026-2027",
                    "date": "2026-12-07",
                }
            )
            (out_dir / "index.json").write_text(json.dumps(idx, indent=1) + "\n")

            seen: list[tuple[str, bool]] = []

            def fake_fetch(url: str, tries: int = 12, use_cache: bool = True) -> dict:
                seen.append((url, use_cache))
                if url == bvi.SAKER.format("2026-2027"):
                    return {"saker_liste": [{"id": 90001}]}
                if url == bvi.VOTERINGER.format(90001):
                    return {"sak_votering_liste": [{"votering_id": 28829}]}
                raise AssertionError(f"unexpected URL fetched: {url}")

            with (
                mock.patch.object(bvi, "EVIDENCE", ev_dir),
                mock.patch.object(bvi, "OUT", out_dir),
                mock.patch.object(bvi, "fetch", side_effect=fake_fetch),
            ):
                rc = bvi.main(
                    [
                        "--incremental",
                        "--use-cached-listings",
                        "--sessions",
                        "2026-2027",
                        "--workers",
                        "1",
                    ]
                )

            self.assertEqual(rc, 0)
            self.assertIn((bvi.SAKER.format("2026-2027"), True), seen)
            self.assertIn((bvi.VOTERINGER.format(90001), True), seen)

    def test_incremental_refuses_to_shrink_index(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            ev_dir = root / "evidence"
            out_dir = root / "votes"
            out_dir.mkdir(parents=True)
            self._write_evidence(ev_dir)
            idx = self._existing_index()
            # Duplicate existing entry creates len(existing_votes) > len(existing_by_vid),
            # exercising the monotone growth refusal guard when no new votes are added.
            idx["votes"].append(dict(idx["votes"][0]))
            idx["votes"].append(
                {
                    "votering_id": 28829,
                    "unanimous": False,
                    "forslag": "Already present",
                    "parties": {"ap": "for"},
                    "cited_by": [],
                    "coded_parties": [],
                    "session": "2026-2027",
                    "date": "2026-12-07",
                }
            )
            orig_text = json.dumps(idx, indent=1) + "\n"
            (out_dir / "index.json").write_text(orig_text)

            with (
                mock.patch.object(bvi, "EVIDENCE", ev_dir),
                mock.patch.object(bvi, "OUT", out_dir),
                mock.patch.object(bvi, "fetch", side_effect=AssertionError("must not fetch")),
            ):
                rc = bvi.main(["--incremental", "--workers", "1"])

            self.assertNotEqual(rc, 0)
            self.assertEqual((out_dir / "index.json").read_text(), orig_text)


class TestBuildPersonVoteIndexIncremental(unittest.TestCase):
    def _two_wave_dataset(self) -> tuple[list[dict], list[dict], dict[int, list[dict]]]:
        rows_by_vid = {
            # Wave 1: 2025-2026 divided vote with one H dissenter, one absent, one PF unmapped rep
            1001: [
                _rep_row("AP1", "A", "Anna", "Arbeider", 2),
                _rep_row("AP2", "A", "Arne", "Arbeider", 2),
                _rep_row("H1", "H", "Hanne", "Hoyre", 3),
                _rep_row("H2", "H", "Hans", "Hoyre", 3),
                _rep_row("H3", "H", "Henrik", "Hoyre", 3),
                _rep_row("H4", "H", "Hilde", "Hoyre", 3),
                _rep_row("H5", "H", "Helge", "Hoyre", 2),  # 1/5 <= 20% -> H line is mot, Helge deviates!
                _rep_row("SV1", "SV", "", "", 1),          # absent, blank name initially
                _rep_row("PF1", "PF", "Irene", "Ojala", 2),
            ],
            # Wave 1: 2025-2026 unanimous vote (empty rows)
            1002: [],
            # Wave 1: 2026-2027 split party vote (V is 1 for / 1 mot -> split, no deviation counted)
            1003: [
                _rep_row("AP1", "A", "Anna", "Arbeider", 2),
                _rep_row("V1", "V", "Vera", "Venstre", 2),
                _rep_row("V2", "V", "Viktor", "Venstre", 3),
            ],
            # Wave 2: 2026-2027 new divided vote: new rep FRP1 joins, SV1 gets name, AP2 deviates
            1004: [
                _rep_row("AP1", "A", "Anna", "Arbeider", 2),
                _rep_row("AP2", "A", "Arne", "Arbeider", 3),
                _rep_row("AP3", "A", "Astrid", "Arbeider", 2),
                _rep_row("AP4", "A", "Anders", "Arbeider", 2),
                _rep_row("AP5", "A", "Anette", "Arbeider", 2),
                _rep_row("SV1", "SV", "Sofie", "Sosialist", 2),
                _rep_row("FRP1", "FrP", "Frank", "Fremskritt", 3),
            ],
            # Wave 2: 2026-2027 unanimous vote
            1005: [],
        }
        wave1 = [
            _make_division(1001, "2025-2026", "2026-05-10", rows_by_vid[1001]),
            _make_division(1002, "2025-2026", "2026-05-11", rows_by_vid[1002]),
            _make_division(1003, "2026-2027", "2026-10-20", rows_by_vid[1003]),
        ]
        wave2 = wave1 + [
            _make_division(1004, "2026-2027", "2026-12-07", rows_by_vid[1004]),
            _make_division(1005, "2026-2027", "2026-12-07", rows_by_vid[1005]),
        ]
        return wave1, wave2, rows_by_vid

    def test_incremental_matches_full_rebuild_exactly_with_prev_index(self) -> None:
        wave1, wave2, rows_by_vid = self._two_wave_dataset()
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            idx2 = root / "index_wave2.json"
            full_out = root / "persons_full.json"
            inc_out = root / "persons_inc.json"

            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-08", "votes": wave2}))

            fetched_in_inc: list[int] = []

            def fake_rows(vid: int) -> list[dict]:
                return rows_by_vid[vid]

            def tracking_rows(vid: int) -> list[dict]:
                fetched_in_inc.append(vid)
                return rows_by_vid[vid]

            # 1. Full rebuild on Wave 1+2
            with mock.patch.object(bpvi, "rows_for", side_effect=fake_rows):
                rc_full = bpvi.main(["--index", str(idx2), "--out", str(full_out)])
            self.assertEqual(rc_full, 0)

            # 2. Full rebuild on Wave 1, then incremental update to Wave 2
            with mock.patch.object(bpvi, "rows_for", side_effect=fake_rows):
                rc_w1 = bpvi.main(["--index", str(idx1), "--out", str(inc_out)])
            self.assertEqual(rc_w1, 0)

            with mock.patch.object(bpvi, "rows_for", side_effect=tracking_rows):
                rc_inc = bpvi.main(
                    [
                        "--incremental",
                        "--index",
                        str(idx2),
                        "--prev-index",
                        str(idx1),
                        "--out",
                        str(inc_out),
                    ]
                )
            self.assertEqual(rc_inc, 0)

            # Only Wave 2 divisions were fetched during the incremental pass.
            self.assertEqual(fetched_in_inc, [1004, 1005])

            full_doc = json.loads(full_out.read_text())
            inc_doc = json.loads(inc_out.read_text())

            for key in (
                "divisions_in_party_index",
                "divisions_checked",
                "divisions_with_rows",
                "representative_rows",
                "party_line_mismatches",
                "persons",
            ):
                self.assertEqual(inc_doc[key], full_doc[key], f"mismatch on field {key}")

            # Sanity-check deviations, split non-deviation, name backfill, and multi-session tracking.
            self.assertEqual(inc_doc["persons"]["H5"]["deviation"], 1)
            self.assertEqual(inc_doc["persons"]["AP2"]["deviation"], 1)
            self.assertEqual(inc_doc["persons"]["V1"]["deviation"], 0)
            self.assertEqual(inc_doc["persons"]["V2"]["deviation"], 0)
            self.assertEqual(inc_doc["persons"]["SV1"]["name"], "Sofie Sosialist")
            self.assertEqual(inc_doc["persons"]["AP1"]["sessions"], ["2025-2026", "2026-2027"])
            self.assertEqual(inc_doc["party_line_mismatches"], 0)

    def test_incremental_matches_full_rebuild_using_tallied_max_votering_id(self) -> None:
        wave1, wave2, rows_by_vid = self._two_wave_dataset()
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            idx2 = root / "index_wave2.json"
            full_out = root / "persons_full.json"
            inc_out = root / "persons_inc.json"

            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-08", "votes": wave2}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx2), "--out", str(full_out)]), 0)
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(inc_out)]), 0)
                self.assertEqual(
                    bpvi.main(["--incremental", "--index", str(idx2), "--out", str(inc_out)]),
                    0,
                )

            full_doc = json.loads(full_out.read_text())
            inc_doc = json.loads(inc_out.read_text())
            self.assertEqual(inc_doc["persons"], full_doc["persons"])
            self.assertEqual(inc_doc["divisions_checked"], full_doc["divisions_checked"])

    def test_incremental_fails_loudly_without_prev_index_or_max_vid(self) -> None:
        wave1, wave2, rows_by_vid = self._two_wave_dataset()
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            idx2 = root / "index_wave2.json"
            persons_out = root / "persons.json"

            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-08", "votes": wave2}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(persons_out)]), 0)

            # Simulate legacy persons.json lacking tallied_max_votering_id.
            legacy = json.loads(persons_out.read_text())
            legacy.pop("tallied_max_votering_id", None)
            orig_text = json.dumps(legacy, indent=1) + "\n"
            persons_out.write_text(orig_text)

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                rc = bpvi.main(["--incremental", "--index", str(idx2), "--out", str(persons_out)])

            self.assertNotEqual(rc, 0)
            self.assertEqual(persons_out.read_text(), orig_text)

    def test_incremental_fails_on_party_line_mismatch_and_leaves_output_untouched(self) -> None:
        wave1, wave2, rows_by_vid = self._two_wave_dataset()
        # Corrupt the stored party line on Wave 2 division 1004.
        corrupted_wave2 = json.loads(json.dumps(wave2))
        corrupted_wave2[3]["parties"]["ap"] = "mot"

        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            idx2 = root / "index_wave2.json"
            persons_out = root / "persons.json"

            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-08", "votes": corrupted_wave2}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(persons_out)]), 0)
                orig_text = persons_out.read_text()
                rc = bpvi.main(
                    [
                        "--incremental",
                        "--index",
                        str(idx2),
                        "--prev-index",
                        str(idx1),
                        "--out",
                        str(persons_out),
                    ]
                )

            self.assertEqual(rc, 2)
            self.assertEqual(persons_out.read_text(), orig_text)

    def test_incremental_fails_when_previous_division_disappeared(self) -> None:
        wave1, wave2, rows_by_vid = self._two_wave_dataset()
        shrunk_wave2 = [d for d in wave2 if d["votering_id"] != 1002]

        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            idx2 = root / "index_wave2.json"
            persons_out = root / "persons.json"

            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-08", "votes": shrunk_wave2}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(persons_out)]), 0)
                orig_text = persons_out.read_text()
                rc = bpvi.main(
                    [
                        "--incremental",
                        "--index",
                        str(idx2),
                        "--prev-index",
                        str(idx1),
                        "--out",
                        str(persons_out),
                    ]
                )

            self.assertNotEqual(rc, 0)
            self.assertEqual(persons_out.read_text(), orig_text)

    def test_incremental_fails_when_prev_index_count_disagrees_with_divisions_checked(self) -> None:
        wave1, wave2, rows_by_vid = self._two_wave_dataset()

        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            idx2 = root / "index_wave2.json"
            persons_out = root / "persons.json"

            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-08", "votes": wave2}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(persons_out)]), 0)

            tampered = json.loads(persons_out.read_text())
            tampered["divisions_checked"] = 999
            orig_text = json.dumps(tampered, indent=1) + "\n"
            persons_out.write_text(orig_text)

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                rc = bpvi.main(
                    [
                        "--incremental",
                        "--index",
                        str(idx2),
                        "--prev-index",
                        str(idx1),
                        "--out",
                        str(persons_out),
                    ]
                )

            self.assertNotEqual(rc, 0)
            self.assertEqual(persons_out.read_text(), orig_text)

    def test_incremental_with_zero_new_divisions_is_idempotent(self) -> None:
        wave1, _, rows_by_vid = self._two_wave_dataset()
        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index_wave1.json"
            persons_out = root / "persons.json"
            idx1.write_text(json.dumps({"generated_at": "2026-11-11", "votes": wave1}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(persons_out)]), 0)
            before = json.loads(persons_out.read_text())

            with mock.patch.object(bpvi, "rows_for", side_effect=AssertionError("must not fetch")):
                rc = bpvi.main(
                    [
                        "--incremental",
                        "--index",
                        str(idx1),
                        "--prev-index",
                        str(idx1),
                        "--out",
                        str(persons_out),
                    ]
                )
            self.assertEqual(rc, 0)
            after = json.loads(persons_out.read_text())
            self.assertEqual(after["persons"], before["persons"])
            self.assertEqual(after["divisions_checked"], before["divisions_checked"])
            self.assertEqual(after["representative_rows"], before["representative_rows"])

    def test_incremental_with_refresh_deviations_session_matches_full_rebuild(self) -> None:
        # Simulate upgrading an existing persons.json (built before recent_deviations existed)
        # while adding Wave 2 2026-2027 divisions with an extra 2026-2027 deviation in Wave 1.
        rows_by_vid = {
            1001: [_row_pair for _row_pair in [
                _rep_row("AP1", "A", "Anna", "Arbeider", 2),
                _rep_row("AP2", "A", "Arne", "Arbeider", 2),
                _rep_row("AP3", "A", "Astrid", "Arbeider", 2),
                _rep_row("AP4", "A", "Anders", "Arbeider", 2),
                _rep_row("AP5", "A", "Anette", "Arbeider", 3),  # Wave 1 2026-2027 deviation!
            ]],
            1002: [
                _rep_row("AP1", "A", "Anna", "Arbeider", 2),
                _rep_row("AP2", "A", "Arne", "Arbeider", 3),  # Wave 2 2026-2027 deviation!
                _rep_row("AP3", "A", "Astrid", "Arbeider", 2),
                _rep_row("AP4", "A", "Anders", "Arbeider", 2),
                _rep_row("AP5", "A", "Anette", "Arbeider", 2),
            ],
        }
        wave1 = [_make_division(1001, "2026-2027", "2026-11-01", rows_by_vid[1001], sak_id="200010")]
        wave2 = wave1 + [_make_division(1002, "2026-2027", "2026-12-10", rows_by_vid[1002], sak_id="200020")]

        with tempfile.TemporaryDirectory() as td:
            root = pathlib.Path(td)
            idx1 = root / "index1.json"
            idx2 = root / "index2.json"
            full_out = root / "persons_full.json"
            inc_out = root / "persons_inc.json"

            idx1.write_text(json.dumps({"generated_at": "2026-12-08", "votes": wave1}))
            idx2.write_text(json.dumps({"generated_at": "2026-12-12", "votes": wave2}))

            with mock.patch.object(bpvi, "rows_for", side_effect=lambda vid: rows_by_vid[vid]):
                self.assertEqual(bpvi.main(["--index", str(idx2), "--out", str(full_out)]), 0)
                self.assertEqual(bpvi.main(["--index", str(idx1), "--out", str(inc_out)]), 0)
                # Strip recent_deviations from wave1 persons.json to simulate pre-PR35 schema
                legacy = json.loads(inc_out.read_text())
                for rec in legacy["persons"].values():
                    rec.pop("recent_deviations", None)
                inc_out.write_text(json.dumps(legacy, indent=1) + "\n")

                rc = bpvi.main([
                    "--incremental",
                    "--refresh-deviations-session",
                    "2026-2027",
                    "--index",
                    str(idx2),
                    "--prev-index",
                    str(idx1),
                    "--out",
                    str(inc_out),
                ])
                self.assertEqual(rc, 0)

            full_doc = json.loads(full_out.read_text())
            inc_doc = json.loads(inc_out.read_text())
            self.assertEqual(inc_doc["persons"], full_doc["persons"])
            self.assertEqual(inc_doc["persons"]["AP5"]["recent_deviations"][0]["votering_id"], 1001)
            self.assertEqual(inc_doc["persons"]["AP2"]["recent_deviations"][0]["votering_id"], 1002)


if __name__ == "__main__":
    unittest.main()
