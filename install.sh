#!/bin/sh
# Installs or updates oxahost on Linux and macOS:
#
#   curl -fsSL https://raw.githubusercontent.com/AzizJabri/oxahost-cli/main/install.sh | sh
#
# It downloads the latest release from GitHub, checks it against the release's
# checksums.txt and puts one file, "oxahost", in ~/.local/bin. It needs no root
# rights and changes nothing else.
#
# Optional environment variables:
#   OXAHOST_VERSION       install this version, e.g. 0.1.0
#   OXAHOST_INSTALL_DIR   install into this directory
#   OXAHOST_DOWNLOAD_URL  download from here instead of GitHub (a mirror, or tests)
set -eu

repo="https://github.com/AzizJabri/oxahost-cli"

fail() {
	echo "oxahost install: $*" >&2
	exit 1
}

has() { command -v "$1" >/dev/null 2>&1; }

download() { # URL FILE
	if has curl; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif has wget; then
		wget -q -O "$2" "$1"
	else
		fail "curl or wget is needed"
	fi || fail "could not download $1"
}

sha256() { # FILE
	if has sha256sum; then
		sha256sum "$1"
	elif has shasum; then
		shasum -a 256 "$1"
	else
		fail "sha256sum or shasum is needed to check the download"
	fi | cut -d ' ' -f 1
}

path_hint() { # DIR
	echo
	echo "$1 is not on your PATH yet. To add it, run this and open a new terminal:"
	echo
	case "${SHELL:-}" in
	*/fish) echo "  fish_add_path \"$1\"" ;;
	*/zsh) echo "  echo 'export PATH=\"$1:\$PATH\"' >> ~/.zshrc" ;;
	*/bash)
		if [ "$os" = darwin ]; then rc=.bash_profile; else rc=.bashrc; fi
		echo "  echo 'export PATH=\"$1:\$PATH\"' >> ~/$rc"
		;;
	*) echo "  echo 'export PATH=\"$1:\$PATH\"' >> ~/.profile" ;;
	esac
}

main() {
	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	MINGW* | MSYS* | CYGWIN*) fail "on Windows, use install.ps1 in PowerShell: $repo#install" ;;
	*) fail "there is no build for $(uname -s); with Go you can build it: $repo#install" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "there is no build for $(uname -m) processors; with Go you can build it: $repo#install" ;;
	esac
	# A terminal running under Rosetta reports an Intel processor.
	if [ "$os" = darwin ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
		arch=arm64
	fi

	version="${OXAHOST_VERSION:-latest}"
	if [ -n "${OXAHOST_DOWNLOAD_URL:-}" ]; then
		url="$OXAHOST_DOWNLOAD_URL"
	elif [ "$version" = latest ]; then
		url="$repo/releases/latest/download"
	else
		url="$repo/releases/download/v${version#v}"
	fi
	dir="${OXAHOST_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}"
	archive="oxahost_${os}_${arch}.tar.gz"

	tmp=$(mktemp -d) || fail "could not create a temporary directory"
	new="$dir/.oxahost.$$"
	trap 'rm -rf "$tmp" "$new"' EXIT
	trap 'exit 130' INT TERM

	echo "Downloading oxahost ($version, $os $arch)..."
	download "$url/checksums.txt" "$tmp/checksums.txt"
	download "$url/$archive" "$tmp/$archive"
	want=$(awk -v name="$archive" '$2 == name { print $1 }' "$tmp/checksums.txt")
	[ -n "$want" ] || fail "checksums.txt does not list $archive"
	got=$(sha256 "$tmp/$archive")
	[ "$got" = "$want" ] || fail "the checksum of $archive is wrong, so nothing was installed"

	tar -xzf "$tmp/$archive" -C "$tmp" oxahost || fail "could not unpack $archive"
	mkdir -p "$dir" || fail "could not create $dir"
	# Copied next to its final place and tried there, then moved over an old version
	# in one step: a failure leaves the old version as it was.
	{ cp "$tmp/oxahost" "$new" && chmod 755 "$new"; } || fail "could not write to $dir"
	installed=$("$new" --version) || fail "the downloaded program does not run on this system"
	mv -f "$new" "$dir/oxahost" || fail "could not write to $dir"
	echo "Installed $installed in $dir"

	case ":$PATH:" in
	*":$dir:"*)
		found=$(command -v oxahost || true)
		if [ -n "$found" ] && [ "$found" != "$dir/oxahost" ]; then
			echo "Note: another oxahost comes first on your PATH: $found"
		fi
		;;
	*) path_hint "$dir" ;;
	esac
	echo
	echo "To get started, run: oxahost login"
}

# On the last line, so that a download that was cut off does nothing.
main "$@"
