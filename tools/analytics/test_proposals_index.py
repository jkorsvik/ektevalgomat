"""Offline unit and regression tests for build_proposals_index.py.

Run:
    python3 -m pytest tools/analytics/test_proposals_index.py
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

import build_proposals_index as bpi  # noqa: E402


def _proposer(pid: str, first: str, last: str, party_name: str) -> dict:
    return {
        "id": pid,
        "fornavn": first,
        "etternavn": last,
        "parti": {"navn": party_name},
    }


def _raw_sak(
    sid: int,
    ref: str,
    title: str,
    *,
    updated: str,
    status: int = 1,
    proposers: list[dict] | None = None,
    committee_id: str = "FIN",
    committee: str = "Finanskomiteen",
    subjects: list[str] | None = None,
) -> dict:
    return {
        "id": sid,
        "henvisning": ref,
        "korttittel": title,
        "tittel": title,
        "status": status,
        "sist_oppdatert_dato": updated,
        "komite": {"id": committee_id, "navn": committee},
        "emne_liste": [{"navn": s} for s in (subjects or [])],
        "forslagstiller_liste": proposers if proposers is not None else [],
    }


def test_prefer_ipv4_and_retry_on_enetunreach(monkeypatch):
    addrs = [
        (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2a00:ed80:1::11", 443, 0, 0)),
        (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("85.88.67.11", 443)),
    ]
    preferred = bpi._prefer_ipv4(addrs)
    assert all(r[0] == socket.AF_INET for r in preferred)

    v6_only = [(socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2a00:ed80:1::11", 443, 0, 0))]
    assert bpi._prefer_ipv4(v6_only) == v6_only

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
        return _FakeResp({"saker_liste": [{"id": 1}]})

    monkeypatch.setattr(bpi.urllib.request, "urlopen", fake_urlopen)
    monkeypatch.setattr(bpi.time, "sleep", lambda _: None)

    got = bpi.get("saker?sesjonid=2026-2027&dokumenttypeid=8&format=json")
    assert got == {"saker_liste": [{"id": 1}]}
    assert attempts["n"] == 3


def test_build_proposals_doc_multi_session_dedup_updated_at_and_sort():
    assert bpi.SESSIONS == ("2026-2027", "2025-2026")

    by_session = {
        "2026-2027": {
            "saker_liste": [
                # Committee business without proposers -> excluded
                _raw_sak(200999, "Innst. 1 S (2026-2027)", "Uten forslagsstiller", updated="/Date(1796985900000+0100)/", proposers=[]),
                # Carried over from 2025-2026 with newer status and date (2026-12-11)
                _raw_sak(
                    200100,
                    "Dokument 8:303 S (2025-2026), Innst. 58 S (2026-2027)",
                    "Videreført forslag",
                    updated="/Date(1796985900000+0100)/",  # 2026-12-11
                    status=3,
                    proposers=[_proposer("MMIKRI", "Mímir", "Kristjánsson", "Rødt")],
                ),
                # New in 2026-2027 (2026-12-10)
                _raw_sak(
                    200580,
                    "Dokument 8:75 S (2026-2027)",
                    "Nytt forslag i 2026-2027",
                    updated="/Date(1796899500000+0100)/",  # 2026-12-10
                    status=1,
                    proposers=[
                        _proposer("ABIR", "Abid", "Raja", "Venstre"),
                        _proposer("PF1", "Irene", "Ojala", "Pasientfokus"),
                    ],
                ),
            ]
        },
        "2025-2026": {
            "saker_liste": [
                # Duplicate of 200100 with older 2025-2026 metadata (must be ignored in favor of 2026-2027)
                _raw_sak(
                    200100,
                    "Dokument 8:303 S (2025-2026)",
                    "Videreført forslag",
                    updated="/Date(1773576000000+0100)/",  # 2026-03-15
                    status=1,
                    proposers=[_proposer("MMIKRI", "Mímir", "Kristjánsson", "Rødt")],
                ),
                # Only in 2025-2026
                _raw_sak(
                    200050,
                    "Dokument 8:10 S (2025-2026)",
                    "Forslag bare i 2025-2026",
                    updated="/Date(1773576000000+0100)/",  # 2026-03-15
                    status=2,
                    proposers=[_proposer("BÅH", "Bård", "Hoksrud", "Fremskrittspartiet")],
                ),
            ]
        },
    }

    doc = bpi.build_proposals_doc(by_session, retrieved_at="2026-12-12")
    assert doc["source"]["sessions"] == ["2026-2027", "2025-2026"]
    assert doc["source"]["session"] == "2026-2027, 2025-2026"
    assert doc["source"]["retrieved_at"] == "2026-12-12"
    assert doc["records_without_proposers"] == 1

    props = doc["proposals"]
    assert [p["id"] for p in props] == ["200100", "200580", "200050"]

    assert props[0]["session"] == "2026-2027"
    assert props[0]["updated_at"] == "2026-12-11"
    assert props[0]["status_code"] == 3
    assert props[0]["proposers"][0]["party_id"] == "rodt"

    assert props[1]["session"] == "2026-2027"
    assert props[1]["updated_at"] == "2026-12-10"
    assert doc["unscored_parties"] == {"Pasientfokus": 1}

    assert props[2]["session"] == "2025-2026"
    assert props[2]["updated_at"] == "2026-03-15"

    assert doc["proposals_per_party"] == {"rodt": 1, "v": 1, "frp": 1}
    assert set(doc["proposals_by_session"].keys()) == {"2026-2027", "2025-2026"}
    assert doc["proposals_by_session"] == {"2026-2027": 2, "2025-2026": 1}

    with tempfile.TemporaryDirectory() as td:
        out_path = pathlib.Path(td) / "proposals" / "index.json"
        bpi._write_json_atomic(out_path, doc)
        loaded = json.loads(out_path.read_text(encoding="utf-8"))
        assert len(loaded["proposals"]) == 3
