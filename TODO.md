# TODO

Open work on PersonalRAG, in order of priority. Done items are removed; the history is in the pull requests.

Rule of thumb for now: finish and check what exists before adding more. Several features are proven only with a fake model, in Node or by one benchmark run; new agent tools and new benchmark cases wait until counting (5) and repeated runs (7) are in place.

## 1. Finish "Ask about this document" (merged in PR #39)

- [ ] Try the button in the running app (`wails3 build`): sources preview and Sources view, follow-ups and "show more" stay in the document, also when the conversation is opened from the history.
- [ ] Run the new demo cases (`skript-2pl-seite-dokument`, `pruefung-quellen-dokument`, `pruefung-regeln-dokument`) with gemma4:12b and glm-5.2.
- [ ] Later: the UI asks in answer mode over the one document (retrieval, numbered sources); it does not use `query_document`'s whole-document path. For a long document: whether a map over all parts is needed for questions that span it.

## 2. One check round in the running app

Several UI fixes are proven only in tests; check them together, on macOS first, and take the README screenshots on the way.

- [ ] Scanned PDFs no longer show blank pages in the source panel (the pdf.js `wasmUrl` fix is only proven in Node; if pages stay blank, suspect many large canvases in WKWebView).
- [ ] The "Text" view in the source panel and the Sources view works for OCR files, Excel and Office files. Maybe switch to "Text" automatically for documents read by OCR.
- [ ] Sources view: stacked row buttons and the narrower format column at small window widths.
- [ ] The demo and the setup wizard on all three systems (screenshots for the README).

## 3. Releases

