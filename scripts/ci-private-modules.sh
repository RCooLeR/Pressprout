#!/bin/sh
# Download just the pinned private dependency on a trusted master push.
set -eu
[ "${GITHUB_EVENT_NAME:-}" = push ] && [ "${GITHUB_REF:-}" = refs/heads/master ] || exit 1
: "${AEGRAIL_GATE_READ_KEY:?configure the private-modules environment read key}"
: "${GITHUB_ENV:?run this in GitHub Actions}"
umask 077
key=$(mktemp "${RUNNER_TEMP:?}/gate.XXXXXXXX")
trap 'rm -f -- "$key" "$key.hosts"' EXIT
trap 'exit 1' HUP INT TERM
printf '%s\n' "$AEGRAIL_GATE_READ_KEY" > "$key"
unset AEGRAIL_GATE_READ_KEY
# GitHub's published Ed25519 host key.
echo 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' > "$key.hosts"
export GOPRIVATE=github.com/RCooLeR/AegrailGate
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0="url.git@github.com:RCooLeR/AegrailGate.insteadOf"
export GIT_CONFIG_VALUE_0="https://$GOPRIVATE"
export GIT_SSH_COMMAND="ssh -F /dev/null -i '$key' -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile='$key.hosts'"
go mod download "$GOPRIVATE"
printf 'GOPRIVATE=%s\n' "$GOPRIVATE" >> "$GITHUB_ENV"
