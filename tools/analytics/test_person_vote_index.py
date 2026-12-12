"""Offline unit and regression tests for build_person_vote_index.py.

Run:
    python3 tools/analytics/test_person_vote_index.py
    pytest tools/analytics/test_person_vote_index.py
"""

from __future__ import annotations

import contextlib
import io
import json
import pathlib
import shutil
import subprocess
import sys
import tempfile
import tomllib

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import build_person_vote_index as bpvi  # noqa: E402


def _row(pid: str, party_api: str, code: int, first: str = "Test", last: str = "Person") -> dict:
    return {
        "representant": {
            "id": pid,
            "fornavn": first,
            "etternavn": last,
            "parti": {"id": party_api},
        },
        "votering": code,
    }


def test_party_switcher_tracks_latest_party_and_history_out_of_order():
    # Divisions deliberately given OUT OF CHRONOLOGICAL ORDER:
    # 2025 uav comes before 2022/2023 ap, and same-date tie-breakers are reversed too.
    divisions = [
        {"votering_id": 210, "date": "2025-04-01", "session": "2024-2025", "parties": {"ap": "for"}},
        {"votering_id": 100, "date": "2022-05-01", "session": "2021-2022", "parties": {"ap": "for"}},
        {"votering_id": 200, "date": "2025-03-01", "session": "2024-2025", "parties": {"ap": "for"}},
        {"votering_id": 150, "date": "2023-06-01", "session": "2022-2023", "parties": {"ap": "for"}},
        # Same-date tie-breaking by votering_id for P2: ap -> uav -> ap
        {"votering_id": 302, "date": "2025-05-01", "session": "2024-2025", "parties": {"ap": "for"}},
        {"votering_id": 301, "date": "2025-05-01", "session": "2024-2025", "parties": {"ap": "for"}},
    ]

    by_vid = {
        100: [
            _row("P1", "A", 2, "Per", "Bytter"),
            _row("P2", "A", 2, "Anne", "Tilbake"),
            _row("P3", "A", 2, "Kari", "Ny"),
            _row("A1", "A", 2, "Ola", "Fast"),
        ],
        150: [
            _row("P1", "A", 2, "Per", "Bytter"),
            _row("P2", "Uav", 3, "Anne", "Tilbake"),
            _row("P3", "SV", 3, "Kari", "Ny"),
            _row("A1", "A", 2, "Ola", "Fast"),
        ],
        200: [
            _row("P1", "Uav", 3, "Per", "Bytter"),
            _row("P3", "Uav", 3, "Kari", "Ny"),
            _row("A1", "A", 2, "Ola", "Fast"),
        ],
        210: [
            _row("P1", "Uav", 3, "Per", "Bytter"),
            _row("A1", "A", 2, "Ola", "Fast"),
        ],
        301: [
            _row("P2", "Uav", 3, "Anne", "Tilbake"),
            _row("A1", "A", 2, "Ola", "Fast"),
        ],
        302: [
            _row("P2", "A", 2, "Anne", "Tilbake"),
            _row("A1", "A", 2, "Ola", "Fast"),
        ],
    }

    doc, mismatches = bpvi.build_person_votes(divisions, lambda vid: by_vid[vid], progress=False)
    assert mismatches == [], mismatches
    assert doc is not None

    p1 = doc["persons"]["P1"]
    assert p1["party"] == "uav", f"expected latest party 'uav', got {p1['party']!r}"
    assert p1["party_history"] == ["ap", "uav"], p1["party_history"]

    p2 = doc["persons"]["P2"]
    assert p2["party"] == "ap", f"expected latest party 'ap', got {p2['party']!r}"
    assert p2["party_history"] == ["ap", "uav", "ap"], p2["party_history"]

    # P3's first-seen row (div 100, ap) differs from both last-seen (div 150, sv)
    # and chronologically latest (div 200, uav), so keeping first-seen or last-seen fails directly.
    p3 = doc["persons"]["P3"]
    assert p3["party"] == "uav", f"expected latest party 'uav', got {p3['party']!r}"
    assert p3["party_history"] == ["ap", "sv", "uav"], p3["party_history"]

    a1 = doc["persons"]["A1"]
    assert a1["party"] == "ap"
    assert a1["party_history"] == ["ap"], a1["party_history"]


