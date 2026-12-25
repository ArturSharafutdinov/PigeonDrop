# zepp-link

A reusable way for a Zepp OS device app (watch) to send files and requests through its Side Service (phone) to a server: chunks with an acknowledgement each, a device token, deadlines that keep "the phone is not there" apart from "the server is not reachable", and flags for every failure.

- Specification and API reference: [`docs/zepp-link-protocol.md`](../docs/zepp-link-protocol.md)
- `device/`: the watch side (`chunkSender.js`, `device.js`, `serverUrl.js`)
- `side/`: the phone side (`chunks.js`, `forward.js`, `router.js`, `timeout.js`, `base64.js`)
- `shared/`: the vendored `MessageBuilder` from Zepp's samples (Apache-2.0; see its `LICENSE` and `THIRD_PARTY_NOTICES.md`)

Tests: `cd zepp-link && npm test` (they run with the Zepp OS modules stubbed and need nothing installed; `cd PigeonDrop && npm test` runs them too).

The library holds no strings a person reads and no recording logic; those belong to the app that uses it.
