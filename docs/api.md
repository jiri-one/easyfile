# Backend API

Every machine runs the same backend, and every backend serves the same HTTP API:

- **to the app on the same machine** over a Unix socket. There is no authentication, because the folder of the socket belongs to the user alone.
- **to paired machines** over TLS 1.3 on TCP port 13279. The client knows the server by its key, the server knows the client by its token, see [Pairing](#pairing).

The app talks only to the backend of its own machine. That backend browses the other machines for it, so the app sees one API and one list of jobs.

## Basics

Bodies are JSON. Times are Unix nanoseconds, sizes are bytes, both as integers.

A **location** is a place and an absolute path in it:

```json
{"fs": "nas", "path": "/srv/nfs1/film.mkv"}
```

`fs` is `local` for the machine itself, otherwise the id of a [connection](#connections). A paired machine may use only `local`: it never reaches further through the connections stored here. `fs` defaults to `local`.

File names on Linux are bytes. A byte that is not part of valid UTF-8 travels as the code point U+10FF00 plus the byte, and is turned back before the name reaches the disk.

An error has an HTTP status of 400 or more and this body:

```json
{"error": {"code": "exists", "message": "file already exists", "path": "/srv/nfs1/film.mkv"}}
```

| code | status | meaning |
|---|---|---|
| `invalid` | 400 | the request makes no sense, for example a folder copied into itself |
| `unauthorized` | 401 | the machine is not paired, or its token does not cover the path |
| `denied` | 403 | the system refuses access |
| `not_found` | 404 | no such file, job or connection |
| `exists` | 409 | the target exists |
| `not_empty` | 409 | the folder is not empty |
| `mounted` | 409 | a mount at or below this folder prevents moving, trashing or deleting it. `path` names the mount |
| `no_trash` | 409 | this place has no trash |
| `unsupported` | 422 | the place cannot do this |
| `no_space` | 507 | the disk is full |
| `offline` | 502 | the other machine does not answer |
| `needs_code` | 409 | the machine must be paired first |
| `wrong_code` | 409 | the pairing code is wrong or has expired |
| `needs_password` | 409 | the server wants a password |
| `unknown_host` | 409 | the SSH or FTP server needs confirmation. `message` holds the public key fingerprint |
| `host_key_changed` | 409 | the server no longer presents the expected key |
| `update_needed` | 409 | the other backend speaks an incompatible API |
| `internal` | 500 | anything else |

## This machine

`GET /v1/info`

```json
{"name": "desktop", "version": "0.1.0", "api": 1, "os": "linux", "key": "3fq…", "home": "/home/ann", "listening": false}
```

`GET /v1/settings`, `PUT /v1/settings` — socket only

```json
{"name": "desktop", "listen": false}
```

`listen` lets paired machines in.

`GET /v1/places?fs=` — where browsing can start

```json
[{"path": "/home/ann", "kind": "home"}, {"path": "/mnt/nfs1", "kind": "network"}]
```

`kind` is `home`, `root`, `disk`, `removable`, `network` or `storage` (shared storage on Android). Listing the places never waits for a network disk.

## Files

An **entry**:

```json
{"name": "film.mkv", "kind": "file", "size": 7945689088, "modified": 1735459200000000000, "mode": 420}
```

`kind` is `file`, `dir`, `link` or `other`. `mode` holds the permission bits; set-user-ID and the like do not travel between machines. A link also has `target`, the text of the link, and `targetKind`, which is missing when the link is broken.

| request | |
|---|---|
| `GET /v1/list?fs=&path=` | `{"path", "entries", "space"}`. `space` is `{"mount", "type", "free", "total"}` or missing. |
| `GET /v1/stat?fs=&path=` | `{"entry", "owner", "group", "inode", "etag"?, "mounted"?}`. Does not follow a link. For folders, `mounted` names a mount at or below the folder, including an automount. |
| `POST /v1/stats` | `{"fs", "paths"}`. Up to 1,024 paths. Returns an array in order, each item either `{"details": …}` as in stat or `{"error": …}`. Each path is checked against the ticket. |
| `GET /v1/space?fs=&path=` | `{"mount", "type", "free", "total"}` for the folder, without listing its contents. |
| `POST /v1/sync` | `{"fs", "path"}`. Flush the file system containing this folder. Available on a paired backend and with a write ticket. |
| `GET /v1/size?fs=&path=` | `{"files", "dirs", "bytes"}` of a whole folder. Closing the request stops the counting. |
| `GET /v1/content?fs=&path=` | The bytes. Supports `Range` and `If-Range`; the `ETag` changes with the size or the time of the file. |
| `PUT /v1/content?fs=&path=&…` | Writes a file, see below. |
| `GET /v1/partial?fs=&path=&part=` | `{"size"}` of an unfinished file, 0 when there is none. |
| `DELETE /v1/partial?fs=&path=&part=` | Drops an unfinished file. |
| `POST /v1/mkdir` | `{"fs", "path"}`. The parent must exist. |
| `POST /v1/create` | `{"fs", "path"}`. An empty file; fails when the path exists. |
| `POST /v1/symlink` | `{"fs", "path", "target"}`. Accepts the same replacement condition as rename. |
| `POST /v1/rename` | `{"fs", "from", "to", "replace"}`. Within one file system. Use the target’s `etag` from stat for `replace` to replace that exact version (otherwise `exists`), `"*"` or `true` for any, and `false` or omit it to keep existing files. |
| `POST /v1/attributes` | `{"fs", "path", "mode", "modified"}`. Missing fields stay as they are. |
| `DELETE /v1/entry?fs=&path=` | One file, link or empty folder, for good. |
| `POST /v1/localpath` | `{"fs", "path"}` → `{"path"}`. A path that programs on this machine can open. Socket only. |

`PUT /v1/content` writes into an unfinished file beside the target and renames it when the body is complete, so nobody ever sees half a file under the final name. When available, the response header `EasyFile-ETag` gives the new file’s `etag` from stat.

- `modified`, `mode`: attributes of the new file, both optional.
- `replace` accepts the target’s `etag` from stat. `*` or `1` allows any replacement. By default an existing target is an error.
- `size`: the expected size of the whole file. A shorter body is an interruption, not the end.
- `sync=1` flushes a single save before reporting success. A job normally batches writes and flushes once before removing originals or after replacements.
- `part`: a name for the unfinished file, chosen by the sender. With it, an interrupted upload keeps what has arrived, and the next `PUT` continues from `offset`, which must equal the size that `GET /v1/partial` returns.

## Jobs

Everything that can take long is a job. A job belongs to the backend that runs it, goes on when nobody watches, survives a restart of the backend, and waits when the other machine is away.

`POST /v1/jobs` starts one and returns it:

```json
{
  "kind": "copy",
  "sources": [{"fs": "nas", "path": "/srv/nfs1/film.mkv"}],
  "dest": {"fs": "server", "path": "/home/ann"},
  "name": "new name.mkv",
  "conflicts": "ask"
}
```

| kind | |
|---|---|
| `copy`, `move` | `sources` go into the folder `dest`. `name` renames a single source. |
| `trash`, `delete` | `sources` only. `trash` fails with `no_trash` where there is none. |
| `pack` | `sources` into the archive `dest`; its extension gives the format: `.zip`, `.tar.gz`, `.tar.zst`. |
| `unpack` | the archive `sources[0]` into the folder `dest`. |

`conflicts` says what happens to files that already exist: `ask`, `overwrite`, `newer` (overwrite older ones), `skip` or `rename` (keep both). Existing folders are merged.

Copy, move and pack number repeated source names in selection order, for example `cover.jpg`, `cover (2).jpg`. The order survives a restart. A whole folder moved by rename counts as one item. If the file system refuses the rename, the totals grow to include the contents.

A **job**:

```json
{
  "id": "20261229-0a1b2c3d",
  "kind": "copy",
  "state": "running",
  "machine": "server",
  "sources": [{"fs": "nas", "path": "/srv/nfs1/film.mkv"}],
  "dest": {"fs": "server", "path": "/home/ann"},
  "files": {"done": 3, "total": 120},
  "bytes": {"done": 118000000, "total": 7945689088},
  "speed": 111000000,
  "current": "film.mkv",
  "started": 1735459200000000000,
  "finished": 0,
  "conflicts": [],
  "conflictCount": 0,
  "errors": [{"code": "denied", "message": "permission denied", "path": "/srv/nfs1/x"}],
  "errorCount": 1
}
```

| state | |
|---|---|
| `scanning` | counts the files and looks for conflicts |
| `asking` | waits for an answer about `conflicts`, before anything is written |
| `running` | |
| `waiting` | the other machine or disk is away; `errors` ends with the reason; goes on by itself |
| `paused` | |
| `done` | finished; `errorCount` files failed |
| `failed` | could not go on at all |
| `cancelled` | |

`machine` is the connection of the machine that does the work. A **conflict** is `{"path", "source": entry, "dest": entry}` with the path relative to `dest`. While asking, `conflicts` contains the first 1,000 conflicts and `conflictCount` gives the total. The answer applies to them all. A later unapproved target is left alone and reported as `exists`. An explicit policy in the original job applies to new conflicts too.

| request | |
|---|---|
| `GET /v1/jobs`, `GET /v1/jobs/{id}` | |
| `POST /v1/jobs/{id}/pause`, `…/resume`, `…/cancel` | |
| `POST /v1/jobs/{id}/answer` | `{"conflicts": "skip", "files": {"a/b.txt": "overwrite"}}`. `files` decides single paths, `conflicts` the rest. |
| `POST /v1/jobs/{id}/retry` | Tries only failed files or archive members again. A failed directory removal retries the empty directory alone. An unreadable directory is scanned again. |
| `DELETE /v1/jobs/{id}` | Forgets a finished job. |

### Where a job runs

The backend of the app decides:

1. Sources and target on one other backend: that backend does it alone, on its own disks.
2. Sources on one other backend, target on another: the target's backend pulls the files straight from the source's backend. When it cannot reach it, the source's backend pushes them.
3. Anything else runs here.

A folder mounted over NFS counts as a folder of the NFS server when that machine is a connection, so case 1 also covers a copy from `/mnt/nfs1` to `/mnt/nfs2`. The backend checks that both paths really are the same folder before it trusts this.

In case 2 the running backend gets the address of the other machine and a **ticket** for it instead of an `fs`:

```json
{"peer": {"address": "192.168.1.20:13279", "key": "3fq…", "token": "…"}, "path": "/srv/nfs1/film.mkv"}
```

`POST /v1/tickets` `{"paths": […], "rights": "read"}` → `{"id", "token"}` creates it, `DELETE /v1/tickets/{id}` ends it. `rights` is `read`, `move` (read, then delete) or `write`. A ticket is a token as in [Pairing](#pairing) that works only below its paths, only for its rights and for at most seven days.

### Undo

`GET /v1/undo` → `{"kind": "move", "count": 3}` or `null`; `POST /v1/undo` takes the last finished rename, move, copy, new folder or trash back and returns a job. Socket only.

## Events

`GET /v1/events` is a WebSocket. It first sends every job and connection, then their changes:

```json
{"type": "job", "job": {…}}
{"type": "job_removed", "id": "20261229-0a1b2c3d"}
{"type": "connection", "connection": {…}}
{"type": "connection_removed", "id": "nas"}
{"type": "changed", "location": {"fs": "local", "path": "/home/ann"}}
{"type": "paired", "device": {…}}
```

A running job is sent at most four times a second. The client sends the folders it shows, each message replaces the previous one:

```json
{"watch": [{"fs": "local", "path": "/home/ann"}, {"fs": "nas", "path": "/srv"}]}
```

`changed` then says that a folder should be read again.

## Connections

Socket only. A **connection**:

```json
{"id": "nas", "name": "NAS", "kind": "easyfile", "address": "192.168.1.20:13279", "user": "", "path": "/srv", "keyFile": "", "state": "online", "error": null}
```

`kind` is `easyfile`, `sftp` or `ftp`. `path` is where browsing starts; empty means the home folder. `keyFile` is a private SSH key, for `sftp` only. `state` is `offline`, `connecting` or `online`; `error` is the last error.

| request | |
|---|---|
| `GET /v1/connections` | |
| `POST /v1/connections` | Adds one, without connecting. The id comes from the name. |
| `PUT /v1/connections/{id}`, `DELETE /v1/connections/{id}` | |
| `POST /v1/connections/{id}/connect` | `{"code"}`, `{"password", "save"}` or `{"hostKey"}` answer the error of the previous attempt, all optional. |
| `POST /v1/connections/{id}/disconnect` | |
| `GET /v1/ssh-hosts` | The hosts of `~/.ssh/config`: `[{"alias", "address", "user", "keyFile"}]`. |

A request to an offline connection connects first. Passwords are stored only on request, in a file that only the user can read. The API never returns them.

An unknown SSH key or an untrusted FTP certificate causes `unknown_host`. Send the public key fingerprint as `hostKey` to confirm it. A different key later means `host_key_changed`. SSH keys are kept in `~/.ssh/known_hosts`.

FTP uses explicit TLS when the server offers it. An address beginning with `ftps://` requires TLS. Once the connection remembers a key, it also refuses a server that stops offering TLS.

## Pairing

The parts are common ones: TLS, a code that works like the join token of Docker Swarm, and a JWT for the machine that was let in.

Each backend creates a key on its first start. Its certificate is self-signed, so a client does not trust a name but remembers the key, as SSH does.

On the machine that lets in, over the socket:

| request | |
|---|---|
| `POST /v1/pairing` | `{"code": "KD7F-M2QX-9RTA-5HJK", "expires", "addresses"}`. Valid for ten minutes and one machine; five wrong attempts end it. |
| `DELETE /v1/pairing` | |
| `GET /v1/devices`, `DELETE /v1/devices/{id}` | Machines that are let in: `{"id", "name", "paired", "seen"}`. |

The code is ten bytes in Base32: the first seven of the SHA-256 of the server's public key, then three random ones. The client compares the first part with the key that it sees in the TLS connection, and only when they agree does it send the code. So the code never reaches a machine that stands in between:

`POST /v1/pair` `{"name", "code"}` → `{"name", "token"}`

The client stores the key and the token. From then on it refuses any other key at that address and sends `Authorization: Bearer <token>` with every request. The token is a JWT signed by the server for itself (HS256), `sub` is the id of the device. It works until the device is removed, and so do the tickets that the device asked for.

Case, spaces and dashes in a code do not matter. Its letters leave out I, O, 0 and 1.

Pairing works one way: the PC may then use the NAS, the NAS may not use the PC.

## Trash

| request | |
|---|---|
| `GET /v1/trash?fs=` | `[{"id", "name", "path", "deleted", "size", "kind"}]`, `path` is where it was. |
| `POST /v1/trash/restore` | `{"fs", "ids"}` |
| `POST /v1/trash/delete` | `{"fs", "ids"}`; without `ids` everything. |

## Search

`POST /v1/search` looks through a folder and answers with one JSON object per line as the files are found. The machine that holds the files does the work. Closing the request stops it.

```json
{
  "fs": "nas",
  "path": "/srv",
  "name": {"pattern": "*.md *.txt | draft* .git", "regexp": false, "matchCase": false},
  "text": {"pattern": "TODO", "regexp": false, "matchCase": false, "words": true},
  "kind": "file",
  "extensions": ["md", "txt"],
  "size": {"min": 0, "max": 1048576},
  "modified": {"min": 1735459200000000000, "max": 0},
  "hidden": false,
  "subfolders": true
}
```

Only `path` is required. By default the search includes subfolders and skips hidden entries. Missing or zero size and time limits are open. Both bounds are inclusive.

- `name.pattern`: patterns with `*` and `?`, separated by spaces; a pattern with a space stands in quotes. A word without `*` and `?` is a part of the name. Patterns after `|` leave out files, and folders with everything in them.
- `text.pattern`: a text on one line of the file. Binary files are skipped. `words` finds only whole words.
- `regexp`: the pattern is one regular expression in the [RE2 syntax](https://github.com/google/re2/wiki/Syntax) that may match anywhere in the name or on the line. An invalid expression returns `invalid` before the stream begins. The error message starts with `name: ` or `text: ` to identify the field.
- Without `matchCase` neither case nor accents matter; in a regular expression only case does not.
- `kind`: `file` or `dir`.
- `size` applies to files only.

Links are found but never followed. An unreadable starting folder returns an HTTP error. An unreadable subfolder is counted and skipped.

```json
{"path": "/srv/notes/plan.md", "entry": {…}, "line": 12, "offset": 841, "text": "TODO: order the seeds"}
{"done": {"files": 48210, "unreadable": 2}}
```

For a text search each result includes the first match’s one-based `line`, zero-based byte `offset` in the original file and up to 200 characters of the line in `text`. The last line says how many files were looked at and how many files and folders could not be read.
