#!/bin/sh
# Smoke test of the installed package, run by deb.yml in a clean container of
# each suite: the version is the build's, and the portal really comes up on a
# private bus (which also proves the package pulled in dbus-daemon).
#
# Usage: install-test.sh <expected version>
set -eu
want="filechooser-portal $1"
got=$(filechooser-portal --version)
if [ "$got" != "$want" ]; then
	echo "install-test: --version printed '$got', expected '$want'" >&2
	exit 1
fi

out=$(mktemp)
filechooser-portal --isolated-bus --cancel > "$out" &
pid=$!
# Up to 60 s: the riscv64 and armhf tests run under QEMU.
n=0
until grep -q '^FILECHOOSER_PORTAL_READY$' "$out"; do
	n=$((n + 1))
	if [ "$n" -gt 300 ] || ! kill -0 "$pid"; then
		echo "install-test: the portal never became ready; it printed:" >&2
		cat "$out" >&2
		exit 1
	fi
	sleep 0.2
done
grep -q '^DBUS_SESSION_BUS_ADDRESS=' "$out"
kill -TERM "$pid"
status=0
wait "$pid" || status=$?
rm "$out"
if [ "$status" -ne 0 ]; then
	echo "install-test: the portal exited $status on SIGTERM, expected 0" >&2
	exit 1
fi
echo "install-test: ok"
