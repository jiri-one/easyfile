# SPDX-License-Identifier: GPL-3.0-or-later
import base64
from concurrent.futures import ThreadPoolExecutor
import http.client
import json
import os
import socket
import ssl
import stat
import subprocess
import time

from files import tree
from machine import Failure, Machine, fails, require


def setup(c, test):
    c.pc.start()
    c.nas = Machine(c, 'nas').start()
    c.server = Machine(c, 'server').start()
    if test not in (test_stranger_gets_nothing, test_wrong_codes_end_the_pairing,
                    test_code_never_reaches_a_wrong_machine):
        pair(c.pc, c.nas)
        pair(c.pc, c.server)


def pair(pc, other):
    name = other.name
    address = f'127.0.0.1:{other.port}'
    connection = pc.post('/v1/connections', name=name, kind='easyfile', address=address)
    assert connection['id'] == name
    endpoint = f'/v1/connections/{name}/connect'
    fails('needs_code', pc.post, endpoint)
    code = other.post('/v1/pairing')['code']
    pc.post(endpoint, code=' ' + code.lower().replace('-', ' '))
    fails('wrong_code', pc.post, endpoint, code=code)
    pc.post(endpoint)
    state = next(c for c in pc.get('/v1/connections') if c['id'] == name)
    assert state['state'] == 'online', state


def raw(machine, token, method, path, body=None):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
    client = http.client.HTTPSConnection('127.0.0.1', machine.port, context=context, timeout=5)
    try:
        headers = {} if token is None else {'Authorization': f'Bearer {token}'}
        client.request(method, path, json.dumps(body) if isinstance(body, dict) else body, headers)
        response = client.getresponse()
        return response.status, response.read()
    finally:
        client.close()


def token(machine, connection):
    stored = json.loads((machine.root / 'config/easyfile/connections.json').read_text())
    return next(c['token'] for c in stored if c['id'] == connection)


def tickets(machine):
    return json.loads((machine.root / 'state/easyfile/identity.json').read_text()).get('Tickets')


def claims(token):
    payload = token.split('.')[1]
    return json.loads(base64.urlsafe_b64decode(payload + '=' * (-len(payload) % 4)))


def test_code_never_reaches_a_wrong_machine(c):
    require('openssl')
    pc, nas = c.pc, c.nas
    key, cert = c.run / 'key.pem', c.run / 'cert.pem'
    subprocess.run(['openssl', 'req', '-x509', '-newkey', 'ed25519', '-nodes', '-days', '1',
                    '-subj', '/CN=other', '-keyout', key, '-out', cert], check=True, capture_output=True)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    code = nas.post('/v1/pairing')['code']
    assert len(code.replace('-', '')) == 16

    def connection():
        with listener.accept()[0] as plain:
            plain.settimeout(5)
            try:
                with context.wrap_socket(plain, server_side=True) as secure:
                    return secure.recv(1)
            except ssl.SSLError as error:
                assert error.reason == 'SSLV3_ALERT_BAD_CERTIFICATE', error
                return b''

    with socket.create_server(('127.0.0.1', 0)) as listener, ThreadPoolExecutor(1) as pool:
        listener.settimeout(10)
        address = f'127.0.0.1:{listener.getsockname()[1]}'
        pc.post('/v1/connections', name='other', kind='easyfile', address=address)
        heard = pool.submit(connection)
        fails('wrong_code', pc.post, '/v1/connections/other/connect', code=code)
        assert not heard.result(), 'sent data to the wrong server'
    pc.call('DELETE', '/v1/connections/other')
    nas.call('DELETE', '/v1/pairing')


def test_a_machine_that_is_off(c):
    pc = c.pc
    c.nas.end()
    with socket.create_server(('127.0.0.1', c.nas.port)) as listener, ThreadPoolExecutor(1) as pool:
        listener.settimeout(10)
        began = time.monotonic()
        result = pool.submit(pc.list, c.nas.home, 'nas')
        with listener.accept()[0]:
            start = time.monotonic()
            pc.list(pc.home)
            assert time.monotonic() - start < 0.5
            try:
                result.result(20)
                raise AssertionError('got a directory from a silent machine')
            except Failure as error:
                assert error.code in ('offline', 'needs_code'), error
        assert time.monotonic() - began < 20
    pc.call('DELETE', '/v1/connections/nas')


def test_device_credentials(c):
    pc, nas = c.pc, c.nas
    bearer = token(pc, 'nas')
    assert claims(bearer)['sub'] == pc.info['key']
    path = '/v1/list?path=' + str(nas.home)
    assert raw(nas, bearer, 'GET', path)[0] == 200
    assert raw(nas, token(pc, 'server'), 'GET', path)[0] == 401
    for invalid in ('invalid', 'e30.e30.', 'e30.e30', 'e30.e30.AAAA'):
        assert raw(nas, invalid, 'GET', path)[0] == 401
    for config in (pc.root / 'config/easyfile/connections.json', nas.root / 'state/easyfile/identity.json'):
        assert stat.S_IMODE(config.stat().st_mode) == 0o600
    shown = json.dumps([pc.get('/v1/connections'), nas.get('/v1/devices')])
    assert bearer not in shown and bearer.split('.')[2] not in shown


