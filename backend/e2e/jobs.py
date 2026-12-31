# SPDX-License-Identifier: GPL-3.0-or-later
import hashlib
import os
import shutil
import stat
import time

from files import big_file, digest, leftovers, same, snapshot, tree
from machine import Disk, fails, success, tmpfs


def setup(c, test):
    if test in (test_foreign_owner, test_coarse_times, test_foreign_owner_and_no_metadata):
        c.isolate_trash(c.pc)
    else:
        c.pc.start()


def crash(c, *flags):
    # Up to 16 MiB are in flight on a synchronous disk; each crash must come after some progress.
    pc, disk = c.pc, Disk(c, 32 << 20, *flags)
    assert bool(os.statvfs(disk.path).f_flag & os.ST_SYNCHRONOUS) == ('-sync' in flags)
    source = pc.home / 'work'
    source.mkdir()
    for i in range(3):
        big_file(source / str(i), 48 << 20, i)
    before = snapshot(source)
    job = pc.start_job('copy', [source], disk.path)
    for remaining in (32, 32, 0):
        disk.checkpoint()
        disk.confirmed(pc, job)
        disk.interrupt(pc, remaining << 20)
        assert leftovers(disk.data)
        pc.start()
    success(pc.wait(job))
    same(before, snapshot(disk.path / 'work'))
    assert not leftovers(disk.data)


def test_crash_in_the_middle(c):
    crash(c)


def test_crash_on_a_synchronous_disk(c):
    crash(c, '-sync')


def edit_preserving_date(source):
    # Encrypted containers keep their date when their contents change.
    dates = source.stat()
    with source.open('r+b') as file:
        file.write(b'changed')
    os.utime(source, ns=(dates.st_atime_ns, dates.st_mtime_ns))


def damaged_disk(c, targets):
    pc, disk = c.pc, Disk(c, 0, '-damaged', '32s')
    source = disk.data / 'work'
    source.mkdir()
    for name in ('damaged', 'film'):
        big_file(source / name, 3 << 20)
    (source / 'note').write_bytes(b'note')
    # The disk searches longer than a machine waits for the next bytes of an upload.
    jobs = [pc.start_job('copy', [disk.path / 'work'], place) for place in targets]
    for job in jobs:
        done = pc.wait(job, {'done'}, timeout=100)
        assert [(e['path'], e['code']) for e in done['errors']] == [(str(disk.path / 'work/damaged'), 'internal')], done
    for target in targets.values():
        assert sorted(p.name for p in (target / 'work').iterdir()) == ['film', 'note']
        assert digest(target / 'work/film') == digest(source / 'film')


def interrupted_edit(c, src='local', dst='local', kind='move', disk=None):
    pc, disk = c.pc, disk or Disk(c, 32 << 20)
    source = pc.home / 'container'
    big_file(source, 48 << 20)
    job = pc.start_job(kind, [(src, source)], (dst, '/' if dst == 'ftp' else disk.path))
    disk.checkpoint()
    disk.confirmed(pc, job)
    disk.interrupt(pc)
    assert leftovers(disk.data)
    edit_preserving_date(source)
    expected = digest(source)
    pc.start()
    success(pc.wait(job))
    assert digest(disk.data / 'container') == expected and not leftovers(disk.data)
    assert source.exists() == (kind == 'copy')


def test_source_edited_while_stopped(c):
    interrupted_edit(c)


def test_cancel_and_pause(c):
    pc, disk = c.pc, Disk(c, 8 << 20)
    big = pc.home / 'big'
    big_file(big, 48 << 20)
    original = digest(big)
    job = pc.start_job('copy', [big], disk.path)
    path = f"/v1/jobs/{job['id']}"
    disk.checkpoint()
    pc.post(path + '/pause')
    paused = pc.wait(job, {'paused'})
    disk.release(16 << 20)
    deadline = time.monotonic() + 0.3
    while time.monotonic() < deadline:
        now = pc.get(path)
        assert now['state'] == 'paused' and now['bytes'] == paused['bytes'], now
        assert not (disk.data / 'big').exists()
        time.sleep(0.01)
    pc.post(path + '/resume')
    disk.checkpoint()
    assert pc.get(path)['bytes']['done'] > paused['bytes']['done']
    pc.post(path + '/cancel')
    disk.release()
    pc.wait(job, {'cancelled'})
    assert not list(disk.data.iterdir()) and digest(big) == original
    pc.call('DELETE', path)
    fails('not_found', pc.get, path)


