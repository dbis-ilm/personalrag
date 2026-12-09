import { useEffect, useRef, useState } from 'react'
import { FolderInfo } from '../../bindings/github.com/dbis-ilm/personalrag'
import { fmtDate, t } from '../i18n'

type Choice = 'all' | 'date' | `m${number}`

const isoDay = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10)

// PeriodDialog lets the user limit a mail folder to recent messages. It is
// open while info is set; since is the current limit (unix seconds, 0 = all).
export default function PeriodDialog({ info, since, confirmLabel, onConfirm, onCancel }: {
  info: FolderInfo | null; since: number; confirmLabel: string; onConfirm: (since: number) => void; onCancel: () => void
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const [choice, setChoice] = useState<Choice>('all')
  const [date, setDate] = useState('')

  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (info && !d.open) {
      setChoice(since > 0 ? 'date' : 'all')
      setDate(since > 0 ? isoDay(new Date(since * 1000)) : '')
      d.showModal()
    } else if (!info && d.open) d.close()
  }, [info, since])

  const resolve = (): number | null => {
    if (choice === 'all') return 0
    if (choice === 'date') return date ? Math.floor(new Date(`${date}T00:00:00`).getTime() / 1000) : null
    const d = new Date()
    d.setMonth(d.getMonth() - Number(choice.slice(1)))
    return Math.floor(d.getTime() / 1000)
  }
  const result = resolve()

  const total = info?.mails ?? 0
  const options: { id: Choice; label: string; count?: number }[] = [
    { id: 'all', label: t('period.all'), count: total },
    // A period that holds every mail anyway would only repeat "all".
    ...(info?.periods ?? []).filter((p) => p.count < total).map((p) => ({
      id: `m${p.months}` as Choice, label: t('period.months', { count: p.months }), count: p.count,
    })),
    { id: 'date', label: t('period.since') },
  ]

  return (
    <dialog ref={ref} className="about" onClose={() => info && onCancel()} aria-labelledby="period-title">
      <form method="dialog" className="period-body" onSubmit={(e) => { e.preventDefault(); if (result !== null) onConfirm(result) }}>
        <h1 id="period-title">{t('period.title')}</h1>
        <p className="lead">{t('period.lead', { count: total, oldest: fmtDate((info?.oldest ?? 0) * 1000) })}</p>
        <div role="radiogroup" aria-labelledby="period-title" className="period-options">
          {options.map((o) => (
            <label key={o.id} className="period-option">
              <input type="radio" name="period" checked={choice === o.id} onChange={() => setChoice(o.id)} />
              <span>{o.label}</span>
              {o.id === 'date' && (
                <input type="date" className="input" value={date} disabled={choice !== 'date'} aria-label={t('period.since')}
                  min={info?.oldest ? isoDay(new Date(info.oldest * 1000)) : undefined} max={isoDay(new Date())}
                  onChange={(e) => setDate(e.target.value)} />
              )}
              {o.count !== undefined && <span className="muted period-count">{t('period.mails', { count: o.count })}</span>}
            </label>
          ))}
        </div>
        <div className="period-actions">
          <button type="button" className="btn" onClick={onCancel}>{t('common.cancel')}</button>
          <button type="submit" className="btn btn-primary" disabled={result === null} autoFocus>{confirmLabel}</button>
        </div>
      </form>
    </dialog>
  )
}
