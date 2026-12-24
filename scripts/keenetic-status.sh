#!/bin/sh
# Use OpenSSH's terminal directly. Only remote stdout goes to the report.
set -eu
umask 077
report=$(mktemp /private/tmp/keenetic-status.XXXXXXXX)
printf 'Report: %s\n' "$report"
printf '%s\n' 'After login, run these commands one at a time:' \
    'show version' 'show system' 'show interface' 'show mws member' 'exit'
ssh -tt -o ForwardAgent=no -o ClearAllForwardings=yes -o ConnectTimeout=5 \
  -o StrictHostKeyChecking=yes -o NumberOfPasswordPrompts=1 \
  -l "${1:-admin}" 192.168.1.1 | tee "$report"
if ! grep -Eiq 'release:|model:|uptime:|interface, name|description:|version:' "$report"; then
    echo 'No recognizable status output. Check the terminal above.' >&2
    exit 1
fi
printf 'Saved %s bytes\n' "$(wc -c <"$report")"
