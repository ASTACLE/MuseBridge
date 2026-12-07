#!/usr/bin/env python3
"""HTTP 接口层（第 9.2 步）：收请求、回页面或 JSON，不跑探测。

接口：
  GET /            前端仪表盘页面（server/static/index.html）
  GET /static/style.css、/static/app.js  页面用的 CSS/JS（只认这两个文件名）
  GET /api/status  7 项探测结果（走缓存，?refresh=1 手动重测）
  GET /api/tools   工具表：77 个工具、白名单 49 个
  GET /api/activity  占位：{"status": "todo"}，以后接编程仪表盘真实数据
其它路径 404；POST/PUT/DELETE/PATCH 一律 405（只读服务）。

工具表数据来源：gen-tool-tables.py 生成的
docs/visualization/tool-tables.md，每次请求现解析，不另存一份。
想更新数字就重跑那个脚本。
"""
import json
import re
import sys
from http.server import BaseHTTPRequestHandler
from pathlib import Path
from urllib.parse import parse_qs, urlparse

STATIC_DIR = Path(__file__).resolve().parent / "static"
_STATIC_TYPES = {
    "style.css": "text/css; charset=utf-8",
    "app.js": "text/javascript; charset=utf-8",
}

_TOOL_ROW = re.compile(
    r"^\| `([^`]+)` \| (\w+) \| ([^|]+) \| (是|否) \| ([^|]*) \|$")


def load_tools(config):
    """解析工具表 md，返回 /api/tools 的主体；文件缺失或解析失败报 503。"""
    tool_tables_md = config.tool_tables_md
    try:
        text = tool_tables_md.read_text(encoding="utf-8")
    except OSError as exc:
        raise ValueError("工具表文件读不到：%s" % tool_tables_md) from exc
    tools = []
    for line in text.splitlines():
        m = _TOOL_ROW.match(line.strip())
        if not m:
            continue
        name, group, read_write, allow, note = m.groups()
        tools.append({
            "name": name,
            "group": group,
            "read_write": read_write.strip(),
            "allowlisted": allow == "是",
            "note": note.strip(),
        })
    if not tools:
        raise ValueError("工具表文件里没有解析到工具行：%s" % tool_tables_md)
    groups = {}
    allow_by_group = {}
    for t in tools:
        groups[t["group"]] = groups.get(t["group"], 0) + 1
        if t["allowlisted"]:
            allow_by_group[t["group"]] = allow_by_group.get(t["group"], 0) + 1
    generated = None
    m = re.search(r"生成时间：(\d{4}-\d{2}-\d{2})", text)
    if m:
        generated = m.group(1)
    return {
        "generated_from": "docs/visualization/tool-tables.md",
        "generated_by": "scripts/vm/gen-tool-tables.py",
        "generated_date": generated,
        "total": len(tools),
        "expected_total": config.expected_tool_count,
        "allowlist_total": sum(1 for t in tools if t["allowlisted"]),
        "expected_allowlist_total": config.expected_allowlist_count,
        "groups": groups,
        "allowlist_by_group": allow_by_group,
        "tools": sorted(tools, key=lambda t: (t["group"], t["name"])),
    }


def make_handler(cache, config):
    """按缓存和配置造一个请求处理器类。"""

    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, fmt, *args):  # 日志只打到 stdout，不写文件
            sys.stderr.write("[status-server] %s - %s\n"
                             % (self.address_string(), fmt % args))

        def _send_json(self, status, payload):
            body = json.dumps(payload, ensure_ascii=False, indent=2).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def _send_bytes(self, status, content_type, body):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def _send_text(self, status, text):
            self._send_bytes(status, "text/plain; charset=utf-8",
                             text.encode("utf-8"))

        def _send_static(self, name):
            """只认白名单里的两个文件名，不拼用户给的路径，防目录穿越。"""
            if name not in _STATIC_TYPES:
                self._send_json(404, {"error": "unknown path: /static/%s" % name})
                return
            try:
                body = (STATIC_DIR / name).read_bytes()
            except OSError:
                self._send_json(503, {"error": "静态文件缺失：server/static/%s" % name})
                return
            self._send_bytes(200, _STATIC_TYPES[name], body)

        def do_GET(self):
            parsed = urlparse(self.path)
            if parsed.path == "/":
                try:
                    body = (STATIC_DIR / "index.html").read_bytes()
                except OSError:
                    self._send_json(503, {"error": "前端页面缺失：server/static/index.html"})
                    return
                self._send_bytes(200, "text/html; charset=utf-8", body)
                return
            if parsed.path.startswith("/static/"):
                self._send_static(parsed.path[len("/static/"):])
                return
            if parsed.path == "/api/activity":
                # 占位接口：编程仪表盘以后接真实数据，现在只返回 todo。
                self._send_json(200, {"status": "todo"})
                return
            if parsed.path == "/api/status":
                refresh = parse_qs(parsed.query).get("refresh", ["0"])[0] == "1"
                self._send_json(200, cache.get_status(refresh=refresh))
                return
            if parsed.path == "/api/tools":
                try:
                    self._send_json(200, load_tools(config))
                except ValueError as exc:
                    self._send_json(503, {"error": str(exc)})
                return
            self._send_json(404, {"error": "unknown path: %s" % parsed.path})

        def do_POST(self):
            self._send_json(405, {"error": "只读服务：只接受 GET"})

        do_PUT = do_POST
        do_DELETE = do_POST
        do_PATCH = do_POST

    return Handler
