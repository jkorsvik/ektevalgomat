"""Offline unit tests for build_committee_index.py.

Run:
    python3 -m pytest tools/analytics/test_committee_index.py
"""

from __future__ import annotations

import pathlib
import socket
import sys
import tempfile
import urllib.error

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import build_committee_index as bci  # noqa: E402


def test_prefer_ipv4_and_fetch_text_retries_and_respects_refresh(monkeypatch):
    addrs = [
        (socket.AF_INET6, socket.SOCK_STREAM, 6, "", ("2a00:ed80:1::9", 443, 0, 0)),
        (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("85.88.67.9", 443)),
    ]
    preferred = bci._prefer_ipv4(addrs)
    assert all(r[0] == socket.AF_INET for r in preferred)

    class _FakeResp:
        def __init__(self, body: bytes):
            self._body = body

        def read(self) -> bytes:
            return self._body

        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

    attempts = {"n": 0}

    def fake_urlopen(req, timeout=60):
        attempts["n"] += 1
        if attempts["n"] == 1:
            raise urllib.error.URLError(OSError(101, "Network is unreachable"))
        return _FakeResp(b"FRESH_BODY")

    with tempfile.TemporaryDirectory() as td:
        cache_dir = pathlib.Path(td)
        url = "https://data.stortinget.no/eksport/komiteer?sesjonid=2026-2027&format=json"
        import hashlib
        cache_file = cache_dir / hashlib.sha256(url.encode()).hexdigest()
        cache_file.write_text("STALE_CACHED", encoding="utf-8")

        monkeypatch.setattr(bci, "CACHE", cache_dir)
        monkeypatch.setattr(bci.urllib.request, "urlopen", fake_urlopen)
        monkeypatch.setattr(bci.time, "sleep", lambda _: None)

        assert bci.fetch_text(url, use_cache=True) == "STALE_CACHED"
        assert attempts["n"] == 0

        got = bci.fetch_text(url, use_cache=False)
        assert got == "FRESH_BODY"
        assert attempts["n"] == 2
        assert bci.fetch_text(url, use_cache=True) == "FRESH_BODY"
