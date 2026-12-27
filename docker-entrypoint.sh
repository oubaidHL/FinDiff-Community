#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# FinDiff never serves as root. It starts as root only long enough to make the data directory
# writable for the unprivileged user: volumes created by images before 1.1 are owned by root, and
# without this step an upgrade fails with "attempt to write a readonly database".
set -e
BIN=/usr/local/bin/findiff
DATA="${FINDIFF_DATA_DIR:-/data}"

if [ "$(id -u)" = "0" ]; then
  mkdir -p "$DATA"
  # Walk the tree only when something in it is not ours, so a normal start stays instant
  # even with a large dumps folder.
  if [ "$(stat -c %u "$DATA")" != "10001" ] || [ -n "$(find "$DATA" ! -user findiff 2>/dev/null | head -n 1)" ]; then
    echo "findiff: fixing ownership of $DATA (it was created by a version that ran as root)"
    chown -R findiff:findiff "$DATA" || echo "findiff: WARNING: could not change ownership of $DATA; if FinDiff cannot write there, make it writable for uid 10001"
  fi
  exec su-exec findiff:findiff "$BIN" "$@"
fi

# Started with --user (or a platform that forces a user): nothing to fix, nothing to drop.
exec "$BIN" "$@"
