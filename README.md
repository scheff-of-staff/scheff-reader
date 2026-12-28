# scheff-reader

A daily reading list over a folder of Markdown: a rolling **queue** of
things worth reading, a **saved** library, and an **archive**, one file
per item, where the folder an item sits in is its state. A nightly
gather fills the queue from web search (through
[forager](https://github.com/scheff-of-staff/scheff-forager)) and RSS, matched
against your interests.

It is the reading package of [Scheff of Staff](https://github.com/scheff-of-staff/scheff-of-staff):
pointed at the vault, it owns `07_Reading/` (see the Scheff contracts,
§1 and §3). It also works on any folder with the same layout.

**What works.** The queue (New today, Your queue; Save, Done,
Discard), the saved library (Unsave), the interests manager, the
gather, run on request, and newsletter intake (stories from allowlisted
newsletter emails, delivered by
[scheff-intake](https://github.com/scheff-of-staff/scheff-intake)), and
saving links to the library for an orchestrator (`POST /api/v1/saved`),
so the reader is the only writer of its folder. Source links go through
the reader, which records what you opened ([tracked links](#tracked-links)),
and a host can ask what to read next ([picks](#picks-for-a-dashboard)).

## The gather

One run, when asked (it never schedules itself):

1. Queue items older than 14 days move to the archive (`expired`).
2. **Web:** one forager gather per interest (Tavily, last 7 days, 4
   documents), at most 20 interests a run, rotating through longer lists
   day by day.
3. **RSS:** fetch the feeds in `reading_sources.md`, keep items from the
   last 3 days, have a cheap model score them against your interests
   (7 or more to pass), then fetch and summarise the matches through
   forager.
4. Merge, drop anything already seen or discarded, rank by score then
   validity, keep at most 3 per interest and 12 in total.
5. Write one queue file per item; record the run in `gather_state.json`.

Start it with **Gather now** on the queue page (the page checks for the
end of the run and offers the new items, without a reload), or from a
scheduler:

```
curl -X POST -H "Authorization: Bearer $READER_API_TOKEN" https://reader.example/api/v1/gather
curl -H "Authorization: Bearer $READER_API_TOKEN" https://reader.example/api/v1/gather/status
```

`POST /api/v1/gather` answers `202 {"status":"started"}`, or `409
{"status":"running"}` if a run is in progress (one at a time). The status
endpoint reports `running`, `last_run`, `last_stats` (counts and
warnings) and `last_error`. The API is off unless `READER_API_TOKEN` is
set; that token works only on `/api/v1/`, and the sign-in token doesn't
work there.

The run is ported from the n8n workflow it replaces; a full run of the
workflow's own JavaScript (with the network faked) is in
`internal/store/testdata/parity/gather_full`, and the Go gather must
match it: the same requests to forager and the model, the same files,
the same state. Three intended differences: a ` # comment` after a feed
URL is a comment, titles have newlines folded to spaces, and each call
carries [usage labels](#usage-labels) (0.9.0), which the workflow
didn't send.

## Saving links (for an orchestrator)

An orchestrator that wants a link in the library (a captured link,
every link in a morning brief) asks the reader instead of writing the
file, with the API token:

```
curl -X POST -H "Authorization: Bearer $READER_API_TOKEN" -H "Content-Type: application/json" \
  https://reader.example/api/v1/saved \
  -d '{"url":"https://…","title":"…","source":"brief","source_brief":"2026-11-22-brief.md","reason":"the brief line"}'
```

`source` is `capture` (with `capture_source`: `capture-webhook` or
`capture-email`, optional `source_email_id`, and `original_text`) or
`brief` (with `source_brief`, the brief's file name, and `reason`). The
file is `saved/<date>-<slug>.md` (`<date>-brief-<slug>.md` for a
brief), never overwriting one (`-2`, `-3`, …). A URL already in
`saved/` is not saved twice. Answers: `201 {"result":"saved","path"}`,
`200 {"result":"already saved","path"}` (the existing file), `400` for
a bad request (unknown fields, a non-http URL, missing fields), `413`
over 64 KB.

## Newsletters

A mail intake (scheff-intake, or anything else) posts each newsletter
email to the reader:

```
curl -X POST -H "Authorization: Bearer $READER_INTAKE_TOKEN" \
  -H "Content-Type: application/json" https://reader.example/api/v1/newsletter \
  -d '{"id":"18c…","from":"Weekly <issue@news.example>","subject":"…","text_plain":"…","text_html":"…"}'
```

1. The original sender is a forwarded-message header in the body
   (Gmail, Apple Mail, Outlook) if there is one, else `from`.
2. It must be on `06_Reference/newsletter_senders.md` (bullets: an exact
   address, or a domain, which also matches its subdomains). Anyone else
   is skipped before any model sees the text.
3. A cheap model extracts up to 6 stories; each scoring 5 or more
   becomes a queue item (`source: newsletter`) linking to its own URL,
   or to the issue's "view in browser" page.
4. Every id is recorded in `07_Reading/newsletter_seen.json` (newest
   3000), so a repeat delivery answers `"already seen"` without a model
   call.

Answers: `200` with the result (`included` with counts, `skipped: …`,
or `error: …` when the model answered badly, e.g. not JSON, which is
recorded and not retried), `400`/`413` for a bad request, `503` when no
model is configured or the model is down (unreachable, timed out, HTTP
408/429/5xx: nothing is recorded, so scheff-intake delivers it again on
its next poll; since 0.4.1), `500` if the vault couldn't be read or
written. One message
is processed at a time. The endpoint is off unless `READER_INTAKE_TOKEN`
is set, and that token opens nothing else.

## Tracked links

A reading list should know what was read. Every source link on the
reader's pages goes through the reader:

```
/go/<id>?t=<signature>
```

Following one writes the open into the item's own file, then forwards
(302) to the article:

```
opened_at: 2026-11-22T07:10:00.000Z
last_opened_at: 2026-11-23T19:02:11.000Z
opens: 2
```

- `<id>` is the first 16 hex characters of the SHA-256 of the item's
  URL (trimmed, `#fragment` dropped). It names the article, not the
  file, so a link keeps working after the item is saved, done or
  expired, and the three fields move with it.
- The link works **without signing in**. It is made to be followed from
  places that hold no session, such as a link in a message opened in a
  mail app's browser. The signature stands in for the session; the
  [Security](#security) section says what it grants.
- Only a `GET` counts. A `HEAD` (a link checker, a preview) is
  forwarded and not recorded. The count stops at 9999.
- The queue shows "opened 2h ago" in place of the added time, and a
  link's tooltip shows where it leads. The link opens in a new tab, so
  the queue page asks for the row again (`GET /api/item-row`) shortly
  after the click and when you come back to its tab: the row says
  "opened" without a reload (0.6.1).
- An opened row is marked: a plainer card and an "opened 2h ago" pill.
  **Hide opened** above the lists folds the opened rows away; the choice
  is kept in the browser (localStorage, this device only), the count
  beside it follows the rows, and a row folds as soon as its open is
  recorded. A section whose rows are all folded says so (0.8.1).
- Each recorded open is one log line with the file's name.
- Rotating `READER_TOKEN` ends every link made under the old token;
  the pages carry fresh ones as soon as they load.
- With no sign-in token (`READER_ALLOW_NO_AUTH=1`) there is nothing to
  sign with, and links are plain `/go/<id>`.

## Picks (for a dashboard)

A host that shows a short reading list of its own (the Scheff
dashboard's "to pick up next") asks the reader for it, so the choice
and the links come from one place:

```
curl -H "Authorization: Bearer $READER_PICKS_TOKEN" 'https://reader.example/api/v1/picks?n=3'
```

```json
{
  "generated_at": "2026-11-22T07:00:00.000Z",
  "queue": 158,
  "unopened": 150,
  "picks": [
    {
      "title": "…",
      "path": "/go/6e45250835cc6d0d?t=…",
      "url": "https://…",
      "source": "web",
      "interest": "…",
      "score": 8,
      "summary": "…",
      "added_at": "2026-11-22T06:30:00.000Z",
      "new": true
    }
  ]
}
```

- **Link to the reader's address plus `path`**, the item's
  [tracked link](#tracked-links), so the open is recorded. `url` is
  where it leads, for showing.
- **What is picked:** queue items never opened, with a web address.
  Today's (added in the last 24 hours) come before older ones; within
  each, the higher score first, then validity, then the newer; and one
  per interest before a second from any. Opening a pick takes it off
  the list, and the next one comes up.
- `n` is 1 to 20 (default 3); anything else is a `400`. An empty
  `picks` is an answer (everything was opened), not an error. `queue`
  and `unopened` count the whole queue.
- The endpoint is off unless `READER_PICKS_TOKEN` is set. That token
  reads this one list and opens nothing else, and no other token opens
  it.

## Usage labels

Every model call carries labels (0.9.0), so a gateway that keeps a
spend log ([LiteLLM](https://docs.litellm.ai/) does) can show what
reading costs and which step spent it. Tags go in the `x-litellm-tags`
header, comma-separated, and a gather run's calls share one session in
`x-litellm-session-id`; a gateway that doesn't read them ignores them.

| Call | Tags | Session |
|---|---|---|
| Scoring RSS items (gather) | `service:reader` `kind:reading` `stage:classify` | `reading/gather/<run>` |
| Pulling a newsletter's stories | `service:reader` `kind:reading` `stage:newsletter` | none |

`<run>` is the time the run started, in UTC (`20261227T030000Z`). A
gather's requests to forager carry `service:reader`, `kind:reading`
and the run's session as `tags` and `session`, and forager puts them on
the model calls it makes for those requests, with its own
`service:forager` and `stage:gather-score`. So one session holds
everything a run spent: scoring the web results, scoring the RSS items
and summarising the matches. That needs forager 0.6 or newer: an older
one refuses the fields, and the run's web search and RSS summaries fail
with a warning each.

Labels are fixed words and the run's start time, never an interest, a
title, a sender or any text, and the model never sees them. Each is
checked against the shared shape (`key:value`, a lower-case key, a
value of letters, digits and `._/-`) before it is sent.

## Run it

Locally, against any folder (no sign-in, localhost only):

```
make run ROOT=~/reading
```

As a container (how a Scheff host runs it):

```
docker run --rm -p 127.0.0.1:8446:8446 --user 1000:1000 \
  -e READER_ROOT=/data -e READER_TOKEN="$(openssl rand -hex 24)" \
  -v ~/reading:/data ghcr.io/scheff-of-staff/scheff-reader:0.9.0
```

Configuration is environment-only; see
[config.example.env](config.example.env). Give the container a uid that
can write the mounted folder.

**Inside a host's menu (0.7.0).** A reader that is one part of a larger
application can wear that application's menu, so moving between the two
looks like one site:

```
READER_HOST_NAME=Example Hub
READER_HOST_MENU=Dashboard=https://hub.example/ | Inbox=https://hub.example/inbox | Reading= | Help=https://hub.example/help
```

Entries are separated by `|`, each `Label=address`. Exactly one entry
has no address: that one is the reader itself. The header then shows
the host's name and its entries, in that order, with the reader's entry
marked as the current page, and the reader's own pages (Queue, Saved)
and Sign out move to a second row under it. The sign-in page stays the
reader's own. Unset, the header is the reader's own, with the
`READER_HOME_URL` link if that is set.

The reader refuses to start on a menu it can't show safely: more than
12 entries, a label over 32 characters, an address that isn't a full
http or https address or that carries a user name, or anything but one
entry for the reader itself.

**Tailnet sign-in (0.8.0).** Behind [Tailscale Serve](https://tailscale.com/kb/1312/serve),
the reader can let one tailnet login in with no token to type, on every
device signed in to that login: phone and tablet as well as laptop.
Serve adds the visitor's login to each request it hands on
(`Tailscale-User-Login`) and drops any copy the visitor sent. Anything
else that can reach the reader could send that header too, so the
reader believes it only on a connection Serve made: one that arrives on
a network only the reader and the host are on, from that network's
gateway, which is where the host's connections come from.

```
READER_TAILNET_LOGIN=you@example.com
READER_TAILNET_PROXY=172.30.246.1
READER_TAILNET_NETWORK=172.30.246.0/29
```

The login turns it on and then needs the other two; the reader refuses
to start without them or on a proxy outside the network. In Docker,
make that network its own small bridge with a fixed subnet and gateway,
attach only the reader, publish the reader's port on the host's
loopback for Serve, and give the network the highest `gw_priority` so
the published port lands on it. Don't use a network other containers
share: one of them could answer for its gateway. If the connection
comes another way, the header is ignored and the sign-in page asks for
the token as before. The login is compared without regard to case, and
an RFC 2047 encoded value is decoded first.

The login opens the pages and their actions, like the session cookie.
It does not open `/api/v1/` or the intake and picks endpoints: those
take their own tokens only. Sign out ends a cookie; a browser that the
login lets in stays in.

**Published images.** `ghcr.io/scheff-of-staff/scheff-reader` has amd64 and arm64
builds of each release, so a server can pull instead of `make ship`.
Releases come from GitHub Actions
([`release.yml`](.github/workflows/release.yml)): bump `VERSION` in the
Makefile through a pull request, then push a matching tag
(`git tag vX.Y.Z && git push origin vX.Y.Z`). The workflow runs the
checks, refuses a tag that doesn't match the Makefile, and pushes the
version and `latest` for amd64 and arm64. `make release` still
publishes by hand after `docker login ghcr.io`.

## Security

- **Sign-in is required** unless `READER_ALLOW_NO_AUTH=1` is set
  explicitly. Browsers sign in once with the token and get an HttpOnly,
  SameSite=Strict, Secure cookie holding an HMAC of the token, not the
  token itself. It lasts 30 days from the last page opened, so a browser
  in use stays signed in. Other services send
  `Authorization: Bearer <token>`.
- **The tailnet login counts only on Serve's path** (off unless
  `READER_TAILNET_LOGIN` is set). It is believed only on a connection
  from the configured gateway arriving on the configured front network,
  never from the stack's shared network, and it opens pages, not the
  token-only endpoints.
- **Sign-in leaves a trail, without the secret.** The log has one line
  for a sign-in, a refused sign-in (only whether the length was right),
  a sign-out, and each request turned away: `auth: sign-in asked for:
  no session cookie (site=same-site, device=iphone)`. The reason is one
  of "no session cookie", "session cookie doesn't match" (the token
  changed since that browser signed in) or "bearer token doesn't
  match". With the tailnet login on, a cookie reason gains
  `tailnet=` and why the login didn't count: `not-via-serve` (the
  connection didn't come through Serve's network), `no-login` (Serve
  sent none: a tagged device, or Funnel) or `other-login`. The login
  itself is never logged. `site` is how the browser classed the request (its
  `Sec-Fetch-Site` header, one of its four values); `device` is a
  coarse kind (iphone, ipad, android, mac, windows, linux, other).
  Nothing a request carries is copied in: no token, cookie value,
  address or raw header. So "it keeps asking for the token" can be
  answered from the log. A browser that is signed in adds no lines.
- **Cross-site writes are refused** (Go's `CrossOriginProtection`).
- **A tracked link is its own credential, and a small one.** `/go/<id>`
  answers without a session, as sign-in, the health check and the
  static files do, and it is the only one of those that touches the
  list. Whoever holds a link can count one open of one item and learn
  that item's address; nothing else. The signature is an HMAC-SHA256 over
  the id (128 bits kept), keyed from the sign-in token and never the
  token itself, compared in constant time, and required even from a
  signed-in browser. The destination is the item's stored URL, never a
  parameter, and only `http(s)` with a host, so it can't be used to
  redirect anywhere the list doesn't already point. Every refusal is
  the same 404. The redirect is never cached and sends no referrer, so
  the article's site doesn't learn the reader's address. Only a single
  path segment under `/go/` skips the sign-in.
- **Item text is untrusted.** Titles, summaries and links come from the
  web and newsletters; every page escapes them, and `javascript:` links
  are neutralised by Go's `html/template`.
- **Feeds can't reach the host's network.** Feed fetches refuse
  non-public addresses (loopback, private ranges, link-local and cloud
  metadata, CGNAT/Tailscale, multicast), checked on every connection,
  redirects included. Web pages are fetched by forager, which applies
  the same guard.
- **Model output is data.** The classifier's JSON is used only for
  scores and labels; feed text is framed as untrusted in its prompt.
- **Saved links are untrusted text.** A captured link's original text
  may come from email: every value is written quoted with newlines
  folded, so it can't add front-matter lines, and the heading is kept
  on one line.
- **The gather API has its own token**, which works only on `/api/v1/`;
  the newsletter endpoint has another, which works only there; so does
  the picks endpoint, and that one can only read. A dashboard that
  shows picks never holds a token that can start a gather or write to
  the library.
- **Newsletter text is untrusted.** Only allowlisted senders reach the
  model, the prompt frames the text as data, and the stories it returns
  are only written as Markdown (links are never fetched here).
- **Logs carry metadata only**: the action and the file name, a
  run's counts, or a sign-in verdict; never an item's text, a topic or
  a credential.
- **Usage labels carry no content.** The labels on each model call and
  forager request (see [Usage labels](#usage-labels)) are fixed words
  and a run's start time, checked against a strict shape before they
  are sent: never an interest, a title, a sender or any text.
- **A host menu comes from the operator's settings only.** Its labels
  and addresses are read once at start, never from a request; labels
  are escaped, and an address must be a full http or https address
  without a user name, or the reader won't start. The menu adds links,
  nothing else: no request goes to the host, and the host gets no
  credential.
- Run it behind TLS (Tailscale Serve, a reverse proxy) on a private
  network. It is a single-reader tool, not a multi-user service.

## Folder layout

```
<root>/07_Reading/queue/<date>-<slug>.md     to read
<root>/07_Reading/saved/<file>.md            library
<root>/07_Reading/archive/<file>.md          done / discarded / expired
<root>/07_Reading/discarded_urls.txt         URLs never to add again
<root>/07_Reading/gather_state.json          last gather run
<root>/07_Reading/newsletter_seen.json       newsletter ids processed
<root>/06_Reference/interests.md             topics (bullets)
<root>/06_Reference/newsletter_senders.md    newsletter allowlist (read only)
<root>/06_Reference/reading_sources.md       RSS feed URLs, one per line
```

A queue item:

```markdown
---
kind: reading-item
url: "https://…"
title: "…"
source: web
interest: "…"
score: 8
validity: 0.73
added_at: 2026-11-22T06:30:00.000Z
published_at: "…"
people: ["…"]
via: direct
opened_at: 2026-11-22T07:10:00.000Z
last_opened_at: 2026-11-23T19:02:11.000Z
opens: 2
---

## Title

Summary…

- key point

[Read the source ↗](https://…)
```

Actions move files between folders and edit the front matter in place
(unknown fields are kept):

| Action | From | To | Front matter |
|---|---|---|---|
| Save | any | `saved/` | `kind: reading-saved`, `saved_at` |
| Done | queue, archive | `archive/` | `archived_at`, `archive_reason: done` |
| Discard | queue, archive | `archive/` | `archive_reason: discarded`; URL appended to `discarded_urls.txt` |
| Restore | archive | `queue/` | `kind: reading-item`, new `added_at` |
| Unsave | saved | deleted | also drops it from a legacy per-day digest's `saved:` list |

Queue items older than 14 days (by `added_at`) move to the archive as
`expired`. A URL already in any folder or on the discard list is never
added again.

`opened_at`, `last_opened_at` and `opens` are the reader's own: absent
until the source link is first followed ([tracked links](#tracked-links)),
and kept by every action above, so an expired item still says whether
it was read.

## Rules the store enforces

- **Writes stay in scope.** Item paths are built from a known folder and
  a validated file name (`[A-Za-z0-9._-]+.md`) and re-checked after
  cleaning. Nothing outside `07_Reading/` and `06_Reference/interests.md`
  is ever written.
- **`06_Reference/` is the operator's.** The reader writes
  `interests.md` only on an explicit operator action (add or remove a
  topic), never on its own judgment, and refuses URLs as topics.
- **Atomic writes**, and one lock around every write.

## Compatibility with the n8n workflows

Every file this package writes is byte-for-byte what the n8n workflows
it replaces wrote (`reading_gather`, `reading_triage`,
`reading_untriage`, `reading_interests_update`, `reading_email`, and the
link-saving parts of `capture` and `morning_brief`), so both can run against
the same vault during the switch-over. `internal/store/testdata/parity`
holds goldens produced by running those workflows' own JavaScript on a
synthetic vault (`make parity WORKFLOWS=<scheffofstaff>/workflows`, needs
node); the tests compare against them byte for byte.

Intended differences: in `reading_sources.md`, text after ` #` on a
feed line is a comment (the workflow treated it as part of the URL).
The three open fields (`opened_at`, `last_opened_at`, `opens`) are new
with 0.6.0: no workflow wrote them, and they appear only once a link
is followed.
Saved links: multi-line text is folded to one line, a link already in
`saved/` isn't saved again (capture saved it twice), a name clash gets
`-2` rather than overwriting (capture overwrote), and brief links are
suffixed only on a clash (the brief numbered every link after the
first).

The filename slug's Unicode folding (NFKD) comes from a table generated
from node's NFKD (`testdata/parity/gentable.js` → `fold_table.go`), so
the module has no dependencies.

## Development

```
make check     # gofmt check + go vet + go test
make fmt       # gofmt every Go file in place
make parity    # regenerate the goldens (node + a scheffofstaff checkout)
```

## Checks and CI

`make check` fails if `gofmt` would change any Go file (`make fmt`
fixes that), then runs `go vet` and `go test`; CI runs the same three
steps. `make pii-scan` checks every
tracked file for personal data: copy `.pii-patterns.example` to the
gitignored `.pii-patterns` and fill in your own names, domains and
addresses (it prints file and line numbers, never the match).

CI (`.github/workflows/ci.yml`) runs on every push to `main` and every
pull request: `go vet`, `go test`, `govulncheck`, gitleaks over the
whole history, and the personal-data scan, whose patterns come from the
`PII_PATTERNS` repository secret (a fork's pull request skips that one
scan with a warning). Actions are pinned to commits and tools to exact
versions.

## License

Apache-2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
