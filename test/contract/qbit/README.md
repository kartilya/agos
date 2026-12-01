# qBittorrent contract tests

These tests run Agos's qBittorrent client (`internal/qbit`) against a real
qBittorrent in Docker. The unit tests in `internal/qbit` use an in-process
stand-in; this suite is what shows the stand-in answers like the real thing.

    make contract-qbit

The target pulls the images if they are missing and runs the suite once per
image. It needs Docker and nothing else; it is not part of `make check`.

## Images

Two pinned tags of the official `qbittorrentofficial/qbittorrent-nox` image:

| Image tag | qBittorrent | Web API |
|---|---|---|
| `4.6.7-1` | 4.6.7, the last 4.6.x | 2.9.3 |
| `5.3.1-1` | 5.3.1, the newest 5.x at the time of writing | 2.16.2 |

They are set in `QBIT_IMAGES` in the Makefile. To try one image, run
`AGOS_QBITTORRENT_IMAGE=<image> go test -tags contract ./test/contract/qbit/`.

## What it does

- Starts a container labelled `agos-contract` (the label `make contract` uses
  too). The Web UI is published on `127.0.0.1` only.
- Writes the Web UI login into the container's config file, as a PBKDF2 hash,
  so no password is on a command line. The login is a throwaway value for a
  container that lives for one run. Host header validation is off, because
  Docker publishes the Web UI on a port other than 8080.
- Turns DHT, peer exchange and local peer discovery off. Test torrents name
  `http://tracker.invalid/announce`, which never resolves.
- Bind-mounts a temporary downloads folder. A test builds a small torrent,
  writes its data into that folder, and adds the torrent through the client.
- The peer test starts a second container that seeds a torrent to the first,
  to read real peer flags.
- The wrong-password test goes through a counting proxy and asserts exactly one
  sign-in attempt, since qBittorrent bans an address after five failures.

## Differences between versions that the client handles

- A right login is `200 Ok.` on 4.6.7 and `204` with no body on 5.3.1; a wrong
  one is `200 Fails.` on 4.6.7 and `401` on 5.3.1.
- Some actions answer `204` on 5.3.1 where 4.6.7 answers `200`.
- `torrents/info` leaves `tracker` empty on 4.6.7 until a tracker has
  answered, so the client reads the torrent's tracker list when asked for its
  tracker host.
- Removing a torrent with its data deletes the files a moment after the call
  returns.
