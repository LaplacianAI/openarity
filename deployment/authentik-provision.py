"""Create the OAuth provider authentik needs, and print its client id.

Everything here is what README.md's authentik section asks a person to do by
hand with seven curl calls. Doing it from a script is not only faster — four of
the fields decide whether a login works well and are wrong by default, and a
person copying commands has to know that. They are called out below.

Run twice and nothing is created twice: every step looks for what it is about
to make. The only output on success is the client id, so the caller can read
it into OPENARITY_OIDC_AUDIENCE.
"""

import json
import os
import sys
import urllib.error
import urllib.request

URL = os.environ["AUTHENTIK_URL"].rstrip("/")
TOKEN = os.environ["AUTHENTIK_TOKEN"]

# Where the dashboard is served from — the brain's address, not authentik's.
# They are different hosts and the callback belongs to the one running the
# page that started the login. Building it from URL registered a redirect URI
# on the identity provider's own origin, where nothing answers.
DASHBOARD_ORIGIN = os.environ["DASHBOARD_ORIGIN"].rstrip("/")

# Comma-separated: a browser treats localhost and 127.0.0.1 as different
# origins, so allowing one says nothing about the other.
LOOPBACK_ORIGINS = [
    origin.rstrip("/")
    for origin in os.environ.get("LOOPBACK_ORIGINS", "").split(",")
    if origin.strip()
]

WANTED_REDIRECTS = [
    # The device flow's own callback, which dex documents as internal: the
    # provider redirects to it after the login rather than a browser.
    "/device/callback",
    f"{DASHBOARD_ORIGIN}/ui/callback",
    "http://localhost:8080/callback",
]

# Authentik derives the origins it will answer CORS for from the redirect URIs
# registered here, and nothing else. So a dashboard opened at
# http://localhost:21120 — which is what a person types, and what the brain
# answers on — fails on the first cross-origin call the sign-in makes:
# discovery returns 200 with no Access-Control-Allow-Origin, and the browser
# reports it as "Failed to fetch" with nothing about CORS in it. Registering
# the loopback callback is what makes that origin allowed.
for origin in LOOPBACK_ORIGINS:
    callback = f"{origin}/ui/callback"
    if callback not in WANTED_REDIRECTS:
        WANTED_REDIRECTS.append(callback)


# What a token may say of who signed in, by the names authentik ships them
# under. A provider created over the API has none, where the UI fills them in:
# the dashboard and `oa` ask for profile, email and offline_access, authentik
# drops what the provider does not have without a word, and the token then has
# no name (agents say "someone"), no email, and no refresh token to renew the
# session with.
WANTED_SCOPES = [
    f"goauthentik.io/providers/oauth2/scope-{name}"
    for name in ("openid", "profile", "email", "offline_access")
]


def api(path, body=None, method=None):
    request = urllib.request.Request(
        f"{URL}/api/v3{path}",
        data=json.dumps(body).encode() if body is not None else None,
        method=method or ("POST" if body is not None else "GET"),
        headers={
            "Authorization": f"Bearer {TOKEN}",
            "Content-Type": "application/json",
        },
    )
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            raw = response.read()
            # {} rather than None for an empty body: every caller here reads a
            # field off the result, and a PATCH that answers 204 would
            # otherwise be the one shape that cannot be read.
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as error:
        detail = error.read().decode(errors="replace")[:400]
        raise SystemExit(f"authentik {method or 'GET'} {path} -> {error.code}: {detail}")


def first(path, what):
    results = api(path).get("results", [])
    if not results:
        raise SystemExit(f"authentik has no {what} — it ships one, so this install is not one we wrote")
    return results[0]


def existing(path, field, value):
    for row in api(path).get("results", []):
        if row.get(field) == value:
            return row
    return None


def scope_mappings():
    """Every scope mapping authentik has, WANTED_SCOPES among them."""
    rows = api("/propertymappings/provider/scope/?page_size=100").get("results", [])
    absent = set(WANTED_SCOPES) - {row.get("managed") for row in rows}
    if absent:
        raise SystemExit(f"authentik has no scope mapping {', '.join(sorted(absent))} — it ships them")
    return rows


def missing_scopes(have):
    """The mappings of WANTED_SCOPES whose scope none of have, by id, gives.

    By the scope and not the mapping: somebody who made their own for `profile`
    wants that one, and a second for the same scope would add to what it says.
    """
    rows = scope_mappings()
    given = {row["scope_name"] for row in rows if row["pk"] in have}
    return [
        row
        for row in rows
        if row.get("managed") in WANTED_SCOPES and row["scope_name"] not in given
    ]


