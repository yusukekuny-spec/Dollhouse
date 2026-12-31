"""Gio, GLib, Gtk and WebKit, as far as window.py uses them. See __init__.py."""
import os
import time


def log(*words):
    with open(os.environ["FAKE_GI_LOG"], "a") as f:
        f.write(" ".join(str(w) for w in words) + "\n")


class _Signals:
    def __init__(self):
        self._handlers = {}

    def connect(self, name, f, *data):
        self._handlers.setdefault(name, []).append((f, data))
        return len(self._handlers)

    def emit(self, name, *args):
        out = None
        for f, data in self._handlers.get(name, []):
            out = f(self, *args, *data)
        return out


class GLib:
    class Error(Exception):
        pass

    timers = []

    @staticmethod
    def set_prgname(name):
        pass

    @staticmethod
    def set_application_name(name):
        pass

    @staticmethod
    def timeout_add_seconds(seconds, f, *data):
        GLib.timers.append((f, data))
        return len(GLib.timers)

    @staticmethod
    def idle_add(f, *data):
        GLib.timers.append((lambda *d: f(*d) and False, data))
        return len(GLib.timers)

    class Variant:
        def __init__(self, kind, value):
            self.kind, self.value = kind, value

        def get_type_string(self):
            return self.kind


class Gio:
    class BusType:
        SESSION = 0

    class BusNameWatcherFlags:
        NONE = 0

    class DBusCallFlags:
        NONE = 0

    class DBusNodeInfo:
        @staticmethod
        def new_for_xml(xml):
            return None

    @staticmethod
    def bus_get_sync(kind, cancellable):
        raise GLib.Error("there is no session bus in tests")

    class File:
        def __init__(self, path):
            self.path = path

        @staticmethod
        def new_for_path(path):
            return Gio.File(path)

        def query_exists(self, cancellable):
            return os.path.exists(self.path)


class Gtk:
    class Window:
        @staticmethod
        def set_default_icon_name(name):
            pass

    class ApplicationWindow(_Signals):
        def __init__(self, application=None, title=""):
            super().__init__()
            self.app, self.visible = application, False
            application.windows.append(self)

        def set_default_size(self, width, height):
            pass

        def set_icon_name(self, name):
            pass

        def set_child(self, child):
            self.child = child

        def present(self):
            log("present")
            if not self.visible:
                self.visible = True
                self.emit("map")

        def get_visible(self):
            return self.visible

        def hide(self):
            self.visible = False

        def close(self):
            self.emit("close-request")

        def get_application(self):
            return self.app

    class Application(_Signals):
        def __init__(self, application_id=None):
            super().__init__()
            self.windows, self.ended = [], False

        def get_windows(self):
            return list(self.windows)

        def quit(self):
            log("quit")
            self.ended = True

        def run(self, argv):
            for i in range(int(os.environ.get("FAKE_GI_ACTIVATIONS", "1"))):
                self.emit("activate")
                if i == 0:
                    after_start()
            for _ in range(int(os.environ.get("FAKE_GI_TICKS", "0"))):
                if self.ended:
                    break
                GLib.timers = [(f, d) for f, d in GLib.timers if f(*d)]
            open(os.environ["FAKE_GI_LOG"] + ".end", "w").close()
            if os.environ.get("FAKE_GI_STAY") and not self.ended:
                # Like a real window, which stays until it is closed.
                with open(os.environ["FAKE_GI_LOG"] + ".pid", "w") as f:
                    f.write(str(os.getpid()))
                time.sleep(30)
            return 0


def after_start():
    """What happens once the window is up, as the test asked for."""
    rewrite = os.environ.get("FAKE_GI_REWRITE")
    if rewrite == "-":
        os.remove(os.environ["FAKE_GI_CONTROL"])
    elif rewrite:
        with open(os.environ["FAKE_GI_CONTROL"], "w") as f:
            f.write(rewrite)
    for _ in range(int(os.environ.get("FAKE_GI_LOST", "0"))):
        for page in WebKit.pages:
            page.emit("script-message-received::saya", None)


class WebKit:
    pages = []

    class UserContentManager(_Signals):
        def register_script_message_handler(self, name, world):
            log("handler", name)
            return True

    class PolicyDecisionType:
        NEW_WINDOW_ACTION = 1
        NAVIGATION_ACTION = 2

    class NetworkSession:
        @staticmethod
        def new_ephemeral():
            return None

    class WebView(_Signals):
        def __init__(self, network_session=None):
            super().__init__()
            self.pages = WebKit.UserContentManager()
            WebKit.pages.append(self.pages)

        def get_user_content_manager(self):
            return self.pages

        def load_uri(self, uri):
            log("load", uri)
