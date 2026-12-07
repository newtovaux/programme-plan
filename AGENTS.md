# Guide for agents: amending a programme plan

This guide is for AI agents that produce or edit JSON for **Programme Plan**, a single-file planning tool (`programme-plan.html`). A person loads your JSON through the app's File menu. You never touch the app's storage directly.

The authoritative specification is the comment at the top of `programme-plan.html`. If this guide and that comment disagree, the comment wins.

## Pick the right route

| You want to… | Produce | The person uses |
|---|---|---|
| **Add** new activities, milestones or workstreams | A **snippet** (format A) | File → Add from JSON… |
| **Add** activities or milestones to **one named workstream** | A bare **list of items** (format C) | Click the workstream's name → Add items from JSON… |
| **Change or delete** existing items, or restructure the plan | A **full plan** (format B), edited from their export | File → Import JSON… (replaces the whole plan) |

Add from JSON (formats A and C) only ever adds. It cannot update or remove an existing item, and adding the same snippet twice creates duplicates. To change anything that already exists, you need format B.

### Workflow for changing an existing plan

1. Ask the person to use **File → Export JSON** and give you the file. Do not rebuild the plan from memory or from a screenshot.
2. Edit that JSON. Keep every existing `id` exactly as it is. Change only what was asked.
3. Return the **whole** edited plan as one JSON document.
4. Tell the person to use **File → Import JSON…**. This replaces their plan, so say so, and say what you changed. If they have edited the plan since the export, those edits are lost, so ask them to re-export if time has passed.

Importing a file also counts as a backup in the app, so a reminder to export first is only needed when their current plan has newer changes.

## Rules that apply to both formats

- Plain JSON only: double quotes, no comments, no trailing commas, no text around it that the person would have to strip. Put it in one code block.
- Dates are `"YYYY-MM-DD"` and must be real calendar dates (not `2027-02-30`).
- `type` is `"activity"` or `"milestone"`.
  - An **activity** has `start` and `end`. `end` is its **last day, inclusive**, and must not be before `start`. A one-day activity has `end` equal to `start`.
  - A **milestone** has `start` only, which is its date. Leave `end` out.
- `status` (optional, default `"notstarted"`): `"notstarted"`, `"ontrack"`, `"atrisk"`, `"offtrack"` or `"complete"`. Setting `"complete"` shows 100% whatever `pct` says.
- `pct` (optional, activities only): a number from 0 to 100.
- `owner` and `notes` (optional): plain text. Keep notes short.
- `tags` (optional): a list of up to 20 labels, each 1 to 30 characters, with no commas and no leading or trailing spaces, such as `["Phase 2", "Regulatory"]`. Tags differing only in capitals are treated as the same tag. Reuse the plan's existing tags instead of inventing near-duplicates.
- `color` (optional on snippets, required on full-plan workstreams): `"#rrggbb"`, six hex digits.
- Dependencies are **finish-to-start**: an item cannot start until each predecessor finishes.
  - They must not form a loop, including an item depending on itself.
  - The app only warns about a clash, it does not move anything. An activity that follows an activity should start the day **after** the predecessor's `end`. A milestone may share the predecessor's last day.
  - Do not schedule an item before its predecessor ends unless the person asked for that.
- Item order in the file does not matter. The app sorts by date.

## Format A: snippet (Add from JSON)

```json
{
  "workstreams": [
    {
      "name": "Delivery",
      "color": "#3f7d5a",
      "items": [
        { "id": "pilot", "type": "activity", "name": "Pilot in two areas",
          "start": "2027-02-01", "end": "2027-03-31", "owner": "Delivery Lead",
          "tags": ["Phase 2"], "dependsOn": ["Build phase 1"] },
        { "type": "milestone", "name": "Pilot complete", "start": "2027-03-31",
          "dependsOn": ["pilot"] }
      ]
    }
  ]
}
```

