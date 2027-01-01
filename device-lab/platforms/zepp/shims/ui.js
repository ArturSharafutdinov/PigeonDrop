// Lab builds only: stands in for '@zos/ui'. Everything works as before; in addition each widget and each change of it
// is reported, so the lab knows which texts and buttons are on the screen and where, and can press a button by its text.

import { createWidget as realCreate, deleteWidget as realDelete, widget, prop } from '@zos/ui'
import { report } from './log'

export * from '@zos/ui'

const KINDS = ['TEXT', 'BUTTON', 'QRCODE', 'IMG', 'FILL_RECT', 'STROKE_RECT', 'CIRCLE', 'ARC', 'SCROLL_LIST']
const REPORTED = ['x', 'y', 'w', 'h', 'text', 'content', 'text_size', 'visible']

// A page is loaded anew every time it is opened, and this file with it: the number tells its widgets from those of
// the page before, whose timers may still run.
const page = Date.now() % 1000000
let count = 0
report('page', { page })

function pick(options) {
  const out = {}
  for (const name of REPORTED) if (options && options[name] !== undefined) out[name] = options[name]
  return out
}

function changed(property, value) {
  if (property === prop.MORE) return pick(value)
  for (const name of REPORTED) if (property === prop[name.toUpperCase()]) return { [name]: value }
  return {}
}

const ids = []

export function createWidget(type, options) {
  const real = realCreate(type, options)
  const id = ++count
  report('widget', Object.assign({ page, id, kind: KINDS.find((name) => widget[name] === type) || String(type) }, pick(options)))
  if (real) {
    ids.push([real, id])
    const setProperty = real.setProperty
    real.setProperty = function (property, value) {
      const result = setProperty.call(real, property, value)
      const change = changed(property, value)
      if (Object.keys(change).length > 0) report('change', Object.assign({ page, id }, change))
      return result
    }
  }
  return real
}

export function deleteWidget(real) {
  const entry = ids.find((e) => e[0] === real)
  if (entry) report('delete', { page, id: entry[1] })
  return realDelete(real)
}
