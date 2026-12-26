#!/usr/bin/env bash
set -euo pipefail

archive=${1:?provide an archive}
commit=${2:?provide the full commit}
checkout=$(mktemp -d)
server=
cleanup() {
  if [[ -n "$server" ]]; then kill "$server" 2>/dev/null || true; wait "$server" 2>/dev/null || true; fi
  find "$checkout" -depth -delete
}
trap cleanup EXIT
tar -xzf "$archive" -C "$checkout"
expected=$(basename "$archive" .tar.gz)
binary="$checkout/$expected/wflab"
scenario="$checkout/$expected/reservation.json"
workspace="$checkout/workspace"
install_dir="$checkout/$expected"
for file in LICENSE THIRD_PARTY_NOTICES.txt INSTALL.md sbom.cdx.json; do test -s "$install_dir/$file"; done
hash=$(shasum -a 256 "$binary" | cut -d' ' -f1)
jq -e --arg hash "$hash" '.bomFormat == "CycloneDX" and .metadata.component.hashes[0].content == $hash and any(.components[]; .name=="modernc.org/sqlite")' "$install_dir/sbom.cdx.json"
"$binary" example --suite | "$binary" qualify - | jq -e '.passed and (.results|length)==9 and .results[1].business=="violated" and .results[2].outcome.status=="failed"'
"$binary" qualify --text "$install_dir/examples/qualification.json" | grep -F 'PASS  "exhaustion"'
expect_exit() {
 local expected_code="$1" actual_code=0
 shift
 "$binary" "$@" > "$checkout/stdout" 2>"$checkout/stderr" || actual_code=$?
 test "$actual_code" = "$expected_code"
 jq -e '.error | length > 0' "$checkout/stderr"
}
jq '.cases[0].expect.violations=[]' "$install_dir/examples/qualification.json" | expect_exit 5 qualify -
expect_exit 2 validate "$install_dir/examples/qualification.json"
expect_exit 1 validate "$checkout/not-found"


case "$(uname -s):$(uname -m)" in
  Darwin:arm64) os=darwin; arch=arm64 ;;
  Linux:x86_64) os=linux; arch=amd64 ;;
  *) echo "Unsupported native test host" >&2; exit 2 ;;
esac

"$binary" version | jq -e --arg commit "$commit" --arg os "$os" --arg arch "$arch" '
  .commit == $commit and .version == "1.0.0" and .os == $os and .arch == $arch and
  .go == "go1.27.5" and .sqlite == "3.54.1" and
  .sqliteSourceId == "2026-10-16 14:45:20 555e07ef33f69a0957d24d8e555b702464a131d6f1607f4c3c1e4551e8e6ca76"
'
"$binary" serve --workspace "$workspace" --port 0 > "$checkout/url" &
server=$!
for _ in {1..50}; do
  [[ -s "$checkout/url" ]] && break
  sleep .1
