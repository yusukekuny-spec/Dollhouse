"""Private GTK window for the local Saya engine."""
import json
import os
import sys
import subprocess
import time
import urllib.request
from urllib.parse import urlsplit

# Saya waits on this pipe until the window is on the screen, and opens a web
# browser instead when it does not come up.
ready = os.environ.pop("SAYA_READY_FD", None)
try:
    os.set_inheritable(int(ready), False)  # not for WebKit's own processes
except (TypeError, ValueError, OSError):
    ready = None

try:
    import gi
    gi.require_version("Gtk", "4.0")
    gi.require_version("WebKit", "6.0")
    from gi.repository import Gio, GLib, Gtk, WebKit
except (ImportError, ValueError):
    message = "Install GTK 4, Python GObject and WebKitGTK 6.0 to open Saya."
    print(message, file=sys.stderr)
    try:
        subprocess.run(["notify-send", "Saya", message], timeout=3)
    except (OSError, subprocess.TimeoutExpired):
        pass
    sys.exit(1)

APP_ID = "io.github.yusukekuny_spec.Saya"
GLib.set_prgname(APP_ID)
GLib.set_application_name("Saya")


def local(address):
    """Whether address is Saya's own, on this computer."""
    at = urlsplit(address or "")
    try:
        return at.scheme == "http" and at.hostname == "127.0.0.1" and bool(at.port)
    except ValueError:
        return False


address = sys.stdin.read()
if not local(address):
    sys.exit("Invalid local Saya address")
origin = urlsplit(address)


def control():
    """The address and the secret in the control file of the Saya that runs,
    which only the user can read. Saya takes the file away when it stops."""
    try:
        with open(sys.argv[2], encoding="utf-8") as f:
            c = json.load(f)
        return c.get("address"), c.get("secret")
    except (OSError, ValueError, AttributeError):
        return None, None


# The Saya that this window belongs to. A new secret is a new Saya.
secret = control()[1]
asked = 0.0  # when the window last asked Saya for a fresh code


def reconnect(view, now=False):
    """Opens the window again with a fresh one-time code from the Saya that
    runs now, when its page has lost Saya or another Saya started. The code is
    asked for with the control secret, so it never goes through argv."""
    global secret, origin, asked
    if not now and time.monotonic() - asked < 20:
        return False  # the page lost Saya again at once: leave it to say so
    asked = time.monotonic()
    at, key = control()
    if not key or not local(at):
        return False
    ask = urllib.request.Request(at + "/control/window", data=b"", method="POST",
                                 headers={"X-Saya-Control": key})
    try:
        with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(ask, timeout=3) as answer:
            fresh = json.load(answer).get("address", "")
    except (OSError, ValueError, AttributeError) as err:
        print("Saya gave no fresh address:", err, file=sys.stderr)
        return False
    if isinstance(fresh, str) and fresh.startswith(at + "/open?c=") and local(fresh):
        secret, origin = key, urlsplit(fresh)
        view.load_uri(fresh)
    return False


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


# Plasma StatusNotifierItem and its static D-Bus menu.
V = GLib.Variant
WATCH = "org.kde.StatusNotifierWatcher"
ITEM = "org.kde.StatusNotifierItem"
MENU = "com.canonical.dbusmenu"
labels = {1: "Show Saya", 2: "Hide to tray", 3: "Quit Saya"}
props = {
    ITEM: {"Category": V("s", "ApplicationStatus"), "Id": V("s", APP_ID),
           "Title": V("s", "Saya"), "Status": V("s", "Active"),
           "IconName": V("s", APP_ID), "WindowId": V("u", 0),
           "ItemIsMenu": V("b", False), "Menu": V("o", "/Menu")},
    MENU: {"Version": V("u", 4), "TextDirection": V("s", "ltr"),
           "Status": V("s", "normal"), "IconThemePath": V("as", [])},
}
if os.environ.get("APPDIR"):
    props[ITEM]["IconThemePath"] = V("s", os.environ["APPDIR"])
methods = {
    ITEM: {"Activate": ("ii", []), "SecondaryActivate": ("ii", []),
           "ContextMenu": ("ii", []), "Scroll": ("is", [])},
    MENU: {"GetLayout": (["i", "i", "as"], ["u", "(ia{sv}av)"]),
           "GetGroupProperties": (["ai", "as"], ["a(ia{sv})"]),
           "GetProperty": ("is", ["v"]), "Event": ("isvu", []),
           "EventGroup": (["a(isvu)"], ["ai"]), "AboutToShow": ("i", ["b"]),
           "AboutToShowGroup": (["ai"], ["ai", "ai"])},
}


def interface(name):
    xml = f'<node><interface name="{name}">'
    for key, val in props[name].items():
        xml += f'<property name="{key}" type="{val.get_type_string()}" access="read"/>'
    for method, (inputs, outputs) in methods[name].items():
        xml += f'<method name="{method}">'
        for direction, types in [("in", inputs), ("out", outputs)]:
            for t in types:
                xml += f'<arg type="{t}" direction="{direction}"/>'
        xml += '</method>'
    return Gio.DBusNodeInfo.new_for_xml(xml + '</interface></node>')


def attributes(i):
    if i == 0:
        return {"children-display": V("s", "submenu")}
    return {"label": V("s", labels.get(i, "")), "enabled": V("b", True),
            "visible": V("b", True)}


