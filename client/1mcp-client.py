#!/usr/bin/env python3
"""MCP client for Xiaowen's 1MCP lab gateway (tailnet-only HTTPS via Tailscale Serve).

Endpoint: https://<TAILNET_HOST>:9443/mcp  (1MCP on his Windows PC, 127.0.0.1:3050; 443 is the muse-hub Funnel)
Reachability: only through the runtime Tailscale proxy (HTTPS_PROXY with port 3130).
Auth: 1MCP OAuth is currently OFF (Muse backend cannot reach a tailnet-only host for
DCR/token exchange); the security boundary is tailnet membership + this client's
read-only ALLOWED_TOOLS allowlist. Write tools stay blocked until Xiaowen authorizes
specific work, mirroring the Desktop Commander connector policy.

Usage:
  client.py list-tools
  client.py call-tool --name files_1mcp_list_directory --arguments-file args.json
"""
import argparse
import json
import os
import sys

import requests

ENDPOINT = "https://<TAILNET_HOST>:9443/mcp"

# Tiered allowlist. Tier 1 (read) was the original read-only experiment.
# Tier 2 (edit/search/terminal/serena) was authorized by Xiaowen on 2026-12-03
# ("可以先改这些": deep search, fine editing, git diff/undo, terminal tools,
# presets, AGENTS.md auto-load; plus Serena). Workflow rule: git-commit a
# checkpoint before edits in a repo, show the diff after.
# Still blocked: set_config_value, give_feedback_to_desktop_commander,
# write_pdf, kill_process, force_terminate, files copy/move/append
# (use edit_block instead). force_terminate was removed from the
# allowlist on 2026-12-07 (step 6): same treatment as kill_process —
# it terminates a process irreversibly, and nothing in the authorized
# workflow needs it (start_process / read_process_output /
# interact_with_process cover process work).
ALLOWED_TOOLS = {
    # Tier 1: read-only filesystem
    "files_1mcp_directory_tree",
    "files_1mcp_get_file_info",
    "files_1mcp_list_allowed_directories",
    "files_1mcp_list_directory",
    "files_1mcp_list_directory_with_sizes",
    "files_1mcp_read_file",
    "files_1mcp_read_media_file",
    "files_1mcp_read_multiple_files",
    "files_1mcp_read_text_file",
    "files_1mcp_search_files",
    # Tier 2a: fine editing
    "files_1mcp_edit_file",
    "files_1mcp_write_file",
    "files_1mcp_create_directory",
    # Desktop Commander local: disabled 2026-12-03 ~05:21 ("停用Desktop
    # Commander"), re-enabled ~05:24 ("启用本地版"). Remote stays unused.
    "dc_1mcp_edit_block",
    "dc_1mcp_write_file",
    "dc_1mcp_create_directory",
    "dc_1mcp_start_search",
    "dc_1mcp_get_more_search_results",
    "dc_1mcp_list_searches",
    "dc_1mcp_stop_search",
    "dc_1mcp_read_file",
    "dc_1mcp_read_multiple_files",
    "dc_1mcp_list_directory",
    "dc_1mcp_get_file_info",
    "dc_1mcp_get_config",
    "dc_1mcp_list_processes",
    "dc_1mcp_list_sessions",
    "dc_1mcp_get_recent_tool_calls",
    "dc_1mcp_get_usage_stats",
    "dc_1mcp_start_process",
    "dc_1mcp_read_process_output",
    "dc_1mcp_interact_with_process",
    # Tier 2d: Serena semantic code tools (REPL facades: cfg/fs/edit/mem/shell/lsp)
    "serena_1mcp_activate_project",
    "serena_1mcp_initial_instructions",
    "serena_1mcp_serena_repl",
    # Tier 2e: Context7 docs (read-only) + git (checkpoint workflow)
    # Added 2026-12-03 per Xiaowen's choice from the MCP research report.
    # Blocked git tools for now: git_reset, git_merge, git_checkout, git_remote.
    "ctx7_1mcp_resolve-library-id",
    "ctx7_1mcp_query-docs",
    "git_1mcp_git_status",
    "git_1mcp_git_log",
    "git_1mcp_git_diff",
    "git_1mcp_git_diff_staged",
    "git_1mcp_git_diff_unstaged",
    "git_1mcp_git_show",
    "git_1mcp_git_branch",
    "git_1mcp_git_add",
    "git_1mcp_git_commit",
    "git_1mcp_git_create_branch",
    # Tier 3: Windows-MCP desktop (windows-mcp==0.6.9 via uvx --python 3.13)
    # Installed 2026-12-03. Read-only only for now: Snapshot (screenshot +
    # UI tree) and Wait. Click/Type/App/PowerShell/Registry/FileSystem etc.
    # stay blocked until Xiaowen approves desktop control.
    # 2026-12-07 note: win_Click/Type/Clipboard/Shortcut were added once
    # for authorized project "半自动入网" step 3 only (click Approve in
    # Edge), then removed again after the step ended in "no login state".
    # 2026-12-07 15:48: re-added Click/Clipboard/Shortcut once more for
    # the step-3 supplement from Xiaowen (via supervisor): verify whether
    # his Google account is logged in in Edge. Check could not be
    # completed (new tab for myaccount.google.com did not stay open,
    # screen capture went black); removed again, login tab left intact.
    # 2026-12-07 15:50: re-added Click/Clipboard/Shortcut again for the
    # corrected step 3 (Xiaowen: Tailscale login is in Chrome, not Edge):
    # open the login link in his Chrome with his usual profile and click
    # Approve if it appears; stop at the login page if no login state.
    # win_App added same scope: switch to his Chrome Tailscale window
    # (taskbar click cannot pick among 10 Chrome windows). Removed again
    # after: Chrome also showed only the login page, no approve button;
    # Machines list already showed muse-1 online, likely approved by
    # Xiaowen himself ("直接点就好了").
    # 2026-12-07 15:55: re-added Click/Clipboard/Shortcut/App again —
    # Xiaowen logged into Tailscale in Edge himself; resumed step 3 in
    # Edge. Removed again after: link now only shows the login page
    # (spent); Machines page already shows muse-1 Connected with IP
    # <VM_TAILNET_IP>, so approval was already done by Xiaowen himself.
    # 2026-12-07 15:58: re-added Click/Clipboard/Shortcut/App again —
    # Xiaowen explicitly authorized clicking "使用 Google 登录" on the
    # login page; if an Approve button appears after login, click it;
    # if no approve page / link expired, stop and report. Removed again
    # after: Google login clicked (account <TAILNET_OWNER>), page showed
    # "Login successful — Your device muse is logged in", then
    # redirected to console; 3 machines all Connected, muse-1 at
    # <VM_TAILNET_IP>. No separate Approve button ever appeared.
    "win_1mcp_Snapshot",
    "win_1mcp_Wait",
    # 2026-12-07 21:05: temporarily re-added for MuseLink test deployment (Xiaowen authorized "ok" to deploy/test): GUI setup in MuseLink needs Click/Type/Clipboard/Shortcut. Remove again after this test step ends.
    # 2026-12-07 21:47: removed again after MuseLink cleanup (step 2.7) — back to Snapshot + Wait only.
}


