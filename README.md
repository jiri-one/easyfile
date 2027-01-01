# EasyFile

**English** · [Čeština](README.cs.md)

EasyFile is a two-panel file manager for Linux and Android, in English and Czech. It is made for the keyboard and for e-ink displays, and it turns black with the system's dark mode. A small backend runs on every machine, so files are copied where they lie.

![EasyFile with a folder of the computer on the left and a folder of a NAS on the right](docs/window.png)

## Why a backend on every machine

Mount two disks of a NAS on your computer and copy a film from one to the other: the whole film travels to the computer and back. With EasyFile on the NAS, the same copy runs inside the NAS. A copy from the phone to the server goes straight between the two.

The app only shows the progress. Close it or turn the computer off, and the copy goes on. When you come back, you see how it ended.

## Features

- **Two panels** with tabs, history, bookmarks, pinned places and free space. Start typing and the cursor jumps to the file.
- **Other machines**: EasyFile, SSH and FTP. A folder mounted over NFS stays a normal folder, but copies in it are done by the backend of the NAS when there is one.
- **Copies that finish**: after a lost connection or a restart, a copy goes on where it stopped. You decide about files that already exist before the first one is written, so you can leave.
- **Jobs in the right order**: a job that touches the same files as an earlier one waits for it. Move the files out of a folder and delete the folder right away; if something was left behind, the folder stays. The other jobs run side by side, or a setting runs them all one after another.
- **Trash** shared with other programs on Linux, and undo.
- **Your programs** open files of other machines as if they were on your disk, so a player can seek in a film on the NAS. **Open with…** can also change the default program.
- **A viewer** for images and for text of any size, F4 for your editor, F9 for your terminal in the folder.
- **Search** by name, text, kind, size and date, with regular expressions. It runs on the machine that has the files, and the results work like a folder.
- **Comparing folders** shows what differs between two folders, also on two machines, and brings them in line in one direction or both. You see what will be copied, replaced and moved to the trash before it happens.
- **Archives**: packs and unpacks `.zip`, `.tar.gz` and `.tar.zst`, unpacks also `.tar`, `.tar.bz2` and `.tar.xz`.
- **On a phone** the same manager with one panel at a time, and access to the phone from your other machines.
- Every shortcut can be changed.

## Install

### Linux

You need Flutter 3.50 with Linux desktop support, Go 1.27, Python 3, CMake, Ninja, the GTK 3 development files, and `fusermount3` to open files of other machines.

```sh
python3 scripts/linux_desktop.py --install
```

This builds the app and its backend and adds EasyFile to your applications. The app starts the backend itself. After `git pull`, the next start builds the new version.

Other programs keep opening folders in your current file manager. To let them use EasyFile, run `xdg-mime default one.jiri.easyfile.desktop inode/directory`.

### Server

The backend is one program without dependencies. [Run EasyFile on a server](backend/packaging/README.md) describes a systemd service and a container.

### Android

EasyFile needs Android 11 or later. Put your signing key into `frontend/android/key.properties`, then:

```sh
scripts/android_release.sh
```

The APK is in `frontend/build/app/outputs/flutter-apk/`.

## Connect a machine

1. On the machine with the files, run `easyfile-backend pair`, or open **Access from other machines** in the app, allow the access and choose **Show pairing code**.
2. On the other one, press Ctrl+K, add a connection and enter the address and the code.

The code works once and for ten minutes. Then the machines know each other by their keys. A machine that gets a new address in your network is found again by itself. A phone may need EasyFile on its screen for that.

The paired machine can do in EasyFile everything that your account can do with the files there. Pair only machines you trust, and keep TCP port 13279 inside your network. `easyfile-backend devices` lists the paired machines and `easyfile-backend forget ID` removes one.

Removing is not enough for a **lost or stolen machine**, because it could read the secret key of the machine that let it in. There choose **Revoke all and change the key**, or run `easyfile-backend forget --all`. Then pair the others again.

## Keyboard

| Key | |
|---|---|
| Tab | The other panel |
| Letters | Jump to the name; ↑ and ↓ go to the next match |
| Page Up / Page Down, the side buttons of a BOOX Leaf2 | Previous / next page |
| Enter / Ctrl+Enter | Open / open with… |
| Backspace, Alt+← / → | Parent folder, back and forward |
| Ctrl+← / → | Open the folder in the left / right panel |
| Ctrl+L | Type a path |
| Ctrl+Shift+C, right-click or hold the path or the command prompt | Copy the location of the folder as text |
| Alt+F1 / Alt+F2 | Places for the left / right panel |
| Alt+1 … Alt+9 | Pinned places |
| Ctrl+D / Ctrl+B | Bookmark the folder / show the bookmarks |
| Ctrl+T / Ctrl+W | New tab / close the tab |
| Insert, Space, Shift+arrows | Select; Space also counts the size of a folder |
| + / - / * | Select / deselect by a pattern, invert |
| F2 | Rename |
| F3 / F4 | View / edit |
| F5 / F6 | Copy / move to the other panel |
| F7 / Shift+F4 | New folder / new text file |
| F8 | Move to trash, or delete for good, as you set it |
| Delete / Shift+Delete | Move to trash / delete for good |
| F9 | Terminal in the folder |
| Ctrl+C, Ctrl+X, Ctrl+V | Clipboard shared with other programs |
| Ctrl+Z | Undo |
| Ctrl+F | Search |
| Ctrl+Y | Compare the folders of both panels |
| Alt+C / Alt+U | Pack / unpack |
| Alt+Enter | Properties |
| Ctrl+H | Hidden files |
| Ctrl+J / Ctrl+K | Jobs / connections |
| Ctrl++ / Ctrl+- | Text size |
| Alt+M / Shift+F10 | Main menu / menu of the file |
| Ctrl+, | Settings |
| Ctrl+? | All shortcuts, and changing them |

## Development

- `backend/`: the backend in Go. `go test -race ./...`
- `EASYFILE_SEEDS=1000-9000 go test ./internal/jobs -run TestPowerCuts` tries more random jobs with simulated power cuts and disk errors.
- `backend/e2e/run.sh` runs real backends against each other in Linux: copies between machines, crashes, lost connections, SSH, FTP. The FTP tests need `pip install -r backend/e2e/requirements.txt`.
- `frontend/`: the app in Flutter. `flutter analyze`, `flutter test`
- `frontend/integration_test/run.sh` runs the Linux app by keyboard under Xvfb with real backends.
- `frontend/integration_test/run.sh emulator-5580` runs the touch tests on an Android emulator or a test phone. Use its adb serial.
- `wear/`: the app for Wear OS watches in Kotlin, not released yet. `./gradlew testDebugUnitTest`, `./gradlew assembleRelease`
- [`docs/api.md`](docs/api.md): the API between them

The Python prototype from 2021 and 2022 is under the tag [`python-prototype`](https://github.com/jiri-one/easyfile/tree/python-prototype).

## License

[GPL-3.0](LICENSE)