def test_pep723_metadata_and_isolated_uv_help():
    script = HERE / "build_person_vote_index.py"
    lines = script.read_text(encoding="utf-8").splitlines()
    assert lines and lines[0].startswith("#!"), "expected shebang on line 1"
    assert lines[1] == "# /// script", f"expected PEP 723 '# /// script' right after shebang, got {lines[1]!r}"
    end = lines.index("# ///", 2)
    toml_src = "\n".join(ln[2:] if ln.startswith("# ") else ln[1:] for ln in lines[2:end])
    meta = tomllib.loads(toml_src)
    assert meta.get("requires-python") == ">=3.11", meta
    deps = [d.lower() for d in meta.get("dependencies", [])]
    assert any(d == "pyyaml" or d.startswith("pyyaml") for d in deps), deps

    uv = shutil.which("uv")
    if uv:
        proc = subprocess.run(
            [uv, "run", "--isolated", str(script), "--help"],
            capture_output=True,
            text=True,
        )
        assert proc.returncode == 0, f"uv run --isolated --help failed:\n{proc.stderr}\n{proc.stdout}"
        assert "--limit" in proc.stdout, proc.stdout


def test_limit_refuses_to_overwrite_default_out():
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        fake_out = tmp / "persons.json"
        fake_out.write_text("SENTINEL", encoding="utf-8")
        party_idx = tmp / "index.json"
        party_idx.write_text(
            json.dumps({
                "votes": [
                    {"votering_id": 1, "date": "2025-01-01", "session": "2024-2025", "parties": {"ap": "for"}},
                    {"votering_id": 2, "date": "2025-01-02", "session": "2024-2025", "parties": {"ap": "for"}},
                ]
            }),
            encoding="utf-8",
        )

        old_out, old_pi, old_rf = bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for
        bpvi.OUT = fake_out
        bpvi.PARTY_INDEX = party_idx
        called = False

        def fail_rows(_vid: int):
            nonlocal called
            called = True
            return [_row("A1", "A", 2)]

        bpvi.rows_for = fail_rows
        try:
            # Default --out with --limit 5 must exit 2 without touching OUT or fetching rows
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                rc = bpvi.main(["--limit", "5"])
            assert rc == 2, f"expected exit code 2, got {rc}"
            assert "limit" in err.getvalue().lower() or "refus" in err.getvalue().lower(), err.getvalue()
            assert fake_out.read_text(encoding="utf-8") == "SENTINEL"
            assert not called

            # Explicit --out resolving to OUT with --limit 5 must also exit 2
            err2 = io.StringIO()
            with contextlib.redirect_stderr(err2):
                rc2 = bpvi.main(["--limit", "5", "--out", str(fake_out)])
            assert rc2 == 2
            assert fake_out.read_text(encoding="utf-8") == "SENTINEL"
            assert not called

            # Non-production --out path IS permitted for smoke tests
            smoke_out = tmp / "smoke.json"
            bpvi.rows_for = lambda _vid: [_row("A1", "A", 2)]
            rc3 = bpvi.main(["--limit", "1", "--out", str(smoke_out)])
            assert rc3 == 0
            assert smoke_out.exists()
            assert fake_out.read_text(encoding="utf-8") == "SENTINEL"
        finally:
            bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for = old_out, old_pi, old_rf