- [ ] Windows installer signing (postponed). macOS is signed and notarised locally with the release script (PR #41); Windows and Linux packages stay unsigned for now, so Windows warns on install.
- [ ] Automatic updates (Sparkle / WinSparkle) once the packages are signed. The manual update check in the About box exists (PR #44): it asks GitHub for the latest release and links to the download.

## 4. More file formats

The biggest gain for everyday use. Today: PDF, Word (`.docx`), PowerPoint (`.pptx`), Excel and OpenDocument spreadsheets (`.xlsx`, `.ods`), OpenDocument text (`.odt`), Markdown, text, HTML. Without more formats, documents have to be converted first.

- [ ] E-mail: `.eml` works (subject, headers, body, attachment names; attachments are not read). Left: mbox exports, then `.msg`.
- [ ] CSV/TSV, together with spreadsheets phase 2 (concept in `docs/spreadsheets.md`): explicit Excel tables (`xl/tables`) as column names, "sheet" instead of "page" in page references, a `read_sheet` tool for exact cell ranges.
- [ ] Images (photos of receipts, screenshots) through the existing OCR.
- [ ] Later: OpenDocument presentations (`.odp`), old Office formats (`.doc`, `.xls`, `.ppt`), RTF.

## 5. Count in code, not in the model

A correctness problem of `check`: pages, sources, words are read by the model and vary between runs. In `pruefung-regeln` the page count of the Word thesis was 79, 81, 82 or 85 (a Word file has no pages in the index; the demo thesis shows its length only in the table of contents, and "without appendix and lists" needs the model to see where the text ends), so the case fails on "81" although the violation is found.

- [ ] Count where the index knows the number (page count of a PDF, word count, entries of a list) and hand it to `check` as a fact instead of asking the model.
- [ ] Check whether a PDF thesis, where the model sees `[Page n]` markers, gets it right (needs a PDF with real pages; the demo has none).
- [ ] Make the agent count with `calc` reliably (it still counts in its head sometimes).

## 6. Store agent steps with the turn

- [ ] After a restart only the answer is left, not how it came about; store the steps with the turn (column or JSON) and show them when a conversation is reopened.

## 7. Measure with repeated runs

All benchmark conclusions so far rest on one run per cell, so differences and variance cannot be told apart. See [docs/benchmarking.md](docs/benchmarking.md).

- [ ] A way to run each case N times (flag or `run-bench.sh`) that reports pass rate and spread; `TestCheckBench` too.
- [ ] Run with it: the spreadsheet cases (`tabellen-*`, none run yet), `unterlagen` and `skript-*` with several agent models, `TestCheckBench` ("Gliederung" and "Kurzfassung" often end as "cannot tell").
- [ ] Script tools against `main`: one run per cell (2026-11-28/29, PR #22) shows no difference in correctness (glm-5.2 and qwen3.6:27b get 29/29 on `protokolle-teilnahme` on both; qwen 10:44 → 7:25 min, glm-5.2 2:59 → 2:34 min; `pruefung-regeln` flips between versions because of the "81 pages" variance). Missing: gemma4:12b as agent model on both versions (the README says it miscounted), `angebote-dienstwagen-agent` on the branch (on `main`: glm-5.2 2:33 min and gemma4:12b 4:03 min pass with 40 parallel `extract` calls, qwen3.6:27b calls one per round and hits the 30 minute limit; `agentMaxTurns` = 60 only matters for models that do not call tools in parallel). The changed `check` prompt did not make either agent report "Quellcode als Archiv" as violated (qwen3.8:27b "unklar", gemma4:12b "nicht prüfbar"), but those answers came from the agent, not from `check` (PR #24).
- [ ] Add an agent case that separates qwen3.8:27b from glm-5.2.

## 8. `check`: rules from a search

Qualitative rules are judged by the local model with a verified quote; one run each with gemma4:12b and glm-5.2 reports no wrongly violated rule. Do this after 5 and 7.

- [ ] Take rules from a search (`reference_query` + `reference_collection_id`) instead of one document.
- [ ] Let the agent call `check` for every rule document (it called it once in `pruefung-regeln`).

## 9. Frontend tests

The UI has about 3,900 lines and two test files (`questionHistory`, `share`).

- [ ] Tests with mocked bindings for the core flows: asking with and without a document scope, the source panel, opening a conversation from the history.

## 10. Windows OCR on a real machine

`internal/ocr/winocr.ps1` (Windows.Data.Pdf and Windows.Media.Ocr through Windows PowerShell 5.1, one process per document) reads the demo scan on the CI runner (`TestPDF` passes there).

- [ ] On a German Windows desktop: the demo scan `protokoll-47.pdf` and the case `protokolle-teilnahme`, time per page, the diagnostics line "Text recognition (OCR)"; a machine with only English installed and one with restricted PowerShell.
- [ ] Then: Linux (Tesseract?) and whether the app should offer to install the language pack.

## 11. Reuse results

- [ ] Export agent tables (attendance counts, rule checks) as CSV or Excel; turn deadlines and dates found in contracts or minutes into a calendar file (`.ics`).
- [ ] Files from scripts: a `calc` script builds CSV or `.ics` and the app hands the file to the UI.

## Later

Agent and tools. The in-app agent and the MCP server offer `list_collections`, `list_documents`, `read_document`, `search_documents`, `extract`, `generate`, `query_document` and `check` (the in-app agent also `calc`: Starlark in `internal/agent/calc.go`, sandboxed, step limit, no files or network, the document tools as functions, a per-run `state` dict, `math`, `time` and the helpers `normalize_name`, `count_by` and `table`).

- [ ] Stream long `generate` results (MCP progress notifications).
- [ ] Quick question from anywhere: a global shortcut opens a small question window (like Spotlight) with answer and sources; the app already runs in the tray.

Benchmark quality:

- [ ] Check `generate` results beyond keywords: exam questions that are good, page references that are right, nothing invented (`skript-pruefungsfragen-optimierung`, `skript-zusammenfassung`, `skript-erklaerung-2pl`, `unterlagen-kuendigungsschreiben` only count terms and pages).
- [ ] Judge open tasks (exam questions, rule checks) beyond keyword checks, e.g. with a model as judge; flag rules wrongly reported as violated.
- [ ] Harder answer-mode cases: the ones so far all pass with gemma4:12b. Questions over several documents, numbers to combine, a scanned invoice in `unterlagen`.
- [ ] Check how well models follow the collection notes.
- [ ] `tabellen` demo: a wide table (over 200 characters of column names) and a table without a header row.

Text extraction and search:

- [ ] OCR: `Group` now splits at list markers, after lines ending in a colon and after short lines (cache version 2, unit-tested). Check on the scanned participant list of `protokolle-teilnahme` that names stay apart and normal paragraphs are not cut.
- [ ] askyourdocs: page-level column detection is in (PR #33: gutter over many lines; only when the columns do not share baselines); check it on real two-column articles. Open: equal-length lists side by side are taken for a table.
- [ ] Search with other words: the model names synonyms for the keyword search (first page of "Firmenwagen" 4 of 9 offers right before, 8 of 9 now). Open: "Wer bekommt ein Auto von der Firma?" stays at 2 of 8 (the model names only general words), a long question gets noise words, and the vector search is weak for single words against long passages; a model that rates the first 20 hits instead of 8 could help.

## Ideas

- [ ] Expert mode: own `.prompt` files in `<data>/prompts` replace the built-in ones, shown in diagnostics, falling back on schema errors.
- [ ] A separate "reading model" for `extract`, independent of the answer model.
