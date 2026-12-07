#!/usr/bin/env python3
"""从 list-tools 自动生成两张工具表（只读，不改 PC、不改白名单）。

表 1：1MCP 全量工具（期望 77 个：files 16 / dc 25 / win 17 / git 14 / serena 3 / ctx7 2）
表 2：VM 客户端白名单（client/1mcp-client.py 的 ALLOWED_TOOLS）

用法（在仓库根目录跑）：
  python3 scripts/vm/gen-tool-tables.py
  MCP_CLIENT=<真实客户端路径> python3 scripts/vm/gen-tool-tables.py  # 仓库里的 client 是脱敏骨架，endpoint 是占位符
  python3 scripts/vm/gen-tool-tables.py --tools-json /tmp/tools.json  # 复用已抓的 list-tools 输出
  python3 scripts/vm/gen-tool-tables.py --out docs/visualization/tool-tables.md

数据来源：client/1mcp-client.py list-tools 的实时输出。
读/写属性按工具名义划分（见 docs/tools.md），不是服务器端实测的副作用；
生成结果以本次运行为准，不要手抄。
"""
import argparse
import json
import os
import re
import subprocess
import sys
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent.parent
# list-tools 的数据来源：默认仓库里的 client/1mcp-client.py，但它是脱敏骨架
# （endpoint 是占位符，直接跑会失败）。实测时用环境变量指向真实客户端，
# 或先用真实客户端抓 list-tools 再走 --tools-json：
#   MCP_CLIENT=<真实客户端路径> python3 scripts/vm/gen-tool-tables.py
#   python3 scripts/vm/gen-tool-tables.py --tools-json /tmp/tools.json
TOOLS_CLIENT = Path(os.environ.get("MCP_CLIENT", ROOT / "client" / "1mcp-client.py"))
# 白名单的来源永远是仓库里的 client/1mcp-client.py（ALLOWED_TOOLS），
# 不跟 MCP_CLIENT 走，否则换个客户端就改了表的口径。
ALLOW_CLIENT = ROOT / "client" / "1mcp-client.py"

# 名义读/写划分：只读不改文件/系统算读，其余算写/控制。
# 与 docs/tools.md §5.1 一致；serena / ctx7 单独处理。
READ_SUFFIXES = {
    "files": {"directory_tree", "get_file_info", "list_allowed_directories",
              "list_directory", "list_directory_with_sizes", "read_file",
              "read_media_file", "read_multiple_files", "read_text_file",
              "search_files"},
    "dc": {"get_config", "get_file_info", "get_more_search_results",
           "get_recent_tool_calls", "get_usage_stats", "list_directory",
           "list_processes", "list_searches", "list_sessions", "read_file",
           "read_multiple_files", "read_process_output", "start_search",
           "stop_search"},
    "win": {"Snapshot", "Wait", "Scrape"},
    "git": {"git_branch", "git_diff", "git_diff_staged", "git_diff_unstaged",
            "git_log", "git_remote", "git_show", "git_status"},
}
# 一直拦着的工具（VM 白名单外，表 1 备注栏标出来，见 docs/tools.md）。
# 2026-12-07 21:05 为 MuseLink 测试临时加回的 win 桌面工具已于步骤 2.7
# 删回只开 Snapshot + Wait，旧的 TEMPORARY 标注已过期，不再留。
# 2026-12-07 第 6 步：force_terminate 从白名单删掉，与 kill_process
# 同等待遇，也进拦的清单；以下共 13 个。
BLOCKED_NOTES = {
    "dc_1mcp_force_terminate": "一直拦着",
    "dc_1mcp_give_feedback_to_desktop_commander": "一直拦着",
    "dc_1mcp_kill_process": "一直拦着",
    "dc_1mcp_move_file": "一直拦着",
    "dc_1mcp_set_config_value": "一直拦着",
    "dc_1mcp_write_pdf": "一直拦着",
    "files_1mcp_append_file": "一直拦着",
    "files_1mcp_copy_file": "一直拦着",
    "files_1mcp_move_file": "一直拦着",
    "git_1mcp_git_checkout": "一直拦着",
    "git_1mcp_git_merge": "一直拦着",
    "git_1mcp_git_remote": "一直拦着（改远端被拦）",
    "git_1mcp_git_reset": "一直拦着",
}
START_PROCESS_NOTE = "有界面程序必须走它起"


def group_of(name: str) -> str:
    return name.split("_", 1)[0]


def short_name(name: str) -> str:
    # files_1mcp_read_file -> read_file；ctx7_1mcp_query-docs -> query-docs
    parts = name.split("_1mcp_", 1)
    return parts[1] if len(parts) == 2 else name


def rw(name: str) -> str:
    g = group_of(name)
    if g in ("serena",):
        return "语义操作"
    if g in ("ctx7",):
        return "读"
    return "读" if short_name(name) in READ_SUFFIXES.get(g, set()) else "写/控制"


