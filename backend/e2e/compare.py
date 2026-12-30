# SPDX-License-Identifier: GPL-3.0-or-later
import http.client
import json
import os
from pathlib import Path

from files import big_file, digest, leftovers
from machine import Machine, fails, location, success, wait_for
from network import slow_line
from pairing import pair
import servers


def setup(c, test):
    if test == test_compare_ftp:
        servers.setup(c, servers.test_ftp)
        servers.connect_ftp(c)
    elif test == test_compare_sftp:
        servers.setup(c, test)
    else:
        c.pc.start()
        c.nas = Machine(c, 'nas').start()
        if test in (test_compare_disconnected, test_sync_interrupted):
            c.peer, _ = slow_line(c, 256 << 10)
        else:
            pair(c.pc, c.nas)


def compare(pc, left, right, **options):
    body = dict(left=location(left), right=location(right), **options)
    with pc.request('POST', '/v1/compare', body) as response:
        assert response.status == 200, response.read()
        rows = {}
        done = None
        for line in response:
            row = json.loads(line)
            assert done is None, row
            if 'done' in row:
                done = row['done']
            elif 'progress' not in row:
                assert row['path'] not in rows
                rows[row['path']] = row
        assert done is not None, 'incomplete comparison'
        return rows, done


def test_compare_and_sync(c):
    pc, nas = c.pc, c.nas
    left, right = pc.home, ('nas', nas.home)
    for folder in (pc.home, nas.home):
        (folder / 'shared').mkdir()
        note = folder / 'shared/note'
        note.write_text('from here' if folder == pc.home else 'from away')
        os.utime(note, ns=(1, 1735459200123456789))
        (folder / 'shortcut').symlink_to('shared/note')
    (pc.home / 'new/sub').mkdir(parents=True)
    (pc.home / 'new/sub/ok').write_text('ok')
    (pc.home / 'new/sub/skip.tmp').write_text('skip')
    (nas.home / 'shared/return').write_text('other way')
    options = dict(leaveOut='*.TMP')
    rows, done = compare(pc, left, right, **options)
    assert set(rows) == {'new', 'shared/return'} and done['same'] == 2, (rows, done)
    assert rows['new']['leftOut'] and rows['new']['tree'] == dict(files=1, dirs=1, bytes=2)
    rows, done = compare(pc, left, right, content=True, **options)
    assert set(rows) == {'new', 'shared/note', 'shared/return'} and done['same'] == 1
    assert 'newer' not in rows['shared/note']
    seen = dict(source=rows['shared/note']['left'], dest=rows['shared/note']['right'])
    pushed = pc.clean('sync', [pc.home / 'shared/note', pc.home / 'new'], right,
                      base=location(left), seen={'shared/note': seen}, **options)
    assert pushed['base'] == location(left) and not (nas.home / 'new/sub/skip.tmp').exists()
    pc.clean('sync', [('nas', nas.home / 'shared/return')], left, base=location(right))
    for content in (True, False):
        rows, done = compare(pc, left, right, content=content, **options)
        assert not rows and done == dict(left=4, right=4, same=4), (rows, done)


def test_compare_disconnected(c):
    for i in range(40):
        (c.pc.home / str(i)).mkdir()
        (c.nas.home / str(i)).mkdir()
    body = dict(left=location(c.pc.home), right=location((c.peer, c.nas.home)), content=True)
    with c.pc.request('POST', '/v1/compare', body) as response:
        assert response.status == 200
        c.nas.crash()
        try:
            for line in response:
                assert 'done' not in json.loads(line), line
        except (http.client.IncompleteRead, ConnectionResetError):
            pass


def test_sync_interrupted(c):
    pc, nas = c.pc, c.nas
    target = (c.peer, nas.home)
    (pc.home / 'sub').mkdir()
    (nas.home / 'sub').mkdir()
    source = pc.home / 'sub/data'
    big_file(source, 32 << 20)
    job = pc.start_job('sync', [source], target, base=location(pc.home))
    endpoint = '/v1/jobs/' + job['id']
    wait_for(lambda: pc.get(endpoint)['bytes']['done'] >= 1 << 20, 'the first block')
    nas.crash()
    pc.wait(job, {'waiting'})
    nas.start()

    def resumed():
        state = pc.get(endpoint)
        return state['state'] == 'running' and 4 << 20 <= state['bytes']['done'] < 32 << 20

    wait_for(resumed, 'a resumed transfer')
    pc.crash()
    pc.start()
    success(pc.wait(job, timeout=100))
    assert digest(source) == digest(nas.home / 'sub/data') and not leftovers(nas.home)
    rows, done = compare(pc, pc.home, target, content=True)
    assert not rows and done == dict(same=1, left=1, right=1), (rows, done)


def server_copy(pc, folder, fs, root):
    (folder / 'dir').mkdir()
    left = pc.home / 'local'
    (left / 'dir').mkdir(parents=True)
    (folder / 'dir/note').write_text('old')
    (left / 'dir/note').write_text('replacement')
    (folder / 'dir/back').write_text('back')
    remote = (fs, root)
    rows, _ = compare(pc, left, remote, content=True)
    assert set(rows) == {'dir/note', 'dir/back'}, rows
    pc.clean('sync', [left / 'dir/note'], remote, base=location(left),
             seen={'dir/note': dict(source=rows['dir/note']['left'], dest=rows['dir/note']['right'])})
    pc.clean('sync', [(fs, root / 'dir/back')], left, base=location(remote))
    assert (folder / 'dir/note').read_text() == 'replacement'
    rows, done = compare(pc, left, remote, content=True)
    assert not rows and done['same'] == 2, (rows, done)


def test_compare_ftp(c):
    server_copy(c.pc, c.ftp, 'ftp', Path('/'))


def test_compare_sftp(c):
    server_copy(c.pc, c.remote, 'box', c.remote)
    left = c.pc.home / 'local'
    alias = c.run / 'alias'
    alias.symlink_to(c.remote)
    assert c.pc.get('/v1/stat', fs='box', path=str(alias))['real'] == str(c.remote)
    (left / 'broken').symlink_to('absent')
    (c.remote / 'broken').symlink_to('elsewhere')
    error = fails('invalid', c.pc.post, '/v1/compare',
                  left=location(('box', c.remote)), right=location(('box', alias)))
    assert 'overlap: ' in str(error), error
    rows, _ = compare(c.pc, left, ('box', alias), content=True)
    assert set(rows) == {'broken'} and rows['broken']['right']['target'] == 'elsewhere'
