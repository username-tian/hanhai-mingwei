# Document service

Turns model-written content into finished documents: it lays the content out as
pages, checks the layout in a real browser, and exports PPTX (editable, or one
picture per slide), DOCX and PDF with page screenshots. It also hands out the
two model prompt sets the main service sends to the model.

It is its own npm package with no coupling to the rest of the repository.

- **No model calls.** The main service talks to the model and sends the answer here.
- **Offline at run time.** A page cannot run script, cannot load anything but embedded
  images, and the browser cannot resolve a single host. The service itself opens
  loopback connections only.
- **Nothing is installed or downloaded.** The browser and the fonts have to be on the
  machine or in the image. A missing browser is an error, never a download.

## Layout

```
src/
  index.ts        entry point: environment → HTTP server; SIGTERM / SIGINT → graceful shutdown
  config.ts       environment → configuration, browser lookup
  errors.ts       ServiceError { status, code, message, detail }
  log.ts          one JSON line per event
  design/         page sizes and limits, three themes, the stylesheet
  document/       prompt sets; compose (template path); sanitize (free path);
                  vary (a deck of one list after another, re-laid without a model);
                  JSON recovery, field coercion, text-width estimate
  inpage/         functions serialised into the page: health check, item extraction, pagination
  render/         request validation, the manifest, the render pipeline
  export/         editable PPTX, image PPTX, DOCX, DOCX from a conversation, ZIP
  browser/        the shared browser and its guards; process-tree memory
  server/         job queue, routes, service assembly
test/             vitest suites and fixtures (including the prototype's own model answers)
scripts/          the benchmark, and the check of a built image
Dockerfile        the service, a pinned Chromium and Chinese fonts
```

## Run it on a machine

Needs Node 22.12 or newer and a Chromium-based browser that is already installed:
Chrome, Edge, Chromium, or a Chromium downloaded by Playwright (`ms-playwright` cache).

```sh
npm ci
npm run build
DOCUMENT_SERVICE_TOKEN=<a secret> npm start      # listens on 127.0.0.1:8790
```

The process exits with code 2 when the token is empty, when no browser can be found,
or when a limit in the environment is not a valid number.

| Variable | Default | Meaning |
|---|---|---|
| `DOCUMENT_SERVICE_TOKEN` | none | Bearer token callers must present. The service refuses to start without it. |
| `HOST` | `127.0.0.1` | Address to bind. The container sets `0.0.0.0`. |
| `PORT` | `8790` | `0` picks a free port; the bound port is in the `listening` log line. |
| `MAX_BODY_BYTES` | `67108864` | Largest request body (64 MiB); larger is 413. |
| `MAX_CONCURRENCY` | `2` | Render jobs that run at the same time. |
| `LIGHT_CONCURRENCY` | `4` | Compose, sanitize and DOCX-from-messages jobs at the same time. |
| `MAX_QUEUE` | `16` | Jobs that may wait, counted per class; one more is 429. |
| `JOB_TIMEOUT_MS` | `120000` | Wall-clock limit of one job. |
| `IDLE_STOP_SECONDS` | `60` | The browser is stopped after this much idle time; `0` keeps it. |
| `BROWSER_PATH` | auto-detect | Browser executable. Must be an absolute path to a Chromium-based browser. |
| `CHROMIUM_NO_SANDBOX` | off | `1` adds `--no-sandbox` to the browser. |
| `BROWSER_MAX_JOBS` | `500` | The browser is replaced after this many jobs; `0` never. |
| `TMPDIR` | system temp | Where browser profiles and job files go. |

## Tests, lint, benchmark

```sh
npm test            # builds, then runs every suite; needs a browser on the machine
npm run lint        # eslint
npm run typecheck   # tsc --noEmit
npm run bench       # builds, starts the real service and measures it; --processes lists what held the memory, --parallel=2 sends two renders at once
```

The browser suites fail, with the reason, when no browser is found. They are never
skipped and nothing is installed, so a green run always means the real browser ran.

`sh scripts/check-image.sh` checks a built image: it starts the container with no
network and the limits above, composes and renders through the real entry point,
stops it with `SIGTERM` and reads the exit code, and tries the browser with its
sandbox switched on. `BENCH=1` adds the benchmark inside the container.

## Docker image