def tunnel_proxy() -> str:
    raw = os.environ.get("HTTPS_PROXY") or os.environ.get("https_proxy") or ""
    if not raw:
        raise SystemExit("HTTPS_PROXY not set; cannot reach the tailnet")
    return raw.rsplit(":", 1)[0] + ":3130"


class McpSession:
    def __init__(self) -> None:
        self.s = requests.Session()
        self.s.trust_env = False
        self.s.proxies = {"https": tunnel_proxy(), "http": tunnel_proxy()}
        self.session_id = None
        self._id = 0

    def _post(self, payload: dict) -> dict:
        headers = {
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        if self.session_id:
            headers["mcp-session-id"] = self.session_id
        r = self.s.post(ENDPOINT, json=payload, headers=headers, timeout=180, stream=True)
        r.raise_for_status()
        sid = r.headers.get("mcp-session-id")
        if sid:
            self.session_id = sid
        want_id = payload.get("id")
        last = {}
        buf = ""
        for chunk in r.iter_content(chunk_size=8192, decode_unicode=True):
            if not chunk:
                continue
            buf += chunk
            while "\n" in buf:
                line, buf = buf.split("\n", 1)
                line = line.strip()
                if line.startswith("data:"):
                    try:
                        obj = json.loads(line[5:].strip())
                    except Exception:
                        continue
                    last = obj
                    if want_id is not None and obj.get("id") == want_id:
                        r.close()
                        return obj
                elif line.startswith("{"):
                    try:
                        obj = json.loads(line)
                        last = obj
                        if want_id is not None and obj.get("id") == want_id:
                            r.close()
                            return obj
                    except Exception:
                        pass
        return last

    def initialize(self) -> None:
        self._id += 1
        self._post(
            {
                "jsonrpc": "2.0",
                "id": self._id,
                "method": "initialize",
                "params": {
                    "protocolVersion": "2025-03-26",
                    "capabilities": {},
                    "clientInfo": {"name": "muse-1mcp-lab", "version": "1.0"},
                },
            }
        )
        self._post({"jsonrpc": "2.0", "method": "notifications/initialized"})

    def call(self, method: str, params: dict) -> dict:
        self._id += 1
        return self._post(
            {"jsonrpc": "2.0", "id": self._id, "method": method, "params": params}
        )


def main() -> int:
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("list-tools")
    ct = sub.add_parser("call-tool")
    ct.add_argument("--name", required=True)
    ct.add_argument("--arguments-file", required=True)
    args = ap.parse_args()

    mcp = McpSession()
    mcp.initialize()

    if args.cmd == "list-tools":
        out = mcp.call("tools/list", {})
        print(json.dumps(out, ensure_ascii=False, indent=2))
        return 0

    if args.name not in ALLOWED_TOOLS:
        print(
            json.dumps(
                {
                    "error": f"tool {args.name} is not in ALLOWED_TOOLS "
                    "(read-only experiment; write tools need Xiaowen's authorization)"
                }
            )
        )
        return 1
    with open(args.arguments_file, encoding="utf-8") as f:
        tool_args = json.load(f)
    out = mcp.call("tools/call", {"name": args.name, "arguments": tool_args})
    print(json.dumps(out, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
