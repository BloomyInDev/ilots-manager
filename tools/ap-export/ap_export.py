"""Print an Archipelago file as JSON on stdout.

Run it with Archipelago's own interpreter, so its classes can be unpickled:
    third_party/.venv/bin/python tools/ap-export/ap_export.py --archipelago third_party/archipelago multidata seed.zip
    third_party/.venv/bin/python tools/ap-export/ap_export.py --archipelago third_party/archipelago save seed.apsave
    third_party/.venv/bin/python tools/ap-export/ap_export.py --archipelago third_party/archipelago version
    third_party/.venv/bin/python tools/ap-export/ap_export.py --archipelago third_party/archipelago commands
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
        "minimum_server_version": list(data["minimum_versions"]["server"]),
        "server_version": version()["version"],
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
        "precollected": {str(slot): list(items) for slot, items in data["precollected_items"].items()},
    }


def version() -> dict:
    """The Archipelago version this checkout runs, the one MultiServer compares seeds against."""
    from Utils import version_tuple

    return {"version": list(version_tuple)}


def commands() -> dict:
    """The ! commands MultiServer answers in chat, arguments read as its own !help reads them."""
    import inspect
    from MultiServer import ClientMessageProcessor

    out = []
    for name, method in ClientMessageProcessor.commands.items():
        args = []
        for arg, param in inspect.signature(method).parameters.items():
            if arg == "self":
                continue
            if param.kind is param.VAR_POSITIONAL:
                args.append(f"[{arg}...]")
            elif param.default is param.empty:
                args.append(f"<{arg}>")
            else:
                args.append(f"[{arg}]")
        out.append({"name": name, "args": " ".join(args), "doc": inspect.getdoc(method) or ""})
    return {"commands": out}


def save(path: str) -> dict:
    """Team 0 only, as WebHost's tracker. game_options is left out: it holds both passwords."""
    import zlib
    from Utils import restricted_loads

    with open(path, "rb") as f:
        data = restricted_loads(zlib.decompress(f.read()))

    def team0(mapping):
        return {str(slot): value for (team, slot), value in mapping.items() if team == 0}

    received = {
        str(slot): [[i.item, i.location, i.player, i.flags] for i in items]
        for (team, slot, remote), items in data.get("received_items", {}).items()
        if team == 0 and remote
    }
    hints = {
        slot: [
            {"receiving_player": h.receiving_player, "finding_player": h.finding_player, "location": h.location,
             "item": h.item, "found": h.found, "entrance": h.entrance, "item_flags": h.item_flags}
            for h in sorted(found_hints, key=lambda h: (h.finding_player, h.location))
        ]
        for slot, found_hints in team0(data.get("hints", {})).items()
    }
    return {
        "location_checks": {slot: sorted(checks) for slot, checks in team0(data.get("location_checks", {})).items()},
        "received_items": received,
        "hints": hints,
        "client_status": {slot: int(status) for slot, status in team0(data.get("client_game_state", {})).items()},
        "last_activity": {str(slot): ts for (team, slot), ts in data.get("client_activity_timers", ()) if team == 0},
        "aliases": team0(data.get("name_aliases", {})),
    }


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--archipelago", required=True, help="path to the Archipelago checkout")
    sub = parser.add_subparsers(dest="kind", required=True)
    sub.add_parser("multidata", help="a generated .zip or .archipelago").add_argument("file")
    sub.add_parser("save", help="a MultiServer .apsave").add_argument("file")
    sub.add_parser("version", help="the Archipelago version of the checkout")
    sub.add_parser("commands", help="the ! commands MultiServer answers in chat")
    args = parser.parse_args()

    file = os.path.abspath(args.file) if hasattr(args, "file") else None
    sys.path.insert(0, os.path.abspath(args.archipelago))
    os.chdir(args.archipelago)

    # Archipelago prints while importing; stdout must carry the JSON alone.
    with contextlib.redirect_stdout(sys.stderr):
        if args.kind == "multidata":
            result = multidata(file)
        elif args.kind == "save":
            result = save(file)
        elif args.kind == "commands":
            result = commands()
        else:
            result = version()
    json.dump(result, sys.stdout)


if __name__ == "__main__":
    main()
