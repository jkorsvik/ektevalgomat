"""Checks on the autopilot gate itself, offline and dependency-light.

Run:  python3 tools/autopilot/test_gate.py     (also works under pytest)

The queue check is here because of a real miss: an edit to queue.yaml left
an orphaned closing quote, nothing parsed the file, and the breakage went
unnoticed until the gate started reading it. A file that names every unit of
work has to be validated by something.
"""

import pathlib
import sys
import tempfile

import yaml

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import gate  # noqa: E402


def test_queue_parses_and_every_item_is_whole():
    q = yaml.safe_load(gate.QUEUE.read_text(encoding="utf-8"))
    assert q and q.get("items"), "queue.yaml has no items"
    for it in q["items"]:
        assert it.get("id"), f"queue item without an id: {it}"
        # "running" belongs here: the ektevalgomat-autopilot skill's loop step 2
        # sets an item running while its worker writes, so a set without it
        # rejects the state the documented workflow creates. Same shape as the
        # gate's CONFIDENCE set rejecting a value the corpus already used: the
        # check was calibrated against one author's idea, not the artefacts.
        # "refused" is the same miss once more: nine items carry it with the
        # search that failed, so a set without it rejects work the corpus
        # already documents. Read the queue's own values before extending this.
        assert it.get("status") in {"pending", "running", "passed", "failed", "blocked", "refused"}, \
            f"{it['id']}: unexpected status {it.get('status')!r}"


def test_queue_statuses_lookup():
    st = gate.queue_statuses()
    assert st.get("program-rodt") == "passed", st.get("program-rodt")


def test_empty_item_is_not_a_failure():
    """A promoted or not-yet-started item has nothing to check. Counting it
    as failed is how a gate trains its readers to ignore red."""
    with tempfile.TemporaryDirectory() as d:
        item = pathlib.Path(d) / "sp-45"
        item.mkdir()
        r = gate.check_item(item, set(), set(), set())
    assert r["files"] == 0
    checked, failed, empty = gate.summarise([r], {"sp-45": "passed"})
    assert checked == 0
    assert failed == 0, "an empty item must not count as a failure"
    assert empty == [("sp-45", "already promoted")], empty


def test_pending_empty_item_says_so():
    with tempfile.TemporaryDirectory() as d:
        item = pathlib.Path(d) / "budget-bredband"
        item.mkdir()
        r = gate.check_item(item, set(), set(), set())
    _, failed, empty = gate.summarise([r], {"budget-bredband": "pending"})
    assert failed == 0
    assert empty == [("budget-bredband", "pending, nothing staged yet")], empty


def test_a_real_failure_is_still_counted():
    """The guard's teeth: a file that fails must count, and be counted once."""
    good = {"item": "a", "files": 1, "ok": True, "reports": []}
    bad = {"item": "b", "files": 1, "ok": False, "reports": []}
    checked, failed, empty = gate.summarise([good, bad], {})
    assert checked == 2
    assert failed == 1, f"expected exactly 1 failure, got {failed}"
    assert empty == []


def test_summary_counts_files_not_items():
    one = {"item": "a", "files": 3, "ok": True, "reports": []}
    checked, failed, empty = gate.summarise([one], {})
    assert checked == 3
    assert failed == 0 and empty == []


def test_empty_item_with_ok_false_is_still_not_a_failure():
    """The precise fix, and the mutation target. The old gate both returned
    ok=False for a zero-file item AND counted it again in a separate
    files==0 sum. This pins the condition that actually changed."""
    r = {"item": "leftover", "files": 0, "ok": False, "reports": []}
    checked, failed, empty = gate.summarise([r], {"leftover": "passed"})
    assert checked == 0
    assert failed == 0, "a zero-file item must not count as failed even when ok is False"
    assert empty == [("leftover", "already promoted")], empty

def _valid_evidence(**overrides) -> dict:
    base = {
        "id": "ev-test-1",
        "statement_id": "utsagn-01",
        "party_id": "ap",
        "actor": "Arbeiderpartiet",
        "date": "2026-01-15",
        "evidence_type": "votering",
        "evidence_class": "fakta",
        "scan_summary": "Stemte for forslaget.",
        "claim_action": "Stemte for forslaget i Stortinget.",
        "status": "stemte_for",
        "source_tier": "A",
        "source_name": "Stortinget votering 27523",
        "source_url": "https://stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/Voteringsoversikt/?p=100&dnid=1#vt=27523",
        "claim_confidence": "dokumentert",
        "context_note": "Kontekst.",
        "retrieved_at": "2026-02-01",
    }
    base.update(overrides)
    return base


