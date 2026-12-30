"""Run a real loopback-only project and worker round trip in a disposable home."""
import http.client
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
from urllib.parse import urlsplit
from saya_worker import Worker


def exercise(binary, folder, prior=None):
    home = Path(folder)
    env = {**os.environ, "SAYA_HOME": folder, "SAYA_STAY": "1"}
    proc = subprocess.Popen([binary, "serve", "--port", "18141"], env=env)
    try:
        for _ in range(200):
            if proc.poll() is not None:
                raise RuntimeError("server stopped early")
            if (home/"saya.control").is_file():
                break
            time.sleep(0.05)
        control = json.loads((home/"saya.control").read_text())
        url = urlsplit(control["address"])
        assert url.hostname == "127.0.0.1"

        def request(method, path, headers, value=None, expected=200):
            conn = http.client.HTTPConnection(url.hostname, url.port, timeout=15)
            try:
                conn.request(method, path, None if value is None else json.dumps(value), headers)
                res = conn.getresponse()
                data = res.read()
                if res.status != expected:
                    raise RuntimeError(f"{path.split('?')[0]} returned {res.status}")
                return res, data
            finally:
                conn.close()

        _, data = request("POST", "/control/window", {"X-Saya-Control":control["secret"]})
        link = urlsplit(json.loads(data)["address"])
        response, _ = request("GET", link.path+"?"+link.query, {}, expected=303)
        auth = {"X-Saya": response.getheader("Location").split("#t=")[1],
                "Cookie": response.getheader("Set-Cookie").split(";")[0],
                "Content-Type":"application/json"}

        def api(path, body=None):
            return json.loads(request("GET" if body is None else "POST", "/api/"+path, auth, body)[1])

        if prior:
            assert api("projects/"+prior)["title"] == "Playtest"
            assert api("tasks", dict(action="list", project=prior))["items"][0]["state"] == "accepted"
            print("PASS persisted brief and accepted work after restart")
            return
        api("workshop/register", dict(schema=1, id="demo", name="Demo", offers=["sample.check"]))
        key = api("modules/demo/key", {})["key"]
        worker = Worker(control["address"], key)
        p = api("projects", dict(title="Playtest",brief={"scope":"one room"}))
        project = p["id"]

        def tasks(action, **kw):
            return api("tasks",dict(action=action,project=project,revision=1,**kw))["items"]

        tasks("plan", items=[dict(module="demo",capability="sample.check",task="Count doors",criteria="Two exits")])
        task = tasks("list")[0]["id"]
        assert not worker.call()
        tasks("dispatch", id=task)
        assert worker.call()[0]["id"] == task
        worker.call("claim",task)
        worker.call("submit",task,"Two doors")
        tasks("accept", id=task, note="Checked both doors")
        assert not worker.call()
        print("PASS local worker registration, owner dispatch, claim, evidence and acceptance")
        return project
    finally:
        proc.terminate()
        proc.wait(timeout=20)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as d:
        saved = exercise(sys.argv[1],d)
        exercise(sys.argv[1],d,saved)
