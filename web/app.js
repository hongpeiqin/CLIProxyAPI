import { acceptPanel, usePanel } from "./session.js";
import { DisplayChannel } from "./channel.js";
const $ = (id) => document.getElementById(id);
const path = "/v0/management/plugins/muse-pool/";
const fresh = () =>
  Array.from(crypto.getRandomValues(new Uint8Array(16)), (x) =>
    x.toString(16).padStart(2, "0"),
  ).join("");
let client = fresh(),
  access = "",
  session,
  fallback,
  pool,
  busy = false,
  active = "",
  timer,
  idle,
  view,
  channel,
  revision = 0,
  current,
  refreshCount = 0;
let rooms = {},
  jobs = {},
  available = false,
  generation = 0;
const messages = {
  duplicate: "编号重复，请先核对账号。",
  busy: "正在验证，请稍后重试。",
  inUse: "此窗口正在其他页面登录。",
  full: "登录窗口已满，请先完成或取消一个。",
  login: "请先登录，看到聊天页后再确认授权。",
  offline: "暂时连不上登录服务，请重试。",
  closed: "窗口已关闭，请重新登录。",
  failed: "操作未完成，请先刷新列表确认。",
};
const states = {
  ready: "可用",
  busy: "生成中",
  cooling: "冷却中",
  paused: "已暂停",
  invalid: "需重登",
  pending: "待验证",
  duplicate: "编号重复",
};
const stamp = (t) =>
  t
    ? new Date(t * 1000).toLocaleString("zh-CN", {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
      })
    : "—";
const balance = (n) =>
  n == null
    ? "—"
    : new Intl.NumberFormat("zh-CN", {
        notation: "compact",
        maximumFractionDigits: 2,
      }).format(n);
const el = (tag, text, cls) => {
  const x = document.createElement(tag);
  if (text != null) x.textContent = text;
  if (cls) x.className = cls;
  return x;
};
const notice = (text) => {
  $("notice").textContent = text;
  $("notice").hidden = !text;
};
const pending = (name) => ["waiting", "checking"].includes(jobs[name]);
const openRoom = (name) => ["starting", "ready"].includes(rooms[name]);
function report(text) {
  if ($("login").open) $("hint").textContent = text;
  else notice(text);
}
function touch() {
  clearTimeout(idle);
  if (access)
    idle = setTimeout(
      () => lock("页面闲置超过 30 分钟，请重新连接。"),
      1800000,
    );
}
for (const name of ["pointerdown", "keydown"])
  document.addEventListener(name, touch, true);
