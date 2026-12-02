# TODO

Open work on PersonalRAG, roughly by priority. Done items are removed; the history is in the pull requests.

## Agent tools

The in-app agent and the MCP server offer `list_collections`, `list_documents`, `read_document`, `search_documents`, `extract`, `generate`, `query_document` and `check` (the in-app agent also `calc`). `extract` runs the local answer model with a
prompt that forbids inventing anything. Rules without a number or a required item are the part that is not covered well; the demo benchmark (`demo/cases.yaml`) shows it.

- [ ] **`check`: rule search and more runs.** Qualitative rules are judged by the local model with a verified quote (`TestCheckBench` runs `check` directly on the demo thesis; one run each with gemma4:12b and glm-5.2 report no wrongly violated rule, but "Gliederung" and "Kurzfassung" often end as "cannot tell"). Left: take rules from a search (`reference_query` + `reference_collection_id`) instead of one document, repeated runs, and let the agent call `check` for every rule document (it called it once in `pruefung-regeln`).
- [ ] `query_document` and "Ask about this document": run the new demo cases (`skript-2pl-seite-dokument`, `pruefung-quellen-dokument`, `pruefung-regeln-dokument`) with several models; so far only fake-model tests. Try the button in the running app (`wails3 build`): sources preview and Sources view. The UI asks in answer mode over the one document (retrieval, numbered sources); it does not use `query_document`'s whole-document path. For a long document: whether a map over all parts is needed for questions that span it.
- [ ] Later: stream long `generate` results (MCP progress notifications).
- [ ] Store agent steps with the turn, so they survive a restart.
- [ ] Make the agent count with `calc` reliably (it still counts in its head sometimes).
- [ ] Later (the focus is the answer mode for now): **numbers that have to be counted come from the model.** Pages, sources, words: `check` lets the model read them, and they vary between runs. In `pruefung-regeln` the page count of the Word thesis was 79, 81, 82 or 85 (a Word file has no pages in the index; the demo thesis shows its length only in the table of contents, and "without appendix and lists" needs the model to see where the text ends), so the case fails on "81" although the violation is found. Open: whether a PDF thesis, where the model sees `[Page n]` markers, gets it right (needs a PDF with real pages; the demo has none), repeated `TestCheckBench` runs to see the spread, and counting in code where the index knows the number (page count of a PDF, word count, entries of a list) instead of asking the model.

### Starlark (`calc`)

`calc` is the only place Starlark runs today (`internal/agent/calc.go`): sandboxed, step limit, no files or network, data through `outputs`, the document tools as functions (`list_documents`, `extract`, …), so one script can cover every document instead of one model turn each, a per-run `state` dict, `math`, `time` and the helpers `normalize_name`, `count_by` and `table`.

