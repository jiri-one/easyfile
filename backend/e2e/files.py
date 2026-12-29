# SPDX-License-Identifier: GPL-3.0-or-later
import hashlib
import os
import random
import stat


def digest(path):
    with open(path, 'rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()


def snapshot(top, times=True, attributes=True, bits=0o7777):
    top = os.fsencode(top)
    result = {}

    def visit(path, relative):
        info = os.lstat(path)
        kind = stat.S_IFMT(info.st_mode)
        entry = {'kind': kind}
        if kind == stat.S_IFLNK:
            entry['target'] = os.readlink(path)
        else:
            entry['mode'] = oct(info.st_mode & bits)
            if times:
                entry['modified'] = info.st_mtime_ns
            if attributes:
                entry['attributes'] = {n: os.getxattr(path, n) for n in os.listxattr(path) if n.startswith('user.')}
        if kind == stat.S_IFREG:
            entry['size'], entry['digest'] = info.st_size, digest(path)
        result[relative] = entry
        if kind == stat.S_IFDIR:
            for name in os.listdir(path):
                visit(os.path.join(path, name), os.path.join(relative, name))
    visit(top, b'')
    return result


def wire(top):
    return snapshot(top, attributes=False, bits=0o777)


def same(left, right, skip=()):
    problems = []
    for path in sorted(left.keys() | right.keys()):
        a, b = left.get(path), right.get(path)
        if a is None or b is None:
            problems.append(f"{path!r} only {'right' if a is None else 'left'}")
        else:
            problems += [f'{path!r} {k}: {a.get(k)!r} != {b.get(k)!r}' for k in a.keys() | b.keys()
                         if k not in skip and a.get(k) != b.get(k)]
    assert not problems, f'{len(problems)} differences: ' + '; '.join(problems[:8])


def leftovers(top):
    return [os.path.join(f, n) for f, _, names in os.walk(os.fsencode(top)) for n in names if n[:1] == b'.' and n.endswith(b'.part')]


def big_file(path, size, seed=1):
    block = hashlib.shake_256(str(seed).encode()).digest(1 << 20)
    with open(path, 'wb') as file:
        for i in range(size >> 20):
            file.write(i.to_bytes(8, 'little') + block[8:])
        file.write(block[:size & ((1 << 20) - 1)])


def tree(top, seed, count=150):
    rng = random.Random(seed)
    top = os.fsencode(top)
    os.makedirs(top, exist_ok=True)
    names = [b'plain.txt', b' leading', b'trailing ', b'-dash', b'new\nline', b'tab\t', b'"quotes\' \\ back', b'%41%2F', b'a?b#c&d=e',
             'žluťoučký kůň'.encode(), 'e\u0301 combining'.encode(), '日本語'.encode(), '😀'.encode(), b'latin-\xe9\xff', b'\x80', b'x' * 255,
             ('ř' * 127).encode(), b'.hidden', b'...', b'~tilde', b'*star*', b'name.part', b'CON', b'a:b', b'\x7f\x01']
    folders = [top]
    for i in range(count):
        parent = rng.choice(folders)
        name = names[i] if i < len(names) else b'%d-%d' % (i, rng.randrange(10 ** 6))
        path = os.path.join(parent, name)
        kind = rng.random() if i >= len(names) else 0.3
        if kind < 0.2 and len(path) < 3000:
            os.mkdir(path)
            folders.append(path)
        elif kind < 0.85:
            size = rng.choice([0, 1, 4095, 4096, 4097, rng.randrange(200_000)])
            with open(path, 'wb') as file:
                file.write(rng.randbytes(size))
            if rng.random() < 0.3:
                os.setxattr(path, 'user.test', rng.randbytes(20))
            os.chmod(path, rng.choice([0o644, 0o600, 0o755, 0o444, 0o4755, 0o640]))
        else:
            os.symlink(rng.choice([b'plain.txt', b'../missing', top + b'/plain.txt', top, b'.']), path)
        if not os.path.islink(path):
            os.utime(path, ns=(rng.randrange(2 ** 60), rng.randrange(2 ** 60)))
    for path in reversed(folders):
        os.utime(path, ns=(1, rng.randrange(2 ** 60)))
        os.chmod(path, rng.choice([0o755, 0o700, 0o750]))
