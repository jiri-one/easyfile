# SPDX-License-Identifier: GPL-3.0-or-later
import io
import os
import random
import socket
import stat
import subprocess
import sys
import tarfile
import time
import zipfile

from files import big_file, leftovers, same, snapshot, tree
from machine import ENDED, Disk, Events, Failure, disk_path, fails, success, tmpfs


def setup(c, test):
    if test in (test_trash, test_undo):
        c.isolate_trash(c.pc)
    c.pc.start()


def test_info_and_errors(c):
    pc = c.pc
    assert pc.info['api'] == 1 and pc.info['home'] == str(c.pc.home) and pc.info['os'] == 'linux', pc.info
    fails('not_found', pc.get, '/v1/list', path=str(c.pc.home / 'missing'))
    fails('invalid', pc.get, '/v1/list', path='relative')
    fails('invalid', pc.get, '/v1/list', path=str(c.pc.home) + '/../home')
    fails('not_found', pc.get, '/v1/list', fs='nobody', path='/')
    fails('not_found', pc.get, '/v1/jobs/nothing')
    for body in ({}, {'kind': 'copy'}, {'kind': 'wrong', 'sources': [{'path': '/x'}]}, {'kind': 'copy', 'sources': [{'path': '/x'}]},
                 {'kind': 'copy', 'sources': [], 'dest': {'path': str(c.pc.home)}}):
        fails('invalid', pc.post, '/v1/jobs', **body)
    closed = pc.home / 'closed'
    closed.mkdir(mode=0)
    fails('denied', pc.get, '/v1/list', path=str(closed))
    closed.chmod(0o700)
    places = pc.get('/v1/places')
    assert {'path': str(c.pc.home), 'kind': 'home'} in places, places
    assert any(p['kind'] == 'root' for p in places), places


def test_listing_has_every_name(c):
    top = c.pc.home
    tree(top / 'a', 7)
    found = {os.fsencode(disk_path(name)): e for name, e in c.pc.list(top / 'a').items()}
    names = set(os.listdir(os.fsencode(top / 'a')))
    assert found.keys() == names, found.keys() ^ names
    for name, entry in found.items():
        info = os.lstat(os.path.join(os.fsencode(top / 'a'), name))
        kind = {stat.S_IFDIR: 'dir', stat.S_IFLNK: 'link', stat.S_IFREG: 'file'}[stat.S_IFMT(info.st_mode)]
        assert entry['kind'] == kind and entry['modified'] == info.st_mtime_ns, (name, entry, info)
        if kind == 'file':
            assert entry['size'] == info.st_size and entry['mode'] & 0o777 == info.st_mode & 0o777, (name, entry, oct(info.st_mode))


def test_linked_folder(c):
    pc, top = c.pc, c.pc.home
    (top / 'real/sub').mkdir(parents=True)
    (top / 'real/file').write_text('x')
    os.symlink('real', top / 'link')
    assert set(pc.list(top / 'link')) == {'sub', 'file'}
    assert pc.get('/v1/list', path=str(top / 'link'))['path'] == str(top / 'link')
    assert pc.call('GET', '/v1/content', query={'path': str(top / 'link/file')}, raw=True) == b'x'
    (top / 'to').mkdir()
    pc.clean('copy', [top / 'link/file'], top / 'to')
    pc.clean('copy', [top / 'real/file'], top / 'link/sub')
    assert (top / 'to/file').read_text() == (top / 'real/sub/file').read_text() == 'x'
    pc.clean('copy', [top / 'link'], top / 'to')
    assert os.readlink(top / 'to/link') == 'real'


def test_copy_keeps_everything(c):
    top = c.pc.home
    for seed in range(4):
        source, dest = top / f'source{seed}', top / f'dest{seed}'
        tree(source, seed)
        dest.mkdir()
        job = c.pc.clean('copy', [source], dest)
        same(snapshot(source), snapshot(dest / source.name))
        assert job['files']['done'] == job['files']['total'] and job['bytes']['done'] == job['bytes']['total'], job
        assert job['machine'] == 'local', job


