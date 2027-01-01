import 'dart:math';
import 'dart:ui' as ui;

import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../ui/dark_look.dart';
import 'reader.dart';

class PictureView extends StatefulWidget {
  const PictureView(this.reader, {super.key, required this.actual});
  final FileReader reader;
  final bool actual;

  @override
  State<PictureView> createState() => _PictureViewState();
}

class _PictureViewState extends State<PictureView> {
  late final _bytes = widget.reader.client.read(
    widget.reader.file,
    end: widget.reader.size,
  );
  Size? _size;
  ui.Image? _image;
  Object? _error;

  @override
  void dispose() {
    _image?.dispose();
    super.dispose();
  }

  Future<void> _decode(Size size) async {
    _size = size;
    _error = null;
    ui.ImmutableBuffer? buffer;
    ui.ImageDescriptor? descriptor;
    ui.Codec? codec;
    try {
      final bytes = await _bytes;
      if (!mounted || size != _size) return;
      buffer = await ui.ImmutableBuffer.fromUint8List(bytes);
      descriptor = await ui.ImageDescriptor.encoded(buffer);
      final scale = min(
        1.0,
        min(size.width / descriptor.width, size.height / descriptor.height),
      );
      final width = max(1, (descriptor.width * scale).round());
      final height = max(1, (descriptor.height * scale).round());
      if (width * height > 32000000) throw const _TooLarge();
      codec = await descriptor.instantiateCodec(
        targetWidth: width,
        targetHeight: height,
      );
      final frame = await codec.getNextFrame();
      if (!mounted || size != _size) {
        frame.image.dispose();
        return;
      }
      _image?.dispose();
      setState(() => _image = frame.image);
    } catch (error) {
      if (mounted && size == _size) setState(() => _error = error);
    } finally {
      codec?.dispose();
      descriptor?.dispose();
      buffer?.dispose();
    }
  }

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      final ratio = MediaQuery.devicePixelRatioOf(context);
      final size = widget.actual ? Size.infinite : constraints.biggest * ratio;
      final t = AppLocalizations.of(context);
      if (widget.reader.size > 64 << 20) {
        return Center(child: Text(t.viewerImageLarge));
      }
      if (_size != size) _decode(size);
      if (_error is _TooLarge) return Center(child: Text(t.viewerImageLarge));
      if (_error != null) return Center(child: ErrorMessage(_error!));
      if (_image == null) return Center(child: Text(t.dialogLoading));
      final image = ColoredBox(
        // Black drawings on transparency need a white page.
        color: keepColor(context, Colors.white),
        child: RawImage(
          image: _image,
          scale: ratio,
          fit: BoxFit.scaleDown,
          invertColors: MediaQuery.invertColorsOf(context),
        ),
      );
      return Center(
        child: widget.actual
            ? SingleChildScrollView(
                child: SingleChildScrollView(
                  scrollDirection: Axis.horizontal,
                  child: image,
                ),
              )
            : image,
      );
    },
  );
}

class _TooLarge implements Exception {
  const _TooLarge();
}
