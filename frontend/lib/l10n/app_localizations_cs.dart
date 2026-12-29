// ignore: unused_import
import 'package:intl/intl.dart' as intl;

import 'app_localizations.dart';

// ignore_for_file: type=lint

/// The translations for Czech (`cs`).
class AppLocalizationsCs extends AppLocalizations {
  AppLocalizationsCs([String locale = 'cs']) : super(locale);

  @override
  String get appTitle => 'EasyFile';

  @override
  String get dialogCancel => 'Zrušit';

  @override
  String get dialogChangedHost =>
      'Klíč serveru se změnil. Připojení bylo zastaveno. Ověřte klíč u správce serveru.';

  @override
  String get dialogClose => 'Zavřít';

  @override
  String get dialogDenied => 'K této akci nemáte oprávnění.';

  @override
  String get dialogDetails => 'Podrobnosti';

  @override
  String get dialogError => 'Operaci se nepodařilo dokončit';

  @override
  String get dialogExists => 'Položka s tímto názvem již existuje.';

  @override
  String get dialogInvalid => 'Zkontrolujte název a cestu.';

  @override
  String get dialogLoading => 'Načítání…';

  @override
  String get dialogNeedsCode => 'Zadejte párovací kód.';

  @override
  String get dialogNoSpace => 'Na disku není dost místa.';

  @override
  String get dialogNoTrash => 'Zde není k dispozici koš.';

  @override
  String get dialogNotEmpty => 'Složka není prázdná.';

  @override
  String get dialogNotFound => 'Položka již není k dispozici.';

  @override
  String get dialogOK => 'OK';

  @override
  String get dialogOffline => 'Druhý počítač není dostupný.';

  @override
  String get dialogPassword => 'Zadejte heslo.';

  @override
  String get dialogRetry => 'Zkusit znovu';

  @override
  String get dialogUnauthorized => 'Nejprve tento počítač spárujte.';

  @override
  String get dialogUnknownHost => 'Před připojením ověřte otisk klíče serveru.';

  @override
  String get dialogUnsupported => 'Tato akce zde není dostupná.';

  @override
  String get dialogUpdate =>
      'Počítače potřebují vzájemně kompatibilní verze EasyFile.';

  @override
  String get dialogWrongCode => 'Kód není správný nebo jeho platnost vypršela.';

  @override
  String get programEditor => 'Vyberte textový editor';

  @override
  String get programFilter => 'Filtrovat programy';

  @override
  String get programNone => 'Žádné programy nenalezeny';

  @override
  String get viewerActual => 'Skutečná velikost';

  @override
  String get viewerEdit => 'Upravit';

  @override
  String get viewerEmpty => 'Prázdný soubor';

  @override
  String get viewerFind => 'Najít';

  @override
  String get viewerFit => 'Přizpůsobit oknu';

  @override
  String get viewerHex => 'Šestnáctkově';

  @override
  String get viewerImageLarge =>
      'Tento obrázek je příliš velký pro bezpečné zobrazení.';

  @override
  String get viewerNext => 'Další soubor';

  @override
  String get viewerNextMatch => 'Najít další';

  @override
  String get viewerNotFound => 'Žádná další shoda';

  @override
  String get viewerPageDown => 'Další stránka';

  @override
  String get viewerPageUp => 'Předchozí stránka';

  @override
  String get viewerPrevious => 'Předchozí soubor';

  @override
  String get viewerSearching => 'Hledání…';

  @override
  String get viewerWrap => 'Zalamovat řádky';
}
