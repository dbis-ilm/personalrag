// Renderers for the source panel: each shows a document in its own form and
// can mark a passage in it. Loaded on demand, so pdf.js and friends stay out
// of the start-up bundle.
import DOMPurify from 'dompurify'
import { Browser } from '@wailsio/runtime'
import { highlightIn, locate, normalize } from './highlight'

export type Kind = 'pdf' | 'docx' | 'office' | 'markdown' | 'html' | 'text'

export interface Rendered {
  // highlight marks the passage and returns the marks (empty: not found).
  highlight(passage: string, pages: number[]): Promise<HTMLElement[]>
  destroy(): void
}

export function kindOf(file: string): Kind {
  const ext = file.toLowerCase().split('.').pop() ?? ''
  if (ext === 'pdf') return 'pdf'
  if (ext === 'docx') return 'docx'
  // PowerPoint, Excel and OpenDocument: the backend sends an HTML view built
  // from the same text it indexes (slides, sheets as tables, the document).
  if (ext === 'pptx' || ext === 'xlsx' || ext === 'xlsm' || ext === 'ods' || ext === 'odt' || ext === 'eml') return 'office'
  if (ext === 'md' || ext === 'markdown') return 'markdown'
  if (ext === 'html' || ext === 'htm' || ext === 'xhtml') return 'html'
  return 'text'
}

export async function render(kind: Kind, host: HTMLElement, data: ArrayBuffer, width: number): Promise<Rendered> {
  switch (kind) {
    case 'pdf': return renderPdf(host, data, width)
    case 'docx': return renderDocx(host, data, width)
    case 'office': return renderOffice(host, data)
    case 'markdown': return renderMarkdown(host, data)
    case 'html': return renderHtml(host, data)
    default: return renderText(host, data)
  }
}

function decode(data: ArrayBuffer): string {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(data)
  } catch {
    return new TextDecoder('windows-1252').decode(data)
  }
}

