// The sign-in window is a remote desktop. Let the host browser perform a
// native paste before noVNC translates Command into the remote Alt key.
export function bindRemotePaste({ screen, field, status, view, ready }) {
  const controller = new AbortController();
  const capture = { capture: true, signal: controller.signal };
  let sendTimer, clearTimer, noticeTimer;
  field.disabled = false;

  function notice(message) {
    clearTimeout(noticeTimer);
    status.textContent = message;
    noticeTimer = setTimeout(() => {
      status.textContent = "";
    }, 3500);
  }

  function shortcut(event) {
    if (event.key !== "Meta" && !event.metaKey) return;
    // Keep Command shortcuts local, including both halves of the modifier.
    event.stopPropagation();
    if (
      event.type !== "keydown" ||
      !event.metaKey ||
      event.ctrlKey ||
      event.altKey ||
      (event.code !== "KeyV" && event.key?.toLowerCase() !== "v")
    )
      return;
    if (!ready() || event.repeat) {
      event.preventDefault();
      return;
    }
    // Do not preventDefault here. Chrome must dispatch a trusted paste event.
    field.focus({ preventScroll: true });
  }

  function paste(event) {
    event.preventDefault();
    event.stopPropagation();
    field.value = "";
    if (!event.isTrusted || !ready()) return;
    if (sendTimer) return notice("正在粘贴，请稍候。");
    const text = event.clipboardData?.getData("text/plain");
    if (!text) return notice("请先复制纯文本。");
    if (text.length > 4096) return notice("一次最多粘贴 4096 个字符。");
    clearTimeout(clearTimer);
    view.focus({ preventScroll: true });
    view.clipboardPasteFrom(text);
    // Give x11vnc time to own the X selection. Never submit the form.
    sendTimer = setTimeout(() => {
      sendTimer = null;
      if (!ready()) return;
      view.sendKey(0xffe3, "ControlLeft", true);
      view.sendKey(0x76, "KeyV");
      view.sendKey(0xffe3, "ControlLeft", false);
      notice("已发送，请核对登录框。");
    }, 140);
    clearTimer = setTimeout(() => {
      clearTimer = null;
      view.clipboardPasteFrom("");
    }, 1500);
  }

  screen.addEventListener("keydown", shortcut, capture);
  screen.addEventListener("keyup", shortcut, capture);
  screen.addEventListener("paste", paste, capture);
  field.addEventListener("paste", paste, capture);
  // The fallback is a paste target only. Never retain a local draft.
  field.addEventListener("beforeinput", (e) => e.preventDefault(), capture);
  field.addEventListener("drop", (e) => e.preventDefault(), capture);
  field.addEventListener(
    "input",
    () => {
      field.value = "";
    },
    capture,
  );

  return () => {
    controller.abort();
    clearTimeout(sendTimer);
    clearTimeout(clearTimer);
    clearTimeout(noticeTimer);
    if (clearTimer) view.clipboardPasteFrom("");
    field.disabled = true;
    field.value = "";
    status.textContent = "";
  };
}