function lock(text = "") {
  clearTimeout(fallback);
  const embedded = !!session;
  generation++;
  closeView();
  session?.close();
  session = null;
  access = "";
  client = fresh();
  clearTimeout(timer);
  clearTimeout(idle);
  pool = null;
  current = null;
  rooms = {};
  jobs = {};
  busy = false;
  available = false;
  for (const id of ["login", "remove"]) $(id).close();
  for (const id of ["rows", "summary", "screen"]) $(id).replaceChildren();
  $("bar").hidden = $("console").hidden = true;
  $("gate").hidden = embedded;
  $("pending").hidden = !embedded;
  if (embedded) {
    $("progress").textContent = "请在 CPA 重新登录后打开 Muse。";
    $("retry").hidden = false;
    $("legacy").hidden = true;
  }
  $("accessInput").value = "";
  $("unlock").disabled = false;
  $("stamp").textContent = "CPA 管理插件";
  $("work").textContent = "";
  notice(text);
}
window.addEventListener("pagehide", () => lock());
async function standalone(op, data, display) {
  const raw = data instanceof Uint8Array;
  const headers = {
    "Content-Type": raw ? "application/octet-stream" : "application/json",
    Authorization: "Bearer " + access,
    "X-Muse-Window": client,
  };
  if (display) headers["X-Muse-View"] = display;
  return fetch(path + op, {
    method: "POST",
    redirect: "error",
    credentials: "omit",
    cache: "no-store",
    headers,
    body: raw ? data : JSON.stringify(data),
    signal: AbortSignal.timeout(op === "change" ? 119000 : 40000),
  });
}
async function call(op, data = {}, display = "") {
  if (!session && !access) throw Error("请先连接 CPA。");
  const epoch = generation;
  const res = session
    ? await session.request(op, client, display, data)
    : await standalone(op, data, display);
  if (epoch !== generation) throw Error("页面已锁定。");
  if (res.status === 401) {
    lock("管理验证未通过，请检查后再试。");
    throw Error("管理验证未通过，请检查后再试。");
  }
  if (!res.ok)
    throw Error(
      {
        403: "CPA 拒绝访问，请检查访问权限。",
        404: "未找到服务，请确认已经启用插件。",
        409: "账号状态有变化或正在使用，请先刷新。",
        410: "登录画面已断开。",
        428: "登录窗口已过期，请重试。",
        502: "暂时无法连接登录窗口，请稍后重试。",
        503: "暂时无法读取本机号池。",
      }[res.status] || messages.failed,
    );
  const result = await (op === "read" ? res.arrayBuffer() : res.json());
  if (epoch !== generation) throw Error("页面已锁定。");
  return result;
}
function actionButton(text, callback, disabled, cls) {
  const b = el("button", text, cls);
  b.type = "button";
  b.disabled = disabled || busy;
  b.onclick = () => operate(callback);
  return b;
}
function metric(k, v, s) {
  const box = el("div");
  box.append(el("span", k, "meta"), el("strong", v), el("small", s));
  return box;
}
function render() {
  if (!pool) return;
  const accounts = pool.accounts;
  const eligible = accounts.filter(
    (a) => a.enabled && a.verified && a.state !== "duplicate",
  );
  const weekly = eligible.filter((a) => a.used != null);
  const extra = eligible.filter((a) => a.extraLeft != null);
  const pct = weekly.length
    ? Math.round(
        (weekly.reduce((sum, a) => sum + 100 - a.used, 0) / weekly.length) * 10,
      ) /
        10 +
      "%"
    : "—";
  const sum = extra.length
    ? balance(extra.reduce((n, a) => n + a.extraLeft, 0)) + " tokens"
    : "—";
  const count = (x) =>
    "已读 " + x.length + " / " + eligible.length + " 个有效账号";
  $("stamp").textContent =
    location.hostname + " · " + stamp(pool.asOf) + " 更新";
  $("add").disabled = busy || !available;
  $("refresh").disabled = busy;
  $("summary").replaceChildren(
    metric(
      "可调度 / 总数",
      accounts.filter((a) => a.state === "ready").length +
        " / " +
        accounts.length,
      "冷却中 " + accounts.filter((a) => a.state === "cooling").length + " 个",
    ),
    metric(
      "执行中 / 上限",
      pool.running + " / " + (pool.capacity || "—"),
      "排队 " + pool.queued + " 个",
    ),
    metric("平均周剩余", pct, count(weekly)),
    metric("额外余额合计", sum, count(extra)),
  );
  $("work").textContent =
    "近 24 小时成片 " + accounts.reduce((n, a) => n + a.day, 0) + " 条";
  const rows = $("rows");
  rows.replaceChildren();
  if (!accounts.length)
    rows.append(el("p", "暂无专用账号。点「添加账号」开始登录。"));
  for (const a of accounts) {
    const row = el("article"),
      name = a.label;
    const disabled =
      a.state === "busy" ||
      a.state === "duplicate" ||
      pending(name) ||
      rooms[name] === "inUse";
    const title = el("div");
    title.append(
      el("strong", name),
      el(
        "span",
        pending(name) ? "验证中" : states[a.state] || "状态未知",
        "pill " + a.state,
      ),
    );
    const week = el("div");
    week.append(
      el("span", "本周已用 " + (a.used == null ? "—" : a.used + "%")),
    );
    if (a.used != null) {
      const bar = el("progress");
      bar.max = 100;
      bar.value = a.used;
      bar.setAttribute("aria-label", name + " 周用量");
      week.append(bar);
    }
    week.append(el("small", a.reset ? "重置 " + a.reset : "重置时间未知"));
    const ex = el("div");
    ex.append(
      el("span", "额外剩余 " + balance(a.extraLeft)),
      el("small", "读取于 " + stamp(a.checked)),
    );
    const usage = el("div");
    usage.append(
      el("span", "24 小时 " + a.day + " 条"),
      el("small", a.until ? "冷却至 " + stamp(a.until) : "无冷却"),
    );
    const actions = el("div", null, "actions");
    actions.append(
      actionButton(
        "查额度",
        () => change(a, "quota"),
        disabled || !!a.until || !a.enabled || !a.verified,
      ),
      actionButton(
        a.enabled ? "暂停" : "恢复",
        () => change(a, a.enabled ? "pause" : "resume"),
        disabled || (!a.enabled && !a.verified),
      ),
      actionButton(
        openRoom(name) ? "继续登录" : "重登",
        () => begin(name),
        disabled || !available,
      ),
      actionButton(
        "移除",
        () => ask(a),
        disabled || openRoom(name) || !a.revision,
        "remove",
      ),
    );
    row.append(title, week, ex, usage, actions);
    rows.append(row);
  }
  for (const name of Object.keys(rooms)) {
    if (!openRoom(name) || accounts.some((a) => a.label === name)) continue;
    rows.prepend(actionButton("继续登录 " + name, () => begin(name), false));
  }
}
async function status() {
  const state = await call("window", { op: "status" });
  rooms = state.rooms || {};
  jobs = state.jobs || {};
  available = !!state.online;
  if (!available) throw Error(messages.offline);
}
function schedule() {
  clearTimeout(timer);
  if ((!session && !access) || !pool) return;
  const verifying = Object.keys(jobs).some(pending);
  if (
    !verifying &&
    !pool.accounts.length &&
    !Object.keys(rooms).length &&
    !refreshCount
  )
    return;
  const ms =
    verifying || refreshCount
      ? 2200
      : pool.running || pool.queued
        ? 15000
        : 45000;
  timer = setTimeout(() => {
    if (document.hidden || $("login").open || $("remove").open || busy) {
      schedule();
      return;
    }
    operate(() =>
      refresh(
        verifying ||
          refreshCount > 0 ||
          !available ||
          Object.keys(rooms).length > 0,
      ),
    );
  }, ms);
}
async function refresh(withRooms = true) {
  const next = await call("list");
  pool = next;
  if (withRooms) {
    try {
      await status();
    } catch {
      available = false;
      notice("账号列表已加载，登录服务暂时不可用。");
    }
    if (refreshCount) refreshCount--;
  }
  if (!pool) return;
  $("pending").hidden = true;
  $("lock").hidden = !!session;
  $("gate").hidden = true;
  $("console").hidden = $("bar").hidden = false;
}
async function operate(fn) {
  if (busy) return;
  const epoch = generation;
  busy = true;
  clearTimeout(timer);
  $("unlock").disabled = true;
  notice("");
  $("hint").textContent = "";
  for (const id of ["cancel", "confirm", "again", "home", "confirmRemove"])
    $(id).disabled = true;
  render();
  try {
    await fn();
  } catch (e) {
    if (epoch === generation) report(e.message || messages.failed);
  } finally {
    if (epoch === generation) {
      busy = false;
      $("unlock").disabled = false;
      for (const id of ["cancel", "again", "home", "confirmRemove"])
        $(id).disabled = false;
      $("confirm").disabled = !view || !$("waiting").hidden;
      render();
      schedule();
    }
  }
}
async function change(a, op) {
  const body = { op, name: a.label };
  if (op === "remove")
    Object.assign(body, { confirm: a.label, revision: a.revision });
  pool = await call("change", body);
}
function ask(a) {
  current = a;
  $("removeName").textContent = "从号池移除 " + a.label + "？";
  $("remove").showModal();
  $("keep").focus();
}
$("keep").onclick = () => $("remove").close();
$("confirmRemove").onclick = () =>
  operate(async () => {
    const a = current;
    current = null;
    $("remove").close();
    if (a) await change(a, "remove");
  });
