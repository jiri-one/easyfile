import 'package:material_ui/material_ui.dart';

import '../backend/models.dart' hide ConnectionState;

enum FileGroup {
  text(Icons.description_outlined, [
    'txt',
    'md',
    'log',
    'csv',
    'ini',
    'rst',
    'tex',
    'yaml',
    'yml',
    'json',
    'xml',
    'html',
    'css',
    'js',
    'ts',
    'go',
    'py',
    'rs',
    'dart',
    'sh',
  ]),
  documents(Icons.article_outlined, [
    'pdf',
    'rtf',
    'doc',
    'docx',
    'odt',
    'xls',
    'xlsx',
    'ods',
    'ppt',
    'pptx',
    'odp',
    'epub',
  ]),
  images(Icons.image_outlined, [
    'jpg',
    'jpeg',
    'png',
    'gif',
    'webp',
    'bmp',
    'tif',
    'tiff',
    'svg',
    'heic',
    'avif',
  ]),
  video(Icons.movie_outlined, [
    'mp4',
    'mkv',
    'webm',
    'avi',
    'mov',
    'm4v',
    'mpeg',
    'mpg',
    'wmv',
  ]),
  sound(Icons.audiotrack_outlined, [
    'mp3',
    'm4a',
    'm4b',
    'aac',
    'flac',
    'ogg',
    'wav',
    'opus',
    'wma',
  ]),
  archives(Icons.folder_zip_outlined, [
    'zip',
    'gz',
    'xz',
    'bz2',
    'tar',
    'zst',
    '7z',
    'rar',
    'tgz',
    'tbz',
    'txz',
  ]);

  const FileGroup(this.icon, this.extensions);
  final IconData icon;
  final List<String> extensions;
}

final _icons = {
  for (final group in FileGroup.values)
    for (final extension in group.extensions) extension: group.icon,
  for (final extension in [
    'dart',
    'go',
    'js',
    'ts',
    'py',
    'html',
    'css',
    'sh',
    'rs',
    'json',
    'xml',
  ])
    extension: Icons.code,
  for (final extension in ['exe', 'desktop', 'apk', 'appimage'])
    extension: Icons.terminal,
  'pdf': Icons.picture_as_pdf_outlined,
};

IconData fileIcon(Entry entry, String extension) {
  if (entry.kind == EntryKind.link) return Icons.link;
  if (entry.isFolder) return Icons.folder_outlined;
  return _icons[extension.toLowerCase()] ??
      (entry.mode & 73 != 0
          ? Icons.terminal
          : Icons.insert_drive_file_outlined);
}