- `workstreams[].name` is required. It is matched to an existing workstream **by name, ignoring capitals**. No match creates a new workstream, and only then is `color` used. An existing name adds to that workstream, so copy names exactly from the export when you mean an existing one.
- Items need `type`, `name` (non-empty) and `start`. Activities also need `end`.
- Items have no permanent id yet. `id` in a snippet is only a **local reference** so other items in the same snippet can depend on it. The app generates real ids on import.
- Each `dependsOn` entry (`deps` is accepted too) is one of:
  1. a local `id` from this snippet;
  2. the id of an item already in the plan (from the export);
  3. the exact name of an item, in the snippet or the plan. A name must match **exactly one** item, otherwise the whole snippet is refused. Prefer ids when names repeat.
- The whole snippet is checked first. If anything is wrong **nothing** is added, and the message names the item. Tell the person to paste the message back to you if that happens.

## Format C: items for one workstream

Use this when the person has chosen a workstream and only wants new activities or milestones in it. It is the same as format A without the workstream wrapper.

```json
[
  { "id": "pilot", "type": "activity", "name": "Pilot in two areas",
    "start": "2027-02-01", "end": "2027-03-31", "owner": "Delivery Lead" },
  { "type": "milestone", "name": "Pilot complete", "start": "2027-03-31", "dependsOn": ["pilot"] }
]
```

