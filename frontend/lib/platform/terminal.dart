import 'package:flutter/services.dart';

import '../backend/models.dart';

String _quote(String value) => "'${value.replaceAll("'", "'\\''")}'";

List<String> shellCommand(
  Location folder,
  Connection? connection,
  String? command,
) {
  if (folder.isLocal) {
    if (command == null || command.isEmpty) return [];
    return [
      'sh',
      '-c',
      r'"${SHELL:-/bin/sh}" -c "$1"; exec "${SHELL:-/bin/sh}" -i',
      'easyfile',
      command,
    ];
  }
  if (connection == null || connection.kind != ConnectionKind.sftp) {
    throw UnsupportedError('No shell on this connection');
  }
  final address = connection.address;
  final bareIpv6 =
      !address.startsWith('[') && ':'.allMatches(address).length > 1;
  final uri = Uri.parse(bareIpv6 ? 'ssh://[$address]' : 'ssh://$address');
  if (uri.host.isEmpty || uri.userInfo.isNotEmpty || uri.path.isNotEmpty) {
    throw FormatException('Invalid SSH address', address);
  }
  final script = [
    'cd ${_quote(folder.path)} || exit',
    if (command != null && command.isNotEmpty) 'sh -c ${_quote(command)}',
    r'exec "${SHELL:-/bin/sh}" -i',
  ].join('; ');
  return [
    'ssh',
    '-t',
    if (uri.hasPort) ...['-p', '${uri.port}'],
    if (connection.user.isNotEmpty) ...['-l', connection.user],
    if (connection.keyFile.isNotEmpty) ...['-i', connection.keyFile],
    '--',
    uri.host,
    'sh -c ${_quote(script)}',
  ];
}

Future<void> launchTerminal(
  Location folder,
  Connection? connection,
  String? command,
  String? terminal,
) async {
  final shell = shellCommand(folder, connection, command);
  final preferred = terminal?.trim();
  final candidates = preferred != null && preferred.isNotEmpty
      ? [preferred]
      : [
          'xdg-terminal-exec',
          'ptyxis',
          'kgx',
          'gnome-terminal',
          'konsole',
          'xfce4-terminal',
          'foot',
          'kitty',
          'alacritty',
          'xterm',
        ];
  for (final executable in candidates) {
    final args = switch (executable.split('/').last) {
      'xdg-terminal-exec' => [...shell],
      'ptyxis' => [
        '--new-window',
        if (shell.isNotEmpty) ...['--', ...shell],
      ],
      'kgx' || 'gnome-terminal' => [
        if (shell.isNotEmpty) ...['--', ...shell],
      ],
      'foot' || 'kitty' => shell,
      'xfce4-terminal' => [
        if (shell.isNotEmpty) ...['-x', ...shell],
      ],
      _ => [
        if (shell.isNotEmpty) ...['-e', ...shell],
      ],
    };
    try {
      await const MethodChannel('easyfile/host')
          .invokeMethod<void>('terminal', {
            if (folder.isLocal) 'folder': folder.path,
            'argv': [executable, ...args],
          });
      return;
    } on PlatformException catch (error) {
      if (error.code != 'not_found' || executable == candidates.last) rethrow;
    }
  }
}