@tmpfs
def test_copy_to_another_disk_keeps_everything(c):
    source = c.pc.home / 'source'
    tree(source, 11)
    (c.disk / 'cross').mkdir()
    c.pc.clean('copy', [source], c.disk / 'cross')
    same(snapshot(source), snapshot(c.disk / 'cross/source'), skip=('attributes',))


@tmpfs
def test_move_to_another_disk_and_back(c):
    source = c.pc.home / 'source'
    tree(source, 12)
    before = snapshot(source)
    (c.disk / 'moving').mkdir()
    c.pc.clean('move', [source], c.disk / 'moving')
    assert not source.exists()
    same(before, snapshot(c.disk / 'moving/source'), skip=('attributes',))
    c.pc.clean('move', [c.disk / 'moving/source'], source.parent)
    same(before, snapshot(source), skip=('attributes',))
    assert not (c.disk / 'moving/source').exists()


def test_move_on_one_disk_is_a_rename(c):
    top = c.pc.home
    (top / 'a').mkdir()
    (top / 'b').mkdir()
    big_file(top / 'a/file', 1 << 20)
    inode = os.stat(top / 'a/file').st_ino
    c.pc.clean('move', [top / 'a/file'], top / 'b', name='new.bin')
    assert os.stat(top / 'b/new.bin').st_ino == inode and not (top / 'a/file').exists()


def test_move_merges_folders(c):
    top = c.pc.home
    for side, names in (('a/x', 'one two'), ('b/x', 'two three')):
        (top / side / 'deep').mkdir(parents=True)
        for name in names.split():
            (top / side / 'deep' / name).write_text(side)
    c.pc.clean('move', [top / 'a/x'], top / 'b', conflicts='skip')
    left = {str(p.relative_to(top)): p.read_text() for p in top.rglob('*') if p.is_file()}
    assert left == {'a/x/deep/two': 'a/x', 'b/x/deep/one': 'a/x', 'b/x/deep/two': 'b/x', 'b/x/deep/three': 'b/x'}, left


def test_conflicts(c):
    top = c.pc.home
    for how in ('overwrite', 'skip', 'rename', 'newer'):
        a, b = top / how / 'a', top / how / 'b'
        a.mkdir(parents=True)
        b.mkdir()
        for name, old, new in (('older', 100, 200), ('newer', 200, 100), ('same', 100, 100)):
            (a / name).write_text('source')
            (b / name).write_text('destination')
            os.utime(a / name, (old, old))
            os.utime(b / name, (new, new))
        (a / 'free').write_text('source')
        job = c.pc.start_job('copy', [a / n for n in ('older', 'newer', 'same', 'free')], b, conflicts='ask')
        asked = c.pc.wait(job, {'asking'})
        assert sorted(x['path'] for x in asked['conflicts']) == ['newer', 'older', 'same'], asked
        assert all(x['source']['size'] == 6 and x['dest']['size'] == 11 for x in asked['conflicts']), asked
        assert not (b / 'free').exists(), 'wrote before the answer'
        c.pc.post(f"/v1/jobs/{job['id']}/answer", conflicts=how)
        success(c.pc.wait(job))
        texts = {p.name: p.read_text() for p in b.iterdir()}
        s, d = 'source', 'destination'
        if how == 'overwrite':
            assert texts == {'older': s, 'newer': s, 'same': s, 'free': s}, texts
        elif how == 'skip':
            assert texts == {'older': d, 'newer': d, 'same': d, 'free': s}, texts
        elif how == 'newer':
            assert texts == {'older': d, 'newer': s, 'same': d, 'free': s}, texts
        else:
            assert len(texts) == 7 and sorted(texts.values()) == [d] * 3 + [s] * 4 and texts['older'] == d, texts


def test_answer_for_single_files(c):
    top = c.pc.home
    for side in ('a', 'b'):
        (top / side / 'd').mkdir(parents=True)
        for name in ('one', 'two', 'three'):
            (top / side / 'd' / name).write_text(side)
    job = c.pc.start_job('copy', [top / 'a/d'], top / 'b', conflicts='ask')
    asked = c.pc.wait(job, {'asking'})
    assert sorted(x['path'] for x in asked['conflicts']) == ['d/one', 'd/three', 'd/two'], asked
    c.pc.post(f"/v1/jobs/{job['id']}/answer", conflicts='skip', files={'d/two': 'overwrite'})
    success(c.pc.wait(job))
    assert [(top / 'b/d' / n).read_text() for n in ('one', 'two', 'three')] == ['b', 'a', 'b']


