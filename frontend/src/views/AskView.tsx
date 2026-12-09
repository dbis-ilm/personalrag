import { Fragment, KeyboardEvent, PointerEvent as ReactPointerEvent, ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { AgentStep, AppService, DemoQuestion, Source, Turn } from '../../bindings/github.com/dbis-ilm/personalrag'
import AgentSteps from '../components/AgentSteps'
import Icon from '../components/Icon'
import ShareMenu from '../components/ShareMenu'
import { toast } from '../components/Toasts'
import { DocScope, errorText } from '../App'
import { fmtNumber, note, t } from '../i18n'
import { caretAllows, emptyHistory, navigate, remember } from '../questionHistory'
import { isMac } from '../platform'
import { sourceLocation, sourcePages, hasTextView } from '../sourceLocation'
import DocumentView from '../doc/DocumentView'

type Mode = 'answer' | 'search' | 'agent'

// A turn as shown: the stored Turn plus client-only state while it runs.
type TurnView = Omit<Turn, 'sources'> & { sources: Source[]; searching?: boolean; streaming?: boolean; notice?: string; millis?: number; loadingMore?: boolean; extending?: boolean; steps?: AgentStep[] }

const mod = () => (isMac ? '⌘' : t('common.ctrl'))
const narrow = () => window.matchMedia('(max-width: 1180px)').matches

const DEMO_MODE = { search: 'demo.mode.search', answer: 'demo.mode.answer', agent: 'demo.mode.agent' } as const

export default function AskView({
  conversationId, onConversation, onChanged, scopeId, scopeName, searchOnly, agentModel, agentRemote, agentTextLocal, answerLocal, hasCollections, onAddFolder, onClearScope, docScope, onClearDocScope, onAskDocument,
}: {
  conversationId: string
  onConversation: (id: string, collectionId: string, doc?: DocScope | null) => void
  onChanged: () => void
  scopeId: string
  scopeName: string
  searchOnly: boolean
  agentModel: string // "" = no agent mode
  agentRemote: string // host the agent model runs on, "" = this machine
  answerLocal: boolean // the answer model (which reads text for "extract") runs here
  agentTextLocal: boolean // the agent gets no document text, only extract results
  hasCollections: boolean
  onAddFolder: () => void
  onClearScope: () => void
  docScope: DocScope | null // the conversation is about this one document
  onClearDocScope: () => void
  onAskDocument: (doc: DocScope) => void
}) {
  const [mode, setMode] = useState<Mode>(searchOnly ? 'search' : 'answer')
  const [draft, setDraft] = useState('')
  const [fresh, setFresh] = useState(false) // next question ignores the conversation so far
  const asked = useRef(emptyHistory()) // earlier questions for Up/Down
  const [turns, setTurns] = useState<TurnView[]>([])
  const turnsRef = useRef<TurnView[]>([])
  turnsRef.current = turns
  const [loading, setLoading] = useState(false)
  const [active, setActive] = useState({ turn: 0, src: 0 })
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [previewOpen, setPreviewOpenState] = useState(() => readPref('previewOpen', true) && !narrow())
  const [view, setViewState] = useState<PanelView>(() => readPref('showExcerpt', false) ? 'excerpt' : readPref('showText', false) ? 'text' : 'document')
  const [panelWidth, setPanelWidth] = useState(() => readNum('previewWidth', 520))
  const ownId = useRef('') // conversation this view just created; don't reload it
  const endRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLTextAreaElement>(null)
  // The composer grows with its text up to the CSS max-height (WKWebView has no
  // field-sizing: content); beyond that it scrolls.
  useLayoutEffect(() => {
    const el = inputRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${el.scrollHeight}px`
  }, [draft])
  const [demoQuestions, setDemoQuestions] = useState<DemoQuestion[]>([])

  const setView = (v: PanelView) => {
    setViewState(v)
    writePref('showExcerpt', v === 'excerpt')
    writePref('showText', v === 'text')
  }
  // Dragging the panel's left edge resizes it; the width is remembered.
  const startResize = (e: ReactPointerEvent<HTMLDivElement>) => {
    e.preventDefault()
    const el = e.currentTarget
    el.setPointerCapture(e.pointerId)
    const clamp = (x: number) => Math.round(Math.min(Math.max(320, window.innerWidth - x), Math.max(320, window.innerWidth - 560)))
    const move = (ev: PointerEvent) => setPanelWidth(clamp(ev.clientX))
    const up = (ev: PointerEvent) => {
      el.removeEventListener('pointermove', move)
      el.removeEventListener('pointerup', up)
      writeNum('previewWidth', clamp(ev.clientX))
    }
    el.addEventListener('pointermove', move)
    el.addEventListener('pointerup', up)
  }
  const setPreviewOpen = (open: boolean) => {
    setPreviewOpenState(open)
    writePref('previewOpen', open)
  }
  const show = (turn: number, src: number) => {
    setActive({ turn, src })
    if (!previewOpen) setPreviewOpen(true)
  }

  useEffect(() => { if (searchOnly) setMode('search') }, [searchOnly])

  // Example questions of the demo collections in scope.
  useEffect(() => {
    if (!hasCollections) { setDemoQuestions([]); return }
    AppService.DemoQuestions(scopeId).then((q) => setDemoQuestions(q ?? [])).catch(() => setDemoQuestions([]))
  }, [scopeId, hasCollections])

  // pickDemoQuestion puts an example into the input with its mode; Enter sends.
  const pickDemoQuestion = (q: DemoQuestion) => {
    const m = q.mode === 'agent' && agentModel ? 'agent' : q.mode === 'search' || searchOnly ? 'search' : 'answer'
    setMode(m)
    setDraft(q.question)
    requestAnimationFrame(() => inputRef.current?.focus())
  }

  const addDemo = () => {
    AppService.AddDemo()
      .then((n) => toast(n > 0 ? t('demo.added', { count: n }) : t('demo.present')))
      .catch((e) => toast(errorText(e), 'error'))
  }
  useEffect(() => { if (!agentModel) setMode((m) => (m === 'agent' ? (searchOnly ? 'search' : 'answer') : m)) }, [agentModel, searchOnly])

  useEffect(() => {
    AppService.RecentQuestions().then((l) => { asked.current = emptyHistory(l ?? []) }).catch(() => {})
  }, [])

  // Load a stored conversation when the sidebar selects one.
  useEffect(() => {
    setConfirmDelete(false)
    if (!conversationId) {
      ownId.current = ''
      setTurns([])
      inputRef.current?.focus()
      return
    }
    if (conversationId === ownId.current) return
    let cancelled = false
    setLoading(true)
    AppService.Conversation(conversationId)
      .then((d) => {
        if (cancelled) return
        const ts: TurnView[] = (d.turns ?? []).map((t) => ({ ...t, sources: t.sources ?? [] }))
        setTurns(ts)
        const last = Math.max(0, ts.length - 1)
        setActive({ turn: last, src: 0 })
      })
      .catch((e) => toast(errorText(e), 'error'))
      .finally(() => !cancelled && setLoading(false))
    return () => { cancelled = true }
  }, [conversationId])

  // Streamed answers are matched to their turn by ID.
  useEffect(() => {
    const offChunk = Events.On('answer:chunk', (ev) => {
      const { turnId, text } = ev.data
      setTurns((ts) => ts.map((t) => (t.id === turnId ? { ...t, answer: t.answer + text } : t)))
    })
    const offDone = Events.On('answer:done', (ev) => {
      const d = ev.data
      setTurns((ts) => ts.map((t) => (t.id === d.turnId
        ? { ...t, streaming: false, extending: false, done: true, confidence: d.confidence, note: d.note, error: d.error, hasMore: d.hasMore }
        : t)))
    })
    const offStep = Events.On('agent:step', (ev) => {
      const s = ev.data
      setTurns((ts) => ts.map((t) => (t.id === s.turnId ? { ...t, steps: [...(t.steps ?? []), s] } : t)))
    })
    // Sources added by "evaluate all further matches" arrive before the
    // text that cites them.
    const offSources = Events.On('answer:sources', (ev) => {
      const { turnId, sources } = ev.data
      setTurns((ts) => ts.map((t) => (t.id === turnId ? { ...t, sources: [...t.sources, ...(sources ?? [])] } : t)))
    })
    return () => { offChunk(); offDone(); offSources(); offStep() }
  }, [])

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      const mod = isMac ? e.metaKey : e.ctrlKey
      if (mod && e.key.toLowerCase() === 'j') {
        e.preventDefault()
        setPreviewOpenState((o) => { writePref('previewOpen', !o); return !o })
        return
      }
      if (e.key === 'Escape' && narrow()) {
        setPreviewOpenState((o) => { if (o) writePref('previewOpen', false); return false })
        return
      }
      if (mod && e.key.toLowerCase() === 'k' && !searchOnly) {
        e.preventDefault()
        setMode((m) => (m === 'answer' ? 'search' : 'answer'))
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [searchOnly])

  // Keep the newest turn in view.
  useEffect(() => { endRef.current?.scrollIntoView({ block: 'end' }) }, [turns.length])

  const busy = turns.some((t) => t.searching || t.streaming)

  const run = async (q: string) => {
    q = q.trim()
    if (!q || busy) return
    const m = mode
    const f = fresh
    setDraft('')
    setFresh(false)
    asked.current = remember(asked.current, q)
    const placeholder: TurnView = {
      id: -Date.now(), question: q, standalone: '', mode: m, sources: [], hasMore: false, answer: '', confidence: '', note: '', error: '', done: false, searching: true,
    }
    setTurns((ts) => [...ts, placeholder])
    if (m === 'agent') {
      try {
        const res = docScope ? await AppService.AgentDocument(conversationId, q, docScope.id) : await AppService.Agent(conversationId, q, scopeId)
        setTurns((ts) => ts.map((t) => (t.id === placeholder.id ? { ...placeholder, id: res.turnId, searching: false, streaming: true, steps: [] } : t)))
        if (res.conversationId !== conversationId) {
          ownId.current = res.conversationId
          onConversation(res.conversationId, scopeId, docScope)
        }
        onChanged()
      } catch (e) {
        setTurns((ts) => ts.map((t) => (t.id === placeholder.id ? { ...t, searching: false, done: true, error: errorText(e) } : t)))
      }
      return
    }
    try {
      const res = docScope ? await AppService.SearchDocument(conversationId, q, docScope.id, m, f) : await AppService.Search(conversationId, q, scopeId, m, f)
      const found = res.sources ?? []
      const wantAnswer = m === 'answer' && found.length > 0
      const turn: TurnView = {
        ...placeholder, id: res.turnId, standalone: res.standalone, sources: found, hasMore: res.hasMore,
        notice: res.notice, millis: res.millis, searching: false, streaming: wantAnswer, done: !wantAnswer,
      }
      const index = turnsRef.current.findIndex((t) => t.id === placeholder.id)
      setTurns((ts) => ts.map((t) => (t.id === placeholder.id ? turn : t)))
      setActive({ turn: index >= 0 ? index : turnsRef.current.length - 1, src: 0 })
      if (res.conversationId !== conversationId) {
        ownId.current = res.conversationId
        onConversation(res.conversationId, scopeId, docScope)
      }
      onChanged()
      if (wantAnswer) await AppService.Ask(res.turnId)
    } catch (e) {
      setTurns((ts) => ts.map((t) => (t.id === placeholder.id || t.searching || t.streaming
        ? { ...t, searching: false, streaming: false, done: true, error: errorText(e) }
        : t)))
    }
  }

  // showMore appends the next matches of a search turn.
  const showMore = async (index: number) => {
    const turn = turnsRef.current[index]
    if (!turn || turn.loadingMore) return
    const patch = (p: Partial<TurnView>) => setTurns((ts) => ts.map((x) => (x.id === turn.id ? { ...x, ...p } : x)))
    patch({ loadingMore: true })
    try {
      const r = await AppService.MoreSources(turn.id)
      const added = r.sources ?? []
      setTurns((ts) => ts.map((x) => (x.id === turn.id ? { ...x, sources: [...x.sources, ...added], hasMore: r.hasMore, loadingMore: false } : x)))
      if (added.length === 0) toast(t('ask.noMore'))
    } catch (e) {
      patch({ loadingMore: false })
      toast(errorText(e), 'error')
    }
  }

  // askMore evaluates the matches beyond the first page and extends the
  // answer; progress arrives as answer events.
  const askMore = async (turn: TurnView) => {
    if (turn.extending) return
    setTurns((ts) => ts.map((x) => (x.id === turn.id ? { ...x, extending: true, streaming: true } : x)))
    try {
      await AppService.AskMore(turn.id)
    } catch (e) {
      setTurns((ts) => ts.map((x) => (x.id === turn.id ? { ...x, extending: false, streaming: false } : x)))
      toast(errorText(e), 'error')
    }
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !e.shiftKey && !e.altKey && !e.metaKey && !e.ctrlKey && !e.nativeEvent.isComposing) {
      const dir = e.key === 'ArrowUp' ? 'up' : 'down'
      const el = e.currentTarget
      const step = caretAllows(el.value, el.selectionStart, el.selectionEnd, dir) ? navigate(asked.current, dir, draft) : null
      if (step) {
        e.preventDefault()
        asked.current = step.state
        setDraft(step.text)
        requestAnimationFrame(() => {
          const n = inputRef.current
          if (n) n.selectionStart = n.selectionEnd = n.value.length
        })
        return
      }
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      run(draft)
    }
  }

  const removeConversation = async () => {
    if (!confirmDelete) { setConfirmDelete(true); return }
    setConfirmDelete(false)
    try {
      await AppService.DeleteConversation(conversationId)
      onConversation('', scopeId, null)
      onChanged()
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  const fileAction = (fn: (p: string) => Promise<void>, path: string) => {
    fn(path).catch((e) => toast(errorText(e), 'error'))
  }

  const activeTurn = turns[active.turn]
  const current: Source | undefined = activeTurn?.sources[active.src]
  const terms = queryTerms(activeTurn ? `${activeTurn.question} ${activeTurn.standalone}` : '')
  const MOD = mod()

  return (
    <>
      <main className="ask">
        <div className="ask-bar">
          <span className="scope-chip">
            {docScope ? t('ask.scopeDocument', { name: docScope.name }) : scopeId ? t('ask.scopeIn', { name: scopeName }) : t('ask.scopeAll')}
            {(docScope ? !conversationId : scopeId) && (
              <button type="button" aria-label={docScope ? t('ask.clearDocScope') : t('ask.clearScope')} onClick={docScope ? onClearDocScope : onClearScope} className="chip-x">
                <Icon name="close" size={12} strokeWidth={2.4} />
              </button>
            )}
          </span>
          <div style={{ flex: 1 }} />
          {conversationId && (
            <>
              <button type="button" className="tool-btn" onClick={() => onConversation('', scopeId, null)} aria-label={t('app.newConversation')} title={`${t('app.newConversation')} (${MOD} N)`}>
                <Icon name="plus" size={16} strokeWidth={2} />
              </button>
              <button
                type="button" className={confirmDelete ? 'btn btn-sm btn-danger' : 'tool-btn'} onClick={removeConversation} onBlur={() => setConfirmDelete(false)}
                aria-label={t('ask.delete')} title={confirmDelete ? undefined : t('ask.delete')}
              >
                {confirmDelete ? t('ask.confirmDelete') : <Icon name="trash" size={16} />}
              </button>
            </>
          )}
          <button
            type="button" className="tool-btn" aria-controls="source-panel" aria-expanded={previewOpen}
            aria-label={previewOpen ? t('ask.hidePanel') : t('ask.showPanel')}
            title={`${previewOpen ? t('ask.hidePanel') : t('ask.showPanel')} (${MOD} J)`}
            onClick={() => setPreviewOpen(!previewOpen)}
          >
            <Icon name={previewOpen ? 'panelClose' : 'panelOpen'} size={16} />
          </button>
        </div>

        <div className="scroll">
          <div className="thread">
            {turns.length === 0 && !loading && (
              <div className="empty">
                {hasCollections ? (
                  <>
                    <h1 className="question">{t('ask.emptyTitle')}</h1>
                    <p className="lead">{t('ask.emptyLead')} {searchOnly ? t('ask.emptySearchOnly') : t('ask.emptyToggle', { key: MOD })}</p>
                    {demoQuestions.length > 0 && (
                      <section aria-label={t('demo.examples')} style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 8, width: '100%' }}>
                        <span className="muted" style={{ fontSize: 12, fontWeight: 600 }}>{t('demo.examples')}</span>
                        {demoQuestions.map((q) => (
                          <button key={q.collectionId + q.question} type="button" className="btn demo-question" onClick={() => pickDemoQuestion(q)}
                            disabled={(q.mode === 'agent' && !agentModel) || (q.mode === 'answer' && searchOnly)}
                            title={q.mode === 'agent' && !agentModel ? t('ask.noAgentModel') : undefined}>
                            <span className="tag">{t(DEMO_MODE[q.mode as keyof typeof DEMO_MODE] ?? 'demo.mode.answer')}</span>
                            <span style={{ flex: 1, textAlign: 'left' }}>{q.question}</span>
                          </button>
                        ))}
                      </section>
                    )}
                  </>
                ) : (
                  <>
                    <h1 className="question">{t('ask.noDocsTitle')}</h1>
                    <p className="lead">{t('ask.noDocsLead')}</p>
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
                      <button type="button" className="btn btn-primary" style={{ minHeight: 38 }} onClick={onAddFolder}>
                        <Icon name="plus" size={14} strokeWidth={2.2} />{t('common.addFolder')}
                      </button>
                      <button type="button" className="btn" style={{ minHeight: 38 }} onClick={addDemo}>{t('demo.try')}</button>
                    </div>
                    <p className="muted" style={{ fontSize: 12 }}>{t('demo.hint')}</p>
                  </>
                )}
              </div>
            )}

            {turns.map((turn, ti) => (
              <article key={turn.id} className="turn" aria-label={t('ask.turn', { n: ti + 1 })}>
                <h1 className={ti === 0 ? 'question' : 'question followup'}>{turn.question}</h1>

                {turn.mode === 'agent' && (
                  <AgentSteps steps={turn.steps ?? []} running={!turn.done} model={agentModel} onStop={() => AppService.StopAgent(turn.id)} />
                )}
                {turn.mode !== 'agent' && <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                  <div className="meta-line" title={turn.standalone ? t('ask.searchedFor', { q: turn.standalone }) : undefined}>
                    <Icon name="search" size={13} strokeWidth={2} />
                    {turn.searching
                      ? <span>{t('ask.searching')}</span>
                      : <span>{turn.hasMore ? t('ask.hitsMore', { count: turn.sources.length }) : t('ask.hits', { count: turn.sources.length })}{turn.millis !== undefined && ` · ${fmtNumber(turn.millis / 1000, 2)} s`}</span>}
                    {rewritten(turn) && <span className="meta-query">· {t('ask.searchedFor', { q: turn.standalone })}</span>}
                  </div>
                  {turn.notice && <div className="inline-note"><Icon name="alert" size={13} strokeWidth={2.2} />{turn.notice}</div>}
                  {!turn.searching && turn.sources.length === 0 && !turn.error && (
                    <p className="lead">{t('ask.noHits')}</p>
                  )}

                  {turn.mode === 'answer' ? (
                    turn.sources.length > 0 && (
                      <SourceChips turn={turn} active={previewOpen && active.turn === ti ? active.src : -1} onShow={(i) => show(ti, i)} />
                    )
                  ) : (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                      {turn.sources.map((s, i) => (
                        <button key={s.chunkId} type="button" className="hit-row" aria-pressed={active.turn === ti && active.src === i} onClick={() => show(ti, i)}>
                          <span className="muted" style={{ fontSize: 12, fontWeight: 700, paddingTop: 2 }}>{s.n}</span>
                          <span style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 0 }}>
                            <span style={{ fontWeight: 600 }}>{s.file} <span className="muted" style={{ fontWeight: 400 }}>· {sourceLocation(s)}</span></span>
                            <span style={{ fontSize: 13, lineHeight: 1.5, color: 'var(--text-2)' }}>{s.short}</span>
                          </span>
                          <span className="score-bar" aria-label={t('ask.relevance', { pct: Math.round(s.score * 100) })}><span style={{ width: `${Math.round(s.score * 100)}%` }} /></span>
                        </button>
                      ))}
                      {turn.hasMore && !turn.searching && (
                        <button type="button" className="btn more-btn" disabled={turn.loadingMore} onClick={() => showMore(ti)}>
                          {turn.loadingMore ? t('ask.loadingMore') : t('ask.more')}
                        </button>
                      )}
                    </div>
                  )}
                </div>}

                {((turn.mode === 'answer' && !turn.searching && turn.sources.length > 0) || (turn.mode === 'agent' && (turn.answer || turn.done) && !turn.error)) && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
                    <div className="answer" aria-live={turn.streaming ? 'polite' : undefined}>
                      {turn.answer
                        ? renderAnswer(turn.answer, (n) => {
                          const i = turn.sources.findIndex((s) => s.n === n)
                          if (i >= 0) show(ti, i)
                        }, !!turn.streaming)
                        : turn.streaming && (
                          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                            <span className="muted" style={{ fontSize: 12 }}>{turn.mode === 'agent' ? t('agent.thinking') : t('ask.generating')}</span>
                            <div className="skeleton" style={{ width: '92%' }} />
                            <div className="skeleton" style={{ width: '70%' }} />
                          </div>
                        )}
                    </div>
                    {turn.done && !turn.error && (turn.confidence || (turn.mode === 'agent' && turn.answer)) && (
                      <div className="answer-foot">
                        {turn.confidence ? (
                          <>
                            <span className={`confidence text-${turn.confidence === 'high' ? 'ok' : turn.confidence === 'medium' ? 'warn' : 'denied'}`} title={turn.note || undefined}>
                              <Icon name={turn.confidence === 'high' ? 'check' : 'alert'} size={13} strokeWidth={2.4} />
                              {t('ask.confidence', { level: confidenceLabel(turn.confidence) })}
                            </span>
                            {turn.note && <span className="muted">· {turn.note}</span>}
                          </>
                        ) : <span className="muted">{t('ask.agent')} · {turn.note}</span>}
                        <div style={{ flex: 1 }} />
                        <ShareMenu question={turn.question} answer={turn.answer} sources={turn.sources} />
                      </div>
                    )}
                    {(turn.extending || (turn.done && turn.hasMore && !turn.error)) && (
                      <div className="more-row" aria-live="polite">
                        {turn.extending
                          ? <span className="muted" style={{ fontSize: 12.5 }}>{t('ask.extending', { count: turn.sources.length })}</span>
                          : (
                            <button type="button" className="btn" onClick={() => askMore(turn)} title={t('ask.askMoreHint')}>
                              <Icon name="search" size={13} strokeWidth={2.2} />{t('ask.askMore')}
                            </button>
                          )}
                      </div>
                    )}
                  </div>
                )}
                {turn.error && <div className="inline-note error"><Icon name="alert" size={13} strokeWidth={2.2} />{note(turn.error)}</div>}
              </article>
            ))}
            <div ref={endRef} />
          </div>
        </div>

        {mode === 'agent' && agentRemote && (
          <div className="inline-note agent-remote"><Icon name="alert" size={13} strokeWidth={2.2} />{agentTextLocal && answerLocal
            ? t('agent.remoteTextLocal', { host: agentRemote })
            : <>{t('agent.remote', { host: agentRemote })}{answerLocal && ` ${t('agent.remoteLocalExtract')}`}</>}</div>
        )}
        <form className="composer" onSubmit={(e) => { e.preventDefault(); run(draft) }}>
          <div className="composer-box">
            <label htmlFor="q" className="sr-only">{turns.length ? t('ask.followupLabel') : t('ask.questionLabel')}</label>
            <textarea
              id="q" ref={inputRef} rows={1} value={draft} autoFocus disabled={!hasCollections}
              placeholder={!hasCollections ? t('ask.addFolderFirst') : `${turns.length ? t('ask.askFollowup') : t('ask.ask')} … (${t('ask.historyHint')})`}
              onChange={(e) => { setDraft(e.target.value); asked.current = { ...asked.current, index: -1 } }} onKeyDown={onKeyDown}
            />
            {turns.length > 0 && mode !== 'agent' && (
              <button type="button" className="filter-pill" aria-pressed={fresh} title={t('ask.freshHint')} onClick={() => setFresh(!fresh)}>{t('ask.fresh')}</button>
            )}
            <div className="segmented segmented-sm" role="group" aria-label={t('ask.mode')}>
              <button type="button" aria-pressed={mode === 'answer'} disabled={searchOnly} title={searchOnly ? t('ask.noAnswerModel') : `${t('ask.answer')} (${MOD} K)`} onClick={() => setMode('answer')}>{t('ask.answer')}</button>
              <button type="button" aria-pressed={mode === 'search'} title={`${t('ask.searchOnly')} (${MOD} K)`} onClick={() => setMode('search')}>{t('ask.searchMode')}</button>
              <button type="button" aria-pressed={mode === 'agent'} disabled={!agentModel} title={agentModel ? t('ask.agentHint', { model: agentModel }) : t('ask.noAgentModel')} onClick={() => setMode('agent')}>{t('ask.agent')}</button>
            </div>
            <button type="submit" className="send" aria-label={t('ask.send')} disabled={!draft.trim() || busy}>
              <Icon name="send" strokeWidth={2} />
            </button>
          </div>
        </form>
      </main>

      {previewOpen && <div className="preview-scrim" onClick={() => setPreviewOpen(false)} aria-hidden="true" />}
      {previewOpen && (
        <aside id="source-panel" className="preview" aria-label={t('ask.preview')} style={{ width: panelWidth }}>
          <div className="preview-resize" onPointerDown={startResize} aria-hidden="true" />
          {current ? (
            <>
              <div className="preview-head">
                <span className="source-num">{current.n}</span>
                <div className="preview-title">
                  <span className="preview-file">{current.file}</span>
                  <span className="muted preview-dir" title={current.dir}>{current.dir} · {sourceLocation(current)}</span>
                </div>
                {current.documentId > 0 && docScope?.id !== current.documentId && (
                  <button type="button" className="tool-btn" aria-label={t('ask.askDocument')} title={t('ask.askDocument')} onClick={() => onAskDocument({ id: current.documentId, name: current.file })}>
                    <Icon name="chat" size={15} />
                  </button>
                )}
                <button type="button" className="tool-btn" aria-label={t('common.open')} title={t('common.open')} onClick={() => fileAction(AppService.OpenDocument, current.fullPath)}>
                  <Icon name="external" size={15} />
                </button>
                <button type="button" className="tool-btn" aria-label={isMac ? t('ask.revealFinder') : t('ask.revealExplorer')} title={isMac ? t('ask.revealFinder') : t('ask.revealExplorer')} onClick={() => fileAction(AppService.RevealDocument, current.fullPath)}>
                  <Icon name="folder" size={15} />
                </button>
                <button type="button" className="tool-btn" aria-label={t('ask.hidePanel')} title={`${t('ask.hidePanel')} (${MOD} J)`} onClick={() => setPreviewOpen(false)}>
                  <Icon name="close" size={15} strokeWidth={2.2} />
                </button>
              </div>
              <div className="segmented segmented-sm preview-switch" role="group" aria-label={t('doc.view')}>
                <button type="button" aria-pressed={view === 'document'} onClick={() => setView('document')}>{t('doc.document')}</button>
                {hasTextView(current.file) && <button type="button" aria-pressed={view === 'text'} onClick={() => setView('text')}>{t('doc.text')}</button>}
                <button type="button" aria-pressed={view === 'excerpt'} onClick={() => setView('excerpt')}>{t('doc.excerpt')}</button>
              </div>
              {view === 'excerpt' ? (
                <div className="excerpt-scroll">
                  <div className="excerpt">
                    {current.before && <p className="excerpt-context">{tidy(current.before)}</p>}
                    <div className="excerpt-hit">
                      {paragraphs(current.highlight).map((p, i) => <p key={i}>{emphasize(p, terms)}</p>)}
                    </div>
                    {current.after && <p className="excerpt-context">{tidy(current.after)}</p>}
                  </div>
                  <div className="preview-foot">
                    <Icon name="lock" size={12} strokeWidth={2} />
                    {t('ask.excerptNote')}
                  </div>
                </div>
              ) : (
                <DocumentView
                  path={current.fullPath} file={current.file} pages={sourcePages(current)} passage={current.highlight}
                  asText={view === 'text' && hasTextView(current.file)}
                  onExcerpt={() => setView('excerpt')}
                  onText={hasTextView(current.file) ? () => setView('text') : undefined}
                />
              )}
            </>
          ) : (
            <>
              <div className="preview-head" style={{ justifyContent: 'flex-end' }}>
                <button type="button" className="tool-btn" aria-label={t('ask.hidePanel')} title={`${t('ask.hidePanel')} (${MOD} J)`} onClick={() => setPreviewOpen(false)}>
                  <Icon name="close" size={15} strokeWidth={2.2} />
                </button>
              </div>
              <div className="muted" style={{ margin: 'auto', padding: '0 20px', textAlign: 'center', maxWidth: 300, lineHeight: 1.5 }}>
                {t('ask.previewEmpty')}
              </div>
            </>
          )}
        </aside>
      )}
    </>
  )
}

// tidy turns extracted text (hard PDF line breaks, hyphenation) into flowing
// text: hyphens at line ends are joined, single line breaks become spaces.
function tidy(s: string): string {
  return s
    .replace(/(\p{L})-\n[ \t]*(\p{Ll})/gu, '$1$2') // "Kündi-\ngung" → "Kündigung"
    .replace(/(\p{L})-\n[ \t]*(?=\p{Lu})/gu, '$1-') // "BGB-\nVorschrift" keeps its hyphen
    .split(/\n[ \t]*\n\s*/)
    .map((p) => p.replace(/\s+/g, ' ').trim())
    .filter((p) => p !== '')
    .join('\n\n')
}

function paragraphs(s: string): string[] {
  return tidy(s).split(/\n\n/).filter((p) => p.trim() !== '')
}

// rewritten is true when the search used a reworded question (follow-ups).
function rewritten(turn: TurnView): boolean {
  const norm = (q: string) => q.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim()
  return !!turn.standalone && norm(turn.standalone) !== norm(turn.question)
}

// SourceChips lists a turn's sources compactly: those the answer cites, the
// rest behind a toggle.
function SourceChips({ turn, active, onShow }: { turn: TurnView; active: number; onShow: (i: number) => void }) {
  const [all, setAll] = useState(false)
  const shown = all ? turn.sources : featured(turn)
  const hidden = turn.sources.length - shown.length
  return (
    <div className="source-chips">
      {shown.map((s) => {
        const i = turn.sources.indexOf(s)
        const where = sourceLocation(s)
        return (
          <button key={s.chunkId} type="button" className="source-chip" aria-pressed={active === i} onClick={() => onShow(i)} title={`${s.file} · ${where}`}>
            <span className="source-num">{s.n}</span>
            <span className="source-file">{s.file}</span>
            <span className="source-loc">{where}</span>
          </button>
        )
      })}
      {(hidden > 0 || all) && (
        <button type="button" className="source-more" onClick={() => setAll(!all)}>
          {all ? t('ask.fewerSources') : t('ask.moreSources', { count: hidden })}
        </button>
      )}
    </div>
  )
}

// featured are the sources the answer cites; before there is an answer (or
// if it cites none), the best four matches.
function featured(turn: TurnView): Source[] {
  const cited = new Set([...turn.answer.matchAll(/\[(\d+)\]/g)].map((m) => Number(m[1])))
  const hits = turn.sources.filter((s) => cited.has(s.n))
  return hits.length > 0 ? hits : turn.sources.slice(0, 4)
}

function confidenceLabel(c: string): string {
  return c === 'high' || c === 'medium' || c === 'low' ? t(`conf.${c}`) : c
}

// Stop words of both UI languages; questions may be asked in either.
const STOP = new Set(['about', 'after', 'also', 'been', 'does', 'from', 'have', 'into', 'many', 'much', 'must', 'should', 'some', 'than', 'that', 'their', 'there', 'these', 'they', 'this', 'what', 'when', 'where', 'which', 'while', 'will', 'with', 'would', 'your', 'aber', 'alle', 'auch', 'dass', 'dein', 'deine', 'denn', 'diese', 'dieser', 'eine', 'einen', 'einer', 'haben', 'habe', 'mein', 'meine', 'meiner', 'meinem', 'nach', 'noch', 'oder', 'sein', 'sind', 'soll', 'über', 'unter', 'wann', 'warum', 'welche', 'welcher', 'wenn', 'werden', 'wieso', 'wird', 'wurde', 'gibt', 'gilt', 'steht', 'lange', 'viel', 'muss', 'müssen', 'erfolgen'])

// queryTerms are the question's content words (four letters or more).
function queryTerms(q: string): string[] {
  const words = q.toLowerCase().match(/[\p{L}\p{N}]{4,}/gu) ?? []
  return [...new Set(words.filter((w) => !STOP.has(w)))]
}

// emphasize marks words starting with a query term ("kündigung" → "Kündigungsfrist").
function emphasize(text: string, terms: string[]): ReactNode {
  if (terms.length === 0) return text
  const esc = terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  const re = new RegExp(`(?<![\\p{L}\\p{N}])((?:${esc.join('|')})[\\p{L}\\p{N}]*)`, 'giu')
  return text.split(re).map((part, i) => (i % 2 === 1 ? <mark key={i} className="term">{part}</mark> : <Fragment key={i}>{part}</Fragment>))
}

// Renders paragraphs with **bold**, *italic*, "- " list lines and [n] citation markers.
function renderAnswer(text: string, cite: (n: number) => void, streaming: boolean): ReactNode {
  const paras = text.split(/\n\s*\n+/)
  const inline = (s: string) => s.split(/(\*\*[^*]+\*\*|\*[^*\s][^*]*\*|\[\d+\])/g).map((part, i) => {
    const c = part.match(/^\[(\d+)\]$/)
    if (c) {
      const n = Number(c[1])
      return <button key={i} type="button" className="cite" onClick={() => cite(n)} aria-label={t('ask.showSource', { n })}>{n}</button>
    }
    if (part.startsWith('**') && part.endsWith('**') && part.length > 4) return <strong key={i}>{part.slice(2, -2)}</strong>
    if (part.startsWith('*') && part.endsWith('*') && part.length > 2) return <em key={i}>{part.slice(1, -1)}</em>
    return <Fragment key={i}>{part}</Fragment>
  })
  return paras.map((p, pi) => {
    const caret = streaming && pi === paras.length - 1 ? <span className="caret" aria-hidden="true" /> : null
    const lines = p.split('\n')
    if (lines.length >= 2 && lines.every((l) => l.trim().startsWith('|')) && /^\s*\|?\s*:?-{2,}/.test(lines[1])) {
      const cells = (l: string) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim())
      return (
        <div key={pi} className="table-wrap answer-table">
          <table>
            <thead><tr>{cells(lines[0]).map((c, ci) => <th key={ci}>{inline(c)}</th>)}</tr></thead>
            <tbody>{lines.slice(2).map((l, li) => <tr key={li}>{cells(l).map((c, ci) => <td key={ci}>{inline(c)}</td>)}</tr>)}</tbody>
          </table>
        </div>
      )
    }
    if (lines.every((l) => /^\s*([-*]|\d+\.)\s+/.test(l))) {
      return (
        <ul key={pi}>
          {lines.map((l, li) => <li key={li}>{inline(l.replace(/^\s*([-*]|\d+\.)\s+/, ''))}{li === lines.length - 1 && caret}</li>)}
        </ul>
      )
    }
    return <p key={pi}>{inline(p)}{caret}</p>
  })
}

function readNum(key: string, fallback: number): number {
  try {
    const v = Number(localStorage.getItem(`personalrag.${key}`))
    return Number.isFinite(v) && v >= 320 ? v : fallback
  } catch {
    return fallback
  }
}

function writeNum(key: string, value: number) {
  try {
    localStorage.setItem(`personalrag.${key}`, String(value))
  } catch {
    // ignore
  }
}

// Per-viewer UI preferences; storage may be unavailable, so never rely on it.
type PanelView = 'document' | 'text' | 'excerpt'

function readPref(key: string, fallback: boolean): boolean {
  try {
    const v = localStorage.getItem(`personalrag.${key}`)
    return v === null ? fallback : v === '1'
  } catch {
    return fallback
  }
}

function writePref(key: string, value: boolean) {
  try {
    localStorage.setItem(`personalrag.${key}`, value ? '1' : '0')
  } catch {
    // ignore
  }
}