def test_changing_source(c):
    pc, disk = c.pc, Disk(c, 4 << 20)
    source = pc.home / 'log'
    big_file(source, 16 << 20)
    job = pc.start_job('copy', [source], disk.path)
    disk.checkpoint()
    with source.open('ab') as log:
        log.write(b'line\n' * 100)
    disk.release()
    done = pc.wait(job)
    copied = disk.data / 'log'
    if copied.exists():
        data = copied.read_bytes()
        assert len(data) >= 16 << 20 and source.read_bytes().startswith(data)
    else:
        assert done['errorCount'], done


def test_private_folder(c):
    pc, disk = c.pc, Disk(c, 1 << 20)
    private = pc.home / 'private'
    private.mkdir(mode=0o700)
    big_file(private / 'letter', 12 << 20)
    job = pc.start_job('copy', [private], disk.path)
    for remaining in (4, 4, 0):
        disk.checkpoint()
        assert stat.S_IMODE((disk.data / 'private').stat().st_mode) == 0o700
        assert not (disk.data / 'private/letter').exists()
        disk.release(remaining << 20)
    success(pc.wait(job))
    same(snapshot(private), snapshot(disk.data / 'private'))
    changes = (c.logs / 'disk.log').read_text().splitlines()
    modes = [s.split()[-1] for s in changes if 'directory mode' in s]
    assert set(modes) == {'700'}, modes


def waiting_for_disk(c, source_missing):
    pc = c.pc
    src, dst, away = pc.home / 'in', pc.home / 'out', pc.home / 'away'
    src.mkdir()
    dst.mkdir()
    (src / 'note').write_text('new')
    (dst / 'note').write_text('old')
    job = pc.start_job('move', [src / 'note'], dst, conflicts='ask')
    pc.wait(job, {'asking'})
    pc.end()
    disk = src if source_missing else dst
    disk.rename(away)
    disk.mkdir()
    pc.start()
    waiting = pc.wait(job, {'waiting'})
    why = waiting['errors'][-1]
    assert why['code'] == 'offline' and why['path'] == str(disk), waiting
    assert not list(disk.iterdir())
    if source_missing:
        pc.post(f"/v1/jobs/{job['id']}/cancel")
        pc.wait(job, {'cancelled'})
    disk.rmdir()
    away.rename(disk)
    assert (src / 'note').read_text() == 'new' and (dst / 'note').read_text() == 'old'
    return job


def test_wait_for_original_disk(c):
    job = waiting_for_disk(c, source_missing=False)
    c.pc.wait(job, {'asking'})
    c.pc.post(f"/v1/jobs/{job['id']}/answer", conflicts='overwrite')
    success(c.pc.wait(job))
    assert not (c.pc.home / 'in/note').exists()
    assert (c.pc.home / 'out/note').read_text() == 'new'


def test_cancel_while_disk_is_away(c):
    job = waiting_for_disk(c, source_missing=True)
    c.pc.end()
    c.pc.start()
    c.pc.wait(job, {'cancelled'})
    assert (c.pc.home / 'in/note').read_text() == 'new'
    assert (c.pc.home / 'out/note').read_text() == 'old'


@tmpfs
def test_full_disk(c):
    source = c.pc.home / 'too-big'
    big_file(source, 36 << 20)
    free = shutil.disk_usage(c.disk).free
    job = c.pc.run('copy', [source], c.disk)
    assert job['state'] == 'failed' and job['errors'][-1]['code'] == 'no_space', job
    assert not list(c.disk.iterdir()) and shutil.disk_usage(c.disk).free == free
    assert job['bytes']['done'] == 0, job


@tmpfs
def test_delete_on_full_state_disk(c):
    pc, filler, old = c.pc, c.disk / 'large', c.pc.home / 'old'
    pc.end()
    pc.env['XDG_STATE_HOME'] = str(c.disk)
    pc.start()
    old.write_text('old')
    big_file(filler, shutil.disk_usage(c.disk).free)
    assert shutil.disk_usage(c.disk).free == 0
    fails('no_space', pc.start_job, 'copy', [old], c.disk)
    pc.clean('trash', [old])
    assert not old.exists()
    job = pc.clean('delete', [filler])
    assert not filler.exists() and shutil.disk_usage(c.disk).free > 0
    pc.end()
    pc.start()
    fails('not_found', pc.get, f"/v1/jobs/{job['id']}")


