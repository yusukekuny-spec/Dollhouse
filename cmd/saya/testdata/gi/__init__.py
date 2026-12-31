"""A stand-in for PyGObject, so that tests can run window.py without a desktop.

It does what window.py asks of GTK and WebKit in memory, writes what happened
to the file named by FAKE_GI_LOG, and runs the application's activations and
timers a fixed number of times instead of a main loop. With FAKE_GI_STAY it
then stays, as a window does, and writes its process id to FAKE_GI_LOG.pid. FAKE_GI_MISSING makes
the import fail, as on a computer without WebKitGTK 6.
"""
import os


def require_version(name, version):
    if os.environ.get("FAKE_GI_MISSING"):
        raise ValueError("Namespace %s not available" % name)
