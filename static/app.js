/* MuseBridge 状态页逻辑（第 9.2 步）：纯 JS，不引框架、不引新依赖。
   数据来源：/api/status（7 项探测）、/api/tools（工具表）、/api/activity（以后做）。 */
(function () {
  "use strict";

  var CHECKS = [
    ["1mcp", "1MCP"],
    ["tailscale", "Tailscale"],
    ["ssh", "SSH"],
    ["tasks", "计划任务"],
    ["watchdog", "看门狗"],
    ["muselink", "MuseLink"],
    ["pc", "PC 状态"]
  ];
  var HISTORY_KEY = "musebridge.status-history.v1";
  var HISTORY_MAX = 10;
  var REFRESH_SECONDS = 30;

  var summaryEl = document.getElementById("summary");
  var countdownEl = document.getElementById("countdown");
  var listEl = document.getElementById("checks-list");
  var retestBtn = document.getElementById("retest");
  var retestNote = document.getElementById("retest-note");
  var retestElapsed = document.getElementById("retest-elapsed");
  var histPrev = document.getElementById("hist-prev");
  var histNext = document.getElementById("hist-next");
  var histLatest = document.getElementById("hist-latest");
  var histLabel = document.getElementById("hist-label");
  var histView = document.getElementById("hist-view");
  var toolSearch = document.getElementById("tool-search");
  var toolGroup = document.getElementById("tool-group");
  var toolAllow = document.getElementById("tool-allow");
  var toolCount = document.getElementById("tool-count");
  var toolBody = document.querySelector("#tool-table tbody");

  var history = loadHistory();
  var histIndex = history.length - 1; // 当前在看的历史下标，-1 表示还没有
  var toolsData = null;
  var countdown = REFRESH_SECONDS;
  var retestTimer = null;

  function lampClass(item) {
    if (!item || item.status === "skip" || item.ok === null) return "lamp-gray";
    return item.ok ? "lamp-green" : "lamp-red";
  }
  function statusText(item) {
    if (!item || item.status === "skip" || item.ok === null) return "跳过";
    return item.ok ? "通" : "不通";
  }
  function fmtTime(iso) {
    if (!iso) return "未知";
    var d = new Date(iso);
    return isNaN(d.getTime()) ? iso : d.toLocaleString("zh-CN", { hour12: false });
  }
  function fmtSeconds(ms) {
    if (ms === undefined || ms === null) return "未知";
    return (ms / 1000).toFixed(1) + " 秒";
  }

  function renderChecks(data) {
    var checks = data.checks || {};
    var green = 0, red = 0, gray = 0;
    CHECKS.forEach(function (pair) {
      var item = checks[pair[0]];
      if (!item || item.status === "skip" || item.ok === null) gray++;
      else if (item.ok) green++;
      else red++;
    });
    summaryEl.textContent =
      "7 项里绿灯 " + green + " 个、红灯 " + red + " 个、灰灯 " + gray + " 个 · " +
      "全量耗时 " + fmtSeconds(data.probe_duration_ms) + " · " +
      "最近一次全量检查 " + fmtTime(data.checked_at) +
      (data.cache ? " · 缓存 " + data.cache.age_seconds + " 秒前（来源 " + data.cache.source + "）" : "");
    listEl.innerHTML = "";
    CHECKS.forEach(function (pair) {
      var key = pair[0], label = pair[1];
      var item = checks[key] || {};
      var card = document.createElement("article");
      card.className = "check";
      var head = document.createElement("button");
      head.type = "button";
      head.className = "check-head";
      head.setAttribute("aria-expanded", "false");
      head.innerHTML =
        '<span class="lamp ' + lampClass(item) + '"></span>' +
        '<span class="name"></span>' +
        '<span class="dur">' + fmtSeconds(item.duration_ms) + '</span>' +
        '<span>' + statusText(item) + ' ▸</span>';
      head.querySelector(".name").textContent = label;
      var detail = document.createElement("div");
      detail.className = "check-detail";
      detail.hidden = true;
      var d = document.createElement("p");
      d.textContent = item.detail || "没有详情";
      var t = document.createElement("p");
      t.innerHTML = '<span class="label">耗时：</span><span></span>　<span class="label">上次检查：</span><span></span>';
      t.querySelectorAll("span")[1].textContent = fmtSeconds(item.duration_ms);
      t.querySelectorAll("span")[3].textContent = fmtTime(item.checked_at);
      detail.appendChild(d);
      detail.appendChild(t);
      head.addEventListener("click", function () {
        var open = detail.hidden;
        detail.hidden = !open;
        head.setAttribute("aria-expanded", open ? "true" : "false");
      });
      card.appendChild(head);
      card.appendChild(detail);
      listEl.appendChild(card);
    });
  }

  function loadHistory() {
    try {
      var raw = localStorage.getItem(HISTORY_KEY);
      var arr = raw ? JSON.parse(raw) : [];
      return Array.isArray(arr) ? arr : [];
    } catch (e) { return []; }
  }
  function saveHistory() {
    try { localStorage.setItem(HISTORY_KEY, JSON.stringify(history)); } catch (e) { /* 存不下就算了 */ }
  }
  function pushHistory(data) {
    if (!data || !data.checked_at) return;
    if (history.length && history[history.length - 1].checked_at === data.checked_at) return;
    history.push({
      checked_at: data.checked_at,
      probe_duration_ms: data.probe_duration_ms,
      checks: data.checks
    });
    if (history.length > HISTORY_MAX) history = history.slice(-HISTORY_MAX);
    saveHistory();
    histIndex = history.length - 1;
  }
  function renderHistory() {
    if (!history.length) {
      histLabel.textContent = "还没有历史";
      histView.innerHTML = "<p>还没有历史，第一次刷新后这里会出现。</p>";
      return;
    }
    var snap = history[histIndex];
    var green = 0, red = 0, gray = 0;
    CHECKS.forEach(function (pair) {
      var item = (snap.checks || {})[pair[0]];
      if (!item || item.status === "skip" || item.ok === null) gray++;
      else if (item.ok) green++;
      else red++;
    });
    histLabel.textContent =
      "第 " + (histIndex + 1) + " / " + history.length + " 条 · " + fmtTime(snap.checked_at) +
      " · 绿 " + green + " 红 " + red + " 灰 " + gray +
      (histIndex === history.length - 1 ? "（最新）" : "");
    var html = "<p>全量耗时 " + fmtSeconds(snap.probe_duration_ms) + "，检查时间 " + fmtTime(snap.checked_at) + "。</p><ul>";
    CHECKS.forEach(function (pair) {
      var item = (snap.checks || {})[pair[0]] || {};
      html += '<li><span class="lamp ' + lampClass(item) + '" style="display:inline-block"></span> ' +
        pair[1] + "：" + statusText(item) + "</li>";
    });
    histView.innerHTML = html + "</ul>";
    histPrev.disabled = histIndex <= 0;
    histNext.disabled = histIndex >= history.length - 1;
  }
  histPrev.addEventListener("click", function () {
    if (histIndex > 0) { histIndex--; renderHistory(); }
  });
  histNext.addEventListener("click", function () {
    if (histIndex < history.length - 1) { histIndex++; renderHistory(); }
  });
  histLatest.addEventListener("click", function () {
    histIndex = history.length - 1;
    renderHistory();
  });

  function renderTools() {
    if (!toolsData) return;
    var q = (toolSearch.value || "").trim().toLowerCase();
    var g = toolGroup.value;
    var a = toolAllow.value;
    var shown = 0;
    var rows = "";
    toolsData.tools.forEach(function (t) {
      if (g && t.group !== g) return;
      if (a === "yes" && !t.allowlisted) return;
      if (a === "no" && t.allowlisted) return;
      if (q && (t.name + " " + (t.note || "")).toLowerCase().indexOf(q) === -1) return;
      shown++;
      rows += "<tr><td>" + esc(t.name) + "</td><td>" + esc(t.group) + "</td><td>" +
        esc(t.read_write) + "</td><td>" + (t.allowlisted ? "是" : "否") + "</td><td>" +
        esc(t.note || "") + "</td></tr>";
    });
    toolBody.innerHTML = rows || '<tr><td colspan="5">没有符合条件的工具，换个关键词试试。</td></tr>';
    toolCount.textContent =
      "共 " + toolsData.total + " 个工具，白名单 " + toolsData.allowlist_total +
      " 个，当前显示 " + shown + " 个。";
  }
  function esc(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }
  toolSearch.addEventListener("input", renderTools);
  toolGroup.addEventListener("change", renderTools);
  toolAllow.addEventListener("change", renderTools);

  function fetchStatus(refresh) {
    var url = "/api/status" + (refresh ? "?refresh=1" : "");
    return fetch(url).then(function (resp) {
      if (!resp.ok) throw new Error("HTTP " + resp.status);
      return resp.json();
    }).then(function (data) {
      renderChecks(data);
      pushHistory(data);
      renderHistory();
      if (data.cache && data.cache.probe_running) {
        summaryEl.textContent += "（另一路正在测，显示的是上次结果）";
      }
      return data;
    }).catch(function (err) {
      summaryEl.textContent = "取数据失败：" + err.message + "，30 秒后自动再试。";
    });
  }

  retestBtn.addEventListener("click", function () {
    retestBtn.disabled = true;
    retestNote.hidden = false;
    var elapsed = 0;
    retestElapsed.textContent = "0";
    retestTimer = setInterval(function () {
      elapsed++;
      retestElapsed.textContent = String(elapsed);
    }, 1000);
    fetchStatus(true).then(function () {
      clearInterval(retestTimer);
      retestNote.hidden = true;
      retestBtn.disabled = false;
      countdown = REFRESH_SECONDS; // 重测完重新算 30 秒
      countdownEl.textContent = String(countdown);
    });
  });

  setInterval(function () {
    countdown--;
    if (countdown <= 0) {
      countdown = REFRESH_SECONDS;
      fetchStatus(false);
    }
    countdownEl.textContent = String(countdown);
  }, 1000);

  fetch("/api/tools").then(function (resp) {
    if (!resp.ok) throw new Error("HTTP " + resp.status);
    return resp.json();
  }).then(function (data) {
    toolsData = data;
    Object.keys(data.groups || {}).sort().forEach(function (g) {
      var opt = document.createElement("option");
      opt.value = g;
      opt.textContent = g + "（" + data.groups[g] + "）";
      toolGroup.appendChild(opt);
    });
    renderTools();
  }).catch(function (err) {
    toolCount.textContent = "工具表取失败：" + err.message + "。";
  });

  fetch("/api/activity").then(function (resp) { return resp.json(); }).then(function (data) {
    if (data && data.status) {
      document.getElementById("activity-state").textContent =
        "接口 /api/activity 现在返回 " + data.status + "，以后接真实数据。";
    }
  }).catch(function () { /* 占位文字已经写好了，不用多说什么 */ });

  fetchStatus(false);
  renderHistory();
})();
