// The port belongs to one same-origin CPA frame. No credentials cross it.
export function acceptPanel(event, host) {
  return (
    host !== host.parent &&
    host.parent === host.top &&
    event.source === host.parent &&
    event.origin === host.location.origin &&
    event.data?.type === "cpa:muse-session:v1" &&
    event.ports.length === 1
  );
}

export function usePanel(port, onEnd) {
  const pending = new Map();
  let seq = 0,
    closed = false;
  const error = () => new Error("CPA 会话已结束，请重新登录 CPA。");
  function close() {
    if (closed) return;
    closed = true;
    for (const request of pending.values()) {
      clearTimeout(request.timer);
      request.reject(error());
    }
    pending.clear();
    port.close();
  }
  function end() {
    if (closed) return;
    close();
    onEnd();
  }
  port.onmessageerror = end;
  port.onmessage = ({ data }) => {
    if (data?.closed || data?.status === 401) return end();
    const request = pending.get(data?.id);
    if (!request) return;
    clearTimeout(request.timer);
    pending.delete(data.id);
    if (
      !Number.isInteger(data.status) ||
      data.status < 200 ||
      data.status > 599
    ) {
      request.reject(error());
      return end();
    }
    request.resolve(new Response(data.data ?? null, { status: data.status }));
  };
  function request(op, client, view, payload) {
    if (closed) return Promise.reject(error());
    const id = ++seq;
    const binary = payload instanceof Uint8Array;
    const body = binary ? payload.slice().buffer : JSON.stringify(payload);
    return new Promise((resolve, reject) => {
      const timer = setTimeout(
        () => {
          pending.delete(id);
          reject(new Error("CPA 响应超时，请先刷新确认操作结果。"));
        },
        op === "change" ? 123000 : 45000,
      );
      pending.set(id, { resolve, reject, timer });
      try {
        port.postMessage({ id, op, client, view, body }, binary ? [body] : []);
      } catch {
        end();
      }
    });
  }
  return { request, close };
}