function closeView() {
  revision++;
  if (view) {
    view.disconnect();
    view = null;
  }
  if (channel) {
    channel.close();
    channel = null;
  }
  $("screen").replaceChildren();
  $("confirm").disabled = true;
}
function hide() {
  closeView();
  $("login").close();
}
function cover(text) {
  $("waiting").textContent = text;
  $("waiting").hidden = !text;
  $("confirm").disabled = !!text || busy;
}
async function attach() {
  closeView();
  const tick = revision;
  cover("正在连接登录画面…");
  const { default: RFB } = await import("./novnc/core/rfb.js");
  if (tick !== revision) return;
  const result = await call("attach", { name: active });
  if (tick !== revision) {
    await call("detach", new Uint8Array(), result.view);
    return;
  }
  channel = new DisplayChannel(call, result.view);
  view = new RFB($("screen"), channel);
  view.scaleViewport = true;
  view.resizeSession = false;
  view.focusOnClick = true;
  view.addEventListener("connect", () => {
    if (tick === revision) {
      cover("");
      view.focus();
    }
  });
  view.addEventListener("disconnect", () => {
    if (tick === revision) cover("连接已断开，点「重新连接」恢复画面。");
  });
}
async function windowAction(op) {
  const response = await call("window", { op, name: active });
  if (!response.ok) throw Error(messages[response.reason] || messages.failed);
}
async function begin(name) {
  await status();
  if (!name) {
    const labels = new Set([
      ...pool.accounts.map((a) => a.label),
      ...Object.keys(rooms),
    ]);
    name = Array.from(
      { length: 99 },
      (_, i) => "Muse-" + String(i + 1).padStart(2, "0"),
    ).find((x) => !labels.has(x));
    if (!name) throw Error("没有空闲编号。");
  }
  active = name;
  $("loginName").textContent = name + " · 登录 Muse";
  if (!$("login").open) $("login").showModal();
  cover("正在启动独立浏览器…");
  const tick = revision;
  if (!openRoom(name)) await windowAction("start");
  for (let i = 0; i < 45; i++) {
    if (tick !== revision) return;
    await status();
    if (rooms[name] === "ready") {
      await attach();
      return;
    }
    if (rooms[name] !== "starting") break;
    await new Promise((r) => setTimeout(r, 1000));
  }
  throw Error("窗口暂未就绪，请重新连接。");
}
$("hide").onclick = hide;
$("login").oncancel = (e) => {
  e.preventDefault();
  hide();
};
$("again").onclick = () => operate(() => begin(active));
$("cancel").onclick = () =>
  operate(async () => {
    await status();
    if (rooms[active] && rooms[active] !== "inUse")
      await windowAction("cancel");
    hide();
    await refresh();
  });