def test_kinds_that_collide(c):
    top = c.pc.home
    (top / 'a').mkdir()
    (top / 'b/thing').mkdir(parents=True)
    (top / 'a/thing').write_text('file')
    (top / 'b/thing/inside').write_text('precious')
    job = c.pc.run('copy', [top / 'a/thing'], top / 'b', conflicts='overwrite')
    assert job['errorCount'] and (top / 'b/thing/inside').read_text() == 'precious', job
    (top / 'c/thing').mkdir(parents=True)
    (top / 'c/thing/new').write_text('new')
    (top / 'd').mkdir()
    (top / 'd/thing').write_text('precious')
    job = c.pc.run('copy', [top / 'c/thing'], top / 'd', conflicts='skip')
    success(job)
    assert (top / 'd/thing').read_text() == 'precious'


def test_impossible_jobs(c):
    top = c.pc.home
    (top / 'a/b').mkdir(parents=True)
    (top / 'a/file').write_text('text')
    for kind in ('copy', 'move'):
        for source, dest in ((top / 'a', top / 'a'), (top / 'a', top / 'a/b')):
            try:
                job = c.pc.run(kind, [source], dest, conflicts='overwrite')
                assert job['state'] == 'failed' or job['errorCount'], (kind, source, dest, job)
            except Failure as failure:
                assert failure.code == 'invalid', failure
        for how in ('overwrite', 'skip', 'rename', 'newer'):
            try:
                c.pc.run(kind, [top / 'a/file'], top / 'a', conflicts=how)
            except Failure as failure:
                assert failure.code in ('invalid', 'exists'), failure
            assert (top / 'a/file').read_text() == 'text', (kind, how)
    os.symlink(top / 'a', top / 'same')
    try:
        c.pc.run('copy', [top / 'a/file'], top / 'same', conflicts='overwrite')
    except Failure:
        pass
    assert (top / 'a/file').read_text() == 'text', 'copied over itself through a link'
    try:
        c.pc.run('move', [top / 'a/file'], top / 'same', conflicts='overwrite')
    except Failure:
        pass
    assert (top / 'a/file').read_text() == 'text', 'moved over itself through a link'
    hard = top / 'a/hard'
    os.link(top / 'a/file', hard)
    c.pc.run('copy', [top / 'a/file'], top / 'a', name='hard', conflicts='overwrite')
    assert (top / 'a/file').read_text() == 'text' and hard.read_text() == 'text'


def test_delete_never_follows_links(c):
    top = c.pc.home
    (top / 'precious').mkdir()
    (top / 'precious/file').write_text('x')
    (top / 'gone/deep').mkdir(parents=True)
    os.symlink(top / 'precious', top / 'gone/deep/link')
    os.symlink(top / 'precious', top / 'link')
    c.pc.clean('delete', [top / 'gone', top / 'link'])
    assert not (top / 'gone').exists() and not os.path.lexists(top / 'link')
    assert (top / 'precious/file').read_text() == 'x'
    fails('not_empty', c.pc.call, 'DELETE', '/v1/entry', query={'path': str(top / 'precious')})
    os.symlink(top / 'precious', top / 'again')
    c.pc.call('DELETE', '/v1/entry', query={'path': str(top / 'again')})
    assert (top / 'precious/file').exists() and not os.path.lexists(top / 'again')


