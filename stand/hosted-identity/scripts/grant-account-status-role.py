#!/usr/bin/env python3
"""Grant the stand's read-only account-status service account its realm roles.

This is stand provisioning, not a runtime credential: the test client only
receives the confidential client secret and exchanges it for a service-account
token limited to viewing users in the test realm.
"""
import json
import os
import socket
import ssl
import urllib.parse
import urllib.request

# Node browsers map *.localhost in the Playwright DNS hook, but this
# provisioning script runs on the runner host with Python's resolver, which
# some self-hosted runners do not map to loopback. Keep the original Host/SNI
# value while connecting to localhost.
_getaddrinfo = socket.getaddrinfo


def _resolve_localhost(host, *args, **kwargs):
    if isinstance(host, str) and (host == "localhost" or host.endswith(".localhost")):
        host = "127.0.0.1"
    return _getaddrinfo(host, *args, **kwargs)


socket.getaddrinfo = _resolve_localhost

BASE = os.environ["THINGATLAS_KEYCLOAK_URL"].rstrip("/")
REALM = os.environ["THINGATLAS_IDENTITY_REALM"]
ADMIN_PASSWORD = os.environ["THINGATLAS_KEYCLOAK_ADMIN_PASSWORD"]
CLIENT_ID = "thingatlas-account-status"
ROLES = ("view-users", "query-users")

CONTEXT = ssl._create_unverified_context()


def request(method, url, data=None, token=None, form=None):
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    body = None
    if form is not None:
        body = urllib.parse.urlencode(form).encode()
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    elif data is not None:
        body = json.dumps(data).encode()
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=body, headers=headers, method=method)
    with urllib.request.urlopen(req, context=CONTEXT, timeout=15) as response:
        raw = response.read()
        return json.loads(raw) if raw else None


def main():
    token = request(
        "POST",
        BASE + "/realms/master/protocol/openid-connect/token",
        form={
            "grant_type": "password",
            "client_id": "admin-cli",
            "username": "admin",
            "password": ADMIN_PASSWORD,
        },
    )["access_token"]
    api = f"{BASE}/admin/realms/{REALM}"
    clients = request("GET", f"{api}/clients?clientId={CLIENT_ID}", token=token)
    if not clients:
        raise SystemExit(f"client {CLIENT_ID} was not imported")
    client_id = clients[0]["id"]
    service_account = request("GET", f"{api}/clients/{client_id}/service-account-user", token=token)
    realm_management = request("GET", f"{api}/clients?clientId=realm-management", token=token)
    if not realm_management:
        raise SystemExit("realm-management client is missing")
    rm_id = realm_management[0]["id"]
    roles = [
        request("GET", f"{api}/clients/{rm_id}/roles/{name}", token=token)
        for name in ROLES
    ]
    request(
        "POST",
        f"{api}/users/{service_account['id']}/role-mappings/clients/{rm_id}",
        data=roles,
        token=token,
    )
    # Keycloak creates the built-in kc-admin-api scope after the realm import,
    # so the imported client cannot reference it directly. Assign it now.
    scopes = request("GET", f"{api}/client-scopes", token=token)
    admin_api_scope = next((scope for scope in scopes if scope["name"] == "kc-admin-api"), None)
    if admin_api_scope is None:
        raise SystemExit("kc-admin-api client scope is missing")
    assigned = request("GET", f"{api}/clients/{client_id}/default-client-scopes", token=token)
    if not any(scope["name"] == "kc-admin-api" for scope in assigned):
        request(
            "PUT",
            f"{api}/clients/{client_id}/default-client-scopes/{admin_api_scope['id']}",
            token=token,
        )


if __name__ == "__main__":
    main()
