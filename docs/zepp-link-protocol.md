# zepp-link: how a watch talks to a server through the phone

`zepp-link/` is the part of PigeonDrop that has nothing to do with voice recordings: a way for a Zepp OS device app to hand a file (or any request) to its Side Service on the phone, and for the Side Service to pass it on to a server, with a flow control, a device token and failures that can be told apart. PigeonDrop uses it; so can any other Mini Program. This document is the specification of the protocol and the reference of the library. Where PigeonDrop-specific behaviour is mentioned it is marked as such.

Everything here is checked against the code (`zepp-link/`, `PigeonDrop/utils/uploadQueue.js`, `PigeonDrop/app-side/`) and its tests (`zepp-link/test/`, `PigeonDrop/test/`). What has **not** been checked is marked "not verified"; the real watch, Bluetooth and the phone's memory cannot be tested from a development machine.

## 1. The picture

```mermaid
sequenceDiagram
    autonumber
    participant W as Watch (device app)
    participant P as Phone (Side Service, inside the Zepp app)
    participant S as Server
    W->>P: ping
    P-->>W: { ok: true }  (any reply means "the phone is there")
    loop each chunk, one at a time
        W->>P: uploadChunk { fileName, uploadId, index, total, data (base64), deviceToken [, serverUrl] }
        P-->>W: { ok: true, done: false }  (the flow control)
    end
    P->>S: HTTPS request built by the app, Authorization: Bearer <device token>
    S-->>P: answer
    P-->>W: reply to the LAST chunk: the app's verdict { ok: true, done: true, ... } or a failure flag
    W->>W: only now is the file "sent"
```

Three nodes, one channel each:

| Link | Carrier | Who owns state |
|---|---|---|
| watch → phone | Bluetooth (BLE), `MessageBuilder` `request()`/`response()` | **The watch.** It keeps the queue of what has been confirmed. |
| phone → server | HTTPS `fetch()` from the Side Service | Nobody on the phone: the Side Service keeps only partial transfers, in memory. |

The design rule behind everything: **the watch is the only source of truth, the phone is a stateless relay.** The Side Service has no documented lifecycle, no timer wake-up and no storage that was confirmed dependable; `MessageBuilder` gives no delivery guarantee (a `call()` can fail without a trace when Bluetooth drops). So the watch decides what still has to be sent, sends it again when it did not get a confirmation, and the server must treat a repeat as harmless (section 7).

## 2. Why this transport

