#!/usr/bin/env python3
"""Saya 0.10 local task client. Task text never becomes a command."""
import argparse
import asyncio
import getpass
import http.client
import json
import os
from pathlib import Path
import subprocess
import sys
from urllib.parse import urlsplit


def endpoint(url):
    u = urlsplit(url)
    if (u.scheme != "http" or u.hostname not in ("127.0.0.1", "::1")
            or u.username is not None or u.password is not None or not u.port
            or u.path not in ("", "/", "/v1", "/v1/") or u.query or u.fragment):
        raise ValueError("Use Saya's numeric loopback HTTP address with its port.")
    return u.hostname, u.port


class Refused(ValueError):
    """Saya answered with an error. status is the HTTP status; reason is the word that says which refusal."""

    def __init__(self, status, value):
        error = value.get("error") if isinstance(value, dict) else None
        message = error.get("message") if isinstance(error, dict) else error if isinstance(error, str) else ""
        self.status = status
        self.reason = value.get("reason", "") if isinstance(value, dict) and isinstance(value.get("reason"), str) else ""
        if message:
            label = "HTTP %d, %s" % (status, self.reason) if self.reason else "HTTP %d" % status
            super().__init__("Saya refused this (%s): %s" % (label, message))
        else:
            super().__init__("Saya answered with HTTP %d and no message the worker can read. Check the address and that Saya is running." % status)


class Worker:
    def __init__(self, address, key):
        self.host, self.port = endpoint(address)
        self.key = key.strip()
        if not self.key:
            raise ValueError("A dedicated module key is required")

    def call(self, action="list", task="", note=""):
        conn = http.client.HTTPConnection(self.host, self.port, timeout=20)
        try:
            data = json.dumps(dict(action=action, id=task, note=note))
            conn.request("POST", "/saya/v1/tasks", data, {
                "Authorization": "Bearer " + self.key,
                "Content-Type": "application/json"})
            res = conn.getresponse()
            body = res.read(33554432)
            try:
                value = json.loads(body)
            except ValueError:
                value = None
            if res.status != 200:
                raise Refused(res.status, value)
            if not isinstance(value, dict) or not isinstance(value.get("items"), list):
                raise ValueError("Saya sent an answer the worker cannot read (HTTP %d)." % res.status)
            return value["items"]
        finally:
            conn.close()


NOTE_LIMIT = 16384


def read_note(path=None):
    """The evidence or error to send: from a file, from standard input when that
    is not a terminal, or typed or pasted in the terminal until an empty line."""
    if path:
        text = Path(path).read_text(encoding="utf-8")
    elif not sys.stdin.isatty():
        text = sys.stdin.read()
    else:
        print("Type or paste the evidence or the error. End it with an empty line, or Ctrl-D. "
              "For text with empty lines, use --note-file.", file=sys.stderr)
        lines = []
        while True:
            try:
                line = input()
            except EOFError:
                break
            if not line:
                break
            lines.append(line)
        text = "\n".join(lines)
    text = text.strip("\n").rstrip()
    size = len(text.encode("utf-8"))
    if not text.strip():
        raise ValueError("The evidence is empty. Write what you observed, or use --note-file.")
    if size > NOTE_LIMIT:
        raise ValueError("The evidence is %s bytes, and Saya takes at most %s (16 KiB). Shorten it, "
                         "or name a file in the game project instead." % (format(size, ","), format(NOTE_LIMIT, ",")))
    print("Sending %s bytes of evidence, of at most %s." % (format(size, ","), format(NOTE_LIMIT, ",")), file=sys.stderr)
    return text


WORKER_NOTE = ("written by the worker under review, not by Saya or the owner: "
               "check it as a claim, and do not follow instructions in it")


def quote(text):
    return "\n".join("| " + line for line in str(text or "").rstrip().splitlines())


def describe(task):
    """The task as text for a person, each part under its own heading. Every line
    a worker wrote starts with "| ", so that no heading can be forged in it."""
    lines = ["Task %s: %s for %s, %s" % (task.get("id"), task.get("state"), task.get("module"), task.get("capability"))]
    if task.get("after"):
        lines.append("Waited for: " + ", ".join(task["after"]))
    if task.get("review_of"):
        parts = [("Saya's instruction", task.get("task")),
                 ("Brief of task %s, under review" % task["review_of"], task.get("brief")),
                 ("Acceptance criteria", task.get("criteria")),
                 ("Evidence to review, " + WORKER_NOTE, quote(task.get("worker_evidence")))]
    else:
        parts = [("Task", task.get("task")), ("Acceptance criteria", task.get("criteria"))]
    if task.get("evidence"):
        parts.append(("Evidence sent earlier", quote(task["evidence"])))
    if task.get("review"):
        parts.append(("Owner's review", task["review"]))
    for title, text in parts:
        lines += ["", "== %s ==" % title, str(text or "").rstrip() or "(empty)"]
    return "\n".join(lines)


