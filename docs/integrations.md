# Integrations

## Pocket apps

Pocket Projects reaches the other Pocket apps **as the person**, through Pocket Core app links (or an address and
token pasted under Settings → Apps → Advanced, "Direct"). Each person can switch each one off. When an app is off,
not linked or down, only its own panel says so; nothing else breaks.

| App | Link (scopes) | Here | There |
|---|---|---|---|
| Pocket Calendar | `calendar:read`, `calendar:write` | **Schedule…** on an issue, a project or a milestone creates an event with the assignee, project members and stakeholders invited and the issue/project link in the event; the Projects calendar shows your events next to due dates | Calendar's overlay **Project deadlines** (it uses `projects:read`): your issues on their due date, milestones and project start/target dates of your projects, cycles as bars |
| Pocket Contacts | `contacts:read` | Project stakeholders and issue contacts (client, requester) picked from your address book; meeting invitations go to their email | A contact's page lists the projects they are a stakeholder of and the open issues that name them (Contacts uses `projects:read` → `GET /api/v1/related?url=<contact page>`) |
| Pocket Tasks | `tasks:read`, `tasks:write` | **Add to my Tasks** makes a personal to-do linking back to the issue (due date carried over, start today/tomorrow); completing the issue completes the to-do, reopening reopens it | The to-do's link opens the issue |
| Pocket Notes | `notes:read`, `notes:write` | An issue and a project show your notes that link to them; **New note** opens Notes with the issue or project linked (an issue's note goes to the team's Notes folder, Team settings → Notes, else `Projects`; the team's **Notes** page in the sidebar lists that folder, each person's own notes in it); **Link a note** on an issue adds the issue's link to the end of one of your notes (`notes:write`); notes can be added as project resources. Pocket AI conversations about an issue are told to do the same (create a note with the issue's link in it) | Notes' "link to something" works with project/issue addresses |
| Pocket Draw | `drawings:read`, `drawings:write` | **Drawing** in the Markdown editor (descriptions, comments, project descriptions and updates) picks one of your sketches or diagrams and puts it in as `![title](D/d/12/picture.svg)` (D = Draw's address). Projects shows it through `GET /api/v1/draw/12/picture.svg`, fetched from Draw as whoever looks, so it is always the current picture; without Draw (off, not linked, no picture yet) a placeholder shows. Clicking it opens the drawing in Draw. **New sketch** / **New text diagram** start one there (`drawings:write`), put it in and open it in a new tab. The button stays visible but greyed out, with why, while Draw isn't connected | A drawing's **Used in** lists the issues and projects that show or link to it (Draw uses `projects:read` → `GET /api/v1/mentions?url=<drawing page>`) |
| Pocket AI | `inference:write` | Write a description, break an issue into sub-issues, summarise a discussion, draft the project update (with health), suggest how to file an issue, turn notes into issues, rewrite text | — |

### Pocket AI and Pocket Ask

Besides the buttons above, Pocket Core's MCP gateway offers these tools to any Pocket AI chat (and Claude Code /
Codex connected to Core), using the person's own permissions; writes pause for approval:

`pocket_projects_summary`, `pocket_projects_teams`, `pocket_projects_issues`, `pocket_projects_get_issue`,
`pocket_projects_create_issue`, `pocket_projects_update_issue`, `pocket_projects_comment`, `pocket_projects_projects`,
`pocket_projects_get_project`, `pocket_projects_create_project`, `pocket_projects_post_update`,
`pocket_projects_cycles`, `pocket_projects_calendar`, `pocket_projects_search`, `pocket_projects_inbox`,
`pocket_projects_remember` (adds one line to a team's AI memory), `pocket_projects_workspaces` (your connected instances),
`pocket_projects_shared_notes`, `pocket_projects_get_shared_note`, `pocket_projects_create_shared_note`,
`pocket_projects_update_shared_note` (needs `base` = the `updated_at` read, so a teammate's save is never overwritten
blind) and `pocket_projects_share_note` (copies one of your Pocket Notes onto the issue for the team; the one sharing
tool Core allows, approved per call). No tool deletes a shared note.

Every `pocket_projects_*` tool takes an optional `workspace` (an id from `pocket_projects_workspaces`): Core then
calls `/r/{workspace}/api/v1/…` here, which passes it on to that connected Pocket Projects with your token there, so
the agent reads, creates and changes issues on the other instance as you, with your rights there; its links point at
`/r/{workspace}/…` here. **Code with Pocket AI** names the issue by its identifier (and, on a connected issue, its workspace).

**Agents and workspaces** (`workspace_guard.go`). Tools name the workspace by **address** (`workspace:
"projects.example.com"`, sent by Core as `X-Pocket-Workspace`); `pocket_projects_workspaces` (`GET /workspaces`) lists
the person's own instance and connections with `active`/`open`. A call for a connection is answered through
`/r/{id}/…`; agents can't call `/r/…` themselves. Once the person connected another instance:

- every change must say its workspace, and name its target so that a wrong workspace finds nothing: issues by
  identifier (`ATH-12`, never a number, parents too), new issues and team memory by team key, new projects by `teams`
  (keys; mapped to the workspace's own `team_ids`), a project by number **and** exact name (`project`);
- the key must exist in the workspace said, and a key used in two of the person's workspaces is off limits to agents;
- **only the workspaces open in Projects** (Settings → Connected instances, on by default): every window claims its
  workspace when it opens and is looked at again (`PUT /workspaces/agent`; the last one is the default for reads that
  say none, `open` in `/workspaces`) and says once a minute that it is still open (`{still: true}`, hidden windows
  too); a workspace stays `active` until 3 minutes after its last window went quiet. Every other one refuses agents,
  reads too, and Code there offers to switch. Only the person changes either (`PUT /workspaces/agent`, `PUT /workspaces/rule`); agent and
  link calls get 403. Pocket AI reads `GET /workspaces` (projects:read link) and shows conversations about the other
  workspaces as paused.

Core's links for a connection are `/r/<address>/…`; Projects redirects them to the person's `/r/{id}/…`. Connecting
tells which team keys both sides use (`same_keys`).

**Connected inboxes:** every two minutes this server reads the person's inbox on each connected instance with their
token there. New entries are pushed through their own notification address with the same per-kind switches
(Settings → Notifications), titled `<connection> · …` and linking to `/r/{id}/issue/…` here; the first poll of a
connection only takes note. The unread count shows in the workspace switcher (`unread` on `GET /remotes`, live via the
`remotes` change). The other instance is never told about this one: it can't reach it.

**Tokens at rest:** the person's token on a connected instance is sealed (AES-GCM, `enc1:…`) with `DATA_DIR/secret.key`,
a file beside the database and never in it, so a copy of the database or a database browser shows no usable token.
Plain tokens from before are sealed on start. Losing the key file only means pasting the tokens again.

The **Ask** button in the header opens Pocket Ask about the page; rows and cards carry `data-pocket-ask` so the
target picker can point at a single issue.

### Code with Pocket AI

Projects uses Pocket AI's `threads:write` link (new links start switched off: an admin turns it on in Pocket Core →
Links). **Team settings → Pocket AI** holds the code folder (a project can override it in its properties), the agent
(Claude Code or Codex), login, model, effort and mode, the team's **instructions** and its **memory**.

On an issue, **Code** (header) or **Pocket AI → Code with Pocket AI…** (side panel) offers:

- **Investigate**: read-only (the provider's read-only mode): find the code, explain, propose a plan.
- **Fix it**: switch to the issue's branch, change, test, commit with the identifier (the git hook links it).
- **Chat about it**, optionally with a note.

**Your prompts** (Team settings → Pocket AI, just for you): each member can word Investigate, Fix it and Chat their
own way per team (`GET/PUT /teams/{ref}/ai/templates`, table `action_templates`; a connected instance's team is
kept here under `remote:<id>:<KEY>`). The text replaces the built-in ask at the top of the first message, with
`{{id}}`, `{{title}}`, `{{branch}}` and `{{url}}` filled in; the issue always follows, Investigate stays read-only,
and in a worktree a line saying to stay on its branch is added. Empty = the built-in wording.

Projects calls `POST /api/v1/link/drafts` on Pocket AI with the issue written out as the first message (description,
status, labels, sub-issues, linked commits and pull requests, the last ten comments) and the team context as a
hidden system prompt: instructions, memory, and how to use `pocket_projects_get_issue/comment/update_issue/remember`.
Pocket AI opens the draft in a new tab; nothing runs until the person presses send. The conversation is attached to
the issue (kind `ai_thread`) and its state (draft, working, waiting, done) follows `GET /api/v1/link/threads`.

### What Projects offers

`projects:read` — teams, issues, projects, milestones, cycles, `GET /calendar`, `GET /related?url=`,
`GET /mentions?url=` (what links to a drawing or any address), search, the dashboard. `projects:write` — create issues and comments, post project updates, add a line to a team's AI memory
(`POST /teams/{KEY}/memory`), change the issues that app created.
Every other route answers 403 to a link token.

### Search, Day and Hub

Projects says in its manifest what the apps that bring everything together may ask (Pocket Core's capabilities;
category **Work**), and answers each on one route, as the person, with the teams that person is on:

| Scope | Route | Answer |
|---|---|---|
| `pocket:search` | `GET /api/v1/pocket/search?q=&limit=` | The issues `GET /search` finds (identifier, title, description; archived ones too, not the trash), latest change first: `id` the identifier (`WEB-12`), `title`, `snippet` "WEB-12 · In Progress · Relaunch" (the project, else the team), `date` the last change, `url` `/issue/WEB-12`. Bangs in Pocket Search: `!issues`, `!issue`, `!projects`. Projects, docs and comments are not part of it |
| `pocket:day` | `GET /api/v1/pocket/day/{YYYY-MM-DD}?tz=` | Your work that day, from the same queries as `GET /day/{date}`: an item per issue ("WEB-12 Fix login", `sub` its project or team, `kind` completed, created, updated, commented or tracked, `done`, `time`, `minutes` tracked) and one per project you posted an update to. `summary` like "2 issues completed, 1 created, 1 h 20 min tracked". Without `tz` your own time zone decides |
| `pocket:widget` | `GET /api/v1/pocket/widget` | **My issues**: the open issues assigned to you, in progress first, then the rest, each by priority and due date (at most 8; `detail` "In Progress · due tomorrow"), a line like "3 in progress, 2 due this week (1 overdue)", the dashboard's four numbers, `url` `/my-issues` |
| `pocket:capture` | `POST /api/v1/pocket/capture {request_id, kind: "issue", title, text}` | One new issue: the title, or the text's first line, with the rest as the description. It goes to your default team (Settings → Preferences), else your only team; a line that starts with the key of a team you can add issues to goes there ("WEB: Fix login"). With several teams and no default the answer is 400 and says how to name the team. The same `request_id` again answers the same issue |

Each scope opens its one route and nothing else, and `projects:read`/`projects:write` do not open these routes.

**Only this instance.** A connected instance is another server's data, reached with the token you stored for it.
None of the four routes asks one: a search from Pocket Search, a day for Pocket Day or a widget for Pocket Hub shows
this server's workspace only, and a quick line is never kept over there (`/r/{id}/api/v1/pocket/…` answers 404 for
them, also to a tool call that names the connection as its workspace). `GET /day/{date}`, which Pocket Day's own
Projects source reads, still adds your work on connected instances as before.

**A captured issue is not private.** It is made the way `POST /issues` makes one: the team's status for new issues
(its triage when the team sorts what other apps send and the line came through a link), the team's default assignee,
the history entry, `projects.issue_created` for the team, the live update in the team's lists and the team's
webhooks. So the team sees it at once, whoever the team gives new issues to gets "assigned you" in their inbox, and a
person mentioned with @ in the text is told.

## Events (Pocket Core)

Published with `user_email` (the actor) and `audience_emails` (the team), inside the same transaction as the change:
`projects.issue_created`, `projects.issue_updated`, `projects.issue_completed`, `projects.comment_added`,
`projects.project_created`, `projects.project_updated`, `projects.project_update_posted`, `projects.cycle_started`,
`projects.cycle_completed`.

## Outgoing webhooks

Team settings → Integrations. JSON `POST` with `{"event", "app": "projects", "sent_at", "data"}` and
`X-Pocket-Event`; with a secret, `X-Pocket-Signature: sha256=<hmac of the body>`. Events: `issue.created`,
`issue.updated`, `issue.completed`, `issue.deleted`, `comment.created`, `project.created`, `project.updated`,
`project.update_posted`, `cycle.completed`, `ping`; `*` for all or a prefix like `issue.*`. Three tries with
back-off; the last status shows in settings. Handy for n8n.

## Forgejo, Gitea and GitHub

Team settings → Integrations shows an address `https://projects…/hooks/git/<secret>`. Add it as a webhook (JSON;
push and pull request events). Then:

- A commit or pull request that mentions `WEB-12` (message, title, body or branch name) is attached to the issue,
  with its state (open, draft, merged, closed).
- `fixes WEB-12` (also close/closes/resolve/resolves/complete…) completes the issue when the commit reaches the
  default branch, or when the pull request is merged. A branch named after the issue (copy it from the issue menu,
  `ab/web-12-fix-login`) counts too.
- Opening a pull request moves an issue that has not started to the team's review state (a started state whose
  name contains "review", else the first started state).

