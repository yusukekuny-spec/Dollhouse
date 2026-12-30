import os
from pathlib import Path
import tempfile
import unittest
from saya_worker import command, endpoint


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
