#!/usr/bin/env python3
"""Tailscale API helper for the custom.tailscale connector.

Credential: registered connection custom.tailscale (api.tailscale.com, Bearer).
The token never appears in this file; add_surrogate_to_request attaches a
surrogate that Muse swaps for the real credential on approved requests.

Read-only commands only. Write operations (authorize/delete device, create
auth key) exist in the Tailscale API but are deliberately NOT implemented
here; they are documented in CONNECTOR.md as untested and need explicit
approval before any future implementation.

Commands:
  list-devices [--all]     GET /api/v2/tailnet/-/devices
  get-device <nodeId>      GET /api/v2/device/{deviceId}
  get-settings             GET /api/v2/tailnet/-/settings
  list-keys                GET /api/v2/tailnet/-/keys
"""
import json
import sys
import urllib.error
import urllib.request

sys.path.insert(0, "/opt/muse/skills/custom-connector-setup/bin")
from dynamic_credentials import add_surrogate_to_request, read_json_response

API = "https://api.tailscale.com"
CONNECTOR = "custom.tailscale"
HOSTS = ["api.tailscale.com"]


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise RuntimeError("redirect refused, verify the endpoint")


OPENER = urllib.request.build_opener(NoRedirect())


def call(method, path, timeout=30):
    url = API + path
    req = urllib.request.Request(url, method=method)
    req.add_header("Accept", "application/json")
    req.add_header("User-Agent", "muse-tailscale-api-connector")
    add_surrogate_to_request(req, CONNECTOR, allowed_hosts=HOSTS)
    try:
        with OPENER.open(req, timeout=timeout) as resp:
            return resp.status, read_json_response(resp)
    except urllib.error.HTTPError as e:
        try:
            payload = json.loads(e.read().decode("utf-8", "replace"))
        except Exception:
            payload = {"message": str(e)}
        return e.code, payload


def cmd_list_devices(all_fields):
    path = "/api/v2/tailnet/-/devices"
    if all_fields:
        path += "?fields=all"
    status, data = call("GET", path)
    if status != 200:
        print(json.dumps({"status": status, "message": data.get("message")},
                         ensure_ascii=False))
        return 1
    devices = data.get("devices", [])
    summary = [{
        "hostname": d.get("hostname"),
        "name": d.get("name"),
        "nodeId": d.get("nodeId"),
        "os": d.get("os"),
        "user": d.get("user"),
        "authorized": d.get("authorized"),
        "addresses": d.get("addresses"),
        "lastSeen": d.get("lastSeen"),
        "created": d.get("created"),
        "expires": d.get("expires"),
        "isEphemeral": d.get("isEphemeral"),
        "clientVersion": d.get("clientVersion"),
    } for d in devices]
    print(json.dumps({"status": status, "count": len(devices),
                      "devices": summary}, ensure_ascii=False, indent=2))
    return 0


def cmd_get_device(node_id):
    status, data = call("GET", f"/api/v2/device/{node_id}")
    print(json.dumps({"status": status, "hostname": data.get("hostname"),
                      "nodeId": data.get("nodeId"),
                      "authorized": data.get("authorized"),
                      "addresses": data.get("addresses"),
                      "message": data.get("message")}, ensure_ascii=False))
    return 0 if status == 200 else 1


def cmd_get_settings():
    status, data = call("GET", "/api/v2/tailnet/-/settings")
    if status != 200:
        print(json.dumps({"status": status, "message": data.get("message")},
                         ensure_ascii=False))
        return 1
    print(json.dumps({
        "status": status,
        "devicesApprovalOn": data.get("devicesApprovalOn"),
        "usersApprovalOn": data.get("usersApprovalOn"),
        "devicesAutoUpdatesOn": data.get("devicesAutoUpdatesOn"),
        "devicesKeyDurationDays": data.get("devicesKeyDurationDays"),
        "postureIdentityCollectionOn": data.get("postureIdentityCollectionOn"),
    }, ensure_ascii=False, indent=2))
    return 0


def cmd_list_keys():
    status, data = call("GET", "/api/v2/tailnet/-/keys")
    if status != 200:
        print(json.dumps({"status": status, "message": data.get("message")},
                         ensure_ascii=False))
        return 1
    keys = data.get("keys", [])
    print(json.dumps({"status": status, "count": len(keys),
                      "keyIds": [k.get("id") for k in keys]},
                     ensure_ascii=False, indent=2))
    return 0


def main(argv):
    if len(argv) < 2:
        print(__doc__)
        return 2
    cmd = argv[1]
    if cmd == "list-devices":
        return cmd_list_devices("--all" in argv)
    if cmd == "get-device":
        return cmd_get_device(argv[2])
    if cmd == "get-settings":
        return cmd_get_settings()
    if cmd == "list-keys":
        return cmd_list_keys()
    print(f"unknown command: {cmd}")
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