Only the team's own identifiers are touched. Rotate the address if it leaks.

### Releases: tested, live on production, users told

Team settings → **Releases** switches on a Releases tab for the team. A release published in the chosen GitHub
repository (`owner/name`) is a push to production; its tag is the version. The release arrives through the git
webhook (tick **Releases** on it) or, for a box GitHub can't reach, by asking GitHub every 3 minutes with the
team's token (also **Check GitHub now** on the tab). Its issues are the pull requests merged between the
previous release and this one (`Merge pull request #N` and squash `(#N)` commits) that are attached to issues,
plus issue IDs in the merged branch names and commit titles. An issue with sub-issues is released (and tested)
once all its not canceled sub-issues are. Each new release goes to the chosen Slack channel: "New release on
production – v3.17.1 (9 Dec 2026, 16:40). These issues are now live: …", with how many are done but not live yet.

On the issue, **Tested** is one tick by any member (who and when are kept); **Users told** is only for the
team's announcers (admins when none are chosen) and only once the issue is tested and released. **Requested by**
is a client of the team (and which user there) or Internal. **Read past releases** fills the history from the
repository's last releases without Slack messages.

**Next release** shows what is merged on the development branch (Team settings → Releases; empty = the
repository's default branch) since the last release: its issues, and the merged pull requests that match no
issue. Those, and a past release's pull requests without an issue, can be linked to an issue (it is live at once
if the release carried it) or ignored; Dependabot and Renovate pull requests are ignored by themselves. An issue
that ships without a release (config, docs, a meeting) is ticked **No release needed**, or carries one of the
labels chosen in settings; it leaves the lists and doesn't hold back its parent. A done issue with no pull
request shows **No PR linked**, with *Link its pull request…* (a number or address).

