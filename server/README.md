# The open PigeonDrop server

A small server for one person: it receives the recordings of your watch, keeps them in one folder and plays them in your browser. One program, no separate database, no accounts at anybody else's service.

**This is a prototype.** It works in tests and in a desktop browser; connecting a real watch through the Zepp app has not been tried yet. No image is published yet, so you build it yourself.

## Start it

You need a computer that is always on, Docker, and a name with HTTPS that leads to it (the watch app accepts only `https://`). HTTPS is the job of what stands in front: a reverse proxy (Caddy, Traefik, nginx), a platform such as Coolify, or a tunnel.

```bash
docker build -t pigeondrop-server server
docker run -d --name pigeondrop --restart unless-stopped -p 127.0.0.1:8080:8080 -v pigeondrop:/data pigeondrop-server
docker logs pigeondrop
```

The log of the first start has an address with a one-time code. Open it with your server's name in front and choose a password. Until you do, a restart makes a new code; afterwards the address no longer works.

The proxy has to pass on the `Host` header (Caddy and Traefik do; nginx needs `proxy_set_header Host $host;`): the link for a watch is made from it, and forms are checked against it.

| Variable | Meaning | Default |
|---|---|---|
| `PORT` | port to listen on, plain HTTP | `8080` |
| `DATA_DIR` | the folder for everything the server keeps | `data`, in the image `/data` |

## Connect a watch

In the Zepp app on the phone open the settings of PigeonDrop, then either

- enter the address of your server and press **Connect**: your server's page opens, you sign in and press **Allow**; or
- on your server's page press **Link for a watch**, copy the link and paste it as the address. It works once, for 15 minutes.

Then on the watch open **Settings → Connection → Personal Server** and confirm the name of the server. *Disconnect* on the page takes the access back at once; the recordings stay.

## What it keeps

`/data/server.db` (SQLite) and `/data/recordings/<number>.ogg`, ordinary Ogg/Opus files. To back up, stop the server and copy the folder. The recordings are **not encrypted** on the disk, and there is **no limit** on how much is kept: delete what you do not need. The password is stored as an Argon2id hash, sessions and watch tokens as SHA-256 hashes.

A forgotten password: stop the server, run `sqlite3 server.db "DELETE FROM owner; DELETE FROM sessions;"` in the data folder and start it again; the log has a new setup address. Recordings and watches stay.

## How connecting works

- `GET /connect` is an OAuth 2.0 authorization page for one client, the Zepp app. It returns only to `https://zepp-os.zepp.com/app-settings/redirect.html` and requires PKCE (`plain`, which is what the Zepp app sends, or `S256`).
- `POST /connect/token` exchanges the code (form or JSON) for the watch's token, or a setup link's code with `grant_type=setup_code`. It can be called from any origin: it reads no cookie. Codes work once, also when the exchange fails; they live in memory for 5 minutes (setup links 15) and do not survive a restart.
- `POST /v1/messages` takes recordings as described in [Personal Server](../docs/personal-server.md). What is not an Ogg file is answered `413`, because that makes the watch skip it instead of blocking its queue.
- The page of Zepp's that the browser returns to sees the code, but not the PKCE verifier, so the code is of no use there.
- Passwords are limited to 10 tries in 5 minutes for everybody together. Somebody who keeps guessing can therefore delay your sign-in, but not a connected watch.

## Work on it

Go 1.26, no other tools:

```bash
go test ./...
PORT=8080 go run .     # http://localhost:8080, data in ./data
```

Not there yet: Telegram, its own HTTPS certificate, a published image, a limit on storage. It is a Go module of its own and will move to its own repository.
