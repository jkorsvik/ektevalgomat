"""Checks on promote.py, offline.

Run:  python3 tools/autopilot/test_promote.py     (also works under pytest)

Why the first test exists: promote.py was written before
TestDocsStateTheRealCounts landed. The Go test pins the README and the roadmap
to the dataset's real totals; promote.py bumped only loader_test.go. So every
evidence promotion failed go test and rolled back: the tool that moves content
could not move any, and nothing said so because a rollback looks like a clean
tree. The fix is only durable if the two lists of claims cannot drift apart, so
this test reads the Go test's own claim table and refuses a promote.py that
does not carry every entry.
"""

import pathlib
import re
import sys
import tempfile

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import promote  # noqa: E402

GO_TEST = pathlib.Path(__file__).resolve().parents[2] / "internal/scoring/docs_claims_test.go"


def go_claim_patterns() -> list[str]:
    """Every (file, pattern) pair the Go test asserts on, as written there."""
    src = GO_TEST.read_text()
    block = src[src.index("claims := []claim{"):src.index("}\n\n\troot := filepath.Join")]
    return re.findall(r'"([^"]+)",\s*`([^`]+)`', block)


def test_every_go_doc_claim_is_known_to_promote():
    pairs = go_claim_patterns()
    assert pairs, "parsed no claims out of docs_claims_test.go: the parse is broken, not the list"
    known = {(rel, pat) for rel, pat, _ in promote.DOC_CLAIMS}
    missing = [p for p in pairs if p not in known]
    assert not missing, (
        "docs_claims_test.go asserts claims promote.py cannot rewrite, so promotion will roll back: "
        + ", ".join(f"{rel}:{pat}" for rel, pat in missing)
    )


def test_bump_docs_sets_every_number():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        (root / "docs").mkdir()
        (root / "README.md").write_text(
            "Current state (2026-10-24): 60 statements, 615 evidence\n"
            "files. 54 of 60 statements have a coded position. 316 of\n"
            "the 615 evidence rows carry such an excerpt.\n"
        )
        (root / "docs/roadmap.md").write_text(
            "## Current state (2026-10-03)\n\n- **60 statements, 615 evidence files.**\n"
            "- **54 of 60 statements have a coded position.**\n"
        )
        old = promote.ROOT
        promote.ROOT = root
        try:
            out = promote.bump_docs({"statements": 61, "evidence": 700, "quoted": 320, "full": 55},
                                    "2026-11-01")
        finally:
            promote.ROOT = old
        readme, roadmap = out["README.md"], out["docs/roadmap.md"]
        assert "61 statements, 700 evidence" in readme, readme
        assert "55 of 61 statements have a coded position" in readme, readme
        assert re.search(r"320 of\s+the 700 evidence rows carry such an excerpt", readme), readme
        assert "Current state (2026-11-01)" in readme, readme
        assert "**61 statements, 700 evidence files.**" in roadmap, roadmap
        assert "**55 of 61 statements have a coded position.**" in roadmap, roadmap
        assert "## Current state (2026-11-01)" in roadmap, roadmap


def test_bump_docs_is_idempotent():
    """Promoting twice must not shift a number twice: a second run sees the
    already-correct text and leaves it alone."""
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        (root / "docs").mkdir()
        (root / "README.md").write_text("Current state (2026-10-24): 60 statements, 615 evidence\nfiles.\n")
        (root / "docs/roadmap.md").write_text("## Current state (2026-10-03)\n\n- **60 statements, 615 evidence files.**\n")
        counts = {"statements": 60, "evidence": 615, "quoted": 316, "full": 54}
        old = promote.ROOT
        promote.ROOT = root
        try:
            first = promote.bump_docs(counts, "2026-11-01")
            for rel, text in first.items():
                (root / rel).write_text(text)
            second = promote.bump_docs(counts, "2026-11-01")
        finally:
            promote.ROOT = old
        for rel in first:
            assert (root / rel).read_text() == second[rel], f"{rel} changed on a second identical run"