- The body is a JSON list of items, or `{ "items": [ … ] }`. Do **not** include `workstreams`, a workstream `name` or a `color`: the items go to the workstream the person opened, whatever it is called, and a body with `workstreams` is refused.
- Every item rule from format A applies, including `dependsOn` (a local `id`, an existing item's id, or an exact, unique name; links to items in other workstreams are fine), and the all-or-nothing check.
- Items are only added, never updated, so this cannot change an existing item either.

## Format B: full plan (Import JSON)

This is exactly what File → Export JSON writes.

```json
{
  "name": "Programme name",
  "zoom": "month",
  "workstreams": [
    {
      "id": "ws-delivery",
      "name": "Delivery",
      "color": "#3f7d5a",
      "collapsed": false,
      "items": [
        { "id": "a1", "type": "activity", "name": "Build phase 1",
          "start": "2027-01-10", "end": "2027-03-05",
          "status": "ontrack", "pct": 40, "owner": "Supplier",
          "tags": ["Phase 1"], "notes": "", "deps": [] },
        { "id": "m1", "type": "milestone", "name": "Go-live",
          "start": "2027-03-15", "deps": ["a1"] }
      ]
    }
  ],
  "templates": [
    { "id": "tpl-release", "name": "Standard release", "color": "#7a4f9a",
      "items": [
        { "ref": "i0", "type": "activity", "name": "Build", "offset": 0, "days": 20,
          "owner": "Dev lead", "tags": ["Release"], "notes": "", "deps": [] },
        { "ref": "i1", "type": "milestone", "name": "Release", "offset": 30, "deps": ["i0"] }
      ]
    }
  ]
}
```

- Every workstream and item needs an `id`: 1 to 40 characters from `A-Z a-z 0-9 _ -`. Ids must be **unique across the whole plan**, items and workstreams each.
- `deps` lists **item ids only**, never names.
- `zoom` is optional: `"week"`, `"month"` or `"quarter"`. `collapsed` is optional.
- Workstreams appear in the order listed. Reorder the array to reorder them.
- **`templates` is part of the plan. Keep it.** It is a list of reusable workstreams that people add with File → Add from template. When you edit an exported plan, return the `templates` array unchanged unless you were asked to change it. If you leave it out, Import JSON replaces the plan's templates with none, and the person loses them.

### Templates

A template is a workstream with **relative** dates, so it can be added to a plan from any start date.

- `id` (unique among templates, same characters as other ids), `name` (non-empty), `color` (`#rrggbb`) and `items` are required.
- Each template item needs `ref`, `type`, `name` and `offset`, and activities also need `days`.
  - `ref` is a local id, unique within the template, from `A-Z a-z 0-9 _ -`, 1 to 40 characters.
  - `offset` is a whole number of days from the template's first item. The first item has `offset` 0. It cannot be negative.
  - `days` is an activity's length **minus one**: the item runs from its start to start + `days`. A one-day activity has `days: 0`. Milestones have no `days`.
  - `deps` lists the `ref`s of other items in the **same template**. A link to anything else is refused.
  - `owner`, `notes` and `tags` are optional, with the same rules as plan items.
  - There is no status, `pct` or real date. These are never stored in a template.
- When someone adds a template, the app turns it into a normal workstream with new ids. It starts the first item on the date they choose.
- Templates cannot be added with Add from JSON. They live only in a full plan.

### Editing recipes (format B)

| Task | How |
|---|---|
| Change a date, status, owner, notes or tags | Edit that item's fields. Keep its `id`. For an activity, change `start` and `end` together to keep its length. |
| Rename an item or workstream | Change `name` only. Ids stay the same, so links survive. |
| Move an item to another workstream | Move its object into the other workstream's `items`. Keep the `id` and `deps`. |
| Add an item | Append an object with a **new unique id** (for example `"act-pilot-2"`). |
| Delete an item | Remove it, **and remove its id from every other item's `deps`**. |
| Delete a workstream | Remove it, then remove all its items' ids from every `deps` in the plan. |
| Shift a block of work | Move every affected `start` and `end` by the same number of days, including dependants if the person wants the plan to stay consistent. The app will not do it for them. |
| Add or edit a template | Append to or change an entry in `templates`, following the rules above. Check that its `ref`s and `deps` agree. |
| Mark work complete | Set `"status": "complete"`. You may also set `"pct": 100`. |

## Before you reply, check

1. It is valid JSON that parses, with nothing around it that is not JSON.
2. Every date is real, in `YYYY-MM-DD` form. Every activity has `end >= start`. Milestones have no `end`.
3. Every `status` is one of the five allowed values. Every `pct` is a number from 0 to 100. Every `color` is `#` plus six hex digits.
4. Format B: all ids are unique and match `^[A-Za-z0-9_-]{1,40}$`. Every id in `deps` exists. No item depends on itself, and there is no cycle.
5. Formats A and C: each name used in `dependsOn` matches exactly one item. Format C has no `workstreams` wrapper.
6. Tags are 1 to 30 characters, with no commas, and at most 20 per item.
7. For changes, you kept all existing ids and changed only what was asked.
8. Format B: `templates` is still there and unchanged, unless you were asked to change it. Each template has a unique `id`, non-negative whole-number `offset`s and `days`, unique `ref`s, and `deps` that only name refs in the same template.
9. You have told the person which menu item to use and, for Import, that it replaces their plan.

## Common mistakes

- Giving a snippet to Import JSON, or a full plan to Add from JSON. For one workstream, wrapping the list in `workstreams` (format C takes the bare list). The two are different shapes: Import needs `id` and `color` on every workstream and `id` on every item.
- Using Add from JSON to "update" an item. This creates a duplicate.
- Using names in `deps` in a full plan. They must be ids.
- Setting `end` as the day **after** the last working day. It is inclusive.
- Leaving a deleted item's id in other items' `deps`.
- Dropping the `templates` array when returning an edited plan, which erases the person's templates.
- Writing dates in a template, or putting an activity's end date in `days`. Templates use `offset` and `days` only.
- Regenerating ids on an existing plan. This is harmless to the data, but it makes dependencies from other sources and your own later edits harder to match. Keep ids stable.
- Inventing owners, dates or statuses the person did not give you. Ask, or leave the field out.

## What the app will not do for you

- It never moves dependent items when dates change. It only flags a clash with a red dashed arrow and a ⚠.
- It does not record who changed what, or when an item was completed.
- There is no baseline or undo. The person's safety net is **File → Export JSON** before importing anything.
