# SPDX-License-Identifier: GPL-3.0-or-later
import json
import os
from pathlib import Path
import random
import shutil
import signal
import socket
import socketserver
import threading
import time

from files import big_file, digest, leftovers, same, snapshot, tree, wire
from jobs import damaged_disk, edit_preserving_date, interrupted_edit
from machine import Disk, Events, Machine, fails, mounts, require, success, wait_for
from pairing import pair, raw, tickets, token
from search import found


def setup(c, test):
    c.nas, c.server = Machine(c, 'nas'), Machine(c, 'server')
    if test == test_remote_trash_and_search:
        c.isolate_trash(c.nas)
    if test in (test_mounted_files, test_mount_when_the_machine_is_away, test_no_mount_after_the_end):
        require('fusermount3')
        (c.nas.home / 'media').mkdir()
        big_file(c.nas.home / 'media/film', 104 << 20, 90)
    c.pc.start()
    c.nas.start()
    c.server.start()
    if test in (test_slow_folder_transfer, test_stalled_line):
        return
    pair(c.pc, c.nas)
    pair(c.pc, c.server)


def slow_line(c, block):
    flows = threading.Event()
    flows.set()

    def pump(source, target):
        try:
            while data := source.recv(block):
                time.sleep(0.01)
                flows.wait()
                target.sendall(data)
            target.shutdown(socket.SHUT_WR)
        except OSError:
            pass  # The other direction can still bring an answer.

    class Relay(socketserver.BaseRequestHandler):
        def handle(self):
            with socket.create_connection(('127.0.0.1', c.nas.port)) as other:
                for stream in (self.request, other):
                    stream.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
                back = threading.Thread(target=pump, args=(other, self.request), daemon=True)
                back.start()
                pump(self.request, other)
                back.join()

    class Proxy(socketserver.ThreadingTCPServer):
        request_queue_size = 64
        daemon_threads = True

    relay = c.stack.enter_context(Proxy(('127.0.0.1', 0), Relay))
    thread = threading.Thread(target=relay.serve_forever)
    thread.start()
    c.stack.callback(thread.join)
    c.stack.callback(relay.shutdown)
    address = f'127.0.0.1:{relay.server_address[1]}'
    peer = c.pc.post('/v1/connections', name='slow', kind='easyfile', address=address)['id']
    c.pc.post(f'/v1/connections/{peer}/connect', code=c.nas.post('/v1/pairing')['code'])
    return peer, flows


def test_slow_folder_transfer(c):
    pc, nas = c.pc, c.nas
    peer, _ = slow_line(c, 256 << 10)
    source, target, back = pc.home / 'tree', nas.home / 'tree', pc.home / 'back'
    back.mkdir()
    for i in range(200):
        folder = source / str(i)
        folder.mkdir(parents=True)
        (folder / 'file').write_text(str(i))
    start = time.monotonic()
    pc.clean('copy', [source], (peer, nas.home))
    before = (target / '0/file').stat()
    pc.clean('copy', [source], (peer, nas.home), conflicts='newer')
    assert before.st_ino == (target / '0/file').stat().st_ino
    pc.clean('move', [(peer, target)], back)
    elapsed = time.monotonic() - start
    assert not target.exists()
    same(wire(source), wire(back / 'tree'))
    # Six serial passes would spend at least 24 seconds just waiting for replies.
    assert elapsed < 18, f'{elapsed:.2f} seconds for 200 folders at 20 ms'


def test_stalled_line(c):
    pc, nas = c.pc, c.nas
    peer, flows = slow_line(c, 1024)
    source = pc.home / 'small'
    source.mkdir()
    for i in range(1000):
        (source / str(i)).write_bytes(random.randbytes(4096))
    job = pc.start_job('copy', [source], (peer, nas.home))
    wait_for(lambda: pc.get(f"/v1/jobs/{job['id']}")['bytes']['done'], 'the first bytes')
    flows.clear()
    time.sleep(12)
    flows.set()
    success(pc.wait(job))
    same(wire(source), wire(nas.home / 'small'))