- **`MessageBuilder`, and nothing else.** It is the only channel that carries readable data between the device app and the Side Service. It is vendored in `zepp-link/shared/` (Apache-2.0, see `zepp-link/shared/LICENSE`; the changes to the upstream copy are listed in each file's header: `DEBUG = false`, and a no-op logger in `message-side.js` when the global `Logger` is undefined). It splits a message into BLE packets and reassembles it; one message is at most as large as the BLE send queue can take.
- **Not `@zos/ble/TransferFile`.** Its Side Service object (`FileObject`) exposes only the name, path and size of the file, with no way to read the bytes. It was used in parallel for a while, never did anything but fill the phone's storage, and was removed.
- **Never one big message.** `call()` pushes every ~3.6 KB packet in one synchronous loop with no backpressure. A 60 s recording (~212 KB as base64, ~60 packets) overran the BLE send queue, `ble.send` returned `false`, and the exception disappeared in an unhandled promise: the upload failed silently. Hence chunks, each acknowledged before the next is sent.
- **`DEBUG` must stay `false`** in `message.js` and `message-side.js`. Upstream ships `true`, which hex-dumps every packet into the log and made large sends crawl.
- **Side Service logs are invisible.** `console.log` in the Side Service is not shown anywhere on the phone or in the Zepp app. The only way to observe it is a reply to the watch, which is why every failure is a field in a reply (section 6).

## 3. What is protected and what is not

Stated plainly, because it decides what an app may put through this channel:

| Hop | Protection |
|---|---|
| watch ↔ phone (BLE) | **Not encrypted by the app.** The payload is JSON; binary data is **base64-encoded, which is an encoding, not encryption**. Whatever protection BLE pairing between the watch and the phone gives is the only protection. |
| device token | Sent by the watch **in every chunk**, in clear text inside the JSON, over the same BLE link. The phone forwards it as `Authorization: Bearer` and keeps nothing. |
| phone → server | HTTPS, if the address is `https://`. For the address a person types in (the "own server" case, section 8) the library accepts only `https://` addresses without credentials, query or fragment (`normalizeServerUrl`). The app's own default address has to pass the same rules (`resolveServer`): a build made with `http://` sends nothing. |
| on the watch | Files and `device.json` (the token) are in the Mini Program's private storage; the platform's protection is all there is. |

There is **no end-to-end encryption** between the watch and the server in this version. The only application-level cryptography in PigeonDrop is unrelated to transfers: the envelope that carries a personal server's address and token to the watch through the pairing page (`PigeonDrop/utils/relayCrypto.js`, `docs/architecture.md`). Encrypting the payload with a key that only the watch and the server share was considered and decided against ([ADR 0010](adr/0010-public-accounts-and-data-protection.md)): an app that puts something more sensitive through this channel has to encrypt it itself.

## 4. Messages

A request from the watch is a `MessageBuilder` `request(message, { timeout })`. `message` is a JSON object with a string `type`. The Side Service answers with `response({ data: reply })`; `reply` is a JSON object, and **every reply has `ok`**: `true` on success, `false` with an `error` (an English phrase for logs) otherwise. The library knows two types; an app adds its own.

### 4.1 `ping`

`{ type: 'ping' }` → any reply. Answered by the router itself (`{ ok: true }`). The watch sends it before it starts to send anything, so that a phone that is not there is found in seconds. An error reply (an older Side Service that does not know `ping` answers `{ ok: false, error: 'unknown request type: ping' }`) counts as "there"; only silence counts as "not there".

### 4.2 `uploadChunk`

One numbered slice of a file.

| Field | Type | Meaning |
|---|---|---|
| `type` | `'uploadChunk'` | |
| `fileName` | string, non-empty | Identifies the file on the watch. Also the natural idempotency key for the server (section 7). |
| `uploadId` | string | Identifies this attempt (`String(Date.now())` on the watch), so a stale partial transfer is never mixed in. |
| `index` | integer, `0 ≤ index < total` | Position of the chunk. |
| `total` | integer ≥ 1 | Number of chunks. |
| `data` | string, non-empty | Base64 of `CHUNK_BYTES` raw bytes (the last chunk: the rest). |
| `deviceToken` | string, non-empty | The watch's token (section 8). |
| `serverUrl` | string, optional | Present only when the watch is set up for a server of the person's own. |

`CHUNK_BYTES` is **15 × 1024 and must stay a multiple of 3**: then every chunk is base64-encoded on its own without `=` padding, and the phone gets the base64 of the whole file by concatenating the strings, without decoding anything. A short read of the file anywhere but at its end would put padding in the middle, so the watch treats it as an error (`.local`) rather than sending it.

Replies, as the library produces them (`side/chunks.js`):

| Situation | Reply |
|---|---|
| a field is missing or wrong | `{ ok: false, error: 'bad chunk' }` |
| chunk is not the last | `{ ok: true, done: false, received: <count> }` |
| `index > 0` and the phone does not know this transfer (the Side Service restarted, its copy expired, another `uploadId` or `total`) | `{ ok: false, restart: true, error: 'upload state lost' }` |
| last chunk, but a part is missing | `{ ok: false, restart: true, error: 'incomplete upload' }` |
| last chunk, all parts here | **the app's answer** (section 6): what the phone made of the file and what the server said |

Rules: chunk 0 always starts a transfer and replaces any leftovers of the same `fileName`; a repeated chunk is not counted twice; a partial transfer is dropped after 10 minutes. The watch sends chunk `i+1` only after the reply to chunk `i`, so the wait is the flow control and there is never more than one chunk in flight.

On `restart` the watch starts the file over from chunk 0 under a new `uploadId`, once per file per pass (`sendFileWithRestart(options, 1)`).

### 4.3 App-defined types

An app registers the others with the router. PigeonDrop has `pairStart`, `pairPoll`, `checkServer` and `getServerConfig`; their contracts are in `docs/api.md` and `docs/architecture.md`. The rules for such a type are the same: a JSON request, an `ok` reply, an `error` phrase on failure, and `noServer: true` when the failure is "the phone could not reach the server". A type the router does not know is answered `{ ok: false, error: 'unknown request type: <type>' }`; a handler that rejects or throws is answered `{ ok: false, error: <String(reason)> }` and logged.

## 5. Deadlines: the phone's is always shorter than the watch's

From the watch a missing reply looks the same whether the Zepp app is stuck or the phone has no internet, yet the cures differ ("restart the Zepp app" or "check the internet"). They are told apart by an ordering that must be kept:

> **The phone gives every call to the server a deadline that is shorter than the watch's wait for the reply that carries the result.** The phone then answers "cannot reach the server" (`noServer`) in time, and silence can only mean the phone itself.

| Wait | Where | Value |
|---|---|---|
| watch waits for a chunk that is not the last | `CHUNK_TIMEOUT_MS` | 30 s |
| watch waits for the last chunk | `LAST_CHUNK_TIMEOUT_MS` | 60 s |
| phone waits for the server (upload) | `SERVER_TIMEOUT_MS` (`side/forward.js`) | 30 s |
| watch waits for `ping` | `PING_TIMEOUT_MS` | 10 s |
| watch waits for pairing requests (PigeonDrop) | `REQUEST_TIMEOUT` in `page/pair.js` | 15 s |
| phone waits for the server (pairing) | `SERVER_TIMEOUT_MS` in `app-side/pairing.js` | 10 s |
| watch waits for *Check connection* (PigeonDrop) | `CHECK_TIMEOUT_MS` in `page/settings.js` | 25 s |
| phone, two sequential steps of the check | `STEP_TIMEOUT_MS` in `app-side/serverCheck.js` | 2 × 10 s |

Retries: a request that fails (timeout, BLE blip) is repeated `CHUNK_RETRIES = 2` more times, 1 s apart, so **three attempts**; `ping` has one retry (two attempts). Worst cases when nothing answers: `ping` about 21 s; a chunk that is not the last about 92 s; the last chunk about 182 s. When the retries run out the error has `.noPhone = true`. `fetch()` in the Side Service has no deadline of its own and cannot be cancelled: `withTimeout()` (`side/timeout.js`) rejects after the deadline and the late result is ignored (the server deduplicates, so a recording that arrives after all is harmless).

Not verified: the numbers are estimates; the texts built on them have not been seen on a real round display.

## 6. Failures: what the phone says and what the watch concludes

Every failure is a field in a reply, because nothing else can be observed. Flags in a reply (`ok: false`) and the flag they become on the error that `sendFile()` rejects with:

| Reply field | Error flag on the watch | Meaning | Set by |
|---|---|---|---|
| `restart: true` | `.restart` | the phone lost its partial copy | `side/chunks.js` |
| `fileError: true` | `.local` | this file will never go through: the app could not process it on the phone, or the server said it is too large (HTTP 413) | the app / `side/forward.js` |
| `unauthorized: true` | `.unauthorized` | the server refused the device token (HTTP 401, or the server's own code mapped to it) | `side/forward.js` |
| `rateLimited: true` | `.rateLimited` | the watch uploads too often (HTTP 429, or mapped code); later is fine | `side/forward.js` |
| `noServer: true` | `.noServer` | the phone is there but could not reach the server: no connection, no answer in time, or HTTP 502/503/504 from the proxy in front of it | `side/forward.js` |
| *(no reply at all, after the retries)* | `.noPhone` | the phone did not answer | `device/chunkSender.js` |
| *(no token on the watch)* | `.unpaired` | nothing was sent | `device/chunkSender.js` |

`linkKind(error)` turns the last two groups into `'phone'` or `'server'` for the screen (`LINK_PHONE`, `LINK_SERVER`); the texts are the app's.

How `callServer()` reads an answer (`side/forward.js`): the status is checked first, because a proxy's own error page is not JSON (401, 413, 429, 502/503/504 as above); then the body is parsed (not JSON → `{ ok: false, error }` with no flag); then the server's own error `code` is looked up in the table the app passes (`codes`, for example `{ unauthorized: 'unauthorized', payload_too_large: 'fileError', too_many_attempts: 'rateLimited' }`); anything else is handed back as `{ ok: true, status, data }` for the app to judge, since `fetch()` resolves for any HTTP status and the server's own success flag says whether the file was really accepted. A thrown error (offline, deadline) is `noServer`.

What the watch should do is policy, and the app's: PigeonDrop's queue treats `.local` as "skip this file, keep sending the rest", `.unauthorized` as "forget the token and say so", `.rateLimited` and `.noPhone`/`.noServer` as "stop the pass, try again on the next trigger", and an empty file (`{ skip: true }`) as "delete it". The library does not decide any of it.

An unreadable file is the file's own problem and must never be confused with an empty one: a failed `statSync` is an error, not size 0, because that would get a recording deleted.

## 7. Idempotency

The confirmation travels back over the same unreliable link. If it is lost after the file reached the server, the watch sends the file again. The server must therefore treat a repeat of the same `fileName` from the same device as already done (PigeonDrop: `POST /v1/messages` is idempotent by `messageId` within a device, see `docs/api.md`). The library neither knows nor enforces it; an app with its own server has to.

## 8. The device token and the server address

The watch proves whose it is with a **device token** that it got when it was paired (PigeonDrop: RFC 8628 device flow, `docs/architecture.md`). `device/device.js` keeps it in `device.json` in the Mini Program's private storage:

- `{ token, deviceId }`: the app's default server; the watch uses the address the app was built for.
- `{ token, serverUrl }`: a server the person runs themselves. The address and the token are always written in one write, because a token is good only for the server that issued it. **The watch never goes back to the default server on its own**: an address that cannot be used is an error and the files stay on the watch; a token the own server refuses is dropped but the address stays (`dropCustomToken`); a damaged record sends nothing.
- a corrupt file means "not paired", never a crash.

`getDeviceToken()` returns `null` without a token; `sendFile()` then rejects with `.unpaired` and sends nothing. `serverUrl.js` holds the rules for an address (`normalizeServerUrl`: `https://host[:port][/path]` only, at most 200 characters, no credentials, query or fragment) and for choosing the server a request is for (`resolveServer`: the request's `serverUrl` when present, otherwise the app's default; an unusable address is an error and **never** falls back to the default).

## 9. State shared between pages (a Zepp OS trap)

The app and every page are separate bundles, each with its own copy of every module, so a module-level variable is **not** shared between pages. Anything that has to be (a running upload, a listener, "the file being written") belongs in `getApp()._options.globalData`. The library keeps no such state: `device/chunkSender.js` has no module variables and receives the `MessageBuilder` (which the app keeps in `globalData`) as an argument. An app that builds a queue on top of it (PigeonDrop's `utils/uploadQueue.js` does) has to put the queue's live state in `globalData` too.

Also: close descriptors as `closeSync({ fd })`; the bare-number form leaves the descriptor open and the watch has only a few.

## 10. Reference

### Watch side (`zepp-link/device/`)

| Export | What it does |
|---|---|
| `sendFile({ messageBuilder, fileName, path, onChunk, onActivity })` | Sends one file in chunks as above. Resolves with the final reply (or `{ skip: true }` for an empty file); rejects with an error carrying the flags of section 6. `onChunk(index, total)` is called before each chunk; `onActivity()` before each attempt. `path` is the `@zos/fs` path without `data://`. |
| `sendFileWithRestart(options, restartsLeft)` | `sendFile`, starting over on `.restart`. |
| `pingPhone(messageBuilder, onActivity)` | Resolves on any reply; rejects with `.noPhone`. |
| `requestPhone(messageBuilder, message, timeoutMs, retriesLeft, onActivity)` | One request with the retry policy; for the app's own types. |
| `linkKind(error)`, `LINK_PHONE`, `LINK_SERVER`, `fileError(message)` | Classification and a way to raise a file's own problem. |
| `CHUNK_BYTES` and the timeout constants | See section 5. |
| `device.js`: `getDeviceToken`, `isPaired`, `saveDevice`, `saveCustomServer`, `dropCustomToken`, `clearDevice`, `getServerUrl`, `isCustomServer`, `serverLabel` | The token and address record (section 8). |
| `serverUrl.js`: `normalizeServerUrl`, `resolveServer`, `isUsableToken` | Address rules. |

### Phone side (`zepp-link/side/`)

| Export | What it does |
|---|---|
| `serveRequests(messageBuilder, handlers)` | Listens, answers `ping`, dispatches `handlers[type](payload)` (a function returning a Promise of the reply), turns rejections and throws into `{ ok: false, error }`. |
| `createChunkAssembler({ ttlMs })` | `accept(chunk)` → `{ reply }` or `{ complete: { fileName, base64, deviceToken } }`; `clear()`. |
| `callServer(request, { timeoutMs, codes })` | One `fetch()` with a deadline and the reading of the answer of section 6. |
| `withTimeout(promise, ms)` | A deadline for any promise. |
| `base64ToBytes`, `bytesToBase64` | The Side Service has no `Buffer`. |

### Using it in a new app

1. Copy nothing: import from `zepp-link/` by relative path (`import … from '../../zepp-link/side/router'`); `zeus build` bundles files outside the app's folder (PigeonDrop does exactly this and `zeus build` completes without errors; the built `.zab` was not run on a watch).
2. Device app (`app.js`): create the `MessageBuilder` from `zepp-link/shared/message` and keep it in `globalData` (see `PigeonDrop/app.js`).
3. Side Service (`app-side/index.js`): create the `MessageBuilder` from `zepp-link/shared/message-side` and call `serveRequests` with your handlers. For files: `createChunkAssembler()`, and on `{ complete }` do your processing and call `callServer` with **your** request and **your** error-code table; return the reply the watch will see (`{ ok: true, done: true, … }` on success).
4. Pairing and the screen are yours: store the token with `saveDevice`, show `linkKind(err)` with your own texts.
5. Add the paths to your CI filter (PigeonDrop's `ci.yml` runs the watch job for `PigeonDrop/` and `zepp-link/`).

## 11. Not covered / next

- **Encryption between the watch and the phone** beyond what Bluetooth gives (section 3): decided against for PigeonDrop.
- A second app has not been built on the library yet; the API is what one app needed. Expect to adjust it.
- The watch queue and sweep (which file next, retry triggers, pruning, storage alerts) are PigeonDrop's and stay in `PigeonDrop/utils/uploadQueue.js`; they may move into the library when a second app needs the same.
