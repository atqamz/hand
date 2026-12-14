#!/usr/bin/env sh
set -eu

assets='hand-linux-amd64.tar.gz hand-linux-arm64.tar.gz hand-darwin-amd64.tar.gz hand-darwin-arm64.tar.gz checksums.txt hand-windows-amd64.zip hand-windows-amd64.sha256 hand-desktop-linux-amd64.tar.gz hand-desktop-linux-amd64.sha256 hand-desktop-linux-arm64.tar.gz hand-desktop-linux-arm64.sha256 hand-desktop-darwin-arm64.tar.gz hand-desktop-darwin-arm64.sha256 hand-desktop-darwin-amd64.tar.gz hand-desktop-darwin-amd64.sha256 hand-desktop-windows-amd64.zip hand-desktop-windows-amd64.sha256'

case "${1:-}" in
  upload)
    printf '%s\n' $assets
    ;;
  attest)
    printf '%s\n' \
      'hand-*.tar.gz' \
      checksums.txt \
      hand-windows-amd64.zip \
      hand-windows-amd64.sha256 \
      'hand-desktop-*.tar.gz' \
      hand-desktop-windows-amd64.zip \
      'hand-desktop-*.sha256'
    ;;
  keep)
    name=${2:?asset name}
    case " $assets " in
      *" $name "*) exit 0 ;;
    esac
    case "$name" in
      Hand-Setup-*-x64.exe | Hand-Setup-*-x64.sha256) exit 0 ;;
    esac
    exit 1
    ;;
  *)
    echo "usage: $0 upload | attest | keep NAME" >&2
    exit 2
    ;;
esac