def test_up_and_down(c):
    pc, nas = c.pc, c.nas
    tree(pc.home / 'up', 31)
    pc.clean('copy', [pc.home / 'up'], ('nas', nas.home))
    same(wire(pc.home / 'up'), wire(nas.home / 'up'))
    (pc.home / 'down').mkdir()
    pc.clean('copy', [('nas', nas.home / 'up')], pc.home / 'down')
    same(wire(pc.home / 'up'), wire(pc.home / 'down/up'))
    shutil.rmtree(pc.home / 'down/up')
    pc.clean('move', [('nas', nas.home / 'up')], pc.home / 'down')
    assert not (nas.home / 'up').exists()
    same(wire(pc.home / 'up'), wire(pc.home / 'down/up'))


def test_copy_inside_one_machine_stays_there(c):
    pc, nas = c.pc, c.nas
    (nas.home / 'inside/a').mkdir(parents=True)
    (nas.home / 'inside/b').mkdir()
    big_file(nas.home / 'inside/a/big', 128 << 20, 5)
    before = pc.io()
    job = pc.clean('copy', [('nas', nas.home / 'inside/a')], ('nas', nas.home / 'inside/b'))
    moved = pc.io() - before
    assert job['machine'] == 'nas', job
    same(snapshot(nas.home / 'inside/a'), snapshot(nas.home / 'inside/b/a'))
    assert moved < 20 << 20, f'{moved >> 20} MiB went through the PC'


def test_between_machines_goes_direct(c):
    pc, nas, server = c.pc, c.nas, c.server
    (nas.home / 'direct').mkdir()
    tree(nas.home / 'direct/tree', 41)
    big_file(nas.home / 'direct/big', 130 << 20, 6)
    before = pc.io()
    job = pc.clean('copy', [('nas', nas.home / 'direct')], ('server', server.home))
    moved = pc.io() - before
    same(wire(nas.home / 'direct'), wire(server.home / 'direct'))
    assert moved < 20 << 20, f'{moved >> 20} MiB went through the PC'
    assert job['machine'] in ('server', 'nas'), job
    wait_for(lambda: not tickets(nas) and not tickets(server), 'ticket removal')


def test_refused_upload(c):
    pc, nas = c.pc, c.nas
    big_file(pc.home / 'refused', 104 << 20, 83)
    (nas.home / 'closed').mkdir(mode=0o555)
    job = pc.run('copy', [pc.home / 'refused'], ('nas', nas.home / 'closed'), timeout=20)
    assert (job['state'] == 'failed' or job['errorCount'] == 1) and job['errors'][-1]['code'] == 'denied', job
    response = pc.request('PUT', '/v1/content', b'x' * (50 << 20), {'fs': 'nas', 'path': str(nas.home / 'closed/file')})
    assert response.status == 403, response.read()
    os.unlink(pc.home / 'refused')


def test_conflict_across_machines(c):
    pc, nas, server = c.pc, c.nas, c.server
    for machine in (nas, server):
        (machine.home / 'clash').mkdir()
        (machine.home / 'clash/file').write_text(machine.name)
    job = pc.start_job('copy', [('nas', nas.home / 'clash')], ('server', server.home), conflicts='ask')
    asked = pc.wait(job, {'asking'})
    assert [x['path'] for x in asked['conflicts']] == ['clash/file'], asked
    pc.post(f"/v1/jobs/{job['id']}/answer", conflicts='overwrite')
    success(pc.wait(job))
    assert (server.home / 'clash/file').read_text() == 'nas'


def test_remote_trash_and_search(c):
    pc, nas = c.pc, c.nas
    (nas.home / 'bin').mkdir()
    (nas.home / 'bin/needle.txt').write_text('text')
    pc.clean('trash', [('nas', nas.home / 'bin/needle.txt')])
    items = pc.get('/v1/trash', fs='nas')
    assert [i['name'] for i in items] == ['needle.txt'], items
    pc.post('/v1/trash/restore', fs='nas', ids=[items[0]['id']])
    assert (nas.home / 'bin/needle.txt').read_text() == 'text'
    before = pc.io()
    results, done = found(pc, nas.home / 'bin', 'nas', text={'pattern': 'tex'})
    assert list(results) == ['needle.txt'] and results['needle.txt']['line'] == 1 and done['files'] == 1, (results, done)
    assert pc.io() - before < 1 << 20
    fails('invalid', found, pc, nas.home, 'nas', name={'pattern': '(', 'regexp': True})


