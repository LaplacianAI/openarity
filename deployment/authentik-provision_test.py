"""What authentik-provision.py asks of authentik, against a stub of its API.

The provider's scopes above all: a new one gets them, one made before is given
only those it lacks, and what somebody set by hand stays.
"""

import contextlib
import importlib.util
import io
import json
import os
import pathlib
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

MANAGED = "goauthentik.io/providers/oauth2/scope-"
SHIPPED = [
    {"pk": f"pk-{name}", "managed": MANAGED + name, "scope_name": name}
    for name in ("openid", "email", "profile", "entitlements", "offline_access")
]
BY_HAND = {"pk": "pk-by-hand", "managed": None, "scope_name": "profile"}
WANTED = {"pk-openid", "pk-email", "pk-profile", "pk-offline_access"}


class Authentik(BaseHTTPRequestHandler):
    providers, mappings, writes = [], [], []

    def log_message(self, *_):
        pass

    def answer(self, body):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())

    def do_GET(self):
        path = self.path.removeprefix("/api/v3").split("?")[0]
        rows = {
            "/providers/oauth2/": self.providers,
            "/propertymappings/provider/scope/": self.mappings,
            "/core/applications/": [{"slug": "openarity"}],
            "/core/brands/": [{"flow_device_code": "set"}],
        }.get(path, [{"pk": "pk-any"}])
        self.answer({"results": rows})

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.writes.append((self.command, self.path.removeprefix("/api/v3"), body))
        self.answer({"pk": 7, "client_id": "the-client", **body})

    do_PATCH = do_POST


class Provision(unittest.TestCase):
    def setUp(self):
        self.server = HTTPServer(("127.0.0.1", 0), Authentik)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        os.environ.update(
            AUTHENTIK_URL=f"http://127.0.0.1:{self.server.server_port}",
            AUTHENTIK_TOKEN="a-token",
            DASHBOARD_ORIGIN="http://localhost:21120",
        )
        spec = importlib.util.spec_from_file_location(
            "provision", pathlib.Path(__file__).with_name("authentik-provision.py")
        )
        self.script = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.script)
        Authentik.providers, Authentik.mappings, Authentik.writes = [], [*SHIPPED, BY_HAND], []

    def made(self, scopes):
        """A provider with every redirect URI and these scopes."""
        return {
            "pk": 7,
            "name": "openarity",
            "client_id": "the-client",
            "redirect_uris": [{"url": url} for url in self.script.WANTED_REDIRECTS],
            "property_mappings": scopes,
        }

    def run_script(self):
        """What it wrote to authentik, printed, and said on stderr."""
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            self.script.main()
        return Authentik.writes, out.getvalue(), err.getvalue()

    def test_a_new_provider_has_the_scopes(self):
        writes, out, _ = self.run_script()
        method, path, body = writes[0]
        self.assertEqual((method, path), ("POST", "/providers/oauth2/"))
        self.assertEqual(set(body["property_mappings"]), WANTED)
        self.assertEqual(out, "the-client\n")

    def test_one_made_before_is_given_them_and_it_is_said(self):
        Authentik.providers = [self.made([])]
        writes, out, err = self.run_script()
        self.assertEqual([w[:2] for w in writes], [("PATCH", "/providers/oauth2/7/")])
        self.assertEqual(set(writes[0][2]), {"property_mappings"})
        self.assertEqual(set(writes[0][2]["property_mappings"]), WANTED)
        self.assertIn("email, offline_access, openid, profile", err)
        # The caller reads this for the client id: nothing else may be in it.
        self.assertEqual(out, "the-client\n")

    def test_what_was_set_by_hand_stays_and_is_not_doubled(self):
        Authentik.providers = [self.made(["pk-entitlements", "pk-by-hand"])]
        writes, _, err = self.run_script()
        got = writes[0][2]["property_mappings"]
        self.assertEqual(got[:2], ["pk-entitlements", "pk-by-hand"])
        self.assertEqual(set(got[2:]), WANTED - {"pk-profile"})
        self.assertNotIn("profile", err)

    def test_nothing_missing_changes_nothing(self):
        Authentik.providers = [self.made(sorted(WANTED))]
        writes, _, err = self.run_script()
        self.assertEqual((writes, err), ([], ""))

    def test_a_scope_authentik_does_not_ship_stops_it(self):
        Authentik.mappings = SHIPPED[:-1]
        with self.assertRaisesRegex(SystemExit, "scope-offline_access"):
            self.run_script()
        self.assertEqual(Authentik.writes, [])


if __name__ == "__main__":
    unittest.main()
