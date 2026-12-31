import { test } from "node:test";
import assert from "node:assert/strict";
import { once } from "node:events";
import { acceptPanel, usePanel } from "../web/session.js";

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
  assert.doesNotMatch(app, /standalone\(|Authorization:|fetch\(/);
  assert.match(app, /location\.replace\(panelPage\)/);
  assert.match(app, /dataset\.panelHold/);
  for (const [, id] of app.matchAll(/\$\("(\w+)"\)/g)) {
    assert.ok(html.includes('id="' + id + '"'), id);
  }
});
