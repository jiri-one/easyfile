import 'package:intl/intl.dart';

import '../backend/models.dart';

final _size = RegExp(
  r'^(\d+)(?:[.,](\d+))?\s*(?:([kmgtpe])(i)?)?b?$',
  caseSensitive: false,
);

int? parseSize(String input) {
  input = input.trim();
  if (input.isEmpty) return 0;
  final match = _size.firstMatch(input);
  if (match == null) return null;
  final fraction = match[2] ?? '';
  final unit = match[3]?.toLowerCase();
  final power = unit == null ? 0 : 'kmgtpe'.indexOf(unit) + 1;
  final factor = BigInt.from(match[4] == null ? 1000 : 1024).pow(power);
  final number = BigInt.parse('${match[1]}$fraction');
  final divisor = BigInt.from(10).pow(fraction.length);
  final bytes = (number * factor + divisor ~/ BigInt.two) ~/ divisor;
  return bytes.isValidInt ? bytes.toInt() : null;
}

enum Period {
  any,
  today,
  week,
  month,
  year,
  between;

  Limits? limits(DateTime now) {
    final day = now.day;
    final start = switch (this) {
      today => DateTime(now.year, now.month, day),
      week => DateTime(now.year, now.month, day - 6),
      month => DateTime(now.year, now.month, day - 29),
      year => DateTime(now.year),
      _ => null,
    };
    if (this == between) return null;
    if (start == null) return (min: 0, max: 0);
    final end = this == year
        ? DateTime(now.year + 1)
        : DateTime(now.year, now.month, day + 1);
    return (min: _nanos(start), max: _nanos(end) - 1);
  }
}

int _nanos(DateTime date) => date.microsecondsSinceEpoch * 1000;

String formatDay(int nanos) => nanos == 0
    ? ''
    : DateFormat('yyyy-MM-dd')
          .format(DateTime.fromMicrosecondsSinceEpoch(nanos ~/ 1000));

int? parseDay(String input, String locale, {bool end = false}) {
  input = input.trim();
  if (input.isEmpty) return 0;
  final date =
      DateFormat('yyyy-MM-dd').tryParseStrict(input) ??
      DateFormat('d.M.y').tryParseStrict(input.replaceAll(' ', '')) ??
      DateFormat.yMd(locale).tryParseStrict(input);
  if (date == null || date.year < 1678 || date.year > 2261) return null;
  if (!end) return _nanos(date);
  // Local calendar days can have 23 or 25 hours.
  return _nanos(DateTime(date.year, date.month, date.day + 1)) - 1;
}
