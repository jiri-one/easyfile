#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
import contextlib
import fcntl
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import linux_desktop as desktop


ROOT = Path(__file__).resolve().parent.parent


class DesktopTests(unittest.TestCase):
    def setUp(self):
        tests = Path(os.environ.get('EASYFILE_TEST_TMP', ROOT / '.ai/hosts/desktop-tests'))
        tests.mkdir(parents=True, exist_ok=True)
        temporary = tempfile.TemporaryDirectory(dir=tests)
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.home = self.root / 'home'
        self.home.mkdir()
        mocks = contextlib.ExitStack()
        self.addCleanup(mocks.close)
        for tool in ('cmake', 'ninja'):
            self.tool(self.home / 'tools', tool)
        mocks.enter_context(patch.dict(
            os.environ, HOME=str(self.home), XDG_CONFIG_HOME=str(self.home / 'config'),
            PATH=f"{self.home / 'tools'}{os.pathsep}{os.environ['PATH']}",
        ))
        mocks.enter_context(patch.object(desktop, 'ROOT', self.root))
        self.notify = mocks.enter_context(patch.object(desktop, 'notify'))
        self.state = self.root / '.ai/desktop'
        self.sdk = {'frameworkVersion': 'test', 'engineRevision': 'a'}
        self.flutter = self.root / 'flutter'
        mocks.enter_context(patch.object(desktop, 'find_sdk', return_value=(self.flutter, self.sdk)))
        self.commands = []
        run = subprocess.run

        def run_command(command, **kwargs):
            if command[:2] == ['go', 'build']:
                target = command[command.index('-o') + 1]
                shutil.copyfile(kwargs['cwd'] / 'cmd/easyfile-backend/main.go', target)
                target.chmod(0o755)
                return
            if command[0] != self.flutter:
                return run(command, **kwargs)
            self.commands.append(command[1:])
            if 'build' in command:
                self.build(kwargs['cwd'])

        mocks.enter_context(patch.object(subprocess, 'run', run_command))

        for name in desktop.REQUIRED_INPUTS:
            self.write(name, 'initial')
        self.main_dart = self.root / 'frontend/lib/main.dart'
        self.git('init', '-q')
        self.git('add', '--', *desktop.REQUIRED_INPUTS)
        self.commit()

    def write(self, name, text):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding='utf-8')
        return path

    def git(self, *args):
        subprocess.run(['git', '-C', str(self.root), *args], check=True, stdout=subprocess.DEVNULL)

    def commit(self):
        self.git('-c', 'user.name=Launcher Test', '-c', 'user.email=launcher@example.invalid',
                 'commit', '-qm', 'Test snapshot', '--allow-empty')

    def change_main(self, text):
        self.main_dart.write_text(text, encoding='utf-8')
        self.git('add', '--', 'frontend/lib/main.dart')
        self.commit()

    def build(self, app):
        bundle = app / 'build/linux/x64/release/bundle'
        for name in desktop.BUNDLE_FILES:
            path = bundle / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.touch()
        executable = bundle / desktop.BINARY
        shutil.copyfile(app / 'lib/main.dart', executable)
        executable.chmod(0o755)
        shutil.copyfile(ROOT / 'frontend/linux' / Path(desktop.DESKTOP).name, bundle / desktop.DESKTOP)
        shutil.copyfile(app.parent / desktop.BRANDING, bundle / desktop.ICON)

    def current(self):
        with contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(desktop.main(['--build-only']), 0)
        return Path(output.getvalue().strip())

    def test_only_committed_content_rebuilds(self):
        first = self.current()
        stat = self.main_dart.stat()
        self.main_dart.write_text('changed', encoding='utf-8')
        os.utime(self.main_dart, ns=(stat.st_atime_ns, stat.st_mtime_ns))
        self.write(desktop.LAUNCHER, 'working tree edit')
        self.write('frontend/lib/untracked.dart', 'untracked')
        self.assertEqual(self.current(), first)
        self.git('add', '--', 'frontend/lib/main.dart')
        self.assertEqual(self.current(), first)
        self.commit()
        second = self.current()
        self.assertNotEqual(second, first)
        self.assertEqual(first.read_text(encoding='utf-8'), 'initial')
        self.assertEqual(second.read_text(encoding='utf-8'), 'changed')
        self.assertEqual((self.state / 'current').resolve(), second.parent)
        self.commit()
        self.assertEqual(self.current(), second)
        self.assertEqual(len(self.commands), 4)

    def test_backend_uses_the_same_snapshot_as_the_frontend(self):
        first = self.current()
        backend = 'backend/cmd/easyfile-backend/main.go'
        self.write(backend, 'next')
        self.assertEqual(self.current(), first)
        self.git('add', '--', backend)
        self.commit()
        second = self.current()
        self.assertNotEqual(second, first)
        self.assertEqual((first.parent / desktop.BACKEND).read_text(), 'initial')
        self.assertEqual((second.parent / desktop.BACKEND).read_text(), 'next')
        (second.parent / desktop.BACKEND).chmod(0o644)
        self.assertFalse(desktop.release_ready(second.parent))

    def test_builds_a_locked_release(self):
        self.main_dart.write_text('uncommitted', encoding='utf-8')
        binary = self.current()
        self.assertEqual(binary.read_text(encoding='utf-8'), 'initial')
        self.assertEqual(self.commands, [
            [*desktop.FLUTTER_FLAGS, 'pub', 'get', '--enforce-lockfile'],
            [*desktop.FLUTTER_FLAGS, 'build', 'linux', '--release', '--no-pub'],
        ])
        self.assertFalse(list(self.state.glob('build-*')))

    def test_launch_cleans_only_abandoned_builds(self):
        release = self.current().parent
        abandoned = self.write('.ai/desktop/build-old/file', '').parent
        active = self.state / 'build-active'
        active.mkdir()
        link = self.state / 'build-link'
        link.symlink_to(release)
        with (active / 'lease').open('a') as lease:
            fcntl.flock(lease, fcntl.LOCK_SH)
            self.current()
            self.assertFalse(abandoned.exists())
            self.assertTrue(active.exists())
            self.assertTrue(link.is_symlink())
        self.current()
        self.assertFalse(active.exists())

    def test_added_deleted_files_and_sdk_changes_rebuild(self):
        first = self.current()
        self.write('frontend/lib/extra.dart', 'new file')
        self.git('add', '--', 'frontend/lib/extra.dart')
        self.commit()
        self.assertNotEqual(self.current(), first)
        self.git('rm', '--', 'frontend/lib/extra.dart')
        self.commit()
        self.assertEqual(self.current(), first)
        self.sdk['engineRevision'] = 'b'
        self.assertNotEqual(self.current(), first)
        self.assertEqual(len(self.commands), 6)

    def test_a_commit_during_build_is_built_before_activation(self):
        build = self.build

        def changing_build(app):
            build(app)
            if len(self.commands) == 2:
                self.change_main('newest')

        with patch.object(self, 'build', changing_build):
            binary = self.current()
        self.assertEqual(len(self.commands), 4)
        self.assertEqual(binary.read_text(encoding='utf-8'), 'newest')
        self.assertEqual(list((self.state / 'releases').iterdir()), [binary.parent])

    def test_private_files_outside_inputs_are_excluded(self):
        first = self.current()
        for name in ('private/secrets.env', '.ai/draft.dart', 'frontend/test/example.dart'):
            self.write(name, 'PRIVATE')
            self.git('add', '--', name)
        self.commit()
        self.assertEqual(self.current(), first)
        self.assertEqual(len(self.commands), 2)

    def test_private_path_inside_inputs_is_rejected(self):
        name = 'frontend/lib/private/secrets.env'
        self.write(name, 'PRIVATE')
        self.git('add', '--', name)
        self.commit()
        with self.assertRaisesRegex(RuntimeError, 'Disallowed path'):
            desktop.source_snapshot(self.sdk)

    def test_committed_symlinks_are_rejected(self):
        link = 'frontend/lib/link.dart'
        (self.root / link).symlink_to('../../private/secrets.env')
        self.git('add', '--', link)
        self.commit()
        with self.assertRaisesRegex(RuntimeError, 'regular files'):
            desktop.source_snapshot(self.sdk)

    def test_a_release_missing_a_bundle_file_is_not_ready(self):
        release = self.current().parent
        self.assertTrue(desktop.release_ready(release))
        (release / desktop.ICON).unlink()
        self.assertFalse(desktop.release_ready(release))

    def test_build_failure_launches_last_good_binary(self):
        first = self.current()
        self.change_main('broken')
        with (
            patch.object(desktop, 'with_build_tools', side_effect=RuntimeError('Build tools missing')),
            patch.object(desktop.os, 'execv') as execute,
            contextlib.redirect_stderr(io.StringIO()),
        ):
            self.assertEqual(desktop.main([]), 0)
        execute.assert_called_once_with(first, [str(first)])
        self.assertEqual((self.state / 'current').resolve(), first.parent)
        self.assertIn('Build tools missing', (self.state / 'build.log').read_text(encoding='utf-8'))
        self.assertIn(str(self.state / 'build.log'), self.notify.call_args.args[0])
        self.assertEqual(self.notify.call_args.kwargs, {'error': True})

    def test_build_failure_without_release_returns_error(self):
        with (
            patch.object(desktop, 'with_build_tools', side_effect=RuntimeError('Build tools missing')),
            patch.object(desktop.os, 'execv') as execute,
            contextlib.redirect_stderr(io.StringIO()),
        ):
            self.assertEqual(desktop.main([]), 1)
        execute.assert_not_called()
        self.assertFalse((self.state / 'current').is_symlink())

    def test_shell_path_and_newest_usable_android_build_tools(self):
        system = self.home / 'bin'
        self.tool(system, 'cmake')
        sdk = self.home / 'Android/Sdk/cmake'
        for version in ('3.9.0', '3.22.1'):
            self.tool(sdk / version / 'bin', 'ninja')
        (sdk / '4.0.0/bin').mkdir(parents=True)
        env = {'PATH': str(system)}
        expected = os.pathsep.join((str(sdk / '3.22.1/bin'), str(system)))
        self.assertEqual(desktop.with_build_tools(env)['PATH'], expected)
        self.tool(system, 'ninja')
        self.assertEqual(desktop.with_build_tools(env), env)

    def tool(self, directory, name):
        directory.mkdir(parents=True, exist_ok=True)
        path = directory / name
        path.touch()
        path.chmod(0o755)

    def test_missing_build_tools_suggest_arch_packages(self):
        with self.assertRaisesRegex(RuntimeError, 'sudo pacman -S cmake ninja'):
            desktop.with_build_tools({'PATH': str(self.home / 'empty')})

    def test_folders_are_forwarded(self):
        first = self.current()

        def check_lease(binary, arguments):
            self.assertTrue(desktop.in_use(binary.parent))

        with patch.object(desktop.os, 'execv', side_effect=check_lease) as execute:
            self.assertEqual(desktop.main(['--', 'Složka 2', '-notes', '/srv/data']), 0)
        execute.assert_called_once_with(first, [str(first), 'Složka 2', './-notes', '/srv/data'])

    def test_pruning_keeps_three_newest_and_current(self):
        releases = [self.current().parent]
        for value in ('second', 'third'):
            self.change_main(value)
            releases.append(self.current().parent)
        newest = releases[0].parent / ('a' * 64)
        shutil.copytree(releases[-1], newest)
        for index, release in enumerate([*releases, newest], 1):
            os.utime(release, (index, index))
        desktop.activate(self.state, releases[0])
        self.assertTrue(all(release.exists() for release in [*releases, newest]))
        self.current()
        self.assertFalse(releases[0].exists())
        self.assertTrue(all(release.exists() for release in [*releases[1:], newest]))

    def test_pruning_keeps_a_release_that_an_open_window_holds(self):
        first = self.current()
        with (first.parent / 'lease').open('a') as lease:
            fcntl.flock(lease, fcntl.LOCK_SH)
            os.utime(first.parent, (1, 1))
            for value in ('second', 'third', 'fourth'):
                self.change_main(value)
                self.current()
            self.assertTrue(first.exists())
        self.change_main('fifth')
        self.current()
        self.assertFalse(first.exists())

    def test_status_checks_the_build_without_installing_or_launching(self):
        self.current()
        with (
            patch.object(desktop, 'build_snapshot') as build,
            patch.object(desktop, 'install') as install,
            patch.object(desktop.os, 'execv') as launch,
            contextlib.redirect_stdout(io.StringIO()) as output,
        ):
            self.assertEqual(desktop.main(['--status']), 0)
        status = json.loads(output.getvalue())
        self.assertTrue(status['current'])
        for action in (build, install, launch):
            action.assert_not_called()

    def test_build_only_prints_release_path(self):
        first = self.current()
        with (
            patch.object(desktop, 'install') as install,
            patch.object(desktop.os, 'execv') as launch,
            contextlib.redirect_stdout(io.StringIO()) as output,
        ):
            self.assertEqual(desktop.main(['--build-only']), 0)
        self.assertEqual(output.getvalue().strip(), str(first))
        install.assert_not_called()
        launch.assert_not_called()

    def test_incomplete_running_release_is_not_removed(self):
        first = self.current()
        with (
            (first.parent / 'lease').open('a') as lease,
            contextlib.redirect_stderr(io.StringIO()) as error,
        ):
            fcntl.flock(lease, fcntl.LOCK_SH)
            (first.parent / desktop.ICON).unlink()
            self.assertEqual(desktop.main(['--build-only']), 1)
        self.assertIn('still running', error.getvalue())
        self.assertTrue(first.is_file())

    def test_failed_prebuild_reports_failure_without_launching_an_old_release(self):
        first = self.current()
        self.change_main('broken')
        with (
            patch.object(desktop, 'with_build_tools', side_effect=RuntimeError('Build tools missing')),
            patch.object(desktop.os, 'execv') as execute,
            contextlib.redirect_stderr(io.StringIO()),
        ):
            self.assertEqual(desktop.main(['--build-only']), 1)
        self.assertEqual((self.state / 'current').resolve(), first.parent)
        execute.assert_not_called()
        self.notify.assert_not_called()

    def test_install_writes_desktop_entry_and_icon_in_temporary_prefix(self):
        release = self.current().parent
        prefix = self.home / 'local install'
        launcher = prefix / 'bin/easyfile'
        with patch.object(desktop.shutil, 'which', side_effect=lambda cmd: cmd), patch.object(
            desktop.subprocess, 'run',
        ) as run:
            entry = desktop.install(prefix, release)
        self.assertEqual(entry, prefix / desktop.DESKTOP)
        self.assertEqual(launcher.readlink(), self.root / desktop.LAUNCHER)
        self.assertEqual((prefix / desktop.ICON).read_bytes(), (release / desktop.ICON).read_bytes())
        self.assertFalse((prefix / 'share/mime').exists())
        self.assertFalse((self.home / 'config/mimeapps.list').exists())
        self.assertFalse((self.home / 'config/autostart').exists())
        query = ['xdg-mime', 'query', 'default', 'inode/directory']
        self.assertEqual([call.args[0] for call in run.call_args_list], [
            query, ['desktop-file-validate', str(entry)],
            ['update-desktop-database', str(entry.parent)], query,
        ])
        self.assertEqual(entry.read_text(encoding='utf-8').splitlines(), [
            '[Desktop Entry]', 'Type=Application', 'Name=EasyFile',
            'Comment=Browse and manage files in two panels',
            'Comment[cs]=Správa souborů ve dvou panelech',
            f'Exec="{launcher}" %F', f'TryExec={launcher}',
            'MimeType=inode/directory;', 'Icon=one.jiri.easyfile', 'Terminal=false',
            'Categories=System;FileTools;FileManager;', 'Keywords=files;folders;copy;soubory;složky;kopírování;',
            'StartupNotify=false', 'StartupWMClass=one.jiri.easyfile',
        ])
        if executable := shutil.which('desktop-file-validate'):
            subprocess.run([executable, str(entry)], check=True)
        launcher.unlink()
        launcher.write_text('other app', encoding='utf-8')
        with self.assertRaisesRegex(RuntimeError, 'another installation'):
            desktop.install(prefix, release)

    def test_install_leaves_folders_to_the_program_of_the_user(self):
        release = self.current().parent
        own, other = f'{desktop.APP_ID}.desktop', 'other.desktop'
        for before, after, restored in ((other, own, True), (other, other, False), (own, own, False), ('', own, False)):
            answers, calls = iter((before, after)), []

            def run(command, **_):
                calls.append(command)
                return subprocess.CompletedProcess(command, 0, next(answers) if 'query' in command else '')

            with self.subTest(before=before, after=after), patch.object(
                desktop.shutil, 'which', side_effect=lambda cmd: cmd,
            ), patch.object(desktop.subprocess, 'run', side_effect=run):
                desktop.install(self.home / 'installed', release)
                self.assertEqual(['xdg-mime', 'default', before, 'inode/directory'] in calls, restored)


if __name__ == '__main__':
    unittest.main()
