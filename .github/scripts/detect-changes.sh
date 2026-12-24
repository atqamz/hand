#!/usr/bin/env bash
set -eu
go=false android=false workflows=false desktop=false iroh=false setup=false e2e_install=false e2e_harness=false laws=false docs=false system=false macos=false
emit() {
  for line in "go=$go" "android=$android" "workflows=$workflows" "desktop=$desktop" "iroh=$iroh" "setup=$setup" "e2e_install=$e2e_install" "e2e_harness=$e2e_harness" "laws=$laws" "docs=$docs" "system=$system" "macos=$macos"; do
    echo "$line"
    echo "$line" >> "${GITHUB_OUTPUT:-/dev/null}"
  done
}
if [ "${EVENT:-}" = "workflow_dispatch" ]; then
  macos=true
  case "${AREA:-all}" in
    all) go=true android=true workflows=true desktop=true iroh=true setup=true e2e_install=true e2e_harness=true laws=true system=true ;;
    go) go=true system=true ;;
    android) android=true workflows=true ;;
    desktop) desktop=true ;;
    iroh) iroh=true ;;
    setup) setup=true ;;
    e2e-install) e2e_install=true ;;
    e2e-harness) e2e_harness=true ;;
    laws) laws=true ;;
    *) echo "unknown area: $AREA" >&2; exit 1 ;;
  esac
  emit
  exit 0
fi
list=$(mktemp)
trap 'rm -f "$list"' EXIT
computed=0
range=
if [ -n "${BASE_REF:-}" ] && git rev-parse --verify --quiet "origin/$BASE_REF" >/dev/null; then
  git diff -z --no-renames --name-only "origin/$BASE_REF...HEAD" >"$list" && computed=1 range="origin/$BASE_REF...HEAD"
elif [ -n "${BEFORE:-}" ] && [ "$BEFORE" != "0000000000000000000000000000000000000000" ] && git cat-file -e "$BEFORE^{commit}" 2>/dev/null; then
  git diff -z --no-renames --name-only "$BEFORE" HEAD >"$list" && computed=1
fi
if [ "$computed" -eq 0 ] && git rev-parse --verify --quiet "origin/main" >/dev/null; then
  git diff -z --no-renames --name-only "origin/main...HEAD" >"$list" && computed=1 range="origin/main...HEAD"
  [ -s "$list" ] || computed=0
fi
if [ "$computed" -eq 0 ]; then
  git ls-files -z >"$list"
  range=
