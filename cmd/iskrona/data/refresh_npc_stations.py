"""Refresh the embedded NPC station catalog from CCP (Python 3, stdlib only)."""

import gzip
import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.request import Request, urlopen


MANIFEST = "https://sde.evetech.net/tranquility/latest/"
NAMES = "https://esi.evetech.net/latest/universe/names/"
TARGET = Path(__file__).with_name("npc-stations.tsv")


def download(url, ids=None):
    headers = {"User-Agent": "iskrona NPC station catalog refresh"}
    body = None
    if ids is not None:
        headers.update({"Accept-Language": "en", "Content-Type": "application/json"})
        body = json.dumps(ids).encode("ascii")
    with urlopen(Request(url, data=body, headers=headers), timeout=30) as response:
        data = response.read()
        return gzip.decompress(data) if response.headers.get("Content-Encoding") == "gzip" else data


def main():
    manifest = json.loads(download(MANIFEST))
    build = manifest["buildNumber"]
    release = manifest["release"]
    table = manifest["tables"]["npcStations"]["jsonl"]["url"]
    ids = set()
    for line in download(table).splitlines():
        station_id = json.loads(line)["stationID"]
        if type(station_id) is not int or not 0 < station_id < 2**63 or station_id in ids:
            raise ValueError(f"invalid or duplicate SDE station ID: {station_id!r}")
        ids.add(station_id)
    if not ids:
        raise ValueError("SDE npcStations is empty")
    ids = sorted(ids)

    names = {}
    for offset in range(0, len(ids), 1000):
        batch = ids[offset : offset + 1000]
        missing = set(batch)
        for row in json.loads(download(NAMES, batch)):
            station_id, name = row["id"], row["name"]
            if type(station_id) is not int or station_id not in missing or row["category"] != "station":
                raise ValueError(f"unexpected ESI station row: {row!r}")
            if not isinstance(name, str) or not name.strip() or any(c in name for c in "\t\r\n\0"):
                raise ValueError(f"invalid name for NPC station {station_id}: {name!r}")
            names[station_id] = name
            missing.remove(station_id)
        if missing:
            raise ValueError(f"ESI omitted station IDs: {sorted(missing)}")

    output = "".join(f"{station_id}\t{names[station_id]}\n" for station_id in ids).encode("utf-8")
    with TemporaryDirectory(dir=TARGET.parent) as directory:
        temp = Path(directory) / TARGET.name
        temp.write_bytes(output)
        temp.replace(TARGET)
    print(f"SDE build {build} ({release}); {len(ids)} stations, {len(output)} bytes")
    print(f"SHA256 {hashlib.sha256(output).hexdigest()}")


if __name__ == "__main__":
    main()
