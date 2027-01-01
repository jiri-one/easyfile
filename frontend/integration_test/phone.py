import json
from pathlib import Path
import subprocess
import sys
import time

root, serial = Path(sys.argv[1]), sys.argv[2]
home = root / 'pc'
storage = '/storage/emulated/0/EasyFileTest'
folder = storage + '/e2e'
package = 'one.jiri.easyfile.e2e'
socket = home / '.run/easyfile/backend.sock'


def adb(*args, check=True):
    return subprocess.run(['adb', '-s', serial, *args], check=check, timeout=15,
                          text=True, stdout=subprocess.PIPE).stdout.strip()


def post(route, **data):
    return json.loads(subprocess.check_output(
        ['curl', '-q', '-fsS', '--noproxy', '*', '--max-time', '10', '--unix-socket', socket,
         '-H', 'Content-Type: application/json', '-d', '@-', 'http://localhost/v1/' + route],
        input=json.dumps(data).encode()))


def send_file(port, code):
    if (home / 'box/message.txt').read_text() != 'phone':
        raise ValueError('Expected the folder from the phone on the computer')
    link = post('connections', kind='easyfile', name='phone', address='127.0.0.1:' + port)
    post('connections/' + link['id'] + '/connect', code=code)
    post('jobs', kind='copy', sources=[dict(path=str(home / 'sent.txt'))],
         dest=dict(fs=link['id'], path=folder + '/left'))


def exercise():
    deadline = time.monotonic() + 10
    while not socket.exists():
        if time.monotonic() > deadline:
            raise TimeoutError('Desktop backend did not start')
        time.sleep(.025)
    pair = subprocess.check_output([root / 'backend', 'pair', '--socket', socket], text=True)
    port = pair.split('127.0.0.1:')[1].strip()
    emulator = serial.startswith('emulator-')
    vm_port = forwarded = None
    if not emulator:
        adb('reverse', '--no-rebind', 'tcp:' + port, 'tcp:' + port)
    try:
        address = ('10.0.2.2:' if emulator else '127.0.0.1:') + port
        (root / 'link').write_text(address + '\n' + pair.split()[1])
        adb('push', root / 'link', folder + '/.link')
        (root / 'link').unlink()
        # Reserve a port we can remove even if Flutter Drive exits early.
        vm_port = adb('forward', 'tcp:0', 'localabstract:' + package)
        cmd = ['flutter', 'drive', '-d', serial, '--no-pub', '--debug', '--timeout=150',
               '--no-dds', '--host-vmservice-port=' + vm_port,
               '--driver=integration_test/drive.dart', '--target=integration_test/android_test.dart',
               '--use-application-binary=build/app/outputs/flutter-apk/app-debug.apk']
        with subprocess.Popen(cmd, text=True, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT) as test, (root / 'log/android.log').open('w') as log:
            for line in test.stdout:
                print(line, end='', flush=True)
                log.write(line)
                if 'Grant EasyFile test access' in line:
                    if int(adb('shell', 'getprop', 'ro.build.version.sdk')) >= 33:
                        adb('shell', 'pm', 'grant', package, 'android.permission.POST_NOTIFICATIONS')
                    adb('shell', 'appops', 'set', '--uid', package, 'MANAGE_EXTERNAL_STORAGE', 'allow')
                if 'Copy to EasyFile by API' in line:
                    address, code = adb('shell', 'cat', folder + '/.code').splitlines()
                    remote = int(address.split(':')[1])
                    forwarded = adb('forward', 'tcp:0', f'tcp:{remote}')
                    send_file(forwarded, code)
            if test.wait():
                raise SystemExit(test.returncode)
    finally:
        if forwarded:
            adb('forward', '--remove', 'tcp:' + forwarded, check=False)
        if not emulator:
            adb('reverse', '--remove', 'tcp:' + port, check=False)
        if vm_port:
            adb('forward', '--remove', 'tcp:' + vm_port, check=False)


metadata = Path('build/app/outputs/apk/debug/output-metadata.json')
if json.loads(metadata.read_text())['applicationId'] != package:
    raise SystemExit('Refusing to run a non-test APK')
if adb('shell', 'pm', 'path', package, check=False):
    raise SystemExit('A test APK is already installed on this device')
(home / 'desktop').mkdir(parents=True)
(home / 'desktop/note.txt').write_text('computer')
(home / 'sent.txt').write_text('from API')
created = adb('shell', f'test -d {storage} || (mkdir {storage} && echo yes)')
adb('shell', 'mkdir', folder)
try:
    with (root / 'log/pc.log').open('w') as log:
        proc = subprocess.Popen([root / 'backend', 'serve', '--listen', '127.0.0.1:0'],
                                env=dict(HOME=str(home), XDG_RUNTIME_DIR=str(home / '.run')),
                                stdout=log, stderr=log)
        (home / '.pid').write_text(str(proc.pid))
        exercise()
finally:
    if sys.exc_info()[0]:
        adb('pull', folder + '/failure.png', root / 'log', check=False)
        files = adb('shell', f'cd {folder} && find . -type f -exec stat -c "%y %z %s %n" {{}} +', check=False)
        (root / 'log/files.txt').write_text(files + '\n')
    adb('shell', 'rm', '-rf', folder)
    if created:
        adb('shell', 'rmdir', storage, check=False)
