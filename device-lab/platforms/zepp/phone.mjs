// The phone: runs the app's real Side Service, as `zeus build` packed it, in the place the Zepp app has on a phone.
// It gets the globals the Side Service uses (messaging, settings, fetch, AppSideService) and the link to the watch,
// which the emulator offers as a WebSocket. Every fetch() of the app goes to the function the scenario gives: nothing
// here can reach a real server.

import fs from 'node:fs'
import vm from 'node:vm'

// The Zepp app's own layer of the link: 16 bytes in front of every message (flag, version, type, two ports, app id,
// extra; zepp-link/shared/message.js builds the same on the watch). The Zepp app answers a Shake itself and gives the
// Side Service only the contents of the Data messages.
const HEADER = 16
const SHAKE = 1
const DATA = 4
const DATA_WITH_SYSTEM_TOOL = 5
const SIDE_PORT = 1000

export async function connectPhone({ port, sideService, fetch, settings = {}, onLog = () => {} }) {
  const socket = new WebSocket(`ws://127.0.0.1:${port}`, 'HMSDK')
  socket.binaryType = 'arraybuffer'
  await new Promise((resolve, reject) => {
    socket.onopen = resolve
    socket.onerror = () => reject(new Error('the watch refused the link to the phone'))
  })
  socket.onerror = () => {}
  let wanted = false // the scenario ended the link
  let broken = null
  socket.onclose = ({ code, reason }) => {
    if (!wanted) broken = `${code} ${reason}`.trim()
  }

  const listeners = []
  let peer // where the watch sent from: the address of every answer
  const send = (type, payload) => {
    if (!peer || socket.readyState !== WebSocket.OPEN) return
    const header = Buffer.alloc(HEADER)
    header[0] = 1
    header[1] = 1
    header.writeUInt16LE(type, 2)
    header.writeUInt16LE(peer.port, 4)
    header.writeUInt16LE(SIDE_PORT, 6)
    header.writeUInt32LE(peer.appId, 8)
    socket.send(Buffer.concat([header, payload]))
  }
  socket.onmessage = ({ data }) => {
    const message = Buffer.from(data)
    if (message.length < HEADER) return
    const type = message.readUInt16LE(2)
    peer = { port: message.readUInt16LE(4), appId: message.readUInt32LE(8) }
    if (type === SHAKE) send(SHAKE, Buffer.from([peer.appId & 255]))
    if (type === DATA || type === DATA_WITH_SYSTEM_TOOL) {
      const payload = new Uint8Array(message.subarray(HEADER)).buffer
      for (const listener of listeners) listener(payload)
    }
  }

  const context = vm.createContext({
    ...{ Buffer, setTimeout, clearTimeout, setInterval, clearInterval },
    console: { log: (...args) => onLog(args.map(String).join(' ')) },
    messaging: { peerSocket: { addListener: (event, listener) => listeners.push(listener), send: (data) => send(DATA, Buffer.from(data)) } },
    settings: { settingsStorage: { getItem: (key) => settings[key], setItem: (key, value) => (settings[key] = value) } },
    fetch: async (request) => fetch(typeof request === 'string' ? { url: request } : request),
    AppSideService: (service) => service.onInit?.(),
  })
  vm.runInContext(fs.readFileSync(sideService, 'utf8'), context, { filename: 'app-side.js' })
  return {
    disconnect() {
      wanted = true
      socket.close()
    },
    // Why the link ended without anybody asking for it, or null.
    broken: () => broken,
  }
}
