"""Generate the embedded Windows, Linux and Steam index before compiling PresenceLink."""

import json
import sys
import time
import urllib.request
from pathlib import Path
from tempfile import NamedTemporaryFile

URL = "https://discord.com/api/v9/applications/detectable"
OUTPUT = Path(__file__).with_name("games.tsv")
LIMIT = 64 << 20


def download():
    for attempt in range(3):
        try:
            request = urllib.request.Request(URL, headers={"User-Agent": "PresenceLink-Build/1.0"})
            with urllib.request.urlopen(request, timeout=45) as response:
                raw = response.read(LIMIT + 1)
            if len(raw) > LIMIT:
                raise ValueError("Discord catalog exceeds 64 MiB")
            return json.loads(raw)
        except (OSError, json.JSONDecodeError) as exc:
            if attempt == 2:
                raise
            print(f"Catalog fetch failed ({exc}), retrying...", file=sys.stderr)
            time.sleep(2 ** (attempt + 1))


def compile_index(apps):
    rows = {}
    for app in apps:
        app_id = app["id"]
        name = " ".join(app["name"].split())
        if not app_id.isascii() or not app_id.isdecimal() or not 0 < int(app_id) < 2**64:
            continue
        if not name or "\0" in name:
            continue
        for sku in app.get("third_party_skus") or []:
            key = sku.get("id") or ""
            if sku.get("distributor") != "steam" or not key.isascii() or not key.isdecimal():
                continue
            if 0 < int(key) < 2**32:
                rows.setdefault(f"steam:{int(key)}", set()).add((app_id, name))
        for exe in app.get("executables") or []:
            if exe.get("os") not in ("win32", "linux") or exe.get("is_launcher") or exe.get("arguments"):
                continue
            path = exe["name"].lower().replace("\\", "/")
            if not path or path.startswith(">") or any(c in path for c in "\t\r\n\0"):
                continue
            if exe["os"] == "linux":
                path = "linux:" + path
            elif not path.endswith(".exe"):
                continue
            rows.setdefault(path, set()).add((app_id, name))

    # Ambiguous identifiers could display the wrong game.
    rules = [(key, *next(iter(values))) for key, values in sorted(rows.items()) if len(values) == 1]
    steam = sum(key.startswith("steam:") for key, _, _ in rules)
    if steam < 10000 or sum(key.endswith(".exe") for key, _, _ in rules) < 5000:
        raise ValueError("Incomplete Discord catalog, refusing to replace the local index")
    return rules


def main():
    apps = json.loads(Path(sys.argv[1]).read_bytes()) if len(sys.argv) > 1 else download()
    rules = compile_index(apps)
    with NamedTemporaryFile(dir=OUTPUT.parent, prefix="catalog-", suffix=".tmp", delete=False) as f:
        temp = Path(f.name)
    try:
        temp.write_text("".join("\t".join(row) + "\n" for row in rules), encoding="utf-8", newline="\n")
        temp.replace(OUTPUT)
    finally:
        temp.unlink(missing_ok=True)
    print(f"Generated {len(rules)} rules for {len({row[1] for row in rules})} games")


if __name__ == "__main__":
    main()
