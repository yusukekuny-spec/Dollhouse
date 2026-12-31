import http.server
import json
import os
from pathlib import Path
import tempfile
import threading
import unittest
from saya_worker import Refused, Worker, command, endpoint


class FakeSaya(http.server.BaseHTTPRequestHandler):
    """A stand-in for Saya's task API: it records each body and sends the next answer."""
    answers = []
    seen = []

    def do_POST(self):
        FakeSaya.seen.append(json.loads(self.rfile.read(int(self.headers["Content-Length"]))))
        status, kind, body = FakeSaya.answers.pop(0) if FakeSaya.answers else (200, "application/json", '{"items": []}')
        data = body.encode()
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


class Served(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), FakeSaya)
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()
        cls.url = "http://127.0.0.1:%d" % cls.server.server_address[1]

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def setUp(self):
        FakeSaya.answers, FakeSaya.seen = [], []


class AnswerTests(Served):
    def test_refusal_names_the_status_and_reason(self):
        FakeSaya.answers = [(409, "application/json", json.dumps(
            {"error": {"message": "The owner cancelled this task. Stop work on it.", "code": 409}, "reason": "cancelled"}))]
        with self.assertRaises(Refused) as caught:
            Worker(self.url, "saya-test").call("submit", "abc", "done")
        self.assertEqual((caught.exception.status, caught.exception.reason), (409, "cancelled"))
        self.assertIn("HTTP 409, cancelled", str(caught.exception))
        self.assertIn("The owner cancelled this task", str(caught.exception))

    def test_answer_that_is_not_json_names_the_status(self):
        FakeSaya.answers = [(502, "text/html", "<html><body>502 Bad Gateway</body></html>")]
        with self.assertRaises(Refused) as caught:
            Worker(self.url, "saya-test").call()
        self.assertIn("HTTP 502", str(caught.exception))


class WorkerTests(unittest.TestCase):
    def test_local(self):
        self.assertEqual(endpoint("http://127.0.0.1:8421/v1"), ("127.0.0.1", 8421))
        for u in ("http://example.org:8411", "http://127.0.0.1:1/other", "http://u@127.0.0.1:1"):
            with self.assertRaises(ValueError):
                endpoint(u)

    def test_fixed_argv(self):
        with tempfile.TemporaryDirectory() as d:
            repo = Path(d)
            for filename in ["misa.sh", "sadi.py", "input --test.png"]:
                (repo/filename).touch()
            path = repo/"input --test.png"
            self.assertEqual(command("misa", repo, path)[1:], ["--make3d", str(path.resolve())])
            self.assertEqual(command("sadi", repo, path)[-1], str(path.resolve()))
            with self.assertRaises(ValueError):
                command("caro", repo, path)
