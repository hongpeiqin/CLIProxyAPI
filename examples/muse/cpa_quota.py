"""Event-driven quota updates. Keep failures independent of generation."""
import re
import threading
import time


class QuotaRefresh:
    def __init__(self, env, clock=time.time, timer=threading.Timer):
        self.env = env
        self.clock = clock
        self.timer = timer
        self.lock = threading.RLock()
        self.pending = {}
        self.blocked = {}
        self.worker = None
        self.idle = None

    def _arm(self, delay, fn):
        timer = self.timer(delay, fn)
        timer.daemon = True
        timer.start()
        return timer

    def _usable(self, acc):
        return bool(acc and re.fullmatch(r"Muse-(?:0[1-9]|[1-9][0-9])", acc.get("label") or "")
                    and acc.get("enabled", True) and acc.get("ok") is True
                    and (acc.get("video_cooldown_until") or 0) <= self.clock())

    def _read(self, acc):
        aid = acc["id"]
        try:
            engine = self.env["engine"]
            engine.start()
            q = engine.quota(acc["cookies"], acc.get("cookies_exp"), account_id=aid)
            n = q.get("weekly_used_pct")
            if not q.get("found") or type(n) not in (int, float) or not 0 <= n <= 100:
                raise ValueError()
            q["checked_at"] = int(self.clock())
            self.env["store"].update_account(aid, quota=q)
            with self.lock:
                self.blocked.pop(aid, None)
            return True
        except Exception:
            with self.lock:
                self.blocked[aid] = self.clock() + 300
            return False

    def before(self, aid):
        # The caller owns a generation slot and this account's lease already.
        try:
            acc = self.env["store"].get_account(aid)
            if not self._usable(acc):
                return
            with self.lock:
                if self.blocked.get(aid, 0) > self.clock():
                    return
            if self.clock() - ((acc.get("quota") or {}).get("checked_at") or 0) >= 1800:
                self._read(acc)
        except Exception:
            pass

    def after(self, aid):
        # A batch creates one trailing check per account, never one thread per job.
        try:
            with self.lock:
                self.pending[aid] = self.clock() + 8
                if self.worker is None:
                    self.worker = self._arm(8, self._drain)
        except Exception:
            pass

    def _drain(self):
        try:
            with self.lock:
                now = self.clock()
                due = [a for a, t in self.pending.items() if t <= now]
                if not due:
                    return
                aid = min(due, key=self.pending.get)
                when = self.pending[aid]
            slots = self.env["GEN_LOCK"]
            if not slots.acquire(blocking=False):
                return
            done = False
            try:
                with self.env["_account_operation"](aid) as acc:
                    if self._usable(acc) and self.blocked.get(aid, 0) <= self.clock():
                        self._read(acc)
                    done = True
            except Exception:
                # Concurrent maintenance or a removed account.
                done = not self.env["store"].get_account(aid) or self.clock() - when > 300
            finally:
                slots.release()
            with self.lock:
                if done and self.pending.get(aid) == when:
                    self.pending.pop(aid, None)
        finally:
            with self.lock:
                self.worker = self._arm(10, self._drain) if self.pending else None

    def on_release(self):
        # No periodic watcher. Only reap when every generation slot is free.
        try:
            with self.lock:
                if self.idle:
                    self.idle.cancel()
                self.idle = self._arm(120, self._reap)
        except Exception:
            pass

    def _reap(self):
        slots = self.env["GEN_LOCK"]
        # Serialize with the active count update without decrementing the semaphore.
        with slots._count_lock:
            if not slots._active_count:
                self.env["engine"].stop()
