# EasyFile

[English](README.md) · **Čeština**

EasyFile je dvoupanelový správce souborů pro Linux a Android, česky a anglicky. Je dělaný pro klávesnici a e-inkové displeje a v tmavém režimu systému se obrátí do černé. Na každém zařízení běží malý backend, takže se soubory kopírují tam, kde leží.

![EasyFile se složkou počítače vlevo a složkou NASu vpravo](docs/window.png)

## Proč backend na každém zařízení

Připojte si k počítači dva disky z NASu a zkopírujte film z jednoho na druhý: celý film poputuje do počítače a zase zpátky. Když na NASu běží EasyFile, stejná kopie proběhne uvnitř NASu. Kopie z telefonu na server jde rovnou mezi nimi.

Aplikace jen ukazuje průběh. Můžete ji zavřít nebo počítač vypnout a kopírování poběží dál. Až se vrátíte, uvidíte, jak dopadlo.

## Co umí

- **Dva panely** s kartami, historií, záložkami, připnutými místy a údajem o volném místě. Začněte psát a kurzor skočí na soubor.
- **Další zařízení**: EasyFile, SSH a FTP. Složka připojená přes NFS zůstává obyčejnou složkou, ale kopírování v ní udělá backend na NASu, pokud tam běží.
- **Kopie, které doběhnou**: po výpadku spojení nebo restartu kopírování pokračuje tam, kde skončilo. O souborech, které už v cíli jsou, rozhodnete předem, takže pak můžete odejít.
- **Úlohy ve správném pořadí**: úloha, která sahá na stejné soubory jako jiná rozdělaná, na ni počká. Soubory ze složky můžete přesunout a složku hned smazat; když se něco nepřesune, zůstane. Ostatní úlohy běží souběžně, nebo podle nastavení všechny jedna po druhé.
- **Koš** společný s ostatními programy v Linuxu a vrácení poslední operace.
- **Vaše programy** otevřou soubory z jiných zařízení, jako by byly na vašem disku, takže se ve filmu na NASu dá přetáčet. **Otevřít pomocí…** umí změnit i výchozí program.
- **Prohlížeč** obrázků a textů libovolné velikosti, F4 pro váš editor, F9 pro váš terminál ve složce.
- **Hledání** podle názvu, textu, druhu, velikosti a data, i s regulárními výrazy. Běží na zařízení, které soubory má, a s výsledky se pracuje jako se složkou.
- **Porovnání složek** ukáže, čím se dvě složky liší, i když je každá na jiném zařízení, a srovná je v jednom směru nebo v obou. Co se zkopíruje, nahradí a přesune do koše, uvidíte předem.
- **Archivy**: zabalí a rozbalí `.zip`, `.tar.gz` a `.tar.zst`, rozbalí i `.tar`, `.tar.bz2` a `.tar.xz`.
- **V telefonu** stejný správce s jedním panelem najednou a přístup k telefonu z ostatních zařízení.
- Každou klávesovou zkratku jde změnit.

## Instalace

### Linux

Potřebujete Flutter 3.50 s podporou linuxového desktopu, Go 1.27, Python 3, CMake, Ninja, vývojové soubory GTK 3 a `fusermount3` pro otevírání souborů z jiných zařízení.

```sh
python3 scripts/linux_desktop.py --install
```

Příkaz sestaví aplikaci i s backendem a přidá EasyFile mezi vaše aplikace. Backend si aplikace spouští sama. Po `git pull` se nová verze sestaví při dalším spuštění.

Ostatní programy dál otevírají složky ve vašem dosavadním správci souborů. Aby používaly EasyFile, spusťte `xdg-mime default one.jiri.easyfile.desktop inode/directory`.

### Server

Backend je jediný program bez závislostí. Službu pro systemd i kontejner popisuje [návod pro server](backend/packaging/README.md) (anglicky).

### Android

EasyFile potřebuje Android 11 nebo novější. Podpisový klíč zapište do `frontend/android/key.properties` a spusťte:

```sh
scripts/android_release.sh
```

APK najdete v `frontend/build/app/outputs/flutter-apk/`.

## Připojení dalšího zařízení

1. Na zařízení se soubory spusťte `easyfile-backend pair`, nebo v aplikaci otevřete **Přístup z jiných zařízení**, povolte přístup a zvolte **Zobrazit párovací kód**.
2. Na druhém zařízení stiskněte Ctrl+K, přidejte připojení a zadejte adresu a kód.

