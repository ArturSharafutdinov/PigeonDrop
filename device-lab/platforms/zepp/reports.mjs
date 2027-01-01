// Reads the messages of shims/log.js, line by line: the message a line completes, or null.
export function reportReader() {
  let pieces = ''
  return (line) => {
    const [, more, text] = /LAB(\+?) (.*)$/.exec(line) ?? []
    if (text === undefined) return null
    if (more) {
      pieces += text.slice(0, text.lastIndexOf('|')) // the end is marked: the log adds a space, a piece may end with one
      return null
    }
    const whole = pieces + text.trimEnd()
    pieces = ''
    try {
      return JSON.parse(whole)
    } catch {
      return null // a line that is still being written
    }
  }
}