### Pull request status without webhooks

When Pocket Projects is reachable only privately, GitHub cannot deliver webhooks. Team settings → Integrations →
**Pull request status** takes a GitHub token (fine-grained, *Pull requests: Read-only* on the team's repositories,
or a classic token with `repo`); it is stored for the team and only its last four characters are shown again.
Every 5 minutes (or **Check now**) open and draft GitHub pull requests attached to the team's issues are read from
the GitHub API and their state updated (draft, open, merged, closed). A merged pull request completes the issue
when it was linked explicitly (`POST /issues/{ref}/pull-requests`, the `pocket_projects_link_pr` tool) or when
its branch carries the identifier. A token GitHub refuses marks the pull request with a warning instead of
failing the job.

`POST /api/v1/issues/{ref}/pull-requests {url, title?, number?, branch?, repo?}` attaches a pull request (GitHub
`/pull/N` or Forgejo/Gitea `/pulls/N` addresses), the same row a webhook would update, and moves the issue to
review. Pocket apps may call it with the `projects:write` link.

## Calendar feed

Settings → Calendar feed: a secret `webcal://` address with your issues' due dates, and the milestones and target
dates of your projects, for any calendar app (iPhone, Google, Thunderbird, Pocket Calendar subscriptions).

## Import and export

- CSV import per team (Linear, Jira and GitHub exports, or any CSV with a Title column): status mapped by name,
  else by meaning (done/closed → completed…), priority by name (Urgent/Highest… Low/Lowest), assignee by email or
  name, labels created as needed, projects by name (created when missing), parents by the file's own IDs (the old
  identifier keeps working as an alias). `?dry_run=1` shows the detected columns first.
- CSV export of any issue list (`/api/v1/export/issues.csv` with the same filters as `/issues`).
- A whole team as JSON (`/api/v1/teams/{key}/export.json`): workflow, labels, members, projects with milestones,
  cycles, templates and every issue with comments, relations and history.
