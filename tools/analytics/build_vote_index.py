# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Build the vote index: every cited votering, with each party's side on it.

Usage:
  uv run tools/analytics/build_vote_index.py            # write the index
  uv run tools/analytics/build_vote_index.py --dry-run

Why this file exists: the site can say what one party did on one statement, but
it cannot answer "who votes with whom", because nothing in the dataset holds a
vote as a party-by-party record. The evidence rows cite 400+ voterings and name
each party's side in prose; the tallies themselves are never stored. A
vote-alignment map needs them as data.

So this walks every evidence file that cites a vote, fetches the official tally
for each cited votering, and writes one generated artefact under
internal/data/votes/. It is generated, never hand-written: re-running it against
the same sources must reproduce the same file, and a test checks that every
cit votering in the content appears in the index.

What it is not: an opinion about what a vote "means". It records, per vote, the
proposal text as the Stortinget API states it, the date, whether it carried, and
each party's side computed from the official per-representative rows. Reading
those as a position stays a human act with a citation attached.

Exhaustive mode: `--sessions` widens the index beyond the content. For each session
it lists every sak, asks for that sak's voterings, and adds them all. Without it the
run is as wide as the evidence, so a fresh index is exactly the cited voterings --
but an existing index keeps the sessions it already records, because the bare
invocation is the easiest one to reach by accident and it used to rewrite 6848
votes as the 104 the content cites. `--replace` is the deliberate rebuild. Two facts
cost real time to find and are recorded here so nobody rediscovers them: the API has no
session-level votering listing (voteringer?sesjonid= answers 400, "missing SakId"),
and the per-sak payload names its list `sak_votering_liste` with the id under
`votering_id`. Reading `voteringer_liste` returns an empty list on every sak and
looks like absence of data, which is how this was first misdiagnosed.

Which of those claims are re-checked, and which are inherited (2026-10-27):

  verified against cached payloads
    saker?sesjonid=2025-2026 -> `saker_liste`, 663 saker; `sak_votering_liste`
    present in 543 cached per-sak payloads, `voteringer_liste` in none.
  inherited, not re-checked
    the 400 from voteringer?sesjonid=. No cached error body exists to check it
    against. Treat it as the prior session's finding until one does.

A walk resumes from the fetch cache, so a run killed by a network loss costs only
the saker it had not reached. Set `session` on a vote only when the walk found it:
an empty `session` means "reached through a citation, session unknown", never "this
vote belongs to no session". Nothing reads `session` yet -- the Go `Vote` type does
not carry it, so it is stored, not shown. Add the field there only when a page
needs it; an empty column is worse than a missing one.

