"""Smoke-test a packaged adapter with Wine in a disposable prefix."""
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile

with tempfile.TemporaryDirectory() as tmp, socket.socket(socket.AF_UNIX) as ipc:
    env = dict(os.environ, WINEPREFIX=tmp + "/prefix", WINEDEBUG="-all", XDG_RUNTIME_DIR=tmp)
    # Debian and Ubuntu move these between lib/wine and multiarch directories.
    paths = subprocess.check_output(["dpkg-query", "-L", "wine64"], text=True).splitlines()
    binaries = {Path(p).name: p for p in paths if p.startswith("/usr/lib/") and os.access(p, os.X_OK) and Path(p).is_file()}
    wine = binaries.get("wine64") or binaries.get("wine") or shutil.which("wine64-stable")
    server = binaries.get("wineserver64") or binaries.get("wineserver") or shutil.which("wineserver")
    if not wine or not server:
        raise RuntimeError("Install the Wine command wrappers and the x64 runtime")
    subprocess.run([wine, "wineboot", "-i"], env=env, check=True, timeout=90)
    game = tmp + "/game.exe"
    subprocess.run(["x86_64-w64-mingw32-gcc", "wine/test_client.c", "-o", game], check=True)
    ipc.bind(tmp + "/discord-ipc-0")
    ipc.listen()
    ipc.settimeout(60)
    adapter = subprocess.Popen([sys.argv[1], "--wine", wine], env=env)
    try:
        client = subprocess.Popen([wine, game], env=env)
        with ipc.accept()[0] as conn:
            conn.settimeout(10)
            hello = b'{"v":1,"client_id":"123"}'
            expected = bytes(4) + len(hello).to_bytes(4, "little") + hello
            with conn.makefile("rb") as stream:
                assert stream.read(len(expected)) == expected
            conn.sendall(b"READY")
        assert client.wait(timeout=10) == 0
    finally:
        adapter.terminate()
        adapter.wait(timeout=10)
        subprocess.run([server, "-k"], env=env, check=False)