def test_stranger_gets_nothing(c):
    nas = c.nas
    (nas.home / 'secret').write_text('secret')
    requests = [('GET', '/v1/info'), ('GET', '/v1/list?path=/'), ('GET', f"/v1/content?path={nas.home / 'secret'}"), ('GET', '/v1/jobs'),
                ('GET', '/v1/places'), ('GET', '/v1/events'), ('GET', '/v1/settings'), ('GET', '/v1/connections'), ('GET', '/v1/devices'),
                ('POST', '/v1/pairing'), ('DELETE', '/v1/pairing'), ('POST', '/v1/tickets'), ('POST', '/v1/jobs'), ('GET', '/v1/trash'),
                ('PUT', f"/v1/content?path={nas.home / 'evil'}"), ('DELETE', f"/v1/entry?path={nas.home / 'secret'}"), ('GET', '/'),
                ('GET', '/debug/pprof/'), ('POST', '/v1/pair')]
    for bearer in (None, '', 'x', 'a.b.c', 'A' * 43):
        for method, path in requests:
            status, data = raw(nas, bearer, method, path, {} if method == 'POST' else (b'x' if method == 'PUT' else None))
            assert status >= 400, (method, path, status)
            assert b'secret' not in data, (method, path, data[:200])
    assert not (nas.home / 'evil').exists() and (nas.home / 'secret').exists()
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname, context.verify_mode, context.maximum_version = False, ssl.CERT_NONE, ssl.TLSVersion.TLSv1_2
    try:
        with socket.create_connection(('127.0.0.1', nas.port), 5) as plain, context.wrap_socket(plain):
            raise AssertionError('TLS 1.2 passed')
    except ssl.SSLError:
        pass


def test_wrong_codes_end_the_pairing(c):
    pc, server = c.pc, c.server
    code = server.post('/v1/pairing')['code']
    wrong = code[:-1] + ('A' if code[-1] != 'A' else 'B')
    id_ = pc.post('/v1/connections', name='guess', kind='easyfile', address=f'127.0.0.1:{server.port}')['id']
    fails('wrong_code', pc.post, f'/v1/connections/{id_}/connect', code='nonsense')
    for _ in range(5):
        fails('wrong_code', pc.post, f'/v1/connections/{id_}/connect', code=wrong)
    fails('wrong_code', pc.post, f'/v1/connections/{id_}/connect', code=code)
    assert server.get('/v1/devices') == []
    pc.call('DELETE', f'/v1/connections/{id_}')


def test_pair_and_browse(c):
    pc, nas = c.pc, c.nas
    tree(nas.home / 'tree', 3, 60)
    left = {n: (e['kind'], e.get('size')) for n, e in pc.list(nas.home / 'tree', 'nas').items() if e['kind'] != 'dir'}
    right = {n: (e['kind'], e.get('size')) for n, e in nas.list(nas.home / 'tree').items() if e['kind'] != 'dir'}
    assert left == right
    device = nas.get('/v1/devices')
    assert len(device) == 1 and device[0]['id'] and device[0]['name'], device
    assert device[0]['id'] == pc.info['key']
    assert pc.get('/v1/devices') == [], 'pairing must work one way'
    place = {'fs': 'nas', 'path': str(nas.home / 'over the net')}
    pc.post('/v1/mkdir', **place)
    pc.post('/v1/rename', fs='nas', **{'from': place['path'], 'to': str(nas.home / 'renamed')})
    assert (nas.home / 'renamed').is_dir()
    fails('not_found', pc.get, '/v1/list', fs='nas', path=str(nas.home / 'nothing'))
    (nas.home / 'closed folder').mkdir(mode=0)
    fails('denied', pc.get, '/v1/list', fs='nas', path=str(nas.home / 'closed folder'))
    assert any(p['kind'] == 'home' and p['path'] == str(nas.home) for p in pc.get('/v1/places', fs='nas'))


def test_paired_machine_has_limits(c):
    nas = c.nas
    bearer = token(c.pc, 'nas')
    status, data = raw(nas, bearer, 'GET', '/v1/list?path=' + str(nas.home))
    assert status == 200, (status, data[:200])
    for method, path in (('GET', '/v1/settings'), ('PUT', '/v1/settings'), ('GET', '/v1/connections'), ('POST', '/v1/connections'),
                         ('GET', '/v1/ssh-hosts'), ('POST', '/v1/pairing'), ('GET', '/v1/devices'), ('DELETE', f"/v1/devices/{c.pc.info['key']}"),
                         ('POST', '/v1/localpath'), ('GET', '/v1/undo'), ('POST', '/v1/undo'), ('GET', '/v1/list?fs=other&path=/')):
        status, data = raw(nas, bearer, method, path, {'path': '/'} if method in ('POST', 'PUT') else None)
        assert status >= 400, (method, path, status, data[:200])
    job = {'kind': 'copy', 'sources': [{'fs': 'other', 'path': str(nas.home / 'file')}], 'dest': {'fs': 'local', 'path': str(nas.home)}}
    status, data = raw(nas, bearer, 'POST', '/v1/jobs', job)
    assert status >= 400, data[:300]


