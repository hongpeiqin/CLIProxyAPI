import unittest
from contextlib import nullcontext
from unittest.mock import Mock
from types import SimpleNamespace
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parents[1]/"bridge"))
from cpa_quota import QuotaRefresh


class Refresh(unittest.TestCase):
    def setUp(self):
        self.now = 2000
        self.acc = dict(id='1', label='Muse-01', ok=True, enabled=True, cookies={}, quota={'checked_at': 1})
        self.slots, self.store, self.engine = Mock(), Mock(), Mock()
        self.store.get_account.return_value = self.acc
        self.engine.quota.return_value = {'found':True,'weekly_used_pct':0,'extra_used_pct':0}
        self.timers = []
        def timer(delay, callback):
            self.timers.append((delay,callback))
            return Mock()
        self.q = QuotaRefresh(dict(store=self.store,engine=self.engine,GEN_LOCK=self.slots,
            _account_operation=lambda aid:nullcontext(self.acc)),clock=lambda:self.now,timer=timer)

    def tick(self):
        delay, action = self.timers.pop(0)
        self.now += delay
        action()

    def test_first_after_idle(self):
        self.q.before('1')
        self.store.update_account.assert_called_once()
        self.acc['quota']['checked_at'] = self.now
        self.q.before('1')
        self.engine.quota.assert_called_once()

    def test_burst_and_no_free_slot(self):
        self.slots.acquire.side_effect = [False,True]
        for _ in range(10):
            self.q.after('1')
        self.assertEqual(len(self.timers),1)
        self.tick()
        self.engine.quota.assert_not_called()
        self.tick()
        self.engine.quota.assert_called_once()
        self.slots.release.assert_called_once()
        self.assertFalse(self.timers)

    def test_read_error_keeps_previous_balance(self):
        self.engine.quota.side_effect = TimeoutError()
        self.q.before('1')
        self.q.before('1')
        self.engine.quota.assert_called_once()
        self.store.update_account.assert_not_called()

    def test_no_work_for_cooling_or_paused(self):
        self.acc['video_cooldown_until'] = self.now+100
        self.q.before('1')
        self.q.after('1')
        self.tick()
        self.acc.update(enabled=False, video_cooldown_until=0)
        self.q.before('1')
        self.engine.quota.assert_not_called()

    def test_release_only_when_idle(self):
        self.slots._count_lock = nullcontext()
        for active in [1,0]:
            self.slots._active_count=active
            self.q.on_release()
            self.tick()
        self.engine.stop.assert_called_once()


if __name__ == '__main__':
    unittest.main()