def test_program_errors_validates_plural_statements_and_rejects_singular():
    stmts = {"utsagn-01", "utsagn-02"}
    parties = {"ap"}
    dims = {"klima"}
    base = {
        "id": "ap",
        "source_url": "https://example.no/prog",
        "source_name": "Partiprogram",
    }

    ok_doc = {**base, "points": [{"quote": "Et langt nok sitat fra programmet.", "dimension": "klima",
                                  "statements": ["utsagn-01", "utsagn-02"]}]}
    assert gate.program_errors(ok_doc, parties, dims, stmts) == []

    bad_unknown = {**base, "points": [{"quote": "Et langt nok sitat fra programmet.",
                                       "statements": ["utsagn-01", "utsagn-99"]}]}
    errs = gate.program_errors(bad_unknown, parties, dims, stmts)
    assert any("utsagn-99" in e for e in errs), errs

    bad_dup = {**base, "points": [{"quote": "Et langt nok sitat fra programmet.",
                                   "statements": ["utsagn-01", "utsagn-01"]}]}
    errs = gate.program_errors(bad_dup, parties, dims, stmts)
    assert any("duplicate" in e.lower() or "twice" in e.lower() for e in errs), errs

    bad_type = {**base, "points": [{"quote": "Et langt nok sitat fra programmet.",
                                    "statements": "utsagn-01"}]}
    errs = gate.program_errors(bad_type, parties, dims, stmts)
    assert any("list" in e.lower() for e in errs), errs

    bad_singular = {**base, "points": [{"quote": "Et langt nok sitat fra programmet.",
                                        "statement": "utsagn-01"}]}
    errs = gate.program_errors(bad_singular, parties, dims, stmts)
    assert any("statement" in e.lower() for e in errs), errs


def test_program_errors_rejects_whitespace_and_non_string_statements():
    stmts = {"utsagn-01", "123"}
    parties = {"ap"}
    dims = {"klima"}
    base = {
        "id": "ap",
        "source_url": "https://example.no/prog",
        "source_name": "Partiprogram",
    }

    for bad_entry in (" utsagn-01 ", "utsagn-01\n", 123, None, ""):
        doc = {**base, "points": [{"quote": "Et langt nok sitat fra programmet.",
                                   "statements": [bad_entry]}]}
        errs = gate.program_errors(doc, parties, dims, stmts)
        assert any("unknown statement" in e for e in errs), f"expected rejection for {bad_entry!r}, got {errs}"


def test_schema_errors_validates_secondary_statement_ids():
    stmts = {"utsagn-01", "utsagn-02"}
    parties = {"ap"}

    ok_ev = _valid_evidence(secondary_statement_ids=["utsagn-02"])
    assert gate.schema_errors(ok_ev, stmts, parties) == []

    bad_ev = _valid_evidence(secondary_statement_ids=["utsagn-02", "utsagn-99"])
    errs = gate.schema_errors(bad_ev, stmts, parties)
    assert any("secondary_statement_id" in e and "utsagn-99" in e for e in errs), errs

    bad_type = _valid_evidence(secondary_statement_ids="utsagn-02")
    errs = gate.schema_errors(bad_type, stmts, parties)
    assert any("secondary_statement_ids" in e for e in errs), errs


def test_vote_status_regex_catches_suffixed_statuses_and_reads_claim_action():
    stmts = {"utsagn-01"}
    parties = {"ap"}

    # Vote id present ONLY in claim_action must satisfy schema_errors and be verified by vote_error.
    ev = _valid_evidence(
        status="stemte_for_forslaget",
        source_name="Stortinget sak 100",
        source_url="https://stortinget.no/no/Saker-og-publikasjoner/Saker/Sak/?p=100",
        context_note="Kontekst uten nummer.",
        claim_action="Stemte for i votering 27523.",
    )
    assert gate.schema_errors(ev, stmts, parties) == []

    # Missing vote id on suffixed status must fail schema_errors.
    ev_no_id = {**ev, "claim_action": "Stemte for uten id."}
    errs = gate.schema_errors(ev_no_id, stmts, parties)
    assert any("no vote id" in e for e in errs), errs

    # vote_error must NOT silently skip suffixed stemte_for_* / stemte_mot_*!
    seen_vids: list[str] = []
    old_fetch = gate.fetch_votes
    old_rejects = gate.rejects_proposal
    old_side = gate.party_side
    try:
        gate.fetch_votes = lambda vid: (seen_vids.append(vid) or [])
        gate.rejects_proposal = lambda vid: False
        # Party actually voted "mot", while status claims "stemte_for_forslaget" -> MUST fail!
        gate.party_side = lambda rows, party: ("mot", {"for": 0, "mot": 40})
        err = gate.vote_error(ev)
        assert err is not None and "not for" in err, err
        assert seen_vids == ["27523"], seen_vids

        # Suffixed stemte_mot_forslag when party voted "for" -> MUST fail!
        ev_mot = {**ev, "status": "stemte_mot_forslag"}
        gate.party_side = lambda rows, party: ("for", {"for": 40, "mot": 0})
        err_mot = gate.vote_error(ev_mot)
        assert err_mot is not None and "not mot" in err_mot, err_mot

        # Matching side passes.
        gate.party_side = lambda rows, party: ("for", {"for": 40, "mot": 0})
        assert gate.vote_error(ev) is None
    finally:
        gate.fetch_votes = old_fetch
        gate.rejects_proposal = old_rejects
        gate.party_side = old_side


def main() -> int:
    tests = [v for k, v in sorted(globals().items()) if k.startswith("test_") and callable(v)]
    bad = 0
    for t in tests:
        try:
            t()
            print(f"ok   {t.__name__}")
        except AssertionError as e:  # noqa: PERF203
            bad += 1
            print(f"FAIL {t.__name__}: {e}")
    print(f"\n{len(tests) - bad}/{len(tests)} passed")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
