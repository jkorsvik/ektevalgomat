"""Regression and guard tests for gate_people.py and promote_people.py, offline.

Run:
    python3 tools/autopilot/lobby/test_gate_people.py
    pytest tools/autopilot/lobby/test_gate_people.py
"""

from __future__ import annotations

import argparse
import pathlib
import sys
import tempfile

import yaml

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import gate_people as G  # noqa: E402
import promote_people as P  # noqa: E402


def _scope() -> dict:
    return yaml.safe_load(G.SCOPE.read_text(encoding="utf-8"))


def _valid_role(**overrides) -> dict:
    base = {
        "role": "stortingsrepresentant",
        "organisation": "Stortinget",
        "from": "2025-10-01",
        "to": "",
        "source_url": "https://www.stortinget.no/no/Representanter-og-komiteer/Representantene/Representant/?perid=TEST",
        "source_tier": "A",
        "retrieved_at": "2026-11-09",
    }
    base.update(overrides)
    return base


def _write_person(
    dirpath: pathlib.Path,
    pid: str = "TEST",
    roles: list[dict] | None = None,
    filename: str = "person.yaml",
) -> pathlib.Path:
    doc = {
        "id": pid,
        "name": "Test Person",
        "scope": "representant",
        "consent_basis": "public_office",
        "party_id": "ap",
        "roles": roles if roles is not None else [_valid_role()],
    }
    path = dirpath / filename
    path.write_text(yaml.safe_dump(doc, allow_unicode=True, sort_keys=False), encoding="utf-8")
    return path


def test_valid_company_roles_with_orgnr_pass():
    assert hasattr(G, "ORGNR"), "typo ORGRNR must be renamed to ORGNR"
    assert not hasattr(G, "ORGRNR"), "legacy typo ORGRNR should be removed"
    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        for role_name in ("styrerverv", "daglig_leder"):
            p = _write_person(
                tmp,
                roles=[_valid_role(role=role_name, organisation="Eksempel AS", orgnr="123456789")],
            )
            errs = G.validate(p, scope, "2026-10-30", False)
            assert errs == [], f"{role_name} with valid 9-digit orgnr failed: {errs}"


def test_missing_or_bad_orgnr_fails():
    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        for bad_kwargs in (
            {},  # missing orgnr completely
            {"orgnr": ""},
            {"orgnr": "12345"},
            {"orgnr": "1234567890"},
            {"orgnr": "12345678A"},
            {"orgrnr": "123456789"},  # old misspelled key must NOT satisfy the check
        ):
            p = _write_person(
                tmp,
                roles=[_valid_role(role="styrerverv", organisation="Eksempel AS", **bad_kwargs)],
            )
            errs = G.validate(p, scope, "2026-10-30", False)
            assert any("orgnr" in e for e in errs), f"expected orgnr failure for {bad_kwargs}: {errs}"


def test_unknown_role_outside_public_roles_fails():
    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        p = _write_person(tmp, roles=[_valid_role(role="hemmelig_lobbyist")])
        errs = G.validate(p, scope, "2026-10-30", False)
        assert any("role" in e and "hemmelig_lobbyist" in e for e in errs), errs

        # Allowed roles from scope.yaml pass
        for ok_role in ("stortingsrepresentant", "verv", "statsrad", "selskapsinteresse"):
            p_ok = _write_person(tmp, roles=[_valid_role(role=ok_role)])
            errs_ok = G.validate(p_ok, scope, "2026-10-30", False)
            assert errs_ok == [], f"expected {ok_role} to pass: {errs_ok}"


def test_invalid_calendar_date_fails():
    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        for bad_field, bad_val in (
            ("from", "2025-02-30"),
            ("to", "2025-99-99"),
            ("from", "2025-02-29"),
            ("to", "2025-04-31"),
        ):
            kwargs = {"from": "2024-01-01", "to": ""}
            kwargs[bad_field] = bad_val
            p = _write_person(tmp, roles=[_valid_role(**kwargs)])
            errs = G.validate(p, scope, "2026-10-30", False)
            assert errs, f"expected invalid date {bad_field}={bad_val!r} to fail"

        p_leap = _write_person(tmp, roles=[_valid_role(**{"from": "2024-02-29", "to": ""})])
        assert G.validate(p_leap, scope, "2026-10-30", False) == []


