"""Offline tests validating .github/workflows/weekly-harvest.yml (and CI E2E wiring)."""

from __future__ import annotations

import re
import shlex
import sys
from pathlib import Path
from typing import Any

import pytest
import yaml

HARVESTER_DIR = Path(__file__).resolve().parent
REPO_ROOT = HARVESTER_DIR.parents[1]
WORKFLOW_PATH = REPO_ROOT / ".github/workflows/weekly-harvest.yml"
CI_WORKFLOW_PATH = REPO_ROOT / ".github/workflows/ci.yml"

if str(HARVESTER_DIR) not in sys.path:
    sys.path.insert(0, str(HARVESTER_DIR))

import harvest_press as hp  # noqa: E402


def _load_workflow(path: Path) -> dict[str, Any]:
    assert path.exists(), f"missing workflow file: {path}"
    data = yaml.safe_load(path.read_text(encoding="utf-8"))
    assert isinstance(data, dict), f"{path} must parse to a YAML mapping"
    return data


def _get_triggers(doc: dict[str, Any]) -> dict[str, Any]:
    # PyYAML (YAML 1.1) parses an unquoted top-level `on:` key as boolean True.
    triggers = doc.get("on") if "on" in doc else doc.get(True)
    assert isinstance(triggers, dict), "workflow must declare a mapping under `on:`"
    return triggers


def _collect_run_blocks(doc: dict[str, Any]) -> list[str]:
    runs: list[str] = []
    for job in (doc.get("jobs") or {}).values():
        if not isinstance(job, dict):
            continue
        for step in job.get("steps") or []:
            if isinstance(step, dict) and isinstance(step.get("run"), str):
                runs.append(step["run"])
    return runs


def _extract_harvest_press_flags(run_blocks: list[str]) -> list[list[str]]:
    """Return lists of CLI flags passed to each tools/harvester/harvest_press.py call."""
    invocations: list[list[str]] = []
    cmd_re = re.compile(r"tools/harvester/harvest_press\.py([^\n|;&]*)")
    for block in run_blocks:
        # Join backslash-continued lines before scanning.
        joined = re.sub(r"\\\n[ \t]*", " ", block)
        for match in cmd_re.finditer(joined):
            tail = match.group(1).strip()
            # Drop shell redirections like 2>"$LOG" or >"$OUT".
            cleaned = re.sub(r"\d*>>?\s*(?:\"[^\"]*\"|'[^']*'|\S+)", "", tail)
            tokens = shlex.split(cleaned)
            flags = [tok.split("=", 1)[0] for tok in tokens if tok.startswith("-")]
            invocations.append(flags)
    return invocations


def test_weekly_harvest_yaml_syntax_and_triggers():
    doc = _load_workflow(WORKFLOW_PATH)
    triggers = _get_triggers(doc)

    assert "schedule" in triggers, "weekly-harvest.yml must declare a `schedule` trigger"
    schedule = triggers["schedule"]
    assert isinstance(schedule, list) and schedule, "`schedule` must be a non-empty list"
    cron = schedule[0].get("cron")
    assert isinstance(cron, str) and len(cron.split()) == 5, (
        f"invalid cron expression in schedule: {cron!r}"
    )

    assert "workflow_dispatch" in triggers, "weekly-harvest.yml must declare `workflow_dispatch`"
    dispatch = triggers["workflow_dispatch"]
    assert isinstance(dispatch, dict), "`workflow_dispatch` must be a mapping with inputs"
    inputs = dispatch.get("inputs") or {}
    assert "dry_run" in inputs, "`workflow_dispatch.inputs` must include optional `dry_run`"


def test_weekly_harvest_least_privilege_permissions():
    doc = _load_workflow(WORKFLOW_PATH)
    perms = doc.get("permissions")
    assert perms == {"contents": "read"}, (
        f"top-level permissions must be strictly {{'contents': 'read'}}, got {perms!r}"
    )
    for job_id, job in (doc.get("jobs") or {}).items():
        if isinstance(job, dict) and "permissions" in job:
            assert job["permissions"] == {"contents": "read"}, (
                f"job {job_id!r} must not elevate permissions beyond contents: read"
            )


def test_weekly_harvest_cli_flags_match_argparse_and_stay_symmetrical():
    doc = _load_workflow(WORKFLOW_PATH)
    run_blocks = _collect_run_blocks(doc)
    invocations = _extract_harvest_press_flags(run_blocks)
    assert invocations, "weekly-harvest.yml must invoke tools/harvester/harvest_press.py"

    parser = hp.build_arg_parser()
    valid_options: set[str] = set()
    for action in parser._actions:
        valid_options.update(action.option_strings)

    for flags in invocations:
        for flag in flags:
            assert flag in valid_options, (
                f"workflow passes unknown CLI flag {flag!r} to harvest_press.py; "
                f"valid options: {sorted(valid_options)}"
            )
        assert "--party" not in flags, (
            "weekly harvest must run symmetrically across all 9 parties (never pin --party)"
        )

    all_flags = {flag for flags in invocations for flag in flags}
    assert "--dry-run" in all_flags, "workflow must wire --dry-run for workflow_dispatch dry_run mode"
    assert "--out-dir" in all_flags, "workflow must direct harvest output to a temp --out-dir"


def test_weekly_harvest_uploads_artifact_writes_summary_and_never_autocommits():
    doc = _load_workflow(WORKFLOW_PATH)
    jobs = doc.get("jobs") or {}
    assert jobs, "weekly-harvest.yml must define at least one job"

    upload_steps = [
        step
        for job in jobs.values()
        if isinstance(job, dict)
        for step in (job.get("steps") or [])
        if isinstance(step, dict) and str(step.get("uses", "")).startswith("actions/upload-artifact@v4")
    ]
    assert upload_steps, "weekly-harvest.yml must upload report via actions/upload-artifact@v4"
    upload_with = upload_steps[0].get("with") or {}
    assert upload_with.get("retention-days") == 30, (
        f"upload-artifact retention-days must be 30, got {upload_with.get('retention-days')!r}"
    )

    combined_runs = "\n".join(_collect_run_blocks(doc))
    assert "GITHUB_STEP_SUMMARY" in combined_runs, (
        "weekly-harvest.yml must write a per-party summary to $GITHUB_STEP_SUMMARY"
    )

    forbidden_mutations = (
        "git commit",
        "git push",
        "gh pr create",
        "gh pr merge",
        "internal/data/content",
    )
    for forbidden in forbidden_mutations:
        assert forbidden not in combined_runs, (
            f"weekly-harvest.yml must never auto-commit/mutate content (found {forbidden!r})"
        )


def test_ci_workflow_runs_playwright_e2e_smoke():
    doc = _load_workflow(CI_WORKFLOW_PATH)
    combined_runs = "\n".join(_collect_run_blocks(doc))
    assert "tools/verify/e2e_smoke.py" in combined_runs, (
        ".github/workflows/ci.yml must run tools/verify/e2e_smoke.py"
    )
