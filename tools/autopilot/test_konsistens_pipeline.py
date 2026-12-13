"""Exercise the pipeline with staged synthetic records and no network or Cockpit writes."""

import hashlib
import json
import pathlib
import shlex
import sqlite3
import sys
import urllib.request
from contextlib import closing

import pytest
import yaml

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import konsistens_pipeline as pipeline  # noqa: E402
import verify_votes  # noqa: E402


QUOTE = "This is an excerpt from a synthetic source for offline tests."
SOURCE = "https://example.invalid/synthetic"
VOTE = "12345"
SIDS = ["utsagn-01", "utsagn-02", "utsagn-03", "utsagn-04"]
INTAKE_SCHEMA = "CREATE TABLE intake (id TEXT, boundary TEXT, repo TEXT, title TEXT, notes TEXT)"


def write_yaml(path, row):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(yaml.safe_dump(row, allow_unicode=True), encoding="utf-8")


@pytest.fixture(autouse=True)
def offline(monkeypatch):
    def unexpected_network(*args, **kwargs):
        pytest.fail("unexpected network fetch")

    monkeypatch.setattr(urllib.request, "urlopen", unexpected_network)


@pytest.fixture
def content(tmp_path):
    directory = tmp_path / "content"
    for sid in SIDS:
        write_yaml(directory / f"statements/{sid}.yaml",
                   {"id": sid, "text": f"Bør vi bevare kysten? ({sid})", "short_name": sid,
                    "dimension": "Syntetisk"})
    for party in ("ap", "v", "sv"):
        write_yaml(directory / f"parties/{party}.yaml", {"id": party})
    for i, sid in enumerate(SIDS):
        row = {"id": f"synthetic-current-{i}", "statement_id": sid, "party_id": "ap",
               "date": "2025 (synthetic observation)", "position": 0, "source_url": SOURCE}
        write_yaml(directory / f"evidence/{i}.yaml", row)
    return directory


def draft(sid="utsagn-01", party="ap"):
    return {
        "id": f"synthetic-{sid}-{party}",
        "statement_id": sid,
        "party_id": party,
        "actor": "Synthetic party",
        "date": "2022-02-01",
        "evidence_type": "voteringsspor",
        "evidence_class": "fakta",
        "scan_summary": "Synthetic summary.",
        "claim_action": "Synthetic vote claim.",
        "status": "stemte_for",
        "position": 1,
        "source_tier": "A",
        "source_name": f"Synthetic votering {VOTE}",
        "source_url": SOURCE,
        "verbatim_excerpt": QUOTE,
        "claim_confidence": "dokumentert",
        "context_note": "Synthetic context.",
        "retrieved_at": "2026-01-01",
    }


def source_responses():
    return {
        SOURCE: f"<p>{QUOTE}</p>".encode(),
        verify_votes.API.format(VOTE): json.dumps({"voteringsresultat_liste": [
            {"representant": {"parti": {"id": "A"}}, "votering": 2},
        ]}).encode(),
        verify_votes.FORSLAG.format(VOTE): b'{"voteringsforslag_liste":[]}',
    }


def run(command, content, *args, fetch_bytes=None):
    return pipeline.main([command, "--content-dir", str(content), *map(str, args)],
                         fetch_bytes=fetch_bytes)


def verify(content, packet, **kwargs):
    return run("verify", content, packet, "--offline",
               fetch_bytes=kwargs.pop("fetch_bytes", source_responses().__getitem__), **kwargs)


def receipt_for(packet):
    return packet.with_name(f"{packet.name}.receipt.json")


