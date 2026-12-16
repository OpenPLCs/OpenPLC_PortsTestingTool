#!/usr/bin/env bash
# Every check of this repo that needs no board. No arguments shows a menu.
#
#   TestCase/test.sh all     every step
#   TestCase/test.sh quick   every step but T4-02 (the browser run, a few minutes)
#   TestCase/test.sh go-test | go-vet | t4-01 | t4-05 | t4-02
#
# Case definitions: $PROD/docs/engineering/HOW-TO-RUN-PORTTOOL-TESTS.md.
# Exit 0 = everything that ran passed, 1 = a step failed, 2 = bad usage.
#
# Every run writes its result, dated and with the commits it built from, to
# Output/selfcheck/<YYYYMMDD-HHMMSS>.json (the last 30 are kept), in the format
# OpenPLC_Test's selfcheck writes. The docs' status check (P7) reads it: a case
# the status table marks as passing whose latest run here failed is reported there.
cd "$(dirname "$0")/.." || exit 1
results=()
failed=0
r_id=() r_name=() r_state=()
started_stamp=$(date +%Y%m%d-%H%M%S)

step() { # id, what it proves, command...
  local id="$1" what="$2"
  shift 2
  echo
  echo "===== $id  $what"
  local state=PASS
  if "$@"; then
    results+=("$id  PASS  $what")
  else
    results+=("$id  FAIL  $what")
    failed=$((failed + 1))
    state=FAIL
  fi
  r_id+=("$id") r_name+=("$what") r_state+=("$state")
}

# ISO 8601 with the UTC offset (+08:00); BSD date has no %:z.
now_iso() { local z; z=$(date +%z); echo "$(date +%Y-%m-%dT%H:%M:%S)${z:0:3}:${z:3:2}"; }
json_str() { local s=${1//\\/\\\\}; printf '"%s"' "${s//\"/\\\"}"; }
# HEAD of a repo, "+dirty" when its work tree has changes; nothing when it is not a clone.
commit_of() {
  local head
  head=$(git -C "$1" rev-parse --short=12 HEAD 2>/dev/null) || return 0
  [ -n "$(git -C "$1" status --porcelain --untracked-files=no 2>/dev/null)" ] && head="$head+dirty"
  echo "$head"
}
write_result() { # the dated result file P7 reads
  local dir=Output/selfcheck i c sep commits="" steps="" boot
  mkdir -p "$dir" || return 1
  c=$(commit_of .); [ -n "$c" ] && commits="\"PORTTOOL_REPO\": \"$c\""
  # T4-01 compiles the fixture source in $BOOT.
  boot=$(go run ./tools/ptbuild get BOOT_REPO 2>/dev/null) && c=$(commit_of "$boot") && [ -n "$c" ] \
    && commits="$commits${commits:+, }\"BOOT_REPO\": \"$c\""
  for i in "${!r_id[@]}"; do
    local cases="" ids
    ids=$(printf '%s %s\n' "${r_id[$i]}" "${r_name[$i]}" | grep -oE 'T[0-9]-[0-9]{2}[a-z]?' | sort -u)
    for c in $ids; do cases="$cases${cases:+, }\"$c\""; done
    steps="$steps$sep    {\"id\": $(json_str "${r_id[$i]}"), \"name\": $(json_str "${r_name[$i]}"), \"state\": \"${r_state[$i]}\", \"note\": \"\", \"cases\": [$cases]}"
    sep=$',\n'
  done
  printf '{\n  "schema": 1,\n  "entry": %s,\n  "started_at": "%s",\n  "ended_at": "%s",\n  "commits": {%s},\n  "steps": [\n%s\n  ]\n}\n' \
    "$(json_str "OpenPLC_PortsTestingTool TestCase/test.sh $pick")" "$started_at" "$(now_iso)" "$commits" "$steps" \
    > "$dir/$started_stamp.json" || return 1
  local old=("$dir"/????????-??????.json)  # sorted by name = by date
  for ((i = 0; i < ${#old[@]} - 30; i++)); do rm -f "${old[$i]}"; done
  echo "result written to $dir/$started_stamp.json"
}
started_at=$(now_iso)

go_test() { step GO-TEST "Go unit and integration tests, panel dictionary included (T4-04 too)" go test -count=1 ./...; }
go_vet()  { step GO-VET  "go vet over the whole module" go vet ./...; }
t4_01_run() {
  local cc
  cc=$(go run ./tools/ptbuild get HOST_CC) || return 1
  CGO_ENABLED=1 CC="$cc" go test -race -count=1 -v ./TestCase/host/porttool_caps/ -args -build
}
t4_01()   { step T4-01   "port tool protocol contract (real porttool.c, then the Go parser)" t4_01_run; }
t4_05()   { step T4-05   "the step-6 demo speaks the fixture protocol (one Go test, both boards)" go test -count=1 -v ./TestCase/host/porttool_demo/ -args -build; }
# T4-02 drives the built PortTool and the simulated board, so both are rebuilt
# first: a stale one would test yesterday's code. The PortTool goes to a separate
# folder (--out), not the delivered Output/bin/<os>/, so a person's running
# PortTool is never overwritten or locked; the harness runs it as a test
# instance, which stands beside a running PortTool (decision 214).
t4_02_run() {
  local os=windows ext=
  case "$(uname -s)" in Linux) os=linux ;; Darwin) os=darwin; [ "$(uname -m)" = arm64 ] && os=darwin-arm64 ;; esac
  [ "$os" = windows ] && ext=.exe
  local out="Output/build/t4-02"
  bash start.sh tool --os "$os" --out "$out" >/dev/null && bash start.sh sim >/dev/null || { echo "could not build PortTool or the simulated board"; return 1; }
  go run ./TestCase/host/porttool_panel --port sim --exe "$out/PortTool$ext"
}
t4_02()   { step T4-02   "the panel clicked through in a real browser, against the simulated board" t4_02_run; }

pick="$1"
if [ -z "$pick" ]; then
  echo
  echo "  What to run?"
  echo "    1) all"
  echo "    2) quick  (all but T4-02)"
  echo "    3) go test ./..."
  echo "    4) go vet ./..."
  echo "    5) T4-01"
  echo "    6) T4-05"
  echo "    7) T4-02  (browser, simulated board)"
  echo
  read -r -p "  Choose [1-7, Enter=2]: " n || exit 2
  case "${n:-2}" in
    1) pick=all ;; 2) pick=quick ;; 3) pick=go-test ;; 4) pick=go-vet ;;
    5) pick=t4-01 ;; 6) pick=t4-05 ;; 7) pick=t4-02 ;; *) echo "no such item: $n"; exit 2 ;;
  esac
fi

case "$pick" in
  all)     go_test; go_vet; t4_01; t4_05; t4_02 ;;
  quick)   go_test; go_vet; t4_01; t4_05 ;;
  go-test) go_test ;;
  go-vet)  go_vet ;;
  t4-01)   t4_01 ;;
  t4-05)   t4_05 ;;
  t4-02)   t4_02 ;;
  *) echo "usage: TestCase/test.sh [all|quick|go-test|go-vet|t4-01|t4-05|t4-02]"; exit 2 ;;
esac

echo
echo "===== summary"
printf '%s\n' "${results[@]}"
write_result || echo "could not write the result file"
[ "$failed" -eq 0 ] || { echo "$failed step(s) failed"; exit 1; }
echo "host-side checks pass"