def test_events_from_another_machine(c):
    pc, nas = c.pc, c.nas
    (nas.home / 'watched').mkdir()
    events = Events(pc)
    events.watch(('nas', nas.home / 'watched'))
    event = events.change(nas.home / 'watched/new')
    assert event['location'] == {'fs': 'nas', 'path': str(nas.home / 'watched')}, event


def test_mounted_files(c):
    pc, nas = c.pc, c.nas
    (nas.home / 'media/žluť.txt').write_text('text')
    path = pc.post('/v1/localpath', fs='nas', path=str(nas.home / 'media/film'))['path']
    assert digest(path) == digest(nas.home / 'media/film')
    rng = random.Random(1)
    with open(path, 'rb') as a, open(nas.home / 'media/film', 'rb') as b:
        for _ in range(100):
            place, size = rng.randrange(104 << 20), rng.randrange(200_000)
            a.seek(place)
            b.seek(place)
            assert a.read(size) == b.read(size), place
    top = os.path.dirname(path)
    assert sorted(os.listdir(top)) == ['film', 'žluť.txt'], os.listdir(top)
    assert Path(top, 'žluť.txt').read_text() == 'text'
    with open(top + '/žluť.txt', 'w') as file:
        file.write('changed by a local program')
    assert (nas.home / 'media/žluť.txt').read_text() == 'changed by a local program'
    with open(top + '/new', 'wb') as file:
        file.write(b'x' * 3_000_000)
    assert (nas.home / 'media/new').read_bytes() == b'x' * 3_000_000
    with open(top + '/new', 'ab') as file:
        file.write(b'end')
    assert (nas.home / 'media/new').read_bytes()[-4:] == b'xend' and (nas.home / 'media/new').stat().st_size == 3_000_003
    os.rename(top + '/new', top + '/newer')
    os.mkdir(top + '/folder')
    os.unlink(top + '/newer')
    os.rmdir(top + '/folder')
    assert sorted(os.listdir(nas.home / 'media')) == ['film', 'žluť.txt']
    try:
        (Path(top) / 'missing').read_bytes()
        raise AssertionError('opened a missing file')
    except FileNotFoundError:
        pass


def test_mount_when_the_machine_is_away(c):
    pc, nas = c.pc, c.nas
    path = pc.post('/v1/localpath', fs='nas', path=str(nas.home / 'media'))['path']
    nas.crash()
    begin = time.monotonic()
    try:
        os.listdir(path)
        with open(path + '/film', 'rb') as stream:
            stream.read(100)
    except OSError:
        pass
    took = time.monotonic() - begin
    listed = time.monotonic()
    pc.get('/v1/list', path=str(pc.home))
    listed = time.monotonic() - listed
    nas.start()
    assert took < 15 and listed < 1, (took, listed)
    assert 'film' in pc.list(nas.home / 'media', 'nas')


def test_no_mount_after_the_end(c):
    pc = c.pc
    pc.post('/v1/localpath', fs='nas', path=str(c.nas.home / 'media'))
    assert list(mounts(c.run))
    pc.end()
    left = list(mounts(c.run))
    assert not left, left
    pc.start()
    pc.post('/v1/localpath', fs='nas', path=str(c.nas.home / 'media'))
    pc.crash()
    dead = list(mounts(c.run))
    if dead:
        shown = c.nas.list(os.path.dirname(dead[0]))
        assert os.path.basename(dead[0]) in shown, 'a dead mount hides the whole folder around it'
    pc.start()
    path = pc.post('/v1/localpath', fs='nas', path=str(c.nas.home / 'media'))['path']
    assert 'film' in os.listdir(path), 'the mount does not work after a crash'


def test_goes_on_without_the_pc(c):
    pc, nas = c.pc, c.nas
    disk = Disk(c, 8 << 20)
    source = nas.home / 'work'
    source.mkdir()
    for i in range(4):
        big_file(source / str(i), 24 << 20, 60 + i)
    before = wire(source)
    job = pc.start_job('move', [('nas', source)], ('server', disk.path))
    disk.checkpoint()
    pc.wait(job, {'running'})
    pc.crash()
    disk.release()
    wait_for(lambda: not source.exists(), 'move without the PC', timeout=60)
    same(before, wire(disk.path / 'work'))
    pc.start()
    success(pc.wait(job, timeout=20))


