"""Private GTK window for the local Saya engine."""
import sys
import subprocess
from urllib.parse import urlsplit

try:
    import gi
    gi.require_version("Gtk", "4.0")
    gi.require_version("WebKit", "6.0")
    from gi.repository import GLib, Gtk, WebKit
except (ImportError, ValueError):
    message = "Install GTK 4, Python GObject and WebKitGTK 6.0 to open Saya."
    print(message, file=sys.stderr)
    try:
        subprocess.run(["notify-send", "Saya", message], timeout=3)
    except (OSError, subprocess.TimeoutExpired):
        pass
    sys.exit(1)

GLib.set_prgname("saya")
GLib.set_application_name("Saya")
address = sys.stdin.read()
origin = urlsplit(address)
if origin.scheme != "http" or origin.hostname != "127.0.0.1" or not origin.port:
    sys.exit("Invalid local Saya address")


def policy(view, decision, kind):
    if kind == WebKit.PolicyDecisionType.NEW_WINDOW_ACTION:
        decision.ignore()
        return True
    if kind == WebKit.PolicyDecisionType.NAVIGATION_ACTION:
        target = urlsplit(decision.get_navigation_action().get_request().get_uri())
        if (target.scheme, target.netloc) != (origin.scheme, origin.netloc):
            decision.ignore()
            return True
    return False


def activate(app):
    win = Gtk.ApplicationWindow(application=app, title="Saya")
    win.set_default_size(1160, 780)
    win.set_icon_name("saya")
    view = WebKit.WebView(network_session=WebKit.NetworkSession.new_ephemeral())
    view.connect("decide-policy", policy)
    view.connect("close", lambda *_: win.close())
    win.set_child(view)
    win.present()
    view.load_uri(address)


app = Gtk.Application()
app.connect("activate", activate)
sys.exit(app.run(["saya"]))