def test_mismatch_stops_build_without_writing_output_file():
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        out_dir = tmp / "out"
        out_dir.mkdir()
        out_file = out_dir / "persons.json"
        out_file.write_text("KEEP_EXISTING", encoding="utf-8")
        party_idx = tmp / "index.json"
        party_idx.write_text(
            json.dumps({
                "votes": [
                    {"votering_id": 99, "date": "2025-01-01", "session": "2024-2025", "parties": {"ap": "for"}},
                ]
            }),
            encoding="utf-8",
        )

        old_out, old_pi, old_rf = bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for
        bpvi.OUT = out_file
        bpvi.PARTY_INDEX = party_idx
        # Rows say "mot" (code 3) while stored party index claims "for" -> mismatch!
        bpvi.rows_for = lambda _vid: [_row("A1", "A", 3)]
        try:
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                rc = bpvi.main(["--out", str(out_file)])
            assert rc == 2, f"expected exit 2 on mismatch, got {rc}"
            assert "mismatch" in err.getvalue().lower(), err.getvalue()
            assert out_file.read_text(encoding="utf-8") == "KEEP_EXISTING"
            assert [p.name for p in out_dir.iterdir()] == ["persons.json"]
        finally:
            bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for = old_out, old_pi, old_rf


def test_empty_rows_stops_build_without_writing_output_file():
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        out_dir = tmp / "out"
        out_dir.mkdir()
        out_file = out_dir / "persons.json"
        party_idx = tmp / "index.json"
        party_idx.write_text(
            json.dumps({
                "votes": [
                    {"votering_id": 10, "date": "2025-01-01", "session": "2024-2025", "parties": {}},
                ]
            }),
            encoding="utf-8",
        )

        old_out, old_pi, old_rf = bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for
        bpvi.OUT = out_file
        bpvi.PARTY_INDEX = party_idx
        bpvi.rows_for = lambda _vid: []
        try:
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                rc = bpvi.main(["--out", str(out_file)])
            assert rc == 3, rc
            assert not out_file.exists()
            assert list(out_dir.iterdir()) == []
        finally:
            bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for = old_out, old_pi, old_rf


def test_atomic_write_succeeds_without_leftover_tmp_files():
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        out_dir = tmp / "out"
        out_file = out_dir / "persons.json"
        party_idx = tmp / "index.json"
        party_idx.write_text(
            json.dumps({
                "votes": [
                    {"votering_id": 10, "date": "2024-01-01", "session": "2023-2024", "parties": {"ap": "for"}},
                    {"votering_id": 20, "date": "2025-01-01", "session": "2024-2025", "parties": {"ap": "for"}},
                ]
            }),
            encoding="utf-8",
        )

        old_out, old_pi, old_rf = bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for
        bpvi.OUT = out_file
        bpvi.PARTY_INDEX = party_idx
        bpvi.rows_for = lambda vid: (
            [_row("P1", "A", 2)] if vid == 10 else [_row("P1", "Uav", 3), _row("A1", "A", 2)]
        )
        try:
            rc = bpvi.main(["--out", str(out_file)])
            assert rc == 0
            assert [p.name for p in out_dir.iterdir()] == ["persons.json"]
            written = json.loads(out_file.read_text(encoding="utf-8"))
            assert written["persons"]["P1"]["party"] == "uav"
            assert written["persons"]["P1"]["party_history"] == ["ap", "uav"]
        finally:
            bpvi.OUT, bpvi.PARTY_INDEX, bpvi.rows_for = old_out, old_pi, old_rf


