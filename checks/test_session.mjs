import { test } from "node:test";
import assert from "node:assert/strict";
import { once } from "node:events";
import { acceptPanel, usePanel } from "../web/session.js";
import { bindRemotePaste } from "../web/paste.js";

test("accepts only a port from the embedding CPA origin", () => {
  const parent = {};
  const origin = "https://console.example";
  const host = { parent, top: parent, location: { origin } };
  const ev = {
    source: parent,
    origin,
    data: { type: "cpa:muse-session:v1" },
    ports: [{}],
  };
  assert.ok(acceptPanel(ev, host));
  for (const changes of [
    { source: {} },
    { origin: "https://other.example" },
    { ports: [] },
    { data: {} },
  ]) {
    assert.equal(acceptPanel({ ...ev, ...changes }, host), false);
  }
  assert.equal(acceptPanel(ev, { ...host, top: {} }), false);
});

test("supports login display bytes, concurrent requests and session loss", async () => {
  const { port1, port2 } = new MessageChannel();
  let ended = 0;
  const session = usePanel(port1, () => ended++);
  try {
    const label = "1".repeat(32);
    let next = once(port2, "message");
    const list = session.request("list", label, "", {});
    const [first] = await next;
    assert.deepEqual(Object.keys(first).sort(), [
      "body",
      "client",
      "id",
      "op",
      "view",
    ]);
    assert.equal(first.body, "{}");
    next = once(port2, "message");
    const view = "000000.000000000";
    const bytes = new Uint8Array([9, 1, 2, 9]).subarray(1, 3);
    const write = session.request("write", label, view, bytes);
    const [second] = await next;
    assert.deepEqual([...new Uint8Array(second.body)], [1, 2]);
    assert.equal(bytes.length, 2);
    port2.postMessage({
      id: second.id,
      status: 200,
      data: new TextEncoder().encode("{}").buffer,
    });
    assert.equal((await write).status, 200);
    port2.postMessage({ id: first.id, status: 409 });
    assert.equal((await list).status, 409);
    const pending = session.request("read", label, view, new Uint8Array());
    port2.postMessage({ closed: true });
    await assert.rejects(pending, /会话已结束/);
    assert.equal(ended, 1);
    await assert.rejects(session.request("list", label, "", {}), /会话已结束/);
  } finally {
    session.close();
    port2.close();
  }
});

import { readFileSync } from "node:fs";
test("only the CPA session can open the account UI and every referenced control exists", () => {
  const html = readFileSync(
    new URL("../web/index.html", import.meta.url),
    "utf8",
  );
  const app = readFileSync(new URL("../web/app.js", import.meta.url), "utf8");
  assert.doesNotMatch(html, /<form|<input|手动连接/);
  assert.match(html, /<textarea\s+id="pasteTarget"/);
  assert.doesNotMatch(app, /standalone\(|Authorization:|fetch\(/);
  assert.match(app, /location\.replace\(panelPage\)/);
  assert.match(app, /dataset\.panelHold/);
  for (const [, id] of app.matchAll(/\$\("(\w+)"\)/g)) {
    assert.ok(html.includes('id="' + id + '"'), id);
  }
});

// Simulate the two event targets without touching the host clipboard.
function pasteFixture(t) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  function element() {
    const listeners = new Map();
    return {
      value: "",
      textContent: "",
      focused: false,
      focus() {
        this.focused = true;
      },
      addEventListener(type, cb, opts) {
        assert.equal(opts.capture, true);
        listeners.set(type, cb);
        opts.signal.addEventListener("abort", () => listeners.delete(type));
      },
      dispatch(type, patch) {
        const ev = {
          type,
          isTrusted: true,
          preventDefault() {
            this.prevented = true;
          },
          stopPropagation() {
            this.stopped = true;
          },
          ...patch,
        };
        listeners.get(type)?.(ev);
        return ev;
      },
    };
  }
  const screen = element(),
    field = element(),
    status = element();
  const events = [];
  const view = {
    focus() {
      events.push("focus");
    },
    sendKey(_sym, code, down) {
      events.push([code, down]);
    },
    clipboardPasteFrom(text) {
      events.push(["clip", text]);
    },
  };
  let active = true;
  const detach = bindRemotePaste({
    screen,
    field,
    status,
    view,
    ready: () => active,
  });
  t.after(detach);
  const paste = (target, text) =>
    target.dispatch("paste", {
      clipboardData: {
        getData(type) {
          assert.equal(type, "text/plain");
          return text;
        },
      },
    });
  return {
    screen,
    field,
    status,
    events,
    paste,
    detach,
    suspend: () => {
      active = false;
    },
  };
}

test("Command-V reaches native paste without sending Alt-V to noVNC", (t) => {
  const { screen, field, events, paste, status } = pasteFixture(t);
  for (const code of ["MetaLeft", "MetaRight", "KeyV"]) {
    const ev = screen.dispatch("keydown", {
      code,
      metaKey: true,
      key: code === "KeyV" ? "v" : "Meta",
    });
    assert.ok(ev.stopped);
    assert.ok(!ev.prevented);
  }
  assert.ok(field.focused);
  assert.equal(events.length, 0);
  assert.ok(!screen.dispatch("keydown", { code: "KeyV", key: "v" }).stopped);
  assert.ok(paste(field, "local demo").prevented);
  assert.equal(field.value, "");
  t.mock.timers.tick(160);
  assert.deepEqual(events, [
    "focus",
    ["clip", "local demo"],
    ["ControlLeft", true],
    ["KeyV", undefined],
    ["ControlLeft", false],
  ]);
  assert.ok(!status.textContent.includes("local demo"));
  t.mock.timers.tick(1600);
  assert.deepEqual(events.at(-1), ["clip", ""]);
});

test("closing a sign-in window cancels its delayed keys and later events", (t) => {
  const { screen, field, events, paste, detach } = pasteFixture(t);
  paste(screen, "first");
  paste(field, "overlap");
  detach();
  paste(field, "closed");
  t.mock.timers.tick(2000);
  assert.ok(field.disabled);
  assert.deepEqual(events, ["focus", ["clip", "first"], ["clip", ""]]);
});

test("only explicit, bounded plain-text paste is sent while connected", (t) => {
  const { screen, field, events, paste, suspend } = pasteFixture(t);
  field.dispatch("paste", {
    isTrusted: false,
    clipboardData: {
      getData() {
        assert.fail();
      },
    },
  });
  assert.ok(field.dispatch("beforeinput", {}).prevented);
  field.value = "discard me";
  field.dispatch("input", {});
  assert.equal(field.value, "");
  paste(field, "");
  paste(screen, "a".repeat(4097));
  assert.equal(events.length, 0);
  paste(field, "demo");
  suspend();
  paste(screen, "later");
  t.mock.timers.tick(1800);
  assert.deepEqual(events, ["focus", ["clip", "demo"], ["clip", ""]]);
});

test("a second paste replaces the previous cleanup timer", (t) => {
  const { screen, field, events, paste } = pasteFixture(t);
  paste(screen, "a");
  t.mock.timers.tick(1450);
  paste(field, "b");
  t.mock.timers.tick(100);
  assert.deepEqual(events.at(-1), ["clip", "b"]);
  t.mock.timers.tick(1500);
  assert.equal(events.filter((e) => e[0] === "KeyV").length, 2);
  assert.equal(events.filter((e) => e[0] === "clip" && !e[1]).length, 1);
});
