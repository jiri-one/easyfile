# Backend API

Every machine runs the same backend, and every backend serves the same HTTP API:

- **to the app on the same machine** over a Unix socket. There is no authentication, because the folder of the socket belongs to the user alone.
- **to paired machines** over TLS 1.3 on TCP port 13279. The client knows the server by its key, the server knows the client by its token, see [Pairing](#pairing).

The app talks only to the backend of its own machine. That backend browses the other machines for it, so the app sees one API and one list of jobs.

## Basics

Bodies are JSON. Times are Unix nanoseconds, sizes are bytes, both as integers. The backend waits up to 30 seconds for more data of a request, then it answers `offline` and the sender can repeat it. The body limit is 16 MiB, or 256 KiB with a transfer ticket. For `POST /v1/jobs` and `POST /v1/tickets` it is 64 MiB on machines with enough memory. A longer body returns `too_large`. Pairing has its own limits.

Between two machines JSON travels packed. A request with `Content-Encoding: zstd` is unpacked under the same limits, and they apply to its packed size too. A request with `Accept-Encoding: zstd` gets replies longer than 1 KiB packed. Plain JSON works too.

When reading a JSON reply from another machine, the backend buffers at most 1 MiB of an unfinished value. The following limits apply to the whole reply. File entries must also take at least 48 bytes each on average.

| reply | maximum size | maximum items |
|---|---|---|
| folder or trash | 128 MiB | 1,048,576 entries |
| job | 16 MiB | 1,048,576 sources, 1,000 conflicts and 101 errors |
| `stats` | 16 MiB | 1,024 results |
| places | 16 MiB | 16,384 places |
| search | 1 MiB per line | |
| other JSON object | 1 MiB | |

File contents stream separately. Until the response headers arrive, and throughout a search, the client sends an empty `stats` request every 15 seconds. A reply keeps the original connection open during slow disk operations. The client retries a failed check after three seconds. The connection times out after 30 seconds without progress. The client ends its connections with a reset, so the system does not go on sending a request that was given up. A request that has already arrived can still be carried out.

A **location** is a place and an absolute path in it:

```json
{"fs": "nas", "path": "/srv/nfs1/film.mkv"}
```

`fs` defaults to `local` for the machine itself. The app can also use the id of a [connection](#connections). A paired machine cannot use the connections stored here. It can name `local` and, within a [direct job](#where-a-job-runs), `peer`. Both ids are reserved.

File names on Linux are bytes. A byte outside valid UTF-8 travels as the code point U+10FF00 plus the byte. Prefix a literal code point in U+10FF00–U+10FFFF with U+10FF00. The backend reverses this encoding before using the name on disk. A directory entry must have a single nonempty name, excluding `.`, `..`, slashes and NUL. The backend rejects invalid names and noncanonical escapes. A recursive scan of a remote folder stops with an error on a path longer than 4,096 decoded bytes.

An error has an HTTP status of 400 or more. Its optional `path` identifies the requested file or extraction target, including when the backend writes through a temporary directory handle.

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
| `changed` | 409 | the file or folder is not the version that was listed |
| `not_empty` | 409 | the folder is not empty |
| `mounted` | 409 | a mount at or below this folder prevents moving, trashing or deleting it. `path` names the mount |
| `no_trash` | 409 | this place has no trash |
| `busy` | 409 | an earlier operation has to finish first |
| `unfinished` | 409 | a removal left everything in place because an earlier job did not finish cleanly |
| `uncertain` | 409 | the other machine may have carried out the order already and cannot tell any more |
| `too_large` | 413 | the request names too many files |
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
{"name": "desktop", "version": "0.3.1", "api": 1, "os": "linux", "key": "3fq…", "home": "/home/ann", "listening": false, "queue": true, "epoch": "K7Q…"}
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

`kind` is `home`, `root`, `disk`, `removable`, `network` or `storage` (the shared storage of a phone, whose cards and USB drives are `removable`). Listing the places never waits for a network disk.

## Files

An **entry**:

```json
{"name": "film.mkv", "kind": "file", "size": 7945689088, "modified": 1735459200000000000, "mode": 420}
```

`kind` is `file`, `dir`, `link` or `other`. `mode` holds the permission bits. Set-user-ID and set-group-ID do not travel between machines. A link also has `target`, the text of the link, and `targetKind`, which is missing when the link is broken.

| request | |
|---|---|
| `GET /v1/list?fs=&path=` | `{"path", "entries", "space"}`. `space` is `{"mount", "type", "free", "total"}` or missing. On a phone `mount` is the storage or the card and `type` is empty. |
| `GET /v1/stat?fs=&path=` | `{"entry", "owner", "group", "inode", "device"?, "etag"?, "mounted"?, "mount"?, "fsType"?, "real"?}`. Reports a link itself. For a folder and a link to a folder, `real` is its path without links. Tickets do not get it. The optional numeric `device` is local to this machine. An inode of zero means the number is unavailable or unstable. For folders, `mounted` names a mount at or below the folder, including an automount. When available, `mount` and `fsType` identify the containing mount point and file system type. |
| `POST /v1/stats` | `{"fs", "paths"}`. Up to 1,024 paths. Backends split requests for files and their parents into batches of up to 32 KiB of JSON, sending a longer path alone. Returns an array in order, each item either `{"details": …}` as in stat or `{"error": …}`. Each path is checked against the ticket. |
| `POST /v1/stats?parents=1` | For local sources, the same request returns only `{"mount"?, "type"?, "inode"}` per parent folder, or `null` for a missing folder. Read and move tickets allow only the exact paths originally selected. |
| `GET /v1/space?fs=&path=` | `{"mount", "type", "free", "total"}` for the folder, without listing its contents. |
| `POST /v1/sync` | `{"fs"?, "path", "open": true}` opens the destination disk and returns `{"id"}`. Send `{"id"}` to flush and `{"id", "close": true}` to release it. The original `{"fs"?, "path"}` form performs a single flush. |
| `GET /v1/size?fs=&path=` | `{"files", "dirs", "bytes"}` of a whole folder. Closing the request stops the counting. |
| `GET /v1/content?fs=&path=` | The bytes. Supports `Range` and `If-Range`; the `ETag` changes with the size or the time of the file. |
| `PUT /v1/content?fs=&path=&…` | Writes a file, see below. |
| `GET /v1/partial?fs=&path=&part=` | `{"size"}` of an unfinished file, 0 when there is none. |
| `PUT /v1/partial?path=&part=easyfile-probe-…` | With a write ticket restricted to named targets, creates or reclaims an empty unfinished file for a folder check. Returns its base name as `{"name"}`. |
| `DELETE /v1/partial?fs=&path=&part=` | Drops an unfinished file. Add `keep=N` to truncate it to a positive length under the writer lock. A shorter part is an error. With a named write ticket use `mark` in place of `part` to remove parts of one job beside the selected file. Add `stage` to remove its temporary link as well. The stage must start with the job’s mark. |
| `POST /v1/mkdir` | `{"fs", "path", "mode"?}`. The parent must exist. |
| `POST /v1/create` | `{"fs", "path"}`. An empty file; fails when the path exists. |
| `POST /v1/symlink` | `{"fs", "path", "target"}`. Accepts the same replacement condition as rename. A replacement can use the optional `stage` from the upload protocol so a restarted job can reclaim its temporary link. |
| `POST /v1/rename` | `{"fs", "from", "to", "replace", "identity"?}`. Within one file system. Use the target’s `etag` from stat for `replace` to replace that exact version (otherwise `exists`), `"*"` or `true` for any, and `false` or omit it to keep existing files. |
| `POST /v1/attributes` | `{"fs", "path", "mode", "modified", "identity"?}`. Missing fields stay as they are. |
| `DELETE /v1/entry?fs=&path=&identity=` | One file, link or empty folder, for good. |
| `POST /v1/localpath` | `{"fs", "path"}` → `{"path"}`. A path that programs on this machine can open. Socket only. |

A request can be held up until something newer has the name. Without `identity` it applies to that newer item. With `identity`, removing, renaming and setting attributes leave anything other than the given version alone and reply `changed`, or `not_found` when nothing has the name. The value is the `etag` from stat, or `dir` for any folder, a newer one included. Jobs send it when they remove or rename an item on another machine or set the attributes of a folder there. The check comes right before the operation, but another program can still change the name between the two. A tag with a zero `inode` tells files apart only by size and time. SFTP and FTP servers and older versions of the backend ignore `identity`.

For a remote folder opened through `localpath`, the Linux mount resolves decoded link targets within that connection. Opening an existing file for editing fails if its contents differ in length from its listed size. The mount reads at most one extra byte to check this.

`PUT /v1/content` writes into an unfinished file beside the target and renames it when the body is complete, so nobody ever sees half a file under the final name. When available, the response header `EasyFile-ETag` gives the new file’s `etag` from stat. An upload that waits 30 seconds for more data, for example while its job is paused, ends with `offline` and can be continued. Before that, the sender finishes the read in progress, so a damaged disk is reported as a read error of that file. If three successive downloads of a file from a responsive backend break at the same byte within two minutes of each other, the job reports a read error for that file.

- `modified`, `mode`: attributes of the new file, both optional.
- `replace` accepts the target’s `etag` from stat. `*` or `1` allows any replacement. By default an existing target is an error.
- `size`: the expected size of the whole file. A shorter body is an interruption, not the end.
- `sync=1` flushes a single save before reporting success. This includes the parent folder. A job of up to 16 ordinary files smaller than 1 MiB each can use this in place of a disk handle.
- `stage` optionally gives a non-resumable upload a job-specific temporary name of 32 lowercase hexadecimal digits. A repeated upload reclaims its own temporary file where one is needed. A ticket for an exact path alone grants no access to a temporary name beside it. Use `stage` without `part` or `offset`.
- `part`: a name for the unfinished file, chosen by the sender. With it, an interrupted upload keeps what has arrived, and the next `PUT` continues from `offset`, which must equal the size that `GET /v1/partial` returns.

## Jobs

A job belongs to the backend that runs it, goes on when nobody watches and waits when the other machine is away. After a restart the backend resumes interrupted jobs where possible. Three interruptions without new confirmed progress leave a job `failed`. Removing an original during a move counts as progress. Losing or replacing a destination disk during a flush counts as an interruption. An orderly shutdown clears the count. Restarts while paused or waiting for a connection or an earlier job do not count. Local trash, delete and undo jobs fail on interruption. A job still waiting its turn resumes the wait. When there is no space to save a new `delete` or `trash` job, it runs in memory and disappears from the job list after a restart.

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
| `trash`, `delete` | `sources` only, or with `base` and `seen`, see [Comparing folders](#comparing-folders). `trash` fails with `no_trash` where there is none. With a single source it accepts the `etag` from stat as `identity` and reports `changed` if another version is there when its turn comes. |
| `pack` | `sources` into the archive `dest`; its extension gives the format: `.zip`, `.tar.gz`, `.tar.zst`. |
| `unpack` | the archive `sources[0]` into the folder `dest`. Also reads `.tar`, `.tar.bz2`, `.tar.xz` and the short names `.tgz`, `.tbz2`, `.txz`, `.tzst`. |
| `sync` | `sources` into the folder `dest` under the paths they have below `base`, see [Comparing folders](#comparing-folders). |

`conflicts` says what happens to files that already exist: `ask`, `overwrite`, `newer` (overwrite older ones), `skip` or `rename` (keep both). Existing folders are merged. Files of the same size whose times differ only by the rounding of the target disk count as equally old.

Copy, move and pack number repeated source names in selection order, for example `cover.jpg` and `cover (2).jpg`. Compound extensions stay together, as in `backup (2).tar.gz`. The order survives a restart. A whole folder moved by rename counts as one item. If the file system refuses the rename, the totals grow to include the contents.

After a restart the job waits for the planned source and destination folders, comparing the mount point, file system type and stable inode when available. Device numbers can change across boots. Retry accepts a recreated folder on the same mount. Retrying a finished job plans its failed items afresh and asks about files that exist by then, unless `conflicts` is `overwrite`. A file there can be a damaged copy from the first attempt. An absent move source counts as moved only if its target exists. Otherwise the job reports `not_found`. Merged folders keep their permissions.

For copies, moves and archives, the backend opens each destination disk before writing. A paired backend holds up to 32 handles per owner and 128 in total. When none is free, opening returns `offline` and the job waits without holding any other. A job whose destination covers more than 32 disks of a paired machine ends with `invalid`. Handles belong to the issuing device or ticket and expire five minutes after their last flush or when access ends. A missing or replaced disk handle returns `not_found` and the job resumes from its last checkpoint. A disk write error fails the job. The backend waits for the final flush before reporting success or deleting copied originals. A job reports `"flushing": true` while it waits for this flush, including time spent waiting for a running checkpoint, and while a finished archive reaches its disk.

A FUSE program such as mergerfs, gocryptfs or the shared storage of Android hides write errors of the disk below it from this flush, and so does eCryptfs. While a job has a disk of this kind open, the backend calls `fsync` for each file before giving it its final name, and each flush does the same for unfinished files. A mount with its own block device, such as NTFS through `ntfs-3g`, does not need this.

For a file on a memory card, Android shows the exact time that was set until something reads the file, and then the rounded time that the card has stored. The backend therefore writes even seconds there, and reads a byte of other files before it reports their time. Otherwise a copy from the card would take the rounding for a change of the file.

A checkpoint saves the position in the job and the contiguous bytes written to each active part, after flushing all destination disks. The interval grows from 1.5 to 16 seconds. A finished file of 256 MiB or more requests an immediate checkpoint. A file that waits for its turn or a connection keeps its last confirmed length. Pausing requests an immediate checkpoint. A resumed transfer can also checkpoint its first new file. The job visits each folder in depth-first name order, even after a refused rename. Extraction follows archive order. Before the checkpoint, a matching size and modification time identify a finished copy. Times match even if the target disk rounds them down: NTFS to 100 ns, UDF to 1 µs, exFAT to 10 ms, FTP and SFTP servers often to 1 s and FAT to 2 s. FAT and exFAT store dates before 1980 as 1 January 1980. A move with only a rounded match reads both files where it can. A file with a matching date but other contents ends as `exists` unless `conflicts` is `overwrite`, because after a power cut it can hold old data of the disk. When both files have reliable change times, the backend copies the file again if the source changed after the target. This comparison depends on the clocks of the two machines. When the saved item leaves the source, its place in the name order stays valid. A fully flushed move keeps its confirmation while it removes originals.

A resumed copy that plans fewer items than an earlier run reports `not_found` with the path of `dest`, because copies of the missing items can be incomplete. Their names are not known, so a retry repeats the whole job. The checkpoint counts the files with data before the position. If a restart finds more of them with a matching copy, a file has come back that the last run did not see. The job then discards the position.

The position can pass up to 1,000 items by recording their relative paths: failed writes, unfinished files of 64 KiB or more that later files have overtaken, and files and folders that a resumed or repeated job cannot check. The next one holds the position. After a restart these files are written even when their size and date match. A failed move keeps its original.

A saved overwrite decision still applies after a reboot that changes the disk’s device number. An archive is flushed before it gets its final name, where the target supports it. A resumed pack job replaces only the approved archive or its own previous output. Otherwise it reports `exists`.

An unfinished file resumes only when the source path, size and modification time match, along with the inode and change time where reliable. A source that changes during this check does not stop the remaining files.

After the checkpoint, the backend trims unfinished files to the saved length and rewrites matching outputs using their exact replacement tags. It can also repair shorter files containing only the corresponding source bytes or zeros. When there is too little space for two copies, it compares the files first. Even if their contents match, the backend empties an unconfirmed copy and writes it again. Write tickets allow metadata checks alone, so a short nonempty file can remain a conflict and a replacement can require extra free space.

FTP and SFTP cannot confirm a whole disk. For a matching source version they resume from the length acknowledged by the server and use per-file sync when supported. A successful transfer there cannot guarantee recovery after the server loses power.

Packing reports unreadable files and keeps the remaining members. Extraction rewrites unconfirmed members with matching size and date. It also repairs empty files, and shorter ones with a matching date, left by an interrupted write. It skips unsupported members. Archive names and link targets are limited to 4,096 bytes. The combined folder paths stored during extraction are limited to 64 MiB.

A local copy preserves set-user-ID and set-group-ID only when the user running the backend owns the source. Extraction keeps only the low nine permission bits (`0777`).

A **job** has this form.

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
| `waiting` | a machine or disk is away, the original folder is missing, or a part is busy. The last entry in `errors` gives the reason. The job retries automatically. With an empty `errors` array the job is waiting for an earlier job. |
| `paused` | |
| `done` | finished; `errorCount` files failed |
| `failed` | could not go on at all |
| `cancelled` | |

`machine` is the connection of the machine that does the work. `speed` averages the bytes per second copied in the last five seconds, without files that were already there. A job that reverses an earlier operation has that operation in `undo`: `rename`, `move`, `copy`, `mkdir` or `trash`. A **conflict** is `{"path", "source": entry, "dest": entry}` with the path relative to `dest`. While asking, `conflicts` contains the first 1,000 conflicts and `conflictCount` gives the total. The answer applies to them all. A later unapproved target is left alone and reported as `exists`. In a resumed job, the policies `overwrite` and `rename` apply to new conflicts too. With `skip` and `newer` they are reported, because an unknown file can be a damaged copy from the interrupted run.

| request | |
|---|---|
| `GET /v1/jobs`, `GET /v1/jobs/{id}` | |
| `POST /v1/jobs/{id}/pause`, `…/resume`, `…/cancel` | |
| `POST /v1/jobs/{id}/answer` | `{"conflicts": "skip", "files": {"a/b.txt": "overwrite"}}`. `files` decides single paths, `conflicts` the rest. |
| `POST /v1/jobs/{id}/retry` | A `failed` or `cancelled` permanent delete returns `invalid` unless it failed with `unfinished` before it began. Start a new delete with the current selection. Other `failed` or `cancelled` jobs resume with their previous answers. A job that is `done` retries its failed items, or everything when items have left the source of a resumed copy. A failed directory removal retries the empty directory alone and an unreadable directory is scanned again. Packing rebuilds the whole archive and replaces its previous output automatically unless that output changed. |
| `DELETE /v1/jobs/{id}` | Forgets a finished job. |

An orderly shutdown keeps resumable parts. The first 16 of the 32 hexadecimal digits in a temporary name identify the job. Cancellation, forgetting a failed job and expiry of its history remove its abandoned files when the destination is reachable. If a system call blocks, the job is marked `cancelled` after two seconds and can be forgotten while the worker returns.

A job waiting for its machine before dispatch can be cancelled immediately. Cancellation of a direct transfer stops the local job, asks the runner to clean up and revokes the ticket even when the runner is away. An unavailable runner can leave an unfinished file. If a job without a ticket may have started but the reply was lost, cancellation reports `offline` until the machine confirms the job.

The backend that started a job records its own start and finish times. A finished job can be forgotten here even if its machine is offline or the connection has been removed. A retry that the runner refuses leaves the previous result in place and releases the new ticket. If the retry was sent and the answer was lost, the backend follows the job on the runner.

The backend retries pending ticket removals even after restart or removal of the job or connection. It keeps the issuer’s address, key and token in a private file (mode `0600`) until cleanup succeeds or seven days pass.

Before confirming a cancellation the backend saves it. If the disk is full, the backend removes an old record that would start the job again. It does the same for the result of a removal or undo. After a restart the job can then be missing from the list or reported as interrupted. If both saving and removing fail, or there is no space to save a pending ticket removal, the request reports an error.

### Order

Jobs run side by side. A new job waits for an earlier unfinished job in any of these cases.

- They share a source and either job takes it away. Moves, trash, permanent deletion and undo take their sources. Other jobs read theirs.
- The new job writes where the earlier job takes something away.
- The new job reads, takes or writes what the earlier job writes.

A folder includes everything below it. A copy or move writes to the names its sources get in `dest`, including a supplied `name`. A `sync` writes to the relative paths below `dest`. A `pack` writes to the archive. An `unpack` writes to its whole destination folder, but two unpack jobs can run together. Two copies can read the same folder or write different names in the same folder. A file can arrive in a folder while a backup reads it.

The backend compares paths without regard to case or the form of accents, because phones and USB sticks can ignore them. All EasyFile connections to one machine count as the same machine. A job keeps the machines it was ordered for. It reports `not_found` if such a connection leads to another machine by then or was paired only after the order. A retry adds the machines paired since. An undo keeps the machines of the original job. A folder mounted over NFS also counts under its path on the server. A link or bind mount can hide a match by giving a folder another name.

With `"queue": true` in `POST /v1/jobs`, a job also waits for every earlier unfinished job of the same owner. Use `POST /v1/undo?queue=1` for the same effect on an undo. A retry takes a new place in the order in either mode. A waiting job can be paused, resumed or cancelled.

A **removal** is a `trash` or `delete` job other than an undo. If it waits because of shared sources, the earlier job must finish **cleanly**. Its state must be `done`, with no errors and nothing skipped. A job reports `"skipped": true` when a `skip` or `newer` rule or answer left something out. Files recognised as already unpacked do not count. A job that ended in version 0.2.3 reports it whenever its rule allowed a skip, because that version did not record it. Any removal can also name jobs that must finish cleanly in `after`, even without `base`. Other waits end as soon as the earlier job ends, whatever its result.

If a required job is missing or did not finish cleanly, the removal leaves everything in place and ends as `failed` with `unfinished`. Retrying it can help only after the earlier job has been retried successfully. Forgetting the failed job does not clear this condition. To remove the files anyway, start a new removal.

The same protection applies if a job with common sources ended less than ten seconds before the removal was ordered and reported errors. A cancellation, a skip alone or a previous removal does not trigger this rule. This allows permanent deletion after `no_trash`.

The backend receiving the order checks all jobs it knows about, including jobs from other owners and jobs running elsewhere. If every prerequisite is confirmed on the same machine that will run the new job, the backend sends the job there immediately. The runner receives its own job IDs in `after` for the jobs that must finish cleanly, also with a retry. Once the runner has the order, it can finish both jobs with the first machine switched off. It advertises this support with `"queue": true` in `GET /v1/info`.

The receiving backend waits locally while a prerequisite is unconfirmed or runs elsewhere, for direct transfers and undo, and with older runners. Only the runner knows what a remote undo touches. A removal on that machine therefore waits for any unfinished undo there to finish cleanly. A remote retry is sent immediately and returns `busy` if it would have to wait elsewhere.

An older runner cannot report skipped files. A copy, move, pack or unpack there counts as clean only if it was ordered with `overwrite`. After any other rule, order the removal again once the earlier job has ended. The same holds for retrying a job that ended before the update from version 0.2.3.

### Where a job runs

The backend of the app chooses where to run a job.

1. When the sources and target are on one other backend, it does the work on its own disks.
2. When they are on two other backends, the target pulls directly from the source. If that fails because the machines cannot connect in this direction, copy, move and pack try a push from the source. Unpack requires a pull. If the machines cannot reach each other the job fails with `offline`.
3. Anything else runs here.

A folder mounted over NFS counts as a folder of the NFS server when that machine is a connection, so case 1 also covers a copy from `/mnt/nfs1` to `/mnt/nfs2`. The backend wakes an idle automount, verifies the mount and resolves parent links locally. A path that leaves the mount stays local.

For a direct transfer the app’s backend sends one `peer` with the job. All locations with `"fs": "peer"` refer to that machine. In a pull, the job sent to the target looks like this.

```json
{
  "kind": "copy",
  "peer": {"address": "192.168.1.20:13279", "key": "3fq…", "token": "…"},
  "sources": [{"fs": "peer", "path": "/srv/data/a"}, {"fs": "peer", "path": "/srv/data/b"}],
  "dest": {"fs": "local", "path": "/srv/incoming"}
}
```

Only backends send `peer`. The app uses its connection ids and never receives the ticket. The runner shares one client for all these locations. A backend following the job can add `follow=1` to `POST /v1/jobs` and `GET /v1/jobs/{id}` to receive an empty `sources` array. It already has the selection.

A backend advertising `EasyFile-Batch: 1` on `stat` or `stats` accepts `POST /v1/batch/list`, `POST /v1/batch/mkdir` and `POST /v1/batch/attributes` from peers. Each request contains an array of 1–16 independent operations on this machine, up to 256 KiB. Every item has a `path`. Folder creation takes `mode`. Setting attributes takes both `mode` and `modified` and works only for folders. The same ticket checks apply to each path as for individual requests. Results are in request order, each with `{"ok":true}` or `{"error": …}`. A successful listing includes `entries` when nonempty or `"separate":true` to request that folder individually. Older peers keep using individual requests.

For regular files up to 4,096 bytes the same batch format supports `POST /v1/batch/get` and `POST /v1/batch/put`. They require the same rights as reading and writing `content`. Each item includes `size` and `modified`. A read checks both and returns base64 `data`. A write takes base64 `data`, `mode` and optionally `stage` and the exact `replace` tag. It returns the stored `etag`. Empty data and numeric zeros can be omitted. Other files use individual requests.

A backend following a job reports `invalid` for unknown kinds, states or error codes and for negative counts. Missing lists become empty arrays. It trims remote error messages to 1 KiB and error paths and the current file name to 4 KiB, keeping whole UTF-8 characters.

`POST /v1/tickets` accepts `{"paths": ["/srv/data/a", "/srv/data/b"], "rights": "read"}` and returns `{"id", "token"}`. The issuing backend stores the paths, rights and optional names. The JWT identifies the ticket by `jti`, so its length is independent of the number of files. A ticket expires after seven days. `DELETE /v1/tickets/{id}` ends the ticket and interrupts open requests using it.

- `read` allows reading the selected paths and their contents. `move` also allows deleting them.
- `write` allows writing under the selected paths. A push restricts this further, for example `{"paths": ["/srv/incoming"], "rights": "write", "names": ["a", "b"]}`. Only those immediate children, their numbered “keep both” variants and their descendants are writable. The runner may check the parent’s metadata and free space and sync it. It cannot list or modify the parent. For pack, `names` holds the archive name.
- For a `sync` push, `names` can include relative paths such as `2026/plan.md`. Only the named item and its descendants are writable there. The same limits on the parent apply to every intermediate folder. None can be a link.

Before moving onto an existing target through another connection, the runner checks once per folder pair whether both views show the same files. It creates a marker in the target folder with an `easyfile-probe-` prefix and a 26-character base32 suffix derived from the job ID and target folder. A push uses an empty unfinished file with this part ID. A resumed job reuses and removes its marker. With a move or write ticket, `GET /v1/stat?path=…&probe=easyfile-probe-…` answers only `{"probe":true}` or `{"probe":false}` for a marker in the selected folder or beside the selected file. If the folders coincide or the check fails, the original stays.

### Lost replies

An order can arrive while its reply is lost. A backend therefore sends it with a unique `request` in the query of `POST /v1/jobs` and repeats it under the same one until an answer comes. A runner that still has the job of the first order in its list returns that job. An order that certainly did not reach the runner is sent again too, so a short outage only makes the job wait.

The runner can have forgotten the job in the meantime. Carrying the order out again could then delete or overwrite files that came later. The order therefore carries an `epoch`, `POST /v1/jobs` in the body and an undo in the query. It is the one that `GET /v1/info` told before the first attempt that could have arrived. The epoch changes whenever the backend starts, when a job ordered since the last change leaves the list, and for a device that is paired again with a new key. If the runner has no job for the `request` and its epoch is another one, it starts nothing and returns `uncertain`.

The job here then ends as `failed` with `uncertain` and nothing is sent again on its own. The same happens when the runner forgets a job before its result arrives here, and when any other final error follows a lost reply. A retry sends a new order. A permanent delete has to be ordered again with the current selection and an undo cannot be repeated.

When the reply was lost and `GET /v1/info` tells another epoch by then, the order itself is not sent again. The runner gets a harmless one under the same `request`, the removal of a random path that does not exist, and returns the job of the first order if it still has it. An older runner has no `epoch` and is asked in the same way. If it does not have the job, the harmless one stays in its list with `not_found` and the job here ends with `uncertain`. Only an undo is repeated as it was.

While the outcome of a direct transfer is not known, its ticket stays valid and nothing goes in the other direction. If only the runner cannot reach the other machine, it gets the harmless order as well. When it has no job for the `request` and the epoch is still the same, the harmless one takes the `request`. The first order can no longer start there, so the ticket is revoked and the transfer can go the other way.

### Undo

Socket only. `GET /v1/undo` returns `{"kind": "move", "count": 3}` or `null`. `POST /v1/undo` takes the last rename, move, copy, new folder or trash from the history and returns a job. The history holds finished operations in the order in which they started. Both requests fail with `busy` while a later job is `flushing` or an earlier undo is running. An undo also fails with `busy` if the last entry changes before the backend has prepared it. Each device has its own 20 entries. Forgetting a finished job keeps its undo.

The runner reverses its own work. Only the device that started a job can request `POST /v1/jobs/{id}/undo`, with `request` and `follow` as for starting a job and `epoch` in the query. An offline runner leaves the undo waiting. A pulled copy goes to the runner’s trash. Direct moves, pushes and missing steps fail with `unsupported` or `not_found`. The next undo then takes the preceding entry. An older runner ignores `epoch`. After a lost reply it can reverse an earlier run of the same job as well, if that job was retried.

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

For the local app, a job carries its `sources` when it is sent for the first time and when it starts or is retried. Its other events have `null` there and the app keeps what it knows. Paired machines always get an empty array. A running job is sent at most four times a second. The client sends the folders it shows, each message replaces the previous one:

```json
{"watch": [{"fs": "local", "path": "/home/ann"}, {"fs": "nas", "path": "/srv"}]}
```

`changed` then says that a folder should be read again. The backend waits at least 50 ms between notifications from the same remote folder watch.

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
| `PUT /v1/connections/{id}`, `DELETE /v1/connections/{id}` | Removing a connection used by a running direct transfer returns `invalid`. Finish or cancel the transfer first. |
| `POST /v1/connections/{id}/connect` | `{"code"}`, `{"password", "save"}` or `{"hostKey"}` answer the error of the previous attempt, all optional. |
| `POST /v1/connections/{id}/disconnect` | |
| `GET /v1/ssh-hosts` | The hosts of `~/.ssh/config`: `[{"alias", "address", "user", "keyFile"}]`. |

A request to an offline connection connects first. Passwords are stored only on request, in a file that only the user can read. The API never returns them.

An unknown SSH key or an untrusted FTP certificate causes `unknown_host`. Send the public key fingerprint as `hostKey` to confirm it. SSH keys are kept in `~/.ssh/known_hosts`. A changed SSH key causes `host_key_changed`.

FTP uses explicit TLS when the server offers it. An address beginning with `ftps://` requires TLS. Once the connection remembers a key, it also refuses a server that stops offering TLS. A replacement key is accepted when the new certificate validates for this host against the system trust store. Otherwise the connection reports `host_key_changed`. Changing the FTP address clears the remembered key.

FTP and SFTP directory replies are limited to 32 MiB and 262,144 lines or names. Each FTP control reply is limited to 1 MiB. SFTP sends an SSH keepalive every 15 seconds. A copy within one FTP server can use temporary space for the whole file on the disk that holds the backend state.

## Pairing

The parts are common ones: TLS, a code that works like the join token of Docker Swarm, and a JWT for the machine that was let in.

Each backend creates a key on its first start and presents a self-signed certificate. The `key` in `/v1/info` is the SHA-256 fingerprint of its Ed25519 public key, in lowercase Base32 without padding. A listener accepts up to 256 simultaneous connections. At most 64 from one address may be open without a device token, including connections with a transfer ticket. Tickets can hold at most 192 connections altogether, and the listener closes further ones. At either limit the oldest connection without any verified token in that group makes room for the next one. If every connection in the group has a verified token, the listener refuses the new one. A pairing request has a 4 KiB body limit and a ten-second read deadline.

On the machine that lets in, over the socket:

| request | |
|---|---|
| `POST /v1/pairing` | `{"code": "KD7F-M2QX-9RTA-5HJK", "expires", "addresses"}`. Valid for ten minutes and one machine; five wrong attempts end it. |
| `DELETE /v1/pairing` | |
| `GET /v1/devices` | Paired devices, each with `{"id", "name", "paired", "seen"}`. |
| `DELETE /v1/devices/{id}` | Revokes the device and its tickets, interrupts open requests and cancels and forgets its jobs. |
| `DELETE /v1/devices` | Does the same for all devices, ends pairing, rotates the machine key and signing secret, and closes incoming connections. The listener serves the new certificate immediately. |

The code encodes ten bytes in Base32. The first seven are from the server’s public key fingerprint and the last three are random. Before sending the code, the client checks the first part against the key it sees over TLS.

`POST /v1/pair` `{"machine", "name", "code"}` → `{"name", "token"}`

`machine` is the client’s own `key` and becomes its device id. Pairing again replaces the existing entry, revokes the previous device token and all its tickets, and interrupts their open requests. The device keeps its jobs. When the saved connection name still equals the address, the client adopts the returned name and adds `-2`, `-3` and so on for duplicates. Its connection id stays the same.

The client saves the new token for every connection with the same server key before asking for machine details. It sends `Authorization: Bearer <token>` with each request. A changed server key causes `host_key_changed`. Connecting with a new pairing code verifies and replaces the stored key.

The server signs its tokens with HS256. The JWT issuer is the server key and `sub` is the device id. A device token carries the pairing time in seconds (`iat`) and nanoseconds (`paired`). The server compares `paired` with the stored time. Moving the clock back does not invalidate a pairing.

On a headless server, `easyfile-backend forget ID` revokes a single device. The id must be the full 52-character lowercase Base32 key. Use `easyfile-backend forget --all` to revoke all devices and change the key. Clients then need fresh codes.

When revoking a device or ticket fails to save, its access still ends in memory. Repeat the request before restarting the backend to make the change permanent. If the reset of all devices fails to save, the previous machine key stays in use and all current sessions end.

Case, spaces and dashes in a code do not matter. Its letters leave out I, O, 0 and 1.

Pairing works in one direction. Pairing a PC with a NAS lets the PC use the NAS. To grant access in the opposite direction, pair again on the PC.

## Trash

On Linux the backend uses the home trash when its files directory is on the same mount as the item. On another mount it uses that mount’s freedesktop trash. A bind mount counts as a separate mount.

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

## Comparing folders

`POST /v1/compare` compares two folders with everything below them and answers with one JSON object per line as the differences are found. Closing the request stops it. Socket only.

```json
{
  "left": {"fs": "local", "path": "/home/ann/notes"},
  "right": {"fs": "nas", "path": "/srv/notes"},
  "content": false,
  "leaveOut": ".git *.tmp"
}
```

Two files are the same when their size and time match. Times that differ only by the rounding of a disk count as equal. With `content`, files of the same size are the same when their contents match, whatever their times say. Every machine with EasyFile reads its own files for that. Links are the same when they have the same target. Comparing a folder with itself or with a folder inside it is `invalid`, with a message that starts with `overlap: `. This also holds when a link leads there, and for all connections to the same EasyFile machine. Two SFTP or FTP connections to one server are not recognised. An FTP server without `MLSD` returns `unsupported`, because its listings have no exact times and can leave out what they should name.

`leaveOut` holds names to ignore, with everything in them: patterns with `*` and `?` that match the whole name without regard to case, separated by spaces, one with a space in quotes. A wrong pattern returns `invalid` with a message that starts with `leaveOut: `. Trash folders, `lost+found` and unfinished copies are always left out, and so are sockets, pipes and devices.

```json
{"path": "2026/plan.md", "left": {…}, "right": {…}, "newer": "left"}
{"path": "photos", "left": {…}, "tree": {"files": 120, "dirs": 4, "bytes": 318767104, "modified": 1735459200000000000}}
{"path": "private", "side": "right", "error": {"code": "denied", "message": "permission denied", "path": "/srv/notes/private"}}
{"progress": {"files": 12000, "bytes": 5368709120}}
{"done": {"same": 48100, "left": 48145, "right": 48105}}
```

- `path` is relative to both folders. `left` and `right` are entries. One is missing when the file is only on the other side.
- `newer` is the side with the later time. It is missing when the times are equal or the kinds differ.
- A folder on one side only is a single line. `tree` counts what is in it and gives the latest time of the folder or anything in it. `"leftOut": true` says that there is more: names in `leaveOut` or something that could not be read.
- `error` names a folder or file that could not be read on that `side`. Nothing at or below that path is compared or reported as missing. A folder around it still is.
- `progress` comes about once a second: the files looked at and the bytes read for their contents.
- `done` ends a complete comparison: files that are the same, and all files on each side. A stream that ends without it is not complete.

Peers use `GET /v1/stat?compare=1&path=…` for each starting folder. The machine that owns it activates an idle automount there before listing the resolved path. An unreadable starting folder returns an HTTP error.

For comparison and `sync`, peers request `compare=1` on `GET /v1/list` or `"compare": true` on each `batch/list` item. These listings leave links unresolved and fail the whole folder if an entry cannot be read.

`POST /v1/checksums` `{"paths": […]}` reads up to 1,024 files of this machine and answers with one line for each in the same order, as soon as it is known: `{"sha256": "9f86d0…"}` or `{"error": …}`. Backends use it for `content`. A transfer ticket does not allow it.

A `sync` job copies what the comparison has found in one direction:

```json
{
  "kind": "sync",
  "base": {"fs": "local", "path": "/home/ann/notes"},
  "sources": [
    {"fs": "local", "path": "/home/ann/notes/2026/plan.md"},
    {"fs": "local", "path": "/home/ann/notes/photos"}
  ],
  "dest": {"fs": "nas", "path": "/srv/notes"},
  "leaveOut": ".git *.tmp",
  "seen": {
    "2026/plan.md": {
      "source": {"kind": "file", "size": 4102, "modified": 1735459200000000000},
      "dest": {"kind": "file", "size": 3980, "modified": 1735372800000000000}
    }
  }
}
```

Every source lies below `base` and goes to the same relative path below `dest`, whose parent folder must exist. `seen` lists the files and links that may be replaced, by their relative path, with both versions as the user has seen them: `kind`, `size`, `modified` and the `target` of a link. When either is different now, nothing is replaced and the job reports `changed`. Any other existing file stays as it is and is reported as `exists`. The job never asks, so `conflicts` and `name` are not allowed. `leaveOut` applies inside the copied folders. In every other respect it is a copy: where it runs, how it resumes, retry and undo. The job carries its `base`. A machine with an older backend gives `update_needed` as soon as the comparison starts: its `stat` has no `real`.

On FTP and SFTP, checking the target and renaming the new file are separate requests.

Files to remove go to ordinary `trash` and `delete` jobs, one for each side. With `base` and `seen` these remove only what the user has seen:

```json
{
  "kind": "trash",
  "base": {"fs": "nas", "path": "/srv/notes"},
  "sources": [{"fs": "nas", "path": "/srv/notes/old"}],
  "seen": {"old": {"source": {"kind": "dir"}, "tree": {"files": 120, "dirs": 4, "bytes": 318767104, "modified": 1735459200000000000}}},
  "after": ["20261229-0a1b2c3d"]
}
```

`seen` then names every source. A file or link must still be the same version. A folder must still give the same `tree`, counted without `leaveOut` and in the way of a comparison, and hold nothing that a comparison leaves out or cannot read. Everything else stays and is reported as `changed`.

`after` lists the `sync` jobs of the same comparison, so that nothing disappears before it is copied. If any of them is missing or fails to finish cleanly, the removal fails with `unfinished` as described under [Order](#order).