@tmpfs
def test_partial_failure(c):
    top = c.pc.home
    (top / 'a/closed').mkdir(parents=True)
    for name in ('good', 'secret', 'closed/inside'):
        (top / 'a' / name).write_text(name)
    os.mkfifo(top / 'a/pipe')
    with socket.socket(socket.AF_UNIX) as sock:
        sock.bind(str(top / 'a/socket'))
    os.chmod(top / 'a/secret', 0)
    os.chmod(top / 'a/closed', 0)
    (top / 'b').mkdir()
    job = c.pc.run('copy', [top / 'a'], top / 'b')
    assert job['state'] == 'done' and job['errorCount'] >= 3, job
    assert (top / 'b/a/good').read_text() == 'good'
    assert not (top / 'b/a/secret').exists()
    os.chmod(top / 'a/secret', 0o600)
    os.chmod(top / 'a/closed', 0o700)
    c.pc.post(f"/v1/jobs/{job['id']}/retry")
    job = c.pc.wait(job)
    assert (top / 'b/a/secret').read_text() == 'secret' and (top / 'b/a/closed/inside').read_text() == 'closed/inside', job
    os.chmod(top / 'a/secret', 0)
    job = c.pc.run('move', [top / 'a'], c.disk)
    assert job['errorCount'] and (top / 'a/secret').exists(), job
    os.chmod(top / 'a/secret', 0o600)


def test_sparse_file_stays_sparse(c):
    top = c.pc.home
    with open(top / 'image', 'wb') as file:
        file.truncate(3 << 30)
        for place in (0, 1 << 30, (3 << 30) - 10):
            file.seek(place)
            file.write(b'0123456789')
    (top / 'to').mkdir()
    begin = time.monotonic()
    c.pc.clean('copy', [top / 'image'], top / 'to')
    took = time.monotonic() - begin
    assert os.stat(top / 'to/image').st_blocks * 512 < 1 << 20, os.stat(top / 'to/image')
    with open(top / 'to/image', 'rb') as file:
        for place in (0, 1 << 30, (3 << 30) - 10):
            file.seek(place)
            assert file.read(10) == b'0123456789'
    assert os.stat(top / 'to/image').st_size == 3 << 30 and took < 5, took


def test_trash(c):
    pc, top = c.pc, c.pc.home

    def mine():
        return pc.get('/v1/trash')

    names = [b'simple.txt', 'žluť %41 ?#'.encode(), b'latin-\xe9', b'new\nline', b'x' * 250]
    for name in names:
        with open(os.path.join(os.fsencode(top), name), 'wb') as file:
            file.write(name)
    (top / 'dir/deep').mkdir(parents=True)
    (top / 'dir/deep/file').write_text('deep')
    os.symlink(pc.root / 'data', top / 'link')
    everything = names + [b'dir', b'link']
    before = snapshot(top)
    pc.clean('trash', [os.path.join(os.fsencode(top), n) for n in everything])
    assert os.listdir(top) == []
    bin_ = pc.root / 'data/Trash'
    assert len(os.listdir(bin_ / 'files')) == len(everything) == len(os.listdir(bin_ / 'info')), os.listdir(bin_ / 'files')
    items = mine()
    assert {os.fsencode(disk_path(i['path'])) for i in items} == {os.path.join(os.fsencode(top), n) for n in everything}, items
    assert all(abs(i['deleted'] / 1e9 - time.time()) < 100 for i in items), items
    (top / 'simple.txt').write_text('a new one')
    ids = {os.fsencode(disk_path(i['path'])): i['id'] for i in items}
    first = os.path.join(os.fsencode(top), b'simple.txt')
    fails('exists', pc.post, '/v1/trash/restore', ids=[ids[first]])
    assert (top / 'simple.txt').read_text() == 'a new one', 'the restore replaced a newer file'
    os.unlink(top / 'simple.txt')
    left = [i['id'] for i in mine()]
    pc.post('/v1/trash/restore', ids=left)
    after = snapshot(top)
    before[b''].pop('modified')
    after[b''].pop('modified')
    same(before, after)
    assert mine() == []
    pc.clean('trash', [top / 'dir', top / 'simple.txt'])
    one = [i['id'] for i in mine() if i['name'] == 'dir']
    pc.post('/v1/trash/delete', ids=one)
    assert [i['name'] for i in mine()] == ['simple.txt']
    pc.post('/v1/trash/delete', ids=[i['id'] for i in mine()])
    assert mine() == [] and os.listdir(bin_ / 'files') == [] and os.listdir(bin_ / 'info') == []