- [ ] **Benchmark the script tools properly.** One run per cell (2026-11-28/29, see PR #22) shows no difference in correctness between `main` and the script tools: glm-5.2 and qwen3.6:27b get 29/29 on `protokolle-teilnahme` on both (qwen 10:44 → 7:25 min, glm-5.2 2:59 → 2:34 min), and `pruefung-regeln` flips between the versions for the two models (variance: whether the model works out "81 pages"). On `main` the models counted without `calc`. Missing: gemma4:12b as agent model on both versions (the README says it miscounted), the new agent case over the 40 offers (`angebote-dienstwagen-agent`) on the branch (on `main`: glm-5.2 2:33 min and gemma4:12b 4:03 min pass with 40 parallel `extract` calls, qwen3.6:27b calls one per round and hits the 30 minute limit; `agentMaxTurns` = 60 only matters for models that do not call tools in parallel), and repeated runs. The changed `check` prompt did not make either agent report "Quellcode als Archiv" as violated in one run each (qwen3.8:27b "unklar", gemma4:12b "nicht prüfbar"), but those answers came from the agent, not from `check` (PR #24).
- [ ] **Files from scripts.** A script builds CSV or `.ics` and the app hands the file to the UI; covers "Reuse results" under Everyday use.

## Everyday use

What would make the app useful day to day, in order of benefit.

- [ ] **More file formats.** Today: PDF, Word (`.docx`), PowerPoint (`.pptx`), Excel and OpenDocument spreadsheets (`.xlsx`, `.ods`), OpenDocument text (`.odt`), Markdown, text, HTML. Missing above all: e-mail (`.eml`, `.msg`, mbox exports), CSV, images (photos of receipts, screenshots) through the existing OCR, OpenDocument presentations (`.odp`), old Office formats (`.doc`, `.xls`, `.ppt`) and RTF. Without them, documents have to be converted first.
- [ ] Later: **quick question from anywhere.** A global shortcut opens a small question window (like Spotlight) with answer and sources; the app already runs in the tray.
- [ ] **Reuse results.** Export agent tables (attendance counts, rule checks) as CSV or Excel; turn deadlines and dates found in contracts or minutes into a calendar file (`.ics`).
- [ ] **An installable release** for other people: signed packages and an update check (see Releases); a prerequisite once others use the app.

## Benchmark and demo

- [ ] Repeat the new cases (`unterlagen`, `skript-*`) with several agent models; one run each so far, see [docs/benchmarking.md](docs/benchmarking.md). Add an agent case that separates qwen3.8:27b from glm-5.2.
- [ ] Check `generate` results beyond keywords: exam questions that are good, page references that are right, nothing invented. The cases `skript-pruefungsfragen-optimierung`, `skript-zusammenfassung`, `skript-erklaerung-2pl` and `unterlagen-kuendigungsschreiben` only count terms and pages.
- [ ] Judge open tasks (exam questions, rule checks) beyond keyword checks, e.g. with a model as judge; flag rules wrongly reported as violated.
- [ ] Harder answer-mode cases and a scanned document: the answer cases added so far all pass with gemma4:12b, so they only guard against regressions. Questions over several documents, numbers to combine, and a scanned invoice in `unterlagen` (it has no scan).
- [ ] Check the demo and the setup wizard in the running app on all three systems (screenshots for the README).
- [ ] Check how well models follow the collection notes.
- [ ] Run the new spreadsheet cases (`tabellen-*`) with several models; none has been run yet. Add a wide table (over 200 characters of column names) and a table without a header row to the `tabellen` demo.

## Text extraction and search

- [ ] Check in the running app (needs `wails3 build`): scanned PDFs no longer show blank pages in the source panel (the pdf.js `wasmUrl` fix is only proven in Node; if pages stay blank, suspect many large canvases in WKWebView), and the "Text" view in the source panel and the Sources view works for OCR files, Excel and Office files. Maybe switch to "Text" automatically for documents read by OCR.
- [ ] Spreadsheets, phase 2 (concept in `docs/spreadsheets.md`): CSV/TSV, explicit Excel tables (`xl/tables`) as column names, "sheet" instead of "page" in page references, a `read_sheet` tool for exact cell ranges.
- [ ] OCR: keep line breaks in lists; a scanned participant list comes out as one paragraph and names run together.
- [ ] askyourdocs: page-level column detection (gutters over many lines, XY-cut) for two-column articles whose lines sit on different baselines; equal-length lists side by side are taken for a table today.
- [ ] Search with other words: the model names synonyms for the keyword search (first page of "Firmenwagen" 4 of 9 offers right before, 8 of 9 now, see [docs/benchmarking.md](docs/benchmarking.md)). Open: a sentence like "Wer bekommt ein Auto von der Firma?" stays at 2 of 8 (the model names only general words), a long question gets noise words, and the vector search is weak for single words against long passages; a model that rates the first 20 hits instead of 8 could help.
- [ ] **OCR on Windows: try it on a desktop.** `internal/ocr/winocr.ps1` (Windows.Data.Pdf and Windows.Media.Ocr through Windows PowerShell 5.1, one process per document) reads the demo scan on the CI runner (`TestPDF` passes there). Still to do on a real German Windows: the demo scan `protokoll-47.pdf` and the case `protokolle-teilnahme`, time per page, the diagnostics line "Text recognition (OCR)", a machine with only English installed and one with restricted PowerShell. Then: Linux (Tesseract?) and the question whether the app should offer to install the language pack.

## Releases

- [ ] Publish the draft of release `v0.2.0` after trying the packages on each system.
- [ ] Sign and notarise the macOS app (Apple Developer ID); sign the Windows installer.
- [ ] Update check, later automatic updates (Sparkle / WinSparkle) once the packages are signed.
- [ ] Move GitHub Actions to versions running on Node.js 24 (checkout, setup-go, setup-node, artifacts).

## Ideas

- [ ] Expert mode: own `.prompt` files in `<data>/prompts` replace the built-in ones, shown in diagnostics, falling back on schema errors.
- [ ] A separate "reading model" for `extract`, independent of the answer model.
