#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
import argparse
import fcntl
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile


ROOT = Path(__file__).resolve().parent.parent
APP_ID = 'one.jiri.easyfile'
BINARY = 'easyfile'
BACKEND = 'lib/easyfile-backend'
LAUNCHER = 'scripts/linux_desktop.py'
BRANDING = 'branding/icon.svg'
DESKTOP = f'share/applications/{APP_ID}.desktop'
ICON = f'share/icons/hicolor/scalable/apps/{APP_ID}.svg'
INPUTS = (
    'frontend/.metadata', 'frontend/pubspec.yaml', 'frontend/pubspec.lock', 'frontend/l10n.yaml',
    'frontend/analysis_options.yaml', 'frontend/lib', 'frontend/linux', 'backend/go.mod', 'backend/go.sum',
    'backend/cmd/easyfile-backend', 'backend/internal',
    BRANDING, LAUNCHER,
)
REQUIRED_INPUTS = (
    'frontend/.metadata', 'frontend/pubspec.yaml', 'frontend/pubspec.lock', 'frontend/l10n.yaml',
    'frontend/lib/main.dart', 'frontend/linux/CMakeLists.txt',
    'backend/cmd/easyfile-backend/main.go', 'backend/go.mod', 'backend/go.sum',
    BRANDING, LAUNCHER,
)
BUNDLE_FILES = (
    BINARY, BACKEND, 'lib/libapp.so', 'lib/libflutter_linux_gtk.so', 'data/icudtl.dat',
    'data/flutter_assets/AssetManifest.bin', DESKTOP, ICON,
)
LAUNCH_ERRORS = (OSError, RuntimeError, ValueError, subprocess.CalledProcessError, tarfile.TarError)
FLUTTER_FLAGS = ('--no-version-check', '--suppress-analytics')


def notify(message, error=False):
    if command := shutil.which('notify-send'):
        try:
            subprocess.run(
                [command, '--app-name=EasyFile', f'--icon={APP_ID}',
                 '--urgency=critical' if error else '--urgency=normal',
                 'EasyFile', message],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False,
            )
        except OSError:
            pass


def build_environment(state):
    env = os.environ.copy()
    for key, name in (
        ('XDG_CONFIG_HOME', 'config'), ('XDG_DATA_HOME', 'data'),
        ('XDG_CACHE_HOME', 'cache'), ('TMPDIR', 'tmp'), ('PUB_CACHE', 'cache/pub'),
    ):
        path = state / name
        path.mkdir(parents=True, exist_ok=True)
        env[key] = str(path)
    env['FLUTTER_SUPPRESS_ANALYTICS'] = 'true'
    return env


def with_build_tools(env):
    path = env.get('PATH', os.defpath)
    tools = ('cmake', 'ninja')
    if all(shutil.which(tool, path=path) for tool in tools):
        return env
    sdk_cmake = Path.home() / 'Android/Sdk/cmake'
    candidates = sorted(
        sdk_cmake.glob('*/bin'),
        key=lambda directory: tuple(map(int, re.findall(r'\d+', directory.parent.name))),
        reverse=True,
    )
    for directory in candidates:
        extended = os.pathsep.join((str(directory), path))
        if all(shutil.which(tool, path=extended) for tool in tools):
            return {**env, 'PATH': extended}
    raise RuntimeError('CMake and Ninja are required. On Arch Linux, run sudo pacman -S cmake ninja.')


def find_sdk(env):
    search_path = env.get('PATH', os.defpath)
    explicit = env.get('EASYFILE_FLUTTER_BIN')
    candidates = [explicit] if explicit else [
        ROOT / '.fvm/flutter_sdk/bin/flutter',
        Path.home() / 'snap/flutter/common/flutter/bin/flutter',
        'flutter', Path.home() / '.local/bin/flutter', Path.home() / 'flutter/bin/flutter',
        Path.home() / 'development/flutter/bin/flutter', '/opt/flutter/bin/flutter',
    ]
    for candidate in candidates:
        if executable := shutil.which(str(candidate), path=search_path):
            break
    else:
        raise RuntimeError('Flutter SDK was not found. Set EASYFILE_FLUTTER_BIN.')
    output = subprocess.check_output(
        [executable, *FLUTTER_FLAGS, '--version', '--machine'], env=env, text=True,
    )
    info = json.loads(output)
    if not info.get('flutterRoot') or not info.get('frameworkVersion'):
        raise RuntimeError('Flutter did not report its SDK root and framework version.')
    info['go'] = subprocess.check_output(['go', 'version'], env=env, text=True).strip()
    return Path(info['flutterRoot']) / 'bin/flutter', info


def git(*args):
    return subprocess.check_output(['git', '-C', ROOT, '--literal-pathspecs', *args])


