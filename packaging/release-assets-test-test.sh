#!/bin/sh
# Checks that release-assets-test.sh fails safely when it cannot make its
# temporary directory: it must fail, and must not remove the directory it was
# started in. Runs it under dash (Debian's sh, where `cd ""` succeeds) with a
# TMPDIR that does not exist, inside a scratch directory that is also HOME,
# so a regression can only remove that scratch directory.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
# The scratch directory goes in the repository's _tmp (as the Makefile's
# tests do), never the RAM-backed default.
mkdir -p "$here/../_tmp"
scratch=$(mktemp -d -p "$here/../_tmp")
scratch=$(cd "$scratch" && pwd)
mkdir "$scratch/cwd"
touch "$scratch/cwd/marker"
shell=dash
command -v dash >/dev/null || shell=sh
status=0
(cd "$scratch/cwd" && HOME="$scratch/cwd" TMPDIR="$scratch/missing" "$shell" "$here/release-assets-test.sh") || status=$?
if [ ! -e "$scratch/cwd/marker" ]; then
	echo "release-assets-test-test: the script removed the directory it ran in" >&2
	exit 1
fi
if [ "$status" -eq 0 ]; then
	echo "release-assets-test-test: the script succeeded without a temporary directory" >&2
	exit 1
fi
rm "$scratch/cwd/marker"
rmdir "$scratch/cwd" "$scratch"
echo "release-assets-test-test: ok"
