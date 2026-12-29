# SPDX-License-Identifier: GPL-3.0-or-later
import os
from pathlib import Path
import shutil
import subprocess
from unittest import SkipTest

from files import big_file, digest
from machine import BACKEND, require, success, wait_for


def setup(c, test):
    if test == test_container:
        c.pc.start()


def test_systemd_unit(c):
    require('systemd-analyze')
    if Path('/proc/1/comm').read_text().strip() != 'systemd':
        raise SkipTest('systemd is not running')
    executable = c.pc.home / '.local/bin/easyfile-backend'
    executable.parent.mkdir(parents=True)
    executable.symlink_to(c.bin / 'easyfile-backend')
    service = BACKEND / 'packaging/easyfile-backend.service'
    subprocess.run(['systemd-analyze', '--user', 'verify', service], check=True, env=c.pc.env)


def test_container(c):
    engine = shutil.which('podman') or shutil.which('docker')
    if not engine:
        raise SkipTest('neither podman nor docker is installed')
    podman = Path(engine).name == 'podman'
    name = 'easyfile-e2e-' + os.urandom(8).hex()
    image = 'localhost/' + name
    data, state = c.run / 'share', c.run / 'state'
    data.mkdir()
    state.mkdir()
    pc = c.pc

    def command(*args, check=True, timeout=30):
        result = subprocess.run([engine, *args], stdout=subprocess.PIPE, text=True,
                                check=check, timeout=timeout)
        return result.stdout.strip()

    def remove_image():
        if command('images', '-q', image):
            command('rmi', image)

    def remove_container():
        if command('ps', '-aq', '--filter', f'name={name}'):
            with (c.logs / 'container.log').open('w') as log:
                subprocess.run([engine, 'logs', name], stdout=log, stderr=log, timeout=10)
            command('rm', '-f', name)

    c.stack.callback(remove_image)
    recipe = BACKEND / 'packaging/Dockerfile'
    ignore = ['--ignorefile', str(recipe) + '.dockerignore'] if podman else []
    command('build', '-q', '-f', recipe, *ignore, '-t', image, BACKEND, timeout=180)
    c.stack.callback(remove_container)
    namespace = ['--userns=keep-id'] if podman else []
    command('run', '-d', '--name', name, *namespace, '--user', f'{os.getuid()}:{os.getgid()}',
            '--read-only', '--cap-drop=ALL', '--security-opt=no-new-privileges',
            '-v', f'{data}:/srv/data', '-v', f'{state}:/state', '-p', '127.0.0.1::13279', image)
    address = command('port', name, '13279/tcp')
    assert address.startswith('127.0.0.1:'), address
    wait_for(lambda: (state / 'run/easyfile/backend.sock').is_socket(), 'container socket', 30)
    code = command('exec', name, '/easyfile-backend', 'pair').split()[1]
    box = pc.post('/v1/connections', kind='easyfile', name='box', address=address)['id']
    assert pc.post(f'/v1/connections/{box}/connect', code=code)['state'] == 'online'
    assert pc.info['key'] in command('exec', name, '/easyfile-backend', 'devices')
    assert any(p['path'] == '/srv/data' for p in pc.get('/v1/places', fs=box))
    assert pc.get('/v1/list', fs=box, path='/srv/data')['space']['total'] > 0

    big_file(pc.home / 'file', 96 << 20)
    expected = digest(pc.home / 'file')
    pc.clean('copy', [pc.home / 'file'], (box, '/srv/data'))
    assert digest(data / 'file') == expected
    (data / 'one').mkdir()
    (data / 'two').mkdir()
    (data / 'file').rename(data / 'one/file')
    before = pc.io()
    job = pc.clean('copy', [(box, '/srv/data/one/file')], (box, '/srv/data/two'))
    assert job['machine'] == box and pc.io() - before < 1 << 20
    assert digest(data / 'two/file') == expected
    pc.clean('trash', [(box, '/srv/data/two/file')])
    assert not (data / 'two/file').exists()
    assert [item['name'] for item in pc.get('/v1/trash', fs=box)] == ['file']
    undo = success(pc.wait(pc.post('/v1/undo')))
    assert undo['machine'] == box and digest(data / 'two/file') == expected
    assert digest(data / 'one/file') == expected
    pc.call('DELETE', f'/v1/connections/{box}')
