# Programme Plan

A planning tool that runs from a single HTML file. It shows the sequence of activities and milestones in a programme of work, as a timeline grouped into workstreams. It has dependency arrows, RAG status (red, amber, green), filters, a highlight report, and CSV export.

There is nothing to install and no server. It needs no internet connection, because everything lives in `programme-plan.html`.

## Quick start

1. Open `programme-plan.html` in a recent browser (Chrome, Edge, Firefox or Safari from 2024 or later).
2. Rename the programme by clicking its name at the top left.
3. Add a workstream with **+ Workstream**, then add activities (**+ Act**) and milestones (**+ MS**) on its row.
4. Click any activity, milestone or workstream name to edit it.

On first open the app shows example data. Edit or delete it.

## How a plan is organised

```
Programme  (one per file)
└── Workstream          name, colour
    ├── Activity        start and end dates, status, % complete, owner, tags, notes, dependencies
    └── Milestone       a single date, status, owner, tags, notes, dependencies
```

## Features

**Timeline**
- Activities are bars and milestones are diamonds, in date order within each workstream.
- The bar fill shows status and progress: a pale bar for the full length, a solid part for % complete.
- The bar outline is a shade of the workstream colour. Earlier activities are darker, later ones lighter.
- A summary bar on each workstream row shows its overall span.
- Drag a bar or diamond left or right to move it to earlier or later dates. It moves in whole days and keeps its length. While you drag, its row shows the new dates.
- Drag either end of an activity's bar to change its start or end date. The other end stays put, and a bar can't be shorter than one day. The ends shade darker and the pointer changes when you hover over them.
- Drag it up or down onto another workstream's rows to move it there. The target workstream is highlighted while you drag. Within a workstream, items always stay in date order.
- A click without dragging still opens the edit form. You can also change dates and workstream there, which is the keyboard alternative to dragging.
- Zoom by weeks, months or quarters. **Today** scrolls to the current date, which is marked with an orange line.
- The ▸/▾ arrows collapse a workstream to its summary bar. There are also **Collapse all** and **Expand all**.

**Dependencies**
- In an item's edit form, tick the items that must finish before it can start. Links can cross workstreams.
- An arrow runs from the end of each predecessor to the start of the item that depends on it.
- If an item is scheduled to start before its predecessor finishes, its arrow turns red and dashed and a ⚠ appears next to its dates.
- Dependency loops (A after B after A) are refused.

**Status**
- Each item has a status: Not started, On track, At risk, Off track or Complete.
- Activities also have a % complete. Setting the status to Complete sets it to 100%.
- Each item can have an owner.

**Tags**
- Give an item labels such as `Phase 2` or `Regulatory` in its edit form. Separate them with commas. Each tag is up to 30 characters, and an item can have up to 20. Tags that differ only in capitals count as the same tag.
- Tags show beside the item's dates as `#Phase 2`, and Search finds items by tag.
- The **All tags** filter shows items with one tag, or **No tags**. Tags are also a column in both CSV exports.

**Filters** (above the timeline)
- Filter by owner (including "No owner"), by status (including "Not complete"), by tag (including "No tags"), and by a From and To date range.
- **Next 3 months** sets the date range for you. **Clear filters** removes them all.
- Filters are not saved. A printed plan says which filters were on.

**Highlight report** (the **Plan | Report** switch)
- Choose an *As at* date, a look-ahead period of 4, 6, 8 or 12 weeks, and a *Last report* date.
- Headline figures: overall % complete (weighted by duration) and a count of items at each status.
- Sections:
  - *Activities to complete and milestones due in the next 2 weeks*: open activities that end, and open milestones that fall, on or before 14 days after the *As at* date, in date order, with a *When* column ("Overdue by 3 days", "Ends tomorrow", "Due in 9 days"). Items already past their date are included, first. It ignores the look-ahead setting;
  - *Activities to start in the next 2 weeks*: open activities starting from the *As at* date to 14 days after it, in start order, plus any not-started activity whose start date has passed ("Late to start by 5 days"). Activities already under way are not listed. It also ignores the look-ahead setting, so it overlaps *Activities starting* below when that is 2 weeks or more;
  - *Needs attention*, with the reason for each item;
  - *Milestones due*;
  - *Activities starting*;
  - *Completed since last report*.
- Click a row to edit that item. Export the report with **Export report CSV**. The *Why / when* column holds the reason or the due text.

**File menu**

