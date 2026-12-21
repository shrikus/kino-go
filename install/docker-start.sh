#!/bin/sh
# The container's start. As root (the default) it first gives /data to the user KinoGo runs as (uid 1000): a bind
# mount (./data:/data) that Docker made on the host belongs to root, and nothing could be written there. Then KinoGo
# runs as that user; dumb-init (the entrypoint) reaps the processes of the Chromium it starts.
set -e
if [ "$(id -u)" = 0 ]; then
	[ "$(stat -c %u /data)" = 1000 ] || chown -R 1000:1000 /data
	export HOME=/app USER=kino
	exec setpriv --reuid=1000 --regid=1000 --init-groups "$0" "$@"
fi
[ -w /data ] || { echo "/data is not writable for uid $(id -u): chown it on the host (chown -R 1000:1000 ./data)" >&2; exit 1; }
exec kino serve -config /etc/kino/kino.json "$@"