def test_plan_ranks_distinct_coded_years_and_writes_self_contained_packets(content, tmp_path):
    rows = [
        ("utsagn-03", "v", "2023-06-01", 0, ["utsagn-02"]),
        ("utsagn-03", "v", "2023-01-08", -1, []),
        ("utsagn-03", "sv", "2023-01-01", 1, []),
        ("utsagn-03", "sv", "2024-01-01", 1, []),
        ("utsagn-03", "v", "2024-01-01", None, []),
        ("utsagn-03", "", "2024-01-01", 1, []),
        ("utsagn-03", "sv", "unknown", 1, []),
        ("utsagn-04", "ap", "2024-01-01", 1, []),
    ]
    for i, (sid, party, date, position, secondary) in enumerate(rows):
        write_yaml(content / f"evidence/extra-{i}.yaml",
                   {"id": f"synthetic-extra-{i}", "statement_id": sid, "party_id": party,
                    "date": date, "position": position, "secondary_statement_ids": secondary})
    queue = tmp_path / "queue-history.yaml"
    write_yaml(queue, {"items": [{"id": "voteringsspor-utsagn-02-second-dates", "status": "blocked",
                                 "route": "innstilling", "cells_need_second_date": 99}]})
    output = tmp_path / "out"
    args = ("--queue-history", queue, "--output-dir", output)
    assert run("plan", content, *args) == 0
    gaps = json.loads((output / "gaps.json").read_text())["gaps"]
    assert [(g["statement_id"], g["cells_need_second_year"]) for g in gaps] == [
        ("utsagn-02", 2), ("utsagn-03", 2), ("utsagn-01", 1),
    ]
    first = gaps[0]
    assert [(cell["party_id"], cell["year"]) for cell in first["cells"]] == [("ap", 2025), ("v", 2023)]
    assert first["queue"] == {"status": "blocked", "route": "innstilling"}
    prompt = (output / first["prompt"]).read_text()
    for expected in ("tools/autopilot/method/history.md", "tools/autopilot/method/excerpt.md",
                     "verbatim_excerpt", "synthetic-extra-0", first["staging"], SOURCE, "Bør vi"):
        assert expected in prompt
    assert first["prompt"] in (output / "gaps.md").read_text()
    previous = {p.name: p.read_bytes() for p in output.rglob("*") if p.is_file()}
    assert run("plan", content, *args) == 0
    assert previous == {p.name: p.read_bytes() for p in output.rglob("*") if p.is_file()}


def test_plan_against_real_content(tmp_path):
    assert run("plan", pipeline.gate.CONTENT, "--output-dir", tmp_path) == 0
    gaps = json.loads((tmp_path / "gaps.json").read_text())["gaps"]
    assert len(gaps) > 10
    assert [gap["rank"] for gap in gaps] == list(range(1, len(gaps) + 1))
    assert [(-gap["cells_need_second_year"], gap["statement_id"]) for gap in gaps] == sorted(
        (-gap["cells_need_second_year"], gap["statement_id"]) for gap in gaps
    )
    top = gaps[0]
    sid = top["statement_id"]
    years = {}
    for path in (pipeline.gate.CONTENT / "evidence").glob("*.yaml"):
        row = yaml.safe_load(path.read_text())
        if (row.get("party_id") and row.get("position") is not None
                and sid in [row["statement_id"], *(row.get("secondary_statement_ids") or [])]):
            prefix = str(row.get("date")).strip()[:4]
            if prefix.isdecimal() and 1900 <= int(prefix) <= 2100:
                years.setdefault(row["party_id"], set()).add(int(prefix))
    assert {cell["party_id"]: {cell["year"]} for cell in top["cells"]} == {
        party: known for party, known in years.items() if len(known) == 1
    }
    assert (tmp_path / top["prompt"]).is_file()


def test_verify_green_checks_excerpt_vote_and_tilrading(content, tmp_path):
    packet = tmp_path / "packet"
    write_yaml(packet / "draft.yaml", {**draft(), "status": "stemte_mot"})
    (packet / "research.md").write_text("Synthetic search log.")
    responses = source_responses()
    responses[verify_votes.FORSLAG.format(VOTE)] = json.dumps({"voteringsforslag_liste": [
        {"forslag_betegnelse": "Komiteens tilråding", "forslag_tekst": "Forslaget vedtas ikke."}
    ]}).encode()
    seen = []

    def fetch(url):
        seen.append(url)
        return responses[url]

    assert verify(content, packet, fetch_bytes=fetch) == 0
    assert set(seen) == set(responses)
    receipt = json.loads(receipt_for(packet).read_text())
    assert receipt["verdict"] == "PASS"
    assert receipt["files_checked"] == 1
    assert len(receipt["packet_sha256"]) == 64
    assert receipt["packet"] == packet.name
    assert receipt["reports"][0]["ok"]


