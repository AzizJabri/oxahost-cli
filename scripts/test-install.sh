#!/bin/sh
# Tests install.sh with the latest release. Writes only to a temporary directory.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bin="$work/a dir/bin"
export OXAHOST_INSTALL_DIR="$bin"

check() { # DESCRIPTION COMMAND...
	what=$1
	shift
	if "$@"; then echo "ok    $what"; else
		echo "FAIL  $what"
		cat "$work/log"
		exit 1
	fi
}
install() { sh ./install.sh >"$work/log" 2>&1; }
fails() { ! "$@"; }
logged() { grep -q -- "$1" "$work/log"; }
put_old() { rm -f "$bin/oxahost" && echo old >"$bin/oxahost"; }
only_program() { [ "$(ls -A "$bin")" = oxahost ]; }

check "installs" install
check "the program runs" "$bin/oxahost" --version
check "explains how to set PATH" logged "is not on your PATH"
check "leaves nothing else behind" only_program

PATH="$bin:$PATH"
check "updates" install
check "says nothing about PATH when it is set" fails logged "PATH"
check "leaves nothing else behind" only_program

put_old
export OXAHOST_VERSION=99.0.0
check "refuses an unknown version" fails install
check "keeps the old file then" grep -qx old "$bin/oxahost"
export OXAHOST_VERSION=v0.1.0
check "installs a chosen version" install
unset OXAHOST_VERSION
check "it is that version" test "$("$bin/oxahost" --version)" = "oxahost 0.1.0"

if command -v curl >/dev/null; then # wget cannot read file:// addresses
	case "$(uname -s)" in Darwin) os=darwin ;; *) os=linux ;; esac
	mkdir "$work/mirror"
	for arch in amd64 arm64; do
		echo "not the release" >"$work/mirror/oxahost_${os}_$arch.tar.gz"
		printf '%064d  oxahost_%s_%s.tar.gz\n' 0 "$os" "$arch" >>"$work/mirror/checksums.txt"
	done
	put_old
	export OXAHOST_DOWNLOAD_URL="file://$work/mirror"
	check "refuses a wrong checksum" fails install
	unset OXAHOST_DOWNLOAD_URL
	check "says why" logged "checksum .* is wrong"
	check "keeps the old file then" grep -qx old "$bin/oxahost"
	check "leaves nothing else behind" only_program
fi

rm -rf "$bin"
size=$(wc -c <install.sh)
for percent in 20 50 80 99; do
	head -c $((size * percent / 100)) install.sh | sh >"$work/log" 2>&1 || true
	check "does nothing when cut off at $percent%" test ! -e "$bin"
done
