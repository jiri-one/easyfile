# EasyFile

A two-panel file manager for the keyboard and e-ink displays, with a backend that runs on every machine you copy files between.

The backend is a small Go program. Install it on a NAS, a server or a phone, and the files are copied where they lie: a copy between two disks of the NAS never leaves the NAS, and a copy from the phone to the server goes straight between them. The app on your computer only shows the progress, and the copy goes on when you close it.

EasyFile is in early development.

- `backend/`: the backend in Go
- `frontend/`: the app in Flutter, for Linux and Android
- [`docs/api.md`](docs/api.md): the API between them

The Python prototype from 2021 and 2022 is under the tag [`python-prototype`](https://github.com/jiri-one/easyfile/tree/python-prototype).

## License

[GPL-3.0](LICENSE)