def test_undo(c):
    pc, top = c.pc, c.pc.home
    (top / 'a').mkdir()
    (top / 'b').mkdir()
    (top / 'a/file').write_text('text')
    before = snapshot(top, times=False)

    def undo():
        success(pc.wait(pc.post('/v1/undo')))

    pc.post('/v1/rename', **{'from': str(top / 'a/file'), 'to': str(top / 'a/other')})
    assert (top / 'a/other').exists() and pc.get('/v1/undo')['kind'] == 'rename', pc.get('/v1/undo')
    undo()
    same(before, snapshot(top, times=False))
    pc.clean('move', [top / 'a/file'], top / 'b')
    undo()
    same(before, snapshot(top, times=False))
    pc.clean('copy', [top / 'a'], top / 'b')
    undo()
    same(before, snapshot(top, times=False))
    pc.clean('trash', [top / 'a'])
    undo()
    same(before, snapshot(top, times=False))
    pc.post('/v1/mkdir', path=str(top / 'new'))
    (top / 'new/written later').write_text('precious')
    pc.wait(pc.post('/v1/undo'))
    assert (top / 'new/written later').read_text() == 'precious'


def test_content(c):
    pc, top = c.pc, c.pc.home
    data = random.Random(5).randbytes(300_000)
    path = str(top / 'file')
    query = {'path': path, 'modified': 1234567890123456789, 'mode': 0o640}
    pc.call('PUT', '/v1/content', data, query)
    info = os.stat(path)
    assert (top / 'file').read_bytes() == data and info.st_mtime_ns == 1234567890123456789 and info.st_mode & 0o777 == 0o640
    fails('exists', pc.call, 'PUT', '/v1/content', b'other', {'path': path})
    assert (top / 'file').read_bytes() == data
    pc.call('PUT', '/v1/content', b'other', {'path': path, 'replace': 1})
    assert (top / 'file').read_bytes() == b'other'
    fails('not_found', pc.call, 'PUT', '/v1/content', b'x', {'path': str(top / 'none/file')})
    path = str(top / 'resumed')
    part = {'path': path, 'part': 'abc123', 'size': len(data)}
    assert pc.get('/v1/partial', path=path, part='abc123')['size'] == 0
    try:
        pc.call('PUT', '/v1/content', data[:100_000], {**part, 'offset': 0})
        raise AssertionError('a short body passed as complete')
    except Failure:
        pass
    assert not os.path.exists(path)
    have = pc.get('/v1/partial', path=path, part='abc123')['size']
    assert have == 100_000, have
    try:
        pc.call('PUT', '/v1/content', data[50_000:], {**part, 'offset': 50_000})
        raise AssertionError('a wrong offset passed')
    except Failure:
        pass
    have = pc.get('/v1/partial', path=path, part='abc123')['size']
    pc.call('PUT', '/v1/content', data[have:], {**part, 'offset': have})
    assert (top / 'resumed').read_bytes() == data and not leftovers(top)
    response = pc.request('GET', '/v1/content', query={'path': path}, headers={'Range': 'bytes=1000-1999'})
    assert response.status == 206 and response.read() == data[1000:2000]
    tag = response.getheader('ETag')
    assert tag, 'no ETag'
    os.utime(path, (5, 5))
    response = pc.request('GET', '/v1/content', query={'path': path}, headers={'Range': 'bytes=1000-1999', 'If-Range': tag})
    assert response.status == 200 and len(response.read()) == len(data), 'If-Range ignored a change'
    fails('not_found', pc.call, 'GET', '/v1/content', query={'path': str(top / 'none')})
    try:
        pc.call('GET', '/v1/content', query={'path': str(top)})
        raise AssertionError('read a folder')
    except Failure:
        pass
    os.mkfifo(top / 'pipe')
    try:
        pc.call('GET', '/v1/content', query={'path': str(top / 'pipe')}, timeout=3)
        raise AssertionError('read a pipe')
    except Failure:
        pass
    pc.call('DELETE', '/v1/partial', query={'path': path, 'part': 'abc123'})


def test_part_name_cannot_leave_the_folder(c):
    pc, top = c.pc, c.pc.home
    for part in ('../../evil', str(pc.root / 'evil'), '..', 'a/b', '\0'):
        params = {'path': str(top / 'file'), 'part': part, 'size': 10, 'offset': 0}
        fails('invalid', pc.call, 'PUT', '/v1/content', b'x', params)
    assert not list(c.run.rglob('*evil*')) and not leftovers(c.run)


