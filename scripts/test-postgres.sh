#!/usr/bin/env bash
# Run fresh storage contracts in separate schemas of an existing disposable database.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ ${PRESSPROUT_TEST_DISPOSABLE:-} != 1 || ! ${PGDATABASE:-} =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
  echo 'Set PGDATABASE to a disposable database name and PRESSPROUT_TEST_DISPOSABLE=1.' >&2
  exit 2
fi
manifest=scripts/storage-fresh.txt
selected=("$@")
if (( ! $# )); then
  mapfile -t selected < "$manifest"
fi
package=./internal/storage
if (( $# == 1 )); then
  case "$1" in
    TestRemoteMCPWorkflowContract) package=./internal/app ;;
    TestScheduleOperationsHTTPMCPContract|TestMailTemplatesHTTPContract) package=./internal/httpapi ;;
  esac
fi
for name in "${selected[@]}"; do
  if [[ $package == ./internal/storage ]] && ! grep -Fxq -- "$name" "$manifest"; then
    echo "Unknown fresh contract: $name" >&2
    exit 2
  fi
done

binary=$(mktemp)
schema=
fixture_sql() {
  PGOPTIONS='-c client_min_messages=warning' psql -Xq -v ON_ERROR_STOP=1 -c "$1"
}
release_fixture() {
  if [[ -n $schema ]]; then
    fixture_sql "DROP SCHEMA $schema CASCADE"
    schema=
  fi
}
cleanup() {
  unlink "$binary"
  release_fixture
}
trap cleanup EXIT
go test -tags pressprout_test_schema -c -o "$binary" "$package"
failed=0
export PRESSPROUT_TEST_DATABASE="$PGDATABASE" PRESSPROUT_TEST_ENGINE=postgres
for name in "${selected[@]}"; do
  candidate="ps_test_${BASHPID}_${RANDOM}_${RANDOM}"
  fixture_sql "CREATE SCHEMA $candidate"
  schema=$candidate
  export PRESSPROUT_TEST_SCHEMA="$schema"
  export PRESSPROUT_TEST_DSN="dbname=$PGDATABASE search_path=$schema"
  if result=$("$binary" -test.run="^${name}$" -test.v) &&
     grep -q "^--- PASS: $name " <<< "$result" && ! grep -q -- '--- SKIP:' <<< "$result"; then
    echo "$name passed"
  else
    echo "$result"
    failed=1
  fi
  release_fixture
done
exit "$failed"
