#!/usr/bin/env python3
"""Build a pinned local-install entry for already-built ARM binaries."""
import argparse, hashlib, json, pathlib, shutil
p = argparse.ArgumentParser()
p.add_argument("--base-url",required=True,help="HTTP(S) URL serving the completed package directory")
p.add_argument("--dist",type=pathlib.Path,default=pathlib.Path("dist"))
args=p.parse_args()
from urllib.parse import urlparse
u=urlparse(args.base_url)
if u.scheme not in ("http","https") or not u.hostname or u.username or u.password or u.query or u.fragment:
    p.error("base URL must be a plain HTTP(S) directory URL without credentials")
dist=args.dist
dist.mkdir(parents=True,exist_ok=True)
manifest=json.loads(pathlib.Path(__file__).with_name("addon.json").read_text())
shutil.copyfile(pathlib.Path(__file__).with_name("addon.json"),dist/"addon.json")
def pin(name):
    data=(dist/name).read_bytes()
    if not data:raise ValueError(f"{name} empty")
    return {"url":args.base_url.rstrip("/")+"/"+name,"sha256":hashlib.sha256(data).hexdigest(),"size":len(data)}
version={"version":manifest["version"],"min_techo5":{"show":"v1.6.87"},
 "requires":["api1","assistant1","camera1","listen1","device1","voice1"],
 "api":manifest["api"],"capabilities":manifest["capabilities"],"commands":[c["name"] for c in manifest["commands"]],
 "assistant":manifest["assistant"],"binaries":{"arm":pin("camera-vision-arm"),"arm64":pin("camera-vision-arm64")},
 "manifest":pin("addon.json"),"ports":[],"root":False,"memory_mb":manifest["memory_mb"],"disk_mb":15}
entry={"id":manifest["id"],"name":"Camera Vision","author":"Micha7719","summary":"Native live camera viewer and voice follow-ups; sends stills only on explicit visual requests to the configured vision AI.","repo":"https://github.com/Micha7719/techo5/tree/camera-vision-addon/camera-vision-addon","versions":[version]}
(dist/"entry.json").write_text(json.dumps(entry,indent=2,ensure_ascii=False)+"\n")
