"""Fixed allow-list for the CPA console. Do not expose the upstream responses."""
import datetime as dt
import http.client
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

LABEL = re.compile(r"Muse-(0[1-9]|[1-9][0-9])")
ROOT = Path(os.environ.get("MUSE_POOL_DIR", Path.home() / ".config/muse2api"))
CONTAINER = os.environ.get("MUSE_POOL_CONTAINER", "muse2api")
PORT = int(os.environ.get("MUSE_POOL_PORT", "18610"))
UTC8 = dt.timezone(dt.timedelta(hours=8))


def api(method, path, body=None):
    value = next(s.partition('=')[2].strip() for s in (ROOT/'service.env').read_text().splitlines()
                 if s.startswith('MUSE2API_KEY='))
    c = http.client.HTTPConnection("127.0.0.1", PORT)
    try:
        c.request(method, "/admin/"+path, json.dumps(body) if body is not None else None,
                  {"Authorization":"Bearer "+value,"Content-Type":"application/json"})
        response = c.getresponse()
        if response.status!=200:
            raise RuntimeError()
        return json.load(response)
    finally:
        c.close()


def capacity():
    n = os.environ.get('MUSE_LOCAL_SLOTS','')
    if n.isdigit() and 0 < int(n) <= 128:
        return int(n)
    env = dict(os.environ, PATH="/opt/homebrew/bin:/usr/local/bin:"+str(Path.home()/".docker/bin")+
               ":/Applications/Docker.app/Contents/Resources/bin:/usr/bin:/bin")
    try:
        result = subprocess.run(["docker","exec",CONTAINER,"printenv","MUSE2API_CONCURRENCY"],
                                env=env,capture_output=True,text=True,timeout=8)
    except (OSError,subprocess.TimeoutExpired):
        return 0
    s = result.stdout.strip()
    return int(s) if s.isdigit() and 0<int(s)<10000 else 0


def count(v):
    return int(v) if type(v) in (int,float) and 0 < v < 10**11 else 0


def reset_day(text,stamp):
    if not text or not isinstance(text,str):
        return ''
    text=text.strip().rstrip('.')
    for fmt in ("%b %d, %Y","%B %d, %Y","%b %d","%B %d","%Y-%m-%d","%Y/%m/%d","%m-%d","%m/%d"):
        try:
            date=dt.datetime.strptime(text,fmt).date()
            if "%Y" not in fmt:
                if not stamp:
                    return ''
                seen=dt.datetime.fromtimestamp(stamp,UTC8).date()
                date=date.replace(year=seen.year)
                if (seen-date).days>180:
                    date=date.replace(year=seen.year+1)
            return date.isoformat()
        except (ValueError,OverflowError):
            continue
    return ''


def cooled(reason):
    text=(reason or '').lower()
    for words,code in [
        (('weekly','7天','7 天','周额度','一周','本周','7 days','7-day'),'weekly'),
        (('地区','region','country'),'region'),
        (('timeout','超时'),'timeout'),
        (('额度','24h','上限','quota','limit'),'quota')]:
        if any(s in text for s in words):
            return code
    return 'other'


def group(accounts):
    names={}
    for a in accounts:
        if LABEL.fullmatch(a.get('label') or ''):
            names.setdefault(a['label'],[]).append(a)
    return names


def revision(record):
    label = record['label']
    value = (label, record['id'], record.get('created_at'), record.get('synced_at'))
    return hashlib.sha256(json.dumps(value).encode()).hexdigest()[:16]


def extra_balance(value):
    if not isinstance(value, str) or len(value)>60:
        return None
    match=re.fullmatch(r'(?:剩[余餘]\s*)?([0-9]{1,12}(?:\.[0-9]{1,4})?)\s*([KMB千萬万亿億]?)\s*(?:tokens?(?:\s+(?:left|remaining))?|代[币幣]|令牌|符元)?',value.strip(),re.I)
    if not match:
        return None
    scale={'':1,'K':1000,'M':10**6,'B':10**9,'千':1000,'万':10**4,'萬':10**4,'亿':10**8,'億':10**8}
    n=round(float(match[1])*scale[match[2].upper()])
    return n if 0 <= n <= 10**14 else None


