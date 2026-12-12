"""Offline unit and privacy-guard tests for central-party donors in build_finance_index.py.

Run:
    pytest tools/analytics/test_finance_donors.py
"""

from __future__ import annotations

import json
import pathlib
import socket
import sys
import urllib.error
import urllib.parse

import pytest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import build_finance_index as bfi  # noqa: E402

EXPECTED_LIST_CODES = {
    "A": "ap",
    "FRP": "frp",
    "H": "h",
    "SV": "sv",
    "SP": "sp",
    "RØDT": "rodt",
    "MDG": "mdg",
    "KRF": "krf",
    "V": "v",
}


def test_central_party_codes_match_all_9_canonical_parties():
    assert bfi.CENTRAL_PARTY_CODES == EXPECTED_LIST_CODES
    assert "RØDT" in bfi.CENTRAL_PARTY_CODES
    assert bfi.CENTRAL_PARTY_CODES["RØDT"] == "rodt"
    assert "r" not in bfi.CENTRAL_PARTY_CODES.values()
    assert set(bfi.CENTRAL_PARTY_CODES.values()) == set(bfi.PARTIES.values())


def test_sanitize_donor_entry_strips_contributor_address_and_private_fields():
    raw = {
        "PartyName": "Arbeiderpartiet",
        "PartyLevel": "Sentral partiorganisasjon",
        "ContributorName": "  Landsorganisasjonen i Norge  ",
        "ContributorAddress": "Youngsgata 11, 0181 Oslo",
        "PostCode": "0181",
        "Amount": 29280037,
        "ExtraInternalId": 999,
    }
    clean = bfi.sanitize_donor_entry(raw, party_id="ap", year="2025")
    assert set(clean.keys()) == {
        "contributor_name",
        "party_id",
        "party_name",
        "party_level",
        "amount",
        "year",
    }
    assert clean == {
        "contributor_name": "Landsorganisasjonen i Norge",
        "party_id": "ap",
        "party_name": "Arbeiderpartiet",
        "party_level": "Sentral partiorganisasjon",
        "amount": 29280037,
        "year": "2025",
    }
    serialized = json.dumps(clean, ensure_ascii=False)
    assert "ContributorAddress" not in serialized
    assert "Youngsgata" not in serialized
    assert "0181" not in serialized


def test_sanitize_donor_entry_rejects_invalid_rows():
    with pytest.raises(ValueError):
        bfi.sanitize_donor_entry(
            {"ContributorName": "   ", "PartyName": "Høyre", "PartyLevel": "Sentral partiorganisasjon", "Amount": 50000},
            party_id="h",
            year="2025",
        )
    with pytest.raises(ValueError):
        bfi.sanitize_donor_entry(
            {"ContributorName": "Firma AS", "PartyName": "Høyre", "PartyLevel": "Sentral partiorganisasjon", "Amount": 0},
            party_id="h",
            year="2025",
        )
    with pytest.raises(ValueError):
        bfi.sanitize_donor_entry(
            {"ContributorName": "Firma AS", "PartyName": "Rødt", "PartyLevel": "Sentral partiorganisasjon", "Amount": 50000},
            party_id="r",
            year="2025",
        )


