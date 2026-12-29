import 'package:easyfile/search/limits.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('sizes distinguish decimal and binary units and reject overflow', () {
    expect(parseSize(''), 0);
    expect(parseSize('80 B'), 80);
    expect(parseSize('500 k'), 500000);
    expect(parseSize('1,5 GB'), 1500000000);
    expect(parseSize('2 GiB'), 2 << 30);
    expect(parseSize('0.5 MiB'), 524288);
    expect(parseSize('9223372036854775807'), 9223372036854775807);
    for (final s in ['9223372036854775808', '12 EiB', '-1', 'KB', '12 xb']) {
      expect(parseSize(s), isNull, reason: s);
    }
  });

  test('dates use whole local days and accept Czech, English and ISO', () {
    final day = DateTime(2026, 12, 29);
    final start = day.microsecondsSinceEpoch * 1000;
    final end = DateTime(2026, 12, 30).microsecondsSinceEpoch * 1000 - 1;
    for (final s in [
      '2026-12-29',
      '29.12.2026',
      '29. 12. 2026',
      '12/29/2026',
    ]) {
      expect(parseDay(s, 'en_US'), start, reason: s);
      expect(parseDay(s, 'en_US', end: true), end, reason: s);
    }
    expect(formatDay(end), '2026-12-29');
    expect(parseDay('2026-02-29', 'en_US'), isNull);
    expect(parseDay('2026-13-01', 'en_US'), isNull);
    expect(Period.today.limits(day), (min: start, max: end));
    expect(formatDay(Period.week.limits(day)!.min), '2026-12-23');
    expect(formatDay(Period.month.limits(day)!.min), '2026-11-30');
    expect(formatDay(Period.year.limits(day)!.min), '2026-01-01');
  });
}