def summarize(data,tasks,limit,now):
    busy={t.get('account') for t in tasks if t['status']=='processing'}
    rows=[]
    for label,items in sorted(group(data['accounts']).items()):
        a=items[0]
        q=a.get('quota') or {}
        pct=q.get('weekly_used_pct')
        extra=q.get('extra_used_pct')
        checked=count(q.get('checked_at'))
        until=count(a.get('video_cooldown_until'))
        enabled=bool(a.get('enabled', True))
        ok=a.get('ok') is True
        if len(items)!=1: state='duplicate'
        elif a.get('ok') is False: state='invalid'
        elif not ok: state='pending'
        elif not enabled: state='paused'
        elif until>now: state='cooling'
        elif a['id'] in busy: state='busy'
        else: state='ready'
        rows.append(dict(label=label,state=state,enabled=enabled,verified=ok,revision=revision(a),
                         day=count(a.get('video_24h_count')),extraLeft=extra_balance(q.get('extra_left')),
                         extraUsed=extra if type(extra) in (int,float) and 0<=extra<=100 else None,
                         used=pct if type(pct) in (float,int) and 0<=pct<=100 else None,
                         checked=checked or None,reset=reset_day(q.get('weekly_reset'),checked),
                         until=until if until>now else None,reason=cooled(a.get('video_cooldown_reason'))))
    return dict(asOf=now,capacity=limit,running=sum(t['status']=='processing' for t in tasks),
                queued=sum(t['status']=='queued' for t in tasks),
                timeout=count(data['generation_queue']['queue_timeout']),live=True,accounts=rows)


def run(cmd):
    if not isinstance(cmd,str):
        raise ValueError()
    removal = re.fullmatch(r'remove (Muse-(?:0[1-9]|[1-9][0-9])) ([a-f0-9]{16})',cmd)
    if cmd!='list' and not removal and not re.fullmatch(r'(?:quota|pause|resume) Muse-(?:0[1-9]|[1-9][0-9])',cmd):
        raise ValueError()
    data=api('GET','status')
    tasks=api('GET','tasks?limit=500')['tasks']
    if cmd!='list':
        op,name=cmd.split()[:2]
        records=group(data['accounts']).get(name,[])
        if len(records)!=1:
            raise ValueError()
        a=records[0]
        aid=a['id']
        if not re.fullmatch(r'[a-f0-9]{12}',aid):
            raise ValueError()
        if any(t.get('account')==aid and t.get('status')=='processing' for t in tasks):
            raise RuntimeError()
        if op not in ('pause','remove') and a.get('ok') is not True:
            raise RuntimeError()
        if op=='remove':
            if not removal or revision(a)!=removal.group(2):
                raise ValueError()
            if a.get('enabled',True):
                if api('PATCH','accounts/'+aid,dict(enabled=False)).get('enabled') is not False:
                    raise RuntimeError()
            # Stop allocation first, then recheck the same record and the task list.
            current=group(api('GET','status')['accounts']).get(name,[])
            if len(current)!=1 or current[0].get('enabled',True) or revision(current[0])!=removal.group(2):
                raise RuntimeError()
            if any(t.get('account')==aid and t.get('status')=='processing'
                   for t in api('GET','tasks?limit=500')['tasks']):
                raise RuntimeError()
            if api('DELETE','accounts/'+aid).get('deleted') is not True:
                raise RuntimeError()
        elif op=='quota':
            if not a.get('enabled',True) or count(a.get('video_cooldown_until'))>time.time():
                raise RuntimeError()
            api('POST','accounts/'+aid+'/quota')
        else:
            result=api('PATCH','accounts/'+aid,dict(enabled=op=='resume'))
            if result.get('enabled')!=(op=='resume'):
                raise RuntimeError()
        data=api('GET','status')
        tasks=api('GET','tasks?limit=500')['tasks']
    return summarize(data,tasks,capacity(),int(time.time()))


if __name__=='__main__':
    try:
        cmd=os.environ.get('SSH_ORIGINAL_COMMAND') if len(sys.argv)==1 else sys.argv[1]
        print(json.dumps(run(cmd),separators=(',',':')))
    except Exception:
        sys.exit(1)
