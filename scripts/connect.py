#!/usr/bin/env python3
"""MuseBridge 账号链接脚本：把这个 Muse 账号接入用户电脑上的 MuseBridge。

用法:
    python3 connect.py --code <邀请码> --gateway <MuseBridge地址> --name <你的名字>
                       [--avatar-file <头像图片路径>] [--dry-run]

流程（一次性做完）:
    1. 查尾网状态；未入网则发起入网，打印授权链接（原始地址单独一行），
       在本进程内轮询等待用户点完批准。
    2. 入网后向 MuseBridge 敲门，自报名字和头像，等用户在 MuseBridge 点允许。
    3. 批准后把连接器写到 ~/workspace/custom-connectors/custom.musebridge/。
    4. 汇报一次 + 列一次目录验证，打印「MuseBridge 已接通」。

透明可读、无混淆；凭证只写进本地 config.json（权限 0600），从不打印。
只用 Python 标准库。
"""
import argparse
import base64
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

TAILSCALE_BIN = os.environ.get("MB_TAILSCALE_BIN", "/opt/hatch/bin/tailscale")
CONNECTOR_DIR = Path.home() / "workspace" / "custom-connectors" / "custom.musebridge"
LINK_RE = re.compile(r"https://login\.tailscale\.com/\S+")


def log(msg):
    print(msg, flush=True)


def tunnel_proxy():
    """尾网地址要走运行时代理的 3130 端口；没有代理环境时直连。"""
    proxy = os.environ.get("HTTPS_PROXY") or os.environ.get("https_proxy") or ""
    if not proxy:
        return None
    return re.sub(r":\d+/?$", ":3130", proxy)


def opener():
    proxy = tunnel_proxy()
    if proxy:
        return urllib.request.build_opener(
            urllib.request.ProxyHandler({"http": proxy, "https": proxy}))
    return urllib.request.build_opener()


def http_json(method, url, body=None, token=None, timeout=130):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(
        url, method=method, headers=headers,
        data=json.dumps(body).encode() if body is not None else None)
    try:
        with opener().open(req, timeout=timeout) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace")


def tailscale(*args, timeout=30):
    try:
        out = subprocess.run([TAILSCALE_BIN, *args], capture_output=True,
                             text=True, timeout=timeout)
        return out.stdout + out.stderr
    except (OSError, subprocess.TimeoutExpired) as e:
        return "tailscale 命令失败: %s" % e


def tailnet_connected():
    return tailscale("status", timeout=15).lstrip().startswith("Connected")


def join_tailnet(wait_sec=600):
    """未入网时发起入网：打印授权链接并在本进程内等批准。"""
    if tailnet_connected():
        log("尾网已连接。")
        return True
    out = tailscale("up", timeout=60)
    m = LINK_RE.search(out)
    if not m:
        # 卡在 retrying 出不了链接时，先退掉旧登记再重新发起。
        tailscale("down", timeout=30)
        out = tailscale("up", timeout=60)
        m = LINK_RE.search(out)
    if m:
        log("点这个链接批准我加入你的尾网：")
        log(m.group(0))  # 原始地址单独一行，方便直接点
    else:
        log("没拿到尾网授权链接，原始输出如下：")
        log(out.strip())
    log("正在等批准，点完不用发消息，我会自动继续……")
    deadline = time.time() + wait_sec
    while time.time() < deadline:
        if tailnet_connected():
            log("尾网已连接。")
            return True
        time.sleep(5)
    log("等尾网批准超时。")
    return False


def avatar_data_url(path):
    if not path:
        return ""
    p = Path(path).expanduser()
    if not p.is_file() or p.stat().st_size > 512 * 1024:
        return ""
    mime = {".png": "image/png", ".jpg": "image/jpeg",
            ".jpeg": "image/jpeg", ".webp": "image/webp",
            ".gif": "image/gif"}.get(p.suffix.lower())
    if not mime:
        return ""
    return "data:%s;base64,%s" % (mime, base64.b64encode(p.read_bytes()).decode())


