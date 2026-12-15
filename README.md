# PersonalRAG

[![CI](https://github.com/dbis-ilm/personalrag/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dbis-ilm/personalrag/actions/workflows/ci.yml)
[![Coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fdbis-ilm%2Fpersonalrag%2Fbadges%2Fcoverage.json)](https://github.com/dbis-ilm/personalrag/actions/workflows/ci.yml)

PersonalRAG is a desktop app for macOS and Windows that answers questions about your own documents and shows where each answer comes from. It indexes local folders, keeps the index up to date, and answers with citations that open the exact passage. You can use it in three ways: **search** the documents, get a cited **answer**, or hand a bigger task to an **agent** (see [Three ways to ask](#three-ways-to-ask)). By default everything runs on your machine with [Ollama](https://ollama.com); your documents only leave it if you explicitly choose a model on another server.

**How it differs from a general agent or chat UI.** Agents such as Claude Code or Gemini search your files anew in every session and send what they read to the cloud; chat interfaces such as Open WebUI work on documents you upload. PersonalRAG keeps a lasting index of your folders, updated as files change, reads difficult layouts, scans and spreadsheets well, and backs every answer with the page it comes from, all locally if you wish. It does not replace such agents: through its MCP server they can search the same index (see [Using PersonalRAG with agents](#using-personalrag-with-agents)).

It is built with [Wails v3](https://v3.wails.io) (Go backend, React/TypeScript UI) on top of the [askyourdocs](https://github.com/dbis-ilm/askyourdocs) RAG library.

> **Status: early development.** The app works on macOS (Apple Silicon) for daily use. It has been tested on Windows 10/11 (x64) desktops, and it builds and passes its tests on Windows and Ubuntu 24.04 in CI; it has not been tested on a Linux desktop yet, so Linux (Ubuntu with GNOME) is experimental. Releases come as unsigned packages for macOS, Windows and Linux on the [releases page](https://github.com/dbis-ilm/personalrag/releases); the systems warn on first start. You can also build it from source (see below).

## Features

- **Folders as collections.** Add a folder (dialog or drag and drop) and it becomes a collection. A file system watcher (FSEvents on macOS, fsnotify on Windows and Linux) picks up new, changed and deleted files within a few seconds; a full scan on start, every 15 minutes and on demand catches anything it missed. Unchanged files are skipped by size, modification time and content hash.
- **Formats:** PDF, Word (.docx), PowerPoint (.pptx, with speaker notes; cited by slide), Excel (.xlsx, .xlsm) and OpenDocument spreadsheets (.ods), OpenDocument text (.odt), Markdown, plain text, HTML and e-mail (.eml; attachments are not read). A spreadsheet is indexed table by table with the column names in front of every passage, one sheet counts as one page, and hidden sheets, rows and columns are left out; formulas are not calculated, the stored values are read. Scanned PDFs without a text layer are read with the system's text recognition: on macOS Apple Vision (German and English, offline), on Windows 10/11 the built-in Windows OCR through Windows PowerShell 5.1 (it needs a recognition language, German first; the diagnostics name what is missing; tested on the GitHub Windows runner, not yet on a real desktop); the result is cached per file content, so agents reading the document reuse it. The first recognition after installing or updating the app takes about 25 s while macOS prepares Vision for the new binary, then about 0.1 s per page. On Windows and Linux such scans are flagged as needing OCR instead of being indexed empty, for now.
- **Hybrid search:** vector search (sqlite-vec) and full-text search (SQLite FTS5) merged with Reciprocal Rank Fusion. Search works without an answer model (mode **Search only**). With an answer model set, the model also names other words of the same meaning for the full-text search, so a question that says "Firmenwagen" finds the passages that say "Dienstwagen"; if the model is slow or fails, the plain search runs.
- **Cited answers (mode Answer):** the top passages are reranked by the model, the answer streams in with `[n]` citations, and each citation opens the document itself next to the answer with the passage highlighted in place: PDFs as their real pages, Word files as pages, slides, spreadsheets as tables, Markdown, HTML and OpenDocument rendered, text as is. The excerpt stored with the answer stays one click away. A confidence rating says how well the sources matched.
- **Conversations:** follow-up questions are rewritten into standalone questions before searching. Conversations are stored locally with a snapshot of the cited passages, so they reopen exactly as answered.
- **Local by default:** Ollama on this machine for embeddings and answers. Alternatively an OpenAI-compatible server such as [GPUStack](https://github.com/gpustack/gpustack), LM Studio or llama.cpp, by URL and API key. A server that is not on this machine requires your explicit consent before any excerpt is sent to it.
- **Agent mode:** for tasks over many documents ("list every participant and count the sessions", "write exam questions on chapter 3", "check this thesis against the rules"), the agent model plans and calls the document tools itself; each step is shown live and can be stopped. It needs a model with tool calling, chosen under Settings › Models. What it does, how it differs from the answer mode and what it sends where is in [Three ways to ask](#three-ways-to-ask) and [docs/agent-tools.md](docs/agent-tools.md).
- **Agents (MCP):** OpenCode, Claude Desktop, Claude Code, Cursor and other MCP clients can list, read, search, extract from, generate content from and check against rules in the collections you share, read-only. Every call is logged in the app. See [Using PersonalRAG with agents](#using-personalrag-with-agents).
- **English and German:** the UI follows the system language and can be switched in Settings. Answers come in the language of the question, whatever language the documents are in. Texts for agents (MCP) are always English.
- **Desktop behaviour:** runs in the menu bar / notification area, closing the window keeps indexing, one instance per data directory, light and dark mode.

Planned next: MCP over HTTP for the running app, signed installers. See [Roadmap](#roadmap).

## Three ways to ask

The question view has three modes, chosen with the switch in its header (in the German UI **Antwort**, **Nur Suche**, **Agent**). They differ in how much the app does with your documents, what it needs, how long it takes and what can leave your machine.

| | **Search only** (Nur Suche) | **Answer** (Antwort) | **Agent** |
|---|---|---|---|
| **What you get** | The matching passages, with document, pages and a link that opens the passage. No generated text | One answer in your language, written from the best passages, with `[n]` citations and a confidence rating | The result of a task, as a list, table, checked rules or generated text, with every step shown |
| **Typical question** | "Where does it say how long the notice period is?" | "What is the notice period of my lease?" | "List every participant of the twelve sessions and count how often each came", "check this thesis against the rules", "write five exam questions on chapter 3" |
| **How it works** | Vector and full-text search, merged; with an answer model set, the full-text search also looks for synonyms the model names | The same search (with synonyms), then the model rates the top eight passages and writes the answer from the relevant ones | The model plans, then calls the document tools one after the other (list, search, read, extract, generate, check, calculate) and reads their results |
| **Needs** | The embedding model only; an answer model is optional and adds the synonyms | An answer model | An agent model with tool calling (Settings › Models); the answer model reads the documents for `extract`, `generate` and `check` |
| **Documents it uses** | The best matches; "Show more" gives further ones | The top eight passages; "Evaluate all further matches" rates the rest page by page and extends the answer | Every document it decides to list, search, read or extract from, also all documents of a collection |
| **Time** | Instant; about a second more for a new question when an answer model names synonyms | Seconds: 7 to 20 s for a typical question with gemma4:12b in our benchmark | From half a minute to several minutes, depending on the model: 17 to 40 s with glm-5.2, 1.5 to 5 min with qwen3.8:27b |
| **Can leave your machine** | Only the question, to the embedding model, if that runs on another server | Also the passages, to the answer model, if that runs on another server | The task, document lists and what the agent reads, to the agent model if it runs on another server; with "Document text stays on this computer" only results of `extract`, `generate` and `check` |
| **Strength** | Fast, nothing generated that could be wrong, works on modest hardware | One readable answer with sources | Counting, tables, comparing documents, rule checks, creating content over many documents |
| **Limit** | You read and combine the passages yourself | Sees the best passages, not all documents: a question about *every* occurrence needs "Evaluate all further matches" | Slower, needs a stronger model, and can be wrong: check the steps. Numbers it has to count itself vary between runs |

**One document.** "Ask about this document" (in the source panel and in the Sources view) starts a conversation about that one file, in Search only, Answer or Agent. The search is limited to the document; the conversation keeps it, so follow-ups and "Show more" stay with it. In Agent mode, "this document" is the one you asked about: the agent takes the rules from the rest of the collection, so "Rate this document against the rules in the collection" works.

**Which one?**

- You want to *find* something or read the text yourself: **Search only**.
- The answer stands in a few passages: **Answer**.
- The task says "all", "every", "how many", "compare", "check" or "create": **Agent**. For a plain list of every occurrence, "Evaluate all further matches" in the answer mode is often enough.

**Switching.** The switch offers all three. **Search only** is always available. **Answer** needs an answer model and **Agent** an agent model; without one the button is disabled and its tooltip says what is missing. `⌘K` (`Ctrl+K` on Windows) toggles between Answer and Search only. Follow-up questions in the answer mode are rewritten into standalone questions before the search.

**Choosing models.** Search needs `bge-m3`; the answer model (for example `gemma4:12b`) is optional. For the agent mode a model with tool calling works best: in our benchmark glm-5.2 and qwen3.8:27b passed all six agent cases on the personal documents and the lecture notes, gemma4:12b failed two of them (see [docs/benchmarking.md](docs/benchmarking.md), which also lists the use cases and results per model). The agent model can differ from the answer model; with "Document text stays on this computer" you can run the agent on another server and keep the reading local.

## Requirements

To run:

- macOS 13 Ventura or later on Apple Silicon (developed and tested on macOS 27), Windows 10/11 (x64), or Ubuntu 24.04 with GNOME (experimental)
- **Either** [Ollama](https://ollama.com) with an embedding model and, optionally, a chat model:

  ```sh
  ollama pull bge-m3       # embeddings, multilingual, works well for German
  ollama pull gemma4:12b   # answers (optional; without it only the mode Search only works)
  ```

- **or** an OpenAI-compatible server (GPUStack, LM Studio, llama.cpp) with an embedding model and optionally a chat model.

To build:

- Go 1.26 or later
- Node.js 20 or later
- Wails CLI v3.1.0: `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0` (make sure `$(go env GOPATH)/bin` is on your `PATH`)
- Linux: a C compiler and the GTK 4 and WebKitGTK 6.0 development packages (`sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev`); Wails needs cgo there, so Linux builds run on Linux, not cross-compiled
- macOS: Xcode command line tools; Xcode itself when regenerating the icon (`actool` builds the macOS 26 `Assets.car`)

## Build and run

```sh
git clone https://github.com/dbis-ilm/personalrag.git && cd personalrag
wails3 dev       # development mode with hot reload
wails3 build     # native binary in bin/PersonalRAG (bin\PersonalRAG.exe on Windows)
wails3 package   # macOS: bin/PersonalRAG.app with icon
```

On macOS, start the bundle (`open bin/PersonalRAG.app`) to get the Dock icon. On first start a setup assistant checks the model connection, lets you pick the models and asks for the first folder.

### Building for Windows

**On GitHub:** the CI workflow builds natively on `windows-latest` (x64) after running all tests on Windows, and attaches `bin/` as the artifact `personalrag-Windows` to each run for 14 days. Use this for releases and whenever you need proof that it works on Windows.

**On macOS:** the Go code is CGo-free, so Windows can be cross-compiled without Docker:

```sh
wails3 task windows:build ARCH=amd64    # bin/PersonalRAG.exe: x64, GUI subsystem, icon and manifest embedded
wails3 task windows:build ARCH=arm64    # for Windows on ARM, e.g. a Windows 11 VM on Apple Silicon
```

> **Pitfall:** `wails3 build GOOS=windows` does not pass the architecture on and builds for the Mac's own architecture. On Apple Silicon that is an arm64 `.exe`, which does not run on ordinary x64 Windows PCs. Always call the task with `ARCH`.

A cross-build only compiles; the Go tests do not run on Windows. For an installer instead of the bare `.exe`, install NSIS (`brew install makensis`) and run `wails3 task windows:create:nsis:installer ARCH=amd64`; it bundles the WebView2 bootstrapper for Windows 10 (not yet tested). Building regenerates the icons, which rewrites `build/darwin/Assets.car` with different bytes; `git checkout -- build/darwin/Assets.car` restores it.

### Building all platforms with Docker

A self-contained Docker image can build for every target from any host that has Docker – no Go, Node or Wails CLI on the host required:

```sh
wails3 task setup:docker              # build the image once (~1 GB download), same as: docker build -t wails-cross .

docker run --rm -v $(pwd):/app wails-cross darwin arm64     # macOS Apple Silicon
docker run --rm -v $(pwd):/app wails-cross darwin amd64     # macOS Intel
docker run --rm -v $(pwd):/app wails-cross linux amd64      # Linux x64
docker run --rm -v $(pwd):/app wails-cross linux arm64      # Linux ARM
docker run --rm -v $(pwd):/app wails-cross windows amd64    # Windows x64
docker run --rm -v $(pwd):/app wails-cross windows arm64    # Windows ARM
```

Each run produces `bin/PersonalRAG-<os>-<arch>[.exe]`, owned by you, not root. Adding `-v wails-cross-gomod:/go/pkg/mod -v wails-cross-gocache:/root/.cache/go-build` keeps Go modules and the build cache between runs (`build:all` does). The container builds the frontend itself if `frontend/dist` is missing (on a copy, so your `node_modules` stay as they are); `wails3 task build:all` builds the frontend once on the host and then every target.

Limits: Linux links against the image's own GTK/WebKit, so an image on an Apple Silicon host builds `linux arm64` only; for `linux amd64` build and run the image with `--platform linux/amd64`. The macOS result is a bare, unsigned executable, not an `.app`; bundling, signing and notarisation still need a Mac.

## Data, privacy and logs

| What | Where |
| --- | --- |
| Index, conversations (`index.db`), settings (`settings.json`), logs (`logs/`) | macOS: `~/Library/Application Support/PersonalRAG` · Windows: `%APPDATA%\PersonalRAG` |
| API key for an OpenAI-compatible server | macOS Keychain · Windows Credential Manager (never in `settings.json`) |

- PersonalRAG never modifies your documents. The index holds text excerpts of them in plain text, protected like the rest of your user profile.
- The source panel shows only files that are in the index and renders them offline: HTML and Markdown are sanitized, scripts never run, and nothing (images, fonts, styles) is loaded from the web.
- With Ollama, nothing leaves your machine. With a model on another server, questions and excerpts are sent there; the app asks for consent per server and shows the server in the sidebar while it is in use. What is sent depends on the mode; see the table in [Three ways to ask](#three-ways-to-ask).
- The log rotates at 5 MB and keeps three older files. Questions and document text are logged only at level `debug`. Crashes are written to `logs/crash*.log` and reported on the next start.
- Settings › Diagnostics shows a diagnostic report (versions, settings, index statistics, last log lines, home directory replaced by `~`) before you copy it into a bug report.

Environment variables:

| Variable | Effect |
| --- | --- |
| `PERSONALRAG_DATA` | Use another data directory, e.g. for testing. Each data directory has its own single-instance lock. |
| `PERSONALRAG_LOG_LEVEL` | `debug`, `info`, `warn` or `error`; overrides the setting. |
| `PERSONALRAG_LANG` | `de` or `en`; used instead of the system language when Settings say “Same as system”. |

## Using PersonalRAG with agents

An MCP client starts the app binary with `--mcp` and talks to it over stdio; the app window does not need to be open. Agents see only the collections you share under **Agents** in the app, and every tool call appears in the access log there. The same screen shows ready-made configuration for each client with the right path to the binary.

OpenCode (`opencode.json` in a project or `~/.config/opencode/opencode.json`):

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "personalrag": {
      "type": "local",
      "command": ["/Applications/PersonalRAG.app/Contents/MacOS/PersonalRAG", "--mcp"],
      "enabled": true
    }
  }
}
```

Claude Code: `claude mcp add personalrag -- /Applications/PersonalRAG.app/Contents/MacOS/PersonalRAG --mcp`

| Tool | Purpose |
| --- | --- |
| `list_collections` | Shared collections and their document counts |
| `list_documents` | Every document of the shared collections, filterable by collection, folder, format and date, paged. Includes documents that could not be read (e.g. scans needing OCR), so an evaluation can report what it did not cover |
| `read_document` | Full text of one document, paged by characters, with `[Page n]` page markers; optionally only some pages (`pages: "1-2"`) |
| `search_documents` | Hybrid search; returns the most relevant passages, not all matches |
| `extract` | Applies an instruction to a document with *your* model (e.g. "list the names under Anwesend") and returns only the result. `pages` limits it to where the information is, `stop_after_match` ends at the first part with a match. Results are cached per document version, model and instruction |
| `generate` | Creates content from a document with *your* model (exam questions, a summary, an explanation): grounded in the text, with page references, own additions marked "Ergänzung:". `pages` limits it to a chapter. Results are cached |
| `query_document` | Answers a question about one document with *your* model, grounded in its text, with page references. A document that fits the model is read whole; a longer one is answered from its best passages, listed as sources. `pages` limits it to a chapter |
| `check` | Checks a document against the rules of another (a thesis against examination regulations): your model lists the rules and finds the values in the document, the rule is then evaluated in code and reported per rule as met, violated or cannot tell, with reason and page. Rules about style, language or structure are judged by your model and count only with a quote that is in the document; anything else is reported as cannot tell. Results are cached |

Parameters, results and the `calc` tool (Starlark scripts that call these tools) are described in [docs/agent-tools.md](docs/agent-tools.md). How models are measured on the demo collections, the use cases and the results per model are in [docs/benchmarking.md](docs/benchmarking.md).

Search answers questions; it does not cover every document. For evaluations over a whole collection, such as listing all participants of all meetings and counting how often each attended, let the agent call `list_documents`, then `extract` (or `read_document`) for each document, and count with code. The server tells the client this in its instructions. `extract` is the slow part, since your model reads the whole document: say in the prompt where the information is (e.g. "on the first page"), so the agent passes `pages`. On real meeting minutes this cut a call from about 43 s to 8 s; a repeated call returns from the cache at once. Each call's duration is shown in the access log. With `extract`, `generate` and `check`, the document text stays with your model and only the result reaches the agent; with `read_document`, the agent's model sees the text. If the agent runs on a cloud model, that text goes to its provider. Paths are given from the collection folder on (`Protokolle/2026/sitzung-04.pdf`), so the folders above it stay private.

## How it works

```
Folder ──► extract (PDF, .docx, .pptx, .xlsx, .odt, Markdown, text, HTML, .eml) ──► chunk ──► embed ──► SQLite
                                                                                             ├─ chunks
                                                                                             ├─ FTS5 full-text index
                                                                                             └─ sqlite-vec vectors

Search only:  Question ──► vector + full-text search ──► RRF ──► matching passages

Answer:       Question ──► (follow-up: rewrite as standalone) ──► vector + full-text search ──► RRF
              ──► sources shown at once ──► rerank ──► streamed answer with [n] citations

Agent:        Task ──► agent model plans ──► tool call ──► result ──► tool call ──► … ──► final answer
              (list_documents, search_documents, read_document, extract, generate, query_document, check, calc;
               each call is a step in the chat; extract, generate and check read with the answer model)
```

Indexing runs on one background worker so it never competes with itself for the embedding model; dropped files go to the front of the queue. Extraction, chunking, reranking, prompt-injection hardening and the model providers come from askyourdocs. The SQLite index is CGo-free (`modernc.org/sqlite` with its bundled sqlite-vec) and implements `askyourdocs.VectorStore`.

## Project layout

| Path | Contents |
| --- | --- |
| `main.go` | Window, tray, file drop, single instance, logging setup |
| `appservice.go` | API bound to the UI: lifecycle of index, indexer and engine; collections, search, answers, conversations, diagnostics |
| `connections.go` | Model providers (Ollama, OpenAI-compatible), model selection with consent for remote servers, exclusion patterns |
| `internal/agent` | MCP server and its tools (official Go SDK), sharing checks, access log |
| `internal/store` | SQLite index with FTS5 and sqlite-vec |
| `internal/ingest` | Text extraction per format and the `IngestSource` for local files |
| `internal/indexer` | Folder sync, priority queue, single worker |
| `internal/rag` | Hybrid search, reranking, streamed answers; embedded prompts; Ollama and OpenAI-compatible API clients |
| `internal/history` | Stored conversations |
| `internal/migrate` | Versioned schema migrations per component, with a backup before migrating |
| `internal/config` | Settings, data directory, single-instance ID |
| `internal/secrets` | API keys in the system keychain |
| `internal/logging` | Rotating log, runtime log level, crash file |
| `internal/paths` | Path comparison by platform rules (case-insensitive on Windows) |
| `frontend/src` | React UI: ask, sources, agents, settings and setup assistant |
| `build/` | Platform files generated by Wails; icon sources in `build/icon-src` |

Generic parts (the SQLite store, Markdown and text extraction, the queue priority) are meant to move into askyourdocs once they have settled.

## Development

```sh
go test ./...                                    # offline, with a fake embedder
PERSONALRAG_OLLAMA=1 go test ./... -run Ollama   # end to end against a local Ollama
```

The end-to-end tests use `PERSONALRAG_EMBED` (default `bge-m3`) and `PERSONALRAG_LLM` (default `gemma4:12b`). `testdata/prototype-b0695f2.db` is a database from the first commit; `TestUpgradeFromPrototype` checks that schema migrations keep its contents.

After changing exported methods or types of the bound services, regenerate the TypeScript bindings with `wails3 generate bindings -ts` (`wails3 build` does this as well).

CI (`.github/workflows/ci.yml`) runs on macOS, Windows and Ubuntu 24.04: frontend type check and build, `go vet`, Go tests (with the race detector on macOS and Linux) and `wails3 build`.

To change the icon, edit the SVGs in `build/icon-src`, render `build/appicon.png` from `appicon.svg` (1024 × 1024) and run `wails3 generate icons` as in `build/Taskfile.yml` (`common:generate:icons`).

## Roadmap

1. **Foundation and Windows:** ~~run and test on Windows hardware~~ (done); CI on both platforms.
2. **Index and answer quality:** ~~file system watcher~~ (done), cloud placeholders (iCloud, OneDrive), evaluation on a real corpus, OCR (~~macOS~~ done, Windows done, desktop test to follow), more formats (.eml, .csv), filters by file type and date.
3. **MCP for agents:** stdio server with read-only tools, per-collection sharing and access log are done; next: Streamable HTTP for the running app with token and origin checks.
4. **Distribution:** signed and notarised macOS package, Windows installer, update notice, autostart, quick-ask window.

## Security

Please report vulnerabilities privately, not as public issues; see [SECURITY.md](SECURITY.md).

## License

Copyright 2026 Kai-Uwe Sattler. Licensed under the [Apache License, Version 2.0](LICENSE); see also [NOTICE](NOTICE).
