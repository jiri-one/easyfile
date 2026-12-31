# Run EasyFile on a server

Run the commands from the `backend` directory. Choose a user service or a
container. Both listen on TCP port 13279. Allow connections from your LAN only.
Share the pairing code only with the device you are adding.

## User service

Use an account that can access the files to share. Enable lingering once so
the service runs from boot and stays up after logout.

```sh
go build -o "$HOME/.local/bin/easyfile-backend" ./cmd/easyfile-backend
sudo ln -s "$HOME/.local/bin/easyfile-backend" /usr/local/bin/
install -Dm644 packaging/easyfile-backend.service "$HOME/.config/systemd/user/easyfile-backend.service"
loginctl enable-linger
systemctl --user daemon-reload
systemctl --user enable --now easyfile-backend
easyfile-backend pair
easyfile-backend devices
```

The link puts the command on the `PATH`, also for
`ssh nas easyfile-backend pair`. Updates replace only the file in the home
folder and need no root.

Run the commands as the same user over SSH. The CLI uses the service's Unix
socket in `$XDG_RUNTIME_DIR/easyfile`. `easyfile-backend forget ID` stops
letting a device in. If a device was stolen, run `easyfile-backend forget --all`
instead, which also changes the server's key, and pair the others again.

After updating the executable, run `systemctl --user restart easyfile-backend`.
The service blocks privilege elevation, including setuid FUSE helpers. For
desktop use, let the app start its own backend.

## Container

The example uses `/srv/data` for files and `/srv/easyfile` for private state.
Set `EASYFILE_DATA` and `EASYFILE_STATE` to change the host directories.
Create both first. The chosen UID and GID must have access to the data and
own the private state directory. Keep that directory outside the data tree
and preserve it across upgrades to retain keys, pairings and jobs.

```sh
export EASYFILE_UID="$(id -u)" EASYFILE_GID="$(id -g)"
docker compose -f packaging/compose.yaml up -d --build
docker compose -f packaging/compose.yaml exec easyfile /easyfile-backend pair
docker compose -f packaging/compose.yaml exec easyfile /easyfile-backend devices
```

Use the server's LAN address if the pairing command shows only a container
address. The client sees the shared folder as `/srv/data`.
