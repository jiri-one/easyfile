# SPDX-License-Identifier: GPL-3.0-or-later
import base64
import http.client
import json
import os
from pathlib import Path
import select
import shutil
import signal
import socket
import struct
import subprocess
import time
import urllib.parse
from unittest import SkipTest

BACKEND = Path(__file__).resolve().parents[1]
ENDED = {'done', 'failed', 'cancelled'}


def wait_for(check, reason, timeout=15, interval=0.01):
    deadline = time.monotonic() + timeout
    while not (value := check()):
        if time.monotonic() >= deadline:
            raise AssertionError(f'Timed out waiting for {reason}')
        time.sleep(interval)
    return value


def mounts(root):
    with open('/proc/self/mountinfo') as table:
        for line in table:
            target = line.split()[4].replace(r'\040', ' ').replace(r'\134', '\\')
            if target.startswith(str(root) + '/'):
                yield Path(target)


def require(*programs):
    for program in programs:
        if not shutil.which(program):
            raise SkipTest(f'{program} is not installed')


def stop(process, sig=signal.SIGTERM):
    if process.poll() is not None:
        return
    process.send_signal(sig)
    try:
        process.wait(10)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()
        raise AssertionError(f'Process {process.pid} did not stop')


def tmpfs(test):
    test.tmpfs = True
    return test


class Case:
    def __init__(self, stack, work, logs, test):
        self.stack, self.work, self.logs = stack, work, logs
        self.run = work / 'data'
        self.run.mkdir()
        self.bin = work.parent
        self.pc = Machine(self, 'pc', listen=False)
        if getattr(test, 'tmpfs', False):
            self.pc.command = ['setpriv', '--bounding-set=-all', *self.pc.command]
            self.disk = self.run / 'disk'
            self.disk.mkdir()
            subprocess.run(['mount', '-t', 'tmpfs', '-o', 'size=32m', 'tmpfs', self.disk], check=True)

    def launch(self, name, args, **kwargs):
        with (self.logs / f'{name}.log').open('ab') as log:
            kwargs.setdefault('stdout', log)
            child = subprocess.Popen(args, stderr=log, **kwargs)
        self.stack.callback(stop, child)
        return child

    def isolate_trash(self, machine):
        # The trash API also lists bins at the root of every visible mount.
        require('unshare', 'chroot', 'mount')
        root = self.work / 'root'
        (root / self.run.relative_to('/')).mkdir(parents=True)
        (root / 'proc').mkdir()
        os.link(self.bin / 'easyfile-backend', root / 'easyfile-backend')
        machine.command = ['unshare', '-rm', 'sh', '-ec', '''
            root=$1
            mount --rbind "$2" "$root/$2"
            mount --rbind /proc "$root/proc"
            shift 2
            exec chroot "$root" /easyfile-backend "$@"
        ''', 'sh', root, self.run]


class Failure(Exception):
    def __init__(self, status, error):
        self.status, self.code = status, error.get('code')
        super().__init__(f"{status} {self.code}: {error.get('message')} {error.get('path', '')}")


def fails(code, action, /, *arguments, **more):
    try:
        action(*arguments, **more)
    except Failure as failure:
        assert failure.code == code, f'wanted {code}, got {failure}'
        return failure
    raise AssertionError(f'Expected the error {code}')


class UnixHTTP(http.client.HTTPConnection):
    def __init__(self, path, timeout):
        super().__init__('localhost', timeout=timeout)
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(self.timeout)
        self.sock.connect(str(self.path))


def api_path(path):
    result = []
    for char in os.fsdecode(path):
        if 0xDC80 <= ord(char) <= 0xDCFF:
            char = chr(0x10FF00 + ord(char) - 0xDC00)
        elif ord(char) >= 0x10FF00:
            result.append(chr(0x10FF00))
        result.append(char)
    return ''.join(result)


def disk_path(text):
    chars = iter(text)
    result = []
    for char in chars:
        if ord(char) == 0x10FF00:
            char = next(chars)
        elif ord(char) >= 0x10FF80:
            char = chr(0xDC00 + ord(char) - 0x10FF00)
        result.append(char)
    return ''.join(result)


def location(path):
    fs, path = path if isinstance(path, tuple) else ('local', path)
    return {'fs': fs, 'path': api_path(path)}


def success(job):
    assert job['state'] == 'done' and job['errorCount'] == 0 and not job['errors'], str(job)[:1500]
    return job