def test_same_year_inverted_dates_fail():
    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        p_bad = _write_person(tmp, roles=[_valid_role(**{"from": "2025-06-01", "to": "2025-01-01"})])
        errs = G.validate(p_bad, scope, "2026-10-30", False)
        assert any("before" in e for e in errs), errs

        p_ok = _write_person(tmp, roles=[_valid_role(**{"from": "2025-01-01", "to": "2025-06-01"})])
        assert G.validate(p_ok, scope, "2026-10-30", False) == []

        # YYYY-only fallback still catches cross-year inversion and allows same-year
        p_yr_bad = _write_person(tmp, roles=[_valid_role(**{"from": "2025", "to": "2024"})])
        assert any("before" in e for e in G.validate(p_yr_bad, scope, "2026-10-30", False))

        p_yr_ok = _write_person(tmp, roles=[_valid_role(**{"from": "2025", "to": "2025-01-01"})])
        assert G.validate(p_yr_ok, scope, "2026-10-30", False) == []


def test_snapshot_cutoff_full_iso_and_effective_date():
    import datetime

    assert G.verv_snapshot_date() == "2026-12-12"
    eff = G.effective_snapshot_date()
    assert eff == max(G.verv_snapshot_date(), G.snapshot_date()), eff
    day_after = (datetime.date.fromisoformat(eff) + datetime.timedelta(days=1)).isoformat()

    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        p_ok = _write_person(tmp, roles=[_valid_role(**{"from": "2026-10-30", "to": ""})], filename="ok.yaml")
        assert G.validate(p_ok, scope, eff, False) == []

        p_after = _write_person(tmp, roles=[_valid_role(**{"from": day_after, "to": ""})], filename="after.yaml")
        errs_after = G.validate(p_after, scope, eff, False)
        assert any("SnapshotDate" in e and day_after in e for e in errs_after), errs_after

        p_to_after = _write_person(tmp, roles=[_valid_role(**{"from": "2026-10-01", "to": day_after})], filename="to_after.yaml")
        errs_to = G.validate(p_to_after, scope, eff, False)
        assert any("SnapshotDate" in e and day_after in e for e in errs_to), errs_to

        p_yr = _write_person(tmp, roles=[_valid_role(**{"from": "2026", "to": ""})], filename="yr.yaml")
        assert G.validate(p_yr, scope, eff, False) == []
        p_yr_after = _write_person(tmp, roles=[_valid_role(**{"from": "2027", "to": ""})], filename="yr_after.yaml")
        assert any("SnapshotDate" in e for e in G.validate(p_yr_after, scope, eff, False))

        # CLI --snapshot override
        rc_fail = G.main([str(p_ok), "--no-fetch", "--snapshot", "2026-10-12"])
        assert rc_fail == 1
        rc_pass = G.main([str(p_ok), "--no-fetch", "--snapshot", "2026-10-30"])
        assert rc_pass == 0


def test_trailing_newlines_rejected_in_dates_and_orgnr():
    scope = _scope()
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        for label, role_kwargs in (
            ("from_year_nl", {"from": "2025\n", "to": ""}),
            ("to_year_nl", {"from": "2024", "to": "2025\n"}),
            ("from_full_nl", {"from": "2025-10-01\n", "to": ""}),
            ("to_full_nl", {"from": "2025-10-01", "to": "2025-10-30\n"}),
            ("orgnr_nl", {"role": "styrerverv", "organisation": "Eksempel AS", "orgnr": "123456789\n"}),
        ):
            p = _write_person(tmp, roles=[_valid_role(**role_kwargs)], filename=f"{label}.yaml")
            errs = G.validate(p, scope, "2026-10-30", False)
            assert errs, f"expected trailing newline in {label} to fail validation"


def test_verv_snapshot_date_handles_non_dict_json():
    with tempfile.TemporaryDirectory() as d:
        verv_path = pathlib.Path(d) / "index.json"
        old_verv = G.VERV_INDEX
        G.VERV_INDEX = verv_path
        try:
            for payload in ("[]", "null", '"2026-10-30"', "123"):
                verv_path.write_text(payload, encoding="utf-8")
                assert G.verv_snapshot_date() == "", f"expected empty string for {payload}"
        finally:
            G.VERV_INDEX = old_verv