```sh
docker build -t document-service:0.1.0 .
docker run --rm -p 127.0.0.1:8790:8790 -e DOCUMENT_SERVICE_TOKEN=<a secret> document-service:0.1.0
```

The image is 1.7 GB: Ubuntu 24.04 with Node 24, one Chromium, the system libraries
that Chromium needs, and the `fonts-noto-cjk` package for the Chinese typefaces the
page styles name (Noto Sans CJK SC, Noto Serif CJK SC). The Chromium is the build
Playwright publishes for the version of `playwright-core` in `package.json`
(`v1.66.0-noble`; bump the two together). It is copied out of Playwright's image,
without the Firefox and WebKit that image also carries.

- Nothing is downloaded once the base images are pulled.
- The build fails if the browser is not where it is expected, and it runs the
  service's own browser lookup as the unprivileged user the service runs as.
- The service and the browser run as one unprivileged user; only `/tmp` is writable.
- The container needs no network: it renders with `--network none`.

```sh
# The service holds the published port on loopback only; the main service reaches it there.
docker run --rm -p 127.0.0.1:8790:8790 \
  --memory=2g --pids-limit=512 --cap-drop=ALL --security-opt=no-new-privileges \
  -e DOCUMENT_SERVICE_TOKEN=<a secret> document-service:0.1.0
```

Building needs three base images (`node:24-bookworm-slim`, `ubuntu:24.04`,
`mcr.microsoft.com/playwright:v1.66.0-noble`) and an npm registry. Where they cannot
be reached, point the build at mirrors; where the build's own containers cannot
resolve names (some WSL and VPN setups), give them the host's network:

```sh
docker build --network=host \
  --build-arg NODE_IMAGE=<mirror>/library/node:24-bookworm-slim \
  --build-arg UBUNTU_IMAGE=<mirror>/library/ubuntu:24.04 \
  --build-arg PLAYWRIGHT_IMAGE=<mirror of mcr.microsoft.com>/playwright:v1.66.0-noble \
  --build-arg NPM_REGISTRY=https://<npm mirror>/ \
  -t document-service:0.1.0 .
```

**Browser sandbox.** Docker's default profile does not let a process create the
namespaces Chromium's sandbox is made of, so the image sets `CHROMIUM_NO_SANDBOX=1`:
a plain `docker run` works. On a host that allows them, run with
`--cap-add=SYS_ADMIN -e CHROMIUM_NO_SANDBOX=0` to get the sandbox back. If it is
switched on where it cannot work, the first render answers `500 BROWSER_START` at
once, and `detail.reason` quotes the browser: `No usable sandbox!`. Either way a
page cannot run script; what the sandbox would add is isolation from a bug in the
browser's own HTML, CSS, image and font parsers.

**SIGTERM** stops the container cleanly: it stops listening, lets running jobs finish
and exits 0. Without a token the container exits with code 2 and says why.

In this repository's Compose deployment the service is the `document-service` of
`docker/docker-compose.yml` (profile `document`), built from this directory and
listening on port 3000 inside the Compose network. `docker/README.md` says how to
switch it on and how the main server is told its address and the token.

## Calling it

Every route but `GET /healthz` requires `Authorization: Bearer <token>`; the token is
compared in constant time and never logged. Bodies are JSON. Errors are always

```json
{ "code": "INVALID_FORMATS", "message": "at least one format is required", "detail": { "allowed": ["pptx", "pptx-images", "docx", "pdf"] } }
```

with a stable `code` and one of these statuses:

| Status | When | Codes |
|---|---|---|
| 400 | The request is not well formed | `INVALID_BODY`, `INVALID_JSON`, `INVALID_HTML`, `INVALID_FORMATS`, `INVALID_DPI`, `INVALID_SCREENSHOT`, `INVALID_VARY`, `INVALID_KIND`, `INVALID_STYLE`, `INVALID_CONTENT`, `INVALID_MESSAGES`, `INVALID_MESSAGE`, `INVALID_TITLE`, `INVALID_TIME`, `EMPTY_MESSAGE`, `REQUEST_ABORTED` |
| 401 | No or wrong token | `UNAUTHORIZED` |
| 404 / 405 | No such route / wrong method | `NOT_FOUND`, `METHOD_NOT_ALLOWED` |
| 413 | Body over `MAX_BODY_BYTES` | `PAYLOAD_TOO_LARGE` |
| 422 | The request is well formed but the content cannot be used | `EMPTY_CONTENT`, `CONTENT_SHAPE`, `CONTENT_UNUSABLE`, `EMPTY_DOCUMENT`, `EMPTY`, `TRUNCATED`, `NESTED_PAGES`, `PAGE_COUNT_MISMATCH`, `TOO_MANY_PAGES`, `TOO_MANY_MESSAGES` |
| 429 | `MAX_QUEUE` jobs of that class are already waiting | `QUEUE_FULL` (with `Retry-After`) |
| 500 | The service failed | `INTERNAL`, `BROWSER_START` |
| 503 | The job did not finish | `JOB_TIMEOUT`, `STEP_TIMEOUT`, `IMAGES_PENDING`, `ABORTED`, `SHUTTING_DOWN` |

The usual flow, all model work done by the caller:

1. `GET /v1/prompt-sets` once: take the system and user message of the set for the
   path and page kind, fill the `{{placeholders}}`, send them to the model.
2. Send the answer to `POST /v1/compose` (template path: the model wrote content) or
   `POST /v1/sanitize` (free path: the model wrote HTML).
3. Send the returned `html` to `POST /v1/render`; read `manifest.json` from the ZIP.
   For a deck the caller wants varied, render with `vary: true`: the service lays
   its lists out differently where it can, without a model, and the manifest's
   `relaid` says which pages.
4. `manifest.health.ok` false, or `warnings` from compose: send the findings back to
   the model for one revision and render again. `detail` of each issue is written for
   that purpose.

### `GET /healthz`

No token. `{"ok": true, "version": "0.1.0", "uptime_seconds": 12}`.

### `GET /stats`

Counters, the queue, the browser and memory, for monitoring.

```
service, version, uptime_seconds, jobs_since_start,
queue:  { waiting, running: { browser, light }, limits: { max_concurrency, light_concurrency, max_queue, timeout_ms },
          jobs: { total, ok, failed, rejected, timed_out } },
browser: { up, jobs, active, startedAt, pid, version, lastError },
memory: { node_rss_bytes, browser_rss_bytes, browser_private_bytes },
limits: { max_body_bytes }
```

The two browser figures are null while the browser is down. `browser_rss_bytes` is the
sum of the working sets of the browser's processes: the browser program is mapped by
every one of them and counted once per process, so on Linux it reads several times
higher than what a memory limit has to cover. `browser_private_bytes` is what the
browser has to itself. For sizing a container, see "Memory and time".

### `GET /v1/prompt-sets`

Four sets, one per input path and page kind: `template-slides`, `template-document`
(the model answers JSON to `/v1/compose`), `free-slides`, `free-document` (the model
answers HTML to `/v1/sanitize`). Each has `messages: [{ role, content }, …]` and
`placeholders`; `design_system` lists the themes, layouts, class names and stylesheet
the free path may use. Every example in a prompt is laid out by a test, so a prompt
never teaches the model to write pages the service then rejects.

### `POST /v1/compose`

The model wrote content; the service lays it out.

```
{ content, kind?: "slides" | "document", style?: { theme, density, fonts, brand?: { primary, accent } },
  layout_hints?: ["chart", …] | { "2": "chart" }, cover?: bool, toc?: bool, header_footer?: bool,
  pages?: number, pages_rule?: "exact" | "about" | "least" | "most",
  orientation?: "landscape" | "portrait" }
```

`content` is the JSON object itself or the string the model answered. A string is read
even when it sits in a ```json fence, has prose around it, or is missing closing
braces (then `warnings` says so). `theme` is `navy`, `dark` or `fresh`; `density` is
`compact`, `normal` or `comfortable`; `fonts` is `sans` or `serif`. `layout_hints`
apply by position (an array) or by 1-based slide number (an object).

`brand` gives the document a primary colour and an accent in place of its theme's own,
each as `#RRGGBB`; the accent may be left out and the theme's own stays. Everything
else the theme says stays too (its background, its text, its cover), and the colour
text takes on each is read off the colour itself, so a document keeps its theme's
light or dark and changes only what is coloured. A colour that is not `#RRGGBB` is
ignored and `warnings` says so. The brand is written on the document
(`data-brand` on its `<html>`), so sanitising the composed HTML again keeps it.