def cut(c, victim, kind):
    pc, nas = c.pc, c.nas
    disk = Disk(c, 8 << 20)
    source = nas.home / 'work'
    source.mkdir()
    for i in range(3):
        big_file(source / str(i), 32 << 20, 70 + i)
    tree(source / 'tree', 71, 60)
    before = wire(source)
    job = pc.start_job(kind, [('nas', source)], ('server', disk.path))
    for after in (24 << 20, 0):
        disk.checkpoint()
        pc.wait(job, {'running'})
        disk.interrupt(victim, after)
        pc.wait(job, {'waiting'})
        victim.start()
    success(pc.wait(job, timeout=100))
    same(before, wire(disk.path / 'work'))
    assert not leftovers(disk.data)
    if kind == 'move':
        assert not source.exists()


def test_edited_source_on_upload(c):
    interrupted_edit(c, dst='nas', kind='copy')


def test_edited_source_on_download(c):
    interrupted_edit(c, src='nas')


def test_edited_source_after_completed_copy(c):
    pc, disk = c.pc, Disk(c, 32 << 20)
    first, folder = pc.home / 'first', pc.home / disk.path.name
    first.write_bytes(b'initial')
    folder.mkdir()
    big_file(folder / 'large', 48 << 20)
    job = pc.start_job('move', [first, folder], ('nas', disk.path.parent))
    disk.checkpoint()
    wait_for(lambda: (disk.path.parent / 'first').is_file(), 'first file')
    disk.confirmed(pc, job)
    assert disk.saved.get('Count', 0) >= 1, disk.saved
    disk.interrupt(pc)
    edit_preserving_date(first)
    pc.start()
    success(pc.wait(job))
    assert (disk.path.parent / 'first').read_bytes() == b'changed'
    assert not first.exists() and not folder.exists()


def test_source_machine_crashes(c):
    cut(c, c.nas, 'copy')


def test_target_machine_crashes(c):
    cut(c, c.server, 'move')


def test_long_pause(c):
    pc, nas, server = c.pc, c.nas, c.server
    disk = Disk(c, 1)
    for machine in (pc, nas):
        big_file(machine.home / 'film', 64 << 20, 80)
    film = nas.home / 'film'
    copies = {'up': (pc.home / 'film', 'nas'), 'down': (('nas', film), 'local'), 'direct': (('nas', film), 'server')}
    jobs = []
    for name, (source, place) in copies.items():
        (disk.data / name).mkdir()
        jobs.append(pc.start_job('copy', [source], (place, disk.path / name)))
    disk.checkpoint()
    for job in jobs:
        wait_for(lambda: pc.get(f"/v1/jobs/{job['id']}")['bytes']['done'], 'the first bytes')
        pc.post(f"/v1/jobs/{job['id']}/pause")
        pc.wait(job, {'paused'})
    disk.release()
    # Longer than a machine waits for the next bytes of an upload.
    time.sleep(33)
    for job in jobs:
        assert pc.get(f"/v1/jobs/{job['id']}")['state'] == 'paused'
        pc.post(f"/v1/jobs/{job['id']}/resume")
    for job in jobs:
        success(pc.wait(job))
    for name, machine in (('up', pc), ('down', nas), ('direct', nas)):
        same(wire(machine.home / 'film'), wire(disk.path / name / 'film'))
    assert not leftovers(disk.data)


def test_damaged_disk(c):
    damaged_disk(c, {('nas', c.nas.home): c.nas.home})


def test_deleted_files_on_a_cached_disk(c):
    # A deleted file can leave its last write error on the whole disk.
    pc = c.pc
    disk = Disk(c, 1 << 20, '-cache')
    big_file(pc.home / 'film', 128 << 20)
    for name, place in (('local', 'local'), ('remote', 'nas')):
        (disk.data / name).mkdir()
        job = pc.start_job('copy', [pc.home / 'film'], (place, disk.path / name))
        disk.checkpoint()
        pc.post(f"/v1/jobs/{job['id']}/pause")
        disk.release(128 << 20)
        pc.wait(job, {'paused'})
        (disk.path / 'draft').write_bytes(b'draft')
        (disk.path / 'draft').unlink()
        pc.post(f"/v1/jobs/{job['id']}/resume")
        success(pc.wait(job))
        same(wire(pc.home / 'film'), wire(disk.path / name / 'film'))


