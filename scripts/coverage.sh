#!/usr/bin/env bash
# The tests with the race detector and the coverage threshold of CI: 90 % of statements, the entry
# point (main.go), the generated code (mocks, gen) and the contract suites below left out.
set -euo pipefail

threshold=90
# The files of the contract suites, run by the tests of each implementation, under internal/: a fake
# or a helper beside them counts. A new suite is added here and in docs/conventions/testing.md.
suites=(
  agent/agenttest/agenttest.go
  autostart/autostarttest/autostarttest.go
  capture/capturetest/filter.go
  capture/capturetest/queue.go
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

excluded='^github\.com/hubloo/remember/main\.go:|/mocks/|/gen/'
# The bash of macOS, 3.2, refuses "${suites[@]}" on an empty list under set -u.
for suite in ${suites[@]+"${suites[@]}"}; do
  excluded+="|/internal/${suite//./\\.}:"
done

go test -race -covermode=atomic -coverprofile=coverage.out.raw ./...
grep -vE "${excluded}" coverage.out.raw >coverage.out
total="$(go tool cover -func=coverage.out | awk '/^total:/ { sub("%", "", $3); print $3 }')"
echo "coverage: ${total}% of statements (threshold ${threshold}%)"
awk -v total="$total" -v threshold="$threshold" 'BEGIN { exit !(total + 0 >= threshold) }' || {
  echo "coverage below ${threshold}%: test what the change added" >&2
  exit 1
}
