#!/bin/sh
# Checks packaging/release-assets.sh on made-up artifacts shaped like a real
# build's, since the release job itself only runs on the default branch.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
# Its own line, so set -e stops the script when mktemp fails: inside
# $(cd "$(mktemp -d)" && pwd), dash would run `cd ""` and give the current
# directory, which the trap below would then remove.
work=$(mktemp -d)
# Absolute, as the script changes directory and TMPDIR may be relative.
case $work in /*) ;; *) work=$PWD/$work ;; esac
trap 'if [ -n "$work" ] && [ -d "$work" ]; then rm -r "$work"; fi' EXIT
a=$work/artifacts
mkdir -p "$a/debs-trixie-amd64" "$a/debs-raspbian-trixie-armhf" "$a/debs-sid-amd64"
echo trixie > "$a/debs-trixie-amd64/pkg_1.0.post5~deb13_amd64.deb"
echo raspbian > "$a/debs-raspbian-trixie-armhf/pkg_1.0.post5~deb13_armhf.deb"
echo sid > "$a/debs-sid-amd64/pkg_1.0.post5_amd64.deb"
mkdir -p "$a/bin-amd64" "$a/bin-arm64"
# Each architecture's artifact holds its binary, as deb.yml uploads it.
for arch in amd64 arm64; do
	echo "$arch" > "$a/bin-$arch/filechooser-portal-linux-$arch"
done

sh "$here/release-assets.sh" "$a" "$work/release" \
	"$a"/bin-*/filechooser-portal-linux-*

cd "$work/release"
ls -1
want="SHA256SUMS
filechooser-portal-linux-amd64
filechooser-portal-linux-arm64
raspbian-trixie_pkg_1.0.post5.deb13_armhf.deb
sid_pkg_1.0.post5_amd64.deb
trixie_pkg_1.0.post5.deb13_amd64.deb"
got=$(ls -1 | LC_ALL=C sort)
if [ "$got" != "$want" ]; then
	echo "release-assets-test: wrong asset names" >&2
	exit 1
fi
# What someone who downloads the release runs: every name in SHA256SUMS is
# an asset, and its sum matches.
sha256sum -c SHA256SUMS
if grep -q '~' SHA256SUMS; then
	echo "release-assets-test: SHA256SUMS names a file GitHub would rename" >&2
	exit 1
fi
echo "release-assets-test: ok"
