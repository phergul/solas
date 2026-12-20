#!/bin/sh
set -eu

REPO="phergul/solas"
APP_ID="io.github.phergul.Solas"

PREFIX="${PREFIX:-${HOME}/.local}"
LIBEXECDIR="${LIBEXECDIR:-}"
VERSION="${VERSION:-}"
FORCE=0
UNINSTALL=0

usage() {
	cat <<EOF
Solas installer and updater

Usage:
  install.sh [options]

Options:
  --prefix <dir>      Install prefix (default: ~/.local)
  --libexecdir <dir>  Directory for solas-gui (default: <prefix>/libexec)
  --version <ver>     Install a specific release version (default: latest)
  --force             Reinstall even if the target version is already installed
  --uninstall         Remove installed Solas binaries and desktop files
  -h, --help          Show this help message
EOF
}

die() {
	printf 'solas install: error: %s\n' "$*" >&2
	exit 1
}

warn() {
	printf 'solas install: warning: %s\n' "$*" >&2
}

info() {
	printf '%s\n' "$*"
}

while [ "$#" -gt 0 ]; do
	case "$1" in
		--prefix)
			[ "$#" -ge 2 ] || die "--prefix requires a value"
			PREFIX="$2"
			shift 2
			;;
		--prefix=*)
			PREFIX="${1#--prefix=}"
			shift
			;;
		--libexecdir)
			[ "$#" -ge 2 ] || die "--libexecdir requires a value"
			LIBEXECDIR="$2"
			shift 2
			;;
		--libexecdir=*)
			LIBEXECDIR="${1#--libexecdir=}"
			shift
			;;
		--version)
			[ "$#" -ge 2 ] || die "--version requires a value"
			VERSION="$2"
			shift 2
			;;
		--version=*)
			VERSION="${1#--version=}"
			shift
			;;
		--force)
			FORCE=1
			shift
			;;
		--uninstall)
			UNINSTALL=1
			shift
			;;
		-h|--help)
			usage
			exit 0
			;;
		*)
			die "unknown option: $1 (run with --help for usage)"
			;;
	esac
done

[ -n "$PREFIX" ] || die "PREFIX cannot be empty"
if [ -z "$LIBEXECDIR" ]; then
	LIBEXECDIR="${PREFIX}/libexec"
fi
VERSION="${VERSION#v}"

refresh_desktop_caches() {
	if command -v update-desktop-database >/dev/null 2>&1 && [ -d "${PREFIX}/share/applications" ]; then
		update-desktop-database "${PREFIX}/share/applications" >/dev/null 2>&1 || true
	fi
	if command -v gtk-update-icon-cache >/dev/null 2>&1 && [ -d "${PREFIX}/share/icons/hicolor" ]; then
		gtk-update-icon-cache -q -t -f "${PREFIX}/share/icons/hicolor" >/dev/null 2>&1 || true
	fi
}

if [ "$UNINSTALL" -eq 1 ]; then
	rm -f \
		"${PREFIX}/bin/solas" \
		"${LIBEXECDIR}/solas-gui" \
		"${PREFIX}/share/applications/${APP_ID}.desktop" \
		"${PREFIX}/share/metainfo/${APP_ID}.metainfo.xml" \
		"${PREFIX}/share/icons/hicolor/scalable/apps/${APP_ID}.svg" \
		"${PREFIX}/share/bash-completion/completions/solas" \
		"${PREFIX}/share/zsh/site-functions/_solas" \
		"${PREFIX}/share/fish/vendor_completions.d/solas.fish"
	refresh_desktop_caches
	info "Uninstalled Solas from ${PREFIX}."
	info "User data in ~/.config/solas, ~/.local/share/solas, ~/.cache/solas, and ~/.local/state/solas was preserved."
	exit 0
fi

WORK_DIR=""
ACTIVE_TMP_FILE=""

cleanup() {
	if [ -n "$ACTIVE_TMP_FILE" ]; then
		rm -f "$ACTIVE_TMP_FILE"
		ACTIVE_TMP_FILE=""
	fi
	if [ -n "$WORK_DIR" ]; then
		rm -rf "$WORK_DIR"
		WORK_DIR=""
	fi
}

