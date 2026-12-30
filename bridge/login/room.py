"""One ephemeral, unmounted virtual-display container per interactive login."""
import json
import os
import re
import secrets
import select
import subprocess
import threading
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
IMAGE = os.environ.get('MUSE_LOGIN_IMAGE', 'local/muse-login:1')
DOCKER = [str(Path.home()/'.docker/bin/docker'), '-H',
          'unix://' + str(Path.home()/'.docker/run/docker.sock')]
LOGIN = (HERE / 'login.cjs').read_text()
TTL = 20 * 60
MAX_ROOMS = 3
# Only shuttle WebSocket frames between noVNC and the local, non-published
# WebSocket on the virtual display. No disk, application logs or input hooks.
RELAY = """
import os, socket, select
s=socket.create_connection(('127.0.0.1',6080),timeout=6)
s.settimeout(None)
while True:
    ready,_,_=select.select([0,s],[],[],1200)
    if not ready: break
    if 0 in ready:
        b=os.read(0,65536)
        if not b: break
        s.sendall(b)
    if s in ready:
        b=s.recv(65536)
        if not b:break
        while b:b=b[os.write(1,b):]
"""


class Room:
    def __init__(self, name, owner):
        self.name = name
        self.owner = owner
        self.container = 'muse-signin-' + secrets.token_hex(8)
        self.lock = threading.Lock()
        self.birth = time.monotonic()
        self.phase = 'starting'
        self.proc = None

    def launch(self):
        try:
            self.proc = subprocess.Popen(DOCKER + [
                'run','--rm','--init','-i','--pull=never','--name',self.container,
                '--label','muse-pool.role=signin','--log-driver=none','--no-healthcheck',
                '--cap-drop=ALL','--security-opt=no-new-privileges','--read-only',
                '--memory=1280m','--cpus=1.4','--pids-limit=240','--shm-size=192m',
                '--tmpfs','/tmp:rw,nosuid,nodev,mode=1777,size=384m',
                '--tmpfs','/home/browser:rw,nosuid,nodev,uid=501,gid=20,mode=700,size=192m',
                '--user=501:20','--entrypoint=/usr/bin/node',IMAGE,'-e',LOGIN],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,
                bufsize=0)
            if not self.read(70).get('ready'):
                raise OSError()
            if self.phase == 'closed':
                self.stop()
                return
            self.phase = 'ready'
        except Exception:
            self.stop()
            self.phase = 'failed'

    def read(self, timeout):
        line=bytearray()
        deadline=time.monotonic()+timeout
        while len(line)<65536:
            remaining=deadline-time.monotonic()
            if remaining<=0 or not select.select([self.proc.stdout],[],[],remaining)[0]:
                raise TimeoutError()
            part=os.read(self.proc.stdout.fileno(),65536)
            if not part:raise OSError()
            line.extend(part)
            if line.endswith(b'\n'):return json.loads(line)
        raise ValueError()

    def request(self, command):
        if command not in ('home', 'confirm') or self.phase != 'ready':
            raise ValueError()
        with self.lock:
            self.proc.stdin.write((command+'\n').encode())
            return self.read(10)

    def stop(self):
        self.phase='closed'
        if self.proc and self.proc.poll() is None and not self.proc.stdin.closed:
            try:
                self.proc.stdin.write(b'close\n')
                self.proc.stdin.close()
            except (OSError, ValueError):pass
            def reap():
                try:
                    self.proc.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    subprocess.run(DOCKER+['stop','--time=1',self.container],
                                   stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,
                                   stderr=subprocess.DEVNULL,timeout=30)
            threading.Thread(target=reap,daemon=True).start()

    def bridge(self, sock, wskey):
        if not re.fullmatch('[A-Za-z0-9+/]{22}==',wskey):
            raise ValueError()
        client = subprocess.Popen(DOCKER+['exec','-i',self.container,
                    '/usr/bin/python3','-I','-c',RELAY], stdin=subprocess.PIPE,
                    stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,bufsize=0)
        try:
            header=('GET /websockify HTTP/1.1\r\nHost: 127.0.0.1:6080\r\n'
                    'Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\n'
                    'Sec-WebSocket-Key: '+wskey+'\r\nSec-WebSocket-Protocol: binary\r\n\r\n')
            client.stdin.write(header.encode('ascii'))
            sock.settimeout(30)
            while self.phase == 'ready' and client.poll() is None:
                readable=select.select([sock,client.stdout],[],[],5)[0]
                if sock in readable:
                    data=sock.recv(65536)
                    if not data:break
                    while data:data=data[client.stdin.write(data):]
                if client.stdout in readable:
                    data=os.read(client.stdout.fileno(),65536)
                    if not data:break
                    sock.sendall(data)
        finally:
            client.stdin.close()
            try:client.wait(timeout=2)
            except subprocess.TimeoutExpired:client.terminate()


class Pool:
    def __init__(self):
        self.rooms={}
        self.lock=threading.Lock()

    def prune(self):
        for name,room in list(self.rooms.items()):
            if (room.phase == 'closed' or time.monotonic()-room.birth >= TTL or
                (room.phase=='ready' and room.proc.poll() is not None)):
                self.rooms.pop(name)
                if room.phase != 'closed':room.stop()

    def start(self, name, owner):
        with self.lock:
            self.prune()
            room=self.rooms.get(name)
            if room and room.phase!='failed':
                return 'ok' if room.owner==owner else 'inUse'
            if len([r for r in self.rooms.values() if r.phase!='failed'])>=MAX_ROOMS:
                return 'full'
            room=self.rooms[name]=Room(name,owner)
            threading.Thread(target=room.launch,daemon=True).start()
            return 'ok'

    def visible(self, owner):
        with self.lock:
            self.prune()
            return {n:(r.phase if r.owner==owner else 'inUse') for n,r in self.rooms.items()}

    def own(self, name, owner):
        with self.lock:
            self.prune()
            room=self.rooms.get(name)
            return room if room and room.owner==owner else None
