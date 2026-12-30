# SPDX-License-Identifier: GPL-3.0-or-later
import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
from contextlib import ExitStack
import importlib
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import traceback
from unittest import SkipTest

from machine import BACKEND, Case, mounts

SUITES = {
    'local': ('local', 'jobs', 'search'),
    'network': ('network', 'pairing', 'compare'),
    'servers': ('servers',),
    'packaging': ('packaging',),
}
STOP = threading.Event()


def tests():
    for suite, modules in SUITES.items():
        for module in modules:
            for name, function in vars(importlib.import_module(module)).items():
                if name.startswith('test_'):
                    yield suite, name[5:], function


def build(run):
    for name, source in [('easyfile-backend', './cmd/easyfile-backend'), ('foreign', './e2e/foreign')]:
        subprocess.run(['go', 'build', '-mod=readonly', '-trimpath', '-buildvcs=false',
                        '-o', run / name, source], cwd=BACKEND,
                       env=os.environ | {'CGO_ENABLED': '0'}, check=True)


def worker(module, name, directory, logs):
    module = importlib.import_module(module)
    test = getattr(module, 'test_' + name)
    try:
        with ExitStack() as stack:
            case = Case(stack, directory, logs, test)
            module.setup(case, test)
            test(case)
    except SkipTest as error:
        print(error)
        return 77
    except Exception:
        traceback.print_exc()
        return 1
    return 0


def run_test(run, index, suite, name, test):
    if STOP.is_set():
        return 'stopped'
    start = time.monotonic()
    work = run / str(index)
    logs = run / 'logs' / name
    logs.mkdir(parents=True)
    work.mkdir()
    command = [sys.executable, '-B', __file__, '--worker', test.__module__, name, str(work), str(logs)]
    if getattr(test, 'tmpfs', False):
        command = ['unshare', '-rm', *command]
    report = logs / 'test.log'
    with report.open('w') as stream:
        process = subprocess.Popen(command, start_new_session=True, stdout=stream, stderr=stream)
        try:
            while not STOP.is_set():
                try:
                    process.wait(0.1)
                    break
                except subprocess.TimeoutExpired:
                    if time.monotonic() - start > 240:
                        stream.write('Test timed out\n')
                        break
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
            # A crash can strand a stopped backend or a FUSE helper.
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
    for target in mounts(work):
        subprocess.run(['fusermount3', '-uz', target], check=True)
    subprocess.run(['chmod', '-R', 'u+rwX', work], check=True)
    shutil.rmtree(work)
    status = {0: 'ok', 77: 'skip'}.get(process.returncode, 'FAIL')
    message = report.read_text().strip().splitlines()
    detail = f'  {message[-1][:250]}' if message else ''
    print(f'{status:4} {suite}.{name} ({time.monotonic() - start:.2f}s){detail}', flush=True)
    if status != 'FAIL':
        shutil.rmtree(logs)
    return status


def main():
    parser = argparse.ArgumentParser(description='Build and test real EasyFile backends on Linux.')
    parser.add_argument('select', nargs='*', help='local, network, servers, packaging or a test name')
    parser.add_argument('--strict', action='store_true', help='fail if any test is skipped')
    args = parser.parse_args()
    if not __debug__:
        parser.error('Python assertions must be enabled')
    selected = []
    missing = set(args.select)
    for suite, name, test in tests():
        matches = {suite, name, 'test_' + name, f'{suite}.{name}'}.intersection(args.select)
        missing -= matches
        if not args.select or matches:
            selected.append((suite, name, test))
    if missing:
        parser.error('unknown suite or test: ' + ', '.join(sorted(missing)))
    base = Path(os.environ.get('EASYFILE_TEST_TMP', BACKEND.parent / '.ai/e2e')).resolve()
    base.mkdir(parents=True, exist_ok=True)
    run = Path(tempfile.mkdtemp(dir=base))
    start = time.monotonic()
    try:
        build(run)
        selected.sort(key=lambda t: t[1] not in ('frozen_machine', 'long_pause', 'long_pause_on_servers', 'damaged_disk', 'damaged_disk_and_servers', 'interrupted_moves', 'container', 'ftp_with_tls', 'ftp', 'old_ftp'))
        results = []
        with ThreadPoolExecutor(max_workers=4) as pool:
            try:
                jobs = [pool.submit(run_test, run, i, *test) for i, test in enumerate(selected)]
                for job in as_completed(jobs):
                    results.append(job.result())
            finally:
                STOP.set()
        skipped = results.count('skip')
        print(f"{results.count('ok')} passed, {results.count('FAIL')} failed, "
              f"{skipped} skipped in {time.monotonic() - start:.1f}s")
        return 1 if 'FAIL' in results or (args.strict and skipped) else 0
    finally:
        if (run / 'logs').is_dir() and any((run / 'logs').iterdir()):
            print(f'Logs: {run / "logs"}')
            for binary in ('easyfile-backend', 'foreign'):
                (run / binary).unlink(missing_ok=True)
        else:
            shutil.rmtree(run)


if __name__ == '__main__':
    if sys.argv[1:2] == ['--worker']:
        signal.signal(signal.SIGTERM, signal.default_int_handler)
        sys.exit(worker(sys.argv[2], sys.argv[3], Path(sys.argv[4]), Path(sys.argv[5])))
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
    except subprocess.CalledProcessError:
        sys.exit(1)