class Tray:
    ready = False
    generation = 0

    def __init__(self, win):
        self.win = win
        self.nodes = [interface(ITEM), interface(MENU)]
        self.bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
        for path, node in zip(("/StatusNotifierItem", "/Menu"), self.nodes):
            self.bus.register_object(path, node.interfaces[0], self.call,
                                     lambda b, s, p, iface, key: props[iface][key], None)
        Gio.bus_watch_name_on_connection(self.bus, WATCH, Gio.BusNameWatcherFlags.NONE,
                                         self.appeared, self.lost)

    def appeared(self, bus, name, owner):
        self.generation += 1
        generation = self.generation

        def registered(conn, result, *_):
            try:
                conn.call_finish(result)
                if self.generation == generation:
                    self.ready = True
            except GLib.Error as err:
                print(err, file=sys.stderr)

        bus.call(owner, "/StatusNotifierWatcher", WATCH, "RegisterStatusNotifierItem",
                 V("(s)", ("/StatusNotifierItem",)), None,
                 Gio.DBusCallFlags.NONE, 5000, None, registered)

    def lost(self, *_):
        self.generation += 1
        self.ready = False
        if not self.win.get_visible():
            self.win.present()

    def action(self, i):
        if i == 1:
            self.win.present()
        elif i == 2 and self.ready:
            self.win.hide()
        elif i == 3:
            quit_saya(self.win)
        return False

    def call(self, bus, sender, path, iface, method, params, invocation):
        args = params.unpack()
        result = V("()", ())
        if iface == ITEM:
            if method == "Activate":
                self.action(2 if self.win.get_visible() else 1)
            elif method in ("SecondaryActivate", "ContextMenu"):
                self.action(1)
        elif method == "GetLayout":
            root, depth, _ = args
            children = [V("(ia{sv}av)", (i, attributes(i), [])) for i in labels]
            result = V("(u(ia{sv}av))", (1, (root, attributes(root),
                                             children if root == 0 and depth else [])))
        elif method == "GetGroupProperties":
            result = V("(a(ia{sv}))", ([(i, attributes(i)) for i in args[0] or [0, *labels]],))
        elif method == "GetProperty":
            result = V("(v)", (attributes(args[0]).get(args[1], V("s", "")),))
        elif method.startswith("AboutToShow"):
            result = V("(b)", (False,)) if method == "AboutToShow" else V("(aiai)", ([], []))
        elif method in ("Event", "EventGroup"):
            for i, event, _, _ in ([args] if method == "Event" else args[0]):
                if event == "clicked":
                    GLib.idle_add(self.action, i)
            if method == "EventGroup":
                result = V("(ai)", ([],))
        invocation.return_value(result)


def quit_saya(win):
    try:
        subprocess.run([sys.argv[1], "quit"], check=True, timeout=7)
    except (OSError, subprocess.SubprocessError) as err:
        print(err, file=sys.stderr)
        win.present()
        return
    win.get_application().quit()


def close_window(win):
    if win.tray and win.tray.ready:
        win.hide()
    elif sys.argv[3] == "attached":
        win.get_application().quit()
    else:
        GLib.idle_add(quit_saya, win)
    return True


def shown(*_):
    """Tells Saya, once, that the window is on the screen."""
    global ready
    if ready is not None:
        try:
            os.write(int(ready), b"1")
            os.close(int(ready))
        except OSError:
            pass
        ready = None


def activate(app):
    if app.get_windows():
        win = app.get_windows()[0]
        if control()[1] not in (None, secret):
            # Saya was opened again after the one this window belonged to
            # ended without closing it: the window shows the new one.
            reconnect(win.view, now=True)
        win.present()
        return
    win = Gtk.ApplicationWindow(application=app, title="Saya")
    win.set_default_size(1160, 780)
    win.set_icon_name(APP_ID)
    view = WebKit.WebView(network_session=WebKit.NetworkSession.new_ephemeral())
    view.connect("decide-policy", policy)
    view.connect("close", lambda *_: win.close())
    win.set_child(view)
    win.view = view
    # The page says when Saya refuses it, as after another Saya started or
    # another window took over; then the window asks for a fresh code.
    try:
        pages = view.get_user_content_manager()
        pages.register_script_message_handler("saya", None)
        pages.connect("script-message-received::saya", lambda *_: GLib.idle_add(reconnect, view))
    except (AttributeError, TypeError, GLib.Error) as err:
        print("The window cannot reconnect by itself:", err, file=sys.stderr)
    win.tray = None
    try:
        win.tray = Tray(win)
    except (GLib.Error, TypeError, ValueError) as err:
        print("Tray unavailable:", err, file=sys.stderr)
    win.connect("close-request", close_window)
    win.connect("map", shown)
    # The engine removes its control file on shutdown, including in-app Quit.
    # A Saya that was killed leaves it, and the next Saya writes a new secret
    # into it: this window belongs to neither then, so it ends too.
    def check_engine():
        now = control()[1]
        if now is None or (secret is not None and now != secret):
            app.quit()
            return False
        return True
    GLib.timeout_add_seconds(2, check_engine)
    win.present()
    view.load_uri(address)


app = Gtk.Application(application_id=APP_ID)
Gtk.Window.set_default_icon_name(APP_ID)
app.connect("activate", activate)
sys.exit(app.run([APP_ID]))