| `kind` | `content` |
|---|---|
| `slides` (default) | `{ theme?, title?, slides: [{ layout?, title, kicker?, lead?, meta?, bullets?, callout?, columns?, table?, chart?, stats?, image?, steps?, layers? }] }` |
| `document` | `{ title, subtitle?, meta?, blocks: [{ type: "h2"…, text?, items?, header?, rows?, caption?, src? }] }` |

A page with no `layout` gets one chosen from what it holds: `bullets`, `two-column`,
`table`, `chart`, `image-text`, `stats`, `process`, `timeline`, `architecture` or
`compare`. `steps` is `[{ label?, title, desc? }]` for a process, or a timeline when
each step has a `label` with its time or phase; `layers` is `[{ name, items }]` for an
architecture; a comparison is a `table` whose first column names what is compared and
whose other columns are the sides. A flow written as points joined by arrows, a
two-column table whose left column names layers and a table that compares sides are
recognised and drawn as the diagram they are, even when the model filed them under
`bullets` or `table`.

A page with more than one page of content is split. The cover, the contents page (for
slides: five or more content pages; for a document: three or more headings) and the
running header and footer are generated; `cover: false`, `toc: false` or
`header_footer: false` turn them off. Slides none of which carries a `title` or
`kicker` get no contents page of their own, because it would list page numbers alone,
and `warnings` says so; `toc: true` or a page the model marked as the contents still
gets one. Text in content is text: markup found in it is shown as text.

The deck is named by its `title`, or by the title of a cover the model wrote as one
(`layout: "cover"`). The name goes on the cover and into the running header above
every page after it. A deck that names itself nowhere gets no cover and no running
header: the heading of a page of content is never taken for the name of the deck.

`pages` is how many pages the whole deck was asked to have, cover included. With it,
no contents page is added of the service's own, because that would make one page more
than was asked for, and a deck that comes out with another number of pages says so in
`warnings`, with the number of content pages to write.

`pages_rule` says how strictly `pages` is meant. `exact` (the default) is a count to
meet page for page; `about` allows a tenth either way and never less than one page
(`10` is 9 to 11); `least` is a floor, and then a contents page may be added of the
service's own since one page more is still enough; `most` is a ceiling. A deck that
misses an `exact`, `about` or `most` count by having too many pages, or an `exact` or
`least` count by having too few, is laid out again at the other density, `compact` or
`comfortable`, where the request named no density of its own; the second layout is
kept only where it comes closer to the count, and `warnings` then says which density
was used. The style the document was finally laid out in comes back as `style`.

`orientation` turns the pages of a document to A4 landscape: `landscape` (also read
as `横向`, `横版`, `横排`, `横放`). `portrait`, or nothing, is the portrait page a
document has by itself. The turn is written on the document
(`data-orientation="landscape"` on its `<html>`), so sanitising the composed HTML
again keeps it, and the render reads it off the document: no render field is
needed. A word that names neither way is a warning and the portrait page. Slides
have no paper to turn: `orientation` is ignored for them, and `warnings` says so.

Also accepted: pages the model wrote as HTML inside the prototype's JSON wrapper,
`{ "theme", "slides": [{ "cls", "html" }] }`. They go through the sanitizer and are
used as they are, and `decisions` says so.

```
{ html,                                  // a page document: send it to /v1/render, or preview it as it is
  pages:     [{ index, layout, title }], // 1-based, the same numbers as everywhere else
  decisions: [{ page, layout, why }],    // why each page got its layout, in Chinese
  warnings:  [ "…第 3 页去掉了 tag:script（1 处）…", … ],
  recovered: { theme, changes },         // what the model said about its own answer: the theme it named; what a revision says it changed
  style: { theme, density, fonts, brand? } } // the look the document was laid out in, after anything the service changed
```

### `POST /v1/sanitize`

The model wrote HTML. `{ html }` in; the service removes what the page styles do not
allow, repairs unbalanced tags, and returns `{ html, pages, removed, repaired }`.
`removed` and `repaired` are `[{ page, what, count }]` with page 0 meaning the whole
document.