// Links in documents never navigate the app; web links open in the browser.
function guardLinks(root: HTMLElement | ShadowRoot) {
  root.addEventListener('click', (e) => {
    const a = (e.target as Element | null)?.closest?.('a')
    if (!a) return
    e.preventDefault()
    const href = a.getAttribute('href') ?? ''
    if (/^https?:\/\//i.test(href)) Browser.OpenURL(href).catch(() => {})
  })
}

const simple = (root: Node): Rendered => ({
  highlight: async (passage) => highlightIn(root, passage),
  destroy: () => {},
})

// ---------- PDF: the real pages, passage marked in the text layer ----------

async function renderPdf(host: HTMLElement, data: ArrayBuffer, width: number): Promise<Rendered> {
  const pdfjs = await import('pdfjs-dist/legacy/build/pdf.mjs')
  const { default: workerUrl } = await import('pdfjs-dist/legacy/build/pdf.worker.min.mjs?url')
  pdfjs.GlobalWorkerOptions.workerSrc = workerUrl

  // getDocument transfers the buffer to the worker; keep the cached one.
  // wasmUrl: decoders for JPEG 2000 / JBIG2 scans and ICC profiles (see vite.config.ts).
  const task = pdfjs.getDocument({ data: new Uint8Array(data.slice(0)), wasmUrl: new URL('pdfjs/wasm/', document.baseURI).href })
  const doc = await task.promise
  const first = await doc.getPage(1)
  const base = first.getViewport({ scale: 1 })
  const scale = Math.max(0.3, (width - 24) / base.width)
  const dpr = window.devicePixelRatio || 1

  const pagesEl = document.createElement('div')
  pagesEl.className = 'pdf-pages'
  host.appendChild(pagesEl)
  const slots: HTMLDivElement[] = []
  for (let i = 1; i <= doc.numPages; i++) {
    const slot = document.createElement('div')
    slot.className = 'pdf-page'
    slot.dataset.page = String(i)
    slot.style.width = `${Math.floor(base.width * scale)}px`
    slot.style.height = `${Math.floor(base.height * scale)}px`
    pagesEl.appendChild(slot)
    slots.push(slot)
  }

  const rendering = new Map<number, Promise<void>>()
  let destroyed = false
  const renderPage = (n: number): Promise<void> => {
    const known = rendering.get(n)
    if (known) return known
    const job = (async () => {
      const page = await doc.getPage(n)
      if (destroyed) return
      const vp = page.getViewport({ scale })
      const slot = slots[n - 1]
      slot.style.width = `${Math.floor(vp.width)}px`
      slot.style.height = `${Math.floor(vp.height)}px`
      slot.style.setProperty('--total-scale-factor', String(scale))
      slot.style.setProperty('--scale-round-x', '1px')
      slot.style.setProperty('--scale-round-y', '1px')
      const canvas = document.createElement('canvas')
      canvas.width = Math.floor(vp.width * dpr)
      canvas.height = Math.floor(vp.height * dpr)
      const textEl = document.createElement('div')
      textEl.className = 'textLayer'
      slot.replaceChildren(canvas, textEl)
      await page.render({
        canvas, canvasContext: canvas.getContext('2d')!, viewport: vp,
        transform: dpr !== 1 ? [dpr, 0, 0, dpr, 0, 0] : undefined,
      }).promise
      if (destroyed) return
      await new pdfjs.TextLayer({ textContentSource: page.streamTextContent(), container: textEl, viewport: vp }).render()
    })()
    rendering.set(n, job)
    return job
  }

  // Pages render as they come near the viewport.
  const io = new IntersectionObserver((entries) => {
    for (const e of entries) if (e.isIntersecting) renderPage(Number((e.target as HTMLElement).dataset.page)).catch(() => {})
  }, { root: host.closest('.doc-scroll'), rootMargin: '800px 0px' })
  slots.forEach((s) => io.observe(s))

  // pagesOf finds the pages holding the passage when the index has no page
  // numbers (or they turn out wrong): page by page, then page pairs.
  const pageTexts = new Map<number, string>()
  const textOf = async (n: number) => {
    let s = pageTexts.get(n)
    if (s === undefined) {
      const page = await doc.getPage(n)
      const tc = await page.getTextContent()
      s = normalize(tc.items.map((it) => ('str' in it ? it.str : '')).join(''))
      pageTexts.set(n, s)
    }
    return s
  }
  const pagesOf = async (passage: string): Promise<number[]> => {
    const target = normalize(passage)
    const last = Math.min(doc.numPages, 500)
    for (let n = 1; n <= last; n++) if (locate(await textOf(n), target)) return [n]
    for (let n = 1; n < last; n++) if (locate((await textOf(n)) + (await textOf(n + 1)), target)) return [n, n + 1]
    return []
  }

  const markOn = async (pages: number[], passage: string) => {
    await Promise.all(pages.map(renderPage))
    const marks = highlightIn(pagesEl, passage)
    drawBands(pagesEl, marks)
    return marks
  }

  return {
    async highlight(passage, pages) {
      const valid = pages.filter((p) => p >= 1 && p <= doc.numPages)
      let marks = valid.length ? await markOn(valid, passage) : []
      if (marks.length === 0) {
        const found = await pagesOf(passage)
        if (found.length) marks = await markOn(found, passage)
        else if (valid.length) slots[valid[0] - 1].scrollIntoView({ block: 'start' })
      }
      return marks
    },
    destroy() {
      destroyed = true
      io.disconnect()
      task.destroy()
    },
  }
}

// drawBands paints one highlighter band per text line behind the marks:
// pdf.js positions every text run separately, so marks alone leave gaps
// between words. Runs merge only when they are close, never across columns.
function drawBands(pagesEl: HTMLElement, marks: HTMLElement[]) {
  pagesEl.querySelectorAll('.pdf-band').forEach((b) => b.remove())
  const bySlot = new Map<HTMLElement, DOMRect[]>()
  for (const m of marks) {
    const slot = m.closest<HTMLElement>('.pdf-page')
    if (!slot) continue
    const list = bySlot.get(slot) ?? []
    for (const r of m.getClientRects()) if (r.width > 0 && r.height > 0) list.push(r)
    bySlot.set(slot, list)
  }
  for (const [slot, rects] of bySlot) {
    const origin = slot.getBoundingClientRect()
    const lines: { l: number; r: number; t: number; b: number }[] = []
    rects.sort((x, y) => x.top - y.top || x.left - y.left)
    for (const r of rects) {
      const h = r.height
      const line = lines.find((ln) => Math.abs((ln.t + ln.b) / 2 - (r.top + r.bottom) / 2) < h * 0.5
        && r.left - ln.r < h * 2.5 && ln.l - r.right < h * 2.5)
      if (line) {
        line.l = Math.min(line.l, r.left); line.r = Math.max(line.r, r.right)
        line.t = Math.min(line.t, r.top); line.b = Math.max(line.b, r.bottom)
      } else lines.push({ l: r.left, r: r.right, t: r.top, b: r.bottom })
    }
    for (const ln of lines) {
      const band = document.createElement('div')
      band.className = 'pdf-band'
      band.style.left = `${ln.l - origin.left - 1}px`
      band.style.top = `${ln.t - origin.top - 1}px`
      band.style.width = `${ln.r - ln.l + 2}px`
      band.style.height = `${ln.b - ln.t + 2}px`
      slot.appendChild(band)
    }
  }
}

// ---------- Word: rendered pages via docx-preview ----------

async function renderDocx(host: HTMLElement, data: ArrayBuffer, width: number): Promise<Rendered> {
  const { renderAsync } = await import('docx-preview')
  const body = document.createElement('div')
  body.className = 'docx-host'
  const styles = document.createElement('div')
  host.append(styles, body)
  await renderAsync(data, body, styles, {
    inWrapper: true, breakPages: true, ignoreLastRenderedPageBreak: false,
    renderHeaders: true, renderFooters: true, renderFootnotes: true, useBase64URL: true,
  })
  guardLinks(body)
  // Fit the page width to the panel.
  const page = body.querySelector<HTMLElement>('section.docx')
  if (page && page.offsetWidth > 0) {
    const zoom = Math.min(3, (width - 24) / page.offsetWidth)
    ;(body.style as CSSStyleDeclaration & { zoom: string }).zoom = String(zoom)
  }
  return simple(body)
}

// ---------- Markdown and HTML: sanitized, no remote content ----------

let hooked = false
function sanitize(html: string): string {
  if (!hooked) {
    hooked = true
    // Documents are rendered offline: anything that would load from the
    // network (images, media, CSS urls) is dropped; data: URLs stay.
    DOMPurify.addHook('afterSanitizeAttributes', (node) => {
      for (const attr of ['src', 'srcset', 'poster', 'background', 'action', 'formaction']) {
        const v = node.getAttribute?.(attr)
        if (v != null && !/^data:/i.test(v.trim())) node.removeAttribute(attr)
      }
      const style = node.getAttribute?.('style')
      if (style) node.setAttribute('style', stripUrls(style))
    })
  }
  return DOMPurify.sanitize(html, { FORBID_TAGS: ['link', 'meta', 'base', 'form', 'input', 'button', 'textarea', 'select'] }) as unknown as string
}

function stripUrls(css: string): string {
  return css.replace(/@import[^;]*;?/gi, '').replace(/url\([^)]*\)/gi, 'none')
}