def test_lost_writes_behind_fuse(c):
    pc, disk = c.pc, Disk(c, 0, '-lost')
    for kind, place in (('move', 'local'), ('copy', 'nas'), ('move', 'nas')):
        source = pc.home / f'{kind} to {place}'
        source.mkdir()
        for i in range(40):
            (source / f'{i}').write_bytes(bytes([i]) * 4000)
        (source / 'lost').write_bytes(b'photo')
        done = pc.wait(pc.start_job(kind, [source], (place, disk.path)))
        assert [e['path'] for e in done['errors']] == [str(disk.path / source.name / 'lost')], done
        assert (source / 'lost').read_bytes() == b'photo'
        assert len(list(source.iterdir())) == (1 if kind == 'move' else 41)
        assert len(list((disk.path / source.name).iterdir())) == 40 and not leftovers(disk.data)


def test_crash_during_small_files(c):
    pc, nas, server = c.pc, c.nas, c.server
    disk = Disk(c, 4096)
    source = nas.home / 'small'
    source.mkdir()
    for i in range(32):
        (source / f'item-{i}').write_bytes(bytes([i]) * 4096)
    expected = wire(source)
    job = pc.start_job('move', [('nas', source)], ('server', disk.path))
    disk.checkpoint()
    wait_for(lambda: leftovers(disk.data), 'a file held by the disk')
    disk.interrupt(server)
    server.start()
    success(pc.wait(job))
    same(expected, wire(disk.path / 'small'))
    assert not leftovers(disk.data) and not source.exists()


def test_crash_while_the_target_is_busy(c):
    pc, disk = c.pc, Disk(c, 24 << 20)
    film = pc.home / 'film'
    big_file(film, 64 << 20)
    job = pc.start_job('copy', [film], ('nas', disk.path))
    disk.checkpoint()
    disk.confirmed(pc, job)
    place = disk.saved['Parts']
    assert max(place.values()) > 16 << 20, place
    # The paused disk still holds the first upload, so the next run only waits.
    for _ in range(3):
        pc.crash()
        pc.start()
        pc.wait(job, {'waiting'})
        time.sleep(2)
        record = pc.root / 'state/easyfile/jobs' / (job['id'] + '.json')
        assert json.loads(record.read_text())['Confirmed']['Parts'] == place
    disk.release()
    success(pc.wait(job))
    assert digest(disk.path / 'film') == digest(film) and not leftovers(disk.data)


def power_cut(c, kind, stop):
    pc, nas = c.pc, c.nas
    disk = Disk(c, 8 << 20)
    source, target = pc.home / 'work', disk.data / 'work'
    source.mkdir()
    big_file(source / '001-large', 64 << 20)
    for i in range(300):
        (source / f'{i:03d}-item').write_bytes(bytes([1 + i % 255]) * 4096)
    expected = wire(source)
    dest = disk.path if stop == 'local' else ('nas', disk.path)
    job = pc.start_job(kind, [source], dest)
    route = f"/v1/jobs/{job['id']}"
    record = pc.root / 'state/easyfile/jobs' / (job['id'] + '.json')

    disk.checkpoint()
    pc.post(route + '/pause')
    disk.release(22 << 20)
    wait_for(lambda: json.loads(record.read_text()).get('Confirmed', {}).get('Parts'), 'flushed prefix')
    pc.post(route + '/resume')
    disk.checkpoint()
    if stop == 'both':
        pc.process.kill()
    disk.interrupt(pc if stop == 'local' else nas)
    if stop == 'both':
        pc.crash()

    point = json.loads(record.read_text())['Confirmed']
    marker, unsure = point.get('Next', '~'), point.get('Except', {})
    assert marker <= 'work/001-large' or 'work/001-large' in unsure, point
    lost = tail = 0
    for file in target.iterdir():
        if file.name.endswith('.part'):
            start = point['Parts'].get(file.name.split('.')[-2], 0)
            tail += file.stat().st_size - start
        elif (name := f'work/{file.name}') >= marker or name in unsure:
            start = 0
            lost += 1
        else:
            continue
        info = file.stat()
        with file.open('r+b') as out:
            out.seek(start)
            out.write(bytes(info.st_size - start))
        os.utime(file, ns=(info.st_atime_ns, info.st_mtime_ns))
    assert tail > 0 and (lost > 0 or marker == '~'), (lost, tail)
    if stop != 'local':
        nas.start()
    if stop != 'receiver':
        pc.start()
    success(pc.wait(job))
    same(expected, wire(target))
    assert not leftovers(disk.data)
    if kind == 'move':
        assert not source.exists()
    else:
        same(expected, wire(source))


