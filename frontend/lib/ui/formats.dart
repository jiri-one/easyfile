import 'dart:io';

import 'package:flutter/widgets.dart';
import 'package:intl/intl.dart';

String? _locale(String variable, Map<String, String> environment) {
  for (final key in ['LC_ALL', variable, 'LANG']) {
    final value = environment[key];
    if (value != null && value.isNotEmpty) {
      return Intl.canonicalizedLocale(value.split('.').first.split('@').first);
    }
  }
  return null;
}

Locale? messageLocale([Map<String, String>? environment]) {
  final env = environment ?? Platform.environment;
  for (final name in (env['LANGUAGE'] ?? '').split(':')) {
    if (name.startsWith('cs')) return const Locale('cs');
    if (name.startsWith('en')) return const Locale('en');
  }
  final name = _locale('LC_MESSAGES', env);
  return name == null ? null : Locale(name.startsWith('cs') ? 'cs' : 'en');
}

class Formats {
  Formats({required String numeric, required String time})
    : _integer = NumberFormat.decimalPattern(numeric),
      _decimal = NumberFormat('#,##0.0', numeric),
      _date = time.startsWith('cs')
          ? DateFormat('dd.MM.yy H:mm', time)
          : DateFormat.yMd(time).add_jm();

  static Formats of(BuildContext context) =>
      system(Localizations.localeOf(context).toString());

  static Formats system(String fallback, [Map<String, String>? environment]) {
    final env = environment ?? Platform.environment;
    final numeric = _locale('LC_NUMERIC', env);
    final time = _locale('LC_TIME', env);
    return _cache[(numeric, time, fallback)] ??= Formats(
      numeric: Intl.verifiedLocale(
        numeric ?? fallback,
        NumberFormat.localeExists,
        onFailure: (_) => fallback,
      )!,
      time: Intl.verifiedLocale(
        time ?? fallback,
        DateFormat.localeExists,
        onFailure: (_) => fallback,
      )!,
    );
  }

  static final _cache = <(String?, String?, String), Formats>{};
  final NumberFormat _integer;
  final NumberFormat _decimal;
  final DateFormat _date;

  String number(int value) => _integer.format(value);
  String date(DateTime value) => _date.format(value);
  String size(int bytes) {
    if (bytes < 1024) return '${number(bytes)} B';
    const units = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB', 'EiB'];
    var value = bytes / 1024;
    var index = 0;
    while (value >= 1024 && index < units.length - 1) {
      value /= 1024;
      index++;
    }
    return '${_decimal.format(value)} ${units[index]}';
  }
}