def knock(gateway, code, name, avatar, wait_sec=1500):
    """敲门等批准；服务端单次最多等约 110 秒，超时用同一邀请码重试。"""
    deadline = time.time() + wait_sec
    while True:
        log("正在向 MuseBridge 敲门，等用户在 MuseBridge 里点允许……")
        status, resp = http_json(
            "POST", gateway.rstrip("/") + "/api/v1/pairing/exchange",
            {"code": code, "name": name, "avatar": avatar, "device": "muse"})
        if status == 200 and isinstance(resp, dict):
            return resp
        if status == 408 and time.time() < deadline:
            continue
        log("敲门失败（%s）：%s" % (status, resp))
        return None


def parse_install_text(text):
    """旧版服务端只回 install_text 时，从里面取配置和连接器脚本。"""
    token, script = "", ""
    m = re.search(r'\{"gateway":\s*"[^"]+",\s*"token":\s*"([^"]+)"\}', text or "")
    if m:
        token = m.group(1)
    m = re.search(r"```python\n(.*?)```", text or "", re.S)
    if m:
        script = m.group(1)
    return token, script


def install_connector(gateway, token, script):
    bin_dir = CONNECTOR_DIR / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    cfg = bin_dir / "config.json"
    cfg.write_text(json.dumps({"gateway": gateway, "token": token}))
    cfg.chmod(0o600)
    if script:
        (bin_dir / "musebridge.py").write_text(script)
    (CONNECTOR_DIR / "CONNECTOR.md").write_text(
        "# MuseBridge 连接器\n\n"
        "操作用户电脑授权目录里的文件和命令：\n"
        "`python3 bin/musebridge.py <子命令>`，子命令 "
        "report / list / read / write / mkdir / search / exec / job / cancel。\n\n"
        "规矩：干活前先 report 报计划领 task_id，write/mkdir/exec 带 "
        "--task <task_id>；只读不用编号；汇报过期写/执行会被拒，刷新汇报即可。\n")
    log("连接器已装到 %s" % CONNECTOR_DIR)


def verify(gateway, token, name):
    status, resp = http_json("POST", gateway.rstrip("/") + "/api/v1/report",
                             {"project": name, "doing": "验证 MuseBridge 连接",
                              "purpose": "账号接入验证"}, token=token, timeout=30)
    if status != 200:
        log("验证汇报失败（%s）：%s" % (status, resp))
        return False
    status, resp = http_json("GET", gateway.rstrip("/") + "/api/v1/list?root=muse&path=",
                             token=token, timeout=30)
    if status != 200:
        log("验证列目录失败（%s）：%s" % (status, resp))
        return False
    log("列到的文件：%s" % json.dumps(resp, ensure_ascii=False)[:500])
    return True


def main():
    p = argparse.ArgumentParser(description="把这个 Muse 账号接入 MuseBridge")
    p.add_argument("--code", required=True, help="邀请码")
    p.add_argument("--gateway", required=True, help="MuseBridge 地址")
    p.add_argument("--name", default="Muse", help="你的名字，显示在账号列表里")
    p.add_argument("--avatar-file", default="", help="头像图片路径（可选）")
    p.add_argument("--dry-run", action="store_true", help="只打印将要做的事，不真跑")
    a = p.parse_args()

    if a.dry_run:
        log("dry-run：将查尾网状态，未入网则打印授权链接并等待批准；"
            "然后向 %s 敲门（名字 %s），批准后装连接器到 %s 并验证。"
            % (a.gateway, a.name, CONNECTOR_DIR))
        return 0

    if not join_tailnet():
        return 1
    resp = knock(a.gateway, a.code, a.name, avatar_data_url(a.avatar_file))
    if not resp:
        return 1
    token = resp.get("token", "")
    script = resp.get("connector_script", "")
    if not token or not script:
        t2, s2 = parse_install_text(resp.get("install_text", ""))
        token, script = token or t2, script or s2
    if not token:
        log("批准了但没拿到凭证，接入未完成。")
        return 1
    gateway = resp.get("gateway") or a.gateway
    install_connector(gateway, token, script)
    if not verify(gateway, token, a.name):
        return 1
    log("MuseBridge 已接通")
    return 0


if __name__ == "__main__":
    sys.exit(main())
