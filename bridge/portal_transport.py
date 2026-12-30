"""On-demand transport for the existing isolated login UI on the pool machine."""
import os
import sys
from pathlib import Path
import fcntl
import socketserver
import subprocess
import select
import socket
import time

ROOT=Path(__file__).resolve().parent
SERVICE=ROOT/'login'
ENDPOINT=str(ROOT/'window.sock')

def serve():
    sys.path.insert(0,str(SERVICE))
    import server
    class Local(socketserver.ThreadingUnixStreamServer):
        daemon_threads=True
        request_queue_size=24
        def handle_error(self,*args):
            pass
    class Page(server.Portal):
        def dispatch(self):
            if self.path!='/api/status':
                self.server.touched=time.monotonic()
            return super().dispatch()
    with Local(ENDPOINT,Page) as app:
        app.timeout=1
        app.touched=time.monotonic()
        while True:
            app.handle_request()
            with server.mutation:
                active=server.rooms.visible('')
                if not active and time.monotonic()-app.touched>1800 and not any(v in ('waiting','checking') for v in server.jobs.values()):
                    return

def connect():
    sock=socket.socket(socket.AF_UNIX)
    try:
        sock.connect(ENDPOINT)
        return sock
    except OSError:
        sock.close()
        return None

def open_portal():
    with (ROOT/'window.lock').open('a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX)
        sock=connect()
        if sock is not None:return sock
        Path(ENDPOINT).unlink(missing_ok=True)
        proc=subprocess.Popen(['/usr/bin/python3','-I','-B',str(ROOT/'portal_transport.py'),'serve'],
            cwd=ROOT,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,
            start_new_session=True,close_fds=True)
        for _ in range(60):
            if proc.poll() is not None:break
            time.sleep(.1)
            sock=connect()
            if sock is not None:return sock
    raise RuntimeError()

def bridge():
    with open_portal() as sock:
        readers=[0,sock]
        while True:
            ready=select.select(readers,[],[],1250)[0]
            if not ready:return
            if 0 in ready:
                data=os.read(0,65536)
                if not data:
                    readers.remove(0)
                    sock.shutdown(socket.SHUT_WR)
                else:
                    sock.sendall(data)
            if sock in ready:
                data=sock.recv(65536)
                if not data:return
                while data:
                    data=data[os.write(1,data):]

if __name__=='__main__':
    os.umask(0o077)
    try:
        if sys.argv[1:]==['serve']:serve()
        elif sys.argv[1:]:sys.exit(2)
        elif os.environ.get('SSH_ORIGINAL_COMMAND')=='portal':bridge()
        else:
            os.execv('/usr/bin/python3',['/usr/bin/python3','-I','-B',str(ROOT/'pool.py')])
    except Exception:sys.exit(1)
