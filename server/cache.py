#!/usr/bin/env python3
"""探测结果缓存（第 9.1b 步）。

行为与 9.1 单文件版完全一致，只换了个地方放：
- 结果缓存一个 TTL（默认 5 分钟），过期或 ?refresh=1 时重测一次；
- 重测时若另一路已在测，直接返回旧缓存并标 probe_running，
  不让两个全量探测同时跑（SSH/1MCP 各跑一遍就够了）；
- 后台每 TTL 自动重测一次，让缓存一直是新鲜的；
  后台重测失败只记日志，不让服务死掉。

注意一个沿用下来的小特点：后台自动重测走的也是 get_status(refresh=True)，
所以它测完后 cache.source 会标成 "manual" 而不是 "auto"——
这是 9.1 版就有的行为，本步不改它，免得接口返回值悄悄变了。
"""
import threading
import time

from probes import run_all_probes
from probes.common import make_context


class StatusCache:
    """线程安全的单份探测结果缓存。"""

    def __init__(self, config, runner=None):
        self._config = config
        self._ttl = config.cache_ttl_seconds
        self._runner = runner if runner is not None else run_all_probes
        self._cache_lock = threading.Lock()
        self._probe_lock = threading.Lock()
        self._data = None
        self._at = 0.0
        self._source = None

    def get_status(self, refresh=False):
        """取探测结果。缓存没过期就直接给旧的，不重测。"""
        with self._cache_lock:
            data, at, source = self._data, self._at, self._source
        age = time.monotonic() - at if data else None
        if data is not None and not refresh and age < self._ttl:
            return dict(data, cache={"age_seconds": round(age, 1),
                                     "ttl_seconds": self._ttl,
                                     "source": source, "probe_running": False})
        if not self._probe_lock.acquire(blocking=False):
            if data is not None:
                return dict(data, cache={"age_seconds": round(age, 1),
                                         "ttl_seconds": self._ttl,
                                         "source": source, "probe_running": True})
            self._probe_lock.acquire()  # 无缓存时等在跑的那一路测完
        try:
            fresh = self._runner(make_context(self._config))
            with self._cache_lock:
                self._data = fresh
                self._at = time.monotonic()
                self._source = ("manual" if refresh else
                                ("auto" if source else "initial"))
                source = self._source
            return dict(fresh, cache={"age_seconds": 0,
                                      "ttl_seconds": self._ttl,
                                      "source": source, "probe_running": False})
        finally:
            self._probe_lock.release()

    def start_auto_refresh(self):
        """起一个后台线程：每 TTL 自动重测一次。"""
        thread = threading.Thread(target=self._auto_refresh_loop, daemon=True)
        thread.start()
        return thread

    def _auto_refresh_loop(self):
        while True:
            time.sleep(self._ttl)
            try:
                with self._cache_lock:
                    data = self._data
                if data is None:
                    continue
                self.get_status(refresh=True)
            except Exception as exc:  # 后台重测失败只记日志，不让服务死掉
                print("[status-server] 后台自动重测失败：%s" % exc, flush=True)