def test_recent_deviations_2026_2027_sorted_capped_and_excludes_absent_or_split():
    # Build 23 2026-2027 divided votes + 1 2025-2026 vote + 1 2026-2027 split + 1 2026-2027 absent
    divisions = []
    by_vid = {}

    # 2025-2026 deviation (must increment total deviation, NOT appear in recent_deviations)
    divisions.append({
        "votering_id": 25000,
        "date": "2026-05-01",
        "session": "2025-2026",
        "sak_id": "199001",
        "forslag": "Gammelt 2025-2026 forslag",
        "parties": {"ap": "for"},
    })
    by_vid[25000] = [
        _row("REB", "A", 3, "Rebell", "En"),
        _row("LOY1", "A", 2, "Lojal", "En"),
        _row("LOY2", "A", 2, "Lojal", "To"),
        _row("LOY3", "A", 2, "Lojal", "Tre"),
        _row("LOY4", "A", 2, "Lojal", "Fire"),
    ]

    # 2026-2027 split party vote (V is 1 for / 1 mot -> split, NOT a deviation)
    divisions.append({
        "votering_id": 28550,
        "date": "2026-10-15",
        "session": "2026-2027",
        "sak_id": "200100",
        "forslag": "Delt parti votering",
        "parties": {"v": "split"},
    })
    by_vid[28550] = [
        _row("VSPLIT", "V", 2, "Venstre", "Delt"),
        _row("V2", "V", 3, "Venstre", "To"),
    ]

    # 2026-2027 absent row for REB (absent is NOT a deviation)
    divisions.append({
        "votering_id": 28551,
        "date": "2026-10-16",
        "session": "2026-2027",
        "sak_id": "200101",
        "forslag": "Fravaerende representant",
        "parties": {"ap": "for"},
    })
    by_vid[28551] = [
        _row("REB", "A", 1, "Rebell", "En"),
        _row("LOY1", "A", 2, "Lojal", "En"),
    ]

    # 23 deviations for REB in 2026-2027 given out of chronological order, including same-date ties.
    for idx in range(23):
        vid = 28600 + (22 - idx)  # out of order
        day = 1 + ((22 - idx) // 2)  # two votes per day for tie-breaking by votering_id DESC
        date = f"2026-11-{day:02d}"
        divisions.append({
            "votering_id": vid,
            "date": date,
            "session": "2026-2027",
            "sak_id": f"200{200 + idx}",
            "forslag": f"Forslag {vid}",
            "parties": {"ap": "for" if idx % 2 == 0 else "mot"},
        })
        reb_code = 3 if idx % 2 == 0 else 2
        loy_code = 2 if idx % 2 == 0 else 3
        by_vid[vid] = [
            _row("REB", "A", reb_code, "Rebell", "En"),
            _row("LOY1", "A", loy_code, "Lojal", "En"),
            _row("LOY2", "A", loy_code, "Lojal", "To"),
            _row("LOY3", "A", loy_code, "Lojal", "Tre"),
            _row("LOY4", "A", loy_code, "Lojal", "Fire"),
            _row("LOY5", "A", loy_code, "Lojal", "Fem"),
        ]

    doc, mismatches = bpvi.build_person_votes(divisions, lambda vid: by_vid[vid], progress=False)
    assert mismatches == [], mismatches
    assert doc is not None

    reb = doc["persons"]["REB"]
    assert reb["deviation"] == 24  # 1 in 2025-2026 + 23 in 2026-2027
    devs = reb.get("recent_deviations")
    assert isinstance(devs, list), f"missing recent_deviations on REB: {reb.keys()}"
    assert len(devs) == 20, f"expected cap of 20 recent_deviations, got {len(devs)}"

    # Strictly newest date DESC, then votering_id DESC -> vids 28622 down to 28603
    assert [d["votering_id"] for d in devs] == list(range(28622, 28602, -1))
    for d in devs:
        assert set(d.keys()) == {"votering_id", "date", "session", "sak_id", "vote", "party_line", "forslag"}
        assert d["session"] == "2026-2027"
        assert d["vote"] in ("for", "mot")
        assert d["party_line"] in ("for", "mot")
        assert d["vote"] != d["party_line"]
        assert d["sak_id"].startswith("200")
        assert d["forslag"] == f"Forslag {d['votering_id']}"

    # Loyal MP and split-party MP must not store recent_deviations bloat
    assert "recent_deviations" not in doc["persons"]["LOY1"]
    assert "recent_deviations" not in doc["persons"]["VSPLIT"]


def main() -> int:
    tests = [v for k, v in sorted(globals().items()) if k.startswith("test_") and callable(v)]
    bad = 0
    for t in tests:
        try:
            t()
            print(f"ok   {t.__name__}")
        except Exception as e:  # noqa: BLE001
            bad += 1
            print(f"FAIL {t.__name__}: {e}")
    print(f"\n{len(tests) - bad}/{len(tests)} passed")
    return 1 if bad else 0


if __name__ == "__main__":
    raise SystemExit(main())
