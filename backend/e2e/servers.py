# SPDX-License-Identifier: GPL-3.0-or-later
import importlib.util
import json
import os
from pathlib import Path
import pwd
import select
import shutil
import socket
import subprocess
import sys
import threading
import time
from unittest import SkipTest

from files import big_file, digest, leftovers, same, snapshot, tree, wire
from jobs import damaged_disk, interrupted_edit
from search import found
from machine import Disk, Failure, fails, location, require, stop, success, wait_for


class SSHServer:
    def __init__(self, c):
        require('sshd', 'ssh-keygen')
        self.top = c.run / 'ssh'
        self.top.mkdir(mode=0o700)
        self.user = pwd.getpwuid(os.getuid()).pw_name
        self.log = c.stack.enter_context((c.logs / 'sshd.log').open('ab'))
        self.key = c.pc.home / '.ssh/id_test'
        self.key.parent.mkdir(mode=0o700)
        self.remote = c.run / 'remote'
        self.remote.mkdir()
        self.processes = []
        self.port = 0
        for key in (self.top / 'host', self.top / 'other-host', self.key):
            subprocess.run(['ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-C', '', '-f', key],
                           check=True, env=c.pc.env)
        self.start()
        c.stack.callback(self.close)
        (self.key.parent / 'config').write_text(f'''Host box
  HostName 127.0.0.1
  Port {self.port}
  User {self.user}
  IdentityFile ~/.ssh/id_test
Host *
  ServerAliveInterval 30
''')

    def start(self, key='host'):
        config = self.top / 'sshd_config'
        config.write_text(f'''HostKey "{self.top / key}"
AuthorizedKeysFile "{self.key}.pub"
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
AuthenticationMethods publickey
DisableForwarding yes
PermitUserRC no
Subsystem sftp internal-sftp -d "{self.remote}"
ForceCommand internal-sftp -d "{self.remote}"
''')
        self.listener = socket.create_server(('127.0.0.1', self.port))
        self.port = self.listener.getsockname()[1]
        self.thread = threading.Thread(target=self.serve, args=(config,), daemon=True)
        self.thread.start()

    def serve(self, config):
        # Inetd mode lets the test drop exactly its own SFTP sessions.
        while True:
            try:
                connection, _ = self.listener.accept()
            except OSError:
                return
            with connection:
                process = subprocess.Popen([shutil.which('sshd'), '-i', '-e', '-f', config],
                                           stdin=connection, stdout=connection, stderr=self.log)
                self.processes.append(process)

    def close(self):
        if self.listener.fileno() >= 0:
            self.listener.shutdown(socket.SHUT_RDWR)
            self.listener.close()
            self.thread.join(5)
        for process in self.processes:
            stop(process)
        self.processes.clear()


def setup(c, test):
    if test in (test_ftp, test_ftp_with_tls, test_old_ftp,
                test_resume_ftp_download, test_edited_source_on_ftp_upload):
        if not importlib.util.find_spec('pyftpdlib'):
            raise SkipTest('pyftpdlib is not installed')
        c.ftp = c.run / 'ftp'
        c.ftp.mkdir()
        c.pc.start()
        return
    c.ssh = server = SSHServer(c)
    c.remote = server.remote
    pc = c.pc.start()
    if test == test_ssh_hosts:
        return
    pc.post('/v1/connections', name='Box', kind='sftp', address=f'127.0.0.1:{server.port}',
            user=server.user, keyFile=str(server.key))
    endpoint = '/v1/connections/box/connect'
    error = fails('unknown_host', pc.post, endpoint)
    host = server.top / 'host.pub'
    want = subprocess.check_output(['ssh-keygen', '-lf', host], text=True, env=pc.env).split()[1]
    assert want in str(error), (want, str(error))
    fails('unknown_host', pc.post, endpoint, hostKey='SHA256:wrong')
    pc.post(endpoint, hostKey=want)


def test_ssh_hosts(c):
    hosts = c.pc.get('/v1/ssh-hosts')
    assert [h['alias'] for h in hosts] == ['box'] and hosts[0]['address'] == f'127.0.0.1:{c.ssh.port}', hosts


def test_ssh_asks_for_the_host_key(c):
    assert 'ssh-ed25519' in (c.pc.home / '.ssh/known_hosts').read_text()
    assert c.pc.list(c.remote, 'box') == {}