def source_snapshot(sdk):
    revision = git('rev-parse', 'HEAD').strip()
    tree = git('ls-tree', '-rz', revision, '--', *INPUTS)
    names = []
    for entry in tree.split(b'\0')[:-1]:
        metadata, raw_name = entry.split(b'\t', 1)
        name = os.fsdecode(raw_name)
        path = Path(name)
        if path.is_absolute() or {'..', '.ai', '.git', 'private'} & set(path.parts):
            raise RuntimeError(f'Disallowed path in the committed build inputs: {name}')
        if not metadata.startswith((b'100644 blob ', b'100755 blob ')):
            raise RuntimeError(f'Build inputs must be regular files: {name}')
        names.append(name)
    for name in REQUIRED_INPUTS:
        if name not in names:
            raise RuntimeError(f'Missing committed build input: {name}')
    toolchain = json.dumps(sdk, sort_keys=True).encode() + platform.machine().encode()
    return revision, names, hashlib.sha256(tree + toolchain).hexdigest()


def build_snapshot(source, revision, names, flutter, env):
    log_path = source.parent / 'build.log'
    with log_path.open('w') as log, (source / 'lease').open('a') as lease:
        fcntl.flock(lease, fcntl.LOCK_SH)
        try:
            env = with_build_tools(env)
            archive = git('archive', revision, '--', *names)
            with tarfile.open(fileobj=io.BytesIO(archive)) as files:
                files.extractall(source, filter='data')
            for args in (
                ['pub', 'get', '--enforce-lockfile'],
                ['build', 'linux', '--release', '--no-pub'],
            ):
                subprocess.run(
                    [flutter, *FLUTTER_FLAGS, *args], cwd=source / 'frontend', env=env,
                    stdout=log, stderr=subprocess.STDOUT, check=True, pass_fds=(lease.fileno(),),
                )
            bundles = list((source / 'frontend/build/linux').glob('*/release/bundle'))
            if len(bundles) != 1:
                raise RuntimeError('Expected one Linux release bundle.')
            subprocess.run(
                ['go', 'build', '-trimpath', '-buildvcs=false', '-mod=readonly',
                 '-o', bundles[0] / BACKEND, './cmd/easyfile-backend'],
                cwd=source / 'backend', env=env, stdout=log, stderr=subprocess.STDOUT,
                check=True, pass_fds=(lease.fileno(),),
            )
            if not complete(bundles[0]):
                raise RuntimeError('Expected one complete Linux release bundle.')
            return bundles[0]
        except LAUNCH_ERRORS as error:
            print(error, file=log)
            raise RuntimeError(f'Build failed. {error}\nBuild log: {log_path}') from error


def complete(release):
    return all(os.access(release / name, os.X_OK) for name in (BINARY, BACKEND)) and all(
        (release / name).is_file() for name in BUNDLE_FILES
    )


def release_ready(release):
    return not release.is_symlink() and (release / 'ready.json').is_file() and complete(release)


def ready_releases(state):
    return sorted(
        (path for path in (state / 'releases').glob('*')
         if re.fullmatch(r'[0-9a-f]{64}', path.name) and release_ready(path)),
        key=lambda path: path.stat().st_mtime_ns,
        reverse=True,
    )


def last_good_binary(state):
    current = state / 'current'
    if current.is_symlink():
        directory = state / current.readlink()
        if directory.parent == state / 'releases' and release_ready(directory):
            return directory / BINARY
    releases = ready_releases(state)
    return releases[0] / BINARY if releases else None


