import { Source } from '../bindings/github.com/dbis-ilm/personalrag'
import { t } from './i18n'

// The backend sends page numbers (Source.pages) and the section or format
// (Source.location) separately; the label is written in the UI language.
// Sources stored before that say "Seite 3 · …" / "Seiten 3-4" in location;
// their pages are recovered from that label.
const LEGACY_PAGES = /^Seiten? (\d+(?:-\d+)?)(?: · )?/

type Located = Pick<Source, 'file' | 'location'> & { pages?: string }

// sourceLocation is "Page 3 · Section" (or "Slide 3" for PowerPoint).
export function sourceLocation(s: Located): string {
  const pages = sourcePages(s)
  const rest = s.pages ? s.location : s.location.replace(LEGACY_PAGES, '')
  const range = pages.includes('-')
  const label = !pages ? ''
    : /\.pptx$/i.test(s.file) ? t(range ? 'ask.slides' : 'ask.slide', { p: pages })
      : t(range ? 'ask.pages' : 'ask.page', { p: pages })
  return [label, rest].filter(Boolean).join(' · ')
}

// sourcePages is "3" or "3-4", or "" for formats without pages.
export function sourcePages(s: Located): string {
  return s.pages || (s.location.match(LEGACY_PAGES)?.[1] ?? '')
}

// hasTextView: the panel can show the extracted text of every format whose
// file is not already plain text (scans read by OCR, spreadsheets, slides).
export function hasTextView(file: string): boolean {
  return !/\.(txt|md|markdown)$/i.test(file)
}