@pytest.mark.parametrize("mutation, expected_error", [
    ("schema", "missing field actor"),
    ("null", "empty field actor"),
    ("position", "position must be -2..2"),
    ("excerpt", "excerpt:"),
    ("vote", "party ap is not mot"),
    ("unanchored", "verifiable excerpt or vote"),
    ("empty", "no evidence YAML files checked"),
])
def test_verify_fails_closed_after_green_receipt(content, tmp_path, capsys, mutation, expected_error):
    packet = tmp_path / "packet"
    path = packet / "draft.yaml"
    row = draft()
    write_yaml(path, row)
    assert verify(content, packet) == 0
    if mutation == "empty":
        path.unlink()
    else:
        if mutation == "schema":
            del row["actor"]
        elif mutation == "null":
            row["actor"] = None
        elif mutation == "position":
            row["position"] = True
        elif mutation == "excerpt":
            row["verbatim_excerpt"] = "An entirely different text with unrelated words."
        elif mutation == "vote":
            row["status"] = "stemte_mot"
        else:
            row["status"] = "vedtatt"
            del row["verbatim_excerpt"]
        write_yaml(path, row)
    assert verify(content, packet) == 1
    receipt = json.loads(receipt_for(packet).read_text())
    assert receipt["verdict"] == "FAIL"
    assert receipt["files_checked"] == (0 if mutation == "empty" else 1)
    assert expected_error in capsys.readouterr().err


def test_verify_offline_reads_cache_and_fails_on_cache_miss(content, tmp_path, monkeypatch, capsys):
    packet = tmp_path / "packet"
    write_yaml(packet / "draft.yaml", draft())
    cache = tmp_path / "cache"
    cache.mkdir()
    monkeypatch.setattr(pipeline, "CACHE", cache)
    for url, response in source_responses().items():
        (cache / hashlib.sha256(url.encode()).hexdigest()).write_bytes(response)
    assert run("verify", content, packet, "--offline") == 0
    (cache / hashlib.sha256(verify_votes.API.format(VOTE).encode()).hexdigest()).unlink()
    assert run("verify", content, packet, "--offline") == 1
    assert "FETCH FileNotFoundError" in capsys.readouterr().err


def test_verify_detects_packet_change_during_check(content, tmp_path):
    packet = tmp_path / "packet"
    write_yaml(packet / "draft.yaml", draft())

    def mutating_fetch(url):
        (packet / "new.md").write_text("Added after the check began.")
        return source_responses()[url]

    assert verify(content, packet, fetch_bytes=mutating_fetch) == 1
    receipt = json.loads(receipt_for(packet).read_text())
    assert receipt["verdict"] == "FAIL"
    assert receipt["errors"] == ["packet changed while verifying"]


@pytest.fixture
def cockpit(tmp_path, monkeypatch):
    mesh = tmp_path / "personal-mesh"
    mesh.mkdir()
    monkeypatch.setenv("JM_CTRL_PERSONAL_MESH", str(mesh))
    database = mesh / "intake.sqlite"
    with closing(sqlite3.connect(database)) as db, db:
        db.execute(INTAKE_SCHEMA)
    log = tmp_path / "ctrl.jsonl"
    monkeypatch.setenv("PIPELINE_TEST_CTRL_LOG", str(log))
    ctrl = tmp_path / "mock ctrl"
    ctrl.write_text(f"""#!{sys.executable}
import json
import os
import pathlib
import sqlite3
import sys
import uuid

args = sys.argv[1:]
assert args[:8] == ['propose', '--boundary', 'personal', '--repo', 'ektevalgomat',
                    '--level', 'L2', '--notes'], args
assert len(args) == 10, args
notes, title = args[8:]
with sqlite3.connect(pathlib.Path(os.environ['JM_CTRL_PERSONAL_MESH']) / 'intake.sqlite') as db:
    db.execute('INSERT INTO intake VALUES (?, ?, ?, ?, ?)',
               (str(uuid.uuid4()), 'personal', 'ektevalgomat', title, notes))
with open(os.environ['PIPELINE_TEST_CTRL_LOG'], 'a') as log:
    print(json.dumps(args), file=log)
""", encoding="utf-8")
    ctrl.chmod(0o700)
    return ctrl, database, log


