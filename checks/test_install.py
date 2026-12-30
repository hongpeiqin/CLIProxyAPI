"""Exercise the installer without a Docker daemon or any real credentials."""
import contextlib
import hashlib
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import install


class Installation(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.path = self.root/'plugins'
        self.path.mkdir()
        self.link = self.root/'link'
        self.link.mkdir()
        for name in ('identity','host.pub','backend.json'):
            (self.link/name).touch()
        self.running = False
        self.arch = 'linux/arm64'
        self.mounts = [dict(type='bind',source=str(self.path),target='/CLIProxyAPI/plugins'),
                       dict(type='bind',source=str(self.link),target='/opt/cpa-muse',read_only=True)]
        self.stub = b'\x7fELF'+bytes(14)+b'\xb7\x00'
        (self.root/install.NAME).write_bytes(self.stub)
        (self.root/'SHA256SUMS').write_text(hashlib.sha256(self.stub).hexdigest())
        self.so = self.path/install.NAME

    def run_external(self,*args,cwd=None):
        if args[:3] == ('docker','compose','config'):
            return json.dumps({'services':{'cpa':{'image':'test','volumes':self.mounts}}}).encode()
        if args[:3] == ('docker','compose','ps'):
            return b'test' if self.running else b''
        if args[:3] == ('docker','image','inspect'):
            return self.arch.encode()
        raise AssertionError()

    def update(self,remove=False):
        with patch.object(install,'run',self.run_external), patch.object(install,'HERE',self.root), contextlib.redirect_stdout(io.StringIO()):
            install.update(self.root,remove)

    def test_cycle(self):
        self.update()
        self.assertEqual(self.so.read_bytes(),self.stub)
        self.update()
        self.update(True)
        self.assertFalse(self.so.exists())
        self.assertEqual(len(list(self.link.iterdir())),3)

    def test_live_target(self):
        self.running=True
        with self.assertRaises(ValueError):
            self.update()
        self.assertFalse(self.so.exists())

    def test_arch_and_mode(self):
        self.arch = 'linux/amd64'
        with self.assertRaises(ValueError):
            self.update()
        self.arch = 'linux/arm64'
        self.mounts[1]['read_only'] = False
        with self.assertRaises(ValueError):
            self.update()

    def test_keep_unknown_files(self):
        self.so.write_bytes(b'other')
        for mode in (True,False):
            with self.assertRaises(ValueError):
                self.update(mode)
        self.assertEqual(self.so.read_bytes(),b'other')

    def test_tampering(self):
        (self.root/install.NAME).write_bytes(self.stub + b'changed')
        with self.assertRaises(ValueError):
            self.update()
        self.assertFalse(self.so.exists())
