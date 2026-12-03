#!/bin/sh
# The container's start. As root (the default) it first gives /data to the user both run as (uid 1000): a bind
# mount (./data:/data) that Docker made on the host belongs to root, and nothing could be written there. Then, as
# that user: FlareSolverr in the background on 127.0.0.1:8191 (started again if it dies) and KinoGo in front; the
# container lives as long as KinoGo. dumb-init (the entrypoint) reaps Chromium's processes.
set -e
if [ "$(id -u)" = 0 ]; then
	[ "$(stat -c %u /data)" = 1000 ] || chown -R 1000:1000 /data
	export HOME=/app USER=flaresolverr # FlareSolverr's own home (Chromium writes its profile under it)
	exec setpriv --reuid=1000 --regid=1000 --init-groups "$0" "$@"
fi
[ -w /data ] || { echo "/data is not writable for uid $(id -u): chown it on the host (chown -R 1000:1000 ./data)" >&2; exit 1; }
(
	while :; do
		HOST=127.0.0.1 PORT=8191 LOG_LEVEL=${FLARESOLVERR_LOG_LEVEL:-warning} /usr/local/bin/python -u /app/flaresolverr.py
		echo "FlareSolverr exited, starting it again in 10 s" >&2
		sleep 10
	done
) &
exec kino serve -config /etc/kino/kino.json "$@"