def test_small_operations(c):
    pc, top = c.pc, c.pc.home
    pc.post('/v1/mkdir', path=str(top / 'new'))
    fails('exists', pc.post, '/v1/mkdir', path=str(top / 'new'))
    fails('not_found', pc.post, '/v1/mkdir', path=str(top / 'none/new'))
    pc.post('/v1/create', path=str(top / 'new/file'))
    fails('exists', pc.post, '/v1/create', path=str(top / 'new/file'))
    (top / 'other').write_text('other')
    fails('exists', pc.post, '/v1/rename', **{'from': str(top / 'other'), 'to': str(top / 'new/file')})
    assert (top / 'other').exists() and (top / 'new/file').stat().st_size == 0
    pc.post('/v1/rename', **{'from': str(top / 'other'), 'to': str(top / 'new/file'), 'replace': True})
    assert (top / 'new/file').read_text() == 'other'
    pc.post('/v1/symlink', path=str(top / 'link'), target='new/file')
    entry = pc.list(top)['link']
    assert entry['kind'] == 'link' and entry['target'] == 'new/file' and entry['targetKind'] == 'file', entry
    pc.post('/v1/attributes', path=str(top / 'new/file'), mode=0o600)
    assert (top / 'new/file').stat().st_mode & 0o777 == 0o600
    pc.post('/v1/attributes', path=str(top / 'new/file'), modified=99)
    assert (top / 'new/file').stat().st_mtime_ns == 99 and (top / 'new/file').stat().st_mode & 0o777 == 0o600
    size = pc.get('/v1/size', path=str(top))
    assert size['files'] >= 1 and size['bytes'] >= 5, size
    assert pc.post('/v1/localpath', path=str(top))['path'] == str(top)
    stat_ = pc.get('/v1/stat', path=str(top / 'link'))
    assert stat_['entry']['kind'] == 'link' and stat_['inode'] == os.lstat(top / 'link').st_ino and stat_['owner'], stat_


def test_events(c):
    pc, top = c.pc, c.pc.home
    events = Events(pc)
    events.watch(('local', top))
    event = events.change(top / 'file')
    assert event['location']['path'] == str(top), event
    (top / 'to').mkdir()
    job = pc.start_job('copy', [top / 'file'], top / 'to')
    end = events.until(lambda e: e['type'] == 'job' and e['job']['id'] == job['id'] and e['job']['state'] in ENDED)
    assert end['job']['state'] == 'done', end
    pc.call('DELETE', f"/v1/jobs/{job['id']}")
    events.until(lambda e: e['type'] == 'job_removed' and e['id'] == job['id'])
    previous = pc.clean('copy', [top / 'file'], top / 'to', conflicts='skip')
    late = Events(pc)
    late.until(lambda e: e['type'] == 'job' and e['job']['id'] == previous['id'])


def test_archives(c):
    pc, top = c.pc, c.pc.home
    tree(top / 'source', 21, 80)
    for end in ('.zip', '.tar.gz', '.tar.zst'):
        archive = top / f'pack{end}'
        pc.clean('pack', [top / 'source'], archive)
        if end == '.zip':
            with zipfile.ZipFile(archive) as packed:
                assert len(packed.infolist()) > 50
        elif end == '.tar.zst' and sys.version_info < (3, 14):
            assert len(subprocess.check_output(['tar', '-tf', archive]).splitlines()) > 50
        else:
            with tarfile.open(archive) as packed:
                assert len(packed.getmembers()) > 50
        out = top / f'out{end}'
        out.mkdir()
        pc.clean('unpack', [archive], out)
        left = snapshot(top / 'source', times=False, attributes=False, bits=0o777)
        right = snapshot(out / 'source', times=False, attributes=False)  # setuid from an archive must not come back
        if end == '.zip':
            for tree_ in (left, right):
                for entry in tree_.values():
                    entry.pop('mode', None)
        same(left, right)


