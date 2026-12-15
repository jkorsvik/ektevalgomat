#!/usr/bin/env python3
import importlib.util
import json
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("build_meetings", ROOT / "tools" / "lobby" / "build_meetings.py")
build = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(build)


class MeetingSnapshotTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.index = json.loads((ROOT / "internal" / "data" / "lobby" / "meetings.json").read_text())

    def test_offline_rebuild_is_identical(self):
        rebuilt = build.build(offline=True)
        self.assertEqual(self.index, rebuilt)

    def test_only_public_fields_are_stored(self):
        allowed = {
            "id", "source", "party_id", "year", "date", "week", "date_label",
            "organisation", "topic", "participants", "party_participants",
        }
        for meeting in self.index["meetings"]:
            self.assertEqual(allowed, set(meeting), meeting["id"])

    def test_calendar_markers_and_empty_rows_are_not_meetings(self):
        rows = [
            ["2024", "", "", ""],
            ["Uke 4", "Valgkamp", "", ""],
            ["Uke 3", "", "", ""],
            ["Uke 2", "Studietur Brüssel", "", ""],
            ["Uke 1", "Bellona", "Klimaplan", "Sandra"],
        ]
        meetings, skipped = build.parse_mdg(rows)
        self.assertEqual(2, len(meetings))
        self.assertEqual(2, skipped)  # the year heading is a marker, not an excluded row
        self.assertEqual("Studietur Brüssel", meetings[0]["organisation"])
        self.assertEqual("Bellona", meetings[1]["organisation"])
        self.assertEqual("", meetings[0]["date"])
        self.assertEqual(2, meetings[0]["week"])

    def test_rodt_requires_both_participant_sides(self):
        with self.assertRaisesRegex(RuntimeError, "missing a required public field"):
            build.parse_rodt([["12.11.2026", "Tema", "Deltaker", ""]])


if __name__ == "__main__":
    unittest.main()
