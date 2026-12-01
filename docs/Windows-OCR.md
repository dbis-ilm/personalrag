# OCR on Windows

Assessment of what it takes to read scanned PDFs on Windows, as of 2026-11-29.

**Status 2026-12-01:** the PowerShell variant is written (`internal/ocr/winocr.ps1`, `winocr.go`, `ocr_windows.go`); steps 2 and 3 of the plan are done, the rest needs a Windows machine. It runs on the GitHub Windows runner (`windows-latest`): `TestPDF` reads the demo scan and finds the German terms there. Not yet tried on a desktop with a German display language, with only English installed or with restricted PowerShell. Differences from the plan: the shared loop moved into the platform files (`recognize` returns all pages of a document); the script writes its JSON to a file, not to stdout, so the console encoding does not matter; `Available()` runs the script once with `-Probe` and is false when PowerShell or the recognition language is missing, `ocr.Status()` says why and appears in the diagnostics.

## Where we are

On macOS a scanned PDF (no text layer) is read with Apple Vision. On Windows (and Linux) such a document is flagged "needs OCR" and not indexed, so its text cannot be searched, answered from or read by an agent.

The OCR code in `internal/ocr` is split so that a system only has to supply two functions:

| Function | Task |
|---|---|
| `pageCount(path)` | Number of pages of a PDF |
| `recognizePage(path, page)` | The recognised lines of one page as `Line{Text, X, Y, H}`, in reading order; `Y` and `H` are fractions of the page height, from the top |

Everything else is shared by all systems in `ocr.go`: grouping lines into paragraphs, joining hyphenated line ends, the cache per file content (SHA-256), the page limit (`MaxPages` = 500) and cancellation. On macOS the two functions are about 150 lines of Objective-C (`ocr_darwin.m`, `ocr_darwin.go`). On other systems `ocr_other.go` returns `ErrUnavailable`.

## What Windows offers

Windows has both parts built in, without a download:

- **`Windows.Data.Pdf`** renders PDF pages to images.
- **`Windows.Media.Ocr`** recognises text in an image and returns lines with their bounding boxes.

Both are WinRT interfaces. This is general knowledge and has not been checked in this repository or on a Windows machine yet.

## Options

| Option | Effort | Catch |
|---|---|---|
| **PowerShell helper**: an embedded script calls the two WinRT interfaces and prints JSON | 1 to 2 days | Needs Windows PowerShell 5.1, which ships with Windows 10 and 11 (not PowerShell 7). On managed machines with restricted PowerShell (Constrained Language Mode, AppLocker) it can fail. One process start per document, about a second |
| **WinRT from Go** with a binding library | 3 to 4 days | Robust and no script, but a large dependency and asynchronous calls are fiddly |
| **Bundle Tesseract** | 2 to 3 days, plus 40 to 60 MB | Own language data, recognition worse than Vision and Windows OCR; it would also cover Linux |

## Risks

- **Language packs.** Windows OCR recognises only languages whose OCR capability is installed. A German Windows normally has German, an English one does not without installing it. The app must list the available recognition languages and say clearly what is missing ("install the German language pack") instead of silently reading German text badly. This is the part that needs the most care.
- **Testing.** The recognition itself runs only on Windows. The code can be written to compile from macOS, and the grouping and parsing can be tested there. Real runs with the scanned minutes (protocol 47 of the demo collection `protokolle`) need a Windows machine. Whether the GitHub Windows runners have an OCR language installed is not known.
- **Coordinates.** Windows returns pixels, the shared code expects fractions of the page height. This is a conversion, but errors show only on real scans (rotated pages, columns).
- **Cost per document.** One process per document, not per page, so the shared loop in `PDF` would need a document-level call on Windows, or the helper keeps running between pages.

## Recommendation

Start with the PowerShell helper: one call per document, with a check of the recognition languages. It is the quickest to finish and uses what is already on the machine. If PowerShell is unavailable the document stays "needs OCR" as today, so nothing gets worse. First check on a managed Windows machine whether it runs there; if not, switch to WinRT from Go.

## Plan

1. Look at what the Windows machine has: Windows version, display language, recognition languages (`OcrEngine.AvailableRecognizerLanguages`).
2. Write the helper script and `ocr_windows.go`; shared code and `ocr_other.go` (now only for Linux) stay as they are, except for the document-level call.
3. Tests that run everywhere: parsing the helper's JSON, the conversion of pixel boxes to fractions, the missing-language message. A test with a real scan, skipped unless on Windows with a German or English OCR language.
4. Run the demo scan (`protokoll-47.pdf`) and the participant case on Windows; record the time per page.
5. Change the "needs OCR" message and the README (formats section, status) for Windows.

## Open questions

- Does the Windows machine used for testing have German as display language and the German OCR capability?
- Should the app offer to install a missing language pack, or only name it?
- Is an unrestricted PowerShell a safe assumption for the users, or is the Go variant needed from the start?
