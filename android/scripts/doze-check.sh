#!/usr/bin/env bash
set -euo pipefail

package=io.github.atqamz.handcompanion
serial=
rounds=3
timeout=1800
scenarios=(awake kill doze)

usage() {
  cat >&2 <<'EOF'
usage: doze-check.sh [-s SERIAL] [-n ROUNDS] [-t SECONDS] [-m SCENARIOS] -- RAISE...

Measures how late an alert reaches a paired phone. RAISE is a command that makes
the paired host raise one new alert (it runs on this machine, once per round).
For each scenario the script runs RAISE, then reads the phone's notifications
until the app shows one more, and prints how many seconds that took.

  -s SERIAL     adb device (default: the only one)
  -n ROUNDS     alerts per scenario (default 3)
  -t SECONDS    give up on an alert after this long (default 1800)
  -m SCENARIOS  comma list of awake, kill, doze (default awake,kill,doze)

awake  screen on, nothing forced: the live feed
kill   am kill on the app's process, then a new alert; the service has to come
       back by itself (a process that survives am kill is killed with run-as,
       which only a debug build allows)
doze   unplug, screen off, wait until the app stops its live feed (about 2 to 4
       minutes), deep Doze forced with dumpsys deviceidle
EOF
  exit 2
}

while getopts s:n:t:m:h opt; do
  case $opt in
    s) serial=$OPTARG ;;
    n) rounds=$OPTARG ;;
    t) timeout=$OPTARG ;;
    m) IFS=, read -r -a scenarios <<<"$OPTARG" ;;
    *) usage ;;
  esac
done
shift $((OPTIND - 1))
[ "${1:-}" = -- ] && shift
[ $# -gt 0 ] || usage
raise=("$@")

adb_() { if [ -n "$serial" ]; then adb -s "$serial" "$@"; else adb "$@"; fi; }
sh_() { adb_ shell "$@" | tr -d '\r'; }

shown() {
  sh_ dumpsys notification --noredact | grep "NotificationRecord.*pkg=$package" | grep -vc "tag=alerts/stopped" || true
}

pid_() { sh_ pidof "$package" || true; }

restore() {
  sh_ dumpsys deviceidle unforce >/dev/null 2>&1 || true
  sh_ dumpsys battery reset >/dev/null 2>&1 || true
  sh_ input keyevent KEYCODE_WAKEUP >/dev/null 2>&1 || true
}
trap restore EXIT

adb_ get-state >/dev/null
sh_ pm path "$package" >/dev/null || { echo "$package is not installed" >&2; exit 1; }

arrival() {
  local before=$1 start=$2 now
  while :; do
    now=$(date +%s)
    if [ "$(shown)" -gt "$before" ]; then
      echo "$((now - start))"
      return 0
    fi
    if [ $((now - start)) -ge "$timeout" ]; then
      return 1
    fi
    sleep 5
  done
}

prepare() {
  case $1 in
    awake)
      sh_ input keyevent KEYCODE_WAKEUP
      ;;
    kill)
      sh_ input keyevent KEYCODE_WAKEUP
      local before
      before=$(pid_)
      sh_ am kill "$package"
      sleep 3
      local after
      after=$(pid_)
      if [ -n "$before" ] && [ "$after" = "$before" ]; then
        echo "kill: pid $before survived am kill, using run-as"
        sh_ run-as "$package" kill -9 "$before" || true
        sleep 3
        after=$(pid_)
        if [ "$after" = "$before" ]; then
          echo "kill: pid $before was not killed, this round measures a running app"
        fi
      fi
      echo "kill: pid ${before:-none} -> ${after:-none}"
      ;;
    doze)
      sh_ dumpsys battery unplug
      adb_ logcat -c
      sh_ input keyevent KEYCODE_SLEEP
      local waited=0
      until adb_ logcat -d -s HandAlerts | grep 'idle sleep' >/dev/null; do
        if [ "$waited" -ge 600 ]; then
          echo "doze: the app did not stop its live feed in 600s" >&2
          exit 1
        fi
        sleep 5
        waited=$((waited + 5))
      done
      sh_ dumpsys deviceidle enable deep >/dev/null
      sh_ dumpsys deviceidle force-idle >/dev/null
      echo "doze: deep state $(sh_ dumpsys deviceidle get deep)"
      ;;
    *)
      echo "unknown scenario: $1" >&2
      exit 2
      ;;
  esac
}

for scenario in "${scenarios[@]}"; do
  for ((round = 1; round <= rounds; round++)); do
    prepare "$scenario"
    before=$(shown)
    start=$(date +%s)
    "${raise[@]}" >/dev/null
    if late=$(arrival "$before" "$start"); then
      echo "$scenario $round: ${late}s"
    else
      echo "$scenario $round: no alert in ${timeout}s"
    fi
    restore
    sleep 5
  done
done