async function renderOffice(host: HTMLElement, data: ArrayBuffer): Promise<Rendered> {
  const el = document.createElement('div')
  el.className = 'doc-office'
  el.innerHTML = sanitize(decode(data))
  guardLinks(el)
  host.appendChild(el)
  return simple(el)
}

async function renderMarkdown(host: HTMLElement, data: ArrayBuffer): Promise<Rendered> {
  const { marked } = await import('marked')
  const el = document.createElement('div')
  el.className = 'doc-prose'
  el.innerHTML = sanitize(marked.parse(decode(data), { async: false, gfm: true }) as string)
  guardLinks(el)
  host.appendChild(el)
  return simple(el)
}

async function renderHtml(host: HTMLElement, data: ArrayBuffer): Promise<Rendered> {
  const parsed = new DOMParser().parseFromString(decode(data), 'text/html')
  // The document's own styles apply inside a shadow root only; html/body
  // selectors are pointed at the document's container.
  const css = [...parsed.querySelectorAll('style')].map((s) => s.textContent ?? '').join('\n')
  const scoped = stripUrls(css).replace(/(^|[\s,}>~+])(html|body)(?=[\s,{.:#[>~+])/gi, '$1.doc-html')
  const shell = document.createElement('div')
  shell.className = 'doc-html-host'
  host.appendChild(shell)
  const root = shell.attachShadow({ mode: 'open' })
  root.innerHTML = `<style>${HTML_BASE}</style><style>${scoped.replace(/<\/style/gi, '')}</style><div class="doc-html">${sanitize(parsed.body?.innerHTML ?? '')}</div>`
  guardLinks(root)
  return simple(root)
}

const HTML_BASE = `
:host { display: block; }
.doc-html { padding: 20px 22px; font: 14px/1.6 -apple-system, BlinkMacSystemFont, "Segoe UI", system-ui, sans-serif; color: #1d2025; background: #fff; overflow-wrap: anywhere; }
.doc-html img { max-width: 100%; height: auto; }
.doc-html table { border-collapse: collapse; max-width: 100%; }
.doc-html td, .doc-html th { border: 1px solid #e3e3df; padding: 4px 8px; }
mark.doc-hl { background: #ffe58a; color: inherit; border-radius: 2px; box-shadow: 0 0 0 2px #ffe58a; }
`

async function renderText(host: HTMLElement, data: ArrayBuffer): Promise<Rendered> {
  const pre = document.createElement('pre')
  pre.className = 'doc-text'
  pre.textContent = decode(data)
  host.appendChild(pre)
  return simple(pre)
}