done
url=$(cat "$checkout/url")
[[ "$url" == http://127.0.0.1:* ]]
curl -qfsS "$url/" > "$checkout/index.html"
grep -F '<title>Workflow Failure Lab</title>' "$checkout/index.html"
curl -qfsS "$url/api/scenarios" | jq -e 'length == 0'
curl -qfsS "$url/api/runs" | jq -e 'length == 0'
"$binary" validate "$scenario" | jq -e '.valid and .steps == 2'
first=$("$binary" run --workspace "$workspace" "$scenario" | jq -er 'select(.outcome.status == "succeeded" and .attempts == 3).id')
jq '.steps[0].policy = "idempotent"' "$scenario" > "$checkout/idempotent.json"
second=$("$binary" run --workspace "$workspace" "$checkout/idempotent.json" | jq -er 'select(.outcome.status == "succeeded").id')
"$binary" list --workspace "$workspace" | jq -e 'length == 2'
"$binary" inspect --workspace "$workspace" --recording "$first" > "$checkout/recording.json"
"$binary" compare --workspace "$workspace" "$first" "$second" |
  tee "$checkout/saved.json" |
  jq -e --arg first "$first" --arg second "$second" '
    .left.id == $first and .right.id == $second and
    (.leftReceipts | length) == 3 and (.rightReceipts | length) == 2 and
    .settings[0].path == "scenario.steps[0].policy"'
"$binary" replay "$checkout/recording.json" | jq -e '.verified'
status=0
"$binary" campaign --trials 2 --seed 42 --output "$checkout/witness" "$scenario" >"$checkout/report.json" || status=$?
test "$status" = 5
jq -e '.verdict == "violated" and .finding.receiptSeqs == [1,2]' "$checkout/report.json"
"$binary" replay "$checkout/witness/recording.json" | jq -e '.verified'
"$binary" check "$checkout/idempotent.json" | jq -e '.verdict == "passed"'

# Export the idempotent run from an independent workspace. A regular file
# blocks both workspace creation and scratch replay during comparison.
other=$("$binary" run --workspace "$checkout/other" "$checkout/idempotent.json" | jq -er .id)
left="$checkout/recording.json"
right="$checkout/other.json"
"$binary" inspect --workspace "$checkout/other" --recording "$other" > "$right"
jq '.steps[0].retryLimit = 0' "$scenario" > "$checkout/no-retry.json"
status=0
"$binary" run --workspace "$checkout/other" "$checkout/no-retry.json" > "$checkout/failure.json" || status=$?
[[ "$status" == 3 ]]
failed=$(jq -er .id "$checkout/failure.json")
"$binary" inspect --workspace "$checkout/other" --recording "$failed" > "$checkout/failed.json"

"$binary" import --workspace "$checkout/import" "$left" | jq -e '.attempts == 3'
jq '.events[1].worker = 99' "$left" | expect_exit 4 replay -
jq '.version=3' "$left" | expect_exit 2 replay -
expect_exit 6 check --recording "$checkout/failed.json"
export WFLAB_WORKSPACE="$left/blocked" TMPDIR="$left/blocked"
"$binary" compare --recordings "$left" "$right" > "$checkout/portable.json"
jq -e --slurpfile saved "$checkout/saved.json" '
  . == ($saved[0] | .leftOutcome = .left.outcome | .rightOutcome = .right.outcome | del(.left, .right)) and
  .attempts == [{"step":"record-notification","left":1,"right":1},{"step":"reserve-stock","left":2,"right":2}] and
  .firstTraceDifference.path == "receipts[1]" and
  .firstTraceDifference.left.result.value == -2 and .firstTraceDifference.right.kind == "receipt_reused"
' "$checkout/portable.json"
"$binary" compare --recordings - "$right" < "$left" | cmp - "$checkout/portable.json"
"$binary" compare --recordings "$left" - < "$left" |
  jq -e '.settings == [] and .firstTraceDifference == null and .leftReceipts == .rightReceipts'
"$binary" compare --recordings "$left" "$checkout/failed.json" |
  jq -e '.rightOutcome.status == "failed" and (.rightReceipts | length) == 1 and
    .attempts[0].right == 0 and .attempts[1].right == 1'
jq '.events[1].token = "edited"' "$left" | "$binary" compare --recordings "$left" - |
  jq -e '.firstTraceDifference.path == "events[1]" and .firstTraceDifference.right.token == "edited"'

expect_compare_error() {
  local expected=$1 status=0
  shift
  "$binary" compare --recordings "$@" > "$checkout/out" 2> "$checkout/err" || status=$?
  [[ "$status" == "$expected" && ! -s "$checkout/out" ]]
  jq -e '.error | length > 0' "$checkout/err"
}
expect_compare_error 2 - - < /dev/null
grep -F 'standard input' "$checkout/err"
expect_compare_error 2 "$left"
expect_compare_error 2 "$left" "$scenario"
jq '.scenario.workers = 0' "$left" | expect_compare_error 2 - "$right"
jq -e '.fields[0].path == "workers"' "$checkout/err"
jq '.engine = "unsupported"' "$right" | expect_compare_error 2 "$left" -
expect_compare_error 2 - "$right" < /dev/null
head -c 16777217 /dev/zero | expect_compare_error 2 "$left" -
grep -F 'exceeds' "$checkout/err"
expect_compare_error 1 "$left" "$checkout/missing.json"