def test_power_cut_local_copy(c):
    power_cut(c, 'copy', 'local')


def test_power_cut_on_receiver_copy(c):
    power_cut(c, 'copy', 'receiver')


def test_power_cut_on_receiver_move(c):
    power_cut(c, 'move', 'receiver')


def test_power_cut_on_both_copy(c):
    power_cut(c, 'copy', 'both')


def test_power_cut_on_both_move(c):
    power_cut(c, 'move', 'both')


def interrupted_moves(c, *flags):
    pc, nas, server = c.pc, c.nas, c.server
    rng = random.Random(23)
    intervals = [rng.randrange(2 << 20, 5 << 20) for _ in range(20)]
    disk = Disk(c, intervals[0], *flags)
    source, target = nas.home / 'inbox', disk.data / 'inbox'
    source.mkdir()
    for index in range(36):
        big_file(source / str(index), 3 << 20, index)
    before = wire(source)
    job = pc.start_job('move', [('nas', source)], ('server', disk.path))
    for number, after in enumerate(intervals[1:] + [0], start=1):
        disk.checkpoint()
        if number == 1:
            assert pc.wait(job, {'running'})['machine'] == 'server'
            running, = server.get('/v1/jobs')
        try:
            disk.confirmed(server, running)
            idle = 0
        except AssertionError:
            # A run can spend its few bytes on a file that was finished after the last flush.
            idle += 1
            assert idle < 3
        disk.interrupt(server, after)
        for name, entry in before.items():
            if name:
                paths = [folder / os.fsdecode(name) for folder in (target, source)]
                copies = [digest(file) for file in paths if file.exists()]
                assert copies and all(d == entry['digest'] for d in copies), (number, name)
        server.start()
    success(pc.wait(job))
    same(before, wire(target))
    assert not source.exists() and not leftovers(disk.data)
    wait_for(lambda: not tickets(nas), 'move ticket removal')


def test_interrupted_moves(c):
    interrupted_moves(c)


def test_interrupted_moves_with_foreign_owner(c):
    interrupted_moves(c, '-foreign')


def download(c, freeze):
    pc, nas = c.pc, c.nas
    disk = Disk(c, 8 << 20)
    big = nas.home / 'long'
    big_file(big, 96 << 20, 80)
    job = pc.start_job('copy', [('nas', big)], disk.path)
    disk.checkpoint()
    if freeze:
        nas.process.send_signal(signal.SIGSTOP)
    else:
        nas.crash()
    try:
        disk.release()
        waiting = pc.wait(job, {'waiting'}, timeout=45 if freeze else 20)
        assert waiting['errors'][-1]['code'] == 'offline', waiting
    finally:
        if freeze:
            nas.process.send_signal(signal.SIGCONT)
        else:
            nas.start()
    success(pc.wait(job))
    assert digest(disk.path / 'long') == digest(big) and not leftovers(disk.data)


def test_download_survives_a_crash(c):
    download(c, freeze=False)


def test_frozen_machine(c):
    download(c, freeze=True)


def test_cancel_across_machines(c):
    pc, nas = c.pc, c.nas
    disk = Disk(c, 8 << 20)
    big = nas.home / 'stop'
    big_file(big, 48 << 20, 81)
    before = digest(big)
    job = pc.start_job('move', [('nas', big)], ('server', disk.path))
    disk.checkpoint()
    pc.wait(job, {'running'})
    pc.post(f"/v1/jobs/{job['id']}/cancel")
    disk.release()
    pc.wait(job, {'cancelled'})
    wait_for(lambda: not leftovers(disk.data), 'cancellation cleanup')
    assert digest(big) == before and not (disk.path / 'stop').exists()
    wait_for(lambda: not tickets(nas) and not tickets(c.server), 'ticket removal')