| `what` when removed | Meaning |
|---|---|
| `tag:<name>` | A tag outside the allowed set (script, iframe, form, …). |
| `attr:<name>`, `attr:style` | An event handler or another attribute, or an inline style other than a bar's height. |
| `class:<name>` | A class name the stylesheet does not define. |
| `url:src`, `url:href` | An address that is not an embedded image. |
| `unwrap:<tag>`, `comment`, `doctype`, `content-outside-pages`, `blank-page` | A wrapper element opened, a comment, a doctype, markup outside the pages, a page without content. |

| `what` when repaired | Meaning |
|---|---|
| `closed:<tag>`, `stray-end:<tag>`, `broken-tag` | A tag that was never closed, a closing tag with no opening one, a malformed tag. |

### `POST /v1/render`

```
{ html, formats?: ["pptx", "pptx-images", "docx", "pdf"], dpi?: 96, screenshot?: true, fit_pages?: 5, vary?: true }
```

`formats` names at least one; `dpi` is 48 to 300 and scales the screenshots and the
image PPTX only (layout is always measured in CSS pixels). The answer is
`application/zip`:

`fit_pages` is for a document: the number of pages it is to print as exactly, 1 to
200. A document's pages are cut by printing, so the service sets the size of its
type, within 80% to 125% of the size it was laid out with, to what makes that
count, and cuts it again. The PDF then has that many pages, and so do the page
images; the Word file carries the same size of text, and Word paginates by its own
measure, so the count is exact for the PDF and the preview and is the baseline Word
follows. What was done is in the manifest's `fit`. A count that no size of type
within the limits makes is a `PAGE_COUNT` warning, and the document prints as it
came: it is never passed off as the count by a page or two. A deck ignores it.

`vary` is for a deck of slides the caller does not want as one list after another
(for a deck asked for as nothing but text, leave it out). Where the deck reads so
— four content pages in a row with one layout, or seven in ten that are plain
lists — the service lays its list pages out differently, with no model: points
that each open with a time or a stage become a timeline, points that each open
with "第 N 步" a process, points that each name a layer and what it holds an
architecture, and points that pair a name with what it says of it, or a few
short points, cards side by side. Not a word changes and no page is added or
dropped: a page is only taken where its words laid out the new way are the same
words and fit the one page, and a page that is more than a list is left as it
is. Both paths are read alike, so a page a model wrote as a list is re-laid too.
The manifest's `relaid` names each page that was laid out differently and why. A
deck that does not read so is not touched, with or without `vary`.

A document's pages are portrait A4 unless the document says otherwise (see
`orientation` under compose). Turned, they are cut, measured and printed as A4
landscape, and the Word file and the PowerPoint are written for the turned page.

| Path | When |
|---|---|
| `manifest.json` | Always, first in the archive. |
| `pages/001.png`, … | `screenshot: true`. |
| `document.pptx` | `pptx`: editable shapes and text boxes. |
| `document-images.pptx` | `pptx-images`: one picture per page. |
| `document.docx` | `docx`. |
| `document.pdf` | `pdf`. |

A page that cannot be measured or captured is still exported and reported on that
page. The whole job fails only for a request the service must refuse.

The manifest:

```
kind:            "slides" | "document"
page_size:       { width, height }                  // the page box as the browser measured it on the first page, CSS px: 1280×720, 794×1123 (A4), or 1123×794 (A4 landscape)
pages: [{ index, layout, title, cover, file,        // file: "pages/001.png", or null without screenshots
           width, height, chars, density,           // density: chars ÷ the limit at the size of the type
           overflows: [{ selector, text, by, kind }],
           overlaps:  [{ a, b, aText, bText, w, h, kind }],
           has: { image, table, chart, cards }, empty, raw_json, error }]
health:          { ok, issues: [{ page, code, detail, severity, pages? }] }   // page 0: the whole document; pages: the pages a remark on the deck is read off (SAME_TITLE)
files:           [{ format, path, bytes }]          // format: png, pptx, pptx-images, docx, pdf
relaid:          [{ page, from, to, why }]          // only with vary, where a page was laid out differently without a model; why is in Chinese
printed:         [{ format, pages?, width, height }] // the PDF and the Word file as they read back once built: the box of their pages in CSS px; the PDF names how many pages it has
removed, repaired, blocked                          // from the sanitizer; requests the browser refused (empty after sanitising)
fit:             { pages, scale, fitted }           // only with fit_pages: the count asked for; the size of the type, 1 as laid out; whether the document prints as that count
thresholds:      { char_limit, min_font_px, empty_page_chars }   // char_limit is read at the size of the type: 1400 at scale 1
timings_ms:      { sanitize, browser_open, load, …, total }
service_version
```

