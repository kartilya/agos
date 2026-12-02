# Agos

Agos is a web page for managing the torrents in rtorrent or qBittorrent. With rtorrent it replaces ruTorrent: you see your torrents, add new ones, label, start, stop and remove them, and move finished downloads to the right folder. With qBittorrent you get the same list, adding, labels and feeds, and qBittorrent files the finished downloads itself once Automatic torrent management is on there (see [With qBittorrent](#with-qbittorrent)). It is one program with the interface built in, so there is nothing else to install.

![The Agos torrent list, showing 6,000 generated torrents](docs/screenshot.png)

The screenshot comes from `make demo`: a made-up rtorrent with 6,000 generated torrents.

Agos talks to rtorrent over its SCGI socket, and to qBittorrent over its Web UI. It works with one of them at a time. It keeps working when the client is slow or restarting: it shows the last state it knew, says so, and holds your clicks until the client answers again.

## Install

1. Download the file for your system from <https://getagos.app> or this repository's releases: `agos-linux-amd64`, `agos-linux-arm64` or `agos-darwin-arm64`. Make it executable: `chmod +x agos-*`. (To build the files yourself, run `make release`; they land in `dist/`.)
2. Run it and tell it where rtorrent listens (for qBittorrent, see [With qBittorrent](#with-qbittorrent)):

       ./agos-linux-amd64 --rtorrent unix:/path/to/rtorrent.sock

   If rtorrent listens on a network port, use `tcp:host:port` instead.
3. Open <http://127.0.0.1:8177>. The first visit asks you to create a login. After that, Agos asks for it every time.

To try Agos without rtorrent, start the stand-in that comes with it (`fakert-<os>-<arch>`, in the same download), then point Agos at it:

    ./fakert-linux-amd64 --listen unix:/tmp/fakert.sock &
    ./agos-linux-amd64 --rtorrent unix:/tmp/fakert.sock

### Options

| Flag | Env | Default |
|---|---|---|
| `--rtorrent` (`unix:/path` or `tcp:host:port`; give exactly one of `--rtorrent` and `--qbittorrent`) | `AGOS_RTORRENT` | none |
| `--qbittorrent` (such as `http://127.0.0.1:8080`) | `AGOS_QBITTORRENT` | none |
| `--qbittorrent-user` (qBittorrent's user name) | `AGOS_QBITTORRENT_USER` | none |
| `--qbittorrent-password-file` (a file holding the password) | none; `AGOS_QBITTORRENT_PASSWORD` holds the password itself | none |
| `--listen` | `AGOS_LISTEN` | `127.0.0.1:8177` |
| `--data` | `AGOS_DATA` | `./agos-data` |
| `--poll` | `AGOS_POLL` | `5s` |
| `--timeout` (how long one call to the torrent client may take) | `AGOS_TIMEOUT` (`AGOS_RT_TIMEOUT` also works; `AGOS_TIMEOUT` wins) | `10s` |
| `--base` (serve under a path such as `/agos`; see [Behind nginx](#behind-nginx)) | `AGOS_BASE` | none (the root) |
| `--version` | | |

A flag wins over its environment variable. The login and settings are kept in the `--data` folder.

### Docker

    docker build -t agos .
    docker run -p 8177:8177 -v agos-data:/data -v /path/to/rtorrent-socket-dir:/run/rtorrent agos --rtorrent unix:/run/rtorrent/rtorrent.sock

The socket must be readable and writable by the user the container runs as (uid 65532). If the socket belongs to another user, either run the container with that user (`--user $(stat -c %u /path/to/rtorrent.sock)` on Linux) or put rtorrent's socket in a group Agos can join (`--group-add`). A permission error on the socket is reported as an error; an action is not retried as if rtorrent were only slow.

The image holds only the program (about 16 MB). It listens on `0.0.0.0:8177` inside the container, so publish the port only where you mean to.

## With qBittorrent

Agos works with qBittorrent 4.4.0 and later (Web API 2.8.3 and later). When it starts, Agos reads the version and stops with a message that names both versions if qBittorrent is older. If qBittorrent isn't answering at that moment, Agos serves anyway and reads the version when it answers (and again after each new sign-in); an older one then shows as a client that isn't answering, with that same message in the log. It is tested against qBittorrent 4.6.7 and 5.3.1. Turn on qBittorrent's Web UI, then give Agos its address and login:

    AGOS_QBITTORRENT_PASSWORD='your Web UI password' \
      ./agos-linux-amd64 --qbittorrent http://127.0.0.1:8080 --qbittorrent-user admin

Give exactly one of `--rtorrent` and `--qbittorrent`. Agos runs against one client at a time.

- **The login.** The name is `--qbittorrent-user` (or `AGOS_QBITTORRENT_USER`). The password comes from `AGOS_QBITTORRENT_PASSWORD`, or from the file named by `--qbittorrent-password-file` (all of it, less one trailing newline). If you give both, the file wins. There is no password flag, so it never shows in the process list. If qBittorrent doesn't ask for a password from where Agos runs (its "Bypass authentication for clients on localhost" setting), leave the name out.
- **If qBittorrent refuses the login.** Agos shows a banner, with a Retry button, and doesn't try again by itself, because qBittorrent bans an address after repeated failed logins. Fix the name or password and press Retry, or restart Agos.
- **Labels are categories.** A label in Agos is a category in qBittorrent. Setting a label that has no category yet creates it, with no folder of its own. Agos doesn't change a torrent's "Automatic torrent management" setting. A category's folder is used only when that is on, so to file finished downloads by label, turn on Automatic torrent management in qBittorrent's Downloads settings. Without it, finished downloads stay in qBittorrent's default folder, and Settings says so.
- **Not available with qBittorrent.** Agos's own mover and Move to, the ruTorrent import, switching one tracker on or off, disk space readings, and the stuck-torrent check. The controls for these don't appear. Saving a torrent's `.torrent` file also needs qBittorrent 4.5 or later.

## Put it behind HTTPS

Agos speaks plain HTTP and listens on `127.0.0.1` by default. To use it from other machines, put a reverse proxy that serves HTTPS in front of it, and keep Agos on `127.0.0.1`. Two things to set in the proxy:

- Don't buffer `/api/events`. It is a stream (server-sent events); a buffering proxy makes the list look frozen.
- Pass `Accept-Encoding` through, and don't re-compress. Agos already compresses `/api/events` (380 KB instead of 2.5 MB for 6,000 torrents). A proxy that strips the header, or buffers the stream, makes the list slow to load or look frozen.

A Caddy example:

    agos.example.com {
        reverse_proxy 127.0.0.1:8177 {
            flush_interval -1
        }
    }

## Behind nginx

Keep Agos on `127.0.0.1` (its default) and put nginx on the same machine in front of it. Agos believes the `X-Forwarded-For` and `X-Forwarded-Proto` headers only from a proxy on its own machine, so a proxy on another machine, or Agos listening on a public address, would make the sign-in rate limit and the secure cookie wrong. Never expose Agos's own port to the internet.

Both examples below were run against a real nginx with Agos behind it (Chrome signed up, signed in, watched live updates, opened a torrent by its link and reloaded it, opened Settings and signed out). What they set, and why:

- `proxy_http_version 1.1` and `Connection ""`: the live list is a long-lived response.
- `proxy_buffering off`: nginx would otherwise hold the event stream back and the list would look frozen.
- `proxy_read_timeout 1h`: nginx's default of 60 s would cut an idle stream. Agos sends a keep-alive line every 20 s, and the page reconnects if the stream ends anyway.
- `client_max_body_size 512m`: matches the biggest request Agos takes when you add torrents (512 MiB). nginx's default of 1 MiB would refuse an upload.
- `X-Forwarded-For` and `X-Forwarded-Proto`: the sign-in limit counts attempts per address, and the session cookie is marked secure when the browser used HTTPS.

If you also ask for a name and password in nginx (`auth_basic`), Agos ignores the `Authorization` header it is sent, and its own sign-in works as before.

### Its own host name

The file is `docs/nginx/agos-host.conf`. Start Agos as usual (`agos --rtorrent …`).

    # Agos on a host name of its own: https://agos.example.com/
    # Agos listens on 127.0.0.1:8177 (its default) on the same machine as nginx.
    # For HTTPS, add the two ssl_ lines and change "listen 80" as shown.
    server {
        listen 80;
        # listen 443 ssl;
        # ssl_certificate     /etc/letsencrypt/live/agos.example.com/fullchain.pem;
        # ssl_certificate_key /etc/letsencrypt/live/agos.example.com/privkey.pem;
        server_name agos.example.com;

        # Optional: ask for a name and password before Agos's own sign-in.
        # auth_basic           "Agos";
        # auth_basic_user_file /etc/nginx/.htpasswd;

        # The biggest request Agos accepts is 512 MiB (torrent files added together).
        client_max_body_size 512m;

        location / {
            proxy_pass http://127.0.0.1:8177;
            proxy_http_version 1.1;
            proxy_set_header Connection "";
            proxy_set_header Host $host;
            proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
            proxy_set_header X-Forwarded-Proto $scheme;

            # /api/events is a stream that stays open: never buffer it, and let
            # it sit quiet for longer than Agos's 20 s keep-alive.
            proxy_buffering off;
            proxy_read_timeout 1h;
            proxy_send_timeout 1h;
        }
    }

### A sub-path, beside other apps

Many seedboxes serve every app as a path on one host name (`/rutorrent`, `/panel`). Start Agos with `--base /agos` (or `AGOS_BASE=/agos`; `/agos/` and `agos` mean the same, and `/apps/agos` works too). Every page and every `/api` route then lives under `/agos/`, `/agos` goes to `/agos/`, and any path outside it answers 404, so a proxy that forwards the wrong path fails at once instead of half working. The session cookie is limited to `/agos/` and named for the base, so other apps on the host never receive it and two Agos on one host don't share a login. The proxy must pass the path on unchanged: `proxy_pass` with nothing after the port, as below. One build serves any base; nothing is set when it is built.

The file is `docs/nginx/agos-subpath.conf`.

    # Agos at https://example.com/agos/, beside other apps on the same host.
    # Start Agos with --base /agos (or AGOS_BASE=/agos) on 127.0.0.1:8177, on the
    # same machine as nginx. Pass the path on unchanged: proxy_pass has no URI
    # after the port, so nginx does not strip /agos.
    # For HTTPS, add the two ssl_ lines and change "listen 80" as shown.
    server {
        listen 80;
        # listen 443 ssl;
        # ssl_certificate     /etc/letsencrypt/live/example.com/fullchain.pem;
        # ssl_certificate_key /etc/letsencrypt/live/example.com/privkey.pem;
        server_name example.com;

        # Optional: ask for a name and password before Agos's own sign-in. Put
        # these two lines in the "location /agos/" block to cover Agos only.
        # auth_basic           "Agos";
        # auth_basic_user_file /etc/nginx/.htpasswd;

        # /agos without the slash goes to /agos/.
        location = /agos {
            return 308 /agos/;
        }

        location /agos/ {
            proxy_pass http://127.0.0.1:8177;
            proxy_http_version 1.1;
            proxy_set_header Connection "";
            proxy_set_header Host $host;
            proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
            proxy_set_header X-Forwarded-Proto $scheme;

            # The biggest request Agos accepts is 512 MiB (torrent files added together).
            client_max_body_size 512m;

            # /agos/api/events is a stream that stays open: never buffer it, and
            # let it sit quiet for longer than Agos's 20 s keep-alive.
            proxy_buffering off;
            proxy_read_timeout 1h;
            proxy_send_timeout 1h;
        }

        # Your other apps stay as they are:
        # location /rutorrent { ... }
    }

## Running beside ruTorrent

Agos and ruTorrent can talk to the same rtorrent at the same time; neither needs the other. A torrent you add in one shows up in the other within a few seconds. Both keep a torrent's label in rtorrent's `custom1` field, so a label set in one is the label in the other.

## How fast

Measured with real Chrome on one machine, with exactly 6,000 torrents (the script waits until Agos holds 6,000 and the page's header says "6,000 torrents", and checks again while rtorrent is frozen), and the interface served from localhost:

- The first list is on screen 43 to 72 ms after the page loads, and ready for input 56 to 85 ms (cold cache and warm cache, five loads each). With the CPU slowed four times: 127 to 210 ms, ready for input 178 to 269 ms.
- While rtorrent is frozen, every click, scroll step, keystroke and screen change costs the browser under 100 ms of work, with no task over 50 ms. The slowest at normal speed was opening a torrent, 31 ms. With the CPU slowed four times, the slowest was opening a torrent, 92 ms, then Settings at 65 ms and Home at 57 ms; a scroll step took 9.8 ms and a keystroke in the search box 20 ms.
- The first message of the live stream, with every torrent in it, is 2.5 MB (2,483,687 bytes) for 6,000 torrents. Agos compresses the stream when the browser accepts it: 380 KB (379,560 bytes) on the wire.

To see it yourself, run `make demo` and open <http://127.0.0.1:8177>. It starts Agos and a made-up rtorrent with 6,000 torrents that freezes for 45 seconds every two minutes. Nothing there touches a real rtorrent.

## Not in this release

- Push notifications to your phone.

## Security

- The login is a name and a password; the password is stored hashed (bcrypt). Anyone who can sign in can do everything Agos can.
- Agos runs commands through rtorrent, with rtorrent's rights: it moves and deletes files on rtorrent's behalf. Give access only to people you would trust with that account.
- With qBittorrent, Agos acts through the Web UI login you give it, so anyone who can sign in to Agos can do what that login can: add and remove torrents and delete their data.
- Put it behind HTTPS before you open it to anything but your own machine.

## Develop

- `make check` builds the interface, then checks the Go code is `gofmt`-formatted and runs `go vet`, `go test` (including the fault scenarios in `test/faults`), and the web lint, typecheck and tests.
- `make contract` runs the client and mover against a real rtorrent in Docker, for versions 0.15.5 and 0.16.28.
- `make contract-qbit` runs the qBittorrent client against real qBittorrent in Docker, for versions 4.6.7 and 5.3.1.
- `make faults` runs only the fault scenarios: Agos as a program against a fake rtorrent that freezes, loses replies, refuses connections and restarts.
- `make release` builds the three downloads and a checksum file in `dist/`.

## Licence

MIT. See `LICENSE`. The parts written by others keep their own licences; `make release` lists them in `THIRD-PARTY-NOTICES.txt`.
