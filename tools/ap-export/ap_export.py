"""Print an Archipelago file as JSON on stdout.

Run it with Archipelago's own interpreter, so its classes can be unpickled:
    third_party/.venv/bin/python tools/ap-export/ap_export.py --archipelago third_party/archipelago multidata seed.zip
"""

import argparse
import contextlib
import json
import os
import sys
import zipfile


def read_archive(path: str) -> bytes:
    if path.lower().endswith(".zip"):
        with zipfile.ZipFile(path) as zf:
            for name in zf.namelist():
                if name.endswith(".archipelago"):
                    return zf.read(name)
        raise SystemExit(f"no .archipelago file in {path}")
    with open(path, "rb") as f:
        return f.read()


def multidata(path: str) -> dict:
    # Context.decompress is MultiServer's own reader, so the format check stays theirs.
    from MultiServer import Context

    data = Context.decompress(read_archive(path))
    return {
        "seed_name": data["seed_name"],
        "version": list(data["version"]),
        "slots": [
            {
                "slot": slot,
                "name": info.name,
                "game": info.game,
                "type": info.type.name,
                "group_members": list(info.group_members),
            }
            for slot, info in sorted(data["slot_info"].items())
        ],
        "locations": {
            str(slot): {
                str(location): {"item": entry[0], "receiver": entry[1], "flags": entry[2]}
                for location, entry in locations.items()
            }
            for slot, locations in data["locations"].items()
        },
        "games": {
            game: {"items": package["item_name_to_id"], "locations": package["location_name_to_id"]}
            for game, package in data["datapackage"].items()
        },
    }


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--archipelago", required=True, help="path to the Archipelago checkout")
    sub = parser.add_subparsers(dest="kind", required=True)
    sub.add_parser("multidata", help="a generated .zip or .archipelago").add_argument("file")
    args = parser.parse_args()

    file = os.path.abspath(args.file)
    sys.path.insert(0, os.path.abspath(args.archipelago))
    os.chdir(args.archipelago)

    # Archipelago prints while importing; stdout must carry the JSON alone.
    with contextlib.redirect_stdout(sys.stderr):
        result = multidata(file)
    json.dump(result, sys.stdout)


if __name__ == "__main__":
    main()
