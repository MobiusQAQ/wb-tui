#!/usr/bin/env python3
"""Minimal PTY driver: run a TUI binary, feed keystroke script, capture raw output."""
import os, pty, sys, time, select, struct, fcntl, termios, signal

BIN = os.path.expanduser("~/wbtui-run/workbuddy-tui")

def run(keys, cols=120, rows=35, settle=0.6, total=12.0, cwd=None, env=None):
    pid, fd = pty.fork()
    if pid == 0:
        if cwd:
            os.chdir(cwd)
        e = dict(os.environ)
        e.pop("TERM", None)
        e["TERM"] = "xterm-256color"
        if env:
            e.update(env)
        os.execvpe(BIN, [BIN], e)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    out = bytearray()
    deadline = time.time() + total
    def drain(t=0.2):
        end = time.time() + t
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.05)
            if r:
                try:
                    chunk = os.read(fd, 65536)
                except OSError:
                    return False
                if not chunk:
                    return False
                out.extend(chunk)
        return True
    drain(settle)
    for k in keys:
        if isinstance(k, tuple) and k[0] == "resize":
            fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", k[2], k[1], 0, 0))
            os.kill(pid, signal.SIGWINCH)
        elif isinstance(k, str) and k.startswith("\x00sleep:"):
            drain(float(k.split(":")[1]))
        else:
            os.write(fd, k.encode() if isinstance(k, str) else k)
        if not drain(0.25):
            break
        if time.time() > deadline:
            break
    drain(0.8)
    try:
        os.kill(pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    _, status = os.waitpid(pid, 0)
    try:
        os.close(fd)
    except OSError:
        pass
    return bytes(out), status

if __name__ == "__main__":
    keys = []
    for a in sys.argv[1:]:
        if a == "--quit":
            keys.append("\x03")
        elif a.startswith("--send:"):
            keys.append(a.split(":", 1)[1].replace("\\r", "\r").replace("\\n", "\n").replace("\\x1b", "\x1b").replace("\\t", "\t"))
        elif a.startswith("--sleep:"):
            keys.append("\x00sleep:" + a.split(":", 1)[1])
    data, status = run(keys)
    sys.stdout.buffer.write(data)
    sys.stderr.write("\n[status %s] [bytes %d]\n" % (status, len(data)))
