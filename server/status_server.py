#!/usr/bin/env python3
"""MuseBridge 后端只读探测服务（第 9.1b 步：模块化完整版）。

本文件只剩启动：读配置、起缓存、起 HTTP 服务。
真正的活儿在旁边的模块里：
  config.py   配置（server/config.json + 环境变量）
  probes/     7 项探测，每项一个小模块，各自能单独跑
  cache.py    结果存 5 分钟、定时自动跑、手动重测走同一条路
  api.py      只收请求、回 JSON（/、/api/status、/api/tools）

只用 Python 标准库，不引新依赖。服务本身只读：不写盘、不改配置、
不启停任何服务、不杀进程。探测只调用仓库里已有的只读客户端，
判断口径与 scripts/vm/check-status.sh 完全一致，不另写一套。

用法（仓库根目录）：
  python3 server/status_server.py
  HOST=127.0.0.1 PORT=18080 python3 server/status_server.py
  MCP_CLIENT=<真实客户端路径> TAILSCALE_CLIENT=<真实客户端路径> \\
      PC_SSH=<真实 pc-ssh.sh 路径> python3 server/status_server.py

端口说明：18080 是本服务的默认端口。18790/18791 是 muse-hub 的，
3050 是 1MCP 的，9443 是 Tailscale Serve 的，都不占。
"""
from http.server import ThreadingHTTPServer

from api import make_handler
from cache import StatusCache
from config import load_config


def main():
    config = load_config()
    cache = StatusCache(config)
    server = ThreadingHTTPServer((config.host, config.port),
                                 make_handler(cache, config))
    print("MuseBridge 状态服务（只读）已启动", flush=True)
    print("监听：http://%s:%d（只绑本机，不对外）" % (config.host, config.port),
          flush=True)
    print("接口：GET /（仪表盘页面） /api/status  /api/tools  /api/activity（占位 todo）"
          "（?refresh=1 手动重测，约等半分钟）",
          flush=True)
    print("缓存：每 %d 秒自动重测一次，失败只标红、不重试风暴"
          % config.cache_ttl_seconds, flush=True)
    print("探测口径：scripts/vm/check-status.sh（7 项：1mcp/tailscale/ssh/"
          "tasks/watchdog/muselink/pc）", flush=True)
    print("工具表：docs/visualization/tool-tables.md（gen-tool-tables.py 生成）",
          flush=True)
    print("客户端：MCP=%s" % config.mcp_client, flush=True)
    print("客户端：TAILSCALE=%s" % config.tailscale_client, flush=True)
    print("客户端：PC_SSH=%s" % config.pc_ssh, flush=True)
    cache.start_auto_refresh()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("MuseBridge 状态服务已停止", flush=True)


if __name__ == "__main__":
    main()