Codes, as verified in tools/verify/verify_votes.py against vote 26387's official
totals: 2 = for, 3 = mot, 1 = ikke tilstede.
"""

import argparse
import datetime
import hashlib
import json
import os
import pathlib
import re
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/verify"))
sys.path.insert(0, str(ROOT / "tools/autopilot"))
import verify_votes as vv  # noqa: E402  - one implementation of id extraction and party mapping

EVIDENCE = ROOT / "internal/data/content/evidence"
OUT = ROOT / "internal/data/votes"
CACHE = pathlib.Path.home() / ".cache/ektevalgomat-sources"
BASE = "https://data.stortinget.no/eksport"
FORSLAG = BASE + "/voteringsforslag?voteringid={}&format=json"
RESULTAT = BASE + "/voteringsresultat?voteringid={}&format=json"
VOTERINGER = BASE + "/voteringer?sakid={}&format=json"
SAKER = BASE + "/saker?sesjonid={}&format=json"

CODE = {2: "for", 3: "mot", 1: "ikke_tilstede"}
API_TO_ID = {v: k for k, v in vv.PARTY.items()}  # "A" -> "ap"


# One politeness gate for the whole process. The API answers 429 to a fast scan,
# so the workers share a minimum interval between requests instead of each running
# at its own speed. Threads make this file roughly four times faster; the gate is
# what keeps that from turning into a ban.
GATE = threading.Lock()
NEXT_SLOT = [0.0]
MIN_INTERVAL = 0.34  # the interval the serial walk used against 429; keep it, now process-wide


def wait_for_slot() -> None:
    with GATE:
        now = time.monotonic()
        slot = max(now, NEXT_SLOT[0])
        NEXT_SLOT[0] = slot + MIN_INTERVAL
    delay = slot - time.monotonic()
    if delay > 0:
        time.sleep(delay)


def fetch(url: str, tries: int = 12) -> dict:
    """GET + JSON, cached by URL under CACHE; 429-backed-off so a burst is safe.

    Safe to call from several threads: the cache file is written to a temp name that
    includes the thread id, then moved into place, so two workers meeting the same
    URL cannot leave a half-written entry.
    """
    CACHE.mkdir(parents=True, exist_ok=True)
    f = CACHE / hashlib.sha256(url.encode()).hexdigest()
    if f.exists() and f.stat().st_size > 0:
        return json.loads(f.read_bytes())
    backoff = 3.0
    for _ in range(tries):
        try:
            wait_for_slot()
            req = urllib.request.Request(url, headers={"User-Agent": "ektevalgomat vote index"})
            with urllib.request.urlopen(req, timeout=60) as r:
                body = r.read()
            tmp = f.with_suffix(f".{os.getpid()}.{threading.get_ident()}.tmp")
            tmp.write_bytes(body)
            os.replace(tmp, f)
            return json.loads(body)
        except urllib.error.HTTPError as e:
            if e.code == 429:
                time.sleep(backoff)
                backoff = min(backoff * 1.7, 30)
                continue
            raise
    raise RuntimeError(f"gave up after {tries} tries: {url}")


def strip_html(s: str | None) -> str:
    if not s:
        return ""
    s = re.sub(r"<[^>]+>", " ", s)
    s = s.replace("&nbsp;", " ").replace("&amp;", "&").replace("&lt;", "<").replace("&gt;", ">")
    return re.sub(r"\s+", " ", s).strip()


def _api_party(r: dict) -> str:
    return ((r.get("representant") or {}).get("parti", {}) or {}).get("id") or ""


def role(rows: list[dict]) -> dict[str, str]:
    """Per party id -> for | mot | split | absent, for the nine parties.

    A split is not a side: 3 for and 3 against is a different fact from either,
    and collapsing it to a majority would silently invent a position.
    """
    return _sides(rows, lambda r: API_TO_ID.get(_api_party(r) or ""))


def unmapped(rows: list[dict]) -> dict[str, str]:
    """Parties that voted but are not one of the nine, by their API id.

    The Storting has carried parties outside the nine that matter to this dataset.
    Votering 18486 fell 21 for; the nine account for 20 and the 21st is Irene Ojala
    of Pasientfokus (API id PF). Dropping her made the artefact state a tally the
    division did not have, and nothing noticed, because an unknown party id and a
    party that did not vote both produced no entry. Recording them costs a field on
    the handful of votes that have one.
    """
    return _sides(rows, lambda r: None if API_TO_ID.get(_api_party(r) or "")
                  else (_api_party(r) or None))


def _sides(rows: list[dict], keyfn) -> dict[str, str]:
    tally: dict[str, dict[str, int]] = {}
    for r in rows:
        pid = keyfn(r)
        if not pid:
            continue
        bucket = tally.setdefault(pid, {"for": 0, "mot": 0})
        label = CODE.get(r.get("votering"))
        if label in ("for", "mot"):
            bucket[label] += 1
    out = {}
    for pid, b in tally.items():
        if b["for"] and b["mot"]:
            # The same rule verify_votes.py applies, so the artefact and the checker
            # cannot disagree about what a party did. A party is split only when the
            # minority is above 20 % of its votes; below that, one dissenter does not
            # dissolve a party line. The old "any dissent is split" made Høyre "split"
            # on a 1-for/20-against division while every row coding it said "mot".
            if min(b["for"], b["mot"]) * 4 > max(b["for"], b["mot"]):
                out[pid] = "split"
            else:
                out[pid] = "for" if b["for"] > b["mot"] else "mot"
        elif b["for"]:
            out[pid] = "for"
        elif b["mot"]:
            out[pid] = "mot"
        else:
            out[pid] = "absent"
    return out


def _iso_date(raw) -> str:
    """A Stortinget /Date(ms+offset)/ as YYYY-MM-DD, in the offset it states.

    The offset matters: a vote taken at 23:40 Oslo time is that day, not the next
    one in UTC. Reading only the raw milliseconds would move a December vote into
    January.
    """
    m = re.search(r"Date\((\d+)([+-]\d{4})?\)", str(raw or ""))
    if not m:
        return ""
    ms, off = int(m.group(1)), m.group(2) or "+0000"
    delta = datetime.timedelta(hours=int(off[1:3]), minutes=int(off[3:5])) * (
        1 if off[0] == "+" else -1)
    return datetime.datetime.fromtimestamp(ms / 1000, datetime.timezone(delta)).date().isoformat()


def session_from_date(d: str) -> str:
    """The Storting session a vote belongs to, from its own date.

    A session opens in October and runs to September, so January 2026 is the
    2025-2026 session. Returns "" for a vote with no date, which is the artefact's
    existing meaning for "unknown" rather than a guess.
    """
    if not d:
        return ""
    y, m = int(d[:4]), int(d[5:7])
    start = y - 1 if m < 10 else y
    return f"{start}-{start + 1}"


def session_votes(sessions: list[str]) -> tuple[dict[int, str], dict[int, str]]:
    """votering id -> session, from every sak in every named session.

    A case that spans two sessions is listed by both, and each listing returns the
    case's whole `sak_votering_liste`, so a votering cited by a carried-over case is
    claimed by more than one session (measured 2026-10-27: 511 of 6838). The API has
    no votering->sak endpoint (eksport/votering returns 404), so which session a vote
    was actually taken in cannot be derived from the listing, and neither can its
    date. Assigning the last session that named it made the field
    a function of iteration order: the same inputs wrote 2023-2024 or 2024-2025
    depending on the order the sessions were passed. Those votes are recorded as
    unknown ("") instead, which is what the artefact already means by an empty
    session, rather than asserting one of the candidates.
    """
    claims: dict[int, set[str]] = {}
    dates: dict[int, str] = {}
    for ses in sessions:
        sak_list = fetch(SAKER.format(ses)).get("saker_liste") or []
        got = 0
        for sak in sak_list:
            sid = sak.get("id")
            if not sid:
                continue
            try:
                body = fetch(VOTERINGER.format(sid))
            except Exception as e:  # noqa: BLE001 - report, never hide
                print(f"  sak {sid} ({ses}): fetch failed: {e}", file=sys.stderr)
                continue
            for v in body.get("sak_votering_liste") or []:
                vid = v.get("votering_id")
                if not vid or vid < 0:
                    continue
                claims.setdefault(int(vid), set()).add(ses)
                d = _iso_date(v.get("votering_tid"))
                if d:
                    dates.setdefault(int(vid), d)
                got += 1
        print(f"  {ses}: {len(sak_list)} saker, {got} voterings", file=sys.stderr)
    out: dict[int, str] = {}
    ambiguous = 0
    resolved = 0
    for vid, ses_set in claims.items():
        if len(ses_set) == 1:
            out[vid] = next(iter(ses_set))
            continue
        # A carried-over case is listed by both sessions, so the listing names two
        # candidates for one vote. The vote's own votering_tid decides it: a Storting
        # year runs from October to September, so a vote dated January belongs to the
        # session that opened the previous October. Measured 2026-10-29 against the
        # labels already in the index: the rule agrees on all 232 of the votes whose
        # id is claimed by more than one session, and on 21 594 of 21 594 labelled
        # votes overall. Only a vote with no date of its own stays unknown.
        match = [s for s in ses_set if s == session_from_date(dates.get(vid, ""))]
        if len(match) == 1:
            out[vid] = match[0]
            resolved += 1
        else:
            out[vid] = ""
            ambiguous += 1
    if resolved:
        print(f"  {resolved} votering(s) named by more than one session resolved by votering_tid",
              file=sys.stderr)
    if ambiguous:
        print(f"  {ambiguous} votering(s) are named by more than one session and carry no "
              f"date: session left empty rather than asserting a candidate", file=sys.stderr)
    print(f"  {len(dates)} votering(s) carry their own date from votering_tid",
          file=sys.stderr)
    return out, dates


def cited_votes() -> dict[str, dict]:
    """votering id -> {evidence_ids, party_ids}, from what the content cites."""
    cites: dict[str, dict] = {}
    for p in sorted(EVIDENCE.glob("*.yaml")):
        d = yaml.safe_load(p.read_text()) or {}
        ids = vv.vote_ids(f"{d.get('source_name') or ''} {d.get('source_url') or ''} "
                          f"{d.get('context_note') or ''} {d.get('claim_action') or ''}")
        for vid in ids:
            e = cites.setdefault(vid, {"evidence_ids": [], "parties": []})
            e["evidence_ids"].append(d.get("id") or p.stem)
            # Only a party with an actual coded position can have that position
            # rest on this vote. A row that cites the vote but resolves to no
            # position (position: null, e.g. a party that voted for a proposal and
            # for its rejection) belongs in cited_by, not here: listing it made the
            # artefact claim KrF was coded on votering 18486 when KrF has no KrF
            # position on utsagn-49 at all.
            pid = (d.get("party_id") or "").strip()
            if pid and d.get("position") is not None and pid not in e["parties"]:
                e["parties"].append(pid)
    return cites


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--workers", type=int, default=3,
                    help="parallel fetchers; the shared gate keeps the request rate polite")
    ap.add_argument("--replace", action="store_true",
                    help="replace the index instead of merging with its existing sessions")
    ap.add_argument("--sessions", default="",
                    help="comma-separated sessions to walk exhaustively, e.g. 2025-2026,2024-2025")
    args = ap.parse_args(argv)

    cites = cited_votes()
    if not cites:
        print("no cited votes found in the content: treat as failure", file=sys.stderr)
        return 2
    print(f"content cites {len(cites)} distinct voterings", file=sys.stderr)

    wide: dict[int, str] = {}
    dates: dict[int, str] = {}
    sessions = [x.strip() for x in args.sessions.split(",") if x.strip()]
    # A union with the sessions the index already holds, not a replacement.
    # The artefact is regenerated from the sessions named, so running one session
    # on its own used to DELETE every other session's votes: 2075 became 0 while the
    # run reported success and wrote a smaller file. A partial run may only grow
    # the corpus. --replace is there for a deliberate rebuild.
    #
    # This applies to the bare invocation too, which is the one in the usage block
    # above and the easiest to reach by accident: with no --sessions it names no
    # session at all, so 6848 votes were rewritten as the 104 the content cites.
    # Measured with --dry-run before the guard was widened, 2026-10-27.
    if not args.replace and (OUT / "index.json").exists():
        try:
            prev = json.loads((OUT / "index.json").read_text()).get("votes") or []
        except Exception:  # noqa: BLE001 - a broken index is rebuilt, not trusted
            prev = []
        keep = sorted({v.get("session") for v in prev if v.get("session")})
        added = [x for x in keep if x not in sessions]
        if added:
            print(f"keeping {len(added)} session(s) already in the index: {', '.join(added)}",
                  file=sys.stderr)
            sessions = added + sessions
    if sessions:
        wide, dates = session_votes(sessions)
        print(f"{len(wide)} voterings found by walking {len(sessions)} session(s)", file=sys.stderr)

    allvids = sorted({int(v) for v in cites} | set(wide))

    def build(vid: int):
        """One vote record, or None when its tally could not be fetched."""
        key = str(vid)
        try:
            rows = fetch(RESULTAT.format(key)).get("voteringsresultat_liste") or []
        except Exception as e:  # noqa: BLE001 - report, never hide
            print(f"  votering {key}: fetch failed: {type(e).__name__}: {e}", file=sys.stderr)
            return None
        if not rows:
            print(f"  votering {key}: no per-representative rows (unanimous or not a vote)",
                  file=sys.stderr)
        try:
            fl = fetch(FORSLAG.format(key)).get("voteringsforslag_liste") or []
        except Exception as e:  # noqa: BLE001 - one unreadable proposal must not end the run
            print(f"  votering {key}: forslag fetch failed: {type(e).__name__}: {e}", file=sys.stderr)
            return None
        forslag = " | ".join(x for x in (strip_html(y.get("forslag_tekst")) for y in fl) if x)
        # The date comes free with the walk: every element of sak_votering_liste
        # carries votering_tid, and session_votes already reads that payload. It was
        # recorded here as unavailable for three iterations, on the correct but
        # irrelevant observation that eksport/votering returns 404 -- so a whole
        # second-date stream was written off as needing a live scan. It needs none.
        # Empty means the vote was reached through a citation, before any walk ran.
        # The date is read before the session, because the session falls back to it.
        date = dates.get(int(key), "")
        return {
            "votering_id": int(key),
            # A vote with no per-representative rows was taken unanimously (the
            # API returns resultat_type 5 and no party tally). It compares nothing,
            # so it is marked rather than dropped: the coverage test requires the
            # index to hold every cited votering, and silently omitting one would
            # make that test pass while the map lost a vote it cites.
            "unanimous": not rows,
            "forslag": forslag[:600],
            "parties": role(rows),
            # Absent, not empty, on the votes where the nine are the whole tally:
            # an empty map on all 14 946 votes is 300 KB that says nothing.
            **({"unmapped_parties": um} if (um := unmapped(rows)) else {}),
            "cited_by": (cites.get(key) or {}).get("evidence_ids") or [],
            "coded_parties": (cites.get(key) or {}).get("parties") or [],
            # The session is the walk's answer when it has one. A vote reached
            # through a citation before any walk ran had no session at all, and the
            # session the index kept could not pull it in: the union of sessions is
            # derived from the labels themselves, so an unlabelled vote was invisible
            # to the very walk that would have labelled it (measured 2026-10-29: 4 179
            # votes across 15 sessions). Its own date closes that loop.
            "session": wide.get(int(key)) or session_from_date(date),
            "date": date,
        }

    votes, failed = [], 0
    if args.workers > 1:
        from concurrent.futures import ThreadPoolExecutor
        with ThreadPoolExecutor(max_workers=args.workers) as pool:
            results = list(pool.map(build, allvids))
    else:
        results = [build(v) for v in allvids]
    for r in results:
        if r is None:
            failed += 1
        else:
            votes.append(r)
    votes.sort(key=lambda v: v["votering_id"])

    if not votes:
        print("fetched no votes at all: treat as failure", file=sys.stderr)
        return 2

    doc = {"generated_at": datetime.date.today().isoformat(), "votes": votes}
    unlabelled = sum(1 for v in votes if not v.get("session"))
    distinct = len({v["session"] for v in votes if v.get("session")})
    print(f"{len(votes)} votes over {distinct} session(s), {unlabelled} without a session "
          f"(a vote with neither a listing claim nor a date)", file=sys.stderr)
    body = json.dumps(doc, ensure_ascii=False, indent=1) + "\n"
    if args.dry_run:
        print(f"would write {len(votes)} votes to {OUT}/index.json ({len(body)} bytes)")
        return 0
    _write_text_atomic(OUT / "index.json", body)
    print(f"wrote {OUT}/index.json: {len(votes)} votes, {failed} fetch failures")
    return 0


def _write_text_atomic(path: pathlib.Path, body: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp = pathlib.Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(body)
            fh.flush()
            os.fsync(fh.fileno())
        os.replace(tmp, path)
    except Exception:
        tmp.unlink(missing_ok=True)
        raise


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
