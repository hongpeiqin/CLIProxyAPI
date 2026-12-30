"""Produce an opt-in overlay for a reviewed Muse service, without editing the original."""
from pathlib import Path
import hashlib
import sys


def prepare(src):
    if hashlib.sha256(src).hexdigest()[:12] != "1c276caba300":
        raise ValueError("Review this upstream version first")
    body = src.decode()

    def insert(old, new):
        nonlocal body
        if body.count(old) != 1:
            raise ValueError("Unexpected upstream layout")
        body = body.replace(old, new)

    anchor = "GEN_LOCK = ConcurrencyLock(limit=CFG.max_concurrency)"
    insert(anchor, anchor + "\nfrom cpa_quota import QuotaRefresh\n_cpa_refresh = QuotaRefresh(globals())")
    insert("        self._sem.release()\n", "        self._sem.release()\n        _cpa_refresh.on_release()\n")
    insert("        await asyncio.to_thread(_warmup_browser_sync)", "        pass  # Start browsers only on demand.")
    insert("                engine.start()\n                remaining = deadline",
           '                engine.start()\n                before_read = time.monotonic()\n'
           '                _cpa_refresh.before(cur_acc["id"])\n'
           '                deadline += time.monotonic() - before_read\n                remaining = deadline')
    insert('                return res, cur_acc["id"]',
           '                _cpa_refresh.after(cur_acc["id"])\n                return res, cur_acc["id"]')
    insert('                    for chunk in engine.chat_stream(',
           '                    if cur_id:\n                        _cpa_refresh.before(cur_id)\n'
           '                    for chunk in engine.chat_stream(')
    insert('                        store.mark(cur_id, True, "")',
           '                        store.mark(cur_id, True, "")\n                        _cpa_refresh.after(cur_id)')
    return body


if __name__ == "__main__":
    Path(sys.argv[2]).write_text(prepare(Path(sys.argv[1]).read_bytes()))