def test_fetch_central_donors_paginates_and_sorts_deterministically():
    calls = []

    def fake_post(year: str, code: str, page_number: int = 1, page_size: int = 100) -> dict:
        calls.append((year, code, page_number, page_size))
        if code == "H" and year == "2025":
            if page_number == 1:
                return {
                    "LastPageNumber": 2,
                    "TotalResults": 3,
                    "PageEntries": [
                        {
                            "PartyName": "Høyre",
                            "PartyLevel": "Sentral partiorganisasjon",
                            "ContributorName": "Bravo AS",
                            "ContributorAddress": "Hemmelig gate 1",
                            "Amount": 100000,
                        },
                        {
                            "PartyName": "Høyre",
                            "PartyLevel": "Sentral partiorganisasjon",
                            "ContributorName": "Alpha AS",
                            "ContributorAddress": "Hemmelig gate 2",
                            "Amount": 100000,
                        },
                    ],
                }
            if page_number == 2:
                return {
                    "LastPageNumber": 2,
                    "TotalResults": 3,
                    "PageEntries": [
                        {
                            "PartyName": "Høyre",
                            "PartyLevel": "Sentral partiorganisasjon",
                            "ContributorName": "Mega Donor AS",
                            "ContributorAddress": "Hemmelig gate 3",
                            "Amount": 500000,
                        }
                    ],
                }
        return {
            "LastPageNumber": 1,
            "TotalResults": 1,
            "PageEntries": [
                {
                    "PartyName": code,
                    "PartyLevel": "Sentral partiorganisasjon",
                    "ContributorName": f"Donor {code} {year}",
                    "ContributorAddress": f"Gateveien 99, 0001 Oslo",
                    "Amount": 50000 if year == "2024" else 75000,
                }
            ],
        }

    donors = bfi.fetch_central_donors(
        years=("2024", "2025"),
        codes=EXPECTED_LIST_CODES,
        post_page=fake_post,
    )

    # All 9 parties x 2 years + 1 extra page for H 2025 = 19 calls
    assert len(calls) == 19
    assert ("2025", "H", 1, 100) in calls
    assert ("2025", "H", 2, 100) in calls
    assert ("2025", "RØDT", 1, 100) in calls

    # Total rows: 17 single-entry party-years + 3 entries for H 2025 = 20
    assert len(donors) == 20

    # Verify deterministic ordering: year desc, party_id asc, amount desc, contributor_name asc
    expected_keys = [(-int(d["year"]), d["party_id"], -d["amount"], d["contributor_name"]) for d in donors]
    assert expected_keys == sorted(expected_keys)

    # Specifically check H 2025 order: Mega Donor (500k), Alpha (100k), Bravo (100k)
    h2025 = [d for d in donors if d["party_id"] == "h" and d["year"] == "2025"]
    assert [d["contributor_name"] for d in h2025] == ["Mega Donor AS", "Alpha AS", "Bravo AS"]

    # Ensure zero street addresses leaked anywhere
    blob = json.dumps(donors, ensure_ascii=False)
    assert "Hemmelig gate" not in blob
    assert "Gateveien" not in blob
    assert "ContributorAddress" not in blob


def test_post_register_page_sends_exact_form_params_and_prefers_ipv4(monkeypatch):
    captured = {}

    class FakeResp:
        def __init__(self, payload: dict):
            self.payload = payload

        def read(self) -> bytes:
            return json.dumps(self.payload).encode("utf-8")

        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

    attempts = {"n": 0}

    def fake_urlopen(req, timeout=60):
        attempts["n"] += 1
        if attempts["n"] == 1:
            raise OSError(101, "Network is unreachable")
        captured["url"] = req.full_url
        captured["body"] = urllib.parse.parse_qs(req.data.decode("utf-8"), keep_blank_values=True)
        return FakeResp({"LastPageNumber": 1, "TotalResults": 0, "PageEntries": []})

    monkeypatch.setattr(bfi.urllib.request, "urlopen", fake_urlopen)
    monkeypatch.setattr(bfi.time, "sleep", lambda _: None)

    # Also test _prefer_ipv4 filters AF_INET6 out when AF_INET exists
    fake_addrs = [
        (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("::1", 443, 0, 0)),
        (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("127.0.0.1", 443)),
    ]
    preferred = bfi._prefer_ipv4(fake_addrs)
    assert all(r[0] == socket.AF_INET for r in preferred)

    res = bfi.post_register_page("2025", "RØDT", page_number=2, page_size=100)
    assert res["TotalResults"] == 0
    assert attempts["n"] == 2
    assert captured["url"] == f"{bfi.REGISTER}/PaginatedAnnualContributions"
    assert captured["body"] == {
        "year": ["2025"],
        "name": [""],
        "centralPartyListCode": ["RØDT"],
        "partyLevelId": ["4"],
        "countyId": ["-1"],
        "municipalityId": ["-1"],
        "pageNumber": ["2"],
        "pageSize": ["100"],
        "columnSort": ["-5"],
    }