class Machine:
    def __init__(self, case, name, listen=True):
        self.case, self.name = case, name
        self.port = 0 if listen else None
        self.root = case.run / name
        self.home = self.root / 'home'
        self.env = {'PATH': os.environ['PATH'], 'LANG': 'C.UTF-8', 'HOME': str(self.home),
                    'USER': os.environ.get('USER', 'user'), 'TZ': 'UTC'}
        for folder in ('config', 'state', 'data', 'cache'):
            self.env[f'XDG_{folder.upper()}_HOME'] = str(self.root / folder)
        self.env['XDG_RUNTIME_DIR'] = str(self.root / 'run')
        self.env['TMPDIR'] = str(self.root / 'tmp')
        for folder in ('home', 'config', 'state', 'data', 'cache', 'run', 'tmp'):
            (self.root / folder).mkdir(mode=0o700, parents=True)
        self.socket = self.root / 'run/easyfile/backend.sock'
        self.command = [case.bin / 'easyfile-backend']

    def start(self):
        flags = ['serve']
        if len(os.fsencode(self.socket)) >= 108:
            raise RuntimeError('Set EASYFILE_TEST_TMP to a shorter path for Unix sockets')
        if self.port is not None:
            flags += ['--listen', f'127.0.0.1:{self.port}']
        self.process = self.case.launch(self.name, [*self.command, *flags], env=self.env, cwd=self.root)

        def ready():
            if self.process.poll() is not None:
                raise RuntimeError(f'{self.name} exited with status {self.process.returncode}')
            try:
                return self.get('/v1/info')
            except (OSError, http.client.HTTPException):
                return None

        self.info = wait_for(ready, f'{self.name} to start')
        if self.port == 0:
            address, = self.post('/v1/pairing')['addresses']
            self.port = int(address.split(':')[1])
            self.call('DELETE', '/v1/pairing')
        return self

    def end(self):
        stop(self.process)
        assert self.process.returncode == 0, (self.name, self.process.returncode)

    def crash(self):
        stop(self.process, signal.SIGKILL)
        assert self.process.returncode == -signal.SIGKILL, (self.name, self.process.returncode)

    def request(self, method, path, body=None, query=None, headers=None, timeout=60):
        connection = UnixHTTP(self.socket, timeout)
        if query:
            path += '?' + urllib.parse.urlencode(query)
        headers = dict(headers or {})
        headers['Connection'] = 'close'
        if isinstance(body, (dict, list)):
            body = json.dumps(body, ensure_ascii=False).encode()
            headers['Content-Type'] = 'application/json'
        try:
            connection.request(method, path, body, headers)
        except BrokenPipeError:
            pass  # The server may reject a request before the body is sent.
        return connection.getresponse()

    def call(self, method, path, body=None, query=None, raw=False, **more):
        response = self.request(method, path, body, query, **more)
        data = response.read()
        if response.status >= 400:
            raise Failure(response.status, json.loads(data)['error'])
        return data if raw else json.loads(data) if data.strip() else None

    def get(self, path, /, **query):
        return self.call('GET', path, query=query)

    def post(self, path, /, **body):
        return self.call('POST', path, body=body)

    def list(self, path, fs='local'):
        return {e['name']: e for e in self.get('/v1/list', fs=fs, path=api_path(path))['entries']}

    def start_job(self, kind, sources, dest=None, **more):
        spec = {'kind': kind, 'sources': [location(s) for s in sources], **more}
        if dest is not None:
            spec['dest'] = location(dest)
        return self.post('/v1/jobs', **spec)

    def wait(self, job, states=ENDED, timeout=60):
        deadline = time.monotonic() + timeout
        while True:
            now = self.get(f"/v1/jobs/{job['id']}")
            if now['state'] in states:
                return now
            if now['state'] in ENDED or time.monotonic() > deadline:
                raise AssertionError(f"wanted {states}, got {now['state']}: {str(now)[:1500]}")
            time.sleep(0.01)

    def run(self, kind, sources, dest=None, timeout=60, **more):
        return self.wait(self.start_job(kind, sources, dest, **more), timeout=timeout)

    def clean(self, kind, sources, dest=None, **more):
        return success(self.run(kind, sources, dest, **more))

    def proc(self, name):
        return Path(f'/proc/{self.process.pid}/{name}').read_text()

    def io(self):
        values = dict(line.split(': ') for line in self.proc('io').splitlines())
        return int(values['rchar']) + int(values['wchar'])

    def memory(self):
        for line in self.proc('status').splitlines():
            if line.startswith('VmHWM'):
                return int(line.split()[1]) / 1024

    def cpu(self):
        fields = self.proc('stat').rsplit(')', 1)[1].split()
        return (int(fields[11]) + int(fields[12])) / os.sysconf('SC_CLK_TCK')