def test_real_counts_agrees_with_the_dataset():
    counts = promote.real_counts()
    files = list((promote.EVIDENCE).glob("*.yaml"))
    assert counts["evidence"] == len(files), (counts, len(files))
    assert counts["statements"] == len(list((promote.CONTENT / "statements").glob("*.yaml")))
    assert 0 < counts["quoted"] <= counts["evidence"], counts
    assert 0 < counts["full"] <= counts["statements"], counts


def _make_mini_repo(root: pathlib.Path) -> pathlib.Path:
    """Create a self-contained mini repo layout so promote() can run offline."""
    (root / "internal/data/content/statements").mkdir(parents=True)
    (root / "internal/data/content/parties").mkdir(parents=True)
    (root / "internal/data/content/evidence").mkdir(parents=True)
    (root / "internal/data/archive").mkdir(parents=True)
    (root / "internal/data/votes").mkdir(parents=True)
    (root / "docs").mkdir(parents=True)

    (root / "internal/data/content/statements/01.yaml").write_text("id: utsagn-01\ndimension: dim\n")
    (root / "internal/data/content/parties/ap.yaml").write_text("id: ap\n")
    (root / "internal/data/votes/index.json").write_text('{"votes": ["orig"]}\n')
    (root / "internal/data/votes/persons.json").write_text('{"persons": {"A": 1}}\n')
    (root / "internal/data/loader_test.go").write_text(
        'if got := len(Store.Statements); got != 1 { t.Errorf("Statements = %d, want 1", got) }\n'
        'if got := len(Store.Evidence); got != 0 { t.Errorf("Evidence = %d, want 0", got) }\n'
    )
    (root / "README.md").write_text(
        "Current state (2026-10-24): 1 statements, 0 evidence\n"
        "files. 0 of 1 statements have a coded position. 0 of\n"
        "the 0 evidence rows carry such an excerpt.\n"
    )
    (root / "docs/roadmap.md").write_text(
        "## Current state (2026-10-03)\n\n- **1 statements, 0 evidence files.**\n"
        "- **0 of 1 statements have a coded position.**\n"
    )
    item = root / "staging/dir-name"
    item.mkdir(parents=True)
    (item / "meta.yaml").write_text("id: real-item-id\nkind: evidence\n")
    (item / "01-ap-vote.yaml").write_text(
        "id: ev-1\nstatement_id: utsagn-01\nparty_id: ap\nposition: 1\n"
        "source_name: Votering 27523\n"
    )
    return item


def _patch_promote(root: pathlib.Path, **overrides):
    saved = {
        "ROOT": promote.ROOT,
        "CONTENT": promote.CONTENT,
        "EVIDENCE": promote.EVIDENCE,
        "PROGRAMS": promote.PROGRAMS,
        "TESTS": promote.TESTS,
        "ARCHIVE": promote.ARCHIVE,
        "VOTES": promote.VOTES,
        "QUEUE": promote.QUEUE,
    }
    promote.ROOT = root
    promote.CONTENT = root / "internal/data/content"
    promote.EVIDENCE = promote.CONTENT / "evidence"
    promote.PROGRAMS = promote.CONTENT / "programs"
    promote.TESTS = root / "internal/data/loader_test.go"
    promote.ARCHIVE = root / "internal/data/archive"
    promote.VOTES = root / "internal/data/votes"
    promote.QUEUE = root / "queue.yaml"
    for k, v in overrides.items():
        saved[k] = getattr(promote, k)
        setattr(promote, k, v)
    return saved


def _restore_promote(saved: dict):
    for k, v in saved.items():
        setattr(promote, k, v)


