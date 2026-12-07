#!/usr/bin/env python3
"""MuseBridge 状态服务配置（第 9.1b 步）。

配置来源（优先级从高到低）：
  1. 环境变量：HOST / PORT / MCP_CLIENT / TAILSCALE_CLIENT / PC_SSH
     （与 9.1 单文件版、check-status.sh 的用法完全一致，老启动命令不用改）
  2. server/config.json（本文件旁边的配置文件）
  3. 代码里的默认值（与 config.json 一致）

只用 Python 标准库。改端口、改探测间隔、改单项超时，
只改 config.json，不用改代码。
"""
import json
import os
from dataclasses import dataclass
from pathlib import Path

SERVER_DIR = Path(__file__).resolve().parent
ROOT = SERVER_DIR.parent
DEFAULT_CONFIG_PATH = SERVER_DIR / "config.json"


@dataclass
class Config:
    """服务运行所需的全部可调参数。"""
    host: str = "127.0.0.1"
    port: int = 18080
    cache_ttl_seconds: int = 300
    probe_timeout_seconds: int = 60
    expected_tool_count: int = 77
    expected_allowlist_count: int = 49
    mcp_client: Path = ROOT / "client" / "1mcp-client.py"
    tailscale_client: Path = ROOT / "client" / "tailscale-api.py"
    pc_ssh: Path = ROOT / "client" / "pc-ssh.sh"
    tool_tables_md: Path = ROOT / "docs" / "visualization" / "tool-tables.md"
    check_script: Path = ROOT / "scripts" / "vm" / "check-status.sh"


def _resolve_client(value):
    """客户端路径：相对路径按仓库根目录算，~ 按家目录展开。"""
    path = Path(os.path.expanduser(str(value)))
    if not path.is_absolute():
        path = ROOT / path
    return path


def load_config(path=None):
    """读配置：config.json → 环境变量覆盖 → Config。

    配置文件不存在时直接用默认值（服务照样能起），
    这样只拷 status_server.py 单文件走的老用法也不会炸。
    """
    data = {}
    config_path = Path(path) if path else DEFAULT_CONFIG_PATH
    try:
        data = json.loads(config_path.read_text(encoding="utf-8"))
    except OSError:
        data = {}
    except ValueError as exc:
        raise ValueError("配置文件读不懂（不是合法 JSON）：%s" % config_path) from exc

    cfg = Config(
        host=os.environ.get("HOST", data.get("host", "127.0.0.1")),
        port=int(os.environ.get("PORT", data.get("port", 18080))),
        cache_ttl_seconds=int(data.get("cache_ttl_seconds", 300)),
        probe_timeout_seconds=int(data.get("probe_timeout_seconds", 60)),
        expected_tool_count=int(data.get("expected_tool_count", 77)),
        expected_allowlist_count=int(data.get("expected_allowlist_count", 49)),
    )
    cfg.mcp_client = _resolve_client(
        os.environ.get("MCP_CLIENT", data.get("mcp_client", "client/1mcp-client.py")))
    cfg.tailscale_client = _resolve_client(
        os.environ.get("TAILSCALE_CLIENT", data.get("tailscale_client", "client/tailscale-api.py")))
    cfg.pc_ssh = _resolve_client(
        os.environ.get("PC_SSH", data.get("pc_ssh", "client/pc-ssh.sh")))
    cfg.tool_tables_md = _resolve_client(
        data.get("tool_tables_md", "docs/visualization/tool-tables.md"))
    return cfg
