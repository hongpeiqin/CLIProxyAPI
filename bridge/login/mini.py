"""Run on the pool host only. All requests stay on loopback."""
import http.client
import os
import json
import re
import sys
from pathlib import Path


def call(method, url, data=None):
    env = Path(os.environ.get("MUSE_POOL_DIR", Path.home()/".config/muse2api")) / "service.env"
    value = next(line.split('=', 1)[1].strip() for line in env.read_text().splitlines()
                 if line.startswith('MUSE2API_KEY='))
    if not value:
        raise ValueError()
    conn = http.client.HTTPConnection("127.0.0.1", int(os.environ.get("MUSE_POOL_PORT", "18610")), timeout=100)
    try:
        body = json.dumps(data).encode() if data is not None else None
        conn.request(method, '/admin/accounts' + url, body, {
            'Content-Type': 'application/json', 'Authorization': 'Bearer ' + value})
        res = conn.getresponse()
        if res.status != 200:
            raise ValueError()
        return json.load(res)
    finally:
        conn.close()


def main():
    req = json.load(sys.stdin.buffer)
    accounts = {}
    for account in call('GET', '')['accounts']:
        name = account.get('label', '')
        if re.fullmatch(r'Muse-(?:0[1-9]|[1-9]\d)', name):
            accounts.setdefault(name, []).append(account)
    if req['action'] == 'list':
        result, details = {}, {}
        def number(value):
            return int(value) if type(value) in (int,float) and 0 < value < 10**11 else None
        for name, records in accounts.items():
            a = records[0]
            quota = a.get('quota') or {}
            used = quota.get('weekly_used_pct')
            good_pct = type(used) in (float, int) and 0 <= used <= 100
            details[name] = {
                'left':round(100-used,1) if good_pct else None,
                'checked':number(quota.get('checked_at')),
                'used':number(a.get('use_count')) or 0,
                'last':number(a.get('last_used')),
                'videoWait':number(a.get('video_cooldown_until')),
                'verified':a.get('ok') is True,
                'enabled':bool(a.get('enabled'))
            }
            result[name] = ('duplicate' if len(records) > 1 else
                            'invalid' if a.get('ok') is False else
                            'paused' if not a.get('enabled') and a.get('ok') is True else
                            'valid' if a.get('ok') is True else 'saved')
        return {'ok': True, 'accounts': result, 'details': details}
    name = req['name']
    if not re.fullmatch(r'Muse-(?:0[1-9]|[1-9]\d)', name):
        raise ValueError()
    records = accounts.get(name, [])
    if len(records) > 1:
        return {'ok': False, 'reason': 'duplicate'}
    if records:
        aid = records[0]['id']
        if not re.fullmatch('[a-f0-9]{12}', aid):
            raise ValueError()
    if req['action'] in ('pause','resume') and records:
        active = req['action']=='resume'
        if active and records[0].get('ok') is not True:
            return {'ok':False,'reason':'unverified'}
        updated=call('PATCH','/'+aid,{'enabled':active})
        return {'ok':updated.get('enabled') is active}
    if req['action'] in ('test','verifyNew') and records:
        good = call('POST','/'+aid+'/test').get('ok') is True
        if good and req['action']=='verifyNew':
            call('PATCH','/'+aid,{'enabled':True})
        if not good and records[0].get('enabled'):
            current = next(a for a in call('GET','')['accounts'] if a['id']==aid)
            if current.get('ok') is False:
                call('PATCH','/'+aid,{'enabled':False})
        return {'ok':good}
    if req['action'] == 'authorize':
        payload = req['data']
        if payload['label'] != name or set(payload) != {'label', 'cookies', 'expires'}:
            raise ValueError()
        if records:
            if records[0].get('enabled'):
                call('PATCH','/'+aid,{'enabled':False})
            return {'ok': call('POST', '/' + aid + '/cookies', payload).get('ok') is True}
        added = call('POST', '', payload)
        if added.get('count') != 1 or added.get('essential_missing'):
            return {'ok':False}
        aid=added['added'][0]['id']
        if not re.fullmatch('[a-f0-9]{12}',aid):
            raise ValueError()
        call('PATCH','/'+aid,{'enabled':False})
        return {'ok':True}
    raise ValueError()


if __name__ == '__main__':
    try:
        print(json.dumps(main()))
    except Exception:
        print('{"ok":false,"reason":"offline"}')
