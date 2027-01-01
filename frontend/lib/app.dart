import 'dart:async';
import 'dart:io';

import 'package:flutter/services.dart' show SystemUiOverlayStyle;
import 'package:material_ui/material_ui.dart';

import 'backend/address.dart';
import 'backend/backend.dart';
import 'backend/client.dart';
import 'backend/models.dart' hide ConnectionState;
import 'l10n/app_localizations.dart';
import 'operations/common.dart';
import 'platform/host.dart';
import 'services.dart';
import 'settings/settings.dart';
import 'ui/dark_look.dart';
import 'ui/ui.dart';
import 'window/window.dart';

class EasyFile extends StatefulWidget {
  const EasyFile(this.host, {super.key});
  final Host host;

  @override
  State<EasyFile> createState() => _EasyFileState();
}

class _EasyFileState extends State<EasyFile> with WidgetsBindingObserver {
  Backend? _backend;
  Settings? _settings;
  Location? _home;
  Object? _error;
  bool _needsAccess = false;
  bool _starting = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _start();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _backend?.dispose();
    _settings?.dispose();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed && _needsAccess) _start();
  }

  Future<void> _start() async {
    if (_starting) return;
    _starting = true;
    try {
      final host = widget.host;
      if (!await host.hasStorageAccess()) {
        _needsAccess = true;
        return;
      }
      _needsAccess = false;
      _error = null;
      final (socket, settings) = await (
        host.startBackend(),
        Settings.load(host.configFolder),
      ).wait;
      if (!mounted) return;
      _settings = settings;
      final backend = _backend = Backend(
        BackendClient(socket, queue: () => settings.queue),
      );
      final info = await backend.client.info();
      if (!mounted) return;
      unawaited(backend.start());
      _home = Location(info.home);
    } catch (e) {
      if (!mounted) return;
      _backend?.dispose();
      _backend = null;
      _error = e;
    } finally {
      _starting = false;
      if (mounted) setState(() {});
    }
  }

  Widget _loading(BuildContext context) {
    final t = AppLocalizations.of(context);
    return Scaffold(
      body: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(t.appTitle, style: Theme.of(context).textTheme.titleLarge),
                const SizedBox(height: 18),
                if (_needsAccess) ...[
                  Text(t.panelPermission),
                  const SizedBox(height: 24),
                  FileButton(
                    t.panelAccess,
                    widget.host.requestStorageAccess,
                    primary: true,
                  ),
                ] else if (_error != null) ...[
                  Text(
                    _error is BackendError
                        ? errorMessage(context, _error!)
                        : displayName(_error.toString()),
                  ),
                  const SizedBox(height: 18),
                  FileButton(t.dialogRetry, _start, autofocus: true),
                ] else
                  Text(t.dialogLoading),
              ],
            ),
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) => ValueListenableBuilder(
    valueListenable: widget.host.font,
    builder: (context, font, _) => _app(context, font),
  );

  Widget _app(BuildContext context, DesktopFont? font) {
    final settings = _settings;
    final home = _home;
    final backend = _backend;
    final locale = Platform.isLinux ? messageLocale() : null;
    Widget app(double zoom, Widget body) => MaterialApp(
      title: 'EasyFile',
      debugShowCheckedModeBanner: false,
      locale: locale,
      supportedLocales: AppLocalizations.supportedLocales,
      localizationsDelegates: AppLocalizations.localizationsDelegates,
      localeResolutionCallback: (locale, supported) =>
          locale?.languageCode == 'cs'
          ? const Locale('cs')
          : const Locale('en'),
      theme: fileTheme(
        phone: Platform.isAndroid || isPhone(context),
        fontFamily: font?.family,
      ),
      themeAnimationDuration: Duration.zero,
      actions: {...WidgetsApp.defaultActions, ScrollIntent: _PageAction()},
      builder: (context, child) {
        final media = MediaQuery.of(context);
        final scale = (font?.size ?? 14) / 14 * zoom;
        final page = DarkLook(child: child!);
        return MediaQuery(
          data: media.copyWith(
            disableAnimations: true,
            textScaler: scale == 1
                ? media.textScaler
                : TextScaler.linear(media.textScaler.scale(14) / 14 * scale),
          ),
          child: FileInput(
            child: Platform.isAndroid
                ? AnnotatedRegion<SystemUiOverlayStyle>(
                    value: const SystemUiOverlayStyle(
                      statusBarColor: Colors.white,
                      statusBarIconBrightness: Brightness.dark,
                      systemNavigationBarColor: Colors.white,
                      systemNavigationBarIconBrightness: Brightness.dark,
                      systemNavigationBarContrastEnforced: false,
                    ),
                    child: page,
                  )
                : page,
          ),
        );
      },
      home: body,
    );
    if (settings == null || home == null || backend == null) {
      return app(1, Builder(builder: _loading));
    }
    return Services(
      backend: backend,
      settings: settings,
      host: widget.host,
      child: ListenableBuilder(
        listenable: settings,
        builder: (context, child) => app(settings.zoom, child!),
        child: FileWindow(home: home),
      ),
    );
  }
}

/// E-ink would show every step of the default animation.
class _PageAction extends ScrollAction {
  @override
  void invoke(ScrollIntent intent, [BuildContext? context]) {
    final list =
        Scrollable.maybeOf(context!) ??
        PrimaryScrollController.maybeOf(context)
            ?.positions
            .singleOrNull
            ?.context;
    if (list is! ScrollableState) return;
    final position = list.position;
    if (position.physics.shouldAcceptUserOffset(position)) {
      position.moveTo(
        position.pixels + ScrollAction.getDirectionalIncrement(list, intent),
      );
    }
  }
}