$("confirm").onclick = () =>
  operate(async () => {
    await windowAction("confirm");
    hide();
    refreshCount = 5;
    await refresh();
    notice("授权已提交，验证通过后将显示为可用。");
  });
$("home").onclick = () => operate(() => windowAction("home"));
const panelPage = "/management.html#/plugin-pages/muse-pool/0";
function reconnect() {
  if (session) {
    $("retry").hidden = true;
    $("progress").textContent = "正在读取账号…";
    operate(() => refresh()).then(() => {
      if (!pool && session) {
        $("progress").textContent = "暂时无法读取号池。";
        $("retry").hidden = false;
      }
    });
  } else {
    window.parent.location.reload();
  }
}
$("retry").onclick = reconnect;
$("legacy").onclick = () => {
  if (session) return;
  $("pending").hidden = true;
  $("gate").hidden = false;
  $("accessInput").focus();
};
if (window.parent === window) {
  location.replace(panelPage);
} else {
  fallback = setTimeout(() => {
    if (session || access) return;
    $("progress").textContent = "还没收到 CPA 登录状态。请刷新面板后重试。";
    $("retry").textContent = "刷新 CPA";
    $("retry").hidden = false;
    $("legacy").hidden = false;
  }, 3000);
  window.addEventListener("message", (event) => {
    if (!acceptPanel(event, window) || session || access) return;
    clearTimeout(fallback);
    $("accessInput").value = "";
    $("gate").hidden = true;
    $("legacy").hidden = true;
    $("pending").hidden = false;
    $("retry").textContent = "重新连接";
    session = usePanel(event.ports[0], () => lock("CPA 登录已失效。"));
    reconnect();
  });
}
$("access").onsubmit = (e) => {
  e.preventDefault();
  if (busy || session || $("gate").hidden) return;
  access = $("accessInput").value.trim();
  $("accessInput").value = "";
  if (!access) {
    notice("请填写 CPA 管理凭据。");
    return;
  }
  touch();
  operate(() => refresh());
};
$("lock").onclick = () => lock();
$("refresh").onclick = () => operate(() => refresh());
$("add").onclick = () => operate(() => begin());
document.addEventListener("visibilitychange", () => {
  if (!document.hidden && pool && !$("login").open && !$("remove").open)
    operate(() => refresh());
});
document.addEventListener(
  "paste",
  (e) => {
    if (!view || !$("login").open || $("confirm").disabled) return;
    const text = e.clipboardData?.getData("text/plain");
    if (!text || text.length > 4096) return;
    e.preventDefault();
    const v = view;
    v.clipboardPasteFrom(text);
    setTimeout(() => {
      if (v === view) {
        v.sendKey(0xffe3, "ControlLeft", true);
        v.sendKey(0x76, "KeyV");
        v.sendKey(0xffe3, "ControlLeft", false);
      }
    }, 140);
    setTimeout(() => {
      if (v === view) v.clipboardPasteFrom("");
    }, 1500);
  },
  true,
);