trap cleanup EXIT
trap 'cleanup; exit 129' HUP
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM

detect_arch() {
	os=$(uname -s)
	[ "$os" = "Linux" ] || die "Solas only supports Linux (detected: ${os})"
	arch=$(uname -m)
	case "$arch" in
		x86_64|amd64) printf 'amd64' ;;
		aarch64|arm64) printf 'arm64' ;;
		*) die "unsupported architecture: ${arch} (supported: amd64, arm64)" ;;
	esac
}

download_file() {
	url="$1"
	dest="$2"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$url" -o "$dest"
	elif command -v wget >/dev/null 2>&1; then
		wget -qO "$dest" "$url"
	else
		die "neither curl nor wget is available"
	fi
}

resolve_latest_version() {
	latest_url="https://github.com/${REPO}/releases/latest"
	effective=""
	if command -v curl >/dev/null 2>&1; then
		effective=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$latest_url") || die "failed to query latest release from GitHub"
	elif command -v wget >/dev/null 2>&1; then
		effective=$(wget --spider -S "$latest_url" 2>&1 | sed -n 's/^[[:space:]]*[Ll]ocation:[[:space:]]*//p' | tail -n 1 | tr -d '\r') || true
	else
		die "neither curl nor wget is available"
	fi

	case "$effective" in
		*/releases/tag/*)
			tag="${effective##*/releases/tag/}"
			tag="${tag#v}"
			[ -n "$tag" ] || die "could not determine latest release version"
			printf '%s' "$tag"
			;;
		*)
			die "no published GitHub release found for ${REPO}"
			;;
	esac
}

verify_sha256() {
	sums_file="$1"
	archive_file="$2"
	archive_name=$(basename -- "$archive_file")

	expected=$(awk -v name="$archive_name" '$2 == name || $2 == ("*" name) { print $1; exit }' "$sums_file")
	[ -n "$expected" ] || die "checksum entry for ${archive_name} not found in SHA256SUMS"

	if command -v sha256sum >/dev/null 2>&1; then
		actual=$(sha256sum "$archive_file" | awk '{ print $1 }')
	elif command -v shasum >/dev/null 2>&1; then
		actual=$(shasum -a 256 "$archive_file" | awk '{ print $1 }')
	else
		die "neither sha256sum nor shasum is available to verify download"
	fi

	[ "$actual" = "$expected" ] || die "SHA256 mismatch for ${archive_name} (expected ${expected}, got ${actual})"
}

install_file() {
	src="$1"
	dst="$2"
	mode="$3"
	dst_dir=$(dirname -- "$dst")
	mkdir -p "$dst_dir"
	tmp="${dst}.tmp.$$"
	ACTIVE_TMP_FILE="$tmp"
	cp "$src" "$tmp"
	chmod "$mode" "$tmp"
	mv -f "$tmp" "$dst"
	ACTIVE_TMP_FILE=""
}

install_from_dir() {
	src_root="$1"
	[ -f "${src_root}/bin/solas" ] || die "archive is missing bin/solas"
	install_file "${src_root}/bin/solas" "${PREFIX}/bin/solas" 0755
	if [ -f "${src_root}/libexec/solas-gui" ]; then
		install_file "${src_root}/libexec/solas-gui" "${LIBEXECDIR}/solas-gui" 0755
	else
		rm -f "${LIBEXECDIR}/solas-gui"
	fi
	if [ -f "${src_root}/share/applications/${APP_ID}.desktop" ]; then
		install_file "${src_root}/share/applications/${APP_ID}.desktop" "${PREFIX}/share/applications/${APP_ID}.desktop" 0644
	fi
	if [ -f "${src_root}/share/metainfo/${APP_ID}.metainfo.xml" ]; then
		install_file "${src_root}/share/metainfo/${APP_ID}.metainfo.xml" "${PREFIX}/share/metainfo/${APP_ID}.metainfo.xml" 0644
	fi
	if [ -f "${src_root}/share/icons/hicolor/scalable/apps/${APP_ID}.svg" ]; then
		install_file "${src_root}/share/icons/hicolor/scalable/apps/${APP_ID}.svg" "${PREFIX}/share/icons/hicolor/scalable/apps/${APP_ID}.svg" 0644
	fi
	if [ -f "${src_root}/share/bash-completion/completions/solas" ]; then
		install_file "${src_root}/share/bash-completion/completions/solas" "${PREFIX}/share/bash-completion/completions/solas" 0644
	fi
	if [ -f "${src_root}/share/zsh/site-functions/_solas" ]; then
		install_file "${src_root}/share/zsh/site-functions/_solas" "${PREFIX}/share/zsh/site-functions/_solas" 0644
	fi
	if [ -f "${src_root}/share/fish/vendor_completions.d/solas.fish" ]; then
		install_file "${src_root}/share/fish/vendor_completions.d/solas.fish" "${PREFIX}/share/fish/vendor_completions.d/solas.fish" 0644
	fi
	refresh_desktop_caches
}