def test_ticket_cannot_be_abused(c):
    pc, nas = c.pc, c.nas
    top = nas.home / 'shared'
    top.mkdir()
    (nas.home / 'private').mkdir()
    (top / 'file').write_text('shared')
    (nas.home / 'private/file').write_text('PRIVATE')
    (nas.home / 'shared-not').write_text('PRIVATE')
    os.symlink(nas.home / 'private', top / 'door')
    owner = token(pc, 'nas')

    def ask(rights, *paths):
        status, data = raw(nas, owner, 'POST', '/v1/tickets', {'paths': [str(p) for p in paths], 'rights': rights})
        assert status < 300, data
        return json.loads(data)
    ticket = ask('read', top)
    bearer = ticket['token']
    info = claims(bearer)
    assert 6.9 * 86400 < info['exp'] - time.time() < 7.1 * 86400
    status, data = raw(nas, bearer, 'GET', f'/v1/content?path={top}/file')
    assert (status, data) == (200, b'shared'), (status, data)
    for path in (nas.home / 'private/file', top / 'door/file', nas.home / 'shared-not', f'{top}/../private/file', f'{top}/door/../../private/file'):
        for request in (f'/v1/content?path={path}', f'/v1/list?path={path}', f'/v1/list?path={os.path.dirname(path)}/'):
            status, data = raw(nas, bearer, 'GET', request)
            assert b'PRIVATE' not in data and (status >= 400 or b'"private"' not in data), (request, status, data[:200])
    for method, request, body in (('PUT', f'/v1/content?path={top}/new', b'x'), ('DELETE', f'/v1/entry?path={top}/file', None),
                                  ('POST', '/v1/mkdir', {'path': f'{top}/dir'}), ('GET', '/v1/jobs', None), ('GET', '/v1/events', None),
                                  ('POST', '/v1/tickets', {'paths': ['/'], 'rights': 'write'}), ('GET', '/v1/places', None), ('GET', '/v1/trash', None),
                                  ('POST', '/v1/jobs', {'kind': 'delete', 'sources': [{'path': str(top)}]}),
                                  ('POST', '/v1/search', {'path': str(top), 'name': 'file'}),
                                  ('POST', '/v1/rename', {'from': f'{top}/file', 'to': f'{top}/other'})):
        status, data = raw(nas, bearer, method, request, body)
        assert status >= 400, (method, request, status, data[:200])
    move = ask('move', top)['token']
    assert raw(nas, move, 'DELETE', f"/v1/entry?path={nas.home / 'private/file'}")[0] >= 400
    assert raw(nas, move, 'DELETE', f'/v1/entry?path={top}/door/file')[0] >= 400
    assert raw(nas, move, 'PUT', f'/v1/content?path={top}/new', b'x')[0] >= 400
    write = ask('write', top)['token']
    assert raw(nas, write, 'PUT', f'/v1/content?path={top}/door/evil', b'x')[0] >= 400
    assert raw(nas, write, 'PUT', f'/v1/content?path={top}/../evil', b'x')[0] >= 400
    assert (top / 'file').read_text() == 'shared' and not (top / 'new').exists() and not (top / 'dir').exists()
    assert os.listdir(nas.home / 'private') == ['file'] and not (nas.home / 'evil').exists()
    raw(nas, owner, 'DELETE', f"/v1/tickets/{ticket['id']}")
    assert raw(nas, bearer, 'GET', f'/v1/content?path={top}/file')[0] == 401


def test_other_key_at_the_same_address(c):
    pc, server = c.pc, c.server
    server.end()
    identity = server.root / 'state/easyfile/identity.json'
    identity.rename(identity.with_suffix('.saved'))
    server.start()
    fails('host_key_changed', pc.get, '/v1/list', fs='server', path=str(server.home))
    server.end()
    identity.with_suffix('.saved').replace(identity)
    server.start()
    pc.list(server.home, 'server')


def test_forgotten_machine_is_out(c):
    pc, nas = c.pc, c.nas
    top, old = nas.home / 'given', token(pc, 'nas')
    top.mkdir()
    status, data = raw(nas, old, 'POST', '/v1/tickets', {'paths': [str(top)], 'rights': 'read'})
    ticket = json.loads(data)['token']
    assert raw(nas, ticket, 'GET', f'/v1/list?path={top}')[0] == 200
    nas.call('DELETE', f"/v1/devices/{nas.get('/v1/devices')[0]['id']}")
    assert raw(nas, ticket, 'GET', f'/v1/list?path={top}')[0] == 401 == raw(nas, old, 'GET', f'/v1/list?path={top}')[0]
    try:
        pc.list(nas.home, 'nas')
        raise AssertionError('it still gets in')
    except Failure as failure:
        assert failure.code in ('needs_code', 'unauthorized'), failure
    code = nas.post('/v1/pairing')['code']
    pc.post('/v1/connections/nas/connect', code=code)
    pc.list(nas.home, 'nas')
