"""Build the offline Windows game index using Discord's public catalog."""
import json, sys, urllib.request
from pathlib import Path
if len(sys.argv)>1:
    data=json.loads(Path(sys.argv[1]).read_bytes())
else:
    with urllib.request.urlopen("https://discord.com/api/v9/applications/detectable",timeout=45) as response:
        data=json.load(response)
rows={}
for app in data:
    for sku in app.get("third_party_skus") or []:
        key=sku.get("id","")
        if sku.get("distributor")=="steam" and key.isascii() and key.isdecimal() and 0<int(key)<2**32:
            rows.setdefault(f"steam:{int(key)}",set()).add((app["id"]," ".join(app["name"].split())))
    for exe in app.get("executables") or []:
        if exe.get("os")!="win32" or exe.get("is_launcher") or exe.get("arguments"): continue
        path=exe["name"].lower().replace(chr(92),"/")
        if not path.endswith(".exe") or path.startswith(">"): continue
        rows.setdefault(path,set()).add((app["id"]," ".join(app["name"].split())))
lines=[f"{path}\t{id}\t{name}\n" for path,entries in sorted(rows.items()) if len(entries)==1 for id,name in entries]
if sum(row.startswith("steam:") for row in lines)<10000 or sum(".exe\t" in row for row in lines)<5000: raise ValueError("incomplete game catalog")
Path(__file__).with_name("games.tsv").write_text("".join(lines),encoding="utf-8",newline="\n")
print(len(lines),"rules for",len({line.split("\t")[1] for line in lines}),"games")