| Item | What it does |
|---|---|
| New Programme… | Replaces the current plan with an empty one, after asking. Export JSON first to keep the old one. |
| Search… | Finds activities and milestones as you type (also **Ctrl+K**, or **⌘K** on a Mac). Every word must appear in the item's name, owner, tags or notes, or its workstream's name. Click a result, or press Enter for the first one, to go to it on the timeline. Search switches to the plan, clears any filter that hides the item and expands its workstream. It then highlights the row and selects it, so pressing Enter opens it for editing. |
| Export JSON | Saves the whole plan. Use it for backups and for sharing. |
| Export CSV | Saves one row per item, for Excel. |
| Add from JSON… | Merges workstreams and items from a JSON snippet into the current plan. See below. |
| Add from template… | Adds a workstream you saved earlier as a template. See below. |
| Import JSON… | Replaces the whole plan with an exported JSON file. |

**Print menu**
- **Print** prints at actual size.
- **Fit to width, A4 landscape** and **Fit to width, A4 portrait** shrink the timeline to fit one page width.
- Ctrl+P always prints at actual size.

**Keyboard**: Tab reaches the rows. Enter or Space opens the edit form. **Ctrl+K** (**⌘K** on a Mac) opens Search, where ↓ and ↑ move between the box and the results.

## Templates

Use a template to repeat a piece of work, such as a standard release or onboarding workstream.

- **Save:** click a workstream's name to edit it, then choose **Save as template**. Saving again under the same name replaces the template.
- **Use:** **File → Add from template…**. Pick the template, name the new workstream, and choose the date its first item should start. Every other date keeps its distance from the first item.
- A template keeps the items' names, owners, tags, notes, lengths and the links between them. It leaves out status and % complete, and any link to an item in a different workstream.
- **Delete** a template in the same dialog. Plans already made from it are not affected.
- Templates are part of the plan. Export JSON includes them, and Import JSON brings back the ones in the file (an older file with none leaves the plan with none). To share a template, export the plan, or copy its `templates` entry into another plan's JSON.
- **New Programme** keeps your templates, so you can reuse them in the next programme.
- Plans saved before this change take any templates saved earlier in this browser the first time they open.

## Where your data is saved

The plan is saved automatically in the browser's local storage. Keep in mind:

- **It belongs to this browser on this computer.** Another browser, another computer or another user won't see it. Use **Export JSON** to back it up or share it.
- **It is tied to the file's location.** Each copy of `programme-plan.html` keeps its own plan. If you **move or rename the file**, it finds no plan at the new location. It then looks for plans saved by the file at other locations in this browser and offers to open a copy of each one. Choose **Cancel** to start with example data instead.

  The safest way to move the file:
  1. **File → Export JSON**.
  2. Move the file.
  3. Open it and use **File → Import JSON…**.

- **Clearing browsing data deletes the plan.** Export regularly. If the plan has changed since your last export and 14 days have passed, an amber reminder appears above the timeline. Use **Export JSON now**, or **Remind me in a week**. Importing a file counts as an export. The reminder dates are kept in the browser and not in the plan.
- If the browser can't save (its storage is full or blocked), a red warning appears above the timeline. Use **Export JSON** straight away to keep your changes.
- If the plan is open in two tabs, saving in one tab updates the other.

## Adding work from JSON (including from an AI agent)

**File → Add from JSON…** takes a snippet like this:

```json
{
  "workstreams": [
    {
      "name": "Delivery",
      "items": [
        { "id": "pilot", "type": "activity", "name": "Pilot in two areas",
          "start": "2027-02-01", "end": "2027-03-31", "owner": "Delivery Lead",
          "dependsOn": ["Build phase 1"] },
        { "type": "milestone", "name": "Pilot complete", "start": "2027-03-31",
          "dependsOn": ["pilot"] }
      ]
    }
  ]
}
```

- Workstreams are matched by name, ignoring capitals. An unmatched name creates a new workstream.
- Items are always added as new, so adding the same snippet twice creates duplicates.
- Each `dependsOn` entry can be one of:
  - a local `id` given to another item in the same snippet;
  - the id of an item already in the plan;
  - the exact name of an item (it must match exactly one).
- Dates are `YYYY-MM-DD`. An activity's `end` is its last day. A milestone has `start` only.
- The whole snippet is checked first. If anything is wrong, nothing is added and the message says which item is the problem.

**Adding items to one workstream:** click the workstream's name and choose **Add items from JSON…**. Paste a list of activities and milestones, or `{ "items": [ … ] }`, with the same item fields as above. They are added to that workstream, whatever its name, and `dependsOn` works as before. Nothing is added if anything is wrong.

