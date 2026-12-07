#!/usr/bin/env bash
# The tests with the race detector and the coverage threshold of CI: 90 % of statements, the entry
# point (main.go), the generated code (mocks, gen) and the contract suites below left out.
#
#   scripts/coverage.sh               every package, then the threshold (make test)
#   scripts/coverage.sh test <group>  the packages of a group, their profile in coverage/<group>.out
#   scripts/coverage.sh check         the threshold over the profiles of every group in coverage/
#
# CI tests the groups side by side, each in a job of its own, then checks the threshold over their
# profiles together: the same packages, the same threshold, as make test.
set -euo pipefail

threshold=90
# The files of the contract suites, run by the tests of each implementation, under internal/: a fake
# or a helper beside them counts. A new suite is added here and in docs/conventions/testing.md.
suites=(
  agent/agenttest/agenttest.go
  autostart/autostarttest/autostarttest.go
  capture/capturetest/filter.go
  capture/capturetest/queue.go
  credential/credentialtest/credentialtest.go
  download/downloadtest/downloadtest.go
  embedding/embeddingtest/embeddingtest.go
  jobs/jobstest/ledger.go
  jobs/jobstest/work.go
  journal/journaltest/journaltest.go
  keystore/keystoretest/keystoretest.go
  knowledge/knowledgetest/knowledgetest.go
  mcp/mcptest/mcptest.go
  model/modeltest/modeltest.go
  person/persontest/persontest.go
  project/projecttest/projecttest.go
  search/searchtest/searchtest.go
  secret/secrettest/secrettest.go
  session/sessiontest/sessiontest.go
  store/storetest/storetest.go
  transport/transporttest/transporttest.go
)

# The groups of packages of CI, a name then packages on each line, a group taking every line of its
# name: the packages whose tests take longest apart, so that no job waits for all of them, and the
# others spread so that each job takes about as long. The group rest holds every package the
# others do not, so that none is ever left out; .github/workflows/ci.yml runs each group.
groups=(
  'hook ./internal/hook/... ./internal/client/... ./internal/machine/...'
  'capture ./internal/capture/... ./internal/search/... ./internal/person/...'
  'capture ./internal/agent/... ./internal/doctor/...'
  'app ./internal/app/... ./internal/model/... ./internal/knowledge/... ./internal/journal/...'
  'app ./internal/api/...'
)

module=github.com/hubloo/remember

excluded="^${module//./\\.}/main\\.go:|/mocks/|/gen/"
# The bash of macOS, 3.2, refuses "${suites[@]}" on an empty list under set -u.
for suite in ${suites[@]+"${suites[@]}"}; do
  excluded+="|/internal/${suite//./\\.}:"
done

# names prints the names of the groups, rest the last.
names() {
  local group
  for group in "${groups[@]}"; do
    echo "${group%% *}"
  done | awk '!seen[$0]++'
  echo rest
}

# packages prints the packages of the group named $1.
packages() {
  local group name patterns own=() named=()
  for group in "${groups[@]}"; do
    read -r name patterns <<<"$group"
    # shellcheck disable=SC2206 # the patterns of the group, one word each
    if [[ "$name" == "$1" ]]; then
      own+=($patterns)
    else
      named+=($patterns)
    fi
  done
  if [[ "$1" == rest ]]; then
    comm -23 <(go list ./... | sort) <(go list "${named[@]}" | sort)
  elif [[ ${#own[@]} -gt 0 ]]; then
    go list "${own[@]}"
  else
    echo "no group $1: one of $(names | tr '\n' ' ')" >&2
    return 1
  fi
}

# run runs the tests of the packages after $1, which receives their coverage profile.
run() {
  local profile="$1"
  shift
  go test -race -covermode=atomic -coverprofile="$profile" "$@"
}

# check checks the threshold over the coverage profiles given, merged into coverage.out. Their
# files are named from the root of the module, so that go tool cover reads them without loading
# the packages.
check() {
  {
    head -n 1 "$1"
    for profile in "$@"; do
      tail -n +2 "$profile"
    done
  } | grep -vE "${excluded}" | sed "s|^${module}/|./|" >coverage.out
  local total
  total="$(go tool cover -func=coverage.out | awk '/^total:/ { sub("%", "", $3); print $3 }')"
  echo "coverage: ${total}% of statements (threshold ${threshold}%)"
  awk -v total="$total" -v threshold="$threshold" 'BEGIN { exit !(total + 0 >= threshold) }' || {
    echo "coverage below ${threshold}%: test what the change added" >&2
    exit 1
  }
}

case "${1:-}" in
  '')
    run coverage.out.raw ./...
    check coverage.out.raw
    ;;
  test)
    [[ $# -eq 2 ]] || { echo "usage: $0 test <group>" >&2; exit 2; }
    list="$(packages "$2")"
    mkdir -p coverage
    # shellcheck disable=SC2086 # one package a line
    run "coverage/$2.out" $list
    ;;
  check)
    profiles=()
    for name in $(names); do
      profiles+=("coverage/$name.out")
    done
    for profile in "${profiles[@]}"; do
      [[ -f "$profile" ]] || { echo "$profile is missing: every group runs before the check" >&2; exit 1; }
    done
    check "${profiles[@]}"
    ;;
  *)
    echo "usage: $0 [test <group> | check]" >&2
    exit 2
    ;;
esac