def test_ssh_speed(c):
    require('scp')
    pc, remote = c.pc, c.remote
    size = 80 << 20
    big_file(pc.home / 'big', size, 8)
    begin = time.monotonic()
    pc.clean('copy', [pc.home / 'big'], ('box', remote))
    up = time.monotonic() - begin
    (pc.home / 'down').mkdir()
    begin = time.monotonic()
    pc.clean('copy', [('box', remote / 'big')], pc.home / 'down')
    down = time.monotonic() - begin
    expected = digest(pc.home / 'big')
    assert digest(pc.home / 'down/big') == digest(remote / 'big') == expected
    begin = time.monotonic()
    subprocess.run(['scp', '-q', '-F', '/dev/null', '-P', str(c.ssh.port), '-i', c.ssh.key,
                    '-o', 'IdentitiesOnly=yes', '-o', 'StrictHostKeyChecking=yes',
                    '-o', f'UserKnownHostsFile={pc.home}/.ssh/known_hosts',
                    pc.home / 'big', f'127.0.0.1:{remote}/scp'], check=True, env=pc.env)
    scp = time.monotonic() - begin
    assert digest(remote / 'scp') == expected
    print(f'up {size / 1e6 / up:.0f} MB/s, down {size / 1e6 / down:.0f} MB/s, scp {size / 1e6 / scp:.0f} MB/s')


def test_edited_source_on_sftp_upload(c):
    interrupted_edit(c, dst='box', disk=Disk(c, 32 << 20, '-hold'))


def resume_download(c, source, remote):
    pc, disk = c.pc, Disk(c, 32 << 20)
    big_file(source, 48 << 20)
    job = pc.start_job('copy', [remote], disk.path)
    disk.checkpoint()
    disk.confirmed(pc, job)
    offset = next(iter(disk.saved['Parts'].values()))
    disk.interrupt(pc, 1 << 20)
    pc.start()
    disk.checkpoint()
    copied = pc.get(f"/v1/jobs/{job['id']}")['bytes']['done']
    disk.release()
    success(pc.wait(job))
    assert copied >= offset > 1 << 20, (copied, offset)
    assert digest(disk.data / source.name) == digest(source) and not leftovers(disk.data)


def test_resume_sftp_download(c):
    source = c.remote / 'container'
    resume_download(c, source, ('box', source))


def test_ssh_crash(c):
    pc, remote = c.pc, c.remote
    big = pc.home / 'big'
    big_file(big, 112 << 20)
    job = pc.start_job('copy', [big], ('box', remote))
    wait_for(lambda: any(os.stat(p).st_size > 1 << 20 for p in leftovers(remote)), 'SFTP upload')
    c.ssh.close()
    pc.wait(job, {'waiting'}, timeout=30)
    c.ssh.start()
    done = pc.wait(job, timeout=90)
    assert done['state'] == 'done' and not done['errorCount'], done
    assert digest(remote / 'big') == digest(big) and not leftovers(remote)


def test_ssh_other_key(c):
    c.pc.end()
    c.ssh.close()
    c.ssh.start('other-host')
    c.pc.start()
    fails('host_key_changed', c.pc.get, '/v1/list', fs='box', path=str(c.remote))
    c.ssh.close()
    c.ssh.start()
    c.pc.post('/v1/connections/box/connect')
    assert c.pc.list(c.remote, 'box') == {}


def test_move_to_same_folder_over_ssh(c):
    pc, remote = c.pc, c.remote
    (remote / 'work').mkdir()
    (remote / 'work/note').write_text('only copy')
    (remote / 'letter').write_text('original')
    before = snapshot(remote, times=False)
    for source in (remote / 'work', remote / 'letter'):
        for src, dst in ((source, ('box', remote)), (('box', source), remote)):
            job = pc.run('move', [src], dst, conflicts='overwrite')
            assert job['state'] == 'failed' or job['errorCount'], job
            same(before, snapshot(remote, times=False))


def ftp_server(c, mode):
    args = [sys.executable, '-B', Path(__file__).with_name('ftpserver.py'), c.ftp, mode]
    if mode == 'tls':
        if not importlib.util.find_spec('OpenSSL'):
            raise SkipTest('pyftpdlib TLS support is not installed')
        require('openssl')
        cert = c.run / 'ftp.pem'
        subprocess.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2',
                        '-subj', '/CN=test', '-keyout', cert, '-out', cert.with_suffix('.crt')],
                       check=True, capture_output=True)
        cert.write_bytes(cert.read_bytes() + cert.with_suffix('.crt').read_bytes())
        args.append(cert)
    process = c.launch(mode, args, stdout=subprocess.PIPE, env=c.pc.env)
    assert select.select([process.stdout], [], [], 15)[0], 'FTP server did not start'
    return int(process.stdout.readline())