Kód platí jednou a deset minut. Potom se zařízení poznají podle svých klíčů. Když některé dostane ve vaší síti novou adresu, EasyFile ho sám najde.

Spárované zařízení může v EasyFile se soubory dělat všechno, co váš účet. Párujte jen zařízení, kterým věříte, a port TCP 13279 nechte jen ve své síti. `easyfile-backend devices` vypíše spárovaná zařízení a `easyfile-backend forget ID` jedno odebere.

Když se spárované zařízení **ztratí nebo ho někdo ukradne**, odebrat ho nestačí, protože mohlo přečíst i tajný klíč zařízení, na které mělo přístup. Tam zvolte **Odebrat všechna a změnit klíč**, nebo spusťte `easyfile-backend forget --all`. Ostatní pak spárujte znovu.

## Klávesy

| Klávesa | |
|---|---|
| Tab | Druhý panel |
| Písmena | Skok na název; ↑ a ↓ jdou na další shodu |
| Page Up / Page Down, boční tlačítka BOOX Leaf2 | Předchozí / další stránka |
| Enter / Ctrl+Enter | Otevřít / otevřít pomocí… |
| Backspace, Alt+← / → | Nadřazená složka, zpět a vpřed |
| Ctrl+← / → | Otevřít složku v levém / pravém panelu |
| Ctrl+L | Napsat cestu |
| Ctrl+Shift+C, pravé tlačítko nebo podržení na cestě či výzvě příkazového řádku | Zkopírovat umístění složky jako text |
| Alt+F1 / Alt+F2 | Místa pro levý / pravý panel |
| Alt+1 … Alt+9 | Připnutá místa |
| Ctrl+D / Ctrl+B | Přidat složku do záložek / ukázat záložky |
| Ctrl+T / Ctrl+W | Nová karta / zavřít kartu |
| Insert, mezerník, Shift+šipky | Výběr; mezerník také spočítá velikost složky |
| + / - / * | Vybrat / odebrat podle masky, obrátit výběr |
| F2 | Přejmenovat |
| F3 / F4 | Prohlédnout / upravit |
| F5 / F6 | Kopírovat / přesunout do druhého panelu |
| F7 / Shift+F4 | Nová složka / nový textový soubor |
| F8 | Do koše, nebo smazat navždy, podle nastavení |
| Delete / Shift+Delete | Do koše / smazat navždy |
| F9 | Terminál ve složce |
| Ctrl+C, Ctrl+X, Ctrl+V | Schránka společná s ostatními programy |
| Ctrl+Z | Vrátit poslední operaci |
| Ctrl+F | Hledat |
| Ctrl+Y | Porovnat složky v obou panelech |
| Alt+C / Alt+U | Zabalit / rozbalit |
| Alt+Enter | Vlastnosti |
| Ctrl+H | Skryté soubory |
| Ctrl+J / Ctrl+K | Úlohy / připojení |
| Ctrl++ / Ctrl+- | Velikost textu |
| Alt+M / Shift+F10 | Hlavní nabídka / nabídka souboru |
| Ctrl+, | Nastavení |
| Ctrl+? | Všechny zkratky a jejich změna |

## Vývoj

- `backend/`: backend v Go. `go test -race ./...`
- `EASYFILE_SEEDS=1000-9000 go test ./internal/jobs -run TestPowerCuts` vyzkouší další náhodné úlohy se simulovanými výpadky proudu a chybami disku.
- `backend/e2e/run.sh` pustí v Linuxu několik skutečných backendů proti sobě: kopie mezi stroji, pády, výpadky spojení, SSH, FTP. Testy FTP potřebují `pip install -r backend/e2e/requirements.txt`.
- `frontend/`: aplikace ve Flutteru. `flutter analyze`, `flutter test`
- `frontend/integration_test/run.sh` otestuje aplikaci v Linuxu klávesnicí pod Xvfb se skutečnými backendy.
- `frontend/integration_test/run.sh emulator-5580` otestuje dotykové ovládání na emulátoru Androidu nebo na testovacím telefonu. Zadejte jeho sériové číslo z adb.
- `wear/`: aplikace pro hodinky s Wear OS v Kotlinu, zatím nevydaná. `./gradlew testDebugUnitTest`, `./gradlew assembleRelease`
- [`docs/api.md`](docs/api.md): API mezi nimi (anglicky)

Pythonový prototyp z let 2021 a 2022 je pod značkou [`python-prototype`](https://github.com/jiri-one/easyfile/tree/python-prototype).

## Licence

[GPL-3.0](LICENSE)