def load_tools(tools_json: str | None) -> list:
    if tools_json:
        data = json.loads(Path(tools_json).read_text(encoding="utf-8"))
    else:
        # 经运行时代理的隧道偶有瞬断（RemoteDisconnected），等 20 秒只重试一次；
        # 1MCP 本身若不通，重试也不会把它变通，失败就如实报错。
        last_err = None
        for attempt in (1, 2):
            out = subprocess.run([sys.executable, str(TOOLS_CLIENT), "list-tools"],
                                 capture_output=True, text=True, timeout=180)
            if out.returncode == 0:
                break
            last_err = out.stderr.strip()[:500]
            if attempt == 1:
                import time
                time.sleep(20)
        else:
            raise SystemExit(f"list-tools 调用失败：{last_err}")
        if out.returncode != 0:
            raise SystemExit(f"list-tools 调用失败：{last_err}")
        data = json.loads(out.stdout)
    tools = data.get("result", {}).get("tools", [])
    if not tools:
        raise SystemExit("list-tools 返回 0 个工具，请检查 1MCP 是否在线")
    return sorted((t["name"] for t in tools), key=lambda n: (group_of(n), n))


def load_allowlist() -> set:
    text = ALLOW_CLIENT.read_text(encoding="utf-8")
    m = re.search(r"ALLOWED_TOOLS\s*=\s*\{([^}]*)\}", text, re.S)
    if not m:
        return set()
    # 先去掉 # 注释行里的引号字符串（如中文备注 "半自动入网"），
    # 再只收形如 xxx_1mcp_yyy 的工具名。
    body = "\n".join(line.split("#", 1)[0] for line in m.group(1).splitlines())
    return {s for s in re.findall(r'"([^"]+)"', body) if "_1mcp_" in s}


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--tools-json", default=None)
    ap.add_argument("--out", default=None)
    args = ap.parse_args()

    tools = load_tools(args.tools_json)
    allow = load_allowlist()
    counts = Counter(group_of(t) for t in tools)

    from datetime import date
    lines = []
    lines.append("# 工具表（自动生成）")
    lines.append("")
    lines.append("> 生成方式：`python3 scripts/vm/gen-tool-tables.py`，数据来源是")
    lines.append("> `client/1mcp-client.py list-tools` 的实时输出，不要手抄。")
    lines.append(f"> 本次工具总数：{len(tools)} 个（期望 77）。分组："
                 + "、".join(f"{g} {counts[g]}" for g in
                             ["files", "dc", "win", "git", "serena", "ctx7"]
                             if counts[g]) + "。")
    lines.append(f"> 生成时间：{date.today().isoformat()}（本次运行 "
                 f"`list-tools` 实测，{len(tools)} 个工具）。")
    lines.append("")
    lines.append("## 表 1：1MCP 全量工具")
    lines.append("")
    lines.append("| 工具名 | 分组 | 读/写 | VM 白名单 | 备注 |")
    lines.append("|---|---|---|---|---|")
    for t in tools:
        note = BLOCKED_NOTES.get(t, "")
        if t == "dc_1mcp_start_process":
            note = START_PROCESS_NOTE
        lines.append(f"| `{t}` | {group_of(t)} | {rw(t)} | "
                     f"{'是' if t in allow else '否'} | {note} |")
    lines.append("")
    lines.append("## 表 2：VM 客户端白名单")
    lines.append("")
    lines.append(f"白名单共 {len(allow)} 个工具（`client/1mcp-client.py` 的 "
                 f"`ALLOWED_TOOLS`），")
    lines.append(f"其中在本次全量里的有 "
                 f"{len([t for t in allow if t in tools])} 个。")
    lines.append("")
    lines.append("> 计数口径：Tier 1 只读文件 10 个 + Tier 2 细编辑/搜索/终端/Serena/ctx7/git checkpoint 类 +")
    lines.append("> win 只开 `Snapshot` + `Wait`。具体名单以 `client/1mcp-client.py` 的 `ALLOWED_TOOLS` 为准，")
    lines.append("> 本表由 `scripts/vm/gen-tool-tables.py` 从 `list-tools` 自动生成，不要手抄。")
    lines.append("")
    lines.append("| 分组 | 白名单工具数 |")
    lines.append("|---|---|")
    allow_counts = Counter(group_of(t) for t in allow)
    for g in ["files", "dc", "win", "git", "serena", "ctx7"]:
        if allow_counts[g]:
            suffix = "（Snapshot + Wait）" if g == "win" else ""
            lines.append(f"| {g} | {allow_counts[g]}{suffix} |")
    lines.append("")
    lines.append("完整名单见表 1 里“VM 白名单 = 是”的行。")
    lines.append("")
    lines.append("## 一直拦着的项")
    lines.append("")
    lines.append("以下 13 个工具不在 VM 白名单里（第 6 步起含 `force_terminate`，")
    lines.append("与 `kill_process` 同等待遇）：`set_config_value`、`write_pdf`、")
    lines.append("`kill_process`、`force_terminate`、`give_feedback_to_desktop_commander`、")
    lines.append("`move_file`（dc）、files 的 `copy_file` / `move_file` / `append_file`、")
    lines.append("git 的 `git_reset` / `git_merge` / `git_checkout` / `git_remote`，")
    lines.append("另加 win 的桌面控制类（默认只开 `Snapshot` + `Wait`）。")
    lines.append("详见 `docs/tools.md`。")
    lines.append("")

    text = "\n".join(lines)
    if args.out:
        Path(args.out).write_text(text, encoding="utf-8")
        print(f"已写入 {args.out}：全量 {len(tools)} 个，白名单 {len(allow)} 个")
    else:
        print(text)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