def test_promote_all_forwards_no_fetch_and_rolls_back_on_test_failure():
    created_tmpdirs: list[pathlib.Path] = []
    real_tmpdir = tempfile.TemporaryDirectory

    class TrackingTempDir(real_tmpdir):
        def __enter__(self):
            name = super().__enter__()
            created_tmpdirs.append(pathlib.Path(name))
            return name

    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        staging = root / "staging"
        dest = root / "dest"
        (staging / "EXIST").mkdir(parents=True)
        (staging / "NEWP").mkdir(parents=True)
        dest.mkdir(parents=True)

        _write_person(staging / "EXIST", pid="EXIST", roles=[_valid_role(**{"from": "2026-10-30"})])
        _write_person(staging / "NEWP", pid="NEWP", roles=[_valid_role(**{"from": "2025-10-01"})])
        orig_exist = "id: EXIST\nname: Original Exist\n"
        (dest / "EXIST.yaml").write_text(orig_exist, encoding="utf-8")

        seen_fetches: list[bool] = []
        seen_snaps: list[str] = []
        real_validate = G.validate

        def spy_validate(path, scope, snap, do_fetch):
            seen_fetches.append(do_fetch)
            seen_snaps.append(snap)
            return real_validate(path, scope, snap, False)

        old_staging, old_dest, old_run_tests = P.STAGING, P.DEST, P.run_tests
        old_validate = G.validate
        old_td = P.tempfile.TemporaryDirectory
        P.STAGING = staging
        P.DEST = dest
        G.validate = spy_validate
        P.tempfile.TemporaryDirectory = TrackingTempDir
        try:
            # 1) Dry run without --no-fetch must forward do_fetch=True and effective snapshot
            P.run_tests = lambda: (_ for _ in ()).throw(AssertionError("tests must not run on dry run"))
            rc = P.promote_all(argparse.Namespace(apply=False, force=True, no_fetch=False, skip_tests=False))
            assert rc == 0
            assert seen_fetches == [True, True], seen_fetches
            want_eff = G.effective_snapshot_date()
            assert seen_snaps == [want_eff, want_eff], seen_snaps
            assert not (dest / "NEWP.yaml").exists()
            assert (dest / "EXIST.yaml").read_text(encoding="utf-8") == orig_exist

            # 2) --apply with failing go test must roll back BOTH new and overwritten files and return 1
            seen_fetches.clear()
            P.run_tests = lambda: (False, "--- FAIL: TestSomething")
            rc_fail = P.main(["--all", "--apply", "--force", "--no-fetch"])
            assert rc_fail == 1
            assert seen_fetches == [False, False], seen_fetches
            assert not (dest / "NEWP.yaml").exists(), "new file in DEST was not rolled back"
            assert (dest / "EXIST.yaml").read_text(encoding="utf-8") == orig_exist, "overwritten file was not rolled back"

            # 3) --apply with passing go test keeps both files
            test_calls = 0

            def pass_tests():
                nonlocal test_calls
                test_calls += 1
                return True, "ok"

            P.run_tests = pass_tests
            rc_ok = P.main(["--all", "--apply", "--force", "--no-fetch"])
            assert rc_ok == 0
            assert test_calls == 1
            assert (dest / "NEWP.yaml").exists()
            assert "Test Person" in (dest / "EXIST.yaml").read_text(encoding="utf-8")

            # 4) --skip-tests skips run_tests and keeps promoted files
            (dest / "NEWP.yaml").unlink()
            (dest / "EXIST.yaml").write_text(orig_exist, encoding="utf-8")
            P.run_tests = lambda: (_ for _ in ()).throw(AssertionError("tests must not run with --skip-tests"))
            rc_skip = P.main(["--all", "--apply", "--force", "--no-fetch", "--skip-tests"])
            assert rc_skip == 0
            assert (dest / "NEWP.yaml").exists()
            assert "Test Person" in (dest / "EXIST.yaml").read_text(encoding="utf-8")
        finally:
            P.STAGING, P.DEST, P.run_tests = old_staging, old_dest, old_run_tests
            G.validate = old_validate
            P.tempfile.TemporaryDirectory = old_td

        assert created_tmpdirs, "expected TemporaryDirectory to be used"
        for td in created_tmpdirs:
            assert not td.exists(), f"temp backup dir leaked: {td}"


