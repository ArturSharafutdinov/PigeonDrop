// Lab builds only (platforms/zepp/build.mjs copies this folder into a copy of the app): the app's side of the lab.
// What the lab wants to know is written to the watch's log as one line of JSON, which the emulator gives to the lab.

// The log of the watch is not UTF-8 safe, so everything but ASCII is escaped.
function ascii(text) {
  return text.replace(/[^\x20-\x7e]/g, (c) => '\\u' + ('000' + c.charCodeAt(0).toString(16)).slice(-4))
}

// A longer message is cut off by the log (after about 200 characters), so it goes in pieces: 'LAB+ ' before every piece
// but the last.
const PIECE = 150

export function report(type, data) {
  let text = ascii(JSON.stringify(Object.assign({ type }, data)))
  for (; text.length > PIECE; text = text.slice(PIECE)) console.log('LAB+ ' + text.slice(0, PIECE) + '|')
  console.log('LAB ' + text)
}
