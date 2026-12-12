# Public meeting registers

This directory builds the data behind `/lobby` and `/data/moter.json`.

It is separate from `tools/autopilot/lobby/`, whose person records describe
public roles and declared interests. A meeting record is not a role, a position,
or proof that a meeting changed a decision.

## Proven public sources

### Rødt

- Landing page: https://roedt.no/lobbyregister
- CSV: https://docs.google.com/spreadsheets/d/e/2PACX-1vT0t1J6-7LYDMvUlaiO1lzZL4FcF2vXQmHf7RWFGVgtOqjqizBlOM-BXP9XdS-YzrozY1dd2bqNZduB/pub?output=csv
- Columns: `Dato:`, `Tema:`, `Deltakere:`, `Fra Rødt:`.
- 879 meetings in the reviewed snapshot, exact dates from 2017-10-18 through
  2026-11-12. All rows have both participant sides populated.

### MDG

- Landing page: https://www.mdg.no/lobbyregister (redirects to the public sheet)
- CSV: https://docs.google.com/spreadsheets/u/0/d/1g89ENR1Qp_Q62rXoAY3nk1LxW6rSj8VFYaAVF2O7NM0/pub?output=csv
- Columns: `Dato`, `Organisasjon`, `Tema`, `Med`.
- 489 meetings in the reviewed snapshot, 2014 through 2025. Dates are normally
  year/week. Participant names can be first names or initials.
- Blank rows and calendar markers such as `Valgkamp` and `Sommerferie` are not
  imported as meetings. Rows with a real organisation but no topic stay, and the
  page says `Tema ikke oppgitt`.

These are party-published, self-reported tier-B sources. They do not cover the
other parties. A missing party or meeting is not evidence of no lobbying.

## Rebuild

```sh
uv run tools/lobby/build_meetings.py
uv run tools/lobby/build_meetings.py --offline
uv run tools/lobby/test_build_meetings.py
```

The default command fetches both CSVs, writes exact snapshots to
`research/raw/lobby/<party>.csv`, and writes normalized data to
`internal/data/lobby/meetings.json`. `--offline` uses the saved CSVs and
the retrieval date from the committed JSON. It reproduces the snapshot on
later days.

The collector fails on a changed header, a short/truncated source, duplicate
normalized meetings, or an implausibly small result. It prints counts instead of
relying on a report that the fetch succeeded.

## Data rules

- Keep participant and organisation text as published. Only layout whitespace is
  collapsed.
- Never resolve a first name or initial to a guessed identity.
- Never turn an MDG week into an exact day. The server may use the ISO week's
  Monday internally for sorting, but never renders it.
- Do not infer that a register row proves lobbying, agreement or influence.
- Do not infer that a party without a published register has no meetings.
- Only the documented public fields are stored. No private contact details,
  calendar access, private notes or enrichment from other persons' records.

The Go loader revalidates IDs, source counts, source linkage and date precision.
The server tests cover filters, pagination, missing fields and the open-data
export. The page and `/data` expose the original register and CSV links.

## National context

Innst. 135 S (2025–2026) asks for an investigation of a possible national
lobby register. It does not supply a national meeting database. The page links
to that primary source rather than describing this two-party snapshot as a
national register.
