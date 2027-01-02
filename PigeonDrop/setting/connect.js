// What happens when the person enters a server in the Settings App (setting/index.js) and how its sign-in is asked for.
// Plain functions of the text and the storage, tested in test/settings-app.test.mjs.
//
// The storage has: serverUrl (the address as entered), serverToken (the watch's token for exactly that address),
// setupCode (the one-time code of a pasted setup link, exchanged for a token by app-side/serverConfig.js) and
// signInFailed ('yes' after a sign-in that brought no token).

import { normalizeServerUrl } from '../../zepp-link/device/serverUrl'

// A setup link, made by the server's page: https://server/#pigeondrop=<code>.
export function parseSetupLink(text) {
  const match = /^(\S+?)\/?#pigeondrop=([\w-]{20,100})$/.exec(typeof text === 'string' ? text.trim() : '')
  const server = match ? normalizeServerUrl(match[1]) : null
  return server && server.ok ? { url: server.url, code: match[2] } : null
}

// A token belongs to one server: with a new address the old one is dropped, so that it is never sent to another server.
export function enterServer(storage, text) {
  const link = parseSetupLink(text)
  storage.setItem('serverToken', '')
  storage.setItem('signInFailed', '')
  storage.setItem('setupCode', link ? link.code : '')
  storage.setItem('serverUrl', link ? link.url : String(text || '').trim())
}

// The properties of Zepp's sign-in component for this server. Zepp opens the server's /connect page, and exchanges the
// code it gets back at /connect/token. An error answer also arrives in onAccessToken: Zepp does not check the status.
export function signIn(storage, address, texts) {
  const server = normalizeServerUrl(address)
  if (!server.ok) return null
  return {
    label: texts.label,
    status: storage.getItem('serverToken') ? texts.connected : storage.getItem('signInFailed') ? texts.failed : texts.notConnected,
    authorizeUrl: server.url + '/connect',
    requestTokenUrl: server.url + '/connect/token',
    clientId: 'pigeondrop',
    pkce: true,
    onAccessToken: (data) => {
      const token = data && typeof data.access_token === 'string' ? data.access_token.trim() : ''
      const still = normalizeServerUrl(storage.getItem('serverUrl') || '')
      if (!token || !still.ok || still.url !== server.url) {
        storage.setItem('signInFailed', 'yes')
        return
      }
      storage.setItem('signInFailed', '')
      storage.setItem('setupCode', '')
      storage.setItem('serverToken', token)
    },
  }
}
