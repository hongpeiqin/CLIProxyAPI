"""Private socket portal for named account operations. No generic proxy or browser profile access."""
import json
import os
import re
import secrets
import subprocess
import sys
import threading
import time
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
from room import Pool

HOST = '127.0.0.1:18611'
ORIGIN = 'http://' + HOST
BRIDGE = ["/usr/bin/python3","-I","-B",str(HERE / "mini.py")]
NAME = re.compile(r'Muse-(?:0[1-9]|[1-9][0-9])')
rooms = Pool()
cache_lock = threading.Lock()
mutation = threading.RLock()
verification = threading.Lock()
owners = {}
jobs = {}
recent = (0, None)
WEB = {f:'text/'+t for f,t in [('index.html','html'),('app.js','javascript'),('styles.css','css')]}
WEB['mark.svg']='image/svg+xml'
for src in (HERE/'novnc').rglob('*.js'):
    if src.is_file() and not src.is_symlink():
        WEB[src.relative_to(HERE).as_posix()]='text/javascript'


def call(action, name=None, data=None):
    request = json.dumps({'action':action, 'name':name, 'data':data}, ensure_ascii=False)
    p = subprocess.run(BRIDGE, input=request.encode(), stdout=subprocess.PIPE,
                       stderr=subprocess.DEVNULL, timeout=116 if action in ('test','verifyNew') else 14)
    if p.returncode:raise OSError()
    return json.loads(p.stdout)


def accounts(force=False):
    global recent
    with cache_lock:
        if force or time.monotonic() >= recent[0]:
            try:
                result = call('list')
                info = result if result.get('ok') else None
            except Exception:
                info = None
            recent = (time.monotonic() + (9 if info else 3), info)
        return recent[1]


def invalidate():
    global recent
    with cache_lock:
        recent = (0,None)


def verify(name, new):
    try:
        with verification:
            with mutation:jobs[name]='checking'
            passed=call('verifyNew' if new else 'test', name).get('ok') is True
    except Exception:
        passed=False
    with mutation:
        invalidate()
        jobs[name]='passed' if passed else 'failed'


def queue(name, new):
    jobs[name]='waiting'
    threading.Thread(target=verify,args=(name,new),daemon=True).start()


def action(op,name,owner):
    with mutation:
        if jobs.get(name) in ('checking','waiting'):return 'busy'
        room=rooms.own(name,owner)
        if op=='cancel' and room:
            room.stop()
            return 'ok'
        if op=='home' and room:
            return 'ok' if room.request('home').get('ok') else 'failed'
        info=accounts()
        if not info:return 'offline'
        code=info['accounts'].get(name)
        if code=='duplicate':return 'duplicate'
        if op=='start':
            return rooms.start(name, owner)
        if op=='confirm':
            if not room or room.phase!='ready':return 'closed'
            handoff=room.request('confirm')
            if handoff.get('ok') is not True:return 'login'
            payload={'label':name,'cookies':handoff['cookies'],'expires':handoff['expires']}
            try:
                result=call('authorize',name,payload)
            finally:
                invalidate()
            if not result.get('ok'):return 'failed'
            room.stop()
            queue(name, True)
            return 'ok'
        if op=='test' and code:
            queue(name,code=='saved')
            return 'ok'
        if op in ('pause','resume') and code:
            try:
                result=call(op,name)
            finally:
                invalidate()
            if result.get('ok'):jobs.pop(name,None)
            return 'ok' if result.get('ok') else 'failed'
        return 'closed'


class Portal(BaseHTTPRequestHandler):
    def log_message(self,*args):pass
    def setup(self):
        super().setup()
        self.connection.settimeout(12)

    def reply(self,status=200,obj=None,media='application/json',cookie=None):
        if obj is None:obj={'ok': status==200}
        raw = obj if isinstance(obj,bytes) else json.dumps(obj,ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header('Content-Type',media+'; charset=utf-8')
        self.send_header('Content-Length',str(len(raw)))
        self.send_header('Cache-Control','private, max-age=86400' if self.path.startswith('/novnc/') else 'no-store')
        embedded = self.path == '/embed' and status == 200 and media == 'text/html'
        ancestors = 'http://127.0.0.1:8317' if embedded else "'none'"
        self.send_header('Content-Security-Policy',"default-src 'self'; connect-src 'self' ws://"+HOST+
            "; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; base-uri 'none'; object-src 'none'; frame-ancestors "+ancestors+"; form-action 'none'; frame-src 'none'")
        self.send_header('Cross-Origin-Resource-Policy','same-origin')
        self.send_header('X-Content-Type-Options','nosniff')
        self.send_header('Referrer-Policy','no-referrer')
        if not embedded:self.send_header('X-Frame-Options','DENY')
        if cookie:
            self.send_header('Set-Cookie','musePortal='+cookie+'; HttpOnly; SameSite=Strict; Path=/api/; Max-Age=43200')
        self.end_headers()
        self.wfile.write(raw)

    def owner(self):
        cookie=SimpleCookie(self.headers.get('Cookie','')).get('musePortal')
        if cookie and owners.get(cookie.value,0)>time.monotonic():
            return cookie.value
        return None

    def do_GET(self):
        if self.headers.get('Host')!=HOST:return self.reply(403)
        if self.path.startswith('/api/view/'):
            owner=self.owner()
            if (not owner or self.headers.get('Origin')!=ORIGIN or
                self.headers.get('Upgrade','').lower()!='websocket' or
                self.headers.get('Sec-WebSocket-Version')!='13'):
                return self.reply(403)
            name=self.path.split('/')[-1]
            room=rooms.own(name,owner)
            if not room or room.phase!='ready':return self.reply(403)
            self.close_connection=True
            return room.bridge(self.connection,self.headers.get('Sec-WebSocket-Key',''))
        file='index.html' if self.path in ('/','/embed') else self.path[1:]
        if file not in WEB:return self.reply(404)
        self.reply(200,(HERE/file).read_bytes(),WEB[file])

    def do_POST(self):
        try:self.dispatch()
        except (ValueError,KeyError,TypeError):self.reply(400)
        except Exception:self.reply(503)

    def dispatch(self):
        if (self.headers.get('Host')!=HOST or self.headers.get('Origin')!=ORIGIN
            or self.headers.get('X-Muse-UI')!='1'):return self.reply(403)
        length=int(self.headers.get('Content-Length',0))
        if (not 0 < length <= 240 or self.headers.get('Transfer-Encoding')
            or self.headers.get_content_type()!='application/json'):return self.reply(400)
        data=json.loads(self.rfile.read(length))
        if not isinstance(data,dict):return self.reply(400)
        owner=self.owner()
        if self.path=='/api/status':
            new=None
            if not owner:
                now=time.monotonic()
                for k,end in list(owners.items()):
                    if end<now:owners.pop(k,None)
                owner=new=secrets.token_urlsafe(32)
                owners[owner]=now+43200
            info=accounts(data.get('refresh') is True)
            active=rooms.visible(owner)
            with mutation:tasks=jobs.copy()
            return self.reply(200,{'online':bool(info),'accounts':(info or {}).get('accounts',{}),
                                   'details':(info or {}).get('details',{}),'rooms':active,'jobs':tasks},cookie=new)
        if not owner:return self.reply(403)
        if self.path not in ('/api/start','/api/home','/api/cancel','/api/confirm',
                             '/api/pause','/api/resume','/api/test'):return self.reply(404)
        if set(data)!={'name'} or not NAME.fullmatch(data['name']):return self.reply(400)
        reason=action(self.path[5:],data['name'],owner)
        return self.reply(200,{'ok':reason=='ok','reason':reason})
