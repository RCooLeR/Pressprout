#!/bin/sh
# Lets Go read the private github.com/RCooLeR/AegrailGate module in CI. The Actions secret
# AEGRAIL_GATE_DEPLOY_KEY holds the private half of a read-only deploy key of that repository;
# only that module's URL is routed through SSH, so every other module still comes from the proxy.
set -eu
: "${AEGRAIL_GATE_DEPLOY_KEY:?set the AEGRAIL_GATE_DEPLOY_KEY secret}"
: "${GITHUB_ENV:?run this in GitHub Actions}"
install -d -m 700 "$HOME/.ssh"
umask 077
printf '%s\n' "$AEGRAIL_GATE_DEPLOY_KEY" > "$HOME/.ssh/aegrail_gate"
# GitHub's published Ed25519 host key.
echo 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' >> "$HOME/.ssh/known_hosts"
git config --global url."git@github.com:RCooLeR/AegrailGate".insteadOf "https://github.com/RCooLeR/AegrailGate"
git config --global core.sshCommand "ssh -i $HOME/.ssh/aegrail_gate -o IdentitiesOnly=yes"
echo "GOPRIVATE=github.com/RCooLeR/AegrailGate" >> "$GITHUB_ENV"
