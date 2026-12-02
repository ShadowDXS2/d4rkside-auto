#!/bin/bash
# Google's Desktop Head Unit (DHU) on this laptop: the car, on the desk, for
# d4rkside-auto. Installs Google's command-line SDK tools and ONLY the DHU
# package into ~/Android/Sdk (nothing system-wide but one udev rule, which
# asks for sudo and says what it writes).
#
#   tools/auto/dhu.sh deps      what this laptop still needs (Java for
#                               sdkmanager, libc++ for the DHU); installs nothing
#   tools/auto/dhu.sh setup     command-line tools (checksum-verified), then
#                               the DHU package; you accept Google's licences
#   tools/auto/dhu.sh udev      a rule so the DHU can open the phone once it
#                               switches to accessory mode, without root
#   tools/auto/dhu.sh run [ini] start the DHU over USB (AOA), 720p by default
#   tools/auto/dhu.sh tcp H:P   start the DHU against a phone listening on TCP
#   tools/auto/dhu.sh version   the installed DHU's version
set -euo pipefail
SDK=${ANDROID_SDK_ROOT:-$HOME/Android/Sdk}
TOOLS_ZIP=commandlinetools-linux-15859902_latest.zip
TOOLS_SHA=4e4c464f145a7512b57d088ac6c278c03c9eea610886b35a5e0804e74eedf583
DHU=$SDK/extras/google/auto
RULE=/etc/udev/rules.d/51-d4rkside-aoa.rules
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
# The DHU (2.0, 2022) cannot make its OpenGL context through NVIDIA's GLX on
# a hybrid laptop ("BadValue ... X_GLXCreateContext"). Mesa's (the Intel GPU)
# by default; DHU_GLX=nvidia to try NVIDIA's, DHU_SOFT=1 for Mesa's software
# renderer when nothing else works.
glx_env() {
  export __GLX_VENDOR_LIBRARY_NAME=${DHU_GLX:-mesa}
  [[ ${DHU_SOFT:-0} == 1 ]] && export LIBGL_ALWAYS_SOFTWARE=1
  echo "GLX: $__GLX_VENDOR_LIBRARY_NAME${LIBGL_ALWAYS_SOFTWARE:+, software rendering}"
}

deps() {
  local missing=()
  command -v java >/dev/null || missing+=("jre-openjdk-headless (Java for sdkmanager)")
  command -v unzip >/dev/null || missing+=("unzip")
  command -v curl >/dev/null || missing+=("curl")
  # A file test, not `ldconfig -p | grep -q`: under pipefail grep's early
  # exit fails the pipe exactly when the library is there.
  compgen -G '/usr/lib/libc++.so.1*' >/dev/null || compgen -G '/usr/lib64/libc++.so.1*' >/dev/null ||
    compgen -G '/usr/lib/x86_64-linux-gnu/libc++.so.1*' >/dev/null || missing+=("libc++ (the DHU's C++ runtime)")
  local glibc; glibc=$(ldd --version 2>/dev/null | sed -n '1s/.* \([0-9]*\.[0-9]*\)$/\1/p')
  printf 'glibc %s (the DHU needs 2.32 or later)\n' "$glibc"
  if ((${#missing[@]})); then
    printf 'missing: %s\n' "${missing[@]}"
    echo "on Arch: sudo pacman -S --needed jre-openjdk-headless unzip curl libc++"
    return 1
  fi
  echo "all there"
}

case ${1:-} in
deps) deps ;;
setup)
  deps || die "install what is missing first"
  mkdir -p "$SDK/cmdline-tools"
  if [[ ! -x $SDK/cmdline-tools/latest/bin/sdkmanager ]]; then
    tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
    echo "downloading Google's command-line tools (about 180 MB)"
    curl -fL --progress-bar -o "$tmp/$TOOLS_ZIP" "https://dl.google.com/android/repository/$TOOLS_ZIP"
    echo "$TOOLS_SHA  $tmp/$TOOLS_ZIP" | sha256sum -c - >/dev/null || die "checksum mismatch: not installed"
    unzip -q "$tmp/$TOOLS_ZIP" -d "$tmp"
    rm -rf "$SDK/cmdline-tools/latest"
    mv "$tmp/cmdline-tools" "$SDK/cmdline-tools/latest"
  fi
  SM=$SDK/cmdline-tools/latest/bin/sdkmanager
  echo "Google's licences follow; read and accept them to continue."
  "$SM" --sdk_root="$SDK" --licenses
  "$SM" --sdk_root="$SDK" --install "extras;google;auto"
  chmod +x "$DHU/desktop-head-unit"
  echo "installed: $DHU"; "$DHU/desktop-head-unit" --version 2>/dev/null || true ;;
udev)
  # Google's vendor ID: the phone re-enumerates as 18d1:2d00/2d01 once it
  # takes the car's accessory request. uaccess gives the logged-in user the
  # device node for the session, no more.
  echo "writing $RULE (sudo):"
  printf 'SUBSYSTEM=="usb", ATTR{idVendor}=="18d1", TAG+="uaccess"\n' | sudo tee "$RULE"
  sudo udevadm control --reload ;;
run)
  [[ -x $DHU/desktop-head-unit ]] || die "no DHU: tools/auto/dhu.sh setup"
  ini=${2:-$DHU/config/default_720p.ini}
  [[ -f $ini ]] || ini=$DHU/config/$2
  [[ -f $ini ]] || die "no config $2 (see $DHU/config)"
  cd "$DHU"; glx_env
  LD_LIBRARY_PATH="$DHU${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" exec ./desktop-head-unit --usb -c "$ini" ;;
tcp)
  # The DHU connecting over the network to a phone listening on TCP (5277,
  # Android's head unit server port): no USB involved.
  [[ -x $DHU/desktop-head-unit ]] || die "no DHU: tools/auto/dhu.sh setup"
  [[ ${2:-} == *:* ]] || die "usage: tools/auto/dhu.sh tcp HOST:PORT (e.g. cheetah:5277)"
  ini=${3:-$DHU/config/default_720p.ini}
  [[ -f $ini ]] || ini=$DHU/config/$3
  cd "$DHU"; glx_env
  LD_LIBRARY_PATH="$DHU${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" exec ./desktop-head-unit --adb="$2" -c "$ini" ;;
version) "$DHU/desktop-head-unit" --version ;;
*) sed -n '2,18p' "$0"; exit 2 ;;
esac