def test_ssh_copies(c):
    pc, remote = c.pc, c.remote
    tree(pc.home / 'tree', 51)
    pc.clean('copy', [pc.home / 'tree'], ('box', remote))
    left, right = wire(pc.home / 'tree'), wire(remote / 'tree')
    for side in (left, right):
        for entry in side.values():
            if 'modified' in entry:
                entry['modified'] //= 10 ** 9
    same(left, right)
    (pc.home / 'back').mkdir()
    pc.clean('copy', [('box', remote / 'tree')], pc.home / 'back')
    right = wire(pc.home / 'back/tree')
    for entry in right.values():
        if 'modified' in entry:
            entry['modified'] //= 10 ** 9
    same(left, right)
    pc.clean('delete', [('box', remote / 'tree')])
    assert os.listdir(remote) == []


def test_ssh_mounted(c):
    require('fusermount3')
    pc, remote = c.pc, c.remote
    (remote / 'text.txt').write_text('text')
    path = pc.post('/v1/localpath', fs='box', path=str(remote / 'text.txt'))['path']
    assert Path(path).read_text() == 'text'
    with open(path, 'a') as file:
        file.write(' more')
    assert (remote / 'text.txt').read_text() == 'text more'


def test_ssh_search(c):
    pc, remote = c.pc, c.remote
    (remote / 'find/deep').mkdir(parents=True)
    (remote / 'find/deep/note.txt').write_text('one\ntwo needles\n')
    assert list(found(pc, remote / 'find', 'box', name={'pattern': 'NOTE'})[0]) == ['deep/note.txt']
    hit = found(pc, remote / 'find', 'box', text={'pattern': 'needle'})[0]['deep/note.txt']
    assert (hit['line'], hit['offset']) == (2, 8), hit


def test_no_trash(c):
    pc = c.pc
    (c.remote / 'keep').write_text('x')
    try:
        job = pc.run('trash', [('box', c.remote / 'keep')])
        assert job['state'] == 'failed' and job['errors'][-1]['code'] == 'no_trash', job
    except Failure as failure:
        assert failure.code == 'no_trash', failure
    assert (c.remote / 'keep').exists()


def ftp(c, name, port, encrypted=False):
    pc, top = c.pc, c.ftp
    address = f'127.0.0.1:{port}'
    id_ = pc.post('/v1/connections', name=name, kind='ftp', address=address, user='tester')['id']
    if encrypted:
        key = str(fails('unknown_host', pc.post, f'/v1/connections/{id_}/connect')).split('SHA256:')[1].split()[0]
        fails('unknown_host', pc.post, f'/v1/connections/{id_}/connect', hostKey='SHA256:wrong')
        fails('needs_password', pc.post, f'/v1/connections/{id_}/connect', hostKey='SHA256:' + key)
    fails('needs_password', pc.post, f'/v1/connections/{id_}/connect')
    fails('needs_password', pc.post, f'/v1/connections/{id_}/connect', password='wrong')
    pc.post(f'/v1/connections/{id_}/connect', password='test ž', save=True)
    shown = json.dumps(pc.get('/v1/connections'), ensure_ascii=False)
    assert 'test ž' not in shown, 'the API returns the password'
    source = pc.home / f'source-{port}'
    (source / 'deep/er').mkdir(parents=True)
    (source / 'empty').mkdir()
    big_file(source / 'big', 60 << 20, port)
    for i in range(60):
        (source / 'deep' / f'soubor {i} č').write_bytes(os.urandom(i * 100))
    pc.clean('copy', [source], (id_, '/'))
    same(snapshot(source, times=False), snapshot(top / source.name, times=False), skip=('mode', 'attributes'))
    back = pc.home / f'back-{port}'
    back.mkdir()
    pc.clean('copy', [(id_, '/' + source.name)], back)
    same(snapshot(source, times=False), snapshot(back / source.name, times=False), skip=('mode', 'attributes'))
    listing = pc.list('/' + source.name, id_)
    real = os.stat(top / source.name / 'big').st_mtime
    shown = listing['big']['modified'] / 1e9
    assert abs(shown - real) < 61, f'the time differs by {shown - real:.0f} s'
    pc.post('/v1/rename', fs=id_, **{'from': f'/{source.name}/big', 'to': f'/{source.name}/bigger'})
    assert (top / source.name / 'bigger').exists()
    pc.end()
    pc.start()
    assert 'bigger' in pc.list('/' + source.name, id_), 'the saved password does not work'
    mode = os.stat(pc.root / 'config/easyfile/connections.json').st_mode & 0o777
    assert mode == 0o600, oct(mode)
    pc.clean('delete', [(id_, '/' + source.name)])
    assert not (top / source.name).exists()


def connect_ftp(c):
    c.pc.post('/v1/connections', name='ftp', kind='ftp', address=f"127.0.0.1:{ftp_server(c, 'plain')}", user='tester')
    c.pc.post('/v1/connections/ftp/connect', password='test ž', save=True)


