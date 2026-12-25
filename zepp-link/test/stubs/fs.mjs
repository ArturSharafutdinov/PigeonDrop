// An in-memory @zos/fs: just what device/chunkSender.js uses.
export const ctl = { files: {}, failOpen: false, failStat: false, shortRead: false }
export const O_RDONLY = 0
export const statSync = ({ path }) => (ctl.failStat ? undefined : ctl.files[path] ? { size: ctl.files[path].length } : undefined)
let nextFd = 3
const open = {}
export const openSync = ({ path }) => {
  if (ctl.failOpen) return -1
  open[nextFd] = path
  return nextFd++
}
export const readSync = ({ fd, buffer, options }) => {
  const data = ctl.files[open[fd]]
  const slice = data.subarray(options.position, options.position + options.length)
  const n = ctl.shortRead ? Math.max(0, slice.length - 1) : slice.length
  new Uint8Array(buffer).set(slice.subarray(0, n), 0)
  return n
}
export const closeSync = ({ fd }) => {
  if (typeof fd !== 'number' || !(fd in open)) throw new Error('closeSync wants { fd } of an open file')
  delete open[fd]
}
export const readFileSync = ({ path }) => (ctl.files[path] ? ctl.files[path].buffer.slice(ctl.files[path].byteOffset, ctl.files[path].byteOffset + ctl.files[path].length) : undefined)
export const openCount = () => Object.keys(open).length