def move_on_small_state_disk(c):
    pc = c.pc
    pc.end()
    pc.env['XDG_STATE_HOME'] = str(c.disk)
    pc.start()
    source, dest = pc.home / 'source', pc.home / 'dest'
    for folder in (source, dest):
        folder.mkdir()
        (folder / 'file').write_text(folder.name)
    move = pc.start_job('move', [source / 'file'], dest)
    pc.wait(move, {'asking'})
    return move, source, dest


@tmpfs
def test_failed_removal_on_full_state_disk(c):
    pc, filler = c.pc, c.disk / 'large'
    move, _, _ = move_on_small_state_disk(c)
    folder = pc.home / 'other'
    folder.mkdir()
    removal = pc.start_job('delete', [folder], queue=True)
    assert removal['state'] == 'waiting'
    big_file(filler, shutil.disk_usage(c.disk).free)
    pc.post(f"/v1/jobs/{move['id']}/cancel")
    pc.wait(removal, {'failed'})
    pc.crash()
    filler.unlink()
    pc.start()
    jobs = pc.get('/v1/jobs')
    assert folder.is_dir() and all(job['finished'] for job in jobs), jobs


@tmpfs
def test_cancel_removal_on_full_state_disk(c):
    pc, filler = c.pc, c.disk / 'large'
    move, source, dest = move_on_small_state_disk(c)
    removal = pc.start_job('delete', [source])
    assert removal['state'] == 'waiting'
    big_file(filler, shutil.disk_usage(c.disk).free)
    pc.post(f"/v1/jobs/{removal['id']}/cancel")
    pc.crash()
    filler.unlink()
    pc.start()
    pc.wait(move, {'asking'})
    for job in pc.get('/v1/jobs'):
        if job['id'] == removal['id']:
            assert job['state'] == 'cancelled', job
    pc.post(f"/v1/jobs/{move['id']}/answer", conflicts='overwrite')
    success(pc.wait(move))
    assert source.is_dir() and (dest / 'file').read_text() == 'source'


@tmpfs
def test_retry_whole_job_after_disk_fills(c):
    pc, target = c.pc, c.disk
    sources = [pc.home / name for name in ('one', 'two', 'three')]
    for seed, source in enumerate(sources):
        big_file(source, 6 << 20, seed)
    (target / 'one').write_text('old')
    job = pc.start_job('copy', sources, target, conflicts='ask')
    pc.wait(job, {'asking'})
    big_file(target / 'temporary', 20 << 20)
    pc.post(f"/v1/jobs/{job['id']}/answer", conflicts='overwrite')
    failed = pc.wait(job, {'failed'})
    assert failed['errors'][-1]['code'] == 'no_space', failed
    assert (target / 'one').read_text() == 'old'
    (target / 'temporary').unlink()
    pc.post(f"/v1/jobs/{job['id']}/retry")
    done = success(pc.wait(job, {'done', 'asking'}))
    assert done['files'] == {'total': 3, 'done': 3}, done
    assert done['bytes'] == {'total': 18 << 20, 'done': 18 << 20}, done
    assert not leftovers(target)
    same(snapshot(pc.home, times=False), snapshot(target, times=False), skip=('mode',))