class Events:

    def __init__(self, machine, timeout=10):
        self.sock = socket.socket(socket.AF_UNIX)
        machine.case.stack.callback(self.sock.close)
        self.sock.settimeout(timeout)
        self.sock.connect(str(machine.socket))
        key = base64.b64encode(os.urandom(16)).decode()
        self.sock.sendall((f'GET /v1/events HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n'
                           f'Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n').encode())
        self.buffer = b''
        while b'\r\n\r\n' not in self.buffer:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise ConnectionError("closed during WebSocket handshake")
            self.buffer += chunk
        head, self.buffer = self.buffer.split(b'\r\n\r\n', 1)
        assert b' 101 ' in head.split(b'\r\n')[0], head

    def take(self, count):
        while len(self.buffer) < count:
            data = self.sock.recv(65536)
            if not data:
                raise ConnectionError('closed')
            self.buffer += data
        part, self.buffer = self.buffer[:count], self.buffer[count:]
        return part

    def next(self):
        text = b''
        while True:
            first, second = self.take(2)
            size = second & 127
            if size == 126:
                size = struct.unpack('>H', self.take(2))[0]
            elif size == 127:
                size = struct.unpack('>Q', self.take(8))[0]
            data = self.take(size)
            if first & 15 == 9:
                self.write(10, data)
                continue
            if first & 15 == 8:
                raise ConnectionError('closed')
            text += data
            if first & 128:
                return json.loads(text)

    def write(self, kind, data):
        mask = os.urandom(4)
        head = bytes([128 | kind, 128 | len(data)]) if len(data) < 126 else bytes([128 | kind, 254]) + struct.pack('>H', len(data))
        self.sock.sendall(head + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))

    def watch(self, *places):
        self.write(1, json.dumps({'watch': [{'fs': fs, 'path': api_path(path)} for fs, path in places]}).encode())

    def change(self, path):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            path.write_text("x")
            if self.buffer or select.select([self.sock], [], [], 0.1)[0]:
                event = self.next()
                if event["type"] == "changed":
                    return event
        raise AssertionError("no folder change event")

    def until(self, test, timeout=10):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            event = self.next()
            if test(event):
                return event
        raise AssertionError('the event did not come')


class Disk:
    def __init__(self, case, pause, *flags):
        require('fusermount3')
        if not os.access('/dev/fuse', os.R_OK | os.W_OK):
            raise SkipTest('FUSE is not available')
        self.path = case.run / 'mount'
        self.data = getattr(case, 'disk', case.run) / 'volume'
        self.path.mkdir()
        self.data.mkdir()
        self.process = case.launch('disk', [case.bin / 'foreign', '-pause', str(pause), *flags,
                                           self.data, self.path], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        wait_for(lambda: self.path.is_mount() or self.process.poll() is not None, 'a FUSE mount')
        assert self.path.is_mount()
        if '-foreign' in flags:
            assert self.path.stat().st_uid == 4242
        case.stack.callback(subprocess.run, ['fusermount3', '-uz', self.path], check=True)
        case.stack.callback(self.process.stdin.close)

    def checkpoint(self):
        ready, _, _ = select.select([self.process.stdout], [], [], 30)
        assert ready and self.process.stdout.readline() == b'paused\n', 'copy did not reach checkpoint'

    def confirmed(self, machine, job):
        record = machine.root / 'state/easyfile/jobs' / (job['id'] + '.json')
        previous = getattr(self, 'saved', {})

        def whole(point):
            return point.get('Count', 0) - len(point.get('Except', {}))

        def progressed():
            point = json.loads(record.read_text()).get('Confirmed', {})
            if whole(point) > whole(previous) or any(
                    n > previous.get('Parts', {}).get(part, -1) for part, n in point.get('Parts', {}).items()):
                return point

        self.saved = wait_for(progressed, 'new flushed data')

    def release(self, after=0):
        self.process.stdin.write(f'{after}\n'.encode())
        self.process.stdin.flush()

    def interrupt(self, machine, after=0):
        machine.process.kill()
        self.release(after)
        machine.crash()
