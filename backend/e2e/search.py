# SPDX-License-Identifier: GPL-3.0-or-later
import json
import os
import time

from files import big_file
from machine import Failure, UnixHTTP, api_path, disk_path, fails, wait_for


def setup(c, test):
    c.pc.start()


def found(machine, top, fs='local', timeout=30, **what):
    response = machine.request('POST', '/v1/search', {'fs': fs, 'path': api_path(top), **what}, timeout=timeout)
    data = response.read()
    if response.status >= 400:
        raise Failure(response.status, json.loads(data)['error'])
    lines = [json.loads(line) for line in data.splitlines() if line.strip()]
    assert 'done' in lines[-1] and all('entry' in line for line in lines[:-1]), lines[-2:]
    return {os.path.relpath(disk_path(line['path']), top): line for line in lines[:-1]}, lines[-1]['done']


def names(machine, top, **what):
    return sorted(found(machine, top, **what)[0])


def test_search_names(c):
    pc, top = c.pc, c.pc.home
    for name in ('Report 2026.txt', 'report_7.TXT', 'notes.md', 'my file one.txt', 'Přehled plateb.pdf', 'Pr\u030cehled 2.pdf', 'sub/deep/report.md',
                 'node_modules/lib/report.txt', '.hidden/report.txt', '.report', '[x]report(1).txt', 'sub/žluť.txt'):
        (top / name).parent.mkdir(parents=True, exist_ok=True)
        (top / name).write_text(name)
    with open(os.fsencode(top) + b'/broken-\xe9-name.txt', 'w') as file:
        file.write('x')
    os.symlink(top, top / 'sub/loop')
    os.symlink('missing', top / 'report-link')

    def look(pattern, **more):
        return names(pc, top, name={'pattern': pattern, **more.pop('flags', {})}, **more)

    reports = ['Report 2026.txt', '[x]report(1).txt', 'node_modules/lib/report.txt', 'report-link', 'report_7.TXT', 'sub/deep/report.md']
    assert look('report') == reports, look('report')
    assert look('report', hidden=True) == sorted(reports + ['.report', '.hidden/report.txt'])
    assert look('*.md') == ['notes.md', 'sub/deep/report.md']
    assert look('*.md *.pdf') == sorted(['notes.md', 'sub/deep/report.md', 'Přehled plateb.pdf', 'Pr\u030cehled 2.pdf']), look('*.md *.pdf')
    assert look('"my file*"') == ['my file one.txt'] == look('"my file"'), look('"my file*"')
    assert look('report | *.md node_modules') == ['Report 2026.txt', '[x]report(1).txt', 'report-link', 'report_7.TXT']
    assert look('report_?.txt') == ['report_7.TXT'] and look('[x]*') == ['[x]report(1).txt'], look('[x]*')
    assert look('prehled') == sorted(['Přehled plateb.pdf', 'Pr\u030cehled 2.pdf']), look('prehled')
    assert look('PŘEHLED') == look('prehled'), look('PŘEHLED')
    assert look('report', flags={'matchCase': True}) == sorted(set(reports) - {'Report 2026.txt'})
    assert look('Prehled', flags={'matchCase': True}) == []
    assert look(r'^report.*\d+\.txt$', flags={'regexp': True}) == ['Report 2026.txt', 'report_7.TXT']
    assert look(r'^report.*\d+\.txt$', flags={'regexp': True, 'matchCase': True}) == []
    assert look(r'\(\d\)', flags={'regexp': True}) == ['[x]report(1).txt']
    error = fails('invalid', look, '(unclosed', flags={'regexp': True})
    assert 'missing closing' in str(error), str(error)
    assert [os.fsencode(n) for n in look('broken')] == [b'broken-\xe9-name.txt']
    assert look('deep') == ['sub/deep'] and look('deep', kind='file') == [] and look('', kind='dir') == ['node_modules', 'node_modules/lib', 'sub', 'sub/deep']
    assert look('report', subfolders=False) == ['Report 2026.txt', '[x]report(1).txt', 'report-link', 'report_7.TXT']
    assert look('', extensions=['md', 'PDF']) == sorted(['notes.md', 'sub/deep/report.md', 'Přehled plateb.pdf', 'Pr\u030cehled 2.pdf'])
    fails('not_found', found, pc, top / 'nothing', name={'pattern': 'x'})
    fails('invalid', pc.call, 'POST', '/v1/search', {'path': 'relative'})


