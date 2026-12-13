# Programme Plan

A planning tool that runs from one HTML file. The README covers features and use.

## Rules

- Keep it in one file. `programme-plan.html` holds the HTML, the CSS and plain JavaScript. Add no dependencies, no framework and no build step. It must work offline from `file://`. This rule is for the app only: `server/` is a separate Go module (the optional storage API) with its own `go.mod`, dependencies and `Makefile`, and its own rules in `server/README.md`. Don't change the app to depend on it. The server embeds a copy of `programme-plan.html` to serve it; after editing the app run `make -C server sync-web`, or the server's tests fail.
- Functions that `test.html` calls (`checkPlan`, `mergeSnippet`, `reportData`, `save`, `orphans`, `recover`, `searchItems`) must be `function` declarations. A `const` or `let` doesn't appear on `window`, so the test can't reach it.
- Treat imported JSON as untrusted. All checks of it go through `checkPlan()`, which Import JSON and Add from JSON both call. Put new checks there, not in a single caller.
- The comment at the top of `programme-plan.html` specifies the JSON formats for outside agents. Update it whenever the shape of the data changes.
- Saved plans live in `localStorage` under `programme-plan-v1:<file path>`. Changing the key or the data shape strands existing users' plans unless it includes a migration, like the one in `load()`.
- Use `esc()` on any user text before it goes into `innerHTML`.

## Tests

A hook runs `test.html` after every edit to `programme-plan.html` or `test.html`. To run it by hand:

```sh
google-chrome --headless=new --allow-file-access-from-files --user-data-dir="$(mktemp -d)" \
  --virtual-time-budget=3000 --dump-dom "file://$PWD/test.html" | grep -A99 '<pre'
```

New logic gets a test in `test.html`. The tests can't check how things look, so check visual changes in a real browser.