def foreign_disk(c, *flags):
    pc = c.pc
    disk = Disk(c, 8 << 20, '-foreign', *flags)
    pc.start()
    mount = disk.path
    refuses = '-refuse' in flags
    skip = ('mode', 'modified', 'attributes') if refuses else ('modified',) if flags else ()
    source = pc.home / 'source'
    tree(source, 5)
    if refuses:
        for link in [p for p in source.rglob('*') if p.is_symlink()]:
            link.unlink()
    pc.clean('copy', [source], mount)
    same(snapshot(source), snapshot(mount / 'source'), skip)

    big = pc.home / 'big'
    big_file(big, 32 << 20)
    job = pc.start_job('copy', [big], mount)
    disk.checkpoint()
    disk.confirmed(pc, job)
    disk.interrupt(pc, 32 << 20)
    assert leftovers(mount)
    pc.start()
    success(pc.wait(job))
    assert digest(big) == digest(mount / 'big') and not leftovers(mount)

    job = pc.start_job('copy', [big], mount, name='stopped')
    disk.checkpoint()
    pc.post(f"/v1/jobs/{job['id']}/cancel")
    disk.release()
    pc.wait(job, {'cancelled'})
    assert not leftovers(mount) and not (mount / 'stopped').exists()
    pc.clean('copy', [big], mount, conflicts='overwrite')
    pc.clean('move', [mount / 'source'], mount, name='renamed')
    pc.clean('move', [mount / 'renamed'], pc.home)
    assert not (mount / 'renamed').exists()
    same(snapshot(source, bits=0o777), snapshot(pc.home / 'renamed'), skip)

    pc.clean('trash', [mount / 'big'])
    assert not (mount / 'big').exists()
    item = next(i for i in pc.get('/v1/trash') if i['path'] == str(mount / 'big'))
    assert not (pc.root / 'data/Trash/files/big').exists()
    pc.post('/v1/trash/restore', ids=[item['id']])
    assert digest(big) == digest(mount / 'big')
    pc.clean('trash', [mount / 'big'])
    success(pc.wait(pc.post('/v1/undo')))
    assert digest(big) == digest(mount / 'big')
    pc.clean('delete', [mount / 'big'])
    assert not (mount / 'big').exists()


def test_owner_probe_collision(c):
    disk = Disk(c, 0, '-foreign')
    part = disk.path / '.target.abc123.part'
    part.write_bytes(b'part')
    probe = disk.path / ('.owner-' + hashlib.sha256(os.fsencode(part.name)).hexdigest())
    query = {'path': str(disk.path / 'target'), 'part': 'abc123'}
    probe.write_bytes(b'keep')
    fails('denied', c.pc.get, '/v1/partial', **query)
    assert probe.read_bytes() == b'keep'
    probe.unlink()
    probe.symlink_to(part.name)
    fails('denied', c.pc.get, '/v1/partial', **query)
    assert probe.is_symlink()
    probe.unlink()
    probe.touch(mode=0o600)
    assert c.pc.get('/v1/partial', **query)['size'] == 4
    assert not probe.exists() and part.read_bytes() == b'part'


def test_foreign_owner(c):
    foreign_disk(c)


def test_foreign_owner_and_no_metadata(c):
    foreign_disk(c, '-refuse')


def test_coarse_times(c):
    foreign_disk(c, '-round', '2s')


@tmpfs
def test_retry_after_a_partial_write(c):
    pc, disk = c.pc, Disk(c, 4 << 20)
    source = pc.home / 'project'
    source.mkdir()
    for i in range(3):
        big_file(source / str(i), 8 << 20, i)
    job = pc.start_job('copy', [source], disk.path)
    disk.checkpoint()
    filler = c.disk / 'in-use'
    big_file(filler, 24 << 20)
    disk.release()
    stopped = pc.wait(job, {'failed'})
    assert stopped['errors'][-1]['code'] == 'no_space', stopped
    filler.unlink()
    pc.post(f"/v1/jobs/{job['id']}/retry")
    done = success(pc.wait(job))
    assert done['files']['done'] == done['files']['total'] == 4, done
    assert done['bytes']['done'] == done['bytes']['total'] == 24 << 20, done
    same(snapshot(source), snapshot(disk.data / 'project'))
    assert not leftovers(disk.data)


def test_local_copy_only_counts_saved_bytes(c):
    disk = Disk(c, 2 << 20)
    pc = c.pc
    source = pc.home / 'large'
    big_file(source, 32 << 20)
    job = pc.start_job('copy', [source], disk.path)
    for restart in range(3):
        disk.checkpoint()
        disk.interrupt(pc, 2 << 20 if restart < 2 else 0)
        part, = disk.path.glob('.*.part')
        part.unlink()
        pc.start()
    assert pc.wait(job)['state'] == 'failed'
    assert not (disk.path / 'large').exists()
    pc.post(f"/v1/jobs/{job['id']}/retry")
    success(pc.wait(job))
    assert digest(source) == digest(disk.path / 'large')