check_post_install() {
	case ":${PATH}:" in
		*":${PREFIX}/bin:"*) ;;
		*)
			warn "${PREFIX}/bin is not in your PATH."
			warn "Add it to your shell profile so Steam and your terminal can find 'solas':"
			warn "  export PATH=\"${PREFIX}/bin:\$PATH\""
			;;
	esac

	if command -v ldconfig >/dev/null 2>&1; then
		ld_cache=$(ldconfig -p 2>/dev/null || true)
		if [ -n "$ld_cache" ]; then
			case "$ld_cache" in
				*libgtk-4.so.1*) ;;
				*) warn "libgtk-4.so.1 was not found in ldconfig; install gtk4 to run the GUI." ;;
			esac
			case "$ld_cache" in
				*libadwaita-1.so.0*) ;;
				*) warn "libadwaita-1.so.0 was not found in ldconfig; install libadwaita to run the GUI." ;;
			esac
		fi
	fi
}

# Offline mode: if run from an extracted release archive without --version, install local files.
LOCAL_DIR=""
if [ -z "$VERSION" ] && [ -f "$0" ]; then
	cand_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
	if [ -f "${cand_dir}/bin/solas" ] && [ -f "${cand_dir}/libexec/solas-gui" ] && [ -f "${cand_dir}/share/applications/${APP_ID}.desktop" ]; then
		LOCAL_DIR="$cand_dir"
	fi
fi

if [ -n "$LOCAL_DIR" ]; then
	install_from_dir "$LOCAL_DIR"
	installed_ver=$("${PREFIX}/bin/solas" --version 2>/dev/null || printf 'solas')
	info "Installed ${installed_ver} into ${PREFIX}."
	check_post_install
	exit 0
fi

ARCH=$(detect_arch)
if [ -z "$VERSION" ]; then
	VERSION=$(resolve_latest_version)
fi

if [ "$FORCE" -eq 0 ] && [ -x "${PREFIX}/bin/solas" ]; then
	current_ver=$("${PREFIX}/bin/solas" --version 2>/dev/null | awk '{ print $2 }') || current_ver=""
	if [ "$current_ver" = "$VERSION" ]; then
		info "Solas ${VERSION} is already installed in ${PREFIX} (use --force to reinstall)."
		exit 0
	fi
fi

WORK_DIR=$(mktemp -d)

ARCHIVE_NAME="solas-${VERSION}-linux-${ARCH}.tar.gz"
BASE_URL="https://github.com/${REPO}/releases/download/v${VERSION}"

info "Downloading Solas ${VERSION} (${ARCH})..."
download_file "${BASE_URL}/${ARCHIVE_NAME}" "${WORK_DIR}/${ARCHIVE_NAME}"
download_file "${BASE_URL}/SHA256SUMS" "${WORK_DIR}/SHA256SUMS"

verify_sha256 "${WORK_DIR}/SHA256SUMS" "${WORK_DIR}/${ARCHIVE_NAME}"

tar -xzf "${WORK_DIR}/${ARCHIVE_NAME}" -C "$WORK_DIR"
EXTRACTED="${WORK_DIR}/solas-${VERSION}-linux-${ARCH}"
[ -d "$EXTRACTED" ] || die "unexpected archive layout in ${ARCHIVE_NAME}"

install_from_dir "$EXTRACTED"
info "Installed Solas ${VERSION} into ${PREFIX}."
check_post_install