```json
[
  { "type": "activity", "name": "Pilot in two areas", "start": "2027-02-01", "end": "2027-03-31" },
  { "type": "milestone", "name": "Pilot complete", "start": "2027-03-31", "dependsOn": ["Pilot in two areas"] }
]
```

**For AI agents**, `AGENTS.md` explains which format to use, how to amend an existing plan, and a checklist to run before replying. Point the agent at it.

**The full specification** of both formats, the snippet and the full export, is in a comment at the very top of `programme-plan.html`. It lists every field, the allowed values and the rules. To have another AI agent generate work for the plan:

> Read the JSON format comment at the top of `programme-plan.html`, then produce a **format A snippet** for the following activities: …

Paste the result into **Add from JSON…**.

## Saving to a server (optional)

The app works fine on its own. If you run a Programme Plan server (see [`server/`](server/README.md)), **File → Server…** can also keep a copy of the plan there and save to it automatically.

- **Connect:** enter the server's address (a URL such as `https://plan.example.com`, or an IP such as `192.168.1.20:8090`) and a token. The token comes from whoever runs the server (`planserver token create`). The app checks them before saving anything.
- **Choose a plan:** create a new server plan from the current one (the default), or pick an existing plan, which replaces the plan in this browser.
- **Autosave:** a few seconds after you stop editing, the plan is saved to the server as a new version. A cloud icon next to the programme name shows the state: saved, saving, unreachable, or a problem that needs you. Hover over it for details, or click it to open the dialog.
- **The browser copy is always kept.** Every change is written to local storage first, then sent. If the server is offline, changes wait and are sent when it is back.
- **If the server has a newer version** than the one this browser last saved (someone else saved, or you used another browser), autosave stops and a banner asks: **Keep mine** saves yours on top as a new version, **Load the server's version** replaces the plan here. Nothing is overwritten without your choice.
- **Disconnect** in the same dialog stops sending. The plan stays on the server and in this browser.
- The address, token and last saved version are kept in this browser, apart from the plan. They are not in exports, and saving to the server does not count as an export for the backup reminder or the unsaved-changes icon. The token is stored unencrypted, like the plan, so only connect on a computer you trust.
- The server must allow your page: set its `CORS_ORIGINS` to `null,file://` if you open the file from disk, or to the page's address if it is hosted. A page served over https can't use a plain http server.
- **Renaming the programme** renames the plan on the server too, right after the plan is saved. When you pick an existing plan, the server keeps its own name until you rename the programme here.

## Limitations

- One programme per file, saved in one browser, optionally also to a server. There is no live shared editing: if two people save, the second is asked what to do (see above), or pass Export JSON files around.
- Dependencies only warn. Moving an activity, by dragging or in its form, doesn't move the items that depend on it.
- *Completed since last report* is approximate. The app doesn't record when something was marked complete, so it uses the item's end date.
- There is no baseline, slippage tracking or change history yet.
- Fit-to-width printing assumes A4 paper with 10 mm margins.
- The report settings and the filters are not saved between sessions.

## For developers

- **One file:** `programme-plan.html` holds the HTML, the CSS and plain JavaScript. There is no build step, no framework and no dependencies.
- **Data:** one `state` object, saved to `localStorage` under the key `programme-plan-v1:<file path>`. Its shape is the same as Export JSON (format B in the top-of-file comment).
- **Validation:** `checkPlan()` checks every imported value, tags included, that ends up in the page or in date calculations. It also checks that ids are unique and that dependencies have no loops. Imported files are treated as untrusted. Both **Import JSON** and `mergeSnippet()` (Add from JSON) run it before anything is saved.
- **Drawing:** `render()` builds the timeline and `drawDeps()` draws the arrows as SVG over it. `renderReport()` builds the report.
- **Server sync:** `serverConnect()`, `syncNow()` and friends. The link lives under `programme-plan-server-v1:<file path>`, never in `state`. `test.html` replaces `fetch` with a fake server to test it.
- **Tests:** `test.html` loads the app in an iframe and checks `checkPlan`, `mergeSnippet`, `reportData`, tags, templates, the backup reminder, server sync, the warning shown when saving fails, and plan recovery. Run it from this folder:

  ```sh
  google-chrome --headless=new --allow-file-access-from-files --user-data-dir="$(mktemp -d)" \
    --virtual-time-budget=3000 --dump-dom "file://$PWD/test.html" | grep -A99 '<pre'
  ```

  The last line says `ALL PASS` or how many tests failed. The test functions must be `function` declarations, so that the test can reach them on `window`.
