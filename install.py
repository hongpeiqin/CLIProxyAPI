"""Offline installer for a stopped CPA v8 Docker Compose project on macOS."""
import argparse
import getpass
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
NAME = 'muse-pool-v1.2.1.so'
HOST = Path.home()/'.local/libexec/cpa-muse-pool'
FILES = ('pool.py', 'portal_transport.py', 'login/server.py', 'login/mini.py',
         'login/room.py', 'login/login.cjs')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def run(*args, cwd=None):
    p = subprocess.run(args, cwd=cwd, capture_output=True, timeout=40)
    require(p.returncode == 0, '外部命令未完成，请检查 Docker、编排与本机环境。')
    return p.stdout


def prepare(folder, container, port):
    """Prepare private host files. Leave actual SSH approval to the owner."""
    require(not HOST.exists(), '当前设备已有连接目录，请复用现有目录。')
    require(0 < port < 65536 and re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', container),
            '服务名称或端口不正确。')
    folder = folder.resolve(strict=True)
    require((folder/'service.env').is_file(), '缺少已部署的 Muse2API 服务配置。')
    require((Path.home()/'.docker/run/docker.sock').is_socket() and
            (Path.home()/'.docker/bin/docker').is_file(), '请先启动 Docker Desktop。')
    run('docker', 'image', 'inspect', 'local/muse-login:1')
    require(run('docker', 'inspect', '-f', '{{.State.Running}}', container).strip() == b'true',
            '请先在本机准备 Muse2API。')
    peer = Path('/etc/ssh/ssh_host_ed25519_key.pub')
    require(peer.is_file(), '请先在这台 Mac 准备本机 SSH 服务。')
    quoted = shlex.quote(str(HOST/'portal_transport.py'))
    require(not any(x in quoted for x in ['"', '\\', '\n', '\r']), '当前用户目录不适用于固定命令。')
    HOST.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    with tempfile.TemporaryDirectory(dir=HOST.parent) as tmp:
        root = Path(tmp)/'new'
        (root/'login').mkdir(parents=True, mode=0o700)
        runtime = root/'plugin'
        runtime.mkdir(mode=0o700)
        for name in FILES:
            shutil.copyfile(HERE/'bridge'/name, root/name)
        env = {'MUSE_POOL_DIR': str(folder), 'MUSE_POOL_PORT': str(port),
               'MUSE_POOL_CONTAINER': container}
        (root/'local.json').write_text(json.dumps(env))
        adapter = root/'portal_transport.py'
        src = adapter.read_text()
        marker = 'SERVICE=ROOT/'
        require(src.count(marker) == 1, '不匹配的连接程序。')
        adapter.write_text(src.replace(marker,
            "import json\nos.environ.update(json.loads((ROOT/'local.json').read_text()))\n"+marker))
        compile(adapter.read_text(), str(adapter), 'exec')
        (runtime/'backend.json').write_text(json.dumps({'User': getpass.getuser()}))
        shutil.copyfile(peer, runtime/'host.pub')
        ident = runtime/'identity'
        run('/usr/bin/ssh-keygen', '-q', '-t', 'ed25519', '-C', 'cpa-muse-pool-local',
            '-N', '', '-f', str(ident))
        public = runtime/'identity.pub'
        restricted = 'from="127.0.0.1,::1",restrict,command="/usr/bin/python3 -I -B '+quoted+'" '
        (root/'local-only.pub').write_text(restricted+public.read_text())
        public.unlink()
        root.rename(HOST)
    print('连接目录已就绪。请按说明完成本机限定授权和只读挂载。')


def update(directory, remove):
    """Refuse unrelated services, unmounted paths and a running project."""
    directory = directory.resolve(strict=True)
    cfg = json.loads(run('docker','compose','config','--format','json',cwd=directory))
    service = cfg['services']['cpa']
    require(not run('docker','compose','ps','--status','running','-q',cwd=directory).strip(),
            '请先停下整个目标 CPA 项目。')
    mounts = {m['target']: m for m in service['volumes'] if m.get('type') == 'bind'}
    plugins = Path(mounts['/CLIProxyAPI/plugins']['source'])
    require(plugins.is_dir() and not plugins.is_symlink() and plugins.resolve().name == 'plugins',
            '请核对 CPA 的插件目录。')
    binary = plugins/NAME
    require(not binary.is_symlink(), '请先移除不安全的符号链接。')
    blob = (HERE/NAME).read_bytes()
    digest = hashlib.sha256(blob).hexdigest()
    require(digest == (HERE/'SHA256SUMS').read_text().split()[0], '安装文件校验不通过。')
    if remove:
        require(binary.is_file() and binary.read_bytes() == blob, '已装版本与此安装包不符，保留原文件。')
        binary.unlink()
        print('已移除本版本插件。号池、授权和模型渠道保持原样。')
        return
    mount = mounts['/opt/cpa-muse']
    backend = Path(mount['source'])
    require(mount.get('read_only') and all((backend/key).is_file()
            for key in ('backend.json', 'host.pub', 'identity')), '请先完成只读连接目录挂载。')
    require(not any(f != binary for f in plugins.glob('muse-pool*.so')),
            '目标目录已有其他版本，请先备份并移出旧版本。')
    image = run('docker','image','inspect','--format','{{.Os}}/{{.Architecture}}',service['image'])
    require(image.strip() == b'linux/arm64' and blob[:4] == b'\x7fELF' and blob[18:20] == b'\xb7\x00',
            '请使用匹配的 Linux ARM64 镜像及插件。')
    if binary.exists():
        require(binary.is_file() and binary.read_bytes() == blob, '文件名冲突，不会覆盖。')
        print('同一版本已安装。')
        return
    with tempfile.NamedTemporaryFile(dir=plugins) as tmp:
        tmp.write(blob)
        tmp.flush()
        os.fchmod(tmp.fileno(), 0o755)
        os.fsync(tmp.fileno())
        os.link(tmp.name, binary)
    print('插件安装完成。核对配置后可启动目标 CPA 项目。')


def main():
    os.umask(0o077)
    cli = argparse.ArgumentParser(description=__doc__)
    sub = cli.add_subparsers(dest='op', required=True)
    setup = sub.add_parser('prepare', help='为新号池主机准备受限连接，不修改现有 SSH 授权')
    setup.add_argument('--service-dir', type=Path, required=True)
    setup.add_argument('--container', required=True)
    setup.add_argument('--port', type=int, default=18610)
    for mode in ('install','remove'):
        sub.add_parser(mode).add_argument('directory', type=Path, help='已停止的 CPA Compose 项目目录')
    args = cli.parse_args()
    try:
        if args.op == 'prepare':
            prepare(args.service_dir, args.container, args.port)
        else:
            update(args.directory, args.op == 'remove')
    except ValueError as e:
        sys.exit(str(e) if type(e) is ValueError else '请核对安装文件或 Compose 配置。')
    except (OSError, KeyError, TypeError, subprocess.SubprocessError):
        sys.exit('请核对安装包、服务名、Docker 权限和挂载目录。')


if __name__ == '__main__':
    main()
