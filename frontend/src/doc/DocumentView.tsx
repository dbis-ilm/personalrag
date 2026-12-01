import { useEffect, useRef, useState } from 'react'
import Icon from '../components/Icon'
import { t } from '../i18n'
import type { Kind, Rendered } from './renderers'

// The asset route served by AppService.documentMiddleware; &as=html asks for
// the backend's view of an office document and &as=text the extracted text
// (what the index is made of; scans come from the text recognition).
const DOCUMENT_URL = '/_personalrag/document?path='
const MAX_BYTES = 150 << 20
const ZOOMS = [1, 1.25, 1.5, 2, 3] // relative to the panel width

export function documentURL(path: string, as: '' | 'html' | 'text'): string {
  return DOCUMENT_URL + encodeURIComponent(path) + (as ? `&as=${as}` : '')
}

// A few recently shown files, so switching between sources is instant.
const cache = new Map<string, Promise<ArrayBuffer>>()
function load(path: string, as: '' | 'html' | 'text'): Promise<ArrayBuffer> {
  const url = documentURL(path, as)
  let p = cache.get(url)
  if (!p) {
    p = fetch(url, { cache: 'no-store' }).then((r) => {
      if (!r.ok) throw new Error(String(r.status))
      return r.arrayBuffer()
    })
    p.catch(() => cache.delete(url))
    cache.set(url, p)
    while (cache.size > 4) cache.delete(cache.keys().next().value as string)
  }
  return p
}

function parsePages(s: string): number[] {
  const m = s.match(/^(\d+)(?:\s*-\s*(\d+))?$/)
  if (!m) return []
  const a = Number(m[1]); const b = m[2] ? Number(m[2]) : a
  const out: number[] = []
  for (let p = a; p <= b && out.length < 20; p++) out.push(p)
  return out
}

type State = 'loading' | 'ready' | 'missing' | 'failed'

// DocumentView shows the file itself, in its own form, with the passage
// marked in place, or with asText its extracted text. onExcerpt switches the
// panel to the stored excerpt, onText (if the format has one) to the text.
export default function DocumentView({ path, file, pages, passage, asText, onExcerpt, onText }: {
  path: string
  file: string
  pages: string
  passage: string
  asText: boolean
  onExcerpt: () => void
  onText?: () => void
}) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const hostRef = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const [state, setState] = useState<State>('loading')
  const [doc, setDoc] = useState<Rendered | null>(null)
  const [found, setFound] = useState<boolean | null>(null)
  const [kind, setKind] = useState<Kind>('text')
  const [zoom, setZoom] = useState(0) // index into ZOOMS

  // Re-render when the panel width settles at a clearly different size.
  useEffect(() => {
    const el = scrollRef.current
    if (!el) return
    let timer = 0
    let first = true
    const apply = () => setWidth(Math.max(240, Math.round(el.clientWidth / 40) * 40))
    const ro = new ResizeObserver(() => {
      window.clearTimeout(timer)
      if (first) { first = false; apply() } else timer = window.setTimeout(apply, 200)
    })
    ro.observe(el)
    return () => { ro.disconnect(); window.clearTimeout(timer) }
  }, [])

  useEffect(() => {
    const host = hostRef.current
    if (!host || width === 0) return
    let cancelled = false
    let rendered: Rendered | null = null
    setState('loading')
    setDoc(null)
    setFound(null)
    ;(async () => {
      try {
        const { render, kindOf } = await import('./renderers')
        const k = asText ? 'text' : kindOf(file)
        const data = await load(path, asText ? 'text' : k === 'office' ? 'html' : '')
        if (cancelled) return
        setKind(k)
        if (data.byteLength > MAX_BYTES) throw new Error('too large')
        host.replaceChildren()
        rendered = await render(k, host, data, Math.round(width * ZOOMS[zoom]))
        if (cancelled) { rendered.destroy(); return }
        setDoc(rendered)
        setState('ready')
      } catch (e) {
        if (cancelled) return
        host.replaceChildren()
        setState(String((e as Error)?.message) === '404' ? 'missing' : 'failed')
      }
    })()
    return () => { cancelled = true; rendered?.destroy(); host.replaceChildren() }
  }, [path, file, asText, width, zoom])

  useEffect(() => {
    if (!doc) return
    let cancelled = false
    setFound(null)
    doc.highlight(passage, parsePages(pages)).then((marks) => {
      if (cancelled) return
      setFound(marks.length > 0)
      marks[0]?.scrollIntoView({ block: 'center' })
    }).catch(() => !cancelled && setFound(false))
    return () => { cancelled = true }
  }, [doc, passage, pages])

  const notice = state === 'missing' ? t('doc.missing')
    : state === 'failed' ? t('doc.failed')
      : found === false ? t('doc.notFound')
        : ''

  return (
    <div className="doc-view">
      {notice && (
        <div className="inline-note doc-note">
          <Icon name="alert" size={13} strokeWidth={2.2} />
          <span style={{ flex: 1 }}>{notice}</span>
          {onText && !asText && <button type="button" className="link-btn" onClick={onText}>{t('doc.showText')}</button>}
          <button type="button" className="link-btn" onClick={onExcerpt}>{t('doc.showExcerpt')}</button>
        </div>
      )}
      <div ref={scrollRef} className={`doc-scroll doc-${kind}`}>
        {state === 'loading' && <div className="doc-loading muted">{t('doc.loading')}</div>}
        <div ref={hostRef} />
      </div>
      {state === 'ready' && (kind === 'pdf' || kind === 'docx') && (
        <div className="doc-zoom" role="group" aria-label={t('doc.zoom')}>
          <button type="button" className="tool-btn" disabled={zoom === 0} onClick={() => setZoom((z) => Math.max(0, z - 1))} aria-label={t('doc.zoomOut')} title={t('doc.zoomOut')}>−</button>
          <span>{Math.round(ZOOMS[zoom] * 100)}%</span>
          <button type="button" className="tool-btn" disabled={zoom === ZOOMS.length - 1} onClick={() => setZoom((z) => Math.min(ZOOMS.length - 1, z + 1))} aria-label={t('doc.zoomIn')} title={t('doc.zoomIn')}>+</button>
        </div>
      )}
    </div>
  )
}