### `POST /v1/docx-from-messages`

A conversation as a Word file, without a browser.

```
{ title?, messages: [{ role?, author?, content, thinking?, time? }], meta?: { … } }
```

Up to 5000 messages; a message needs `content` or `thinking`. `thinking` is set off
as a shaded paragraph under the answer. The answer is the `.docx` itself.

## Health issues

Every figure is read from the real layout of the document that is exported.

| `code` | Severity | Meaning |
|---|---|---|
| `OVERFLOW` | error | Text runs past its box, is cut off, or leaves the page. |
| `OVERLAP` | error | Two text boxes cover each other. |
| `EMPTY_PAGE` | error | Fewer than 20 visible characters and no image, table, chart or card. A cover or a table of contents is never judged by this. |
| `RAW_JSON` | error | A text slot shows a raw object instead of text. |
| `PAGE_FAILED`, `CAPTURE_FAILED` | error | A page could not be measured or read, or its screenshot failed. |
| `PAGE_TOO_TALL`, `UNPLACED_CONTENT` | error | Documents: a block taller than a page was cut off; pagination gave up. |
| `PDF_PAGE_COUNT` | error | The printed PDF does not have one page per laid-out page. |
| `PDF_PAGE_SIZE` | error | A page of the printed PDF is turned the other way from the pages that were laid out (portrait against landscape), read off the page boxes of the PDF itself. |
| `FILE_INVALID` | error | A finished PowerPoint or Word file is not one Office can open: its archive does not unpack, it lacks a part the format needs, or a deck does not hold one slide per page. Every file is read back from the outside after it is built. |
| `TOO_DENSE` | warning | More visible characters than the limit: 220 on a slide, 1400 on a document page. |
| `TINY_TEXT` | warning | Text below the minimum size: 14 px on a slide, 10 px on a document page. |
| `NETWORK_BLOCKED` | warning | The browser refused a request; the sanitizer should have left nothing to refuse. |
| `SANITIZER_REMOVED` | warning | Elements were removed; `removed` says which. |
| `PAGE_COUNT` | warning | Documents: `fit_pages` asked for a count that no size of type within 80% to 125% makes. The document prints as it came and has another number of pages; the caller holds it against the count. |
| `TEXT_ONLY`, `SANITIZER_REPAIRED`, `PAGINATED` | info | Remarks for the caller, never a reason to revise. |
| `PAGE_FIT` | info | Documents: the type was set to another size, within 80% to 125%, so that the document prints as exactly `fit_pages` pages. |
| `MONOTONOUS` | info | Slides only: four content pages in a row with one layout, or seven in ten that are plain lists. Overflow, overlap and density say whether a deck is laid out correctly; this is the one thing about how it looks that can be read off the layouts without judging taste. |
| `SAME_TITLE` | info | Slides only: one title on three or more content pages that carry a title, and on at least half of them. The issue names the pages it is read off in `pages`. The pages are titled after the deck's name instead of after what each of them says. A document is never judged by this: its pages are named after the chapter they fall in. |

## Limits

- Slides are 1280×720; document pages are A4 (794×1123 at 96 dpi), or A4 turned
  (1123×794) where the document asks for landscape.
- At most 200 pages in one render. A slide holds at most 6 points; a page that holds
  more is split in two.
- An unpaginated document is cut into A4 pages by the browser that prints it: lists
  and tables are split between items and rows (the table header is repeated), a
  table's caption stays with a row of its table, a heading never ends a page, and the
  contents page gets the real page numbers.
- To print a document as exactly `fit_pages` pages, the size of its type is set
  within 80% to 125% of the laid-out size. A count further from what the content
  prints as is not had by type: the content has to change.
- A job is abandoned when its caller disconnects. The slot it held is released when
  the job finishes, times out, or its caller goes away, whichever comes first.
- On `SIGTERM` or `SIGINT` the service stops listening, refuses what is still waiting,
  lets running jobs finish (up to 20 s), stops the browser and exits 0; 1 if a job
  did not finish in time.