def test_promote_rebuilds_person_votes_after_votes_and_cleans_tempdirs():
    calls: list[str] = []
    created_tmpdirs: list[pathlib.Path] = []
    real_tmpdir = tempfile.TemporaryDirectory

    class TrackingTempDir(real_tmpdir):
        def __enter__(self):
            name = super().__enter__()
            created_tmpdirs.append(pathlib.Path(name))
            return name

    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        item = _make_mini_repo(root)

        def fake_rebuild_votes():
            calls.append("votes")
            (root / "internal/data/votes/index.json").write_text('{"votes": ["new"]}\n')
            return True, ""

        def fake_rebuild_person_votes():
            calls.append("person_votes")
            (root / "internal/data/votes/persons.json").write_text('{"persons": {"A": 2}}\n')
            return True, ""

        def fake_run_tests():
            calls.append("tests")
            return True, "ok"

        saved = _patch_promote(
            root,
            rebuild_votes=fake_rebuild_votes,
            rebuild_person_votes=fake_rebuild_person_votes,
            run_tests=fake_run_tests,
        )
        old_td = promote.tempfile.TemporaryDirectory
        promote.tempfile.TemporaryDirectory = TrackingTempDir
        try:
            ok, msg = promote.promote(item, dry=False)
        finally:
            promote.tempfile.TemporaryDirectory = old_td
            _restore_promote(saved)

        assert ok, msg
        assert calls == ["votes", "person_votes", "tests"], calls
        assert (root / "internal/data/votes/index.json").read_text() == '{"votes": ["new"]}\n'
        assert (root / "internal/data/votes/persons.json").read_text() == '{"persons": {"A": 2}}\n'
        assert created_tmpdirs, "expected TemporaryDirectory to be used"
        for td in created_tmpdirs:
            assert not td.exists(), f"temp backup dir leaked: {td}"


def test_promote_rolls_back_both_vote_indexes_on_person_vote_failure():
    created_tmpdirs: list[pathlib.Path] = []
    real_tmpdir = tempfile.TemporaryDirectory

    class TrackingTempDir(real_tmpdir):
        def __enter__(self):
            name = super().__enter__()
            created_tmpdirs.append(pathlib.Path(name))
            return name

    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        item = _make_mini_repo(root)

        def fake_rebuild_votes():
            (root / "internal/data/votes/index.json").write_text('{"votes": ["mutated"]}\n')
            return True, ""

        def fake_rebuild_person_votes():
            (root / "internal/data/votes/persons.json").write_text('{"persons": {"broken": true}}\n')
            return False, "party-line mismatch"

        saved = _patch_promote(
            root,
            rebuild_votes=fake_rebuild_votes,
            rebuild_person_votes=fake_rebuild_person_votes,
            run_tests=lambda: (_ for _ in ()).throw(AssertionError("tests must not run")),
        )
        old_td = promote.tempfile.TemporaryDirectory
        promote.tempfile.TemporaryDirectory = TrackingTempDir
        try:
            ok, msg = promote.promote(item, dry=False)
        finally:
            promote.tempfile.TemporaryDirectory = old_td
            _restore_promote(saved)

        assert not ok
        assert "person vote index rebuild failed" in msg, msg
        assert (root / "internal/data/votes/index.json").read_text() == '{"votes": ["orig"]}\n'
        assert (root / "internal/data/votes/persons.json").read_text() == '{"persons": {"A": 1}}\n'
        assert (item / "01-ap-vote.yaml").exists(), "staged file was not restored"
        assert list((root / "internal/data/content/evidence").glob("*.yaml")) == []
        for td in created_tmpdirs:
            assert not td.exists(), f"temp backup dir leaked on rollback: {td}"


def test_promote_rolls_back_votes_and_persons_on_go_test_failure():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        item = _make_mini_repo(root)

        def fake_rebuild_votes():
            (root / "internal/data/votes/index.json").write_text('{"votes": ["new"]}\n')
            return True, ""

        def fake_rebuild_person_votes():
            (root / "internal/data/votes/persons.json").write_text('{"persons": {"A": 2}}\n')
            return True, ""

        saved = _patch_promote(
            root,
            rebuild_votes=fake_rebuild_votes,
            rebuild_person_votes=fake_rebuild_person_votes,
            run_tests=lambda: (False, "--- FAIL: TestSomething"),
        )
        try:
            ok, msg = promote.promote(item, dry=False)
        finally:
            _restore_promote(saved)

        assert not ok
        assert "FAIL" in msg
        assert (root / "internal/data/votes/index.json").read_text() == '{"votes": ["orig"]}\n'
        assert (root / "internal/data/votes/persons.json").read_text() == '{"persons": {"A": 1}}\n'
        assert (item / "01-ap-vote.yaml").exists()
        assert list((root / "internal/data/content/evidence").glob("*.yaml")) == []


