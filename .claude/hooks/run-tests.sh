#!/usr/bin/env bash
# PostToolUse hook: after an edit to the app or its tests, run test.html in headless Chrome.
# Exit 2 sends the failing lines back to Claude.
f=$(jq -r '.tool_input.file_path // empty')
case "$f" in *programme-plan.html|*test.html) ;; *) exit 0 ;; esac

cd "$CLAUDE_PROJECT_DIR" || exit 0
profile=$(mktemp -d)  # fresh profile keeps real saved plans out of the test
trap 'rm -rf "$profile"' EXIT
out=$(google-chrome --headless=new --allow-file-access-from-files --user-data-dir="$profile" \
  --virtual-time-budget=3000 --dump-dom "file://$PWD/test.html" 2>/dev/null | sed -n '/<pre/,/<\/pre>/p')

grep -q 'ALL PASS' <<<"$out" && exit 0
echo "test.html failed after editing $f:" >&2
grep -E 'FAIL|FAILED|crashed' <<<"$out" >&2 || echo "no test output (did Chrome run?)" >&2
exit 2