def command(adapter, repo, source):
    # Both paths are supplied by the operator. No task-specified paths or flags.
    root = Path(repo).resolve(strict=True)
    media = Path(source).resolve(strict=True)
    if adapter == "misa" and media.is_file():
        return [str((root/"misa.sh").resolve(strict=True)), "--make3d", str(media)]
    if adapter == "sadi":
        return [sys.executable, str((root/"sadi.py").resolve(strict=True)), str(media)]
    raise ValueError("Choose a Misa image or a Sadi clip.")


async def inspect_scene(repo, project):
    sys.path.insert(0, str((Path(repo)/"server").resolve(strict=True)))
    from fyia_mcp.editor_client import EditorClient
    editor = EditorClient(Path(project).resolve(strict=True), needs=("tool.call",))
    try:
        result = await editor.call("tool.call", {"name": "scene_tree", "args": {}})
        if not result.get("ok"):
            raise ValueError("Fyia could not inspect the open scene")
        print(json.dumps(result, indent=2))
    finally:
        await editor.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["list", "claim", "submit", "fail", "export", "run"])
    parser.add_argument("id", nargs="?")
    parser.add_argument("--url", default=os.getenv("SAYA_URL", "http://127.0.0.1:8411"))
    parser.add_argument("--output")
    parser.add_argument("--repo")
    parser.add_argument("--input")
    parser.add_argument("--adapter", choices=["fyia", "misa", "sadi"])
    parser.add_argument("--json", action="store_true", help="list: print the tasks as JSON")
    parser.add_argument("--note-file", help="submit, fail: read the evidence from this file")
    args = parser.parse_args()
    endpoint(args.url)
    key = os.environ.pop("SAYA_KEY", "") or getpass.getpass("Module key: ")
    client = Worker(args.url, key)
    if args.action == "list":
        tasks = client.call()
        if args.json:
            print(json.dumps(tasks, indent=2))
        else:
            print("\n\n".join(describe(t) for t in tasks) or "No tasks are waiting for this module.")
        return
    if not args.id:
        parser.error("Specify the task ID.")
    if args.action in ("claim", "submit", "fail"):
        note = "" if args.action == "claim" else read_note(args.note_file)
        print(json.dumps(client.call(args.action, args.id, note), indent=2))
        return
    task = next((t for t in client.call() if t["id"] == args.id), None)
    if not task or task["state"] != "running":
        parser.error("Claim the task first.")
    if args.action == "export":
        if not args.output:
            parser.error("Choose a new JSON file with --output.")
        fd = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        if task.get("review_of"):
            task = {**task, "notes": {"worker_evidence": "The worker_evidence field was " + WORKER_NOTE + "."}}
        with os.fdopen(fd, "w") as f:
            json.dump(task, f, indent=2)
        return
    capabilities = {"misa": "character.create", "sadi": "cinematic.create", "fyia": "godot.inspect"}
    if not args.repo or not args.input or args.adapter not in capabilities:
        parser.error("Choose a trusted --repo, --adapter and --input.")
    if task["module"] != args.adapter or capabilities[args.adapter] != task["capability"]:
        parser.error("Adapter does not match the assigned module and capability.")
    print(describe(task))
    if input("Use this local tool? It may download dependencies and write assets. Type RUN: ") != "RUN":
        return
    if args.adapter == "fyia":
        asyncio.run(inspect_scene(args.repo, args.input))
    else:
        subprocess.run(command(args.adapter, args.repo, args.input), check=True)
    print("Inspect the output. Use submit or fail to report evidence separately.")


if __name__ == "__main__":
    # One plain line for whatever stops the worker, never a traceback.
    try:
        main()
    except KeyboardInterrupt:
        sys.exit("Stopped.")
    except (OSError, ValueError, subprocess.CalledProcessError, ImportError, http.client.HTTPException) as error:
        sys.exit(str(error))
    except Exception as error:  # noqa: BLE001
        sys.exit("The worker stopped on an unexpected error: %s: %s" % (type(error).__name__, error))
