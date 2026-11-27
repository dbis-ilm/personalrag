// Finds a passage in rendered document text and marks it in place.
//
// The passage is the indexed chunk text, which rarely matches the rendered
// text exactly: PDF text layers split words into positioned spans, Markdown
// and HTML lose their syntax when rendered, hyphenation and ligatures differ.
// Matching therefore compares letters and digits only (NFKC, lower case),
// first for the whole passage, then for a cluster of shorter windows of it.

type Pos = { node: Text; offset: number; end: number }

const ALNUM = /[\p{L}\p{N}]/u

// normalize keeps the comparable characters of s.
export function normalize(s: string): string {
  let out = ''
  for (const c of s) {
    for (const ch of c.normalize('NFKC').toLowerCase()) if (ALNUM.test(ch)) out += ch
  }
  return out
}

function index(root: Node): { hay: string; pos: Pos[] } {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => {
      const p = n.parentElement
      return p && (p.closest('script,style,noscript')) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT
    },
  })
  let hay = ''
  const pos: Pos[] = []
  for (let n = walker.nextNode() as Text | null; n; n = walker.nextNode() as Text | null) {
    const text = n.data
    let i = 0
    for (const c of text) {
      const end = i + c.length
      for (const ch of c.normalize('NFKC').toLowerCase()) {
        if (ALNUM.test(ch)) { hay += ch; pos.push({ node: n, offset: i, end }) }
      }
      i = end
    }
  }
  return { hay, pos }
}

// locate returns the [start, end) range of target in hay, or null. Exact
// matches win; otherwise windows of the target are searched and the largest
// cluster of hits (in target order, no wider than the target allows) is used.
export function locate(hay: string, target: string): [number, number] | null {
  if (target.length < 8) return null
  const exact = hay.indexOf(target)
  if (exact >= 0) return [exact, exact + target.length]

  const W = 32
  const occurrences = (needle: string) => {
    const out: number[] = []
    for (let i = hay.indexOf(needle); i >= 0 && out.length < 50; i = hay.indexOf(needle, i + 1)) out.push(i)
    return out
  }
  const windows: { w: number; ats: number[] }[] = []
  for (let w = 0; w + W <= target.length; w += W) windows.push({ w, ats: occurrences(target.slice(w, w + W)) })
  if (target.length % W !== 0 && target.length > W) windows.push({ w: target.length - W, ats: occurrences(target.slice(-W)) })

  // Every occurrence suggests where the passage would start. The suggestion
  // most windows agree with wins; each window uses its occurrence closest to
  // it, so repeated phrases elsewhere on the page do not pull the range.
  const slack = Math.max(200, target.length * 0.5)
  let best: { from: number; to: number; n: number; spread: number } | null = null
  const tried = new Set<number>()
  for (const win of windows) {
    for (const at of win.ats) {
      const start = at - win.w
      if (tried.has(start)) continue
      tried.add(start)
      let n = 0, from = Infinity, to = -Infinity, spread = 0
      for (const o of windows) {
        let pick = -1, dist = Infinity
        for (const a of o.ats) {
          const d = Math.abs(a - (start + o.w))
          if (d < dist) { dist = d; pick = a }
        }
        if (pick < 0 || dist > slack) continue
        n++; spread += dist
        from = Math.min(from, pick); to = Math.max(to, pick + W)
      }
      if (!best || n > best.n || (n === best.n && spread < best.spread)) best = { from, to, n, spread }
    }
  }
  // One stray 32-character window of a long passage is not a match.
  if (!best || (best.n < 2 && target.length > W * 3)) return null
  return [best.from, best.to]
}

// highlightIn marks target inside root and returns the marks (empty when the
// passage is not found). Existing marks from earlier calls are removed first.
export function highlightIn(root: Node, target: string, className = 'doc-hl'): HTMLElement[] {
  clearHighlights(root, className)
  const { hay, pos } = index(root)
  const range = locate(hay, normalize(target))
  if (!range) return []
  const [from, to] = range

  // Per text node, the slice to wrap.
  const spans = new Map<Text, { start: number; end: number }>()
  for (let k = from; k < to; k++) {
    const p = pos[k]
    const s = spans.get(p.node)
    if (s) { s.start = Math.min(s.start, p.offset); s.end = Math.max(s.end, p.end) } else spans.set(p.node, { start: p.offset, end: p.end })
  }
  // Whole words: widen the first and last slice to word boundaries.
  const word = /[\p{L}\p{N}]/u
  const first = pos[from], last = pos[to - 1]
  const fs = spans.get(first.node)!, ls = spans.get(last.node)!
  while (fs.start > 0 && word.test(first.node.data[fs.start - 1])) fs.start--
  while (ls.end < last.node.data.length && word.test(last.node.data[ls.end])) ls.end++

  const marks: HTMLElement[] = []
  for (const [node, { start, end }] of spans) {
    const doc = node.ownerDocument
    const mid = node.splitText(start)
    mid.splitText(end - start)
    const mark = doc.createElement('mark')
    mark.className = className
    mid.parentNode!.replaceChild(mark, mid)
    mark.appendChild(mid)
    marks.push(mark)
  }
  return marks
}

export function clearHighlights(root: Node, className = 'doc-hl') {
  const els = (root as Element | Document | ShadowRoot).querySelectorAll?.(`mark.${className}`) ?? []
  els.forEach((m) => {
    const parent = m.parentNode!
    while (m.firstChild) parent.insertBefore(m.firstChild, m)
    parent.removeChild(m)
    parent.normalize()
  })
}