def passing_packets(content, tmp_path, sids):
    receipts = []
    for sid in sids:
        packet = tmp_path / sid
        write_yaml(packet / "draft.yaml", draft(sid))
        assert verify(content, packet) == 0
        receipts.append(receipt_for(packet))
    return receipts


def test_propose_defaults_to_dry_run_and_prints_exact_payload(content, tmp_path, cockpit, capsys):
    ctrl, _, log = cockpit
    receipt, = passing_packets(content, tmp_path, SIDS[:1])
    capsys.readouterr()
    assert run("propose", content, receipt, "--ctrl", ctrl) == 0
    command = shlex.split(capsys.readouterr().out)
    assert command[:9] == [
        str(ctrl), "propose", "--boundary", "personal", "--repo", "ektevalgomat",
        "--level", "L2", "--notes",
    ]
    assert command[-1] == "Konsistens: historisk evidens for utsagn-01"
    assert "1 of 1 single-year cells: ap (2025 + 2022)" in command[-2]
    assert "synthetic-utsagn-01-ap" in command[-2]
    assert command[-2].endswith(SOURCE)
    assert not log.exists()


def test_propose_apply_deduplicates_title_and_item_id_and_honors_cap(content, tmp_path, cockpit, capsys):
    ctrl, database, log = cockpit
    receipts = passing_packets(content, tmp_path, SIDS)
    with closing(sqlite3.connect(database)) as db, db:
        db.executemany("INSERT INTO intake VALUES (?, ?, ?, ?, ?)", [
            ("existing-title", "personal", "ektevalgomat", "KONSISTENS: historisk evidens for utsagn-01", ""),
            ("existing-item", "personal", "ektevalgomat", "Renamed card",
             "Item ID: voteringsspor-utsagn-02-second-dates"),
        ])
    args = ("--apply", "--ctrl", ctrl, "--max-proposals", 1)
    assert run("propose", content, *reversed(receipts), *args) == 0
    assert "SKIP duplicate voteringsspor-utsagn-01-second-dates" in capsys.readouterr().out
    calls = [json.loads(line) for line in log.read_text().splitlines()]
    assert [call[-1] for call in calls] == ["Konsistens: historisk evidens for utsagn-03"]
    assert run("propose", content, *receipts[:3], *args) == 0
    assert len(log.read_text().splitlines()) == 1
    assert run("propose", content, *receipts, *args) == 0
    assert len(log.read_text().splitlines()) == 2


def test_propose_default_cap_is_three(content, tmp_path, cockpit):
    ctrl, _, log = cockpit
    receipts = passing_packets(content, tmp_path, SIDS)
    assert run("propose", content, *receipts, "--apply", "--ctrl", ctrl) == 0
    assert len(log.read_text().splitlines()) == 3


@pytest.mark.parametrize("mutation", ["draft", "new-file", "renamed-file", "fail-receipt", "same-year"])
def test_propose_rejects_invalid_or_stale_receipts_before_any_cockpit_call(
    content, tmp_path, cockpit, capsys, mutation,
):
    ctrl, _, log = cockpit
    first, receipt = passing_packets(content, tmp_path, SIDS[:2])
    packet = tmp_path / SIDS[1]
    if mutation == "draft":
        write_yaml(packet / "draft.yaml", {**draft(SIDS[1]), "position": -1})
    elif mutation == "new-file":
        (packet / "notes.txt").write_text("An addition to the checked packet.")
    elif mutation == "renamed-file":
        (packet / "draft.yaml").rename(packet / "renamed.yaml")
    elif mutation == "fail-receipt":
        doc = json.loads(receipt.read_text())
        receipt.write_text(json.dumps({**doc, "verdict": "FAIL"}))
    else:
        write_yaml(packet / "draft.yaml", {**draft(SIDS[1]), "date": "2025-01-01"})
        assert verify(content, packet) == 0
    assert run("propose", content, first, receipt, "--apply", "--ctrl", ctrl) == 1
    expected = {"fail-receipt": "expected a PASS receipt", "same-year": "no coded evidence"}
    assert expected.get(mutation, "packet_sha256 mismatch") in capsys.readouterr().err
    assert not log.exists()