def test_subprocess_env_does_not_hardcode_missing_homebrew():
    import os
    env = promote._subprocess_env()
    parts = env.get("PATH", "").split(os.pathsep)
    if not os.path.isdir("/opt/homebrew/bin"):
        assert "/opt/homebrew/bin" not in parts, parts
    assert env.get("PATH")


def test_main_uses_meta_id_for_set_status():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        item = _make_mini_repo(root)
        (root / "queue.yaml").write_text(
            "items:\n  - id: real-item-id\n    status: pending\n"
        )
        recorded: list[tuple[str, str, str]] = []

        def fake_set_status(item_id: str, status: str, error: str = "") -> None:
            recorded.append((item_id, status, error))

        saved = _patch_promote(
            root,
            promote=lambda it, dry: (True, "ok"),
            set_status=fake_set_status,
        )
        try:
            rc = promote.main([str(item)])
        finally:
            _restore_promote(saved)

        assert rc == 0
        assert recorded == [("real-item-id", "passed", "")], recorded


def test_promote_evidence_rolls_back_when_run_tests_raises():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        item = _make_mini_repo(root)
        orig_readme = (root / "README.md").read_text()
        orig_loader = (root / "internal/data/loader_test.go").read_text()

        def fake_rebuild_votes():
            (root / "internal/data/votes/index.json").write_text('{"votes": ["new"]}\n')
            return True, ""

        def fake_rebuild_person_votes():
            (root / "internal/data/votes/persons.json").write_text('{"persons": {"A": 2}}\n')
            return True, ""

        def raise_oserror():
            raise OSError("go binary missing")

        saved = _patch_promote(
            root,
            rebuild_votes=fake_rebuild_votes,
            rebuild_person_votes=fake_rebuild_person_votes,
            run_tests=raise_oserror,
        )
        try:
            raised = False
            try:
                promote.promote(item, dry=False)
            except OSError:
                raised = True
            assert raised, "expected OSError from run_tests to propagate"
            assert (root / "internal/data/votes/index.json").read_text() == '{"votes": ["orig"]}\n'
            assert (root / "internal/data/votes/persons.json").read_text() == '{"persons": {"A": 1}}\n'
            assert (root / "README.md").read_text() == orig_readme
            assert (root / "internal/data/loader_test.go").read_text() == orig_loader
            assert (item / "01-ap-vote.yaml").exists()
            assert list((root / "internal/data/content/evidence").glob("*.yaml")) == []
        finally:
            _restore_promote(saved)


def test_promote_program_rolls_back_when_run_tests_raises():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        _make_mini_repo(root)
        prog_item = root / "staging/prog-ap"
        prog_item.mkdir(parents=True)
        (prog_item / "meta.yaml").write_text("id: prog-ap\nkind: program\nparty: ap\n")
        (prog_item / "ap.yaml").write_text("id: ap\npoints: []\n")

        def raise_oserror():
            raise OSError("go binary missing")

        saved = _patch_promote(root, run_tests=raise_oserror)
        try:
            raised = False
            try:
                promote.promote(prog_item, dry=False)
            except OSError:
                raised = True
            assert raised, "expected OSError from run_tests to propagate"
            assert not (root / "internal/data/content/programs/ap.yaml").exists()
        finally:
            _restore_promote(saved)


if __name__ == "__main__":
    fails = 0
    for name, fn in sorted(globals().items()):
        if name.startswith("test_") and callable(fn):
            try:
                fn()
                print(f"ok   {name}")
            except AssertionError as e:
                fails += 1
                print(f"FAIL {name}: {e}")
    print(f"\n{len([n for n in globals() if n.startswith('test_')]) - fails}/"
          f"{len([n for n in globals() if n.startswith('test_')])} passed")
    sys.exit(1 if fails else 0)