def test_resume_ftp_download(c):
    connect_ftp(c)
    resume_download(c, c.ftp / 'container', ('ftp', '/container'))


def test_edited_source_on_ftp_upload(c):
    disk = Disk(c, 32 << 20)
    c.ftp = disk.path
    connect_ftp(c)
    interrupted_edit(c, dst='ftp', disk=disk)


def test_ftp(c):
    ftp(c, 'ftp', ftp_server(c, 'plain'))


def test_ftp_with_tls(c):
    ftp(c, 'ftps', ftp_server(c, 'tls'), encrypted=True)
    pc = c.pc
    port = ftp_server(c, 'plain')
    plain = pc.post('/v1/connections', name='insists', kind='ftp', address=f'ftps://127.0.0.1:{port}', user='tester')['id']
    try:
        pc.post(f'/v1/connections/{plain}/connect', password='test ž')
        raise AssertionError('ftps:// went on without encryption')
    except Failure as failure:
        assert failure.code not in ('needs_password', 'unknown_host'), failure


def test_old_ftp(c):
    ftp(c, 'old', ftp_server(c, 'old'))
    local, remote = c.pc.home / 'left', ('old', '/')
    local.mkdir()
    (local / 'file').write_text('new')
    (c.ftp / 'file').write_text('old')
    log = c.logs / 'old.log'
    listings = log.read_bytes().splitlines().count(b'LIST')
    assert listings > 0
    for src, dst, name in [(local, remote, local / 'file'), (remote, local, ('old', '/file'))]:
        fails('unsupported', c.pc.post, '/v1/compare', left=location(src), right=location(dst))
        fails('unsupported', c.pc.start_job, 'sync', [name], dst, base=location(src))
    assert log.read_bytes().splitlines().count(b'LIST') == listings
    assert (local / 'file').read_text() == 'new' and (c.ftp / 'file').read_text() == 'old'


def test_damaged_disk_and_servers(c):
    if not importlib.util.find_spec('pyftpdlib'):
        raise SkipTest('pyftpdlib is not installed')
    c.ftp = c.run / 'ftp'
    c.ftp.mkdir()
    ftp = c.pc.post('/v1/connections', name='ftp', kind='ftp', address=f"127.0.0.1:{ftp_server(c, 'plain')}", user='tester')['id']
    c.pc.post(f'/v1/connections/{ftp}/connect', password='test ž')
    damaged_disk(c, {('box', c.remote): c.remote, (ftp, '/'): c.ftp})


def test_long_pause_on_servers(c):
    if not importlib.util.find_spec('pyftpdlib'):
        raise SkipTest('pyftpdlib is not installed')
    pc, disk = c.pc, Disk(c, 1, '-hold')
    c.ftp = disk.path
    ftp = pc.post('/v1/connections', name='ftp', kind='ftp', address=f"127.0.0.1:{ftp_server(c, 'plain')}", user='tester')['id']
    pc.post(f'/v1/connections/{ftp}/connect', password='test ž')
    big_file(pc.home / 'film', 64 << 20, 9)
    shutil.copy(pc.home / 'film', disk.data / 'film')
    for name in ('ssh-down', 'ftp-down', 'ssh-up', 'ftp-up'):
        (disk.data / name).mkdir()

    def pause(job):
        wait_for(lambda: pc.get(f"/v1/jobs/{job['id']}")['bytes']['done'], 'the first bytes')
        pc.post(f"/v1/jobs/{job['id']}/pause")
        pc.wait(job, {'paused'})

    jobs = [pc.start_job('copy', [('box', disk.path / 'film')], disk.path / 'ssh-down'),
            pc.start_job('copy', [(ftp, '/film')], disk.path / 'ftp-down')]
    for job in jobs:
        pause(job)
    # A blocked write stops a whole server, and nothing more could be downloaded from it.
    for to in [('box', disk.path / 'ssh-up'), (ftp, '/ftp-up')]:
        jobs.append(pc.start_job('copy', [pc.home / 'film'], to))
        pause(jobs[-1])
    disk.checkpoint()
    disk.release()
    time.sleep(33)
    for job in jobs:
        assert pc.get(f"/v1/jobs/{job['id']}")['state'] == 'paused'
        pc.post(f"/v1/jobs/{job['id']}/resume")
    for job in jobs:
        success(pc.wait(job))
    for copy in disk.data.glob('*-*/film'):
        assert digest(copy) == digest(pc.home / 'film'), copy
    assert len(list(disk.data.glob('*-*/film'))) == 4 and not leftovers(disk.data)
