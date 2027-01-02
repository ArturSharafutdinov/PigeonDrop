# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); the project does not have tagged releases yet, so everything is under *Unreleased*.

## [Unreleased]

### Added
- Watch app for Zepp OS 4.0: records with the hardware shortcut button, queues recordings on the watch and sends them to the phone in acknowledged chunks over Bluetooth; plays recordings back; shows what is wrong in words (phone not answering, server not reachable, storage full); English and Russian interface.
- Side Service on the phone: wraps the watch's recordings into standard Ogg/Opus files without re-encoding and uploads them.
- Go server with PostgreSQL: invitation-only accounts, cookie sessions, watch pairing (RFC 8628) with revocable device tokens, recordings with per-account storage limits, an OpenAPI-first `/v1` API, and a small web page to sign in, pair watches and listen.
- Speech recognition service (NVIDIA Parakeet TDT 0.6B v3, int8) fed through a queue in PostgreSQL, one recording at a time.
- Telegram bot that sends each recording and its transcript to a linked chat, with a "Seen" button that deletes it from the chat after 5 seconds, during which an "Undo" button takes the press back.
- Personal Server: the watch can send the audio to a server of the person's own instead of the PigeonDrop server (any server that follows the small upload contract in `docs/personal-server.md`; https only, a token is required). The address and token are entered in a form in the Zepp app, or on the pairing page's new *Personal server* tab, where they are encrypted in the browser with a key that only the watch has (it is in the QR code after the `#`) and relayed by the server from memory only. The watch never switches servers by itself.
- Open server (`server/`), a prototype: a small server for one person, in one container with no separate database, that receives the recordings and plays them in the browser.
- Connecting a Personal Server without typing a token: **Connect** in the settings in the Zepp app signs in on the person's server, or a one-time link from the server's page is pasted there. Not tried on a real phone yet.
- Record and Stop buttons on the watch's screen, so that the app also works on watches without a shortcut key.
- English and Russian interface on the watch, in the form in the Zepp app and on the pairing page.
- Device lab (`device-lab/`): runs the app on emulated watches of seven models in both languages and writes a report with screenshots.
- Email (`SMTP_*`, off by default): new addresses are confirmed with a code, and a forgotten password can be reset. `REGISTRATION=open` lets people register without an invitation; the default stays `invite`.
- Encryption of recordings and transcripts on the server (`ENCRYPTION_KEY`, off by default): AES-256-GCM with a random key for each account; older recordings are encrypted in the background; `pigeondrop encryption new-key|status|check`. Without the key everything works as before.
- Texts for the store in English and Russian: the listing and a privacy statement, filled in for the public server (`docs/store/`), and the store's screenshots, made from a run of the device lab by `scripts/store-screenshots.mjs`.
- The `/pair` page links to the operator's privacy statement where people register (`PRIVACY_URL`, needed for open registration).
- Limits for a server with many people: accounts take turns in the recognition queue, each has 60 minutes of recognition a day (`STT_DAILY_MINUTES`; the rest waits for the next day), and open registration ends at 100 accounts (`MAX_ACCOUNTS`).
- Delete account: on the web page, with the password; removes the recordings, transcripts, watches, sessions and the Telegram link at once.
- CI: tests, linting, vulnerability, secret and shell checks, image builds; deployment through Coolify.
- Backups of the database and the recordings volume with a restore check (`tools/backup`).

### Fixed
- A recording or transcript that is damaged on the server no longer cuts off the archive of all recordings: it is left out and named in `NOT-INCLUDED.txt`.
- A recording that the watch could not make (no access to the microphone, for example) was shown as "Sent". The watch now says that nothing was recorded.
- Texts cut off by the edge of a round display: the pairing screen, "recording cancelled", and no connection to the phone or the server.

### Security
- Addresses that the server counts attempts by are dropped from its memory on time; on a quiet server they used to stay until a restart.
- The watch app refuses a `SERVER_URL` that is not `https://`, for pairing as well as for recordings.
- Browsers are told to open the server over HTTPS only (`Strict-Transport-Security`).
- The documented retention of the backups is 30 days instead of a year, so that what a person deletes is gone from them too.
- Hardening found by an audit before the first public release: write deadline of the archive download, supervision of background workers, bounds on password and audio size, token check before reading a request in the speech service, `Cache-Control: no-store` on the API, up-to-date toolchain and dependencies.
