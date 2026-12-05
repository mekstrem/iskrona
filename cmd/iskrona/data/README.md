# NPC station catalog

`npc-stations.tsv` contains the Tranquility NPC station IDs from build
`3772124` (release `20261202T110648Z`), paired with English station names
resolved on 2026-12-05. It contains 5,211 rows, sorted by numeric station ID,
as UTF-8 `ID<TAB>name<LF>`.

SHA-256: `559d48af4dc3dc90df0c373c91a33b519821300ea5c66cbcb7aab282e9548599`.

To refresh, run `python cmd/iskrona/data/refresh_npc_stations.py` from the
repository root. The script follows `tables.npcStations.jsonl.url` from
[CCP's Tranquility SDE manifest](https://sde.evetech.net/tranquility/latest/),
and resolves IDs with CCP's public
[`POST /universe/names/`](https://esi.evetech.net/latest/universe/names/).
It replaces the TSV only after checking that every requested ID resolved once
as a station. Review the diff and update the build, release, resolution date,
row count, and checksum above. Python and network access are needed only to refresh.

The station data and EVE Online are intellectual property of CCP hf.
© CCP hf. All rights reserved. The TSV is not covered by this project's
software license.
