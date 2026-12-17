#!/usr/bin/env python3
import json
import os
import shlex
import socket
import subprocess
import sys
import tempfile
from pathlib import Path

from harness import artifact, fixture_path, run_mouse_tui, sgr_mouse, wait_for_server


def main():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    server_env = os.environ.copy()
    server_env["G5A_MOUSE_PORT"] = str(port)
    server_env["G5A_MOUSE_CAPTURE"] = "mouse-queries.json"
    server = subprocess.Popen(
        [sys.executable, str(fixture_path("mouse_server.py"))], env=server_env
    )
    base_url = f"http://127.0.0.1:{port}"
    browser_capture = artifact("browser-url.txt")
    query_capture = artifact("mouse-queries.json")
    for path in (browser_capture, query_capture):
        if path.exists():
            path.unlink()
    try:
        wait_for_server(base_url + "/api/dashboards/uid/overview")
        with tempfile.TemporaryDirectory(prefix="g5a-browser-") as directory:
            launcher = Path(directory) / "xdg-open"
            launcher.write_text(
                f'#!/bin/sh\nprintf "%s\\n" "$1" > {shlex.quote(str(browser_capture))}\n'
            )
            launcher.chmod(0o755)
            env = os.environ.copy()
            env["PATH"] = str(directory) + os.pathsep + env["PATH"]
            env["G5A_BROWSER_CAPTURE"] = str(browser_capture)
            actions = [
                ("Regional request rate", b"\x1b"),
                ("1 item", sgr_mouse(5, 6)),
                ("Dashboards > Service Overview", sgr_mouse(5, 10)),
                (None, sgr_mouse(5, 10)),
                ("Links: [Region: alpha]", sgr_mouse(5, 3)),
                (None, sgr_mouse(8, 4)),
                ("Region detail: alpha", b"\x1b"),
                ("Regional request rate", b"\x1b"),
                (None, sgr_mouse(5, 10, button=65)),
                ("Bottom panel", sgr_mouse(5, 10, button=64)),
                ("Summary", None),
            ]
            text, raw = run_mouse_tui(
                base_url + "/d/overview?from=1700000000000&to=1700003600000&var-region=alpha",
                actions, env=env,
            )

        assert b"\x1b[?1002h" in raw and b"\x1b[?1006h" in raw
        assert browser_capture.read_text().strip() == (
            base_url + "/d/overview?viewPanel=102"
            "&from=1700000000000&to=1700003600000&var-datasource=prom1&var-region=alpha"
        )
        queries = [json.loads(line) for line in query_capture.read_text().splitlines()]
        target = next(
            (item for item in queries if item["expr"].startswith("region_detail")), None
        )
        assert target is not None, [item["expr"] for item in queries]
        assert target == {
            "from": "1700001000000", "to": "1700004600000",
            "expr": 'region_detail{region="alpha"}', "datasource": "prom1",
        }, target
        assert "Dashboards > Service Overview" in text
        assert "Links: [Region: alpha]" in text
        assert "Bottom panel" in text
        print("dashboard-list click: OK")
        print("SGR click-select and click-zoom: OK")
        print("source-panel browser opener: OK")
        print("variable, datasource, and absolute-time drill-down: OK")
        print("Esc navigation and mouse wheel: OK")
    finally:
        server.terminate()
        server.wait(timeout=5)


if __name__ == "__main__":
    main()