def test_undo_order(c):
    pc, nas = c.pc, c.nas
    out = nas.home / 'out'
    out.mkdir()
    local = pc.home / 'new'
    for kind in ('copy', 'move', 'trash'):
        if kind == 'move':
            pc.post('/v1/mkdir', path=str(local))
        source = nas.home / kind
        source.write_text(kind)
        dest = ('nas', out) if kind != 'trash' else None
        job = pc.clean(kind, [('nas', source)], dest)
        assert job['machine'] == 'nas' and nas.get('/v1/undo') is None
        pc.call('DELETE', f"/v1/jobs/{job['id']}")
    assert not pc.get('/v1/jobs')
    pc.end()
    nas.end()
    nas.start()
    pc.start()
    assert local.is_dir() and sorted(os.listdir(out)) == ['copy', 'move']
    assert not (nas.home / 'trash').exists() and not (nas.home / 'move').exists()

    for kind in ('trash', 'move', 'mkdir', 'copy'):
        assert pc.get('/v1/undo') == {'kind': kind, 'count': 1}
        undone = success(pc.wait(pc.post('/v1/undo')))
        if kind == 'mkdir':
            assert not local.exists()
        else:
            assert undone['machine'] == 'nas', undone
            assert (nas.home / kind).read_text() == kind
            assert not (out / kind).exists()
        if kind in ('trash', 'move'):
            assert local.exists() and (out / 'copy').read_text() == 'copy'
    assert pc.get('/v1/undo') is None and nas.get('/v1/undo') is None


def test_direct_move_does_not_undo_older_work(c):
    pc, nas, server = c.pc, c.nas, c.server
    earlier = pc.home / 'earlier'
    pc.post('/v1/mkdir', path=str(earlier))
    source = nas.home / 'note'
    source.write_text('note')
    pc.clean('move', [('nas', source)], ('server', server.home))
    assert pc.get('/v1/undo')['kind'] == 'move'
    failed = pc.wait(pc.post('/v1/undo'), {'failed'})
    assert failed['errors'][-1]['code'] == 'unsupported', failed
    assert earlier.is_dir() and not source.exists()
    assert (server.home / 'note').read_text() == 'note'
    assert pc.get('/v1/undo')['kind'] == 'mkdir'
    success(pc.wait(pc.post('/v1/undo')))
    assert not earlier.exists()


def test_remote_undo_is_private(c):
    pc, nas = c.pc, c.nas
    pair(c.server, nas)
    source = nas.home / 'note'
    source.write_text('draft')
    pc.clean('trash', [('nas', source)])
    status, jobs = raw(nas, token(pc, 'nas'), 'GET', '/v1/jobs')
    assert status == 200 and not source.exists()
    remote_id = json.loads(jobs)[0]['id']
    assert nas.get('/v1/undo') is None and c.server.get('/v1/undo') is None
    status, _ = raw(nas, token(c.server, 'nas'), 'POST', f'/v1/jobs/{remote_id}/undo')
    assert status == 404 and not source.exists()
    nas.end()
    undo = pc.post('/v1/undo')
    pc.wait(undo, {'waiting'})
    nas.start()
    success(pc.wait(undo))
    assert source.read_text() == 'draft'


def test_cancel_after_removing_the_source(c):
    pc, nas, server = c.pc, c.nas, c.server
    for m in (nas, server):
        (m.home / 'file').write_text(m.name)
    job = pc.start_job('move', [('nas', nas.home / 'file')], ('server', server.home), conflicts='ask')
    pc.wait(job, {'asking'})
    assert tickets(nas)
    server.crash()
    nas.crash()
    pc.post(f"/v1/jobs/{job['id']}/cancel")
    pc.call('DELETE', '/v1/connections/nas')
    pc.crash()
    nas.start()
    pc.start()
    assert pc.wait(job)['state'] == 'cancelled'
    wait_for(lambda: not tickets(nas), 'ticket removal without saved connection', timeout=5)
    assert (nas.home / 'file').read_text() == 'nas'


def test_retry_with_offline_runner(c):
    pc, nas, server = c.pc, c.nas, c.server
    for m in (nas, server):
        (m.home / 'file').write_text(m.name)
    job = pc.start_job('copy', [('nas', nas.home / 'file')], ('server', server.home), conflicts='ask')
    pc.wait(job, {'asking'})
    path = f"/v1/jobs/{job['id']}"
    pc.post(path + '/cancel')
    pc.wait(job, {'cancelled'})
    server.crash()
    fails('offline', pc.post, path + '/retry')
    wait_for(lambda: not tickets(nas), 'ticket removal after a refused retry')
    assert pc.wait(job)['state'] == 'cancelled'
    server.start()
    pc.post(path + '/retry')
    pc.wait(job, {'asking'})
    pc.post(path + '/answer', conflicts='overwrite')
    success(pc.wait(job))
    assert (server.home / 'file').read_text() == 'nas'
    wait_for(lambda: not tickets(nas), 'ticket removal after a successful retry')


