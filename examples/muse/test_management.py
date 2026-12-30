"""Exercise the constrained management bridge entirely in memory."""
import sys
from pathlib import Path
import unittest
from unittest.mock import patch

sys.path.insert(0,str(Path(__file__).resolve().parents[2]/"internal/api"))
import muse_accounts as api

class Management(unittest.TestCase):
    def setUp(self):
        self.a=dict(id='a'*12,label='Muse-01',ok=True,enabled=True,video_24h_count=3,
                    quota=dict(weekly_used_pct=0,weekly_reset='Jan 06',checked_at=1798647283))
        self.data={'generation_queue':{'queue_timeout':3600},'accounts':[self.a]}
        self.tasks=[]
        self.writes=[]

    def request(self,method,path,body=None):
        if method=='GET':
            if path=='status':return self.data
            if path=='tasks?limit=500':return {'tasks':self.tasks}
        if method=='DELETE' and path=='accounts/'+self.a['id']:
            self.writes.append('remove')
            self.data['accounts']=[]
            return {'deleted':True}
        if method=='PATCH' and path=='accounts/'+self.a['id']:
            self.assertEqual(list(body),['enabled'])
            self.a.update(body)
            self.writes.append('resume' if self.a['enabled'] else 'pause')
            return self.a.copy()
        if method=='POST' and path=='accounts/'+self.a['id']+'/quota':
            self.writes.append('quota')
            self.a['quota']['weekly_used_pct']=80
            return {'found':True}
        raise AssertionError('Unexpected operation')

    def run_action(self,op):
        with patch.object(api,'api',self.request),patch.object(api,'capacity',return_value=2):
            return api.run(op)

    def test_list_does_not_refresh(self):
        self.data['accounts'].append(dict(id='other',label='unmanaged'))
        self.a['note']='diagnostic'
        result=self.run_action('list')
        self.assertFalse(self.writes)
        self.assertEqual(len(result['accounts']),1)
        self.assertNotIn('diagnostic',str(result))
        self.assertNotIn(self.a['id'],str(result))
        self.assertEqual(result['accounts'][0]['reset'],'2027-01-06')
        self.assertEqual(result['accounts'][0]['used'],0)
        self.a.pop('quota')
        self.assertIsNone(self.run_action('list')['accounts'][0]['used'])

    def test_balance(self):
        self.a['quota'].update(extra_left='1B tokens left',extra_used_pct=0)
        row=self.run_action('list')['accounts'][0]
        self.assertEqual((row['extraLeft'],row['extraUsed']),(10**9,0))
        self.assertEqual(api.extra_balance('0 tokens left'),0)
        self.assertEqual(api.extra_balance('1.5M tokens left'),1500000)
        self.assertEqual(api.extra_balance('剩余 12万'),120000)
        for value in ['unrelated text','1M arbitrary','1e+40',None,-1]:
            self.assertIsNone(api.extra_balance(value))

    def test_removal(self):
        rev=api.revision(self.a)
        with self.assertRaises(ValueError):self.run_action('remove Muse-01')
        with self.assertRaises(ValueError):self.run_action('remove Muse-01 '+'0'*16)
        self.tasks=[dict(status='processing',account=self.a['id'])]
        with self.assertRaises(RuntimeError):self.run_action('remove Muse-01 '+rev)
        self.assertFalse(self.writes)
        self.tasks=[]
        self.assertEqual(self.run_action('remove Muse-01 '+rev)['accounts'],[])
        self.assertEqual(self.writes,['pause','remove'])

    def test_actions(self):
        self.assertEqual(self.run_action('pause Muse-01')['accounts'][0]['state'],'paused')
        with self.assertRaises(RuntimeError):self.run_action('quota Muse-01')
        self.assertEqual(self.run_action('resume Muse-01')['accounts'][0]['state'],'ready')
        self.assertEqual(self.run_action('quota Muse-01')['accounts'][0]['used'],80)
        self.assertEqual(self.writes,['pause','resume','quota'])

    def test_expired_or_not_checked(self):
        for ok,state in [(False,'invalid'),(None,'pending')]:
            self.a.update(ok=ok)
            self.assertEqual(self.run_action('list')['accounts'][0]['state'],state)
            with self.assertRaises(RuntimeError):self.run_action('quota Muse-01')
        self.assertFalse(self.writes)

    def test_busy_and_cooling(self):
        self.tasks=[{'status':'processing','account':self.a['id']},{'status':'queued'}]
        result=self.run_action('list')
        self.assertEqual((result['running'],result['queued']),(1,1))
        self.assertEqual(result['accounts'][0]['state'],'busy')
        with self.assertRaises(RuntimeError):self.run_action('pause Muse-01')
        self.tasks=[]
        self.a.update(video_cooldown_until=2147483647,video_cooldown_reason='past 7 days')
        row=self.run_action('list')['accounts'][0]
        self.assertEqual((row['state'],row['reason']),('cooling','weekly'))
        with self.assertRaises(RuntimeError):self.run_action('quota Muse-01')
        self.assertFalse(self.writes)

    def test_allowlist_and_duplicates(self):
        for cmd in ('', 'quota Muse-00', 'resume Muse-100', 'remove Muse-01','list extra','pause Muse-01\n','quota Muse-05'):
            with self.assertRaises(ValueError): self.run_action(cmd)
        self.data['accounts'].append(self.a.copy())
        self.assertEqual(self.run_action('list')['accounts'][0]['state'],'duplicate')
        with self.assertRaises(ValueError):self.run_action('resume Muse-01')
        self.assertFalse(self.writes)

if __name__=='__main__':
    unittest.main()