## Memory and time

Measured with `npm run bench` on a ten-page slide deck and a ten-page document, sent
over HTTP to the real service, five runs each.

| Time, median | Windows 10, Edge 158 | In the image (WSL2), Chromium 160 |
|---|---|---|
| First job after start (pays the browser start) | 3.0 s | 3.0 s |
| Slides, all four formats and screenshots | 2.2 s | 2.2 s |
| Slides, PDF only, no screenshots | 0.78 s | 0.59 s |
| Document, DOCX + PDF and screenshots | 2.4 s | 2.7 s |
| Document, PDF only, no screenshots | 0.77 s | 0.67 s |
| First job after the browser was dropped for idleness | 3.0 s | 2.6 s |
| Two full slide renders sent at once (`MAX_CONCURRENCY=2`) | 2.7 s for the pair | 2.8 s for the pair |
| Compose (no browser involved) | 8 ms | 18 ms |

Of the 2.2 s for slides, screenshots take 1.3 s and the PDF 0.3 s; measuring a page
takes 0.08 s and reading its drawn items 0.08 s. Screenshots dominate: without them
and without `pptx-images` a job is three to four times as short. Two renders at once
cost a quarter more time than one, so the second slot is nearly free.

| Memory | Windows 10, Edge 158: sum of working sets | In the image: what the container is charged |
|---|---|---|
| Service process alone, browser not started | 100 MB | 0.11 GB |
| Service and browser, between jobs | 0.48 GB | 0.50 GB |
| Peak during one render | 0.81 GB | 0.62–0.69 GB |
| Peak with two renders at once | 0.98 GB | 0.90 GB |
| Service process after the browser was dropped | 175 MB | 0.32 GB |

The figures are not the same measure. The Windows column adds the working set of
every process; the other is the container's control group, which counts the browser
program once however many processes map it, cached program pages included. The sum of
working sets inside the container is 1.6 GB for the same work, which is why `/stats`
reports `browser_private_bytes` next to `browser_rss_bytes`, and why a container is
not sized from `browser_rss_bytes`: 2 GB leaves twice what two renders at once need.

The service's own memory settles and does not grow with the number of jobs (same
figure after 80). Each job uses its own browser context, whose renderer process leaves
when the job ends, and the browser is replaced after `BROWSER_MAX_JOBS` jobs.

## Security model

- **Input is never trusted.** Both paths go through the sanitizer: an allow-list of
  tags, attributes and class names, inline styles limited to a bar's height, images
  limited to embedded `data:` pictures. Everything in a content field of the template
  path is escaped.
- **A page cannot execute.** It is loaded with the context's JavaScript switched off.
- **A page cannot reach out**, four times over: no script, a Content-Security-Policy
  that allows inline CSS and `data:` images only, every other request aborted and
  recorded, and a resolver that maps every host, numeric addresses included, to
  "not found". A test proves each layer on its own and that the browser can still
  load a page; another test fails if any module of the service names a way to make a
  request, or if the service process opens a connection that is not loopback.
- **The browser is launched by the service** with a fixed argument list, never through
  a shell, from a configured path that must name a Chromium-based browser.
- **One log line per job** with its phase timings. Request bodies, page content and
  the token are never logged.

## Known limitations

- The layout of the template path is estimated from character widths, not measured;
  the health check at render is what confirms it. A page that still overflows is
  reported, and the caller sends the finding back to the model.
- Images must be embedded as `data:` pictures in PNG, JPEG, GIF, WebP or BMP. WebP and
  BMP are re-encoded to PNG in the page, because PowerPoint and Word on some systems
  do not show them.
- The editable PPTX carries text boxes and simple shapes. What a page draws with CSS
  beyond that (bars, cards, table styling) is rebuilt with the closest shape; the
  image PPTX is the exact picture.
- Documents are paginated for A4 at 96 dpi with the fonts of the machine or image.
  With other fonts the page breaks fall elsewhere.
- `BROWSER_PATH` and the browser detection cover Chrome, Edge, Chromium and
  Playwright's Chromium on Windows, macOS and Linux. Other browsers (Firefox, Safari)
  are not supported: the service drives Chromium over its DevTools protocol.