def test_search_limits(c):
    pc, top = c.pc, c.pc.home
    for size, when in ((0, 1000), (100, 2000), (5000, 3000), (2_000_000, 4000)):
        big_file(top / str(size), size)
        os.utime(top / str(size), (when, when))
    os.mkdir(top / 'dir')

    def look(**what):
        return names(pc, top, **what)

    second = 10 ** 9
    assert look(size={'min': 100}) == ['100', '2000000', '5000'] and look(size={'max': 100}, kind='file') == ['0', '100'], look(size={'min': 100})
    assert look(size={'min': 101, 'max': 5000}) == ['5000']
    assert look(modified={'min': 2000 * second, 'max': 3000 * second}) == ['100', '5000'], look(modified={'min': 2000 * second, 'max': 3000 * second})
    (top / 'dir/inside').write_text('x')
    (top / 'closed').mkdir()
    (top / 'closed/x').write_text('x')
    os.chmod(top / 'closed', 0)
    results, done = found(pc, top, name={'pattern': 'inside'})
    os.chmod(top / 'closed', 0o700)
    assert list(results) == ['dir/inside'] and done['unreadable'] == 1, (results, done)


def test_search_text(c):
    pc, top = c.pc, c.pc.home

    def write(name, data):
        (top / name).write_bytes(data if isinstance(data, bytes) else data.encode())

    write('a.txt', 'first line\nsecond TODO: buy tulips\nthird\n')
    write('b.txt', 'nothing\nmastodents\n')
    write('utf8.txt', 'příliš žluťoučký kůň\n')
    write('1250.txt', 'řádek\r\npříliš žluťoučký kůň\r\n'.encode('cp1250'))
    write('binary', b'\0\1\2 TODO')
    write('long.js', 'x' * 3_000_000 + ' needle ' + 'y' * 100_000)

    def look(pattern, **more):
        return names(pc, top, text={'pattern': pattern, **more})

    assert look('todo') == ['a.txt'] and look('todo', matchCase=True) == [] and look('TODO', matchCase=True) == ['a.txt'], look('todo')
    assert look('todo', words=True) == ['a.txt'] and look('tod') == ['a.txt', 'b.txt'], look('tod')
    assert look('tod', words=True) == [] and look('') == look('', regexp=True), look('tod', words=True)
    assert look(r'^second\s+TODO.*tulips$', regexp=True) == ['a.txt'] and look('line.second', regexp=True) == []
    assert look('žluťoučký') == ['1250.txt', 'utf8.txt'] == look('ZLUTOUCKY'), (look('žluťoučký'), look('ZLUTOUCKY'))
    assert look('žluť.*kůň$', regexp=True) == ['1250.txt', 'utf8.txt'], look('žluť.*kůň$', regexp=True)
    fails('invalid', look, '[z-a]', regexp=True)
    hit = found(pc, top, text={'pattern': 'todo'})[0]['a.txt']
    assert (hit['line'], hit['offset']) == (2, 18) and 'buy tulips' in hit['text'], hit
    hit = found(pc, top, text={'pattern': 'needle'})[0]['long.js']
    assert hit['line'] == 1 and hit['offset'] == 3_000_001 and 'needle' in hit['text'] and len(hit['text']) <= 210, hit
    edges = top / 'edges'
    edges.mkdir()
    for block in (1 << 12, 1 << 15, 1 << 16, 1 << 17, 1 << 18, 1 << 20, 1 << 21):
        for shift in range(1, 7):
            (edges / f'{block}-{shift}').write_bytes(b'.' * (block - shift) + b'border')
    hits = found(pc, edges, text={'pattern': 'border'})[0]
    assert len(hits) == 42, sorted(set(os.listdir(edges)) - set(hits))
    assert all(h['offset'] == int(n.split('-')[0]) - int(n.split('-')[1]) for n, h in hits.items()), hits
    assert len(names(pc, edges, text={'pattern': 'b.*r', 'regexp': True})) == 42
    both = names(pc, top, name={'pattern': '*.txt'}, text={'pattern': 'kůň'}, size={'max': 25})
    assert both == [], both
    both = names(pc, top, name={'pattern': '*.txt'}, text={'pattern': 'kůň'}, size={'max': 100})
    assert both == ['1250.txt', 'utf8.txt'], both


def test_search_stops(c):
    pc = c.pc
    with (pc.home / 'big').open('wb') as text:
        for _ in range(160):
            text.write(b'ordinary words.\n' * 65536)
    connection = UnixHTTP(pc.socket, 10)
    before = pc.io()
    connection.request('POST', '/v1/search', json.dumps({
        'path': str(pc.home), 'text': {'pattern': 'zzz.*zzz', 'regexp': True},
    }))
    wait_for(lambda: pc.io() - before > 1 << 20, 'search to start reading')
    assert pc.io() - before < 160 << 20
    connection.close()
    start = pc.cpu()
    time.sleep(1)
    used = pc.cpu() - start
    assert used < 0.1 and pc.io() - before < 160 << 20, f'{used:.2f} s of CPU after disconnect'