fi
changed() {
  if [ -n "$range" ]; then
    local lines
    lines=$(git diff --no-ext-diff --no-renames --unified=0 --function-context "$range" -- "$1") || { echo darwin; return; }
    printf '%s\n' "$lines" | sed -n '/^@@/,$p' | grep -v '^@@'
  else
    cat -- "$1"
  fi
}
while IFS= read -r -d '' file; do
  case "$file" in
    android/*/HandThemeTokens.kt | android/*/Status.kt | android/*/BoardClient.kt | android/*/resources/api/message-sent.json) go=true ;;
    android/*) ;;
    *) go=true ;;
  esac
  case "$file" in
    android/* | iroh/* | .github/* | docs/companion-vectors.json | docs/picture-vectors.json | docs/tokens.json | go.mod | internal/cifilter/*) android=true ;;
  esac
  case "$file" in
    .github/workflows/* | .github/actions/* | go.mod) workflows=true ;;
  esac
  case "$file" in
    internal/desktop/* | docs/images/desktop/* | internal/desktopasset/* | internal/launcher/* | internal/update/* | internal/board/* | cmd/hand-desktop/* | internal/cli/cli.go | internal/buildstamp/* | .github/desktop/* | .github/scripts/build-desktop.sh | .github/scripts/windows-stack-reserve.sh | docs/companion-vectors.json | docs/picture-vectors.json | docs/tokens.json | go.mod | go.sum | .github/workflows/desktop.yaml | .github/workflows/check.yaml) desktop=true ;;
  esac
  # android/core/Cargo.toml pins the same iroh (iroh/tests/pins.rs).
  case "$file" in
    iroh/* | internal/board/peer.go | internal/board/iroh_client_test.go | internal/board/companion_host_test.go | internal/sidecar/* | internal/desktop/remote/* | android/core/Cargo.toml | docs/companion-vectors.json | go.mod | .github/scripts/windows-stack-reserve.sh | .github/workflows/iroh.yaml | .github/workflows/check.yaml) iroh=true ;;
  esac
  case "$file" in
    packaging/windows/* | .github/windows/* | .github/scripts/build-dist.sh | .github/scripts/build-desktop.sh | internal/launcher/* | internal/cli/cli.go | internal/sidecar/sidecar.go | .github/e2e/stub-iroh/* | go.mod | go.sum | .github/workflows/setup.yaml | .github/workflows/check.yaml) setup=true ;;
  esac
  case "$file" in
    install.sh | install.ps1 | install_test.go | main.go | go.mod | go.sum | internal/* | .github/e2e/* | .github/scripts/* | .github/workflows/e2e-install.yaml | .github/workflows/publish.yaml | .github/workflows/check.yaml) e2e_install=true ;;
  esac
  case "$file" in
    internal/harness/* | internal/luvus/* | internal/cli/attempt*.go | internal/cli/supervisor*.go | internal/e2e/* | .github/e2e/versions.env | .github/e2e/install-*.sh | .github/scripts/windows-stack-reserve.sh | go.mod | .github/workflows/e2e-harness.yaml | .github/workflows/check.yaml) e2e_harness=true ;;
  esac
  case "$file" in
    laws/* | internal/state/closable.go | internal/state/task.go | internal/state/attempt.go | internal/state/report.go | internal/state/modelconf_test.go | go.mod | .github/workflows/check.yaml) laws=true ;;
  esac
  case "$file" in
    docs/* | README.md | www/* | .github/workflows/publish.yaml) docs=true ;;
  esac
  case "$file" in
    *_windows.go | *_windows_test.go | *_darwin.go | *_darwin_test.go | *_unix.go | *_unix_test.go | *_linux.go | *_linux_test.go) system=true ;;
    internal/update/* | internal/luvus/* | internal/proc/* | internal/fsx/* | internal/harness/*) system=true ;;
    install.sh | install.ps1 | install_test.go | packaging/* | .github/windows/* | internal/uninstall/* | internal/launcher/*) system=true ;;
    .github/workflows/* | .github/scripts/detect-changes.sh | .github/scripts/windows-stack-reserve.sh | .github/e2e/install-luvus.sh | .github/e2e/versions.env | go.mod | go.sum) system=true ;;
    *.go)
      if { cat -- "$file"; git show "origin/${BASE_REF:-main}:$file"; } 2>/dev/null | grep -qE '^//go:build .*(windows|darwin|unix|linux)'; then
        system=true
      fi
      ;;
  esac
  case "$file" in
    *_darwin.go | *_darwin_*.go | */bundle_e2e_test.go) macos=true ;;
    .github/workflows/check.yaml | .github/workflows/desktop.yaml | .github/workflows/iroh.yaml | .github/workflows/e2e-install.yaml | .github/workflows/e2e-harness.yaml | .github/scripts/detect-changes.sh) macos=true ;;
    install.sh | internal/launcher/* | internal/desktopasset/* | .github/desktop/* | .github/scripts/build-dist.sh | .github/scripts/build-desktop.sh | .github/e2e/install-*.sh | .github/e2e/versions.env) macos=true ;;
    *.go | *.rs | *.mjs | *.sh)
      if { cat -- "$file"; git show "origin/${BASE_REF:-main}:$file"; } 2>/dev/null | grep -qE '^//go:build (.*[^!a-z])?darwin' ||
        changed "$file" 2>/dev/null | grep -qE "[Dd]arwin|target_os *= *\"macos\""; then
        macos=true
      fi
      ;;
  esac
done <"$list"
if [ "${EVENT:-}" = "push" ]; then
  go=true desktop=true setup=false e2e_install=false e2e_harness=false laws=false system=true macos=true
fi
emit