def in_use(release):
    with (release / 'lease').open('a') as lease:
        try:
            fcntl.flock(lease, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return True
    return False


def activate(state, release):
    current = state / 'current'
    target = release.relative_to(state)
    if current.is_symlink() and current.readlink() == target:
        return
    pending = state / 'current.new'
    pending.unlink(missing_ok=True)
    pending.symlink_to(target)
    pending.replace(current)
    for old in ready_releases(state)[3:]:
        if old != release and not in_use(old):
            shutil.rmtree(old)


def prepare(state, args):
    if not args.status:
        for path in state.glob('build-*'):
            if not path.is_symlink() and path.is_dir() and not in_use(path):
                shutil.rmtree(path)
    env = build_environment(state)
    flutter, sdk = find_sdk(env)
    for attempt in range(3):
        revision, names, key = source_snapshot(sdk)
        release = state / 'releases' / key
        if args.status:
            print(json.dumps({
                'current': release_ready(release), 'source': str(ROOT), 'fingerprint': key,
            }))
            return None
        if release_ready(release):
            break
        if attempt == 0 and not args.build_only:
            notify('Building the current version of EasyFile.')
        with tempfile.TemporaryDirectory(prefix='build-', dir=state) as directory:
            bundle = build_snapshot(Path(directory), revision, names, flutter, env)
            _, _, latest = source_snapshot(sdk)
            if latest != key:
                continue
            (bundle / 'ready.json').write_text(json.dumps({
                'fingerprint': key, 'flutter': sdk['frameworkVersion'], 'inputs': names,
            }, indent=2) + '\n', encoding='utf-8')
            release.parent.mkdir(exist_ok=True)
            if release.is_dir() and not release.is_symlink():
                if in_use(release):
                    raise RuntimeError('The incomplete release is still running. Close it first.')
                shutil.rmtree(release)
            bundle.rename(release)
            break
    else:
        raise RuntimeError('Committed inputs kept changing during the build. Launch EasyFile again.')
    activate(state, release)
    return release / BINARY


def desktop_quote(value):
    escaped = value.replace('\\', '\\\\')
    for char in ('"', '`', '$'):
        escaped = escaped.replace(char, '\\' + char)
    return '"' + escaped.replace('\\', '\\\\').replace('%', '%%') + '"'


def folder_program():
    if command := shutil.which('xdg-mime'):
        return subprocess.run([command, 'query', 'default', 'inode/directory'], stdout=subprocess.PIPE, text=True).stdout.strip()


def install(prefix, release):
    before = folder_program()
    launcher = prefix / 'bin' / BINARY
    desktop = prefix / DESKTOP
    icon = prefix / ICON
    target = ROOT / LAUNCHER
    if launcher.exists() or launcher.is_symlink():
        if not launcher.is_symlink() or launcher.resolve() != target:
            raise RuntimeError(f'Launcher already belongs to another installation: {launcher}')
    else:
        launcher.parent.mkdir(parents=True, exist_ok=True)
        launcher.symlink_to(target)
    for directory in (desktop.parent, icon.parent):
        directory.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(release / ICON, icon)
    values = {
        'Exec': f'{desktop_quote(str(launcher))} %F',
        'TryExec': str(launcher).replace('\\', '\\\\'),
    }
    lines = (release / DESKTOP).read_text(encoding='utf-8').splitlines()
    for i, line in enumerate(lines):
        key = line.partition('=')[0]
        if key in values:
            lines[i] = f'{key}={values[key]}'
    desktop.write_text('\n'.join(lines) + '\n', encoding='utf-8')
    for command, path in (
        ('desktop-file-validate', desktop),
        ('update-desktop-database', desktop.parent),
    ):
        if executable := shutil.which(command):
            subprocess.run([executable, str(path)], check=True)
    # Without a choice of the user, the system opens folders in the program installed last.
    if before and before != desktop.name and folder_program() == desktop.name:
        subprocess.run([shutil.which('xdg-mime'), 'default', before, 'inode/directory'], check=True)
    return desktop


def report_error(message, notify_user=True):
    print(f'EasyFile: {message}', file=sys.stderr)
    if notify_user:
        notify(message, error=True)


def main(argv=None):
    parser = argparse.ArgumentParser(description='EasyFile: current local Linux build')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--install', action='store_true', help='Install for the current user')
    mode.add_argument('--build-only', action='store_true', help='Build without opening a window')
    mode.add_argument('--status', action='store_true', help='Check for a build of the committed inputs')
    parser.add_argument('--prefix', type=Path, default=Path.home() / '.local')
    parser.add_argument('folders', metavar='FOLDER', nargs='*')
    args = parser.parse_args(argv)
    state = ROOT / '.ai/desktop'
    try:
        state.mkdir(parents=True, exist_ok=True)
        with (state / 'build.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            try:
                binary = prepare(state, args)
            except LAUNCH_ERRORS as error:
                if args.status or args.build_only:
                    raise
                binary = last_good_binary(state)
                if binary is None:
                    raise
                report_error(f'{error}\nUsing the last good release.')
            if args.status:
                return 0
            if args.install:
                print(install(args.prefix.expanduser().resolve(), binary.parent))
            elif args.build_only:
                print(binary)
            else:
                # Only the lease survives exec, so pruning skips a running bundle.
                with (binary.parent / 'lease').open('a') as lease:
                    fcntl.flock(lease, fcntl.LOCK_SH)
                    os.set_inheritable(lease.fileno(), True)
                    # The runner would take a leading dash for an option.
                    folders = [f'./{f}' if f.startswith('-') else f for f in args.folders]
                    os.execv(binary, [str(binary), *folders])
        return 0
    except LAUNCH_ERRORS as error:
        report_error(str(error), notify_user=not (args.status or args.build_only))
        return 1


if __name__ == '__main__':
    sys.exit(main())