def repair(found):
    """Add any redirect URI or scope the provider is missing, keeping what is there.

    A provider created against a different address — a LAN address the machine
    no longer has, an ngrok tunnel long since expired — keeps those URIs, and
    a login against the current address then fails on a redirect_uri the
    provider has never heard of. One this script created before it knew of
    scopes has none. Adding rather than replacing, because a URI or a mapping
    somebody added by hand for their own client is not ours to delete.
    """
    uris = found.get("redirect_uris", [])
    have = [entry["url"] for entry in uris]
    scopes = found.get("property_mappings", [])

    changes = {}
    if missing := [url for url in WANTED_REDIRECTS if url not in have]:
        changes["redirect_uris"] = uris + [
            {"matching_mode": "strict", "url": url} for url in missing
        ]
    if missing := missing_scopes(scopes):
        changes["property_mappings"] = scopes + [row["pk"] for row in missing]
        # On stderr: what this prints is read as the client id. Said because it
        # changes what a login is given: offline_access is a refresh token.
        added = ", ".join(sorted(row["scope_name"] for row in missing))
        print(f"authentik: adding the scopes {added} to the provider", file=sys.stderr)
    if not changes:
        return found

    return api(f"/providers/oauth2/{found['pk']}/", changes, method="PATCH")


def provider():
    found = existing("/providers/oauth2/", "name", "openarity")
    if found:
        return repair(found)

    authorization = first(
        "/flows/instances/?designation=authorization", "authorization flow"
    )
    invalidation = first(
        "/flows/instances/?designation=invalidation", "invalidation flow"
    )
    certificate = first("/crypto/certificatekeypairs/", "signing certificate")

    return api(
        "/providers/oauth2/",
        {
            "name": "openarity",
            "authorization_flow": authorization["pk"],
            # Required, and cannot be null. A provider without it is created
            # and then refuses every login.
            "invalidation_flow": invalidation["pk"],
            # Public: no client secret. A CLI ships its client id to every
            # user, so a secret alongside it is a secret in name only.
            "client_type": "public",
            # Defaults to [], and an empty list refuses every login with
            # "the request is otherwise malformed". The line that explains it
            # is only in authentik's own log. device_code is what `oa login`
            # uses; the other two are the dashboard's.
            "grant_types": [
                "authorization_code",
                "refresh_token",
                "urn:ietf:params:oauth:grant-type:device_code",
            ],
            "signing_key": certificate["pk"],
            # Decides what `sub` contains. The default, hashed_user_id, is an
            # opaque hash — so OPENARITY_SUPER_ADMINS=akadmin would never
            # match and every privileged call would answer 403.
            "sub_mode": "user_username",
            "redirect_uris": [
                {"matching_mode": "strict", "url": url} for url in WANTED_REDIRECTS
            ],
            "property_mappings": [row["pk"] for row in missing_scopes([])],
        },
    )


def application(provider_pk):
    found = existing("/core/applications/", "slug", "openarity")
    if found:
        return found
    return api(
        "/core/applications/",
        {"name": "Openarity", "slug": "openarity", "provider": provider_pk},
    )


def device_code_flow():
    """The page `oa login` sends someone to, which 404s until this exists.

    Authentik ships no flow with this designation, and the brand points at
    none — so the device flow returns a code, the person opens the address,
    and authentik answers 404 with nothing explaining it.
    """
    brand = first("/core/brands/", "brand")
    if brand.get("flow_device_code"):
        return

    flow = existing("/flows/instances/?designation=stage_configuration", "slug", "device-code")
    if not flow:
        flow = api(
            "/flows/instances/",
            {
                "name": "Device code",
                "title": "Enter the code from your terminal",
                "slug": "device-code",
                "designation": "stage_configuration",
            },
        )

    # brand_uuid, not pk. Flows and certificate keypairs are addressed by pk
    # and a brand is not — its serializer names the field after the model, so
    # a brand read back has no pk at all and this failed with KeyError on the
    # last line of provisioning, after everything else had been created.
    api(
        f"/core/brands/{brand['brand_uuid']}/",
        {"flow_device_code": flow["pk"]},
        method="PATCH",
    )


def main():
    created = provider()
    application(created["pk"])
    device_code_flow()
    print(created["client_id"])


if __name__ == "__main__":
    sys.exit(main())