def test_fetch_central_donors_fails_loudly_on_partial_party_failure():
    def failing_post(year: str, code: str, page_number: int = 1, page_size: int = 100) -> dict:
        if code == "RØDT":
            raise urllib.error.HTTPError(
                url="https://example.test", code=500, msg="Internal Server Error", hdrs=None, fp=None
            )
        return {
            "LastPageNumber": 1,
            "TotalResults": 1,
            "PageEntries": [
                {
                    "PartyName": code,
                    "PartyLevel": "Sentral partiorganisasjon",
                    "ContributorName": "Testgiver",
                    "ContributorAddress": "Gate 1",
                    "Amount": 50000,
                }
            ],
        }

    with pytest.raises(urllib.error.HTTPError):
        bfi.fetch_central_donors(years=("2025",), codes=EXPECTED_LIST_CODES, post_page=failing_post)


def test_fetch_central_donors_handles_absent_total_results_across_multiple_pages():
    def multi_page_without_total(year: str, code: str, page_number: int = 1, page_size: int = 100) -> dict:
        if page_number == 1:
            return {
                "LastPageNumber": 2,
                "TotalResults": None,
                "PageEntries": [
                    {
                        "PartyName": "Høyre",
                        "PartyLevel": "Sentral partiorganisasjon",
                        "ContributorName": "Giver 1",
                        "Amount": 50000,
                    },
                    {
                        "PartyName": "Høyre",
                        "PartyLevel": "Sentral partiorganisasjon",
                        "ContributorName": "Giver 2",
                        "Amount": 60000,
                    },
                ],
            }
        return {
            "LastPageNumber": 2,
            "PageEntries": [
                {
                    "PartyName": "Høyre",
                    "PartyLevel": "Sentral partiorganisasjon",
                    "ContributorName": "Giver 3",
                    "Amount": 70000,
                }
            ],
        }

    donors = bfi.fetch_central_donors(years=("2025",), codes={"H": "h"}, post_page=multi_page_without_total)
    assert [d["contributor_name"] for d in donors] == ["Giver 3", "Giver 2", "Giver 1"]


def test_fetch_central_donors_validates_total_results_strictly():
    def mismatch_post(year: str, code: str, page_number: int = 1, page_size: int = 100) -> dict:
        return {
            "LastPageNumber": 1,
            "TotalResults": 5,
            "PageEntries": [
                {
                    "PartyName": "Høyre",
                    "PartyLevel": "Sentral partiorganisasjon",
                    "ContributorName": "Giver 1",
                    "Amount": 50000,
                }
            ],
        }

    with pytest.raises(RuntimeError, match="TotalResults=5"):
        bfi.fetch_central_donors(years=("2025",), codes={"H": "h"}, post_page=mismatch_post)

    def zero_total_with_entry(year: str, code: str, page_number: int = 1, page_size: int = 100) -> dict:
        return {
            "LastPageNumber": 1,
            "TotalResults": 0,
            "PageEntries": [
                {
                    "PartyName": "Høyre",
                    "PartyLevel": "Sentral partiorganisasjon",
                    "ContributorName": "Giver 1",
                    "Amount": 50000,
                }
            ],
        }

    with pytest.raises(RuntimeError, match="TotalResults=0"):
        bfi.fetch_central_donors(years=("2025",), codes={"H": "h"}, post_page=zero_total_with_entry)

    def zero_total_empty(year: str, code: str, page_number: int = 1, page_size: int = 100) -> dict:
        return {"LastPageNumber": 1, "TotalResults": 0, "PageEntries": []}

    assert bfi.fetch_central_donors(years=("2025",), codes={"H": "h"}, post_page=zero_total_empty) == []