def test_promote_single_apply_rolls_back_on_test_failure():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        staging = root / "staging"
        dest = root / "dest"
        (staging / "ONE").mkdir(parents=True)
        dest.mkdir(parents=True)
        _write_person(staging / "ONE", pid="ONE", roles=[_valid_role(**{"from": "2026-10-30"})])

        old_dest, old_run_tests = P.DEST, P.run_tests
        P.DEST = dest
        try:
            P.run_tests = lambda: (False, "--- FAIL: TestSingle")
            rc = P.main([str(staging / "ONE"), "--apply", "--no-fetch"])
            assert rc == 1
            assert not (dest / "ONE.yaml").exists(), "single promoted file was not rolled back"

            P.run_tests = lambda: (True, "ok")
            rc_ok = P.main([str(staging / "ONE"), "--apply", "--no-fetch"])
            assert rc_ok == 0
            assert (dest / "ONE.yaml").exists()
        finally:
            P.DEST, P.run_tests = old_dest, old_run_tests


def test_promote_all_rolls_back_when_run_tests_raises():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        staging = root / "staging"
        dest = root / "dest"
        (staging / "EXIST").mkdir(parents=True)
        (staging / "NEWP").mkdir(parents=True)
        dest.mkdir(parents=True)

        _write_person(staging / "EXIST", pid="EXIST", roles=[_valid_role(**{"from": "2026-10-30"})])
        _write_person(staging / "NEWP", pid="NEWP", roles=[_valid_role(**{"from": "2025-10-01"})])
        orig_exist = "id: EXIST\nname: Original Exist\n"
        (dest / "EXIST.yaml").write_text(orig_exist, encoding="utf-8")

        def raise_oserror():
            raise OSError("go binary missing")

        old_staging, old_dest, old_run_tests = P.STAGING, P.DEST, P.run_tests
        P.STAGING, P.DEST, P.run_tests = staging, dest, raise_oserror
        try:
            raised = False
            try:
                P.main(["--all", "--apply", "--force", "--no-fetch"])
            except OSError:
                raised = True
            assert raised, "expected OSError from run_tests to propagate"
            assert not (dest / "NEWP.yaml").exists(), "new file was not rolled back on exception"
            assert (dest / "EXIST.yaml").read_text(encoding="utf-8") == orig_exist, "existing file not restored"
        finally:
            P.STAGING, P.DEST, P.run_tests = old_staging, old_dest, old_run_tests


def test_promote_single_rolls_back_when_run_tests_raises():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        staging = root / "staging"
        dest = root / "dest"
        (staging / "ONE").mkdir(parents=True)
        dest.mkdir(parents=True)
        _write_person(staging / "ONE", pid="ONE", roles=[_valid_role(**{"from": "2026-10-30"})])
        (dest / "ONE.yaml").write_text("id: ONE\nname: Before\n", encoding="utf-8")

        def raise_oserror():
            raise OSError("go binary missing")

        old_dest, old_run_tests = P.DEST, P.run_tests
        P.DEST, P.run_tests = dest, raise_oserror
        try:
            raised = False
            try:
                P.main([str(staging / "ONE"), "--apply", "--force", "--no-fetch"])
            except OSError:
                raised = True
            assert raised, "expected OSError from run_tests to propagate"
            assert (dest / "ONE.yaml").read_text(encoding="utf-8") == "id: ONE\nname: Before\n"
        finally:
            P.DEST, P.run_tests = old_dest, old_run_tests


def test_newly_added_forbidden_fields_rejected():
    scope = _scope()
    newly_forbidden = (
        ("gjeld", 2000000),
        ("debt", 2000000),
        ("gaver", "Klokke"),
        ("gifts", "Watch"),
        ("utenlandsreiser", "Paris"),
        ("reiseutgifter", "5000"),
        ("eiendom", "GNR 1 BNR 2"),
        ("property", "Cabin"),
        ("foedselsdato", "1980-01-01"),
        ("fodselsdato", "1980-01-01"),
        ("doedsdato", "2099-01-01"),
    )
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        for key, val in newly_forbidden:
            doc = {
                "id": "TEST",
                "name": "Test Person",
                "scope": "representant",
                "consent_basis": "public_office",
                "party_id": "ap",
                key: val,
                "roles": [_valid_role()],
            }
            p = tmp / f"{key}.yaml"
            p.write_text(yaml.safe_dump(doc, allow_unicode=True, sort_keys=False), encoding="utf-8")
            errs = G.validate(p, scope, "2026-12-12", False)
            assert any("forbidden field" in e and key in e for e in errs), (
                f"expected forbidden field failure for {key}: {errs}"
            )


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
