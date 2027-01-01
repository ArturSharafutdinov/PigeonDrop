// Side Service: the phone-side counterpart of the watch app. It runs inside
// the Zepp App itself (not on the watch), has no UI, and is what actually
// receives the recordings the watch sends over BLE and forwards them to the
// server.

import { MessageBuilder } from '../../zepp-link/shared/message-side'
import { SERVER_URL } from '../config'
import { handleUploadChunk } from './uploads'
import { startPairing, pollPairing } from './pairing'
import { checkServer } from './serverCheck'
import { getServerConfig } from './serverConfig'
import { serveRequests } from '../../zepp-link/side/router'
import { resolveServer } from '../../zepp-link/device/serverUrl'

const messageBuilder = new MessageBuilder()

// Pairing ignores the watch's `serverUrl`. SERVER_URL is checked here too: over http:// the device token would be readable on the way.
function withDefaultServer(call) {
  const target = resolveServer(null, SERVER_URL)
  return target.ok ? call(target.url) : Promise.resolve({ ok: false, error: target.error })
}

AppSideService({
  onInit() {
    // Everything the watch asks of the phone is a request(), distinguished by `type` (zepp-link/side/router.js
    // answers `ping` itself: any reply tells the watch the phone is there, utils/uploadQueue.js):
    //   uploadChunk - one numbered piece of a recording (see ./uploads.js). The reply to each chunk is the flow
    //                 control, and the reply to the last chunk carries the server's result.
    //   pairStart   - page/pair.js asks for the codes of a new pairing (see ./pairing.js).
    //   pairPoll    - page/pair.js asks whether the pairing was approved yet.
    //   checkServer - the settings page's "Check connection": walks the way to the server (./serverCheck.js).
    //                 uploadChunk and checkServer may carry the watch's `serverUrl` (a server of the person's own).
    //   getServerConfig - page/connection.js asks for the address and token the person entered in the Settings App (./serverConfig.js).
    //
    // Recordings and the connection check go to the server the watch names: its own `serverUrl` when the person set
    // the watch up for a server of their own, the PigeonDrop server of this build otherwise. An address that cannot be
    // used is an error and never the default: see resolveServer. Pairing is always with the PigeonDrop server.
    serveRequests(messageBuilder, {
      uploadChunk(payload) {
        const target = resolveServer(payload, SERVER_URL)
        return target.ok ? handleUploadChunk(payload, target.url) : Promise.resolve({ ok: false, error: target.error })
      },
      pairStart: (payload) => withDefaultServer((url) => startPairing(payload, url)),
      pairPoll: (payload) => withDefaultServer((url) => pollPairing(payload, url)),
      checkServer(payload) {
        const target = resolveServer(payload, SERVER_URL)
        return target.ok ? checkServer(payload, target.url) : Promise.resolve({ ok: false, stage: 'server', error: target.error })
      },
      getServerConfig: () => Promise.resolve(getServerConfig()),
    })
  },

  // Lifecycle hooks of the Side Service. There is nothing to start or tear down here:
  // every request is self-contained and the partial uploads in app-side/uploads.js
  // are dropped by their own time-to-live.
  onRun() {},

  onDestroy() {},
})
