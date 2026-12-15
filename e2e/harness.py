"""Linux PTY harness for synthetic, read-only terminal integration tests."""

import fcntl
import os
import pty
import re
import select
import shlex
import signal
import struct
import subprocess
import tempfile
import termios
import time
import urllib.request
from pathlib import Path

E2E_DIR = Path(__file__).resolve().parent
_work_dir = os.environ.get("G5A_E2E_WORK_DIR")
if not _work_dir:
    _work_dir = tempfile.mkdtemp(prefix="g5a-e2e-")
WORK_DIR = Path(_work_dir)
os.environ["G5A_E2E_WORK_DIR"] = str(WORK_DIR)
WORK_DIR.mkdir(parents=True, exist_ok=True)
BINARY = Path(os.environ.get("G5A_BINARY", WORK_DIR / "g5a")).resolve()
ANSI = re.compile(r"\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\))")


def fixture_path(name):
    return E2E_DIR / name


def artifact(name):
    return WORK_DIR / name


def wait_for_server(url):
    for attempt in range(50):
        try:
            with urllib.request.urlopen(url, timeout=1):
                return
        except OSError:
            if attempt == 49:
                raise
            time.sleep(0.1)


def run_tui(url, output_path, wait_seconds=6, keys="", key_delay_seconds=0):
    if not BINARY.is_file():
        raise RuntimeError(f"terminal test binary not found: {BINARY}; set G5A_BINARY")
    output_path = Path(output_path)
    if not output_path.is_absolute():
        output_path = artifact(output_path)
    key_input = f"printf '%s' {shlex.quote(keys)}"
    if keys and key_delay_seconds:
        key_input = "; ".join(
            f"printf '%s' {shlex.quote(char)}; sleep {key_delay_seconds}"
            for char in keys
        )
    terminal_command = (
        f"stty cols 140 rows 35; {shlex.quote(str(BINARY))} --url {shlex.quote(url)}"
    )
    command = (
        f"(sleep {wait_seconds}; {key_input}; sleep 1; printf q) | "
        f"timeout -k 2 {wait_seconds + 6} "
        f"script -qec {shlex.quote(terminal_command)} {shlex.quote(str(output_path))} "
        ">/dev/null 2>&1"
    )
    result = subprocess.run(
        ["bash", "-c", command],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=wait_seconds + 14,
        check=False,
    )
    if result.returncode not in (0, 124):
        raise RuntimeError(
            f"terminal exited with status {result.returncode}: {result.stderr[-300:]!r}"
        )
    output = output_path.read_bytes()
    text = ANSI.sub("", output.decode("utf-8", errors="replace"))
    text = "\n".join(
        line
        for line in text.splitlines()
        if not line.startswith(("Script started on ", "Script done on "))
    )
    if not text.strip():
        raise RuntimeError(
            f"no terminal output; stdout={result.stdout[-300:]!r}; stderr={result.stderr[-300:]!r}"
        )
    output_path.write_text(text)
    return text


def sgr_mouse(x, y, button=0):
    """Return an SGR mouse press event for zero-based terminal coordinates."""
    return f"\x1b[<{button};{x + 1};{y + 1}M".encode()


def run_mouse_tui(url, actions, output_path="mouse-terminal.txt", env=None):
    """Drive the real binary through a PTY with (expected text, bytes) steps."""
    output_path = Path(output_path)
    if not output_path.is_absolute():
        output_path = artifact(output_path)
    if not BINARY.is_file():
        raise RuntimeError(f"terminal test binary not found: {BINARY}")

    pid, terminal = pty.fork()
    if pid == 0:
        try:
            os.execve(BINARY, [str(BINARY), "--url", url], env or os.environ.copy())
        finally:
            os._exit(127)
    raw = bytearray()
    try:
        fcntl.ioctl(terminal, termios.TIOCSWINSZ, struct.pack("HHHH", 35, 100, 0, 0))
        cursor = 0
        for expected, event in actions:
            if expected:
                encoded = expected.encode()
                deadline = time.monotonic() + 12
                while True:
                    index = raw.find(encoded, cursor)
                    if index >= 0:
                        cursor = index + len(encoded)
                        break
                    remaining = deadline - time.monotonic()
                    if remaining <= 0:
                        raise AssertionError(f"terminal did not display {expected!r}")
                    readable, _, _ = select.select([terminal], [], [], min(remaining, 0.2))
                    if readable:
                        try:
                            raw.extend(os.read(terminal, 65536))
                        except OSError as error:
                            status = reap_with_deadline(pid)
                            raise RuntimeError(
                                f"terminal closed before displaying {expected!r}; status={status}"
                            ) from error
                    finished, status = os.waitpid(pid, os.WNOHANG)
                    if finished == pid:
                        while select.select([terminal], [], [], 0)[0]:
                            try:
                                raw.extend(os.read(terminal, 65536))
                            except OSError:
                                break
                        raise RuntimeError(
                            f"terminal exited early: status={status}, output tail={bytes(raw[-500:])!r}"
                        )
            if event is not None:
                os.write(terminal, event)
                time.sleep(0.25)
        if env and env.get("G5A_BROWSER_CAPTURE"):
            wait_for_file(Path(env["G5A_BROWSER_CAPTURE"]))
        os.write(terminal, b"q")
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            readable, _, _ = select.select([terminal], [], [], 0.1)
            if readable:
                try:
                    raw.extend(os.read(terminal, 65536))
                except OSError:
                    status = reap_with_deadline(pid)
                    if not os.WIFEXITED(status) or os.WEXITSTATUS(status) != 0:
                        raise RuntimeError(f"terminal exited abnormally: {status}")
                    break
            finished, status = os.waitpid(pid, os.WNOHANG)
            if finished == pid:
                if not os.WIFEXITED(status) or os.WEXITSTATUS(status) != 0:
                    raise RuntimeError(f"terminal exited abnormally: {status}")
                break
        else:
            raise RuntimeError("terminal did not exit after q")
    except Exception:
        output_path.write_bytes(raw)
        raise
    finally:
        try:
            os.kill(pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            reap_with_deadline(pid)
        except ChildProcessError:
            pass
        os.close(terminal)
    output_path.write_bytes(raw)
    text = ANSI.sub("", raw.decode("utf-8", errors="replace"))
    output_path.with_suffix(".stripped.txt").write_text(text)
    return text, bytes(raw)


def reap_with_deadline(pid, timeout_seconds=2):
    """Reap a child without allowing a broken PTY to hang the test."""
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        finished, status = os.waitpid(pid, os.WNOHANG)
        if finished == pid:
            return status
        time.sleep(0.05)
    try:
        os.kill(pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    return os.waitpid(pid, 0)[1]


def wait_for_file(path, timeout_seconds=5):
    """Wait for an asynchronous side effect before quitting the TUI."""
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        if path.exists() and path.read_text().endswith("\n"):
            return
        time.sleep(0.05)
    raise AssertionError(f"timed out waiting for {path}")