def test_move_then_delete(c):
    pc, nas = c.pc, c.nas
    for at, to in ((pc, pc), (pc, nas), (nas, pc), (nas, c.server)):
        name = f'{at.name}-{to.name}'
        source, target = at.home / name, to.home / (name + '-out')
        source.mkdir()
        target.mkdir()
        for item, data in (('one', 'original'), ('two', 'next')):
            (source / item).write_text(data)
        (target / 'one').write_text('old')
        src, dst = ('local' if machine is pc else machine.name for machine in (at, to))
        move = pc.start_job('move', [(src, source / item) for item in ('one', 'two')], (dst, target))
        pc.wait(move, {'asking'})
        removal = pc.start_job('delete', [(src, source)])
        assert removal['state'] == 'waiting', removal
        if at is nas:
            pc.crash()
            pc.start()
            pc.wait(move, {'asking'})
            pc.wait(removal, {'waiting'})
        assert (source / 'two').read_text() == 'next'
        pc.post(f"/v1/jobs/{move['id']}/answer", conflicts='overwrite')
        success(pc.wait(move))
        success(pc.wait(removal))
        assert not source.exists()
        assert (target / 'one').read_text() == 'original'
        assert (target / 'two').read_text() == 'next'


def test_remote_removal_survives_disconnect(c):
    pc, nas = c.pc, c.nas
    assert nas.info['queue']
    for answer in ('overwrite', 'skip'):
        source, target = nas.home / answer, nas.home / (answer + '-out')
        source.mkdir()
        target.mkdir()
        (source / 'data').write_text('original')
        (target / 'data').write_text('old')
        move = pc.start_job('move', [('nas', source / 'data')], ('nas', target))
        pc.wait(move, {'asking'})
        removal = pc.start_job('delete', [('nas', source)])
        assert removal['state'] == 'waiting', removal

        def pending():
            return {job['kind']: job for job in nas.get('/v1/jobs') if not job['finished']}

        wait_for(lambda: 'delete' in pending(), 'the removal on the runner')
        pc.crash()
        jobs = pending()
        assert jobs['delete']['state'] == 'waiting', jobs
        nas.crash()
        nas.start()
        nas.wait(jobs['move'], {'asking'})
        nas.wait(jobs['delete'], {'waiting'})
        nas.post(f"/v1/jobs/{jobs['move']['id']}/answer", conflicts=answer)
        success(nas.wait(jobs['move']))
        done = nas.wait(jobs['delete'])
        if answer == 'overwrite':
            success(done)
            assert not source.exists() and (target / 'data').read_text() == 'original'
        else:
            assert done['state'] == 'failed' and done['errors'][0]['code'] == 'unfinished', done
            assert (source / 'data').read_text() == 'original'
        pc.start()
        assert pc.wait(move).get('skipped', False) == (answer == 'skip')
        assert pc.wait(removal)['errors'] == done['errors']


def test_remote_queue(c):
    pc, nas = c.pc, c.nas
    target = nas.home / 'target'
    target.mkdir()
    for name in ('a', 'b', 'c'):
        (nas.home / name).write_text('original')
        (target / name).write_text('old')
        pc.start_job('copy', [('nas', nas.home / name)], ('nas', target), queue=True)
    wait_for(lambda: len(nas.get('/v1/jobs')) == 3, 'all three jobs on the runner')
    pc.crash()
    for i, name in enumerate(('a', 'b', 'c')):
        queued = sorted((job for job in nas.get('/v1/jobs') if not job['finished']), key=lambda job: job['started'])
        assert len(queued) == 3 - i and all(j['state'] == 'waiting' for j in queued[1:]), queued
        job = nas.wait(queued[0], {'asking'})
        assert job['conflicts'][0]['path'] == name, job
        nas.post(f"/v1/jobs/{job['id']}/answer", conflicts='overwrite')
        success(nas.wait(job))
        assert (target / name).read_text() == 'original'