def test_archive_cannot_write_outside(c):
    pc, top = c.pc, c.pc.home
    (top / 'victim').mkdir()
    with zipfile.ZipFile(top / 'evil.zip', 'w') as z:
        z.writestr('../victim/zip1', 'x')
        z.writestr(str(top / 'victim/zip2'), 'x')
        z.writestr('ok.txt', 'ok')
    with tarfile.open(top / 'evil.tar.gz', 'w:gz') as t:
        def add(name, data=b'x', link=None, kind=None):
            info = tarfile.TarInfo(name)
            if link is not None:
                info.type, info.linkname = kind or tarfile.SYMTYPE, link
                t.addfile(info)
            else:
                info.size = len(data)
                t.addfile(info, io.BytesIO(data))
        add('../victim/tar1')
        add(str(top / 'victim/tar2'))
        add('door', link='../../victim')
        add('door/tar3')
        add('hard', link='../victim/none', kind=tarfile.LNKTYPE)
        add('ok.txt', b'ok')
    for name in ('evil.zip', 'evil.tar.gz'):
        out = top / ('out-' + name) / 'deep'
        out.mkdir(parents=True)
        job = pc.run('unpack', [top / name], out)
        assert (out / 'ok.txt').read_text() == 'ok', (name, job)
        assert not (out.parent / 'victim').exists()
    assert os.listdir(top / 'victim') == [], os.listdir(top / 'victim')


def rename_only_case(pc, folder):
    old, new = folder / 'draft.txt', folder / 'Draft.txt'
    old.write_text('work in progress')
    inode = old.stat().st_ino
    pc.post('/v1/rename', **{'from': str(old), 'to': str(new)})
    assert list(pc.list(folder)) == ['Draft.txt'], os.listdir(folder)
    assert new.stat().st_ino == inode and new.read_text() == 'work in progress'
    success(pc.wait(pc.post('/v1/undo')))
    assert list(pc.list(folder)) == ['draft.txt'] and old.stat().st_ino == inode


def test_rename_only_case(c):
    rename_only_case(c.pc, c.pc.home)


def test_rename_only_case_where_names_ignore_it(c):
    rename_only_case(c.pc, Disk(c, 0, '-fold').path)


def test_rename_only_case_long_name(c):
    pc, disk = c.pc, Disk(c, 0, '-fold', '-refuse').path
    old, new = disk / ('a' * 255), disk / ('A' * 255)
    old.write_bytes(b'old')
    pc.post('/v1/rename', **{'from': str(old), 'to': str(new)})
    assert list(disk.iterdir()) == [new] and new.read_bytes() == b'old'


def test_rename_only_case_with_replace(c):
    pc, disk = c.pc, Disk(c, 0, '-fold').path
    old, new = disk / 'ALBUM', disk / 'album'
    old.mkdir()
    pc.post('/v1/rename', **{'from': str(old), 'to': str(new), 'replace': True})
    assert list(disk.iterdir()) == [new] and new.is_dir()


def test_two_names_become_one(c):
    pc, disk = c.pc, Disk(c, 0, '-fold').path
    for kind in ('copy', 'move'):
        source = pc.home / kind
        source.mkdir()
        (source / 'Plan.txt').write_text('first')
        (source / 'plan.txt').write_text('second')
        job = pc.run(kind, [source], disk)
        assert job['errorCount'] == 1 and job['errors'][0]['code'] == 'exists', job
        [arrived] = (disk / kind).iterdir()
        left = {file.name: file.read_text() for file in source.iterdir()}
        texts = {'Plan.txt': 'first', 'plan.txt': 'second'}
        assert arrived.read_text() == texts[arrived.name]
        if kind == 'move':
            del texts[arrived.name]
        assert left == texts


def test_idle_cpu_and_memory(c):
    pc = c.pc
    rest = pc.memory()
    tree(pc.home / 'work', 21, 500)
    (pc.home / 'copy').mkdir()
    pc.clean('copy', [pc.home / 'work'], pc.home / 'copy')
    pc.clean('pack', [pc.home / 'work'], pc.home / 'work.tar.zst')
    before = pc.cpu()
    time.sleep(3)
    used = pc.cpu() - before
    assert used < 0.05, f'{used} s of CPU in 3 s of doing nothing'
    assert rest < 25 and pc.memory() < 100, (rest, pc.memory())
    pc.end()
